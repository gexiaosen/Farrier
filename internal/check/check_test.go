// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/recipes"
)

const testFeed = `<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel>
<item><sparkle:version>20</sparkle:version><sparkle:shortVersionString>2.0</sparkle:shortVersionString><enclosure url="https://example.com/2.0.dmg" length="100" sparkle:edSignature="c2ln"/></item>
<item><sparkle:version>30</sparkle:version><sparkle:shortVersionString>3.0</sparkle:shortVersionString><sparkle:minimumSystemVersion>99</sparkle:minimumSystemVersion><enclosure url="https://example.com/3.0.dmg" length="100"/></item>
</channel></rss>`

func TestRun(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/feed.xml" {
			io.WriteString(w, testFeed)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport

	apps := []model.InstalledApp{
		{BundleID: "com.example.old", Name: "Old", BuildVersion: "19", SparkleFeed: ts.URL + "/feed.xml"},
		{BundleID: "com.example.current", Name: "Current", BuildVersion: "20", SparkleFeed: ts.URL + "/feed.xml"},
		{BundleID: "com.example.broken", Name: "Broken", BuildVersion: "1", SparkleFeed: ts.URL + "/missing"},
		{BundleID: "com.example.nofeed", Name: "NoFeed", BuildVersion: "1"},
		{BundleID: "com.example.http", Name: "Http", BuildVersion: "1", SparkleFeed: "http://example.com/feed.xml"},
	}
	results := Run(context.Background(), apps, Options{OSVersion: "27.0", Workers: 2, Client: client})
	if len(results) != 4 {
		t.Fatalf("got %d results, want 4 (the app without a feed is skipped)", len(results))
	}

	byID := map[string]Result{}
	for _, r := range results {
		byID[r.App.BundleID] = r
	}
	if r := byID["com.example.old"]; r.Status != StatusUpdateAvailable || r.Latest != "2.0" ||
		r.Candidate == nil || r.Candidate.Version != "20" || r.Candidate.EdSignature != "c2ln" {
		t.Errorf("old = %+v", r)
	}
	if r := byID["com.example.current"]; r.Status != StatusUpToDate || r.Latest != "2.0" || r.Candidate != nil {
		t.Errorf("current = %+v", r)
	}
	if r := byID["com.example.broken"]; r.Status != StatusError || r.Error == "" {
		t.Errorf("broken = %+v", r)
	}
	if r := byID["com.example.http"]; r.Status != StatusError || r.Error == "" {
		t.Errorf("http = %+v", r)
	}

	// Results keep the input order, skipping the app without a feed.
	wantOrder := []string{"com.example.old", "com.example.current", "com.example.broken", "com.example.http"}
	for i, id := range wantOrder {
		if results[i].App.BundleID != id {
			t.Errorf("results[%d] = %s, want %s", i, results[i].App.BundleID, id)
		}
	}
}

const testGHRelease = `{
  "tag_name": "v2.0",
  "body": "notes",
  "assets": [
    {"name": "demo-2.0-arm64.dmg", "size": 1234, "digest": "sha256:abc123", "browser_download_url": "https://github.com/owner/demo/releases/download/v2.0/demo-2.0-arm64.dmg"}
  ]
}`

func TestRunGitHub(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/owner/demo/releases/latest" {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, testGHRelease)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport

	list := []recipes.Recipe{
		{ID: "demo-old", BundleID: "com.example.gh.old", Repo: "owner/demo", Asset: `-arm64\.dmg$`},
		{ID: "demo-current", BundleID: "com.example.gh.current", Repo: "owner/demo", Asset: `-arm64\.dmg$`},
		{ID: "demo-skip", BundleID: "com.example.gh.skip", Repo: "owner/demo", Asset: `-arm64\.dmg$`},
		{ID: "demo-badasset", BundleID: "com.example.gh.badasset", Repo: "owner/demo", Asset: `-windows\.exe$`},
	}
	apps := []model.InstalledApp{
		{BundleID: "com.example.gh.old", Name: "Old", ShortVersion: "1.0", BuildVersion: "1.0"},
		{BundleID: "com.example.gh.current", Name: "Current", ShortVersion: "2.0", BuildVersion: "2.0"},
		{BundleID: "com.example.gh.skip", Name: "Skip", ShortVersion: "1.0", BuildVersion: "1.0", SkippedVersion: "2.0"},
		{BundleID: "com.example.gh.badasset", Name: "Bad", ShortVersion: "1.0"},
		{BundleID: "com.example.nosource", Name: "None", ShortVersion: "1.0"},
	}
	results := Run(context.Background(), apps, Options{
		OSVersion: "27.0", Client: client, Recipes: list,
		GitHub: source.GitHubOptions{APIBase: ts.URL},
	})
	if len(results) != 4 {
		t.Fatalf("got %d results, want 4 (the app without a source is skipped)", len(results))
	}
	byID := map[string]Result{}
	for _, r := range results {
		byID[r.App.BundleID] = r
	}
	if r := byID["com.example.gh.old"]; r.Status != StatusUpdateAvailable || r.Latest != "2.0" || r.Candidate == nil ||
		r.Candidate.Source != model.SourceGitHub || r.Candidate.Version != "2.0" || r.Candidate.ShortVersion != "2.0" ||
		r.Candidate.SHA256 != "sha256:abc123" || r.Candidate.Size != 1234 ||
		!strings.Contains(r.Candidate.DownloadURL, "demo-2.0-arm64.dmg") {
		t.Errorf("old = %+v (candidate %+v)", r, r.Candidate)
	}
	if r := byID["com.example.gh.current"]; r.Status != StatusUpToDate || r.Latest != "2.0" || r.Candidate != nil {
		t.Errorf("current = %+v", r)
	}
	if r := byID["com.example.gh.skip"]; r.Status != StatusSkipped || r.Latest != "2.0" || r.Candidate == nil {
		t.Errorf("skip = %+v", r)
	}
	if r := byID["com.example.gh.badasset"]; r.Status != StatusError || !strings.Contains(r.Error, "no asset matches") {
		t.Errorf("badasset = %+v", r)
	}
}

