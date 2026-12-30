// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testReleaseJSON = `{
  "tag_name": "v0.8.1",
  "name": "Tingo 0.8.1",
  "body": "Release notes here",
  "prerelease": false,
  "draft": false,
  "html_url": "https://github.com/tancheng33/tingo/releases/tag/v0.8.1",
  "published_at": "2026-12-20T10:00:00Z",
  "assets": [
    {"name": "latest.json", "size": 3490, "digest": "sha256:aa", "browser_download_url": "https://github.com/tancheng33/tingo/releases/download/v0.8.1/latest.json"},
    {"name": "Tingo_0.8.1_aarch64.dmg", "size": 14587090, "digest": "sha256:deadbeef", "browser_download_url": "https://github.com/tancheng33/tingo/releases/download/v0.8.1/Tingo_0.8.1_aarch64.dmg"}
  ]
}`

func ghTestClient(ts *httptest.Server) *http.Client {
	c := NewHTTPClient()
	c.Transport = ts.Client().Transport
	return c
}

func TestFetchGitHubRelease(t *testing.T) {
	var gotAuth, gotAccept, gotAPIHeader string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/tancheng33/tingo/releases/latest" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotAccept = r.Header.Get("Accept")
		gotAPIHeader = r.Header.Get("X-GitHub-Api-Version")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(testReleaseJSON))
	}))
	defer ts.Close()

	rel, fromCache, err := FetchGitHubRelease(context.Background(), "tancheng33/tingo", GitHubOptions{
		Client: ghTestClient(ts), Token: "t0ken", APIBase: ts.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fromCache {
		t.Error("first fetch reported as cached")
	}
	if rel.TagName != "v0.8.1" || rel.Body != "Release notes here" || len(rel.Assets) != 2 {
		t.Errorf("release = %+v", rel)
	}
	if gotAuth != "Bearer t0ken" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotAccept != "application/vnd.github+json" || gotAPIHeader != "2022-11-28" {
		t.Errorf("headers: accept=%q api=%q", gotAccept, gotAPIHeader)
	}

	re := regexp.MustCompile(`_aarch64\.dmg$`)
	asset, err := rel.PickAsset(re)
	if err != nil {
		t.Fatal(err)
	}
	if asset.Name != "Tingo_0.8.1_aarch64.dmg" || asset.Size != 14587090 || asset.Digest != "sha256:deadbeef" ||
		!strings.HasPrefix(asset.BrowserDownloadURL, "https://github.com/") {
		t.Errorf("asset = %+v", asset)
	}

	if _, err := rel.PickAsset(regexp.MustCompile(`windows\.exe$`)); err == nil || !strings.Contains(err.Error(), "no asset matches") {
		t.Errorf("PickAsset without a match: err = %v", err)
	}
}

func TestFetchGitHubReleaseETagCache(t *testing.T) {
	requests := 0
	var lastIfNoneMatch string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		lastIfNoneMatch = r.Header.Get("If-None-Match")
		if lastIfNoneMatch == `"e1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"e1"`)
		w.Write([]byte(testReleaseJSON))
	}))
	defer ts.Close()
	opts := GitHubOptions{Client: ghTestClient(ts), CacheDir: t.TempDir(), APIBase: ts.URL}

	first, fromCache, err := FetchGitHubRelease(context.Background(), "tancheng33/tingo", opts)
	if err != nil || fromCache {
		t.Fatalf("first: fromCache=%v err=%v", fromCache, err)
	}
	if lastIfNoneMatch != "" {
		t.Errorf("first request sent If-None-Match %q", lastIfNoneMatch)
	}
	second, fromCache, err := FetchGitHubRelease(context.Background(), "tancheng33/tingo", opts)
	if err != nil {
		t.Fatal(err)
	}
	if !fromCache {
		t.Error("second fetch was not served from the ETag cache")
	}
	if lastIfNoneMatch != `"e1"` {
		t.Errorf("second request If-None-Match = %q", lastIfNoneMatch)
	}
	if second.TagName != first.TagName || len(second.Assets) != len(first.Assets) {
		t.Errorf("cached release differs: %+v vs %+v", second, first)
	}
	if requests != 2 {
		t.Errorf("requests = %d, want 2", requests)
	}
	// The cache file is stored under the cache dir with a safe name.
	if _, err := os.Stat(filepath.Join(opts.CacheDir, "tancheng33__tingo.json")); err != nil {
		t.Errorf("cache file missing: %v", err)
	}
}

func TestFetchGitHubReleaseErrors(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"message":"Not Found"}`))
		}))
		defer ts.Close()
		_, _, err := FetchGitHubRelease(context.Background(), "owner/missing", GitHubOptions{Client: ghTestClient(ts), APIBase: ts.URL})
		if err == nil || !strings.Contains(err.Error(), "not found: owner/missing") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("rate limit", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1800000000")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		}))
		defer ts.Close()
		_, _, err := FetchGitHubRelease(context.Background(), "owner/repo", GitHubOptions{Client: ghTestClient(ts), APIBase: ts.URL})
		if err == nil || !strings.Contains(err.Error(), "rate limit exceeded") || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("server error", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(`{"message":"bad gateway"}`))
		}))
		defer ts.Close()
		_, _, err := FetchGitHubRelease(context.Background(), "owner/repo", GitHubOptions{Client: ghTestClient(ts), APIBase: ts.URL})
		if err == nil || !strings.Contains(err.Error(), "GitHub API 502") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("invalid repo", func(t *testing.T) {
		_, _, err := FetchGitHubRelease(context.Background(), "not-a-repo", GitHubOptions{})
		if err == nil || !strings.Contains(err.Error(), "invalid repository") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("http api base", func(t *testing.T) {
		_, _, err := FetchGitHubRelease(context.Background(), "owner/repo", GitHubOptions{APIBase: "http://example.com"})
		if err != ErrInsecureURL {
			t.Errorf("err = %v, want ErrInsecureURL", err)
		}
	})
	t.Run("missing tag", func(t *testing.T) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"assets": []any{}})
		}))
		defer ts.Close()
		_, _, err := FetchGitHubRelease(context.Background(), "owner/repo", GitHubOptions{Client: ghTestClient(ts), APIBase: ts.URL})
		if err == nil || !strings.Contains(err.Error(), "no tag_name") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestNormalizeTag(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"v1.2.3", "1.2.3"},
		{"V2.0", "2.0"},
		{"1.0.0", "1.0.0"},
		{"vNext", "vNext"},
		{"", ""},
		{" v0.8.1 ", "0.8.1"},
		// Product-prefixed tags: the version is the trailing part.
		{"spektralab-v2.5.0", "2.5.0"},
		{"SpektraLab-v2.5.0-beta.1", "2.5.0-beta.1"},
		{"app_v1.0.2", "1.0.2"},
		{"tool/1.4", "1.4"},
		{"release-2.4.1", "2.4.1"},
		// No trailing dotted version: left alone.
		{"nightly", "nightly"},
		{"release-2", "release-2"},
		{"20261226", "20261226"},
	} {
		if got := NormalizeTag(tt.in); got != tt.want {
			t.Errorf("NormalizeTag(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
