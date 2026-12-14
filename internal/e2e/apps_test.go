package e2e

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"dcn/internal/api"
	"dcn/internal/client"
	"dcn/internal/node"
	"dcn/internal/sandbox"
	"dcn/internal/tlsutil"
	"dcn/internal/tunnel"
)

// appWorker is a machine offering "echoapp": its "display server" answers "echo <line>".
func appWorker(t *testing.T, h *hubProc, stopped *atomic.Int32) {
	t.Helper()
	cert, _ := tlsutil.LoadOrCreate(t.TempDir(), nil)
	tun := tunnel.NewServer()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cert.ServerConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go tun.Serve(ln)
	info := machine("apphost")
	info.Apps, info.Display, info.Addrs, info.TunnelFP = []string{"echoapp"}, "test", []string{ln.Addr().String()}, cert.Fingerprint
	res, err := client.New([]string{h.url}, h.fp, "").Join(secret.NewInvite(time.Hour, time.Now()), info)
	if err != nil {
		t.Fatal(err)
	}
	start := func(ctx context.Context, app string) (*node.App, error) {
		l, _ := net.Listen("tcp", "127.0.0.1:0")
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					line, _ := bufio.NewReader(c).ReadString('\n')
					c.Write([]byte("echo " + line))
				}()
			}
		}()
		done := make(chan error, 1)
		return &node.App{Target: l.Addr().String(), Display: "test", Done: done,
			Stop: func() { stopped.Add(1); l.Close(); done <- nil }}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cfg := node.Config{Dir: t.TempDir(), HubURLs: []string{h.url}, Fingerprint: h.fp, Token: res.Token,
		Info: func() api.NodeInfo { return info }, Exec: sandbox.Run, RetryEvery: 200 * time.Millisecond, StartApp: start, Tunnel: tun}
	done := make(chan struct{})
	go func() { node.Run(ctx, cfg); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func echo(t *testing.T, c net.Conn) string {
	t.Helper()
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte("hello\n"))
	l, _ := bufio.NewReader(c).ReadString('\n')
	return l
}

func waitSession(t *testing.T, c *client.Client, id, state string) api.SessionView {
	t.Helper()
	for i := 0; i < 100; i++ {
		v, err := c.Session(id)
		if err == nil && v.State == state {
			return v
		}
		time.Sleep(100 * time.Millisecond)
	}
	v, _ := c.Session(id)
	t.Fatalf("session %s never %s: %+v", id, state, v)
	return v
}

func TestRemoteAppOverRelayAndDirect(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	var stopped atomic.Int32
	appWorker(t, h, &stopped)
	c := admin(h)
	time.Sleep(300 * time.Millisecond)
	v, err := c.OpenSession(api.SessionRequest{App: "echoapp"})
	if err != nil {
		t.Fatal(err)
	}
	v = waitSession(t, c, v.ID, "running")
	if v.Node != "apphost" || v.Display != "test" {
		t.Fatalf("%+v", v)
	}
	rc, err := c.Relay(context.Background(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	tunnel.Hello(rc, v.Token)
	if got := echo(t, rc); got != "echo hello\n" {
		t.Fatalf("relay: %q", got)
	}
	dc, err := tunnel.DialDirect(context.Background(), v.Addrs, v.Fingerprint, v.Token)
	if err != nil {
		t.Fatal(err)
	}
	if got := echo(t, dc); got != "echo hello\n" {
		t.Fatalf("direct: %q", got)
	}
	bad, err := c.Relay(context.Background(), v.ID)
	if err == nil {
		tunnel.Hello(bad, "wrong-token")
		if got := echo(t, bad); got != "" {
			t.Fatalf("relay with a wrong token reached the app: %q", got)
		}
	}
	if err := c.CloseSession(v.ID); err != nil {
		t.Fatal(err)
	}
	waitSession(t, c, v.ID, "ended")
	if stopped.Load() != 1 {
		t.Fatalf("app stopped %d times", stopped.Load())
	}
}

func TestOpenUnknownAppSaysSo(t *testing.T) {
	h := startHub(t, t.TempDir(), "127.0.0.1:0")
	if _, err := admin(h).OpenSession(api.SessionRequest{App: "gimp"}); err == nil {
		t.Fatal("opened an app nobody has")
	}
}
