// SPDX-License-Identifier: GPL-3.0-or-later

// Package download fetches update archives: https only (redirects
// included), a size limit, and a few retries on transient failures.
package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// UserAgent identifies Farrier to download servers. The CLI overrides it
// with its own version at startup.
var UserAgent = "Farrier/0.1.0-dev (+https://github.com/gexiaosen/Farrier)"

// ErrInsecureURL is returned for anything but https, redirects included.
var ErrInsecureURL = errors.New("only https URLs are allowed")

// ErrPaused is returned when the caller cancels the context with this cause:
// the partial .part file and its resume metadata are kept so the next call
// can continue with an HTTP Range request.
var ErrPaused = errors.New("download paused")

var errRestartDownload = errors.New("server cannot resume, restart download")

var contentRangeRE = regexp.MustCompile(`^bytes\s+(\d+)-(\d+)/(\d+|\*)$`)

type partMeta struct {
	URL          string `json:"url,omitempty"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	Total        int64  `json:"total,omitempty"`
}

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
// and sha256. Bytes stream into "<name>.part" and are renamed into place
// only once complete. When the context is cancelled with ErrPaused the
// partial file and its metadata are kept; the next call sends a Range
// request to resume from where it stopped.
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
	metaPath := part + ".meta"

	var lastErr error
	restarts := 0
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return contextResult(ctx, part, metaPath)
			case <-time.After(delay << (attempt - 1)):
			}
		}
		res, err := fetchOnce(ctx, client, rawURL, part, final, maxSize, opts.Progress)
		if err == nil {
			_ = os.Remove(metaPath)
			return res, nil
		}
		lastErr = err
		if errors.Is(err, errRestartDownload) && restarts < 2 {
			restarts++
			attempt--
			continue
		}
		if ctx.Err() != nil {
			return contextResult(ctx, part, metaPath)
		}
		if !retryable(err) {
			break
		}
	}
	os.Remove(part)
	os.Remove(metaPath)
	return Result{}, lastErr
}

// contextResult maps a cancelled context to both the returned error and the
// partial-file policy: paused keeps the .part for resume; cancelled removes it.
func contextResult(ctx context.Context, part, metaPath string) (Result, error) {
	cause := context.Cause(ctx)
	if cause == nil {
		cause = ctx.Err()
	}
	if errors.Is(cause, ErrPaused) {
		return Result{}, ErrPaused
	}
	os.Remove(part)
	os.Remove(metaPath)
	if cause == nil {
		cause = context.Canceled
	}
	return Result{}, cause
}

func fetchOnce(ctx context.Context, client *http.Client, rawURL, part, final string, maxSize int64, progress func(done, total int64)) (Result, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return Result{}, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return Result{}, ErrInsecureURL
	}

	metaPath := part + ".meta"
	offset := int64(0)
	var meta partMeta
	if fi, serr := os.Stat(part); serr == nil && fi.Mode().IsRegular() && fi.Size() > 0 && fi.Size() <= maxSize {
		offset = fi.Size()
		if data, rerr := os.ReadFile(metaPath); rerr == nil {
			_ = json.Unmarshal(data, &meta)
		}
		if meta.URL != "" && meta.URL != rawURL {
			// A different file at the same name: never resume across URLs.
			offset = 0
			meta = partMeta{}
			_ = os.Remove(part)
			_ = os.Remove(metaPath)
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("User-Agent", UserAgent)
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
		if meta.ETag != "" {
			req.Header.Set("If-Range", meta.ETag)
		} else if meta.LastModified != "" {
			req.Header.Set("If-Range", meta.LastModified)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, context.Cause(ctx)
		}
		return Result{}, err
	}
	defer resp.Body.Close()

	appendMode := false
	total := resp.ContentLength
	if offset > 0 {
		switch resp.StatusCode {
		case http.StatusPartialContent:
			start, sizeTotal, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || start != offset {
				_ = os.Remove(part)
				_ = os.Remove(metaPath)
				return Result{}, errRestartDownload
			}
			appendMode = true
			switch {
			case sizeTotal >= 0:
				total = sizeTotal
			case resp.ContentLength >= 0:
				total = offset + resp.ContentLength
			default:
				total = 0
			}
		case http.StatusRequestedRangeNotSatisfiable:
			_ = os.Remove(part)
			_ = os.Remove(metaPath)
			return Result{}, errRestartDownload
		case http.StatusOK:
			// Server ignored Range (or If-Range did not match): start over.
			offset = 0
			total = resp.ContentLength
		default:
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return Result{}, &httpError{status: resp.StatusCode}
		}
	} else if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Result{}, &httpError{status: resp.StatusCode}
	}

	if total > maxSize {
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, fmt.Errorf("%w (%d bytes)", errTooLarge, maxSize)
	}

	h := sha256.New()
	var f *os.File
	if appendMode {
		rf, oerr := os.Open(part)
		if oerr != nil {
			return Result{}, oerr
		}
		if _, cerr := io.Copy(h, rf); cerr != nil {
			rf.Close()
			return Result{}, cerr
		}
		rf.Close()
		f, err = os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0o644)
	} else {
		h.Reset()
		f, err = os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	}
	if err != nil {
		return Result{}, err
	}

	// Remember the validators so a later resume can use If-Range and detect
	// a changed file instead of appending mismatched bytes.
	newMeta := partMeta{
		URL:          rawURL,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		Total:        total,
	}
	if data, merr := json.Marshal(newMeta); merr == nil {
		_ = os.WriteFile(metaPath, data, 0o644)
	}

	var dst io.Writer = io.MultiWriter(f, h)
	if progress != nil {
		progress(offset, total)
		dst = io.MultiWriter(f, h, &progressWriter{fn: progress, total: total, done: offset, last: time.Now()})
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, maxSize-offset+1))
	cerr := f.Close()
	if err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			if errors.Is(context.Cause(ctx), ErrPaused) {
				return Result{}, ErrPaused
			}
			_ = os.Remove(part)
			_ = os.Remove(metaPath)
			return Result{}, context.Cause(ctx)
		}
		// Keep the .part file: the retry loop resumes with a Range request.
		return Result{}, err
	}
	finalSize := offset + n
	if progress != nil {
		progress(finalSize, total)
	}
	if finalSize > maxSize {
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, fmt.Errorf("%w (%d bytes)", errTooLarge, maxSize)
	}
	if total > 0 && finalSize != total {
		return Result{}, fmt.Errorf("download cut short: got %d of %d bytes", finalSize, total)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return Result{}, fmt.Errorf("download cut short: got %d of %d bytes", finalSize, total)
	}
	_ = os.Remove(final)
	if err := os.Rename(part, final); err != nil {
		return Result{}, err
	}
	return Result{Path: final, Size: finalSize, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

func parseContentRange(v string) (start, total int64, ok bool) {
	m := contentRangeRE.FindStringSubmatch(strings.TrimSpace(v))
	if len(m) != 4 {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	if m[3] == "*" {
		return start, -1, true
	}
	total, err = strconv.ParseInt(m[3], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return start, total, true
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
	if errors.Is(err, ErrInsecureURL) || errors.Is(err, errTooLarge) || errors.Is(err, ErrPaused) || errors.Is(err, errRestartDownload) ||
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
