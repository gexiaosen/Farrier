// SPDX-License-Identifier: GPL-3.0-or-later

package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// bigPayload builds a deterministic payload larger than the segment
// threshold (9 MiB + 123 bytes).
func bigPayload() []byte {
	const n = 9<<20 + 123
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i>>8)
	}
	return b
}

type rangeStats struct {
	mu           sync.Mutex
	fullReqs     int
	rangeReqs    int
	rangeBytes   int64
	active       int
	maxActive    int
	rangeStarts  []int64
	ifRangeSeen  []string
	contentRange []string
	spans        [][2]int64 // requested byte ranges [start, end]
}

func (s *rangeStats) enter(full bool) {
	s.mu.Lock()
	if full {
		s.fullReqs++
	} else {
		s.rangeReqs++
	}
	s.active++
	if s.active > s.maxActive {
		s.maxActive = s.active
	}
	s.mu.Unlock()
}

func (s *rangeStats) leave() {
	s.mu.Lock()
	s.active--
	s.mu.Unlock()
}

func (s *rangeStats) addRange(start, n int64, ifRange, cr string) {
	s.mu.Lock()
	s.rangeStarts = append(s.rangeStarts, start)
	s.ifRangeSeen = append(s.ifRangeSeen, ifRange)
	s.contentRange = append(s.contentRange, cr)
	s.rangeBytes += n
	s.mu.Unlock()
}

func parseTestRange(h string, size int) (start, end int, ok bool) {
	h = strings.TrimSpace(strings.TrimPrefix(h, "bytes="))
	parts := strings.SplitN(h, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	start, err := strconv.Atoi(parts[0])
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end = size - 1
	if parts[1] != "" {
		end, err = strconv.Atoi(parts[1])
		if err != nil || end < start {
			return 0, 0, false
		}
		if end >= size {
			end = size - 1
		}
	}
	return start, end, true
}

// rangeServer serves payload with HTTP range support and records what the
// client asked for. hook, when set, runs first and returns true when it
// handled the request itself. throttle delays every 32 KiB written so tests
// can pause a download midway.
func rangeServer(payload []byte, etag string, stats *rangeStats, hook func(w http.ResponseWriter, r *http.Request) bool, throttle time.Duration) *httptest.Server {
	writeBody := func(w http.ResponseWriter, b []byte) int {
		if throttle <= 0 {
			n, _ := w.Write(b)
			return n
		}
		total := 0
		for len(b) > 0 {
			piece := b
			if len(piece) > 32<<10 {
				piece = piece[:32<<10]
			}
			n, err := w.Write(piece)
			total += n
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if err != nil {
				return total
			}
			time.Sleep(throttle)
			b = b[len(piece):]
		}
		return total
	}
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hook != nil && hook(w, r) {
			return
		}
		rng := r.Header.Get("Range")
		full := rng == ""
		stats.enter(full)
		defer stats.leave()
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Accept-Ranges", "bytes")
		if full {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			writeBody(w, payload)
			return
		}
		if ir := r.Header.Get("If-Range"); ir != "" && etag != "" && ir != etag {
			// Validator mismatch: serve the whole new body with 200.
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			writeBody(w, payload)
			return
		}
		start, end, ok := parseTestRange(rng, len(payload))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		cr := fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload))
		stats.mu.Lock()
		stats.spans = append(stats.spans, [2]int64{int64(start), int64(end)})
		stats.mu.Unlock()
		w.Header().Set("Content-Range", cr)
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		n := writeBody(w, payload[start:end+1])
		stats.addRange(int64(start), int64(n), r.Header.Get("If-Range"), cr)
	}))
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestFileSegmentedDownloads(t *testing.T) {
	payload := bigPayload()
	stats := &rangeStats{}
	ts := rangeServer(payload, `"v1"`, stats, nil, 0)
	defer ts.Close()
	dir := t.TempDir()

	var maxDone int64
	res, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", dir, Options{
		Retries:     -1,
		Connections: 4,
		Progress: func(done, total int64) {
			if done > maxDone {
				maxDone = done
			}
		},
	})
	if err != nil {
		t.Fatalf("segmented download: %v", err)
	}
	if res.Size != int64(len(payload)) || res.SHA256 != shaHex(payload) {
		t.Errorf("result = %+v, want size %d and full payload hash", res, len(payload))
	}
	if data, rerr := os.ReadFile(res.Path); rerr != nil || string(data) != string(payload) {
		t.Errorf("saved file differs: %v", rerr)
	}
	if _, err := os.Stat(res.Path + ".part"); !os.IsNotExist(err) {
		t.Error(".part left behind after segmented completion")
	}
	if _, err := os.Stat(res.Path + ".part.meta"); !os.IsNotExist(err) {
		t.Error(".meta left behind after segmented completion")
	}
	chunk := chunkSizeFor(int64(len(payload)), 4)
	wantChunks := int((int64(len(payload)) + chunk - 1) / chunk)
	if wantChunks < 4 {
		t.Fatalf("test payload only split into %d chunks; want at least 4", wantChunks)
	}
	stats.mu.Lock()
	defer stats.mu.Unlock()
	if stats.fullReqs != 1 {
		t.Errorf("full requests = %d, want 1 probe", stats.fullReqs)
	}
	if stats.rangeReqs != wantChunks {
		t.Errorf("range requests = %d, want %d", stats.rangeReqs, wantChunks)
	}
	if stats.rangeBytes != int64(len(payload)) {
		t.Errorf("range bytes = %d, want %d", stats.rangeBytes, len(payload))
	}
	for i, v := range stats.ifRangeSeen {
		if v != `"v1"` {
			t.Errorf("range request %d If-Range = %q, want ETag", i, v)
		}
	}
	if maxDone != int64(len(payload)) {
		t.Errorf("max progress done = %d, want %d", maxDone, len(payload))
	}
}

