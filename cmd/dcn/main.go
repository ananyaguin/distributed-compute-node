// swarm (SWARM AI) links your machines into one private compute cluster. See README.md.
package main

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dcn/internal/api"
	"dcn/internal/appicon"
	"dcn/internal/apps"
	"dcn/internal/auth"
	"dcn/internal/client"
	"dcn/internal/discover"
	"dcn/internal/hub"
	"dcn/internal/hwinfo"
	"dcn/internal/node"
	"dcn/internal/sandbox"
	"dcn/internal/service"
	"dcn/internal/tlsutil"
	"dcn/internal/tunnel"
	"dcn/internal/web"
)

const usage = `SWARM AI links your computers into one private compute swarm.

Start here (on the machine that coordinates):
  swarm up                      run the hub and offer this machine's CPU/GPU; prints a join code
On every other machine:
  swarm join <code>             join the cluster and start working for it
  swarm node                    start working again later (after a restart)

Run work:
  swarm run [flags] -- <command> [args]    one task per item; see "swarm run -h"
  swarm render scene.blend --frames 1-250 [--chunk 10] [--gpu]    Blender frames
  swarm video --files 'clips/*.mov' [--gpu]                       ffmpeg to MP4
  swarm sweep train.py --values 0.1,0.01 [--gpu]                  a script per value
  swarm ocr --files 'scans/*.png' [--lang eng]                    Tesseract, merged text
  swarm open <app> [--on machine]           run an app (chrome, code, idea...) on an idle
                                          machine; its window shows here
  swarm apps                    which machines offer which apps
  swarm close <session>         close a remote app
  swarm status [job]            machines, jobs and apps, or one job in detail
  swarm cancel <job>            stop a job
  swarm remove <machine>        drop a machine (lost or stolen); it cannot rejoin with its old token
  swarm invite [-minutes 60]    a new join code (on the hub machine)
  swarm dashboard               open the cluster's dashboard in a browser

Other:
  swarm hub                     run only the hub (no work on this machine)
  swarm hub --plain             a hub on a hosting service (Render), for machines on any network
  swarm connect <url>           manage a hosted hub from here (needs DCN_SECRET)
  swarm service install         start at every login (swarm up on the hub machine, else swarm node)
  swarm service remove          stop starting at login
  swarm app                     the desktop app: tray icon and window (what the installers start)
  swarm info                    what this machine offers
  swarm demo [--out pic.png]    paint a fractal picture on every machine of the swarm
  swarm imagine [-n 16] "prompt"
                                AI pictures of a prompt, painted by every machine set up for it
  swarm setup-ai                set this machine up for AI pictures (Python and a 2.5 GB model)
  swarm stress [--cpu 100] [--mem 1G] [--time 1m]
                                keep this machine busy, like a heavy program (for demos)
  swarm version

Data lives in $DCN_HOME (default: your user config folder/dcn).
`

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
			os.Args = append(os.Args, "app") // opened from a desktop icon, not a terminal
		} else {
			fmt.Print(usage)
			os.Exit(2)
		}
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "up":
		err = cmdHub(args, true)
	case "hub":
		err = cmdHub(args, false)
	case "join":
		err = cmdJoin(args)
	case "node":
		err = cmdNode(args)
	case "run":
		err = cmdRun("", args)
	case "render", "video", "sweep", "ocr":
		err = cmdRun(cmd, args)
	case "status":
		err = cmdStatus(args)
	case "app":
		err = cmdApp(args)
	case "compute":
		err = cmdCompute(args)
	case "demo":
		err = cmdDemo(args)
	case "imagine":
		err = cmdImagine(args)
	case "setup-ai":
		err = cmdSetupAI(args)
	case "stress":
		err = cmdStress(args)
	case "icons":
		err = cmdIcons(args)
	case "cancel":
		err = cmdCancel(args)
	case "remove":
		err = cmdRemove(args)
	case "invite":
		err = cmdInvite(args)
	case "service":
		err = cmdService(args)
	case "connect":
		err = cmdConnect(args)
	case "dashboard":
		err = cmdDashboard()
	case "open":
		err = cmdOpen(args)
	case "apps":
		err = cmdApps()
	case "close":
		err = cmdClose(args)
	case "info":
		err = cmdInfo()
	case "version", "-v", "--version":
		fmt.Println("SWARM AI", hub.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		err = fmt.Errorf("unknown command %q (try: swarm help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "swarm:", err)
		os.Exit(1)
	}
}

