// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testClient(ts *httptest.Server) *http.Client {
	c := NewHTTPClient()
	c.Transport = ts.Client().Transport // trusts the test server's certificate
	return c
}

func TestFetchAppcast(t *testing.T) {
	var gotUA string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/feed.xml":
			io.WriteString(w, syntheticFeed)
		case "/moved":
			http.Redirect(w, r, tsURL(r, "/feed.xml"), http.StatusFound)
		case "/to-http":
			http.Redirect(w, r, "http://example.com/feed.xml", http.StatusFound)
		case "/too-many":
			http.Redirect(w, r, tsURL(r, "/too-many"), http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	client := testClient(ts)
	ctx := context.Background()

	feed, err := FetchAppcast(ctx, client, ts.URL+"/feed.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := feed.Latest("27.0"); !ok {
		t.Error("fetched feed has no release")
	}
	if gotUA != UserAgent {
		t.Errorf("User-Agent = %q, want %q", gotUA, UserAgent)
	}

	// https -> https redirects are followed.
	if _, err := FetchAppcast(ctx, client, ts.URL+"/moved"); err != nil {
		t.Errorf("https redirect: %v", err)
	}

	if _, err := FetchAppcast(ctx, client, ts.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404 gave %v, want an HTTP 404 error", err)
	}
	if _, err := FetchAppcast(ctx, client, "http://example.com/feed.xml"); !errors.Is(err, ErrInsecureURL) {
		t.Errorf("http feed gave %v, want ErrInsecureURL", err)
	}
	if _, err := FetchAppcast(ctx, client, ts.URL+"/to-http"); !errors.Is(err, ErrInsecureURL) {
		t.Errorf("redirect to http gave %v, want ErrInsecureURL", err)
	}
	if _, err := FetchAppcast(ctx, client, ts.URL+"/too-many"); err == nil || !strings.Contains(err.Error(), "redirects") {
		t.Errorf("redirect loop gave %v, want a redirect error", err)
	}
}

func TestGetEnforcesSizeLimit(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, strings.Repeat("x", 100))
	}))
	defer ts.Close()
	if _, err := get(context.Background(), testClient(ts), ts.URL, 10); err == nil {
		t.Error("response larger than the limit was accepted")
	}
	if _, err := get(context.Background(), testClient(ts), ts.URL, 100); err != nil {
		t.Errorf("response at the limit rejected: %v", err)
	}
}

// tsURL builds an absolute URL on the test server from a request to it.
func tsURL(r *http.Request, path string) string {
	return "https://" + r.Host + path
}
