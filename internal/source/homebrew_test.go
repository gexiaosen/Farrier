// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

const testCaskJSON = `[
 {"token":"demo","version":"2.3.1,25428","url":"https://example.com/Demo-2.3.1.dmg","sha256":"` + testDigest + `","auto_updates":true,"artifacts":[{"app":"Demo.app"}]},
 {"token":"no-check","version":"1.0.0","url":"https://example.com/NoCheck.dmg","sha256":"no_check","artifacts":[{"app":["NoCheck.app"]}]},
 {"token":"old","version":"1.0","url":"http://example.com/Old.dmg","deprecated":true,"artifacts":[{"app":"Old.app"}]},
 {"token":"templated","version":"3.0.0","url":"https://example.com/#{version}/Templated.dmg","artifacts":[{"app":"Templated.app"}]},
 {"token":"dup-a","version":"1.0.0","url":"https://example.com/A.dmg","artifacts":[{"app":"Dup.app"}]},
 {"token":"dup-b","version":"1.1.0","url":"https://example.com/B.dmg","artifacts":[{"app":"Dup.app"}]},
 {"token":"parallels","version":"27.1.0-58756","url":"https://example.com/P.dmg","artifacts":[{"app":"Parallels Desktop.app"}]},
 {"token":"parallels@26","version":"26.0.0","url":"https://example.com/P26.dmg","artifacts":[{"app":"Parallels Desktop.app"}]},
 {"token":"xmind","version":"27.01.05089","url":"https://example.com/X.dmg","artifacts":[{"app":"Xmind.app"}]},
 {"token":"xmind@beta","version":"28.0.0","url":"https://example.com/XB.dmg","artifacts":[{"app":"Xmind.app"}]},
 {"token":"quiet","version":"11.3.1","url":"https://example.com/Q.dmg","artifacts":[{"app":["Quiet.app"]},{"zap":[{"trash":["~/Library/Application Support/com.apple.sharedfilelist/com.apple.LSSharedFileList.ApplicationRecentDocuments/quiet.sfl*","~/Library/Application Support/Quiet*","~/Library/Preferences/Quiet.plist"]}]}]},
 {"token":"quiet-md","version":"0.2.17","url":"https://example.com/QM.dmg","artifacts":[{"app":["Quiet.app"]},{"zap":[{"trash":["~/Library/Application Support/quiet-md","~/Library/Caches/com.s1dashu.quietmd","~/Library/Preferences/com.s1dashu.quietmd.plist"]}]}]}
]`

func TestCaskCatalogParseAndMatch(t *testing.T) {
	cat, err := NewCaskCatalog([]byte(testCaskJSON))
	if err != nil {
		t.Fatal(err)
	}
	c := cat.ByToken["demo"]
	if c == nil {
		t.Fatal("demo cask missing")
	}
	if got := c.AppNames(); len(got) != 1 || got[0] != "Demo.app" {
		t.Errorf("AppNames = %v", got)
	}
	if got := c.CompareVersion(); got != "2.3.1" {
		t.Errorf("CompareVersion = %q", got)
	}
	if got := c.DownloadSHA256(); got != testDigest {
		t.Errorf("DownloadSHA256 = %q", got)
	}
	if !c.Usable() || !c.AutoUpdates {
		t.Errorf("demo cask should be usable and auto-updating: %+v", c)
	}
	if got := cat.ByToken["no-check"].DownloadSHA256(); got != "" {
		t.Errorf("no_check digest = %q, want empty", got)
	}
	if got := cat.ByToken["no-check"].CompareVersion(); got != "1.0.0" {
		t.Errorf("no-check version = %q", got)
	}
	for _, token := range []string{"old", "templated"} {
		if cat.ByToken[token].Usable() {
			t.Errorf("%s should not be usable", token)
		}
	}
	if got := (&Cask{Version: "v7.0.0_260812_01,9.9.33"}).CompareVersion(); got != "7.0.0" {
		t.Errorf("build suffix CompareVersion = %q", got)
	}
	got, ok := cat.MatchCask("/Applications/Demo.app")
	if !ok || got.Token != "demo" {
		t.Errorf("MatchCask demo = %v, %v", got, ok)
	}
	if got, ok := cat.MatchCask("/Applications/NoCheck.app"); !ok || got.Token != "no-check" {
		t.Errorf("MatchCask NoCheck = %v, %v", got, ok)
	}
	if _, ok := cat.MatchCask("/Applications/Dup.app"); ok {
		t.Error("ambiguous app name should not match")
	}
	if _, ok := cat.MatchCask("/Applications/Old.app"); ok {
		t.Error("deprecated cask should not match")
	}
	if _, ok := cat.MatchCask("Demo"); ok {
		t.Error("non-.app path should not match")
	}
	if got, ok := cat.ResolveCask("/Applications/Parallels Desktop.app", "27.1.0", ""); !ok || got.Token != "parallels" {
		t.Errorf("ResolveCask parallels = %v, %v", got, ok)
	}
	if got, ok := cat.ResolveCask("/Applications/Xmind.app", "26.01.07145", ""); !ok || got.Token != "xmind" {
		t.Errorf("ResolveCask xmind = %v, %v", got, ok)
	}
	if got, ok := cat.ResolveCask("/Applications/Quiet.app", "0.2.17", ""); !ok || got.Token != "quiet-md" {
		t.Errorf("ResolveCask quiet-md = %v, %v", got, ok)
	}
	if got := cat.ByToken["quiet-md"].BundleIDs(); len(got) != 1 || got[0] != "com.s1dashu.quietmd" {
		t.Errorf("quiet-md BundleIDs = %v", got)
	}
	if got := cat.ByToken["quiet"].BundleIDs(); len(got) != 0 {
		t.Errorf("quiet BundleIDs = %v, want none", got)
	}
	// Installed version is newer than either cask: the bundle ID in cleanup
	// metadata must identify quiet-md instead of falling back to token "quiet".
	if got, ok := cat.ResolveCask("/Applications/Quiet.app", "0.2.18", "com.s1dashu.quietmd"); !ok || got.Token != "quiet-md" {
		t.Errorf("ResolveCask quiet-md by bundle ID = %v, %v", got, ok)
	}
	if got, ok := cat.ResolveCask("/Applications/Quiet.app", "0.2.18", "COM.S1DASHU.QUIETMD"); !ok || got.Token != "quiet-md" {
		t.Errorf("ResolveCask quiet-md by case-insensitive bundle ID = %v, %v", got, ok)
	}
	if got, ok := cat.ResolveCask("/Applications/Quiet.app", "0.2.18", ""); ok {
		t.Errorf("ResolveCask without identity should not guess, got %v", got)
	}
	if got, ok := cat.ResolveCask("/Applications/Quiet.app", "11.4.0", "com.example.tryquiet"); !ok || got.Token != "quiet" {
		t.Errorf("ResolveCask quiet after excluding contradicted bundle ID = %v, %v", got, ok)
	}
	if _, ok := cat.ResolveCask("/Applications/Dup.app", "9.9.9", ""); ok {
		t.Error("unresolved ambiguity should still not match")
	}
}

