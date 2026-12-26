// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLookupAppStoreFallsBackToUSAndPrefersMacSoftware(t *testing.T) {
	var countries []string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lookup" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("entity") != "macSoftware" || r.URL.Query().Get("bundleId") != "com.example.mac" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		country := r.URL.Query().Get("country")
		countries = append(countries, country)
		w.Header().Set("Content-Type", "application/json")
		switch country {
		case "cn":
			// A different bundle id must never be treated as a match.
			io.WriteString(w, `{"resultCount":1,"results":[{"trackId":1,"bundleId":"com.example.other","version":"9.9","kind":"mac-software"}]}`)
		case "us":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resultCount": 3,
				"results": []map[string]any{
					{"trackId": 2, "bundleId": "com.example.mac", "version": "1.2", "kind": "software"},
					{"trackId": 3, "bundleId": "com.example.mac", "version": "2.0", "kind": "mac-software", "releaseNotes": "新版本", "fileSizeBytes": "12345"},
				},
			})
		}
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport

	rel, err := LookupAppStore(context.Background(), client, ts.URL, "com.example.mac")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(countries, ",") != "cn,us" {
		t.Errorf("countries = %v", countries)
	}
	if rel.TrackID != 3 || rel.Version != "2.0" || rel.ReleaseNotes != "新版本" {
		t.Errorf("release = %+v", rel)
	}
	if rel.TrackViewURL != "https://apps.apple.com/app/id3" {
		t.Errorf("track view url = %q", rel.TrackViewURL)
	}
}

func TestLookupAppStoreNotFound(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"resultCount":0,"results":[]}`)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport

	_, err := LookupAppStore(context.Background(), client, ts.URL, "com.example.missing")
	if err == nil || !strings.Contains(err.Error(), "App Store 没有找到 com.example.missing") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchMacAppStoreVersionParsesSerializedPage(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cn/app/id42" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("platform") != "mac" {
			t.Errorf("platform query = %q, want mac", r.URL.Query().Get("platform"))
		}
		if !strings.Contains(r.Header.Get("User-Agent"), "Macintosh") {
			t.Errorf("user agent = %q", r.Header.Get("User-Agent"))
		}
		io.WriteString(w, `<html><script type="application/json" id="serialized-server-data">`+
			`{"data":[{"data":{"shelfMapping":{"mostRecentVersion":{"items":[{"primarySubtitle":"版本 9.31","secondarySubtitle":"Fri Jul 10 2026"}]}}}}]}`+
			`</script></html>`)
	}))
	defer ts.Close()
	client := NewHTTPClient()
	client.Transport = ts.Client().Transport

	v, err := FetchMacAppStoreVersion(context.Background(), client, ts.URL+"/cn/app/id42?uo=4")
	if err != nil {
		t.Fatal(err)
	}
	if v != "9.31" {
		t.Errorf("version = %q, want 9.31", v)
	}
}

func TestParseMacVersionHTML(t *testing.T) {
	serialized := `<script type="application/json" id="serialized-server-data">{"data":[{"data":{"shelfMapping":{"mostRecentVersion":{"items":[{"primarySubtitle":"Version 3.50.0"}]}}}}]}</script>`
	legacy := `<p class="l-column small-6 medium-12 whats-new__latest__version">Version 2.1.4</p>`
	fallback := `... "primarySubtitle":"版本 7.8.9" ...`
	cases := map[string]string{
		serialized:                     "3.50.0",
		legacy:                         "2.1.4",
		fallback:                       "7.8.9",
		`<html>no version here</html>`: "",
	}
	for html, want := range cases {
		if got := parseMacVersionHTML([]byte(html)); got != want {
			t.Errorf("parseMacVersionHTML = %q, want %q for %s", got, want, html)
		}
	}
}

func TestAppStoreUniversalNeedsMacPageAndDeepLink(t *testing.T) {
	u := &AppStoreRelease{Kind: "software", Features: []string{"iosUniversal"}, SupportedDevices: []string{"MacDesktop-MacDesktop", "iPhone17-iPhone17"}, TrackViewURL: "https://apps.apple.com/cn/app/id42"}
	if !u.NeedsMacVersionPage() {
		t.Error("universal app should read Mac storefront version")
	}
	native := &AppStoreRelease{Kind: "mac-software", TrackViewURL: "https://apps.apple.com/cn/app/id42"}
	if native.NeedsMacVersionPage() {
		t.Error("native mac-software must not fetch the web page")
	}
	if (&AppStoreRelease{Kind: "software", TrackViewURL: ""}).NeedsMacVersionPage() {
		t.Error("empty URL must not fetch a page")
	}
	if got := AppStoreDeepLink(42, "https://apps.apple.com/cn/app/id42"); got != "macappstore://apps.apple.com/app/id42?mt=12" {
		t.Errorf("deep link = %q", got)
	}
	if got := AppStoreDeepLink(0, "https://apps.apple.com/cn/app/id42?uo=4"); got != "macappstore://apps.apple.com/cn/app/id42?mt=12&uo=4" {
		t.Errorf("fallback deep link = %q", got)
	}
}
