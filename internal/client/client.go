// Package client talks to a hub over HTTPS. It tries each known hub address in turn, so a machine
// keeps working when a laptop hub moves between networks.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"dcn/internal/api"
	"dcn/internal/blob"
	"dcn/internal/tlsutil"
)

type Client struct {
	urls  []string
	token string
	hc    *http.Client
	mu    sync.Mutex
	cur   int
}

func New(urls []string, fingerprint, token string) *Client {
	// a short dial timeout: a machine away from home tries the hub's LAN address before its Tailscale one
	tr := &http.Transport{TLSClientConfig: tlsutil.ClientConfig(fingerprint), ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 8,
		DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second}
	return &Client{urls: urls, token: token, hc: &http.Client{Transport: tr}}
}

// SetURLs replaces the hub addresses (LAN discovery found the hub somewhere new).
func (c *Client) SetURLs(urls []string) {
	c.mu.Lock()
	c.urls, c.cur = urls, 0
	c.mu.Unlock()
}

func (c *Client) URL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.urls[c.cur]
}

// Proxy forwards a request to the hub with this machine's token, for the app's own window.
func (c *Client) Proxy() http.Handler {
	return &httputil.ReverseProxy{Transport: c.hc.Transport, Rewrite: func(r *httputil.ProxyRequest) {
		u, err := url.Parse(c.URL())
		if err != nil {
			return
		}
		r.SetURL(u)
		r.Out.Header.Del("Cookie")
		r.Out.Header.Set("Authorization", "Bearer "+c.token)
	}}
}

// APIError is an error the hub answered with.
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string { return e.Msg }

type body func() (io.Reader, int64, error)

func jsonBody(v any) body {
	b, err := json.Marshal(v)
	return func() (io.Reader, int64, error) { return bytes.NewReader(b), int64(len(b)), err }
}

// do sends a request to the current hub address and, if the hub cannot be reached, to the others.
func (c *Client) do(ctx context.Context, method, path string, b body, out any) error {
	c.mu.Lock()
	urls, start := c.urls, c.cur
	c.mu.Unlock()
	var lastErr error
	for i := range urls {
		k := (start + i) % len(urls)
		var rd io.Reader
		var n int64
		if b != nil {
			var err error
			if rd, n, err = b(); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(urls[k], "/")+path, rd)
		if err != nil {
			return err
		}
		if b != nil {
			req.ContentLength = n
			req.Header.Set("Content-Type", "application/json")
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := c.hc.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
			continue
		}
		c.mu.Lock()
		c.cur = k
		c.mu.Unlock()
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			var e struct{ Error string }
			json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
			if e.Error == "" {
				e.Error = resp.Status
			}
			return &APIError{resp.StatusCode, e.Error}
		}
		switch o := out.(type) {
		case nil:
			io.Copy(io.Discard, resp.Body)
			return nil
		case io.Writer:
			_, err := io.Copy(o, resp.Body)
			return err
		default:
			return json.NewDecoder(resp.Body).Decode(out)
		}
	}
	return fmt.Errorf("cannot reach the hub: %w", lastErr)
}

func (c *Client) Join(invite string, info api.NodeInfo) (api.JoinResponse, error) {
	var r api.JoinResponse
	err := c.do(context.Background(), "POST", "/api/join", jsonBody(api.JoinRequest{Invite: invite, Info: info}), &r)
	return r, err
}

func (c *Client) PollCtx(ctx context.Context, req api.PollRequest, wait time.Duration) (api.PollResponse, error) {
	var r api.PollResponse
	err := c.do(ctx, "POST", fmt.Sprintf("/api/node/poll?wait=%.1f", wait.Seconds()), jsonBody(req), &r)
	return r, err
}

func (c *Client) Poll(req api.PollRequest, wait time.Duration) (api.PollResponse, error) {
	return c.PollCtx(context.Background(), req, wait)
}

func (c *Client) ReportCtx(ctx context.Context, res api.Result) (string, error) {
	var r struct{ Status string }
	err := c.do(ctx, "POST", "/api/node/result", jsonBody(res), &r)
	return r.Status, err
}

func (c *Client) Report(res api.Result) (string, error) {
	return c.ReportCtx(context.Background(), res)
}

// Upload sends a file to the hub unless the hub already has its content.
func (c *Client) Upload(ctx context.Context, path, name string) (api.File, error) {
	sha, size, err := blob.HashFile(path)
	if err != nil {
		return api.File{}, err
	}
	f := api.File{Name: name, SHA: sha, Size: size}
	if c.do(ctx, "HEAD", "/api/blobs/"+sha, nil, nil) == nil {
		return f, nil
	}
	err = c.do(ctx, "PUT", "/api/blobs/"+sha, func() (io.Reader, int64, error) {
		fh, err := os.Open(path)
		return fh, size, err // closed by the HTTP client
	}, nil)
	return f, err
}

