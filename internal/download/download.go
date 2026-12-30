// SPDX-License-Identifier: GPL-3.0-or-later

// Package download fetches update archives: https only (redirects
// included), a size limit, and a few retries on transient failures.
//
// Small archives stream down a single connection. When the server
// supports byte ranges and the archive is large enough, the body is split
// into chunks fetched by several workers; progress is tracked as a bitmap
// of completed chunks in the .part.meta file (version 2), so an
// interrupted download resumes from where it stopped instead of starting
// over. A server that turns out not to honour ranges makes File fall back
// to the single-connection path transparently.
package download

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// UserAgent identifies Farrier to download servers. The CLI overrides it
// with its own version at startup.
var UserAgent = "Farrier/0.0.2-dev (+https://github.com/gexiaosen/Farrier)"

// ErrInsecureURL is returned for anything but https, redirects included.
var ErrInsecureURL = errors.New("only https URLs are allowed")

// ErrPaused is returned when the caller cancels the context with this cause:
// the partial .part file and its resume metadata are kept so the next call
// can continue from where it stopped.
var ErrPaused = errors.New("download paused")

var errRestartDownload = errors.New("server cannot resume, restart download")

// errStalled reports a request that delivered no bytes for too long. The
// partial download is kept so a retry can resume with a Range request.
var errStalled = errors.New("download stalled")

var contentRangeRE = regexp.MustCompile(`^bytes\s+(\d+)-(\d+)/(\d+|\*)$`)

