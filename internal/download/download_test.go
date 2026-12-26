// SPDX-License-Identifier: GPL-3.0-or-later

package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(ts *httptest.Server) *http.Client {
	c := NewHTTPClient()
	c.Transport = ts.Client().Transport
	return c
}

func TestFileProgress(t *testing.T) {
	payload := strings.Repeat("0123456789abcdef", 4096) // 64 KiB
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "65536")
		// Write in chunks so the throttle sees bytes arrive over time.
		for i := 0; i < len(payload); i += 8192 {
			w.Write([]byte(payload[i : i+8192]))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}))
	defer ts.Close()

	type report struct{ done, total int64 }
	var got []report
	_, err := File(context.Background(), testClient(ts), ts.URL+"/App.dmg", t.TempDir(), Options{
		Retries: -1,
		Progress: func(done, total int64) {
			got = append(got, report{done, total})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) < 2 {
		t.Fatalf("progress called %d times, want at least the start and the end: %v", len(got), got)
	}
	if got[0].done != 0 || got[0].total != 65536 {
		t.Errorf("first report = %+v, want 0 of 65536", got[0])
	}
	last := got[len(got)-1]
	if last.done != 65536 || last.total != 65536 {
		t.Errorf("last report = %+v, want 65536 of 65536", last)
	}
	for i := 1; i < len(got); i++ {
		if got[i].done < got[i-1].done {
			t.Errorf("progress went backwards: %v", got)
		}
	}
}

func TestFile(t *testing.T) {
	payload := strings.Repeat("farrier-", 1000)
	var gotUA string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/files/App-2.0.dmg":
			w.Header().Set("Content-Length", "8000") // matches len(payload): 8*1000
			w.Write([]byte(payload))
		case "/redirect":
			http.Redirect(w, r, tsURL(r, "/files/App-2.0.dmg"), http.StatusFound)
		case "/to-http":
			http.Redirect(w, r, "http://example.com/App.dmg", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	client := testClient(ts)
	ctx := context.Background()

	dir := t.TempDir()
	res, err := File(ctx, client, ts.URL+"/files/App-2.0.dmg", dir, Options{Retries: -1})
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(payload))
	if res.SHA256 != hex.EncodeToString(want[:]) || res.Size != int64(len(payload)) {
		t.Errorf("result = %+v, want size %d", res, len(payload))
	}
	if res.Path != filepath.Join(dir, "App-2.0.dmg") {
		t.Errorf("path = %q", res.Path)
	}
	if data, err := os.ReadFile(res.Path); err != nil || string(data) != payload {
		t.Errorf("saved file differs: %v", err)
	}
	if gotUA != UserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, UserAgent)
	}
	if _, err := os.Stat(res.Path + ".part"); !os.IsNotExist(err) {
		t.Error("a .part file was left behind")
	}

	// https -> https redirects are followed; the saved name stays the one
	// from the URL the update source gave (GitHub redirects end in a blob
	// id, so the final URL is no use for naming).
	rdir := t.TempDir()
	res, err = File(ctx, client, ts.URL+"/redirect", rdir, Options{Retries: -1})
	if err != nil || res.Path != filepath.Join(rdir, "redirect") {
		t.Errorf("redirect: %+v, %v", res, err)
	}

	if _, err := File(ctx, client, "http://example.com/App.dmg", dir, Options{Retries: -1}); !errors.Is(err, ErrInsecureURL) {
		t.Errorf("http URL gave %v, want ErrInsecureURL", err)
	}
	if _, err := File(ctx, client, ts.URL+"/to-http", dir, Options{Retries: -1}); !errors.Is(err, ErrInsecureURL) {
		t.Errorf("redirect to http gave %v, want ErrInsecureURL", err)
	}
}

func TestFileRetries(t *testing.T) {
	payload := "archive bytes"
	var hits atomic.Int32
	var mode atomic.Int32 // 0 = fail twice then succeed, 1 = always 500
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if mode.Load() == 1 || n <= 2 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(payload))
	}))
	defer ts.Close()
	client := testClient(ts)
	ctx := context.Background()

	// Two 500s, then success: the third attempt wins.
	res, err := File(ctx, client, ts.URL+"/App.zip", t.TempDir(), Options{Retries: 3, Delay: 1})
	if err != nil {
		t.Fatalf("transient failures were not retried: %v", err)
	}
	if hits.Load() != 3 || res.Size != int64(len(payload)) {
		t.Errorf("hits = %d, size = %d; want 3 hits and size %d", hits.Load(), res.Size, len(payload))
	}

	// Always failing: stops after first attempt + Retries.
	hits.Store(0)
	mode.Store(1)
	_, err = File(ctx, client, ts.URL+"/App.zip", t.TempDir(), Options{Retries: 2, Delay: 1})
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("always-500 gave %v", err)
	}
	if hits.Load() != 3 {
		t.Errorf("hits = %d, want 3 (1 attempt + 2 retries)", hits.Load())
	}
}

func TestFileDoesNotRetryClientErrors(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer ts.Close()
	_, err := File(context.Background(), testClient(ts), ts.URL+"/nope.dmg", t.TempDir(), Options{Retries: 3, Delay: 1})
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404 gave %v", err)
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want 1 (404 is not retried)", hits.Load())
	}
}