func TestFileSegmentedUsesParallelConnections(t *testing.T) {
	payload := bigPayload()
	var active, maxActive atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			return
		}
		cur := active.Add(1)
		for {
			m := maxActive.Load()
			if cur <= m || maxActive.CompareAndSwap(m, cur) {
				break
			}
		}
		start, end, _ := parseTestRange(rng, len(payload))
		time.Sleep(30 * time.Millisecond)
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
		active.Add(-1)
	}))
	defer ts.Close()
	if _, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", t.TempDir(), Options{Retries: -1, Connections: 4}); err != nil {
		t.Fatalf("segmented download: %v", err)
	}
	if got := maxActive.Load(); got < 2 {
		t.Errorf("max concurrent range requests = %d, want at least 2", got)
	}
}

func TestFileSegmentedBudgetLimitsConnections(t *testing.T) {
	payload := bigPayload()
	var active, maxActive atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("ETag", `"v1"`)
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			return
		}
		cur := active.Add(1)
		for {
			m := maxActive.Load()
			if cur <= m || maxActive.CompareAndSwap(m, cur) {
				break
			}
		}
		start, end, _ := parseTestRange(rng, len(payload))
		time.Sleep(25 * time.Millisecond)
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
		active.Add(-1)
	}))
	defer ts.Close()
	budget := NewBudget(2)
	dir := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ { // two downloads share one budget
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", filepath.Join(dir, fmt.Sprint(i)), Options{Retries: -1, Connections: 4, Budget: budget})
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("download with budget: %v", err)
		}
	}
	if got := maxActive.Load(); got > 2 {
		t.Errorf("max concurrent range requests = %d, want at most the budget of 2", got)
	}
}

