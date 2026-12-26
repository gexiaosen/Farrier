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