func TestLoadCaskCatalogCachesAndRevalidates(t *testing.T) {
	var requests, notModified int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			atomic.AddInt32(&notModified, 1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		io.WriteString(w, testCaskJSON)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport
	cacheDir := t.TempDir()
	now := time.Unix(1_800_000_000, 0)
	opts := HomebrewOptions{
		CatalogURL: ts.URL + "/cask.json",
		CacheDir:   cacheDir,
		Client:     client,
		Now:        func() time.Time { return now },
	}

	cat, err := LoadCaskCatalog(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.ByToken["demo"]; !ok {
		t.Fatal("demo missing from catalog")
	}
	if atomic.LoadInt32(&requests) != 1 {
		t.Fatalf("requests after first load = %d", requests)
	}
	// Within the TTL the on-disk cache answers without network access.
	now = now.Add(1 * time.Hour)
	if _, err := LoadCaskCatalog(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&requests) != 1 {
		t.Fatalf("requests within TTL = %d, want 1", requests)
	}
	// After the TTL the cached ETag is revalidated and a 304 reuses the cache.
	now = now.Add(12 * time.Hour)
	cat, err = LoadCaskCatalog(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.ByToken["demo"]; !ok {
		t.Fatal("demo missing after revalidation")
	}
	if atomic.LoadInt32(&requests) != 2 || atomic.LoadInt32(&notModified) != 1 {
		t.Errorf("requests=%d notModified=%d", requests, notModified)
	}
	for _, name := range []string{"cask.json", "cask.meta.json"} {
		if _, err := os.Stat(filepath.Join(cacheDir, name)); err != nil {
			t.Errorf("cache file %s: %v", name, err)
		}
	}
}

func TestLoadCaskCatalogFallsBackToStaleCache(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, "cask.json"), []byte(testCaskJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	// Fetched long ago, so the cache is stale and a network fetch is tried;
	// the server is unreachable, and the stale catalog is still returned.
	meta := `{"etag":"\"old\"","fetched_at":1}`
	if err := os.WriteFile(filepath.Join(cacheDir, "cask.meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport
	cat, err := LoadCaskCatalog(context.Background(), HomebrewOptions{
		CatalogURL: ts.URL + "/cask.json",
		CacheDir:   cacheDir,
		Client:     client,
	})
	if err != nil {
		t.Fatalf("stale cache fallback failed: %v", err)
	}
	if _, ok := cat.ByToken["demo"]; !ok {
		t.Error("stale catalog lost demo")
	}
}

func TestLoadCaskCatalogRejectsInsecureEndpointWithoutCache(t *testing.T) {
	_, err := LoadCaskCatalog(context.Background(), HomebrewOptions{CatalogURL: "http://example.com/cask.json"})
	if err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("err = %v, want insecure URL error", err)
	}
}
