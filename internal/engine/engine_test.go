// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// newTestEngine builds an Engine on a temp store with one GitHub recipe and
// the given release server.
func newTestEngine(t *testing.T, ts *httptest.Server) *Engine {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Engine{
		Store:     st,
		OSVersion: "26.0",
		Recipes: []recipes.Recipe{{
			ID:       "tool",
			Name:     "Tool",
			BundleID: "com.acme.tool",
			Source:   "github",
			Repo:     "acme/tool",
			Asset:    `_universal\.dmg$`,
		}},
		GitHub:      source.GitHubOptions{Client: ts.Client(), APIBase: ts.URL, CacheDir: t.TempDir()},
		Client:      ts.Client(),
		CacheDir:    t.TempDir(),
		Now:         func() time.Time { return time.Unix(1_800_000_000, 0) },
		HomebrewURL: ts.URL + "/cask.json",
	}
}

func releaseServer(t *testing.T, tag string) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/tool/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": tag,
			"name":     tag,
			"body":     "notes for " + tag,
			"assets": []map[string]any{{
				"name":                 "Tool_" + strings.TrimPrefix(tag, "v") + "_universal.dmg",
				"size":                 1234,
				"digest":               "sha256:" + strings.Repeat("ab", 32),
				"browser_download_url": "https://example.com/Tool.dmg",
			}},
		})
	}))
}

