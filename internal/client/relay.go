package client

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"dcn/internal/api"
)

func (c *Client) OpenSession(req api.SessionRequest) (api.SessionView, error) {
	var v api.SessionView
	err := c.do(context.Background(), "POST", "/api/sessions", jsonBody(req), &v)
	return v, err
}

func (c *Client) Session(id string) (api.SessionView, error) {
	var v api.SessionView
	err := c.do(context.Background(), "GET", "/api/sessions/"+url.PathEscape(id), nil, &v)
	return v, err
}

func (c *Client) Sessions() ([]api.SessionView, error) {
	var v []api.SessionView
	err := c.do(context.Background(), "GET", "/api/sessions", nil, &v)
	return v, err
}

func (c *Client) CloseSession(id string) error {
	return c.do(context.Background(), "DELETE", "/api/sessions/"+url.PathEscape(id), nil, nil)
}

// Relay opens a raw connection to a session's app through the hub (for the viewer).
func (c *Client) Relay(ctx context.Context, session string) (net.Conn, error) {
	return c.RelayAs(ctx, session, "")
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// RelayAs opens the hub relay; the worker passes the connection ID it was asked to answer. The
// relay is an HTTP/1.1 upgrade that hosting proxies accept as a WebSocket; after it, bytes flow raw.
func (c *Client) RelayAs(ctx context.Context, session, conn string) (net.Conn, error) {
	c.mu.Lock()
	urls := append([]string(nil), c.urls...)
	c.mu.Unlock()
	cfg := c.hc.Transport.(*http.Transport).TLSClientConfig.Clone()
	cfg.NextProtos = []string{"http/1.1"}
	var lastErr error
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		host, nd := u.Host, &net.Dialer{Timeout: 10 * time.Second}
		var nc net.Conn
		if u.Scheme == "http" {
			if u.Port() == "" {
				host = net.JoinHostPort(u.Hostname(), "80")
			}
			nc, err = nd.DialContext(ctx, "tcp", host)
		} else {
			if u.Port() == "" {
				host = net.JoinHostPort(u.Hostname(), "443")
			}
			cfg.ServerName = u.Hostname()
			nc, err = (&tls.Dialer{NetDialer: nd, Config: cfg}).DialContext(ctx, "tcp", host)
		}
		if err != nil {
			lastErr = err
			continue
		}
		key := make([]byte, 16)
		rand.Read(key)
		path := "/api/relay/" + url.PathEscape(session)
		if conn != "" {
			path += "?conn=" + url.QueryEscape(conn)
		}
		fmt.Fprintf(nc, "GET %s HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n",
			strings.TrimRight(u.Path, "/")+path, u.Host, c.token, base64.StdEncoding.EncodeToString(key))
		nc.SetReadDeadline(time.Now().Add(30 * time.Second))
		br := bufio.NewReader(nc)
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			nc.Close()
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			var e struct{ Error string }
			decodeLimited(resp, &e)
			nc.Close()
			if e.Error == "" {
				e.Error = resp.Status
			}
			return nil, &APIError{resp.StatusCode, e.Error}
		}
		nc.SetReadDeadline(time.Time{})
		return bufConn{nc, br}, nil
	}
	return nil, fmt.Errorf("cannot reach the hub relay: %w", lastErr)
}