func home() string {
	if h := os.Getenv("DCN_HOME"); h != "" {
		return h
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "dcn")
}

// access is how this machine reaches the hub: node/node.json after `swarm join`, hub/access.json on
// the hub machine (admin).
type access struct {
	URLs        []string `json:"urls"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	Token       string   `json:"token"`
	HubID       string   `json:"hubID"`
	Name        string   `json:"name,omitempty"`
	CPUShare    int      `json:"cpuShare,omitempty"`
	AllowRead   []string `json:"allowRead,omitempty"` // extra folders tasks may read
	Battery     bool     `json:"battery,omitempty"`   // keep working on battery
	NoApps      bool     `json:"noApps,omitempty"`    // do not open apps for other machines
	TunnelPort  int      `json:"tunnelPort,omitempty"`
	Dashboard   string   `json:"dashboard,omitempty"`
}

// workerFlags are the settings of a machine that works for the cluster.
func workerFlags(fs *flag.FlagSet) func(*access) {
	name := fs.String("name", "", "this machine's name (default: host name)")
	cpu := fs.Int("cpu", 75, "percent of this machine's cores to offer")
	battery := fs.Bool("battery", false, "keep taking work while on battery")
	noApps := fs.Bool("no-apps", false, "do not open apps (Chrome, IDEs) for other machines")
	tport := fs.Int("tunnel-port", 7342, "port other machines use to reach apps opened here")
	var read multi
	fs.Var(&read, "allow-read", "folder tasks may read, e.g. a Python venv or tool folder (repeatable)")
	return func(a *access) {
		a.Name, a.CPUShare, a.Battery, a.NoApps, a.TunnelPort = *name, *cpu, *battery, *noApps, *tport
		for _, r := range read {
			if abs, err := filepath.Abs(r); err == nil {
				a.AllowRead = append(a.AllowRead, abs)
			}
		}
	}
}

func save(path string, v any) error {
	b, _ := json.MarshalIndent(v, "", "  ")
	os.MkdirAll(filepath.Dir(path), 0o700)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func load(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func nodeFile() string  { return filepath.Join(home(), "node", "node.json") }
func adminFile() string { return filepath.Join(home(), "hub", "access.json") }

// hubClient prefers the admin access of a hub on this machine, then this machine's joined access.
func hubClient() (*client.Client, error) {
	var a access
	if err := load(adminFile(), &a); err != nil {
		if err := load(nodeFile(), &a); err != nil {
			return nil, errors.New("this machine is not in a cluster yet: run `swarm up` or `swarm join <code>`")
		}
	}
	return client.New(a.URLs, a.Fingerprint, a.Token), nil
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func loadSecret(dir string) (auth.Secret, error) {
	if s := os.Getenv("DCN_SECRET"); s != "" { // hosted hubs keep it in the environment
		return auth.Secret(s), nil
	}
	p := filepath.Join(dir, "secret")
	if b, err := os.ReadFile(p); err == nil {
		return hex.DecodeString(string(b))
	}
	s := auth.NewSecret()
	os.MkdirAll(dir, 0o700)
	return s, os.WriteFile(p, []byte(hex.EncodeToString(s)), 0o600)
}

func cmdHub(args []string, withNode bool) error {
	fs := flag.NewFlagSet("hub", flag.ExitOnError)
	addr := fs.String("addr", ":7340", "address to listen on")
	plain := fs.Bool("plain", false, "serve plain HTTP behind a host's HTTPS (Render): listens on $PORT, secret from $DCN_SECRET")
	public := fs.String("public-url", os.Getenv("RENDER_EXTERNAL_URL"), "with --plain: the hub's public https:// address")
	worker := workerFlags(fs)
	fs.Parse(args)
	if *plain {
		if os.Getenv("DCN_SECRET") == "" || *public == "" {
			return errors.New("--plain needs DCN_SECRET set and --public-url (or RENDER_EXTERNAL_URL)")
		}
		if p := os.Getenv("PORT"); p != "" {
			*addr = ":" + p
		}
	}
	ctx, stop := signalContext()
	defer stop()
	h, err := startHub(ctx, *addr, *plain, *public)
	if err != nil {
		return err
	}
	defer h.close()
	if !*plain {
		// the dashboard for this machine's browser: plain HTTP on localhost only, so no certificate warning
		dash := ""
		if dl, err := net.Listen("tcp", "127.0.0.1:7349"); err == nil {
			ds := &http.Server{Handler: h.srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
			go ds.Serve(dl)
			go func() { <-ctx.Done(); ds.Close() }()
			dash = "http://127.0.0.1:7349"
		}
		if err := h.saveAdmin(dash); err != nil {
			return err
		}
	}
	fmt.Printf("hub %s listening on %s\n\n", h.secret.HubID(), h.urls[0])
	fmt.Printf("On each other machine run (code valid 1 hour, `swarm invite` makes another):\n\n  swarm join %s\n\n", h.srv.JoinCode(time.Hour))
	if !*plain {
		fmt.Print("Dashboard: swarm dashboard\n\n")
	}
	done := make(chan struct{})
	if withNode && !*plain {
		go func() {
			defer close(done)
			a := h.localNode()
			worker(&a)
			runNode(ctx, a, nil, nil)
		}()
	} else {
		close(done)
	}
	select {
	case <-ctx.Done():
	case err := <-h.failed:
		log.Print(err)
		stop()
	}
	<-done
	return nil
}

// hubRun is a hub serving in this process.
type hubRun struct {
	srv    *hub.Server
	secret auth.Secret
	urls   []string // how other machines reach it
	local  string   // how this machine reaches it
	fp     string
	failed chan error
	hs     *http.Server
	phone  *http.Server // plain HTTP for phones on the LAN; nil if its port was taken
}

// startHub starts the hub stored in home()/hub (made on first use) on addr. plain serves HTTP
// behind a host's HTTPS at public; otherwise it serves HTTPS with its own certificate and announces
// itself on the LAN until ctx ends.
func startHub(ctx context.Context, addr string, plain bool, public string) (*hubRun, error) {
	dir := filepath.Join(home(), "hub")
	secret, err := loadSecret(dir)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("cannot listen on %s (is a hub already running?): %w", addr, err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	var urls []string
	var cert *tlsutil.Cert
	if plain {
		urls = []string{strings.TrimRight(public, "/")}
	} else {
		ips := tlsutil.LocalIPs()
		if host, _, _ := net.SplitHostPort(addr); host != "" && host != "0.0.0.0" && host != "::" {
			ips = []string{host} // bound to one address: only that one is reachable
		}
		for _, ip := range ips {
			urls = append(urls, "https://"+net.JoinHostPort(ip, port))
		}
		if cert, err = tlsutil.LoadOrCreate(dir, append([]string{"127.0.0.1"}, ips...)); err != nil {
			ln.Close()
			return nil, err
		}
		if len(urls) == 0 {
			log.Print("no network address found: only this machine can reach the hub")
			urls = []string{"https://127.0.0.1:" + port}
		}
	}
	h := &hubRun{secret: secret, urls: urls, local: "https://127.0.0.1:" + port, failed: make(chan error, 1)}
	var phoneLn net.Listener
	var phoneURLs []string
	if cert != nil {
		h.fp = cert.Fingerprint
		// phones join over plain HTTP on the LAN: they cannot pin the hub's own certificate
		if phoneLn, err = net.Listen("tcp", envOr("DCN_PHONE_ADDR", ":7343")); err != nil {
			log.Printf("phones cannot join: %v", err)
		} else {
			pp := strconv.Itoa(phoneLn.Addr().(*net.TCPAddr).Port)
			for _, ip := range tlsutil.LocalIPs() {
				if net.ParseIP(ip).To4() != nil {
					phoneURLs = append(phoneURLs, "http://"+net.JoinHostPort(ip, pp)+"/p")
				}
			}
		}
	}
	if h.srv, err = hub.NewServer(hub.Config{Dir: dir, Secret: secret, URLs: urls, Fingerprint: h.fp, Web: web.Handler(), PhoneURLs: phoneURLs}); err != nil {
		ln.Close()
		if phoneLn != nil {
			phoneLn.Close()
		}
		return nil, err
	}
	if phoneLn != nil {
		h.phone = &http.Server{Handler: h.srv.PhoneHandler(web.Phone()), ReadHeaderTimeout: 10 * time.Second}
		go h.phone.Serve(phoneLn)
	}
	go h.srv.Run(ctx)
	h.hs = &http.Server{Handler: h.srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	serve := func() error { return h.hs.Serve(ln) }
	if cert != nil {
		h.hs.TLSConfig = cert.ServerConfig()
		serve = func() error { return h.hs.ServeTLS(ln, "", "") }
		if p, err := strconv.Atoi(port); err == nil {
			go discover.Announce(ctx, secret.HubID(), p)
		}
	}
	go func() {
		if err := serve(); err != nil && err != http.ErrServerClosed {
			h.failed <- err
		}
	}()
	return h, nil
}

func (h *hubRun) saveAdmin(dashboard string) error {
	return save(adminFile(), access{URLs: []string{h.local}, Fingerprint: h.fp, Token: h.secret.AdminToken(), HubID: h.secret.HubID(), Dashboard: dashboard})
}

// localNode is the access for the worker that runs next to the hub.
func (h *hubRun) localNode() access {
	return access{URLs: []string{h.local}, Fingerprint: h.fp, Token: h.secret.NodeToken("local"), HubID: h.secret.HubID()}
}

func (h *hubRun) close() {
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.hs.Shutdown(shut)
	if h.phone != nil {
		h.phone.Shutdown(shut)
	}
	h.srv.Close()
}

// cmdConnect makes this machine the admin of a hosted hub, using the hub's secret.
func cmdConnect(args []string) error {
	if len(args) != 1 || os.Getenv("DCN_SECRET") == "" {
		return errors.New("usage: DCN_SECRET=<the hub's secret> swarm connect https://your-hub.onrender.com")
	}
	secret := auth.Secret(os.Getenv("DCN_SECRET"))
	u := strings.TrimRight(args[0], "/")
	c := client.New([]string{u}, "", secret.AdminToken())
	if _, err := c.Nodes(); err != nil {
		return fmt.Errorf("%s did not accept this secret: %w", u, err)
	}
	if err := save(adminFile(), access{URLs: []string{u}, Token: secret.AdminToken(), HubID: secret.HubID(), Dashboard: u}); err != nil {
		return err
	}
	code, err := c.Invite(60)
	if err != nil {
		return err
	}
	fmt.Printf("connected to hub %s as its admin.\n\nOn each machine that should work for it run:\n\n  swarm join %s\n", secret.HubID(), code)
	return nil
}

func cmdDashboard() error {
	var a access
	if err := load(adminFile(), &a); err != nil {
		if err := load(nodeFile(), &a); err != nil {
			return errors.New("this machine is not in a cluster yet: run `swarm up` or `swarm join <code>`")
		}
	}
	base := a.Dashboard
	if base == "" {
		base = a.URLs[0]
	}
	u := base + "/#token=" + url.QueryEscape(a.Token)
	fmt.Println("dashboard:", base)
	argv := apps.OpenURL(u)
	if err := exec.Command(argv[0], argv[1:]...).Start(); err != nil {
		fmt.Println("open this in a browser:", u)
	}
	return nil
}

func cmdJoin(args []string) error {
	fs := flag.NewFlagSet("join", flag.ExitOnError)
	worker := workerFlags(fs)
	fs.Parse(args)
	if fs.NArg() != 1 {
		return errors.New("usage: swarm join <code>")
	}
	j, err := auth.DecodeJoin(fs.Arg(0))
	if err != nil {
		return err
	}
	var a access
	worker(&a)
	info := hwinfo.Static(a.Name, a.CPUShare, nil)
	res, err := client.New(j.URLs, j.Fingerprint, "").Join(j.Invite, info)
	if err != nil {
		return err
	}
	a.URLs, a.Fingerprint, a.Token, a.HubID = j.URLs, j.Fingerprint, res.Token, res.HubID
	if err := save(nodeFile(), a); err != nil {
		return err
	}
	fmt.Printf("joined hub %s as %s; working for it now (Ctrl+C to stop, `swarm node` to start again)\n", res.HubID, info.Name)
	ctx, stop := signalContext()
	defer stop()
	runNode(ctx, a, nil, nil)
	return nil
}

func cmdNode(args []string) error {
	var a access
	if err := load(nodeFile(), &a); err != nil {
		return errors.New("this machine has not joined a cluster: run `swarm join <code>` first")
	}
	ctx, stop := signalContext()
	defer stop()
	runNode(ctx, a, nil, nil)
	return nil
}

// runNode works for the hub until ctx ends. hold, if set, decides when the machine takes no new
// tasks; by default that is while it runs on battery, unless a.Battery.
func runNode(ctx context.Context, a access, hold func(onBattery bool) bool, live *liveNode) {
	if hold == nil {
		if !a.Battery {
			log.Print("on battery this machine finishes its tasks but takes no new ones (--battery changes that)")
		}
		hold = func(onBattery bool) bool { return onBattery && !a.Battery }
	}
	if a.CPUShare <= 0 || a.CPUShare > 100 {
		a.CPUShare = 75
	}
	tools := hwinfo.Tools()
	if t, ok := imagegenTool(); ok {
		tools = append(tools, t)
		a.AllowRead = append(a.AllowRead, imagineDir()) // tasks read the model and the Python packages
	}
	info := hwinfo.Static(a.Name, a.CPUShare, tools)
	info.Version = hub.Version
	for _, t := range tools {
		log.Printf("found %s: %s", t.Name, t.Version)
	}
	for _, g := range info.GPUs {
		log.Printf("found GPU: %s", g.Name)
	}
	log.Printf("tasks are confined by: %s", sandbox.Level())
	tun, start := hostApps(ctx, a, &info)
	node.Run(ctx, node.Config{
		Dir: filepath.Join(home(), "node"), HubURLs: a.URLs, Fingerprint: a.Fingerprint, Token: a.Token,
		Info:   func() api.NodeInfo { hwinfo.Refresh(&info); live.setInfo(info); return info },
		OnTask: live.task,
		Paused: func() bool { return hold(info.OnBattery) },
		Exec: func(ctx context.Context, sp sandbox.Spec) (int, error) {
			sp.AllowRead = append(sp.AllowRead, a.AllowRead...)
			sp.Env = append(sp.Env, "DCN_IMAGEGEN="+imagineDir())
			return sandbox.Run(ctx, sp)
		},
		Logf: log.Printf,
		OnClient: func(c *client.Client) {
			go discover.Listen(ctx, a.HubID, func(u string) {
				if !slices.Contains(a.URLs, u) {
					log.Printf("heard the hub at %s", u)
					c.SetURLs(append([]string{u}, a.URLs...))
				}
			})
		},
		StartApp: start,
		Tunnel:   tun,
	})
}

// hostApps lets this machine open apps for others: it finds installed apps and a display server,
// and listens for direct tunnel connections (the hub relay works without it).
func hostApps(ctx context.Context, a access, info *api.NodeInfo) (*tunnel.Server, func(context.Context, string) (*node.App, error)) {
	if a.NoApps {
		return nil, nil
	}
	display := apps.Display()
	info.Apps = apps.Installed() // reported even without a display, so `swarm open` can say what is missing
	if display == "" {
		log.Printf("not hosting apps: %s", apps.Why())
		return nil, nil
	}
	info.Display = display
	log.Printf("hosting apps through %s: %s", display, strings.Join(info.Apps, ", "))
	tun := tunnel.NewServer()
	dir := filepath.Join(home(), "node")
	cert, err := tlsutil.LoadOrCreate(filepath.Join(dir, "tunnel"), tlsutil.LocalIPs())
	if err == nil {
		port := a.TunnelPort
		if port == 0 {
			port = 7342
		}
		ln, err := tls.Listen("tcp", fmt.Sprintf(":%d", port), cert.ServerConfig())
		if err != nil {
			log.Printf("no direct links for apps (apps still work through the hub): %v", err)
		} else {
			go func() { <-ctx.Done(); ln.Close() }()
			go tun.Serve(ln)
			info.TunnelFP = cert.Fingerprint
			for _, ip := range tlsutil.LocalIPs() {
				info.Addrs = append(info.Addrs, net.JoinHostPort(ip, strconv.Itoa(port)))
			}
		}
	}
	return tun, apps.Starter(display, filepath.Join(dir, "apps"))
}

func cmdInvite(args []string) error {
	fs := flag.NewFlagSet("invite", flag.ExitOnError)
	minutes := fs.Int("minutes", 60, "how long the code works")
	fs.Parse(args)
	var a access
	if err := load(adminFile(), &a); err != nil {
		return errors.New("run this on the hub machine (where `swarm up` runs)")
	}
	code, err := client.New(a.URLs, a.Fingerprint, a.Token).Invite(*minutes)
	if err != nil {
		return err
	}
	fmt.Printf("swarm join %s\n", code)
	return nil
}

func cmdInfo() error {
	tools := hwinfo.Tools()
	if t, ok := imagegenTool(); ok {
		tools = append(tools, t)
	}
	info := hwinfo.Static("", 75, tools)
	hwinfo.Refresh(&info)
	b, _ := json.MarshalIndent(info, "", "  ")
	fmt.Println(string(b))
	return nil
}

func cmdService(args []string) error {
	if len(args) != 1 || (args[0] != "install" && args[0] != "remove") {
		return errors.New("usage: swarm service install | remove")
	}
	if args[0] == "remove" {
		if err := service.Remove(); err != nil {
			return err
		}
		fmt.Println("swarm no longer starts at login")
		return nil
	}
	run := []string{"node"}
	if _, err := os.Stat(filepath.Join(home(), "hub", "secret")); err == nil {
		run = []string{"up"} // this machine is the hub
	} else if _, err := os.Stat(nodeFile()); err != nil {
		return errors.New("join a cluster first (swarm join <code>), or start a hub (swarm up)")
	}
	msg, err := service.Install(run)
	if err != nil {
		return err
	}
	fmt.Printf("swarm %s now starts at every login: %s\n", run[0], msg)
	return nil
}

func cmdRemove(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: swarm remove <machine>")
	}
	c, err := hubClient()
	if err != nil {
		return err
	}
	nodes, err := c.Nodes()
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.ID == args[0] || n.Info.Name == args[0] {
			if err := c.RemoveNode(n.ID); err != nil {
				return err
			}
			fmt.Printf("removed %s; it cannot connect again unless it joins with a new code\n", args[0])
			return nil
		}
	}
	return fmt.Errorf("no machine named %s", args[0])
}

// cmdIcons writes the app icon files the installers need into a folder.
func cmdIcons(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: swarm icons <folder>")
	}
	for name, b := range map[string][]byte{"swarm-ai.png": appicon.PNG(256), "swarm-ai.ico": appicon.ICO(), "swarm-ai.icns": appicon.ICNS()} {
		if err := os.WriteFile(filepath.Join(args[0], name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
