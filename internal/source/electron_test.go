// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
)

const testElectronFeed = `version: 2.4.0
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
releaseDate: '2026-12-25T00:00:00.000Z'
releaseNotes: |
  ## 更新
  - 修复问题
`

func TestFetchElectronFeed(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/latest-mac.yml" {
			io.WriteString(w, testElectronFeed)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport

	feed, err := FetchElectronFeed(context.Background(), client, ts.URL+"/releases/latest-mac.yml")
	if err != nil {
		t.Fatal(err)
	}
	if feed.Version != "2.4.0" || len(feed.Files) != 3 {
		t.Fatalf("feed = %+v", feed)
	}
	if got := feed.Files[0].URL; got != ts.URL+"/releases/Demo-2.4.0-arm64.zip" {
		t.Errorf("relative URL = %q", got)
	}
	if got := feed.Files[2].URL; got != "https://cdn.example.com/Demo-2.4.0-x64.dmg" {
		t.Errorf("absolute URL = %q", got)
	}
	file, err := feed.PickFile(regexp.MustCompile(`-arm64\.dmg$`))
	if err != nil {
		t.Fatal(err)
	}
	if file.Size != 200 || file.SHA256 != "deadbeef" {
		t.Errorf("picked file = %+v", file)
	}
	if _, err := feed.PickFile(regexp.MustCompile(`-linux\.deb$`)); err == nil {
		t.Error("PickFile accepted a missing asset")
	}
}

func TestFetchElectronFeedAcceptsEmptyMapReleaseNotes(t *testing.T) {
	// Shipped by Qoder CN's latest-mac.yml; yaml.v3 rejects it for a string
	// field unless releaseNotes is decoded leniently.
	feedYAML := `version: 0.6.12
files:
  - url: Qoder-CN-mac-arm64.zip
    sha256: ee9e8d4477c46ac61771ce186f90e0780865442f84fbdf84d3813f692b34b3a6
    size: 376185380
path: Qoder-CN-mac-arm64.zip
releaseDate: 2026-12-23T08:26:23.065Z
releaseNotes: {}
`
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, feedYAML)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport
	feed, err := FetchElectronFeed(context.Background(), client, ts.URL+"/releases/latest-mac.yml")
	if err != nil {
		t.Fatal(err)
	}
	if feed.Version != "0.6.12" || feed.ReleaseNotes != "" {
		t.Fatalf("feed = %+v", feed)
	}
	file, err := feed.PickFile(regexp.MustCompile(`\.zip$`))
	if err != nil {
		t.Fatal(err)
	}
	if file.SHA256 != "ee9e8d4477c46ac61771ce186f90e0780865442f84fbdf84d3813f692b34b3a6" || file.Size != 376185380 {
		t.Errorf("picked file = %+v", file)
	}
}
