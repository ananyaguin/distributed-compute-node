package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"

	"dcn/internal/tlsutil"
)

func echoServer(t *testing.T) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := bufio.NewReader(c)
				l, _ := b.ReadString('\n')
				c.Write([]byte("echo " + l))
			}()
		}
	}()
	return ln.Addr().String()
}

func worker(t *testing.T) (*Server, string, string) {
	cert, err := tlsutil.LoadOrCreate(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cert.ServerConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go s.Serve(ln)
	return s, ln.Addr().String(), cert.Fingerprint
}

func roundTrip(c net.Conn) string {
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	c.Write([]byte("hi\n"))
	l, _ := bufio.NewReader(c).ReadString('\n')
	return l
}

func TestDirectTunnelReachesTheTarget(t *testing.T) {
	s, addr, fp := worker(t)
	s.Add("tok1", echoServer(t))
	c, err := DialDirect(context.Background(), []string{"10.255.255.1:1", addr}, fp, "tok1")
	if err != nil {
		t.Fatal(err)
	}
	if got := roundTrip(c); got != "echo hi\n" {
		t.Fatalf("got %q", got)
	}
}

func TestWrongTokenOrRemovedTokenIsRefused(t *testing.T) {
	s, addr, fp := worker(t)
	s.Add("tok1", echoServer(t))
	c, err := DialDirect(context.Background(), []string{addr}, fp, "nope")
	if err == nil {
		if got := roundTrip(c); got != "" {
			t.Fatalf("wrong token got through: %q", got)
		}
	}
	s.Remove("tok1")
	c, err = DialDirect(context.Background(), []string{addr}, fp, "tok1")
	if err == nil {
		if got := roundTrip(c); got != "" {
			t.Fatalf("removed token got through: %q", got)
		}
	}
}

func TestDirectTunnelChecksTheWorkerCertificate(t *testing.T) {
	s, addr, _ := worker(t)
	s.Add("tok1", echoServer(t))
	if _, err := DialDirect(context.Background(), []string{addr}, "00ff", "tok1"); err == nil {
		t.Fatal("connected to a worker with the wrong certificate")
	}
}

func TestHandleServesAnyConnection(t *testing.T) {
	s := NewServer()
	s.Add("tok2", echoServer(t))
	a, b := net.Pipe()
	go s.Handle(b)
	if err := Hello(a, "tok2"); err != nil {
		t.Fatal(err)
	}
	if got := roundTrip(a); got != "echo hi\n" {
		t.Fatalf("got %q", got)
	}
}
