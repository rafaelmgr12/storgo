package httpclient

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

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
