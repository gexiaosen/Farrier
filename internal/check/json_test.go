// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/recipes"
)

func TestRunTauriAndGenericJSONRecipes(t *testing.T) {
	pub := base64.StdEncoding.EncodeToString(make([]byte, 32))
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tauri.json":
			io.WriteString(w, `{"version":"2.0.0","url":"App-2.0.0.tar.gz","signature":"c2ln","notes":"tauri notes"}`)
		case "/generic.json":
			io.WriteString(w, `{
				"release":{"version":"3.0.0","file":"App-3.0.0-arm64.dmg","sha256":"deadbeef","size":1234},
				"whats_new":["first","second"],"sig":"c2ln"
			}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport
	list := []recipes.Recipe{
		{ID: "tauri", BundleID: "com.example.tauri", Source: "tauri", Feed: ts.URL + "/tauri.json",
			Asset: `\.tar\.gz$`, PublicKey: pub},
		{ID: "json", BundleID: "com.example.json", Source: "json", Feed: ts.URL + "/generic.json",
			Asset: `-arm64\.dmg$`, PublicKey: pub,
			VersionPath: "release.version", URLPath: "release.file",
			SHA256Path: "release.sha256", SizePath: "release.size",
			NotesPath: "whats_new", SignaturePath: "sig"},
	}
	apps := []model.InstalledApp{
		{BundleID: "com.example.tauri", Name: "TauriApp", ShortVersion: "1.0.0"},
		{BundleID: "com.example.json", Name: "JSONApp", ShortVersion: "2.0.0"},
	}
	results := Run(context.Background(), apps, Options{Client: client, Recipes: list})
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	tr := results[0]
	if tr.Status != StatusUpdateAvailable || tr.Source != model.SourceTauri || tr.Candidate == nil {
		t.Fatalf("tauri result = %+v", tr)
	}
	if tr.Candidate.Ed25519Signature != "c2ln" || tr.Candidate.Ed25519PublicKey != pub ||
		tr.Candidate.DownloadURL != ts.URL+"/App-2.0.0.tar.gz" || tr.Candidate.ReleaseNotes != "tauri notes" {
		t.Errorf("tauri candidate = %+v", tr.Candidate)
	}
	jr := results[1]
	if jr.Status != StatusUpdateAvailable || jr.Source != model.SourceJSON || jr.Candidate == nil {
		t.Fatalf("json result = %+v", jr)
	}
	if jr.Candidate.Source != model.SourceJSON || jr.Candidate.SHA256 != "sha256:deadbeef" ||
		jr.Candidate.Size != 1234 || jr.Candidate.ReleaseNotes != "first\nsecond" ||
		jr.Candidate.Ed25519Signature != "c2ln" || jr.Candidate.DownloadURL != ts.URL+"/App-3.0.0-arm64.dmg" {
		t.Errorf("json candidate = %+v", jr.Candidate)
	}
}

func TestRunJSONOverrideUsesDefaultPaths(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"version": "2.1.0", "url": "/downloads/App-2.1.0.dmg", "size": 999, "notes": "notes",
		})
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport
	apps := []model.InstalledApp{{BundleID: "com.example.override", Name: "Override", ShortVersion: "2.0.0"}}
	results := Run(context.Background(), apps, Options{
		Client: client,
		Overrides: []model.SourceOverride{{
			BundleID: "com.example.override", Kind: model.SourceJSON,
			Value: ts.URL + "/latest.json", Asset: `\.dmg$`,
		}},
	})
	if len(results) != 1 || results[0].Status != StatusUpdateAvailable || results[0].Source != model.SourceJSON ||
		results[0].Candidate == nil || results[0].Candidate.Size != 999 ||
		results[0].Candidate.DownloadURL != ts.URL+"/downloads/App-2.1.0.dmg" {
		t.Errorf("json override results = %+v", results)
	}
}

func TestRunElectronCarriesSHA512(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `version: 2.4.0
files:
  - url: Demo-2.4.0-arm64.dmg
    sha512: aGVsbG8=
    size: 200
path: Demo-2.4.0-arm64.dmg
`)
	}))
	defer ts.Close()
	client := source.NewHTTPClient()
	client.Transport = ts.Client().Transport
	list := []recipes.Recipe{{
		ID: "demo-electron", BundleID: "com.example.electron", Source: "electron",
		Feed: ts.URL + "/latest-mac.yml", Asset: `-arm64\.dmg$`,
	}}
	results := Run(context.Background(), []model.InstalledApp{{BundleID: "com.example.electron", Name: "Demo", ShortVersion: "2.0.0"}}, Options{Client: client, Recipes: list})
	if len(results) != 1 || results[0].Candidate == nil {
		t.Fatalf("electron results = %+v", results)
	}
	if results[0].Candidate.SHA512 != "aGVsbG8=" || results[0].Candidate.SHA256 != "" {
		t.Errorf("candidate = %+v", results[0].Candidate)
	}
}
