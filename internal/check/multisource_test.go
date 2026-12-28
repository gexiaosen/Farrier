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
	"runtime"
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
  - url: Demo-2.4.0-arm64.AppImage
    sha256: cafebabe
    size: 400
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
		r.Candidate.DownloadURL != "macappstore://apps.apple.com/app/id42?mt=12" || r.Candidate.ReleaseNotes != "商店更新说明" {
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
	if runtime.GOOS != "darwin" {
		t.Skip("Homebrew Cask catalog fallback is macOS-only")
	}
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
	wantAutoSuffix := "/releases/Demo-2.4.0-arm64.zip"
	if runtime.GOOS == "linux" {
		wantAutoSuffix = "/releases/Demo-2.4.0-arm64.AppImage"
	}
	if auto.Candidate.Version != "2.4.0" || !strings.HasSuffix(auto.Candidate.DownloadURL, wantAutoSuffix) {
		t.Errorf("auto candidate = %+v, want suffix %s", auto.Candidate, wantAutoSuffix)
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

func TestRunAppStoreUniversalAppUsesMacVersion(t *testing.T) {
	var pageHits int
	var ts *httptest.Server
	ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lookup":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("country") != "cn" {
				io.WriteString(w, `{"resultCount":0,"results":[]}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resultCount": 1,
				"results": []map[string]any{{
					"trackId": 570610859, "bundleId": "com.example.universal",
					// The iOS version; the Mac storefront page still offers 9.31.
					"version": "9.56", "kind": "software",
					"features":         []string{"iosUniversal"},
					"supportedDevices": []string{"MacDesktop-MacDesktop", "iPhone17-iPhone17", "iPad16-iPad16"},
					"releaseNotes":     "iPad 更新说明",
					"trackViewUrl":     ts.URL + "/cn/app/it/id570610859",
				}},
			})
		case "/cn/app/it/id570610859":
			pageHits++
			if r.URL.Query().Get("platform") != "mac" {
				t.Errorf("page platform = %q", r.URL.Query().Get("platform"))
			}
			io.WriteString(w, `<html><script type="application/json" id="serialized-server-data">`+
				`{"data":[{"data":{"shelfMapping":{"mostRecentVersion":{"items":[{"primarySubtitle":"版本 9.31"}]}}}}]}`+
				`</script></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	apps := []model.InstalledApp{
		{BundleID: "com.example.universal", Name: "IT之家", ShortVersion: "9.31", AppStore: true},
	}
	results := Run(context.Background(), apps, Options{Client: newTLSClient(ts), Recipes: []recipes.Recipe{}, AppStoreBase: ts.URL})
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	if r := results[0]; r.Status != StatusUpToDate || r.Source != model.SourceAppStore || r.Latest != "9.31" || r.Candidate != nil {
		t.Errorf("universal app result = %+v", r)
	}
	if pageHits != 1 {
		t.Errorf("Mac page fetched %d times, want 1", pageHits)
	}
}

func TestRunAppStoreUniversalPageFailure(t *testing.T) {
	var ts *httptest.Server
	ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lookup" {
			http.NotFound(w, r)
			return
		}
		ver, name, id := "1.0.33", "Old", 1
		if r.URL.Query().Get("bundleId") == "com.example.new" {
			ver, name, id = "9.56", "New", 2
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"resultCount": 1,
			"results": []map[string]any{{
				"trackId": id, "trackName": name, "bundleId": r.URL.Query().Get("bundleId"),
				"version": ver, "kind": "software", "features": []string{"iosUniversal"},
				"supportedDevices": []string{"MacDesktop-MacDesktop"},
				"trackViewUrl":     ts.URL + "/cn/app/id" + map[bool]string{true: "2", false: "1"}[id == 2],
			}},
		})
	}))
	defer ts.Close()
	apps := []model.InstalledApp{
		// Lookup version is already older than installed: page failure must not turn into an error.
		{BundleID: "com.example.old", Name: "Old", ShortVersion: "1.0.34", AppStore: true},
		// Lookup claims an update and the Mac page cannot be verified: must be an error, never a false update.
		{BundleID: "com.example.new", Name: "New", ShortVersion: "9.31", AppStore: true},
	}
	results := Run(context.Background(), apps, Options{Client: newTLSClient(ts), Recipes: []recipes.Recipe{}, AppStoreBase: ts.URL})
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	if r := results[0]; r.Status != StatusUpToDate || r.Candidate != nil {
		t.Errorf("old listing result = %+v", r)
	}
	if r := results[1]; r.Status != StatusError || !strings.Contains(r.Error, "无法读取 Mac App Store 版本") {
		t.Errorf("new listing result = %+v", r)
	}
}
