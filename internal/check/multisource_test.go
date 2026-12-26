// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/recipes"
)

const testCaskDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

const testElectronFeedCheck = `version: 2.4.0
files:
  - url: Demo-2.4.0-arm64.zip
    sha512: abc
    size: 100
  - url: Demo-2.4.0-arm64.dmg
    sha256: deadbeef
    size: 200
  - url: https://cdn.example.com/Demo-2.4.0-x64.dmg
    size: 300
path: Demo-2.4.0-arm64.zip
releaseNotes: |
  ## 更新
  - 修复问题
`

const checkCaskCatalog = `[
 {"token":"demo","version":"2.3.1,25428","url":"https://example.com/Demo-2.3.1.dmg","sha256":"` + testCaskDigest + `","auto_updates":true,"artifacts":[{"app":"Demo.app"}]},
 {"token":"other","version":"5.0.0","url":"https://example.com/Other-5.dmg","sha256":"no_check","artifacts":[{"app":"Other.app"}]}
]`

func newTLSClient(ts *httptest.Server) *http.Client {
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport
	return client
}

func TestDescribePriority(t *testing.T) {
	appDir := filepath.Join(t.TempDir(), "Auto.app")
	resDir := filepath.Join(appDir, "Contents", "Resources")
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "app-update.yml"), []byte("provider: generic\nurl: https://updates.example.com/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := model.InstalledApp{
		BundleID: "com.example.auto", Name: "Auto", Path: appDir,
		AppStore: true, SparkleFeed: "https://example.com/feed.xml",
	}
	list := []recipes.Recipe{{ID: "auto", BundleID: "com.example.auto", Repo: "acme/auto", Asset: `\.dmg$`}}

	got := Describe(app, list, nil)
	want := []model.SourceKind{model.SourceAppStore, model.SourceSparkle, model.SourceGitHub, model.SourceElectron}
	if len(got) != len(want) {
		t.Fatalf("Describe = %+v, want kinds %v", got, want)
	}
	for i := range want {
		if got[i].Kind != want[i] {
			t.Errorf("Describe[%d] = %s, want %s", i, got[i].Kind, want[i])
		}
	}

	ov := []model.SourceOverride{{BundleID: "com.example.auto", Kind: model.SourceHomebrew, Value: "auto-cask"}}
	if got := Describe(app, list, ov); len(got) != 1 || got[0].Kind != model.SourceHomebrew || got[0].Detail != "auto-cask" {
		t.Errorf("Describe with override = %+v", got)
	}
	app.ManagedBy = "Setapp"
	if got := Describe(app, list, nil); len(got) != 0 {
		t.Errorf("managed app Describe = %+v, want none", got)
	}
	if HasSource(app, list) {
		t.Error("managed app must not report HasSource")
	}
}

