// SPDX-License-Identifier: GPL-3.0-or-later

// Package download fetches update archives: https only (redirects
// included), a size limit, and a few retries on transient failures.
package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// UserAgent identifies Farrier to download servers. The CLI overrides it
// with its own version at startup.
var UserAgent = "Farrier/0.1.0-dev (+https://github.com/gexiaosen/Farrier)"

// ErrInsecureURL is returned for anything but https, redirects included.
var ErrInsecureURL = errors.New("only https URLs are allowed")

var errTooLarge = errors.New("download larger than the size limit")

const (
	// DefaultMaxSize is the largest archive Farrier will download.
	DefaultMaxSize = 2 << 30 // 2 GiB
	// DefaultRetries is how many extra attempts follow the first failure.
	DefaultRetries = 3

	maxRedirects = 5
)

// Options controls File.
type Options struct {
	MaxSize int64 // bytes; <= 0 means DefaultMaxSize
	// Retries is the number of extra attempts after the first failure;
	// zero means DefaultRetries, negative means do not retry at all.
	Retries int
	Delay   time.Duration // wait before retry n is Delay*2^(n-1); <= 0 means 1s
	Client  *http.Client  // nil means NewHTTPClient()
	// Progress, when set, is called as the download advances: once with 0
	// bytes when the response starts, at most every 100ms while it streams,
	// and once with the final count. total is the response's
	// Content-Length, or 0 when the server did not send one. Calls come
	// from the goroutine doing the download, one at a time.
	Progress func(done, total int64)
}

// Result describes a completed download.
type Result struct {
	Path   string
	Size   int64
	SHA256 string // hex, lower case
}

// NewHTTPClient returns the client downloads use: https only (redirects
// included), no overall timeout (archives can be large).
func NewHTTPClient() *http.Client {
	return NewHTTPClientWithTransport(nil)
}

// NewHTTPClientWithTransport is NewHTTPClient with a custom transport, used
// by the engine to route downloads through the system proxy.
func NewHTTPClientWithTransport(rt http.RoundTripper) *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			if req.URL.Scheme != "https" {
				return ErrInsecureURL
			}
			return nil
		},
		Transport: rt,
	}
}

// File downloads rawURL into destDir and returns the saved file, its size
// and sha256. The file is written under a temporary name and renamed into
// place only once complete, so a partial download never looks finished.
func File(ctx context.Context, client *http.Client, rawURL, destDir string, opts Options) (Result, error) {
	if client == nil {
		client = NewHTTPClient()
	}
	maxSize := opts.MaxSize
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	retries := opts.Retries
	switch {
	case retries == 0:
		retries = DefaultRetries
	case retries < 0:
		retries = 0
	}
	delay := opts.Delay
	if delay <= 0 {
		delay = time.Second
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("download: create dir: %w", err)
	}
	final := filepath.Join(destDir, fileName(rawURL))
	part := final + ".part"

	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Result{}, ctx.Err()
			case <-time.After(delay << (attempt - 1)):
			}
		}
		res, err := fetchOnce(ctx, client, rawURL, part, final, maxSize, opts.Progress)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if !retryable(err) {
			break
		}
	}
	os.Remove(part)
	return Result{}, lastErr
}

func fetchOnce(ctx context.Context, client *http.Client, rawURL, part, final string, maxSize int64, progress func(done, total int64)) (Result, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return Result{}, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return Result{}, ErrInsecureURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", UserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Result{}, &httpError{status: resp.StatusCode}
	}

	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return Result{}, err
	}
	h := sha256.New()
	var dst io.Writer = io.MultiWriter(f, h)
	if progress != nil {
		progress(0, resp.ContentLength)
		dst = io.MultiWriter(f, h, &progressWriter{fn: progress, total: resp.ContentLength, last: time.Now()})
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, maxSize+1))
	cerr := f.Close()
	if err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		os.Remove(part)
		return Result{}, err
	}
	if progress != nil {
		progress(n, resp.ContentLength)
	}
	if n > maxSize {
		os.Remove(part)
		return Result{}, fmt.Errorf("%w (%d bytes)", errTooLarge, maxSize)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		os.Remove(part)
		return Result{}, fmt.Errorf("download cut short: got %d of %d bytes", n, resp.ContentLength)
	}
	if err := os.Rename(part, final); err != nil {
		return Result{}, err
	}
	return Result{Path: final, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// progressWriter reports how many bytes have gone through it, at most once
// every 100ms so a fast download does not flood Progress.
type progressWriter struct {
	fn    func(done, total int64)
	total int64
	done  int64
	last  time.Time
}

func (w *progressWriter) Write(p []byte) (int, error) {
	w.done += int64(len(p))
	if now := time.Now(); now.Sub(w.last) >= 100*time.Millisecond {
		w.last = now
		w.fn(w.done, w.total)
	}
	return len(p), nil
}

type httpError struct{ status int }

func (e *httpError) Error() string {
	return fmt.Sprintf("HTTP %d %s", e.status, http.StatusText(e.status))
}

// retryable reports whether a failed attempt is worth repeating: server
// errors, throttling, timeouts, network errors and cut-short transfers are;
// anything else (bad URL, non-https, 4xx, size limit, a cancelled context)
// is not.
func retryable(err error) bool {
	if errors.Is(err, ErrInsecureURL) || errors.Is(err, errTooLarge) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var he *httpError
	if errors.As(err, &he) {
		return he.status >= 500 || he.status == http.StatusTooManyRequests || he.status == http.StatusRequestTimeout
	}
	return true
}

// fileName picks the archive's local name from the URL path: the last
// segment, falling back to "download" when there is no usable one.
func fileName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "download"
	}
	name := path.Base(u.Path)
	if name == "" || name == "." || name == "/" || strings.ContainsAny(name, `/\:`) || len(name) > 128 {
		return "download"
	}
	return name
}
