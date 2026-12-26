// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// UserAgent identifies Farrier to update servers. The CLI overrides it with
// its own version at startup.
var UserAgent = "Farrier/0.1.0-dev (+https://github.com/gexiaosen/Farrier)"

// ErrInsecureURL is returned for anything but https, redirects included.
var ErrInsecureURL = errors.New("only https URLs are allowed")

const (
	maxAppcastBytes = 8 << 20 // an appcast is tens of KB; 8 MiB is generous
	feedTimeout     = 15 * time.Second
	maxRedirects    = 5
)

// NewHTTPClient returns the client Farrier uses for update sources: https
// only (redirects included), a 15s timeout, and Farrier's User-Agent.
func NewHTTPClient() *http.Client {
	return NewHTTPClientWithTransport(nil)
}

// NewHTTPClientWithTransport is NewHTTPClient with a custom transport, used
// by the engine to route source requests through the system proxy.
func NewHTTPClientWithTransport(rt http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:       feedTimeout,
		CheckRedirect: checkRedirect,
		Transport:     rt,
	}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "https" {
		return ErrInsecureURL
	}
	return nil
}

// FetchAppcast downloads and parses the appcast at feedURL over https.
func FetchAppcast(ctx context.Context, client *http.Client, feedURL string) (*Feed, error) {
	if client == nil {
		client = NewHTTPClient()
	}
	data, err := get(ctx, client, feedURL, maxAppcastBytes)
	if err != nil {
		return nil, err
	}
	return ParseAppcast(data)
}

// get downloads rawURL, refusing anything but https and any response larger
// than limit bytes.
func get(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return nil, ErrInsecureURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/xml, text/xml, */*;q=0.1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response larger than %d bytes", limit)
	}
	return data, nil
}
