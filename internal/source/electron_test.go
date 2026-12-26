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
