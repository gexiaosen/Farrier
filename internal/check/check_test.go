// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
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
