// Package tunnel carries a remote app's display connection (Xpra, RDP, VNC) between the machine
// showing it and the machine running it. The display server listens only on the worker's own
// localhost; a connection reaches it only by first sending the session's token. Connections come
// directly over TLS (same LAN, or Tailscale) or through the hub's relay.
package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"dcn/internal/tlsutil"
)

const helloPrefix = "DCN1 "

// Hello sends the token that opens a tunnel; it is the first thing on every tunnel connection.
func Hello(c net.Conn, token string) error {
	_, err := io.WriteString(c, helloPrefix+token+"\n")
	return err
}

type Server struct {
	mu      sync.Mutex
	targets map[string]string // token -> host:port on the worker
}

func NewServer() *Server { return &Server{targets: map[string]string{}} }

func (s *Server) Add(token, target string) {
	s.mu.Lock()
	s.targets[token] = target
	s.mu.Unlock()
}

func (s *Server) Remove(token string) {
	s.mu.Lock()
	delete(s.targets, token)
	s.mu.Unlock()
}

// Serve accepts direct connections (ln is a TLS listener).
func (s *Server) Serve(ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.Handle(c)
	}
}

// Handle reads the token from c and joins c to the token's target.
func (s *Server) Handle(c net.Conn) {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(15 * time.Second))
	br := bufio.NewReader(io.LimitReader(c, 256))
	line, err := br.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, helloPrefix) {
		return
	}
	s.mu.Lock()
	target := s.targets[strings.TrimSpace(strings.TrimPrefix(line, helloPrefix))]
	s.mu.Unlock()
	if target == "" {
		return
	}
	c.SetReadDeadline(time.Time{})
	t, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return
	}
	defer t.Close()
	if n := br.Buffered(); n > 0 { // bytes the viewer sent right after the hello
		b, _ := br.Peek(n)
		t.Write(b)
	}
	Pipe(c, t)
}

// Pipe copies both ways until either side closes.
func Pipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			dst.Close()
		}
		done <- struct{}{}
	}
	go cp(a, b)
	go cp(b, a)
	<-done
	<-done
	a.Close()
	b.Close()
}

// DialDirect tries the worker's addresses at once and keeps the first that answers with the right
// certificate, then sends the token.
func DialDirect(ctx context.Context, addrs []string, fingerprint, token string) (net.Conn, error) {
	if len(addrs) == 0 || fingerprint == "" {
		return nil, errors.New("no direct route to the worker")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res, len(addrs))
	for _, a := range addrs {
		go func(a string) {
			d := tls.Dialer{Config: tlsutil.ClientConfig(fingerprint)}
			c, err := d.DialContext(ctx, "tcp", a)
			ch <- res{c, err}
		}(a)
	}
	var lastErr error
	var got net.Conn
	for range addrs {
		r := <-ch
		switch {
		case r.err != nil:
			lastErr = r.err
		case got == nil:
			got = r.c
			cancel()
		default:
			r.c.Close()
		}
	}
	if got == nil {
		return nil, fmt.Errorf("no direct route to the worker: %w", lastErr)
	}
	if err := Hello(got, token); err != nil {
		got.Close()
		return nil, err
	}
	return got, nil
}