func TestFileSegmentedFallsBackWhenRangeIgnored(t *testing.T) {
	payload := bigPayload()
	var (
		fullReqs  atomic.Int32
		rangeReqs atomic.Int32
	)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Accept-Ranges", "bytes") // advertises it...
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if r.Header.Get("Range") == "" {
			fullReqs.Add(1)
		} else {
			rangeReqs.Add(1) // ...but ignores Range and sends 200
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer ts.Close()
	res, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", t.TempDir(), Options{Retries: -1, Connections: 4})
	if err != nil {
		t.Fatalf("download with ignored ranges: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Error("fallback download hash mismatch")
	}
	if rangeReqs.Load() == 0 {
		t.Error("expected at least one range request before falling back")
	}
	if fullReqs.Load() < 2 {
		t.Errorf("full requests = %d, want the probe plus the single-stream restart", fullReqs.Load())
	}
}

func TestFileNoRangeSupportStaysSingleStream(t *testing.T) {
	payload := bigPayload()
	var reqs atomic.Int32
	var sawRange atomic.Bool
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		if r.Header.Get("Range") != "" {
			sawRange.Store(true)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer ts.Close()
	res, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", t.TempDir(), Options{Retries: -1, Connections: 4})
	if err != nil {
		t.Fatalf("single-stream download: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Error("hash mismatch")
	}
	if reqs.Load() != 1 || sawRange.Load() {
		t.Errorf("requests = %d, ranged = %v; want one plain request", reqs.Load(), sawRange.Load())
	}
}

func TestFileSegmentedResumeAfterPause(t *testing.T) {
	payload := bigPayload()
	stats := &rangeStats{}
	ts := rangeServer(payload, `"v1"`, stats, nil, 3*time.Millisecond)
	defer ts.Close()
	dir := t.TempDir()

	ctx, cancel := context.WithCancelCause(context.Background())
	var triggered atomic.Bool
	res, err := File(ctx, testClient(ts), ts.URL+"/Big.dmg", dir, Options{
		Retries:     -1,
		Connections: 2,
		Progress: func(done, total int64) {
			if done >= 2<<20 && triggered.CompareAndSwap(false, true) {
				cancel(ErrPaused)
			}
		},
	})
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("paused segmented download = %+v, %v; want ErrPaused", res, err)
	}
	part := filepath.Join(dir, "Big.dmg.part")
	metaPath := part + ".meta"
	raw, rerr := os.ReadFile(metaPath)
	if rerr != nil {
		t.Fatalf("meta after pause: %v", rerr)
	}
	var m partMetaV2
	if uerr := json.Unmarshal(raw, &m); uerr != nil || m.Version != metaVersion2 {
		t.Fatalf("meta after pause = %s, want version 2", raw)
	}
	if m.Total != int64(len(payload)) || m.ChunkSize != chunkSizeFor(int64(len(payload)), 2) {
		t.Fatalf("meta after pause = %+v", m)
	}
	if len(m.Done) == 0 && len(m.Partial) == 0 {
		t.Fatalf("pause recorded no progress: %+v", m)
	}
	if fi, serr := os.Stat(part); serr != nil || fi.Size() != int64(len(payload)) {
		t.Fatalf("part file after pause: %v %v", fi, serr)
	}

	var reused int64
	for _, i := range m.Done {
		start, end := i2bounds(i, m.ChunkSize, m.Total)
		reused += end - start
	}
	for _, off := range m.Partial {
		reused += off
	}
	stats.mu.Lock()
	firstSpanCount := len(stats.spans)
	stats.mu.Unlock()

	res, err = File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", dir, Options{Retries: -1, Connections: 2})
	if err != nil {
		t.Fatalf("resumed segmented download: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Fatal("resumed file hash mismatch")
	}
	stats.mu.Lock()
	resumeSpans := append([][2]int64(nil), stats.spans[firstSpanCount:]...)
	stats.mu.Unlock()
	assertResumeRequests(t, resumeSpans, int64(len(payload)), reused, m)
	if _, serr := os.Stat(metaPath); !os.IsNotExist(serr) {
		t.Error("meta left behind after resumed completion")
	}
}

func TestFileSegmentedFailureKeepsStateAndResumes(t *testing.T) {
	payload := bigPayload()
	chunk := chunkSizeFor(int64(len(payload)), 2)
	var failing atomic.Bool
	failing.Store(true)
	stats := &rangeStats{}
	ts := rangeServer(payload, `"v1"`, stats, func(w http.ResponseWriter, r *http.Request) bool {
		if failing.Load() && r.Header.Get("Range") != "" {
			if start, _, ok := parseTestRange(r.Header.Get("Range"), len(payload)); ok && int64(start) >= chunk && int64(start) < 2*chunk {
				// Give the other worker time to write some bytes first.
				time.Sleep(100 * time.Millisecond)
				http.Error(w, "boom", http.StatusInternalServerError)
				return true
			}
		}
		return false
	}, 2*time.Millisecond)
	defer ts.Close()
	dir := t.TempDir()
	_, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", dir, Options{Retries: -1, Connections: 2})
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("failed segmented download error = %v, want HTTP 500", err)
	}
	part := filepath.Join(dir, "Big.dmg.part")
	if _, serr := os.Stat(part); serr != nil {
		t.Fatalf("part was not kept after a transient failure: %v", serr)
	}
	raw, rerr := os.ReadFile(part + ".meta")
	if rerr != nil {
		t.Fatalf("meta was not kept after a transient failure: %v", rerr)
	}
	var m partMetaV2
	if uerr := json.Unmarshal(raw, &m); uerr != nil || (len(m.Done) == 0 && len(m.Partial) == 0) {
		t.Fatalf("meta after failure = %s, want recorded progress", raw)
	}
	var reused int64
	for _, i := range m.Done {
		start, end := i2bounds(i, m.ChunkSize, m.Total)
		_ = start
		reused += end - start
	}
	for _, off := range m.Partial {
		reused += off
	}

	failing.Store(false)
	stats.mu.Lock()
	firstSpanCount := len(stats.spans)
	stats.mu.Unlock()
	res, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", dir, Options{Retries: -1, Connections: 2})
	if err != nil {
		t.Fatalf("resumed after failure: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Fatal("hash mismatch after resuming a failed segmented download")
	}
	stats.mu.Lock()
	resumeSpans := append([][2]int64(nil), stats.spans[firstSpanCount:]...)
	stats.mu.Unlock()
	assertResumeRequests(t, resumeSpans, int64(len(payload)), reused, m)
}

// assertResumeRequests checks that the resumed run requested exactly the
// bytes not recorded in the metadata and never touched a finished chunk.
func assertResumeRequests(t *testing.T, spans [][2]int64, total, reused int64, m partMetaV2) {
	t.Helper()
	var requested int64
	for _, sp := range spans {
		requested += sp[1] - sp[0] + 1
		for _, i := range m.Done {
			ds, de := i2bounds(i, m.ChunkSize, m.Total)
			if sp[0] < de && sp[1] >= ds {
				t.Errorf("resume re-requested bytes of completed chunk %d: [%d,%d]", i, sp[0], sp[1])
			}
		}
	}
	if want := total - reused; requested != want {
		t.Errorf("resume requested %d bytes, want exactly the %d bytes not recorded in meta (spans %v, meta %+v)", requested, want, spans, m)
	}
}

func TestFileSegmentedValidatorChangeRestarts(t *testing.T) {
	payloadV1 := bigPayload()
	payloadV2 := make([]byte, len(payloadV1))
	for i := range payloadV2 {
		payloadV2[i] = payloadV1[i] ^ 0x5a
	}
	var (
		mu      sync.Mutex
		current = payloadV1
		etag    = `"v1"`
	)
	slowWrite := func(w http.ResponseWriter, b []byte) {
		for len(b) > 0 {
			piece := b
			if len(piece) > 32<<10 {
				piece = piece[:32<<10]
			}
			_, _ = w.Write(piece)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(3 * time.Millisecond)
			b = b[len(piece):]
		}
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		body, tag := current, etag
		mu.Unlock()
		w.Header().Set("ETag", tag)
		w.Header().Set("Accept-Ranges", "bytes")
		rng := r.Header.Get("Range")
		if rng == "" || (r.Header.Get("If-Range") != "" && r.Header.Get("If-Range") != tag) {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusOK)
			slowWrite(w, body)
			return
		}
		start, end, ok := parseTestRange(rng, len(body))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(body)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		slowWrite(w, body[start:end+1])
	}))
	defer ts.Close()
	dir := t.TempDir()

	// Pause mid-download with the v1 content.
	ctx, cancel := context.WithCancelCause(context.Background())
	var triggered atomic.Bool
	_, err := File(ctx, testClient(ts), ts.URL+"/Big.dmg", dir, Options{
		Retries:     -1,
		Connections: 2,
		Progress: func(done, total int64) {
			if done >= 1<<20 && triggered.CompareAndSwap(false, true) {
				cancel(ErrPaused)
			}
		},
	})
	if !errors.Is(err, ErrPaused) {
		t.Fatalf("pause = %v, want ErrPaused", err)
	}

	// The file on the server changes: If-Range no longer matches.
	mu.Lock()
	current, etag = payloadV2, `"v2"`
	mu.Unlock()
	res, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", dir, Options{Retries: -1, Connections: 2})
	if err != nil {
		t.Fatalf("download after validator change: %v", err)
	}
	if res.SHA256 != shaHex(payloadV2) {
		t.Fatalf("result hash does not match the changed file")
	}
	if data, rerr := os.ReadFile(res.Path); rerr != nil || string(data) != string(payloadV2) {
		t.Errorf("saved file after restart differs: %v", rerr)
	}
}

func TestSingleStreamStallIsRetried(t *testing.T) {
	payload := make([]byte, 64<<10)
	for i := range payload {
		payload[i] = byte(i)
	}
	var hits atomic.Int32
	var secondRange atomic.Value
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("ETag", `"v1"`)
		if n == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:16<<10])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done() // stall until the client's watchdog gives up
			return
		}
		secondRange.Store(r.Header.Get("Range"))
		start, end, ok := parseTestRange(r.Header.Get("Range"), len(payload))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer ts.Close()
	res, err := File(context.Background(), testClient(ts), ts.URL+"/App.zip", t.TempDir(), Options{
		Retries:      1,
		Delay:        1,
		StallTimeout: 80 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("stalled download was not retried: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Error("hash mismatch after stall retry")
	}
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2", hits.Load())
	}
	if got := secondRange.Load(); got == nil || got.(string) != "bytes=16384-" {
		t.Errorf("retry Range = %v, want bytes=16384-", got)
	}
}

