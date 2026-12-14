package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"dcn/internal/apps"
	"dcn/internal/auth"
	"dcn/internal/client"
	"dcn/internal/hwinfo"
	"dcn/internal/service"
	"dcn/internal/web"
)

// appAddr is where the window is served; DCN_APP_ADDR and DCN_HUB_ADDR move the app's ports, to
// try a second copy next to a running one.
var appAddr = envOr("DCN_APP_ADDR", "127.0.0.1:7349")

func envOr(k, v string) string {
	if e := os.Getenv(k); e != "" {
		return e
	}
	return v
}

// desktop is the swarm app: it runs this machine's part of a group (the hub and a worker, or just a
// worker) and serves its window, a page on appAddr, to this machine's browser.
type desktop struct {
	ctx     context.Context
	hubAddr string
	quit    context.CancelFunc // set by cmdApp: ends the app

	mu       sync.Mutex
	role     string // "", "hub" or "node"
	hub      *hubRun
	hubID    string
	name     string
	stopRole context.CancelFunc
	roleDone chan struct{}
	settings appSettings
	recent   []string
	battery  bool // last seen: running on battery
	live     *liveNode
}

type appSettings struct {
	Paused  bool `json:"paused"`
	Battery bool `json:"battery"` // keep working on battery
}

func settingsFile() string { return filepath.Join(home(), "app.json") }

func newDesktop(ctx context.Context) *desktop {
	d := &desktop{ctx: ctx, hubAddr: envOr("DCN_HUB_ADDR", ":7340")}
	load(settingsFile(), &d.settings)
	return d
}

// Write keeps the last log lines for the window.
func (d *desktop) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, l := range strings.Split(strings.TrimSpace(string(p)), "\n") {
		d.recent = append(d.recent, l)
	}
	if n := len(d.recent); n > 40 {
		d.recent = d.recent[n-40:]
	}
	return len(p), nil
}

// hold says whether this machine should take no new tasks now.
func (d *desktop) hold(onBattery bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.battery = onBattery
	return d.settings.Paused || (onBattery && !d.settings.Battery)
}

// resume picks up the role saved by an earlier run.
func (d *desktop) resume() {
	if _, err := os.Stat(filepath.Join(home(), "hub", "secret")); err == nil {
		if err := d.startGroup(); err != nil {
			log.Print(err)
		}
		return
	}
	var a access
	if load(nodeFile(), &a) == nil {
		d.runAs("node", a, nil)
	}
}

func (d *desktop) startGroup() error {
	if err := d.claim(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(d.ctx)
	h, err := startHub(ctx, d.hubAddr, false, "")
	if err == nil {
		if err = h.saveAdmin("http://" + appAddr); err != nil {
			h.close()
		}
	}
	if err != nil {
		cancel()
		d.release()
		return err
	}
	d.runAs("hub", h.localNode(), &roleState{hub: h, cancel: cancel, ctx: ctx})
	return nil
}

type roleState struct {
	hub    *hubRun
	ctx    context.Context
	cancel context.CancelFunc
}

// runAs starts this machine's worker for the group in a.
func (d *desktop) runAs(role string, a access, rs *roleState) {
	if rs == nil {
		ctx, cancel := context.WithCancel(d.ctx)
		rs = &roleState{ctx: ctx, cancel: cancel}
	}
	done := make(chan struct{})
	d.mu.Lock()
	d.role, d.hub, d.hubID, d.stopRole, d.roleDone = role, rs.hub, a.HubID, rs.cancel, done
	d.name = hwinfo.Static(a.Name, 75, nil).Name
	live := newLive(a)
	d.live = live
	d.mu.Unlock()
	go func() {
		defer close(done)
		runNode(rs.ctx, a, d.hold, live)
		if rs.hub != nil {
			rs.hub.close()
		}
	}()
}

func (d *desktop) join(code string) error {
	if err := d.claim(); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			d.release()
		}
	}()
	j, err := auth.DecodeJoin(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(code), "swarm join ")))
	if err != nil {
		return errors.New("that is not a join code: copy the whole code that starts with dcn1:")
	}
	info := hwinfo.Static("", 75, nil)
	res, err := client.New(j.URLs, j.Fingerprint, "").Join(j.Invite, info)
	if err != nil {
		return fmt.Errorf("could not reach the group: %v (is the other computer on, and on the same network?)", err)
	}
	a := access{URLs: j.URLs, Fingerprint: j.Fingerprint, Token: res.Token, HubID: res.HubID}
	if err := save(nodeFile(), a); err != nil {
		return err
	}
	ok = true
	d.runAs("node", a, nil)
	return nil
}

