package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
)

// Invite writes a new pairing code to out as JSON. The code is a secret. An
// empty address means the one that the node listens on.
func (c *Client) Invite(ctx context.Context, address string, out io.Writer) error {
	return c.doJSON(ctx, http.MethodPost, "/pairing/invite", map[string]string{"address": address}, out)
}

// Pair uses the code of another node.
func (c *Client) Pair(ctx context.Context, code string, out io.Writer) error {
	return c.doJSON(ctx, http.MethodPost, "/pairing/join", map[string]string{"code": code}, out)
}

// Devices writes the paired devices to out as JSON.
func (c *Client) Devices(ctx context.Context, out io.Writer) error {
	return c.do(ctx, http.MethodGet, "/pairing/devices", nil, out)
}

// Revoke ends the access of a device or forgets the source.
func (c *Client) Revoke(ctx context.Context, device string, out io.Writer) error {
	return c.do(ctx, http.MethodDelete, "/pairing/devices/"+url.PathEscape(device), nil, out)
}

// SetAddress changes where a destination looks for its source.
func (c *Client) SetAddress(ctx context.Context, address string, out io.Writer) error {
	return c.doJSON(ctx, http.MethodPut, "/pairing/address", map[string]string{"address": address}, out)
}

func (c *Client) doJSON(ctx context.Context, method, path string, body map[string]string, out io.Writer) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.do(ctx, method, path, bytes.NewReader(b), out)
}
