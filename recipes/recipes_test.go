// SPDX-License-Identifier: GPL-3.0-or-later

package recipes

import (
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAll(t *testing.T) {
	list, err := All()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 4 {
		t.Fatalf("got %d built-in recipes, want at least 4", len(list))
	}
	ids := map[string]bool{}
	for _, r := range list {
		if ids[r.ID] {
			t.Errorf("duplicate recipe id %q", r.ID)
		}
		ids[r.ID] = true
		if r.Source != "" && r.Source != "github" && r.Source != "electron" && r.Source != "tauri" && r.Source != "json" {
			t.Errorf("recipe %s: source = %q", r.ID, r.Source)
		}
		if (r.Source == "electron" || r.Source == "tauri" || r.Source == "json") && r.FeedURL() == "" {
			t.Errorf("%s recipe %s has no feed", r.Source, r.ID)
		}
	}
	for _, want := range []string{
		"chatlab", "cicada", "clash-verge-rev", "clashmac", "evergarden", "farrier", "filee", "flclash", "fullfold", "godwit", "health-tick", "paste-memo", "pulse", "qoder-cn", "readest", "spektralab", "task-tick", "teleagent", "tingo", "utools",
	} {
		if !ids[want] {
			t.Errorf("built-in recipe %q is missing", want)
		}
	}
}

func TestFind(t *testing.T) {
	list, err := All()
	if err != nil {
		t.Fatal(err)
	}
	r, ok := Find(list, "io.github.tancheng33.tingo")
	if !ok || r.ID != "tingo" {
		t.Errorf("Find(tingo) = %+v, %v", r, ok)
	}
	if _, ok := Find(list, "com.example.nope"); ok {
		t.Error("Find found a recipe for an unknown bundle id")
	}
}

func TestElectronRecipeValidates(t *testing.T) {
	r := Recipe{
		ID: "demo-electron", BundleID: "com.example.electron", Source: "electron",
		Feed: "https://example.com/latest-mac.yml", FeedAMD64: "https://example.com/latest-mac-x64.yml",
		Asset: `\.dmg$`,
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("electron recipe: %v", err)
	}
	want := r.Feed
	if runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" {
		want = r.FeedAMD64
	}
	if r.FeedURL() != want {
		t.Errorf("FeedURL() = %q on %s/%s, want %q", r.FeedURL(), runtime.GOOS, runtime.GOARCH, want)
	}
}

func TestJSONRecipeValidatesAndPaths(t *testing.T) {
	r := Recipe{
		ID: "demo-json", BundleID: "com.example.json", Source: "json",
		Feed: "https://example.com/latest.json", Asset: `\.dmg$`,
		VersionPath: "release.version", URLPath: "release.files[0].url",
		PublicKey: "3d4017c3c843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c",
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("json recipe with hex key: %v", err)
	}
	r.PublicKey = "not-a-key"
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "public_key") {
		t.Errorf("bad public key error = %v", err)
	}
	r.PublicKey = "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"
	if err := r.Validate(); err != nil {
		t.Fatalf("json recipe: %v", err)
	}
	p := r.JSONPaths()
	if p.Version != "release.version" || p.URL != "release.files[0].url" || p.SHA256 != "sha256" || p.Signature != "signature" {
		t.Errorf("JSONPaths = %+v", p)
	}
	r2 := Recipe{ID: "tauri-key", BundleID: "com.example.tauri", Source: "tauri", Feed: "https://example.com/u.json", Asset: `\.zip$`,
		PublicKey: "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"}
	if err := r2.Validate(); err != nil {
		t.Errorf("tauri recipe with public key: %v", err)
	}
	r2.VersionPath = "version"
	if err := r2.Validate(); err == nil || !strings.Contains(err.Error(), "json field paths") {
		t.Errorf("tauri with json paths error = %v", err)
	}
}

func TestValidate(t *testing.T) {
	good := Recipe{ID: "demo", BundleID: "com.example.demo", Repo: "owner/name", Asset: `\.dmg$`}
	if err := good.Validate(); err != nil {
		t.Fatalf("good recipe: %v", err)
	}
	tests := []struct {
		name string
		edit func(*Recipe)
		want string
	}{
		{"bad id", func(r *Recipe) { r.ID = "Demo_App" }, "id"},
		{"no bundle id", func(r *Recipe) { r.BundleID = "" }, "bundle_id"},
		{"bad source", func(r *Recipe) { r.Source = "sparkle" }, "source"},
		{"electron no feed", func(r *Recipe) { r.Source = "electron"; r.Repo = "" }, "feed"},
		{"electron http feed", func(r *Recipe) { r.Source = "electron"; r.Repo = ""; r.Feed = "http://example.com/latest.yml" }, "feed"},
		{"electron with repo", func(r *Recipe) { r.Source = "electron"; r.Feed = "https://example.com/latest.yml" }, "repo"},
		{"bad repo", func(r *Recipe) { r.Repo = "just-a-name" }, "repo"},
		{"no asset", func(r *Recipe) { r.Asset = "" }, "asset"},
		{"bad regexp", func(r *Recipe) { r.Asset = "(" }, "asset"},
		{"bad amd64 regexp", func(r *Recipe) { r.AssetAMD64 = "[" }, "asset_amd64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := good
			tt.edit(&r)
			err := r.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Validate = %v, want an error mentioning %q", err, tt.want)
			}
		})
	}
}

func TestLoadFSRejectsUnknownFieldsAndDuplicates(t *testing.T) {
	fsys := fstest.MapFS{
		"a.yaml": {Data: []byte("id: demo\nbundle_id: com.example.demo\nrepo: a/b\nasset: x\ntypo_field: 1\n")},
	}
	if _, err := LoadFS(fsys); err == nil || !strings.Contains(err.Error(), "typo_field") {
		t.Errorf("unknown field: err = %v", err)
	}

	dup := fstest.MapFS{
		"a.yaml": {Data: []byte("id: demo\nbundle_id: com.example.a\nrepo: a/b\nasset: x\n")},
		"b.yaml": {Data: []byte("id: demo\nbundle_id: com.example.b\nrepo: c/d\nasset: y\n")},
	}
	if _, err := LoadFS(dup); err == nil || !strings.Contains(err.Error(), "duplicate id") {
		t.Errorf("duplicate id: err = %v", err)
	}
}