// claim marks this machine as joining or starting a group, so a second click does nothing.
func (d *desktop) claim() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.role != "" {
		return errors.New("this computer is already in a group")
	}
	d.role = "starting"
	return nil
}

func (d *desktop) release() {
	d.mu.Lock()
	d.role = ""
	d.mu.Unlock()
}

// leave stops this machine's part in its group and forgets it. Leaving a group this machine runs
// ends the group for every machine.
func (d *desktop) leave() {
	d.stop()
	d.mu.Lock()
	d.role, d.hub, d.hubID, d.live = "", nil, "", nil
	d.mu.Unlock()
	os.Remove(nodeFile())
	os.Remove(adminFile())
	os.RemoveAll(filepath.Join(home(), "hub"))
}

func (d *desktop) stop() {
	d.mu.Lock()
	cancel, done := d.stopRole, d.roleDone
	d.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (d *desktop) setSettings(f func(*appSettings)) error {
	d.mu.Lock()
	f(&d.settings)
	s := d.settings
	d.mu.Unlock()
	return save(settingsFile(), s)
}

type appState struct {
	Role    string    `json:"role"`
	Name    string    `json:"name"`
	HubID   string    `json:"hubID"`
	Token   string    `json:"token,omitempty"` // admin token when this machine runs the group
	Paused  bool      `json:"paused"`
	Battery bool      `json:"battery"`
	Waiting bool      `json:"waiting"` // on battery and not working on battery
	Recent  []string  `json:"recent"`
	Live    *liveView `json:"live,omitempty"`
}

func (d *desktop) state() appState {
	d.mu.Lock()
	live := d.live
	d.mu.Unlock()
	lv := live.view() // asks the hub: not under d.mu
	d.mu.Lock()
	defer d.mu.Unlock()
	s := appState{Role: d.role, Name: d.name, HubID: d.hubID, Paused: d.settings.Paused, Battery: d.settings.Battery, Waiting: d.battery && !d.settings.Battery, Recent: slices.Clone(d.recent)}
	if d.hub != nil {
		s.Token = d.hub.secret.AdminToken()
	}
	if d.live == live {
		s.Live = lv
	}
	if s.Recent == nil {
		s.Recent = []string{}
	}
	return s
}

// handler serves the window. Only this machine's browser may use it: the Host must be one of hosts
// (no DNS rebinding), and changes need the X-DCN header, which other sites cannot send.
func (d *desktop) handler(hosts []string) http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, err error) {
		if err != nil {
			writeError(w, 400, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(d.state())
	}
	decode := func(r *http.Request, v any) error {
		return json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v)
	}
	mux.HandleFunc("GET /local/state", func(w http.ResponseWriter, r *http.Request) { reply(w, nil) })
	mux.HandleFunc("POST /local/start", func(w http.ResponseWriter, r *http.Request) { reply(w, d.startGroup()) })
	mux.HandleFunc("POST /local/join", func(w http.ResponseWriter, r *http.Request) {
		var v struct{ Code string }
		if err := decode(r, &v); err != nil {
			reply(w, err)
			return
		}
		reply(w, d.join(v.Code))
	})
	mux.HandleFunc("POST /local/pause", func(w http.ResponseWriter, r *http.Request) {
		var v struct{ Paused bool }
		err := decode(r, &v)
		if err == nil {
			err = d.setSettings(func(s *appSettings) { s.Paused = v.Paused })
		}
		reply(w, err)
	})
	mux.HandleFunc("POST /local/battery", func(w http.ResponseWriter, r *http.Request) {
		var v struct{ On bool }
		err := decode(r, &v)
		if err == nil {
			err = d.setSettings(func(s *appSettings) { s.Battery = v.On })
		}
		reply(w, err)
	})
	mux.HandleFunc("POST /local/quit", func(w http.ResponseWriter, r *http.Request) {
		reply(w, nil)
		if d.quit != nil {
			go d.quit()
		}
	})
	mux.HandleFunc("POST /local/leave", func(w http.ResponseWriter, r *http.Request) { d.leave(); reply(w, nil) })
	mux.Handle("GET /this", web.App())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		h := d.hub
		d.mu.Unlock()
		if h != nil {
			h.srv.Handler().ServeHTTP(w, r) // the group's dashboard and API
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/icon.png" {
			web.App().ServeHTTP(w, r)
			return
		}
		d.mu.Lock()
		live := d.live
		d.mu.Unlock()
		if live != nil && strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Header.Get("X-DCN") != "1" { // only this window: other sites cannot send it
				writeError(w, 403, errors.New("missing X-DCN header"))
				return
			}
			live.peers.c.Proxy().ServeHTTP(w, r) // a member's window sends work as this machine
			return
		}
		http.NotFound(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(hosts, r.Host) {
			writeError(w, 403, errors.New("open dcn from this computer"))
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && strings.HasPrefix(r.URL.Path, "/local/") && r.Header.Get("X-DCN") != "1" {
			writeError(w, 403, errors.New("missing X-DCN header"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

// openWindow shows url in an app-style browser window (Chrome or Edge), else in the default browser.
func openWindow(url string) {
	var tries [][]string
	switch runtime.GOOS {
	case "linux":
		for _, b := range []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"} {
			if p, err := exec.LookPath(b); err == nil {
				tries = append(tries, []string{p, "--app=" + url})
			}
		}
	case "darwin":
		for _, b := range []string{"Google Chrome", "Microsoft Edge", "Chromium"} {
			if _, err := os.Stat("/Applications/" + b + ".app"); err == nil {
				tries = append(tries, []string{"open", "-na", b, "--args", "--app=" + url})
			}
		}
	case "windows":
		tries = append(tries, []string{"cmd", "/c", "start", "", "msedge", "--app=" + url})
	}
	tries = append(tries, apps.OpenURL(url))
	for _, argv := range tries {
		if exec.Command(argv[0], argv[1:]...).Start() == nil {
			return
		}
	}
}

// cmdApp runs dcn as a desktop app: a tray icon and a window, no terminal needed.
func cmdApp(args []string) error {
	fs := flag.NewFlagSet("app", flag.ExitOnError)
	background := fs.Bool("background", false, "start without opening the window (at login)")
	noTray := fs.Bool("no-tray", false, "no tray icon")
	fs.Parse(args)
	ln, err := net.Listen("tcp", appAddr)
	if err != nil { // already running: show it, if it is really this app
		if r, gerr := http.Get("http://" + appAddr + "/local/state"); gerr == nil && r.StatusCode == http.StatusOK {
			r.Body.Close()
			openWindow("http://" + appAddr + "/")
			return nil
		}
		return fmt.Errorf("port %s is used by another program (an old dcn up or dcn node?): stop it, then open SWARM AI again", appAddr)
	}
	os.MkdirAll(home(), 0o700)
	ctx, stop := signalContext()
	defer stop()
	d := newDesktop(ctx)
	d.quit = stop
	out := []io.Writer{d}
	if f, err := os.OpenFile(filepath.Join(home(), "dcn.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		defer f.Close()
		out = append(out, f)
	}
	if fi, err := os.Stderr.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		out = append(out, os.Stderr)
	}
	log.SetOutput(io.MultiWriter(out...))
	if err := service.Autostart(); err != nil {
		log.Printf("could not set dcn to start at login: %v", err)
	}
	d.resume()
	_, port, _ := net.SplitHostPort(appAddr)
	hs := &http.Server{Handler: d.handler([]string{appAddr, "localhost:" + port}), ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)
	d.mu.Lock()
	configured := d.role != ""
	d.mu.Unlock()
	if !*background || !configured {
		openWindow("http://" + appAddr + "/")
	}
	if *noTray {
		<-ctx.Done()
	} else {
		runTray(ctx, stop, d)
	}
	d.stop()
	hs.Close()
	return nil
}
