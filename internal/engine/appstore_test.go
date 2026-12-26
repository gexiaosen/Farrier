// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

func TestAppStoreCheckAndUpgradeHandoff(t *testing.T) {
	var downloads int
	const (
		viewURL     = "https://apps.apple.com/cn/app/id42"
		deepLinkURL = "macappstore://apps.apple.com/app/id42?mt=12"
	)
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lookup":
			if r.URL.Query().Get("country") != "cn" {
				io.WriteString(w, `{"resultCount":0,"results":[]}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resultCount": 1,
				"results": []map[string]any{{
					"trackId": 42, "bundleId": "com.example.mas", "version": "3.0",
					"kind": "mac-software", "releaseNotes": "商店说明", "trackViewUrl": viewURL,
				}},
			})
		default:
			downloads++
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &Engine{
		Store:        st,
		OSVersion:    "26.0",
		Recipes:      []recipes.Recipe{},
		Client:       ts.Client(),
		CacheDir:     t.TempDir(),
		Now:          func() time.Time { return time.Unix(1_800_000_000, 0) },
		AppStoreBase: ts.URL,
		HomebrewURL:  ts.URL + "/cask.json",
	}
	app := model.InstalledApp{BundleID: "com.example.mas", Name: "MAS", Path: "/Applications/MAS.app", ShortVersion: "2.0", AppStore: true}
	if err := st.SyncApps([]model.InstalledApp{app}, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}

	results, err := e.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Status != check.StatusUpdateAvailable || results[0].Source != model.SourceAppStore {
		t.Fatalf("Check = %+v", results)
	}
	states, err := e.States()
	if err != nil {
		t.Fatal(err)
	}
	if stt := states["com.example.mas"]; stt.LatestVersion != "3.0" || stt.LatestURL != deepLinkURL || stt.Source != "appstore" {
		t.Errorf("state = %+v", stt)
	}

	var last Progress
	res, err := e.Upgrade(context.Background(), app, UpgradeOptions{Progress: func(p Progress) { last = p }})
	if !errors.Is(err, ErrHandoff) {
		t.Fatalf("Upgrade error = %v, want ErrHandoff", err)
	}
	if res.HandoffURL != deepLinkURL || res.From != "2.0" || res.To != "3.0" {
		t.Errorf("UpgradeResult = %+v", res)
	}
	if last.Stage != StageHandoff || last.Message != deepLinkURL {
		t.Errorf("last progress = %+v", last)
	}
	if downloads != 0 {
		t.Errorf("App Store handoff made %d unexpected requests", downloads)
	}
}