// Fetch puts a hub file into a local store.
func (c *Client) Fetch(ctx context.Context, sha string, st blob.Store) error {
	if st.Has(sha) {
		return nil
	}
	pr, pw := io.Pipe()
	errc := make(chan error, 1)
	go func() {
		_, err := st.Put(pr, sha, 1<<40)
		pr.CloseWithError(err)
		errc <- err
	}()
	err := c.do(ctx, "GET", "/api/blobs/"+sha, nil, pw)
	pw.CloseWithError(err)
	if perr := <-errc; err == nil {
		err = perr
	}
	return err
}

func (c *Client) Submit(sp api.JobSpec) (string, error) {
	var r struct{ ID string }
	err := c.do(context.Background(), "POST", "/api/jobs", jsonBody(sp), &r)
	return r.ID, err
}

func (c *Client) Job(id string) (api.JobView, error) {
	var v api.JobView
	err := c.do(context.Background(), "GET", "/api/jobs/"+url.PathEscape(id), nil, &v)
	return v, err
}

func (c *Client) Jobs() ([]api.JobView, error) {
	var v []api.JobView
	err := c.do(context.Background(), "GET", "/api/jobs", nil, &v)
	return v, err
}

func (c *Client) Nodes() ([]api.NodeView, error) {
	var v []api.NodeView
	err := c.do(context.Background(), "GET", "/api/nodes", nil, &v)
	return v, err
}

// RemoveNode forgets a machine and refuses its token from then on.
func (c *Client) RemoveNode(id string) error {
	return c.do(context.Background(), "DELETE", "/api/nodes/"+url.PathEscape(id), nil, nil)
}

func (c *Client) Cancel(id string) error {
	return c.do(context.Background(), "POST", "/api/jobs/"+url.PathEscape(id)+"/cancel", nil, nil)
}

func (c *Client) Invite(minutes int) (string, error) {
	var r struct{ Code string }
	err := c.do(context.Background(), "POST", "/api/invite", jsonBody(map[string]int{"minutes": minutes}), &r)
	return r.Code, err
}

// Wait polls a job until it is no longer running.
func (c *Client) Wait(ctx context.Context, id string, every time.Duration, progress func(api.JobView)) (api.JobView, error) {
	var last api.JobView
	for {
		var v api.JobView
		err := c.do(ctx, "GET", "/api/jobs/"+url.PathEscape(id), nil, &v)
		if err == nil {
			last = v
			if progress != nil {
				progress(v)
			}
			if v.Status != "running" {
				return v, nil
			}
		} else if ae := (*APIError)(nil); errors.As(err, &ae) {
			return last, err
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(every):
		}
	}
}

// Collect downloads every result file of a finished job into dir/<item>/<file>. For jobs whose
// Merge is "text", it also writes dir/all.txt with every .txt result in item order.
func (c *Client) Collect(v api.JobView, dir string) error {
	ctx := context.Background()
	var all bytes.Buffer
	tasks := append([]api.TaskView(nil), v.Tasks...)
	sort.Slice(tasks, func(a, b int) bool { return tasks[a].Index < tasks[b].Index })
	for _, t := range tasks {
		if t.State != "done" || t.Result == nil || !api.SafeName(t.Item.ID) {
			continue
		}
		for _, o := range t.Result.Outputs {
			if !api.SafeRel(o.Name) {
				return fmt.Errorf("refusing unsafe output name %q", o.Name)
			}
			dst := filepath.Join(dir, t.Item.ID, filepath.FromSlash(o.Name))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			if err := c.download(ctx, o.SHA, dst); err != nil {
				return fmt.Errorf("%s/%s: %w", t.Item.ID, o.Name, err)
			}
			if v.Spec.Merge == "text" && strings.HasSuffix(o.Name, ".txt") {
				b, _ := os.ReadFile(dst)
				fmt.Fprintf(&all, "=== %s ===\n\n%s\n", t.Item.Value, bytes.TrimSpace(b))
			}
		}
	}
	if v.Spec.Merge == "text" {
		return os.WriteFile(filepath.Join(dir, "all.txt"), all.Bytes(), 0o644)
	}
	return nil
}

func (c *Client) download(ctx context.Context, sha, dst string) error {
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	err = c.do(ctx, "GET", "/api/blobs/"+sha, nil, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		var got string
		if got, _, err = blob.HashFile(tmp); err == nil && got != sha {
			err = blob.ErrMismatch
		}
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func decodeLimited(resp *http.Response, v any) {
	defer resp.Body.Close()
	json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(v)
}
