// dcn links your machines into one private compute cluster. See README.md.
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

const usage = `dcn links your machines into one private compute cluster.

Start here (on the machine that coordinates):
  dcn up                      run the hub and offer this machine's CPU/GPU; prints a join code
On every other machine:
  dcn join <code>             join the cluster and start working for it
  dcn node                    start working again later (after a restart)

Run work:
  dcn run [flags] -- <command> [args]    one task per item; see "dcn run -h"
  dcn render scene.blend --frames 1-250 [--chunk 10] [--gpu]    Blender frames
  dcn video --files 'clips/*.mov' [--gpu]                       ffmpeg to MP4
  dcn sweep train.py --values 0.1,0.01 [--gpu]                  a script per value
  dcn ocr --files 'scans/*.png' [--lang eng]                    Tesseract, merged text
  dcn open <app> [--on machine]           run an app (chrome, code, idea...) on an idle
                                          machine; its window shows here
  dcn apps                    which machines offer which apps
  dcn close <session>         close a remote app
  dcn status [job]            machines, jobs and apps, or one job in detail
  dcn cancel <job>            stop a job
  dcn remove <machine>        drop a machine (lost or stolen); it cannot rejoin with its old token
  dcn invite [-minutes 60]    a new join code (on the hub machine)
  dcn dashboard               open the cluster's dashboard in a browser

Other:
  dcn hub                     run only the hub (no work on this machine)
  dcn hub --plain             a hub on a hosting service (Render), for machines on any network
  dcn connect <url>           manage a hosted hub from here (needs DCN_SECRET)
  dcn service install         start at every login (dcn up on the hub machine, else dcn node)
  dcn service remove          stop starting at login
  dcn info                    what this machine offers
  dcn version

Data lives in $DCN_HOME (default: your user config folder/dcn).
`

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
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
		fmt.Println("dcn", hub.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		err = fmt.Errorf("unknown command %q (try: dcn help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dcn:", err)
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

// access is how this machine reaches the hub: node/node.json after `dcn join`, hub/access.json on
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
			return nil, errors.New("this machine is not in a cluster yet: run `dcn up` or `dcn join <code>`")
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
	dir := filepath.Join(home(), "hub")
	if *plain {
		if os.Getenv("DCN_SECRET") == "" || *public == "" {
			return errors.New("--plain needs DCN_SECRET set and --public-url (or RENDER_EXTERNAL_URL)")
		}
		if p := os.Getenv("PORT"); p != "" {
			*addr = ":" + p
		}
	}
	secret, err := loadSecret(dir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("cannot listen on %s (is a hub already running?): %w", *addr, err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	var urls []string
	var cert *tlsutil.Cert
	if *plain {
		urls = []string{strings.TrimRight(*public, "/")}
	} else {
		ips := tlsutil.LocalIPs()
		if host, _, _ := net.SplitHostPort(*addr); host != "" && host != "0.0.0.0" && host != "::" {
			ips = []string{host} // bound to one address: only that one is reachable
		}
		for _, ip := range ips {
			urls = append(urls, "https://"+net.JoinHostPort(ip, port))
		}
		if cert, err = tlsutil.LoadOrCreate(dir, append([]string{"127.0.0.1"}, ips...)); err != nil {
			return err
		}
		if len(urls) == 0 {
			log.Print("no network address found: only this machine can reach the hub")
			urls = []string{"https://127.0.0.1:" + port}
		}
	}
	fp := ""
	if cert != nil {
		fp = cert.Fingerprint
	}
	srv, err := hub.NewServer(hub.Config{Dir: dir, Secret: secret, URLs: urls, Fingerprint: fp, Web: web.Handler()})
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	go srv.Run(ctx)
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	serve := func() error { return hs.Serve(ln) }
	local := []string{"https://127.0.0.1:" + port}
	if cert != nil {
		hs.TLSConfig = cert.ServerConfig()
		serve = func() error { return hs.ServeTLS(ln, "", "") }
		if p, err := strconv.Atoi(port); err == nil {
			go discover.Announce(ctx, secret.HubID(), p)
		}
		// the dashboard for this machine's browser: plain HTTP on localhost only, so no certificate warning
		dash := ""
		if dl, err := net.Listen("tcp", "127.0.0.1:7349"); err == nil {
			ds := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
			go ds.Serve(dl)
			go func() { <-ctx.Done(); ds.Close() }()
			dash = "http://127.0.0.1:7349"
		}
		if err := save(adminFile(), access{URLs: local, Fingerprint: fp, Token: secret.AdminToken(), HubID: secret.HubID(), Dashboard: dash}); err != nil {
			return err
		}
	}
	go func() {
		if err := serve(); err != nil && err != http.ErrServerClosed {
			log.Print(err)
			stop()
		}
	}()
	fmt.Printf("hub %s listening on %s\n\n", secret.HubID(), urls[0])
	fmt.Printf("On each other machine run (code valid 1 hour, `dcn invite` makes another):\n\n  dcn join %s\n\n", srv.JoinCode(time.Hour))
	if cert != nil {
		fmt.Print("Dashboard: dcn dashboard\n\n")
	}
	done := make(chan struct{})
	if withNode && cert != nil {
		go func() {
			defer close(done)
			a := access{URLs: local, Fingerprint: fp, Token: secret.NodeToken("local"), HubID: secret.HubID()}
			worker(&a)
			runNode(ctx, a)
		}()
	} else {
		close(done)
	}
	<-ctx.Done()
	<-done
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hs.Shutdown(shut)
	return srv.Close()
}

// cmdConnect makes this machine the admin of a hosted hub, using the hub's secret.
func cmdConnect(args []string) error {
	if len(args) != 1 || os.Getenv("DCN_SECRET") == "" {
		return errors.New("usage: DCN_SECRET=<the hub's secret> dcn connect https://your-hub.onrender.com")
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
	fmt.Printf("connected to hub %s as its admin.\n\nOn each machine that should work for it run:\n\n  dcn join %s\n", secret.HubID(), code)
	return nil
}

func cmdDashboard() error {
	var a access
	if err := load(adminFile(), &a); err != nil {
		if err := load(nodeFile(), &a); err != nil {
			return errors.New("this machine is not in a cluster yet: run `dcn up` or `dcn join <code>`")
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
		return errors.New("usage: dcn join <code>")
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
	fmt.Printf("joined hub %s as %s; working for it now (Ctrl+C to stop, `dcn node` to start again)\n", res.HubID, info.Name)
	ctx, stop := signalContext()
	defer stop()
	runNode(ctx, a)
	return nil
}

func cmdNode(args []string) error {
	var a access
	if err := load(nodeFile(), &a); err != nil {
		return errors.New("this machine has not joined a cluster: run `dcn join <code>` first")
	}
	ctx, stop := signalContext()
	defer stop()
	runNode(ctx, a)
	return nil
}

func runNode(ctx context.Context, a access) {
	if a.CPUShare <= 0 || a.CPUShare > 100 {
		a.CPUShare = 75
	}
	tools := hwinfo.Tools()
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
	if !a.Battery {
		log.Print("on battery this machine finishes its tasks but takes no new ones (--battery changes that)")
	}
	node.Run(ctx, node.Config{
		Dir: filepath.Join(home(), "node"), HubURLs: a.URLs, Fingerprint: a.Fingerprint, Token: a.Token,
		Info:   func() api.NodeInfo { hwinfo.Refresh(&info); return info },
		Paused: func() bool { return info.OnBattery && !a.Battery },
		Exec: func(ctx context.Context, sp sandbox.Spec) (int, error) {
			sp.AllowRead = append(sp.AllowRead, a.AllowRead...)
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
	info.Apps = apps.Installed() // reported even without a display, so `dcn open` can say what is missing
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
		return errors.New("run this on the hub machine (where `dcn up` runs)")
	}
	code, err := client.New(a.URLs, a.Fingerprint, a.Token).Invite(*minutes)
	if err != nil {
		return err
	}
	fmt.Printf("dcn join %s\n", code)
	return nil
}

func cmdInfo() error {
	info := hwinfo.Static("", 75, hwinfo.Tools())
	hwinfo.Refresh(&info)
	b, _ := json.MarshalIndent(info, "", "  ")
	fmt.Println(string(b))
	return nil
}

func cmdService(args []string) error {
	if len(args) != 1 || (args[0] != "install" && args[0] != "remove") {
		return errors.New("usage: dcn service install | remove")
	}
	if args[0] == "remove" {
		if err := service.Remove(); err != nil {
			return err
		}
		fmt.Println("dcn no longer starts at login")
		return nil
	}
	run := []string{"node"}
	if _, err := os.Stat(filepath.Join(home(), "hub", "secret")); err == nil {
		run = []string{"up"} // this machine is the hub
	} else if _, err := os.Stat(nodeFile()); err != nil {
		return errors.New("join a cluster first (dcn join <code>), or start a hub (dcn up)")
	}
	msg, err := service.Install(run)
	if err != nil {
		return err
	}
	fmt.Printf("dcn %s now starts at every login: %s\n", run[0], msg)
	return nil
}

func cmdRemove(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: dcn remove <machine>")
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