// partMeta is the version 1 resume metadata written by the single-stream
// path. Version 2 files (segmented downloads) carry a "version" field and
// are parsed as partMetaV2; a version 1 file keeps working so a pause from
// an older build resumes on the single-stream path.
type partMeta struct {
	URL          string `json:"url,omitempty"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	Total        int64  `json:"total,omitempty"`
}

// metaVersion2 marks a segmented resume metadata file.
const metaVersion2 = 2

// partMetaV2 is the resume metadata of a segmented download: which chunks
// are complete plus how far each in-flight chunk got when the download was
// paused gracefully.
type partMetaV2 struct {
	Version      int           `json:"version"`
	URL          string        `json:"url,omitempty"`
	ETag         string        `json:"etag,omitempty"`
	LastModified string        `json:"last_modified,omitempty"`
	Total        int64         `json:"total"`
	ChunkSize    int64         `json:"chunk_size"`
	Done         []int         `json:"done,omitempty"`
	Partial      map[int]int64 `json:"partial,omitempty"`
}

var errTooLarge = errors.New("download larger than the size limit")

const (
	// DefaultMaxSize is the largest archive Farrier will download.
	DefaultMaxSize = 2 << 30 // 2 GiB
	// DefaultRetries is how many extra attempts follow the first failure.
	DefaultRetries = 3
	// DefaultConnections is how many parallel chunk requests a large file
	// uses. One connection keeps the single-stream path.
	DefaultConnections = 4
	// MaxConnections caps Options.Connections.
	MaxConnections = 64
	// DefaultStallTimeout is how long a request may deliver no bytes
	// before it is aborted and retried.
	DefaultStallTimeout = 30 * time.Second
	// DefaultSegmentThreshold is the smallest archive fetched in chunks.
	DefaultSegmentThreshold = 8 << 20 // 8 MiB

	minChunkSize = 1 << 20 // 1 MiB
	maxChunkSize = 8 << 20 // 8 MiB
	chunkAlign   = 64 << 10

	maxRedirects = 5
)

// segmentThreshold is a variable so tests can lower it.
var segmentThreshold int64 = DefaultSegmentThreshold

// Budget limits the number of concurrent HTTP requests across every
// download that shares it. Each in-flight request holds one token.
type Budget struct {
	ch chan struct{}
}

// NewBudget returns a budget for up to connections concurrent requests.
func NewBudget(connections int) *Budget {
	if connections < 1 {
		connections = 1
	}
	return &Budget{ch: make(chan struct{}, connections)}
}

func (b *Budget) acquire(ctx context.Context) error {
	if b == nil {
		return nil
	}
	select {
	case b.ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return ctx.Err()
	}
}

func (b *Budget) release() {
	if b != nil {
		<-b.ch
	}
}

// Capacity reports how many HTTP requests may run at once under this budget;
// a nil budget reports 0 (unlimited).
func (b *Budget) Capacity() int {
	if b == nil {
		return 0
	}
	return cap(b.ch)
}

// Options controls File.
type Options struct {
	MaxSize int64 // bytes; <= 0 means DefaultMaxSize
	// Retries is the number of extra attempts after the first failure;
	// zero means DefaultRetries, negative means do not retry at all.
	Retries int
	Delay   time.Duration // wait before retry n is Delay*2^(n-1); <= 0 means 1s
	Client  *http.Client  // nil means NewHTTPClient()
	// Connections is how many parallel range requests one file may use.
	// Zero means DefaultConnections; one keeps the single-stream path;
	// values above MaxConnections are capped.
	Connections int
	// Budget, when set, limits the total number of concurrent HTTP
	// requests across every download sharing it. nil means a private
	// budget sized to Connections.
	Budget *Budget
	// StallTimeout is how long a request may deliver no bytes before it
	// is aborted and retried; <= 0 means DefaultStallTimeout.
	StallTimeout time.Duration
	// Progress, when set, is called as the download advances: once when
	// the transfer starts, at most every 100ms while it streams, and once
	// with the final count. total is the file size, or 0 when the server
	// did not send one. Calls are serialized, never concurrent.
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

// segmentedClient derives a client for concurrent range requests from base.
// HTTP/2 is disabled so each parallel request gets its own TCP connection
// instead of being multiplexed onto one; the proxy and TLS settings of the
// base transport are preserved.
func segmentedClient(base *http.Client) *http.Client {
	c := *base
	if tr, ok := base.Transport.(*http.Transport); ok {
		clone := tr.Clone()
		// Clearing TLSNextProto alone leaves "h2" in the ALPN offer (the
		// base transport may already have negotiated HTTP/2, e.g. during
		// the probe request). A server that picks h2 then answers an
		// HTTP/1.1 client with an EOF, so pin ALPN to HTTP/1.1 too.
		tlsCfg := clone.TLSClientConfig.Clone()
		if tlsCfg == nil {
			tlsCfg = &tls.Config{}
		}
		tlsCfg.NextProtos = []string{"http/1.1"}
		clone.TLSClientConfig = tlsCfg
		clone.ForceAttemptHTTP2 = false
		clone.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
		c.Transport = clone
	}
	return &c
}

func ctxCause(ctx context.Context) error {
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return context.Canceled
}

// File downloads rawURL into destDir and returns the saved file, its size
// and sha256. Bytes stream into "<name>.part" and are renamed into place
// only once complete. When the context is cancelled with ErrPaused the
// partial file and its metadata are kept; the next call resumes from where
// it stopped. Transient failures keep the partial file too, so retrying
// later continues instead of starting over.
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
	connections := opts.Connections
	if connections <= 0 {
		connections = DefaultConnections
	}
	if connections > MaxConnections {
		connections = MaxConnections
	}
	stall := opts.StallTimeout
	if stall <= 0 {
		stall = DefaultStallTimeout
	}
	budget := opts.Budget
	if budget == nil {
		budget = NewBudget(connections)
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("download: create dir: %w", err)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return Result{}, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return Result{}, ErrInsecureURL
	}
	final := filepath.Join(destDir, fileName(rawURL))
	part := final + ".part"
	metaPath := part + ".meta"

	segCfg := segConfig{
		connections: connections,
		retries:     retries,
		delay:       delay,
		stall:       stall,
		progress:    opts.Progress,
		budget:      budget,
		client:      segmentedClient(client),
	}
	allowSegments := connections > 1

	// Resume an interrupted segmented download straight from its metadata
	// without another probe request.
	if m, ok := readMetaV2(metaPath); ok {
		valid := m.URL == rawURL && m.Total > 0 && m.Total <= maxSize && m.ChunkSize > 0
		if valid {
			if fi, serr := os.Stat(part); serr != nil || !fi.Mode().IsRegular() || fi.Size() != m.Total {
				valid = false
			}
		}
		if !valid {
			_ = os.Remove(part)
			_ = os.Remove(metaPath)
		} else {
			res, serr := segmentedDownload(ctx, rawURL, part, final, metaPath, m, segCfg)
			if serr == nil {
				return res, nil
			}
			if ctx.Err() != nil {
				return contextResult(ctx, part, metaPath)
			}
			if errors.Is(serr, errRestartDownload) {
				_ = os.Remove(part)
				_ = os.Remove(metaPath)
				allowSegments = false
			} else {
				return Result{}, serr
			}
		}
	}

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
		res, offer, err := fetchOnce(ctx, client, rawURL, part, final, maxSize, allowSegments, stall, budget, opts.Progress)
		if err == nil && offer == nil {
			_ = os.Remove(metaPath)
			return res, nil
		}
		if offer != nil {
			// The archive is large and the server accepts ranges: switch
			// to the chunked downloader. Its state lives in the .meta.
			if restarts >= 2 {
				return Result{}, errRestartDownload
			}
			restarts++
			chunk := chunkSizeFor(offer.total, connections)
			if cerr := createPart(part, offer.total); cerr != nil {
				return Result{}, fmt.Errorf("download: create part: %w", cerr)
			}
			m := partMetaV2{
				Version:      metaVersion2,
				URL:          rawURL,
				ETag:         offer.etag,
				LastModified: offer.lastModified,
				Total:        offer.total,
				ChunkSize:    chunk,
			}
			if werr := writeMetaV2(metaPath, m); werr != nil {
				_ = os.Remove(part)
				return Result{}, fmt.Errorf("download: write meta: %w", werr)
			}
			sres, serr := segmentedDownload(ctx, rawURL, part, final, metaPath, m, segCfg)
			if serr == nil {
				return sres, nil
			}
			if ctx.Err() != nil {
				return contextResult(ctx, part, metaPath)
			}
			if errors.Is(serr, errRestartDownload) {
				_ = os.Remove(part)
				_ = os.Remove(metaPath)
				allowSegments = false
				attempt-- // the probe attempt does not count as a retry
				continue
			}
			return Result{}, serr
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
	// Transient failures keep the .part and its metadata: the next call
	// resumes with a Range request. Anything retrying cannot fix is
	// dropped so it does not pile up.
	if lastErr != nil && !retryable(lastErr) {
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
	}
	if lastErr == nil {
		lastErr = errors.New("download failed")
	}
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
	_ = os.Remove(part)
	_ = os.Remove(metaPath)
	if cause == nil {
		cause = context.Canceled
	}
	return Result{}, cause
}

// segmentOffer describes a large archive the server is willing to serve in
// byte ranges: the response was closed so the caller can start the chunked
// downloader.
type segmentOffer struct {
	total        int64
	etag         string
	lastModified string
}

// acceptsRanges reports whether the response advertises byte range support.
func acceptsRanges(h http.Header) bool {
	for _, v := range h.Values("Accept-Ranges") {
		if strings.Contains(strings.ToLower(v), "bytes") {
			return true
		}
	}
	return false
}

// createPart creates (or truncates) the .part file up front so chunk
// writers can fill it at fixed offsets.
func createPart(path string, total int64) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := f.Truncate(total); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// fetchOnce performs one single-stream attempt (resuming from .part when a
// previous attempt left one). When the server offers byte ranges for a large
// fresh archive it closes the response and returns a segmentOffer instead.
func fetchOnce(ctx context.Context, client *http.Client, rawURL, part, final string, maxSize int64, allowSegments bool, stall time.Duration, budget *Budget, progress func(done, total int64)) (Result, *segmentOffer, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return Result{}, nil, fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return Result{}, nil, ErrInsecureURL
	}
	if err := budget.acquire(ctx); err != nil {
		return Result{}, nil, err
	}
	defer budget.release()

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

	actx, acancel := context.WithCancelCause(ctx)
	defer acancel(nil)
	req, err := http.NewRequestWithContext(actx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Result{}, nil, err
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
			return Result{}, nil, context.Cause(ctx)
		}
		if errors.Is(context.Cause(actx), errStalled) {
			return Result{}, nil, errStalled
		}
		return Result{}, nil, err
	}
	defer resp.Body.Close()

	// A fresh large archive from a server that honours ranges: hand it to
	// the chunked downloader instead of streaming it on one connection.
	if offset == 0 && allowSegments && resp.StatusCode == http.StatusOK &&
		resp.ContentLength >= segmentThreshold && resp.ContentLength <= maxSize && acceptsRanges(resp.Header) {
		offer := &segmentOffer{
			total:        resp.ContentLength,
			etag:         resp.Header.Get("ETag"),
			lastModified: resp.Header.Get("Last-Modified"),
		}
		_ = resp.Body.Close()
		return Result{}, offer, nil
	}

	appendMode := false
	total := resp.ContentLength
	if offset > 0 {
		switch resp.StatusCode {
		case http.StatusPartialContent:
			start, sizeTotal, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || start != offset {
				_ = os.Remove(part)
				_ = os.Remove(metaPath)
				return Result{}, nil, errRestartDownload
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
			return Result{}, nil, errRestartDownload
		case http.StatusOK:
			// Server ignored Range (or If-Range did not match): start over.
			offset = 0
			total = resp.ContentLength
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			return Result{}, nil, &httpError{status: resp.StatusCode}
		}
	} else if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Result{}, nil, &httpError{status: resp.StatusCode}
	}

	if total > maxSize {
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, nil, fmt.Errorf("%w (%d bytes)", errTooLarge, maxSize)
	}

	h := sha256.New()
	var f *os.File
	if appendMode {
		rf, oerr := os.Open(part)
		if oerr != nil {
			return Result{}, nil, oerr
		}
		if _, cerr := io.Copy(h, rf); cerr != nil {
			rf.Close()
			return Result{}, nil, cerr
		}
		rf.Close()
		f, err = os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0o644)
	} else {
		h.Reset()
		f, err = os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	}
	if err != nil {
		return Result{}, nil, err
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

	timer := time.AfterFunc(stall, func() { acancel(errStalled) })
	defer timer.Stop()

	var dst io.Writer = io.MultiWriter(f, h)
	if progress != nil {
		progress(offset, total)
		dst = io.MultiWriter(f, h, &progressWriter{fn: progress, total: total, done: offset, last: time.Now()})
	}
	body := &stallReader{r: resp.Body, timer: timer, stall: stall}
	n, err := io.Copy(dst, io.LimitReader(body, maxSize-offset+1))
	cerr := f.Close()
	if err == nil && cerr != nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil {
			if errors.Is(context.Cause(ctx), ErrPaused) {
				return Result{}, nil, ErrPaused
			}
			_ = os.Remove(part)
			_ = os.Remove(metaPath)
			return Result{}, nil, context.Cause(ctx)
		}
		if errors.Is(context.Cause(actx), errStalled) {
			// Keep the .part file: the retry resumes with a Range request.
			return Result{}, nil, errStalled
		}
		// Keep the .part file: the retry loop resumes with a Range request.
		return Result{}, nil, err
	}
	finalSize := offset + n
	if progress != nil {
		progress(finalSize, total)
	}
	if finalSize > maxSize {
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, nil, fmt.Errorf("%w (%d bytes)", errTooLarge, maxSize)
	}
	if total > 0 && finalSize != total {
		return Result{}, nil, fmt.Errorf("download cut short: got %d of %d bytes", finalSize, total)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return Result{}, nil, fmt.Errorf("download cut short: got %d of %d bytes", finalSize, total)
	}
	_ = os.Remove(final)
	if err := os.Rename(part, final); err != nil {
		return Result{}, nil, err
	}
	return Result{Path: final, Size: finalSize, SHA256: hex.EncodeToString(h.Sum(nil))}, nil, nil
}

// ---------------------------------------------------------------------------
// Segmented (multi-connection) download

// segConfig bundles the settings and shared state of one segmented download.
type segConfig struct {
	connections int
	retries     int
	delay       time.Duration
	stall       time.Duration
	progress    func(done, total int64)
	budget      *Budget
	client      *http.Client
}

// segState is the mutable progress of a segmented download: completed
// chunks plus the bytes written so far of chunks that were in flight when
// the download paused or failed.
type segState struct {
	mu        sync.Mutex
	writeMu   sync.Mutex
	url       string
	etag      string
	lastMod   string
	total     int64
	chunkSize int64
	count     int
	done      map[int]bool
	partial   map[int]int64
	metaPath  string
}

func newSegState(m partMetaV2, metaPath string) (*segState, error) {
	if m.Total <= 0 || m.ChunkSize <= 0 || m.ChunkSize > m.Total {
		return nil, errRestartDownload
	}
	count := (m.Total + m.ChunkSize - 1) / m.ChunkSize
	if count <= 0 || count > 1<<24 {
		return nil, errRestartDownload
	}
	s := &segState{
		url:       m.URL,
		etag:      m.ETag,
		lastMod:   m.LastModified,
		total:     m.Total,
		chunkSize: m.ChunkSize,
		count:     int(count),
		done:      map[int]bool{},
		partial:   map[int]int64{},
		metaPath:  metaPath,
	}
	for _, i := range m.Done {
		if i < 0 || i >= s.count {
			return nil, errRestartDownload
		}
		s.done[i] = true
	}
	for i, off := range m.Partial {
		if i < 0 || i >= s.count || s.done[i] {
			continue
		}
		start, end := s.bounds(i)
		if off > 0 && off < end-start {
			s.partial[i] = off
		}
	}
	return s, nil
}

// chunkSizeFor picks the chunk size for a segmented download: about four
// chunks per connection so a slow connection does not leave a long tail,
// aligned to 64 KiB and clamped to [1 MiB, 8 MiB].
func chunkSizeFor(total int64, connections int) int64 {
	if connections < 1 {
		connections = 1
	}
	raw := total / int64(connections*4)
	raw = (raw + chunkAlign - 1) / chunkAlign * chunkAlign
	if raw < minChunkSize {
		raw = minChunkSize
	}
	if raw > maxChunkSize {
		raw = maxChunkSize
	}
	if raw > total {
		raw = total
	}
	if raw <= 0 {
		raw = 1
	}
	return raw
}

func (s *segState) bounds(i int) (start, end int64) {
	start = int64(i) * s.chunkSize
	end = start + s.chunkSize
	if end > s.total {
		end = s.total
	}
	return start, end
}

func (s *segState) snapshotLocked() partMetaV2 {
	m := partMetaV2{
		Version:      metaVersion2,
		URL:          s.url,
		ETag:         s.etag,
		LastModified: s.lastMod,
		Total:        s.total,
		ChunkSize:    s.chunkSize,
	}
	for i := range s.done {
		m.Done = append(m.Done, i)
	}
	sort.Ints(m.Done)
	if len(s.partial) > 0 {
		partial := make(map[int]int64, len(s.partial))
		for i, off := range s.partial {
			if off > 0 && !s.done[i] {
				partial[i] = off
			}
		}
		if len(partial) > 0 {
			m.Partial = partial
		}
	}
	return m
}

// persist writes the resume metadata atomically. Concurrent callers are
// serialized so two snapshots never race on the temporary file.
func (s *segState) persist() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	m := s.snapshotLocked()
	s.mu.Unlock()
	return writeMetaV2(s.metaPath, m)
}

func (s *segState) isDone(i int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done[i]
}

func (s *segState) partialOf(i int) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.partial[i]
}

func (s *segState) notePartial(i int, off int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done[i] {
		return
	}
	_, end := s.bounds(i)
	if off <= 0 || off >= end-int64(i)*s.chunkSize {
		delete(s.partial, i)
		return
	}
	s.partial[i] = off
}

func (s *segState) markDone(i int) {
	s.mu.Lock()
	s.done[i] = true
	delete(s.partial, i)
	s.mu.Unlock()
}

// segmentedDownload fetches the archive as independent byte-range chunks.
// It returns ErrPaused (keeping .part and .meta) when paused, a resumable
// error (also keeping state) after transient failures, and removes the
// state when the download is cancelled, refused or must restart.
func segmentedDownload(ctx context.Context, rawURL, part, final, metaPath string, m partMetaV2, cfg segConfig) (Result, error) {
	st, err := newSegState(m, metaPath)
	if err != nil {
		return Result{}, err
	}
	f, err := os.OpenFile(part, os.O_RDWR, 0o644)
	if err != nil {
		return Result{}, err
	}

	var written atomic.Int64
	for i := 0; i < st.count; i++ {
		if st.done[i] {
			start, end := st.bounds(i)
			written.Add(end - start)
		}
	}
	for _, off := range st.partial {
		written.Add(off)
	}

	// One progress reporter goroutine keeps the callback serialized.
	stopProg := make(chan struct{})
	progDone := make(chan struct{})
	if cfg.progress != nil {
		cfg.progress(written.Load(), st.total)
		go func() {
			defer close(progDone)
			t := time.NewTicker(100 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					cfg.progress(written.Load(), st.total)
				case <-stopProg:
					return
				}
			}
		}()
	} else {
		close(progDone)
	}

	runCtx, cancelRun := context.WithCancelCause(ctx)
	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	fail := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancelRun(err)
	}

	var cursor atomic.Int64
	workers := cfg.connections
	if workers > st.count {
		workers = st.count
	}
	if workers < 1 {
		workers = 1
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if runCtx.Err() != nil {
					return
				}
				i := int(cursor.Add(1) - 1)
				if i >= st.count {
					return
				}
				if st.isDone(i) {
					continue
				}
				if cerr := downloadChunk(runCtx, cfg, rawURL, f, st, i, &written); cerr != nil {
					if runCtx.Err() == nil {
						fail(cerr)
					}
					return
				}
				st.markDone(i)
				_ = st.persist()
			}
		}()
	}
	wg.Wait()
	cancelRun(context.Canceled)
	close(stopProg)
	<-progDone

	errMu.Lock()
	ferr := firstErr
	errMu.Unlock()
	if ferr != nil {
		_ = f.Close()
		if errors.Is(ferr, errRestartDownload) {
			_ = os.Remove(part)
			_ = os.Remove(metaPath)
			return Result{}, errRestartDownload
		}
		_ = st.persist() // keep finished chunks and in-flight offsets
		if retryable(ferr) {
			return Result{}, ferr
		}
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, ferr
	}
	if ctx.Err() != nil {
		_ = f.Close()
		cause := ctxCause(ctx)
		if errors.Is(cause, ErrPaused) {
			_ = st.persist()
			return Result{}, ErrPaused
		}
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, cause
	}

	if cerr := f.Close(); cerr != nil {
		return Result{}, cerr
	}
	fi, serr := os.Stat(part)
	if serr != nil {
		return Result{}, serr
	}
	if fi.Size() != st.total {
		_ = os.Remove(part)
		_ = os.Remove(metaPath)
		return Result{}, fmt.Errorf("download cut short: got %d of %d bytes", fi.Size(), st.total)
	}
	sha, herr := hashFile(part)
	if herr != nil {
		return Result{}, herr
	}
	if cfg.progress != nil {
		cfg.progress(st.total, st.total)
	}
	_ = os.Remove(final)
	if rerr := os.Rename(part, final); rerr != nil {
		return Result{}, rerr
	}
	_ = os.Remove(metaPath)
	return Result{Path: final, Size: st.total, SHA256: sha}, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// downloadChunk fetches chunk idx, retrying transient failures from the
// last byte written. Progress inside the chunk is reported through
// st.notePartial when the attempt ends with an error, so a paused or failed
// download resumes mid-chunk instead of re-fetching it from the start.
func downloadChunk(runCtx context.Context, cfg segConfig, rawURL string, f *os.File, st *segState, idx int, written *atomic.Int64) (err error) {
	start, end := st.bounds(idx)
	cur := start + st.partialOf(idx)
	if cur > end {
		cur = end
	}
	defer func() {
		if err != nil {
			st.notePartial(idx, cur-start)
		}
	}()
	var lastErr error
	for attempt := 0; attempt <= cfg.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-runCtx.Done():
				return ctxCause(runCtx)
			case <-time.After(cfg.delay << (attempt - 1)):
			}
		}
		if cur >= end {
			return nil
		}
		n, cerr := fetchChunk(runCtx, cfg, rawURL, f, st, idx, cur, end, written)
		cur += n
		if cerr == nil && cur == end {
			return nil
		}
		if cerr == nil {
			cerr = fmt.Errorf("download cut short: chunk %d got %d of %d bytes", idx, cur-start, end-start)
		}
		if errors.Is(cerr, errRestartDownload) {
			return cerr
		}
		if runCtx.Err() != nil {
			return ctxCause(runCtx)
		}
		if !retryable(cerr) {
			return cerr
		}
		lastErr = cerr
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("download cut short: chunk %d", idx)
	}
	return lastErr
}

// fetchChunk performs one ranged request for [cur, end) and writes the body
// at the matching file offset. It returns how many bytes were written.
func fetchChunk(runCtx context.Context, cfg segConfig, rawURL string, f *os.File, st *segState, idx int, cur, end int64, written *atomic.Int64) (int64, error) {
	if err := cfg.budget.acquire(runCtx); err != nil {
		return 0, err
	}
	defer cfg.budget.release()

	actx, acancel := context.WithCancelCause(runCtx)
	defer acancel(nil)
	timer := time.AfterFunc(cfg.stall, func() { acancel(errStalled) })
	defer timer.Stop()

	req, err := http.NewRequestWithContext(actx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", cur, end-1))
	if v := ifRangeValidator(st.etag, st.lastMod); v != "" {
		req.Header.Set("If-Range", v)
	}

	resp, err := cfg.client.Do(req)
	if err != nil {
		if errors.Is(context.Cause(actx), errStalled) {
			return 0, errStalled
		}
		if runCtx.Err() != nil {
			return 0, ctxCause(runCtx)
		}
		return 0, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusPartialContent:
		start, last, total, ok := parseContentRangeFull(resp.Header.Get("Content-Range"))
		if !ok || start != cur || last != end-1 || total != st.total {
			return 0, errRestartDownload
		}
	case http.StatusOK, http.StatusRequestedRangeNotSatisfiable:
		// The server ignored the range or the validator did not match:
		// the whole download has to restart.
		return 0, errRestartDownload
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return 0, &httpError{status: resp.StatusCode}
	}

	remaining := end - cur
	w := &chunkWriter{f: f, off: cur, written: written}
	sr := &stallReader{r: io.LimitReader(resp.Body, remaining), timer: timer, stall: cfg.stall}
	n, cerr := io.Copy(w, sr)
	if cerr != nil {
		if errors.Is(context.Cause(actx), errStalled) {
			return n, errStalled
		}
		if runCtx.Err() != nil {
			return n, ctxCause(runCtx)
		}
		return n, cerr
	}
	return n, nil
}

// chunkWriter writes a chunk's bytes at fixed offsets and counts them for
// the progress reporter.
type chunkWriter struct {
	f       *os.File
	off     int64
	written *atomic.Int64
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	n, err := w.f.WriteAt(p, w.off)
	if n > 0 {
		w.off += int64(n)
		w.written.Add(int64(n))
	}
	return n, err
}

// stallReader resets a timer on every read that delivers bytes; when the
// timer fires the request context is cancelled with errStalled.
type stallReader struct {
	r     io.Reader
	timer *time.Timer
	stall time.Duration
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.timer.Reset(s.stall)
	}
	return n, err
}

// ifRangeValidator returns the value for If-Range: a strong ETag when the
// server sent one (weak ETags are not allowed in If-Range), else the
// Last-Modified date, else "".
func ifRangeValidator(etag, lastModified string) string {
	etag = strings.TrimSpace(etag)
	if etag != "" && !strings.HasPrefix(etag, "W/") {
		return etag
	}
	return strings.TrimSpace(lastModified)
}

func readMetaV2(path string) (partMetaV2, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return partMetaV2{}, false
	}
	var m partMetaV2
	if err := json.Unmarshal(data, &m); err != nil || m.Version != metaVersion2 {
		return partMetaV2{}, false
	}
	return m, true
}

func writeMetaV2(path string, m partMetaV2) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// parseContentRangeFull parses "bytes start-last/total"; total is -1 when
// the server sent "*".
func parseContentRangeFull(v string) (start, last, total int64, ok bool) {
	m := contentRangeRE.FindStringSubmatch(strings.TrimSpace(v))
	if len(m) != 4 {
		return 0, 0, 0, false
	}
	start, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, 0, 0, false
	}
	last, err = strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return 0, 0, 0, false
	}
	if m[3] == "*" {
		return start, last, -1, true
	}
	total, err = strconv.ParseInt(m[3], 10, 64)
	if err != nil {
		return 0, 0, 0, false
	}
	return start, last, total, true
}

func parseContentRange(v string) (start, total int64, ok bool) {
	s, _, t, ok := parseContentRangeFull(v)
	return s, t, ok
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
// errors, throttling, timeouts, stalls, network errors, disk-full and
// cut-short transfers are; anything else (bad URL, non-https, 4xx, size
// limit, a cancelled context) is not.
func retryable(err error) bool {
	if errors.Is(err, ErrInsecureURL) || errors.Is(err, errTooLarge) || errors.Is(err, ErrPaused) || errors.Is(err, errRestartDownload) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ENOSPC) {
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