func TestFileSizeLimit(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", 1000)))
	}))
	defer ts.Close()
	_, err := File(context.Background(), testClient(ts), ts.URL+"/big.zip", t.TempDir(), Options{MaxSize: 100, Retries: -1})
	if !errors.Is(err, errTooLarge) {
		t.Errorf("oversized download gave %v, want errTooLarge", err)
	}
	// Nothing is left behind, neither the .part nor the final file.
	dir := t.TempDir()
	_, _ = File(context.Background(), testClient(ts), ts.URL+"/big.zip", dir, Options{MaxSize: 100, Retries: -1})
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("files left behind after a refused download: %v", entries)
	}
}

func TestFileCutShortIsRetried(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("only a few bytes"))
		// Returning early makes net/http close the connection mid-body.
	}))
	defer ts.Close()
	_, err := File(context.Background(), testClient(ts), ts.URL+"/cut.zip", t.TempDir(), Options{Retries: 1, Delay: 1})
	if err == nil {
		t.Fatal("cut-short download reported success")
	}
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want 2 (cut-short transfers are retried)", hits.Load())
	}
}

func TestFileCanceledContext(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer ts.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := File(ctx, testClient(ts), ts.URL+"/App.zip", t.TempDir(), Options{Retries: 3, Delay: 1})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context gave %v", err)
	}
	if hits.Load() != 0 {
		t.Errorf("hits = %d, want 0 for a canceled context", hits.Load())
	}
}

func TestFileName(t *testing.T) {
	tests := map[string]string{
		"https://example.com/files/App-2.0.dmg": "App-2.0.dmg",
		"https://example.com/":                  "download",
		"https://example.com":                   "download",
		"https://example.com/a/b/":              "b",
		"::bad url":                             "download",
	}
	for in, want := range tests {
		if got := fileName(in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}

// tsURL builds an absolute URL on the test server from a request to it.
func tsURL(r *http.Request, path string) string {
	return "https://" + r.Host + path
}

func TestFilePauseKeepsPartAndResumesWithRange(t *testing.T) {
	payload := strings.Repeat("0123456789", 1000) // 10,000 bytes
	const firstChunk = 4000
	var (
		hits       atomic.Int32
		resumeFrom atomic.Int64
		gotRange   atomic.Value
		gotIfRange atomic.Value
	)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		w.Header().Set("ETag", `"v1"`)
		if n == 1 {
			w.Header().Set("Content-Length", "10000")
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(payload[:firstChunk]))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
			return
		}
		gotRange.Store(r.Header.Get("Range"))
		gotIfRange.Store(r.Header.Get("If-Range"))
		off, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-"))
		resumeFrom.Store(int64(off))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, len(payload)-1, len(payload)))
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)-off))
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte(payload[off:]))
	}))
	defer ts.Close()
	client := testClient(ts)
	dir := t.TempDir()

	ctx, cancel := context.WithCancelCause(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := File(ctx, client, ts.URL+"/App.dmg", dir, Options{Retries: -1})
		done <- err
	}()
	// Wait for the first chunk to be on disk, then pause.
	part := filepath.Join(dir, "App.dmg.part")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Stat(part); err == nil && fi.Size() > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel(ErrPaused)
	select {
	case err := <-done:
		if !errors.Is(err, ErrPaused) {
			t.Fatalf("paused download error = %v, want ErrPaused", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("paused download did not return")
	}
	fi, err := os.Stat(part)
	if err != nil {
		t.Fatalf(".part was not kept after pause: %v", err)
	}
	if fi.Size() == 0 || fi.Size() >= int64(len(payload)) {
		t.Fatalf(".part size = %d, want a partial file", fi.Size())
	}
	if _, err := os.Stat(part + ".meta"); err != nil {
		t.Fatalf("resume metadata missing: %v", err)
	}

	res, err := File(context.Background(), client, ts.URL+"/App.dmg", dir, Options{Retries: -1})
	if err != nil {
		t.Fatalf("resume failed: %v", err)
	}
	if hits.Load() != 2 {
		t.Errorf("server hits = %d, want 2", hits.Load())
	}
	if got := gotRange.Load(); got == nil || got.(string) != fmt.Sprintf("bytes=%d-", fi.Size()) {
		t.Errorf("Range = %v, want bytes=%d-", got, fi.Size())
	}
	if got := gotIfRange.Load(); got == nil || got.(string) != `"v1"` {
		t.Errorf("If-Range = %v, want ETag", got)
	}
	want := sha256.Sum256([]byte(payload))
	if res.Size != int64(len(payload)) || res.SHA256 != hex.EncodeToString(want[:]) {
		t.Errorf("resumed result = %+v, want size %d with full payload hash", res, len(payload))
	}
	if data, err := os.ReadFile(res.Path); err != nil || string(data) != payload {
		t.Errorf("resumed file differs: %v", err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Error(".part left behind after completion")
	}
	if _, err := os.Stat(part + ".meta"); !os.IsNotExist(err) {
		t.Error(".meta left behind after completion")
	}
}

func TestFileCancelRemovesPart(t *testing.T) {
	payload := strings.Repeat("x", 8192)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(payload[:2048]))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer ts.Close()
	dir := t.TempDir()
	part := filepath.Join(dir, "App.dmg.part")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := File(ctx, testClient(ts), ts.URL+"/App.dmg", dir, Options{Retries: -1})
		done <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Stat(part); err == nil && fi.Size() > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled download error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled download did not return")
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Error(".part kept after cancel")
	}
	if _, err := os.Stat(part + ".meta"); !os.IsNotExist(err) {
		t.Error(".meta kept after cancel")
	}
}
