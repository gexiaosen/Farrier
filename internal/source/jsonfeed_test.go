// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchJSONFeedNestedPathsAndRelativeURL(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/updates/latest.json" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `{
			"release": {
				"version": "3.2.1",
				"files": [
					{"url": "App-3.2.1-arm64.dmg", "size": 123456, "sha256": "deadbeef"}
				]
			},
			"whats_new": ["修复问题", "优化性能"],
			"signature": "c2ln"
		}`)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport
	paths := JSONPaths{
		Version: "release.version", URL: "release.files[0].url",
		SHA256: "release.files[0].sha256", Size: "release.files[0].size",
		Notes: "whats_new", Signature: "signature",
	}
	feed, err := FetchJSONFeed(context.Background(), client, ts.URL+"/updates/latest.json", paths)
	if err != nil {
		t.Fatal(err)
	}
	if feed.Version != "3.2.1" || !strings.HasSuffix(feed.URL, "/updates/App-3.2.1-arm64.dmg") ||
		feed.Size != 123456 || feed.SHA256 != "deadbeef" || feed.Signature != "c2ln" ||
		feed.Notes != "修复问题\n优化性能" {
		t.Errorf("feed = %+v", feed)
	}
}

func TestFetchJSONFeedRejectsMissingFieldsAndInsecureURL(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing.json":
			io.WriteString(w, `{"version":"1.0"}`)
		case "/http.json":
			io.WriteString(w, `{"version":"1.0","url":"http://example.com/a.dmg"}`)
		default:
			io.WriteString(w, `{"version":"1.0","url":"https://example.com/a.dmg"}`)
		}
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport
	paths := DefaultJSONPaths()
	if _, err := FetchJSONFeed(context.Background(), client, ts.URL+"/missing.json", paths); err == nil || !strings.Contains(err.Error(), "download URL") {
		t.Errorf("missing URL error = %v", err)
	}
	if _, err := FetchJSONFeed(context.Background(), client, ts.URL+"/http.json", paths); err == nil {
		t.Error("http download URL was accepted")
	}
	if _, err := FetchJSONFeed(context.Background(), client, "http://example.com/a.json", paths); err == nil {
		t.Error("http feed URL was accepted")
	}
}