const githubNotesFeed = `<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel>
<item><sparkle:version>20</sparkle:version><sparkle:shortVersionString>2.0</sparkle:shortVersionString>
<sparkle:releaseNotesLink>https://github.com/owner/demo/releases/tag/v2.0</sparkle:releaseNotesLink>
<enclosure url="https://example.com/2.0.dmg" length="100" sparkle:edSignature="c2ln"/></item>
</channel></rss>`

func TestRunFetchesGitHubReleaseNotesForSparkleLink(t *testing.T) {
	failNotes := false
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.xml":
			io.WriteString(w, githubNotesFeed)
		case "/repos/owner/demo/releases/tags/v2.0":
			if failNotes {
				http.Error(w, "boom", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"tag_name":"v2.0","body":"### 修复\n- 解决启动卡顿\n- 支持新格式"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport
	apps := []model.InstalledApp{{BundleID: "com.example.s2", Name: "S2Arm", BuildVersion: "1", SparkleFeed: ts.URL + "/feed.xml"}}
	opts := Options{OSVersion: "27.0", Client: client, GitHub: source.GitHubOptions{APIBase: ts.URL}}

	results := Run(context.Background(), apps, opts)
	if len(results) != 1 || results[0].Candidate == nil {
		t.Fatalf("results = %+v", results)
	}
	notes := results[0].Candidate.ReleaseNotes
	if !strings.Contains(notes, "解决启动卡顿") || !strings.Contains(notes, "支持新格式") {
		t.Errorf("release notes = %q, want GitHub release body", notes)
	}

	// If the release API fails, the original GitHub link is kept as fallback.
	failNotes = true
	results = Run(context.Background(), apps, opts)
	if len(results) != 1 || results[0].Candidate == nil {
		t.Fatalf("fallback results = %+v", results)
	}
	if got := results[0].Candidate.ReleaseNotes; got != "https://github.com/owner/demo/releases/tag/v2.0" {
		t.Errorf("fallback notes = %q, want the release link", got)
	}
}

func TestRunElectronRecipe(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed/latest-mac.yml":
			io.WriteString(w, `version: 2.4.0
files:
  - url: Demo-2.4.0-arm64.dmg
    sha256: deadbeef
    size: 200
  - url: Demo-2.4.0-x64.dmg
    size: 300
path: Demo-2.4.0-arm64.dmg
releaseNotes: |
  ## 更新
  - 修复问题
`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport
	list := []recipes.Recipe{{
		ID: "demo-electron", BundleID: "com.example.electron", Source: "electron",
		Feed: ts.URL + "/feed/latest-mac.yml", Asset: `-arm64\.dmg$`, AssetAMD64: `-x64\.dmg$`,
	}}
	apps := []model.InstalledApp{
		{BundleID: "com.example.electron", Name: "Demo", ShortVersion: "2.0.0"},
		{BundleID: "com.example.electron.current", Name: "Current", ShortVersion: "2.4.0"},
	}
	// Second app needs its own recipe to be checked.
	list = append(list, recipes.Recipe{
		ID: "demo-electron-current", BundleID: "com.example.electron.current", Source: "electron",
		Feed: ts.URL + "/feed/latest-mac.yml", Asset: `-arm64\.dmg$`,
	})
	results := Run(context.Background(), apps, Options{Client: client, Recipes: list})
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	r := results[0]
	if r.Status != StatusUpdateAvailable || r.Latest != "2.4.0" || r.Candidate == nil {
		t.Fatalf("electron result = %+v", r)
	}
	wantAsset, wantSHA, wantSize := "Demo-2.4.0-arm64.dmg", "sha256:deadbeef", int64(200)
	if runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" {
		wantAsset, wantSHA, wantSize = "Demo-2.4.0-x64.dmg", "", 300
	}
	if r.Candidate.Source != model.SourceElectron || r.Candidate.SHA256 != wantSHA ||
		r.Candidate.Size != wantSize || !strings.HasSuffix(r.Candidate.DownloadURL, "/feed/"+wantAsset) ||
		!strings.Contains(r.Candidate.ReleaseNotes, "修复问题") {
		t.Errorf("candidate = %+v", r.Candidate)
	}
	if results[1].Status != StatusUpToDate || results[1].Candidate != nil {
		t.Errorf("up-to-date electron result = %+v", results[1])
	}
}