func TestFailedDownloadKeepsPartAndResumes(t *testing.T) {
	payload := make([]byte, 40<<10)
	for i := range payload {
		payload[i] = byte(i * 7)
	}
	var hits atomic.Int32
	var resumeRange atomic.Value
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("ETag", `"v1"`)
		if n == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:20<<10])
			return // cut short: handler returns before Content-Length is met
		}
		resumeRange.Store(r.Header.Get("Range"))
		start, end, ok := parseTestRange(r.Header.Get("Range"), len(payload))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	defer ts.Close()
	dir := t.TempDir()
	_, err := File(context.Background(), testClient(ts), ts.URL+"/App.zip", dir, Options{Retries: -1})
	if err == nil {
		t.Fatal("cut-short download reported success")
	}
	part := filepath.Join(dir, "App.zip.part")
	fi, serr := os.Stat(part)
	if serr != nil || fi.Size() == 0 || fi.Size() >= int64(len(payload)) {
		t.Fatalf(".part after failed download: %v %v", fi, serr)
	}
	if _, serr := os.Stat(part + ".meta"); serr != nil {
		t.Fatalf(".meta after failed download: %v", serr)
	}
	res, err := File(context.Background(), testClient(ts), ts.URL+"/App.zip", dir, Options{Retries: -1})
	if err != nil {
		t.Fatalf("resume after failure: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Error("hash mismatch after resume")
	}
	if got := resumeRange.Load(); got == nil || got.(string) != fmt.Sprintf("bytes=%d-", fi.Size()) {
		t.Errorf("resume Range = %v, want bytes=%d-", got, fi.Size())
	}
}