func TestRunAppStoreAndManaged(t *testing.T) {
	var sparkleHit int
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lookup":
			bundle := r.URL.Query().Get("bundleId")
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("country") != "cn" {
				io.WriteString(w, `{"resultCount":0,"results":[]}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resultCount": 1,
				"results": []map[string]any{{
					"trackId": 42, "bundleId": bundle, "version": "4.0",
					"kind": "mac-software", "releaseNotes": "商店更新说明",
					"trackViewUrl": "https://apps.apple.com/cn/app/id42",
				}},
			})
		case "/feed.xml":
			sparkleHit++
			io.WriteString(w, testFeed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	apps := []model.InstalledApp{
		// App Store wins over the Sparkle feed that is also present.
		{BundleID: "com.example.mas", Name: "MAS", ShortVersion: "1.0", AppStore: true, SparkleFeed: ts.URL + "/feed.xml"},
		{BundleID: "com.example.mas.current", Name: "MAS Current", ShortVersion: "4.0", AppStore: true},
		{BundleID: "com.example.setapp", Name: "Setapp App", ShortVersion: "1.0", SparkleFeed: ts.URL + "/feed.xml", ManagedBy: "Setapp"},
	}
	results := Run(context.Background(), apps, Options{
		Client: newTLSClient(ts), Recipes: []recipes.Recipe{}, AppStoreBase: ts.URL,
	})
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2 (managed app skipped): %+v", len(results), results)
	}
	r := results[0]
	if r.App.BundleID != "com.example.mas" || r.Status != StatusUpdateAvailable || r.Source != model.SourceAppStore {
		t.Fatalf("mas result = %+v", r)
	}
	if r.Candidate == nil || r.Candidate.Source != model.SourceAppStore || r.Candidate.Version != "4.0" ||
		r.Candidate.DownloadURL != "https://apps.apple.com/cn/app/id42" || r.Candidate.ReleaseNotes != "商店更新说明" {
		t.Errorf("mas candidate = %+v", r.Candidate)
	}
	r2 := results[1]
	if r2.App.BundleID != "com.example.mas.current" || r2.Status != StatusUpToDate || r2.Source != model.SourceAppStore || r2.Latest != "4.0" {
		t.Errorf("current result = %+v", r2)
	}
	if sparkleHit != 0 {
		t.Errorf("Sparkle feed fetched %d times; App Store should win", sparkleHit)
	}
}

func TestRunHomebrewCatalogFallbackAndOverrides(t *testing.T) {
	var catalogHits int
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cask.json" {
			catalogHits++
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, checkCaskCatalog)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	apps := []model.InstalledApp{
		{BundleID: "com.example.demo", Name: "Demo", Path: "/Applications/Demo.app", ShortVersion: "2.0"},
		{BundleID: "com.example.demo.current", Name: "Demo Current", Path: "/Applications/Demo.app", ShortVersion: "2.3.1"},
		{BundleID: "com.example.plain", Name: "No Match", Path: "/Applications/NoMatch.app", ShortVersion: "1.0"},
		{BundleID: "com.example.custom", Name: "Custom", Path: "/Applications/Custom.app", ShortVersion: "1.0"},
		{BundleID: "com.example.missing", Name: "Missing", Path: "/Applications/Missing.app", ShortVersion: "1.0"},
	}
	overrides := []model.SourceOverride{
		{BundleID: "com.example.custom", Kind: model.SourceHomebrew, Value: "other"},
		{BundleID: "com.example.missing", Kind: model.SourceHomebrew, Value: "no-such-cask"},
	}
	results := Run(context.Background(), apps, Options{
		Client: newTLSClient(ts), Recipes: []recipes.Recipe{},
		HomebrewURL: ts.URL + "/cask.json", HomebrewCacheDir: t.TempDir(), Overrides: overrides,
	})
	if catalogHits != 1 {
		t.Errorf("catalog fetched %d times, want 1", catalogHits)
	}
	if len(results) != 4 {
		t.Fatalf("got %d results, want 4 (NoMatch skipped): %+v", len(results), results)
	}
	byID := map[string]Result{}
	for _, r := range results {
		byID[r.App.BundleID] = r
	}
	r := byID["com.example.demo"]
	if r.Status != StatusUpdateAvailable || r.Source != model.SourceHomebrew || r.Candidate == nil {
		t.Fatalf("demo result = %+v", r)
	}
	if r.Candidate.Version != "2.3.1" || r.Candidate.DownloadURL != "https://example.com/Demo-2.3.1.dmg" ||
		r.Candidate.SHA256 != "sha256:"+testCaskDigest || r.Candidate.Source != model.SourceHomebrew {
		t.Errorf("demo candidate = %+v", r.Candidate)
	}
	if r := byID["com.example.demo.current"]; r.Status != StatusUpToDate || r.Source != model.SourceHomebrew || r.Latest != "2.3.1" {
		t.Errorf("demo current = %+v", r)
	}
	if r := byID["com.example.custom"]; r.Status != StatusUpdateAvailable || r.Source != model.SourceHomebrew || r.Candidate == nil || r.Candidate.Version != "5.0.0" || r.Candidate.SHA256 != "" {
		t.Errorf("custom override = %+v", r)
	}
	if r := byID["com.example.missing"]; r.Status != StatusError || r.Source != model.SourceHomebrew || !strings.Contains(r.Error, "no-such-cask") {
		t.Errorf("missing override = %+v", r)
	}
}

func TestRunElectronAutoDiscoveryAndOverride(t *testing.T) {
	appDir := filepath.Join(t.TempDir(), "Demo.app")
	resDir := filepath.Join(appDir, "Contents", "Resources")
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest-mac.yml":
			io.WriteString(w, testElectronFeedCheck)
		case "/feed.xml":
			io.WriteString(w, `<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel>
<item><sparkle:version>9.0</sparkle:version><sparkle:shortVersionString>9.0</sparkle:shortVersionString><enclosure url="https://example.com/9.dmg" length="1"/></item></channel></rss>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	if err := os.WriteFile(filepath.Join(resDir, "app-update.yml"),
		[]byte("provider: generic\nurl: "+ts.URL+"/releases/\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	apps := []model.InstalledApp{
		{BundleID: "com.example.auto", Name: "Auto", Path: appDir, ShortVersion: "1.0"},
		// The manual override must beat both the Sparkle feed and the
		// bundle's own app-update.yml.
		{BundleID: "com.example.override", Name: "Override", Path: appDir, ShortVersion: "1.0", SparkleFeed: ts.URL + "/feed.xml"},
	}
	overrides := []model.SourceOverride{{
		BundleID: "com.example.override", Kind: model.SourceElectron,
		Value: ts.URL + "/releases/latest-mac.yml", Asset: `-arm64\.dmg$`,
	}}
	results := Run(context.Background(), apps, Options{
		Client: newTLSClient(ts), Recipes: []recipes.Recipe{}, Overrides: overrides,
	})
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(results), results)
	}
	auto := results[0]
	if auto.Source != model.SourceElectron || auto.Status != StatusUpdateAvailable || auto.Candidate == nil {
		t.Fatalf("auto result = %+v", auto)
	}
	if auto.Candidate.Version != "2.4.0" || !strings.HasSuffix(auto.Candidate.DownloadURL, "/releases/Demo-2.4.0-arm64.zip") {
		t.Errorf("auto candidate = %+v", auto.Candidate)
	}
	ov := results[1]
	if ov.Source != model.SourceElectron || ov.Status != StatusUpdateAvailable || ov.Candidate == nil {
		t.Fatalf("override result = %+v", ov)
	}
	if ov.Candidate.Version != "2.4.0" || !strings.HasSuffix(ov.Candidate.DownloadURL, "-arm64.dmg") || ov.Candidate.SHA256 != "sha256:deadbeef" {
		t.Errorf("override candidate = %+v", ov.Candidate)
	}
}

func TestRunStaticSourceBeatsHomebrewCatalog(t *testing.T) {
	var catalogHits int
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.xml":
			io.WriteString(w, testFeed)
		case "/cask.json":
			catalogHits++
			io.WriteString(w, checkCaskCatalog)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	apps := []model.InstalledApp{{
		BundleID: "com.example.sparkle", Name: "Demo", Path: "/Applications/Demo.app",
		ShortVersion: "1.0", SparkleFeed: ts.URL + "/feed.xml",
	}}
	results := Run(context.Background(), apps, Options{
		OSVersion: "27.0", Client: newTLSClient(ts), Recipes: []recipes.Recipe{},
		HomebrewURL: ts.URL + "/cask.json", HomebrewCacheDir: t.TempDir(),
	})
	if len(results) != 1 || results[0].Source != model.SourceSparkle || results[0].Status != StatusUpdateAvailable {
		t.Fatalf("results = %+v", results)
	}
	if catalogHits != 0 {
		t.Errorf("catalog fetched %d times, want 0: Sparkle covers the app", catalogHits)
	}
}
