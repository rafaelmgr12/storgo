// Package httpclient provides a streaming client for the Storgo HTTP API.
package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client streams successful responses to the supplied writer and can be
// reused concurrently. Callers retain ownership of their readers and writers.
type Client struct {
	base string
	http *http.Client
}

// New accepts an HTTP(S) base URL with an optional path prefix.
// A nil client selects the default two-minute request timeout.
func New(baseURL string, client *http.Client) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid API URL")
	}
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	return &Client{base: strings.TrimRight(u.String(), "/"), http: client}, nil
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
