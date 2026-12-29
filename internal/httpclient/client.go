// Package httpclient provides a streaming client for the Storgo HTTP API.
package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client streams successful responses to the supplied writer and can be
// reused concurrently. Callers retain ownership of their readers and writers.
type Client struct {
	base  string
	http  *http.Client
	token string
}

// Middleware wraps an HTTP transport. The returned transport must be safe
// for concurrent use and follow the request and body rules of http.RoundTripper.
type Middleware func(http.RoundTripper) http.RoundTripper

// New accepts an HTTP(S) base URL with an optional path prefix.
// A nil client selects the default two-minute request timeout.
// Middleware runs in registration order on each round trip, including redirects.
// Wrapping the transport leaves the supplied client unchanged.
func New(baseURL string, client *http.Client, middleware ...Middleware) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid API URL")
	}
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	if len(middleware) > 0 {
		wrapped := *client
		wrapped.Transport, err = wrapTransport(client.Transport, middleware)
		if err != nil {
			return nil, err
		}
		client = &wrapped
	}
	return &Client{base: strings.TrimRight(u.String(), "/"), http: client}, nil
}

// WithToken returns a copy of c that authorizes each request with token. It
// refuses an API URL that would send the token unencrypted to another computer.
// The copy follows no redirects, because net/http would also send the token to
// another port of the same host.
func (c *Client) WithToken(token string) (*Client, error) {
	u, err := url.Parse(c.base)
	if err != nil {
		return nil, errors.New("invalid API URL")
	}
	if u.Scheme != "https" && !isLoopback(u.Hostname()) {
		return nil, errors.New("an API token needs a loopback address or HTTPS")
	}
	client := *c.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirect refused with an API token")
	}
	return &Client{base: c.base, http: &client, token: token}, nil
}

func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func wrapTransport(next http.RoundTripper, middleware []Middleware) (http.RoundTripper, error) {
	if next == nil {
		next = http.DefaultTransport
	}
	// Build from the inside out so the first wrapper sees the request first.
	for i := len(middleware) - 1; i >= 0; i-- {
		if middleware[i] == nil {
			return nil, fmt.Errorf("nil HTTP middleware at index %d", i)
		}
		next = middleware[i](next)
		if next == nil {
			return nil, fmt.Errorf("HTTP middleware at index %d returned a nil transport", i)
		}
	}
	return next, nil
}

// Put uploads src and writes the JSON object ID response to out.
func (c *Client) Put(ctx context.Context, src io.Reader, out io.Writer) error {
	return c.do(ctx, http.MethodPost, "/objects", io.NopCloser(src), out)
}

// Get writes the raw object bytes to out.
func (c *Client) Get(ctx context.Context, id string, out io.Writer) error {
	return c.do(ctx, http.MethodGet, "/objects/"+url.PathEscape(id), nil, out)
}

// SetShared updates membership on the local HTTP server.
func (c *Client) SetShared(ctx context.Context, id string, shared bool, out io.Writer) error {
	method := http.MethodDelete
	if shared {
		method = http.MethodPut
	}
	return c.do(ctx, method, "/catalog/"+url.PathEscape(id), nil, out)
}

// SyncStatus writes one page of the folder sync status to out as JSON. The
// page starts after the path in after, or at the first file if it is empty.
func (c *Client) SyncStatus(ctx context.Context, after string, out io.Writer) error {
	path := "/sync/status"
	if after != "" {
		path += "?after=" + url.QueryEscape(after)
	}
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// AcceptFolder binds the destination node to the new folder ID of its source.
func (c *Client) AcceptFolder(ctx context.Context, id string, out io.Writer) error {
	return c.do(ctx, http.MethodPut, "/sync/source/"+url.PathEscape(id), nil, out)
}

// Replicate pushes id to peer and writes the JSON response to out.
func (c *Client) Replicate(ctx context.Context, peer, id string, out io.Writer) error {
	return c.transfer(ctx, "/replicate/", peer, id, out)
}

// Fetch pulls id from peer and writes the JSON response to out.
func (c *Client) Fetch(ctx context.Context, peer, id string, out io.Writer) error {
	return c.transfer(ctx, "/fetch/", peer, id, out)
}

func (c *Client) transfer(ctx context.Context, path, peer, id string, out io.Writer) error {
	return c.do(ctx, http.MethodPost, path+url.PathEscape(id)+"?peer="+url.QueryEscape(peer), nil, out)
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, out io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var result struct {
			Error string `json:"error"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil || result.Error == "" {
			return fmt.Errorf("HTTP %s", resp.Status)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, result.Error)
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