func TestFileSegmentedInvalidMetaRestarts(t *testing.T) {
	payload := bigPayload()
	stats := &rangeStats{}
	ts := rangeServer(payload, `"v1"`, stats, nil, 0)
	defer ts.Close()
	dir := t.TempDir()
	part := filepath.Join(dir, "Big.dmg.part")
	if err := os.WriteFile(part, []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := partMetaV2{Version: metaVersion2, URL: "wrong", Total: 12345, ChunkSize: 1000, Done: []int{0, 1, 2}}
	data, _ := json.Marshal(bad)
	if err := os.WriteFile(part+".meta", data, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", dir, Options{Retries: -1, Connections: 4})
	if err != nil {
		t.Fatalf("download over invalid meta: %v", err)
	}
	if res.SHA256 != shaHex(payload) {
		t.Error("hash mismatch")
	}
}

func TestFileSegmentedNotOfferedAboveMaxSize(t *testing.T) {
	payload := bigPayload()
	stats := &rangeStats{}
	ts := rangeServer(payload, `"v1"`, stats, nil, 0)
	defer ts.Close()
	_, err := File(context.Background(), testClient(ts), ts.URL+"/Big.dmg", t.TempDir(), Options{Retries: -1, Connections: 4, MaxSize: 1 << 20})
	if !errors.Is(err, errTooLarge) {
		t.Fatalf("oversized segmented candidate gave %v, want errTooLarge", err)
	}
	stats.mu.Lock()
	defer stats.mu.Unlock()
	if stats.rangeReqs != 0 {
		t.Errorf("range requests = %d, want none for an oversized file", stats.rangeReqs)
	}
}

// i2bounds returns the byte bounds of chunk i for a split of total bytes in
// chunks of size.
func i2bounds(i int, size, total int64) (start, end int64) {
	start = int64(i) * size
	end = start + size
	if end > total {
		end = total
	}
	return
}

// TestSegmentedClientPinsHTTP1 guards the fix for chunked downloads failing
// with "Get ...: EOF" through servers and proxies that negotiate HTTP/2: the
// chunk client cannot speak HTTP/2, so it must offer HTTP/1.1 only in ALPN.
func TestSegmentedClientPinsHTTP1(t *testing.T) {
	base := NewHTTPClientWithTransport(http.DefaultTransport.(*http.Transport).Clone())
	bt := base.Transport.(*http.Transport)
	before := ""
	if bt.TLSClientConfig != nil {
		before = strings.Join(bt.TLSClientConfig.NextProtos, ",")
	}
	c := segmentedClient(base)
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("segmented transport = %T, want *http.Transport", c.Transport)
	}
	if tr.ForceAttemptHTTP2 || len(tr.TLSNextProto) != 0 {
		t.Errorf("HTTP/2 still enabled: ForceAttemptHTTP2=%v TLSNextProto=%d", tr.ForceAttemptHTTP2, len(tr.TLSNextProto))
	}
	if tr.TLSClientConfig == nil || len(tr.TLSClientConfig.NextProtos) != 1 || tr.TLSClientConfig.NextProtos[0] != "http/1.1" {
		t.Fatalf("ALPN offer = %v, want only http/1.1", tr.TLSClientConfig)
	}
	after := ""
	if bt.TLSClientConfig != nil {
		after = strings.Join(bt.TLSClientConfig.NextProtos, ",")
	}
	if before != after {
		t.Errorf("base transport ALPN changed from %q to %q", before, after)
	}
}

// TestFileSegmentedAgainstHTTP2Server downloads a chunked archive from a
// server that supports HTTP/2. The probe speaks HTTP/2; the range requests
// must fall back to HTTP/1.1 cleanly instead of dying with EOF.
func TestFileSegmentedAgainstHTTP2Server(t *testing.T) {
	payload := bigPayload()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			return
		}
		start, end, ok := parseTestRange(rng, len(payload))
		if !ok {
			http.Error(w, "bad range", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(payload[start : end+1])
	}))
	ts.EnableHTTP2 = true
	ts.StartTLS()
	defer ts.Close()

	client := NewHTTPClient()
	tr := ts.Client().Transport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = true
	client.Transport = tr
	res, err := File(context.Background(), client, ts.URL+"/Big.dmg", t.TempDir(), Options{Connections: 3, Retries: -1})
	if err != nil {
		t.Fatalf("segmented download against HTTP/2 server: %v", err)
	}
	want := sha256.Sum256(payload)
	if res.Size != int64(len(payload)) || res.SHA256 != hex.EncodeToString(want[:]) {
		t.Fatalf("result = %+v, want %d bytes with matching sha256", res, len(payload))
	}
}