func seedApp(t *testing.T, e *Engine, version string) model.InstalledApp {
	t.Helper()
	app := model.InstalledApp{BundleID: "com.acme.tool", Name: "Tool", Path: "/Applications/Tool.app", ShortVersion: version}
	if err := e.Store.SyncApps([]model.InstalledApp{app}, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestCheckSkipClear(t *testing.T) {
	ts := releaseServer(t, "v2.0.0")
	defer ts.Close()
	e := newTestEngine(t, ts)
	seedApp(t, e, "1.0")
	ctx := context.Background()

	res, err := e.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].Status != check.StatusUpdateAvailable || res[0].Latest != "2.0.0" {
		t.Fatalf("Check = %+v", res)
	}
	states, err := e.States()
	if err != nil {
		t.Fatal(err)
	}
	if st := states["com.acme.tool"]; st.LatestVersion != "2.0.0" || st.LatestNotes != "notes for v2.0.0" || st.Source != "github" {
		t.Errorf("state after Check = %+v", st)
	}

	skipped, err := e.Skip("com.acme.tool")
	if err != nil || skipped != "2.0.0" {
		t.Fatalf("Skip = %q, %v", skipped, err)
	}
	if res, _ = e.Check(ctx); len(res) != 1 || res[0].Status != check.StatusSkipped {
		t.Errorf("Check after Skip = %+v", res)
	}
	if err := e.ClearSkip("com.acme.tool"); err != nil {
		t.Fatal(err)
	}
	if res, _ = e.Check(ctx); len(res) != 1 || res[0].Status != check.StatusUpdateAvailable {
		t.Errorf("Check after ClearSkip = %+v", res)
	}

	// Skipping an app with no pending update is refused.
	e.Store.SyncApps([]model.InstalledApp{{BundleID: "com.acme.other", Name: "Other", Path: "/Applications/Other.app", ShortVersion: "1.0"}}, time.Now())
	if _, err := e.Skip("com.acme.other"); err == nil {
		t.Error("Skip on an app with no pending update succeeded")
	}
}

func TestUpgradeUpToDateAndSkipped(t *testing.T) {
	ts := releaseServer(t, "v2.0.0")
	defer ts.Close()
	e := newTestEngine(t, ts)
	ctx := context.Background()

	// Skipped: refused with ErrSkipped.
	app := seedApp(t, e, "1.0")
	if _, err := e.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Skip("com.acme.tool"); err != nil {
		t.Fatal(err)
	}
	var stages []Stage
	res, err := e.Upgrade(ctx, app, UpgradeOptions{Progress: func(p Progress) { stages = append(stages, p.Stage) }})
	if !errors.Is(err, ErrSkipped) || !res.Skipped {
		t.Fatalf("Upgrade skipped = %+v, %v", res, err)
	}
	if len(stages) != 1 || stages[0] != StageSkipped {
		t.Errorf("stages = %v", stages)
	}

	// Installed equals latest: up to date, nothing downloaded.
	app = seedApp(t, e, "2.0.0")
	stages = nil
	res, err = e.Upgrade(ctx, app, UpgradeOptions{Progress: func(p Progress) { stages = append(stages, p.Stage) }})
	if err != nil || !res.UpToDate {
		t.Fatalf("Upgrade up to date = %+v, %v", res, err)
	}
	if len(stages) != 1 || stages[0] != StageUpToDate {
		t.Errorf("stages = %v", stages)
	}
}

func TestUpgradeCheckFailedAndNoSource(t *testing.T) {
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer ts.Close()
	e := newTestEngine(t, ts)
	app := seedApp(t, e, "1.0")

	var last Progress
	_, err := e.Upgrade(context.Background(), app, UpgradeOptions{Progress: func(p Progress) { last = p }})
	if err == nil || last.Stage != StageCheckFailed || last.Error == "" {
		t.Errorf("Upgrade check failure: err=%v last=%+v", err, last)
	}

	// An app with neither a Sparkle feed nor a recipe fails before any check.
	plain := model.InstalledApp{BundleID: "com.acme.plain", Name: "Plain", Path: "/Applications/Plain.app", ShortVersion: "1.0"}
	last = Progress{}
	_, err = e.Upgrade(context.Background(), plain, UpgradeOptions{Progress: func(p Progress) { last = p }})
	if err == nil || !strings.Contains(err.Error(), "no update source") || last.Stage != StageFailed {
		t.Errorf("Upgrade no source: err=%v last=%+v", err, last)
	}
}

func TestDoctorChecks(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	checks := Doctor()
	for _, name := range []string{OSCheck, DatabaseCheck, SourcesCheck, HelperCheck, AppManagementCheck, StagingCheck, BackupsCheck} {
		if _, ok := FindCheck(checks, name); !ok {
			t.Errorf("doctor has no %q check: %+v", name, checks)
		}
	}
	if c, _ := FindCheck(checks, StagingCheck); c.Status != CheckOK {
		t.Errorf("staging on a fresh home = %+v, want ok", c)
	}
	if c, _ := FindCheck(checks, BackupsCheck); c.Status != CheckOK {
		t.Errorf("backups on a fresh home = %+v, want ok", c)
	}
}

func TestHistoryAndHistoryAll(t *testing.T) {
	e := newTestEngine(t, releaseServer(t, "v2.0.0"))
	at := time.Unix(1_800_000_000, 0)
	if err := e.Store.SaveHistory("com.acme.tool", "1.0", "1.5", "ok", "", at); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SaveHistory("com.acme.other", "2.0", "2.1", "failed", "boom", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	hist, err := e.History("com.acme.tool", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 1 || hist[0].To != "1.5" {
		t.Errorf("History = %+v", hist)
	}
	all, err := e.HistoryAll(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].BundleID != "com.acme.other" || all[0].Status != "failed" {
		t.Errorf("HistoryAll = %+v", all)
	}
}

func TestCheckReusesFreshSuccessAndInvalidatesOnTTLOrVersion(t *testing.T) {
	var hits int32
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.URL.Path != "/repos/acme/tool/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v2.0.0",
			"name":     "v2.0.0",
			"body":     "notes",
			"assets": []map[string]any{{
				"name":                 "Tool_2.0.0_universal.dmg",
				"size":                 1234,
				"digest":               "sha256:" + strings.Repeat("ab", 32),
				"browser_download_url": "https://example.com/Tool.dmg",
			}},
		})
	}))
	defer ts.Close()
	e := newTestEngine(t, ts)
	now := time.Unix(1_800_000_000, 0)
	e.Now = func() time.Time { return now }
	app := seedApp(t, e, "1.0")
	ctx := context.Background()

	res, err := e.Check(ctx)
	if err != nil || len(res) != 1 || res[0].Status != check.StatusUpdateAvailable {
		t.Fatalf("first Check = %+v, %v", res, err)
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("first check hits = %d, want 1", n)
	}
	// A second check inside the freshness window reuses the saved success.
	res, err = e.Check(ctx)
	if err != nil || len(res) != 1 || res[0].Status != check.StatusUpdateAvailable || res[0].Latest != "2.0.0" {
		t.Fatalf("cached Check = %+v, %v", res, err)
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Errorf("cached check hits = %d, want 1", n)
	}
	if res[0].Candidate == nil || res[0].Candidate.SHA256 != "sha256:"+strings.Repeat("ab", 32) {
		t.Errorf("cached candidate lost digest: %+v", res[0].Candidate)
	}
	// A later failed attempt does not destroy the fresh success cache; the
	// next Check restores it and still avoids the network.
	if err := e.Store.SaveCheckError(app.BundleID, model.SourceGitHub, "rate limited", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if res, err = e.Check(ctx); err != nil || len(res) != 1 || res[0].Status != check.StatusUpdateAvailable {
		t.Fatalf("Check after failed attempt = %+v, %v", res, err)
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Errorf("check after failed attempt hits = %d, want 1", n)
	}
	if st, _ := e.Store.State(app.BundleID); st.LastError != "" || st.LatestVersion != "2.0.0" {
		t.Errorf("state not restored from cache: %+v", st)
	}
	// Past the window the source is contacted again.
	now = now.Add(9 * time.Minute)
	if _, err = e.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(&hits); n != 2 {
		t.Errorf("expired check hits = %d, want 2", n)
	}
	// A changed installed version makes the cached record stale.
	seedApp(t, e, "2.0.0")
	if res, err = e.Check(ctx); err != nil || len(res) != 1 || res[0].Status != check.StatusUpToDate {
		t.Fatalf("Check after version change = %+v, %v", res, err)
	}
	if n := atomic.LoadInt32(&hits); n != 3 {
		t.Errorf("version-change check hits = %d, want 3", n)
	}
	// Up-to-date results are cached too.
	if _, err = e.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(&hits); n != 3 {
		t.Errorf("cached up-to-date check hits = %d, want 3", n)
	}
}
