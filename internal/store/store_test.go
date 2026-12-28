// SPDX-License-Identifier: GPL-3.0-or-later

package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/model"
)

func TestSyncApps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	at := time.Unix(1_800_000_000, 0)
	apps := []model.InstalledApp{
		{BundleID: "com.example.b", Name: "Beta", Path: "/Applications/Beta.app", ShortVersion: "1.0", BuildVersion: "100"},
		{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/Alpha.app", ShortVersion: "2.0", BuildVersion: "200", TeamID: "TEAM123456", SparkleFeed: "https://example.com/a.xml"},
	}
	if err := s.SyncApps(apps, at); err != nil {
		t.Fatal(err)
	}

	got, err := s.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d apps, want 2", len(got))
	}
	// Sorted by name: Alpha first.
	if got[0].BundleID != "com.example.a" || got[0].Name != "Alpha" ||
		got[0].ShortVersion != "2.0" || got[0].TeamID != "TEAM123456" ||
		got[0].SparkleFeed != "https://example.com/a.xml" {
		t.Errorf("got[0] = %+v", got[0])
	}

	// Rescan: Alpha updated, Beta removed. User state on Alpha must survive.
	if _, err := s.db.Exec(`UPDATE apps SET skipped_version = '2.1', latest_version = '2.1' WHERE bundle_id = 'com.example.a'`); err != nil {
		t.Fatal(err)
	}
	apps = []model.InstalledApp{
		{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/Alpha.app", ShortVersion: "2.0", BuildVersion: "200"},
		{BundleID: "com.example.c", Name: "Gamma", Path: "/Applications/Gamma.app", ShortVersion: "0.1"},
	}
	if err := s.SyncApps(apps, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err = s.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].BundleID != "com.example.a" || got[1].BundleID != "com.example.c" {
		t.Fatalf("after rescan: %+v", got)
	}
	var skipped, latest string
	if err := s.db.QueryRow(`SELECT skipped_version, latest_version FROM apps WHERE bundle_id = 'com.example.a'`).Scan(&skipped, &latest); err != nil {
		t.Fatal(err)
	}
	if skipped != "2.1" || latest != "2.1" {
		t.Errorf("user state lost: skipped=%q latest=%q", skipped, latest)
	}

	// Reopening the file keeps data and does not rerun the migration.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err = s.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("after reopen: %d apps, want 2", len(got))
	}
}

func TestSaveCheck(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Unix(1_800_000_000, 0)
	if err := s.SyncApps([]model.InstalledApp{
		{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/Alpha.app", BuildVersion: "100"},
	}, at); err != nil {
		t.Fatal(err)
	}

	checkAt := at.Add(time.Minute)
	if err := s.SaveCheck("com.example.a", "200", "https://example.com/a.dmg", "notes", 12345, model.SourceSparkle, checkAt); err != nil {
		t.Fatal(err)
	}
	var ver, url, notes, src string
	var checked, size int64
	if err := s.db.QueryRow(`SELECT latest_version, latest_url, latest_notes, latest_size, source, last_checked_at FROM apps WHERE bundle_id = 'com.example.a'`).
		Scan(&ver, &url, &notes, &size, &src, &checked); err != nil {
		t.Fatal(err)
	}
	if ver != "200" || url != "https://example.com/a.dmg" || notes != "notes" || size != 12345 || src != "sparkle" || checked != checkAt.Unix() {
		t.Errorf("saved check = %q %q %q %d %q %d", ver, url, notes, size, src, checked)
	}

	// Up to date again: latest_* is cleared.
	if err := s.SaveCheck("com.example.a", "", "", "", 0, "", checkAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT latest_version, latest_url, latest_notes, latest_size FROM apps WHERE bundle_id = 'com.example.a'`).
		Scan(&ver, &url, &notes, &size); err != nil {
		t.Fatal(err)
	}
	if ver != "" || url != "" || notes != "" || size != 0 {
		t.Errorf("after up-to-date check: %q %q %q %d", ver, url, notes, size)
	}

	// An unknown app is not an error.
	if err := s.SaveCheck("com.example.unknown", "1", "", "", 0, "", checkAt); err != nil {
		t.Errorf("SaveCheck for unknown app: %v", err)
	}
}

func TestSyncAppsEmpty(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SyncApps([]model.InstalledApp{{BundleID: "com.example.a", Name: "Alpha", Path: "/x.app"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncApps(nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("got %d apps after empty sync, want 0", len(got))
	}
}

func TestStateSkipHistoryStats(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Unix(1_800_000_000, 0)
	if err := s.SyncApps([]model.InstalledApp{{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/Alpha.app", ShortVersion: "1.0"}}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCheck("com.example.a", "2.0", "https://example.com/a.dmg", "notes", 4096, model.SourceGitHub, at); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSkipped("com.example.a", "2.0"); err != nil {
		t.Fatal(err)
	}
	state, err := s.State("com.example.a")
	if err != nil {
		t.Fatal(err)
	}
	if state.LatestVersion != "2.0" || state.LatestURL != "https://example.com/a.dmg" || state.LatestNotes != "notes" ||
		state.LatestSize != 4096 || state.Source != "github" || state.SkippedVersion != "2.0" || state.LastCheckedAt != at.Unix() {
		t.Errorf("state = %+v", state)
	}
	if err := s.SetSkipped("com.example.missing", "1.0"); err == nil {
		t.Error("SetSkipped on an unknown app succeeded")
	}
	if err := s.SaveHistory("com.example.a", "1.0", "2.0", "ok", "", at); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistory("com.example.a", "2.0", "3.0", "failed", "boom", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHistory("com.example.b", "1.0", "1.5", "ok", "", at.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	hist, err := s.History("com.example.a", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 || hist[0].From != "2.0" || hist[0].To != "3.0" || hist[0].Status != "failed" || hist[0].Error != "boom" ||
		hist[1].From != "1.0" || hist[1].To != "2.0" || hist[1].Status != "ok" || hist[1].At != at.Unix() {
		t.Errorf("history = %+v", hist)
	}
	all, err := s.AllHistory(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].BundleID != "com.example.b" || all[1].BundleID != "com.example.a" {
		t.Errorf("all history = %+v", all)
	}
	all, err = s.AllHistory(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].BundleID != "com.example.b" || all[2].To != "2.0" {
		t.Errorf("all history = %+v", all)
	}
	stats, err := s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Apps != 1 || stats.SparkleApps != 0 || stats.PendingUpdates != 1 || stats.HistoryRows != 3 || stats.LastCheckedAt != at.Unix() {
		t.Errorf("stats = %+v", stats)
	}
	if err := s.ClearLatest("com.example.a"); err != nil {
		t.Fatal(err)
	}
	state, err = s.State("com.example.a")
	if err != nil {
		t.Fatal(err)
	}
	if state.LatestVersion != "" || state.LatestSize != 0 || state.SkippedVersion != "" {
		t.Errorf("state after ClearLatest = %+v", state)
	}
}

// An existing v1 database gains latest_size when opened, keeping its rows.
func TestMigrateV1ToV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO apps (bundle_id, path, name, short_version, latest_version) VALUES ('com.example.a', '/Applications/A.app', 'Alpha', '1.0', '2.0')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	st, err := s.State("com.example.a")
	if err != nil {
		t.Fatal(err)
	}
	if st.LatestVersion != "2.0" || st.LatestSize != 0 {
		t.Errorf("migrated state = %+v", st)
	}
	if err := s.SaveCheck("com.example.a", "2.0", "", "", 777, model.SourceGitHub, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.State("com.example.a"); st.LatestSize != 777 {
		t.Errorf("latest_size after SaveCheck = %d, want 777", st.LatestSize)
	}
}

func TestCheckErrorPersistsUntilNextSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0)
	app := model.InstalledApp{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/A.app", ShortVersion: "1.0"}
	if err := s.SyncApps([]model.InstalledApp{app}, at); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCheck("com.example.a", "2.0", "https://example.com/2.dmg", "notes", 10, model.SourceSparkle, at); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCheckError("com.example.a", model.SourceAppStore, "App Store 没有找到 com.example.a", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	st, err := s.State("com.example.a")
	if err != nil {
		t.Fatal(err)
	}
	if st.LastError != "App Store 没有找到 com.example.a" || st.Source != "appstore" || st.LatestVersion != "" || st.LatestSize != 0 {
		t.Errorf("state after error = %+v", st)
	}
	// Reopening keeps the failure visible.
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if st, _ = s.State("com.example.a"); st.LastError == "" {
		t.Errorf("last_error lost on reopen: %+v", st)
	}
	if err := s.SaveCheck("com.example.a", "", "", "", 0, model.SourceSparkle, at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if st, _ = s.State("com.example.a"); st.LastError != "" {
		t.Errorf("last_error not cleared by a successful check: %+v", st)
	}
}

func TestOverridesRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Unix(1_800_000_000, 0)
	o := model.SourceOverride{BundleID: "com.example.a", Kind: model.SourceGitHub, Value: "acme/app", Asset: `\.dmg$`, PublicKey: "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"}
	if err := s.SetOverride(o, at); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Override("com.example.a")
	if err != nil || !ok || got != o {
		t.Fatalf("Override = %+v, %v, %v", got, ok, err)
	}
	o2 := model.SourceOverride{BundleID: "com.example.b", Kind: model.SourceJSON, Value: "https://example.com/latest.json", PublicKey: "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"}
	if err := s.SetOverride(o2, at); err != nil {
		t.Fatal(err)
	}
	list, err := s.Overrides()
	if err != nil || len(list) != 2 || list[0].BundleID != "com.example.a" || list[1].BundleID != "com.example.b" {
		t.Fatalf("Overrides = %+v, %v", list, err)
	}
	o.Value = "acme/app2"
	if err := s.SetOverride(o, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Override("com.example.a"); got.Value != "acme/app2" {
		t.Errorf("updated override = %+v", got)
	}
	if err := s.DeleteOverride("com.example.a"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Override("com.example.a"); err != nil || ok {
		t.Errorf("Override after delete = ok %v, err %v", ok, err)
	}
}

func TestMigrateV3ToV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{schemaV1, schemaV2, schemaV3} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO apps (bundle_id, path, name, short_version) VALUES ('com.example.a', '/Applications/A.app', 'Alpha', '1.0')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveCheckError("com.example.a", model.SourceAppStore, "lookup failed", time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	if st, err := s.State("com.example.a"); err != nil || st.LastError != "lookup failed" {
		t.Errorf("state after v3→v4 migration = %+v, %v", st, err)
	}
}

func TestCheckSuccessCache(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Unix(1_800_000_000, 0)
	app := model.InstalledApp{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/A.app", ShortVersion: "1.0", BuildVersion: "10"}
	if err := s.SyncApps([]model.InstalledApp{app}, at); err != nil {
		t.Fatal(err)
	}
	cand := &model.UpdateCandidate{
		App: app, Version: "2.0", ShortVersion: "2.0", DownloadURL: "https://example.com/a.dmg",
		Size: 4321, SHA256: "sha256:deadbeef", EdSignature: "edsig", ReleaseNotes: "notes", Source: model.SourceSparkle,
	}
	if err := s.SaveCheckSuccess(app.BundleID, "1.0|10", "2.0", model.SourceSparkle, cand, at); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := s.CheckSuccess(app.BundleID)
	if err != nil || !ok {
		t.Fatalf("CheckSuccess = %+v, %v, %v", rec, ok, err)
	}
	if rec.CheckedAt != at.Unix() || rec.InstalledVersion != "1.0|10" || rec.LatestVersion != "2.0" || rec.Source != "sparkle" {
		t.Errorf("record = %+v", rec)
	}
	var got model.UpdateCandidate
	if err := json.Unmarshal([]byte(rec.CandidateJSON), &got); err != nil {
		t.Fatal(err)
	}
	if got.SHA256 != cand.SHA256 || got.EdSignature != cand.EdSignature || got.DownloadURL != cand.DownloadURL || got.Size != cand.Size {
		t.Errorf("candidate round trip = %+v", got)
	}
	// A failed check clears the visible candidate/error row but keeps the
	// last successful record for the freshness cache.
	if err := s.SaveCheckError(app.BundleID, model.SourceSparkle, "rate limited", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	st, err := s.State(app.BundleID)
	if err != nil || st.LastError != "rate limited" || st.LatestVersion != "" {
		t.Fatalf("state after error = %+v, %v", st, err)
	}
	if rec2, ok, _ := s.CheckSuccess(app.BundleID); !ok || rec2.LatestVersion != "2.0" {
		t.Errorf("success cache lost after error: %+v, %v", rec2, ok)
	}
	// Replacing the record with an up-to-date success drops the candidate.
	if err := s.SaveCheckSuccess(app.BundleID, "2.0|20", "", model.SourceSparkle, nil, at.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if rec3, ok, _ := s.CheckSuccess(app.BundleID); !ok || rec3.LatestVersion != "" || rec3.CandidateJSON != "" {
		t.Errorf("up-to-date record = %+v, %v", rec3, ok)
	}
	// A source override invalidates the cached result.
	if err := s.SetOverride(model.SourceOverride{BundleID: app.BundleID, Kind: model.SourceGitHub, Value: "acme/a"}, at); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.CheckSuccess(app.BundleID); ok {
		t.Error("SetOverride kept cached check success")
	}
}

func TestCheckSuccessClearedOnClearLatestAndSyncRemoval(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Unix(1_800_000_000, 0)
	a := model.InstalledApp{BundleID: "com.example.a", Name: "Alpha", Path: "/Applications/A.app", ShortVersion: "1.0"}
	b := model.InstalledApp{BundleID: "com.example.b", Name: "Beta", Path: "/Applications/B.app", ShortVersion: "1.0"}
	if err := s.SyncApps([]model.InstalledApp{a, b}, at); err != nil {
		t.Fatal(err)
	}
	for _, app := range []model.InstalledApp{a, b} {
		if err := s.SaveCheckSuccess(app.BundleID, "1.0|", "2.0", model.SourceGitHub, &model.UpdateCandidate{Version: "2.0", DownloadURL: "https://example.com/x.dmg", Source: model.SourceGitHub}, at); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ClearLatest(a.BundleID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.CheckSuccess(a.BundleID); ok {
		t.Error("ClearLatest kept cached check success")
	}
	// Removing an app in SyncApps cascades to its cached success row.
	if err := s.SyncApps([]model.InstalledApp{a}, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.CheckSuccess(b.BundleID); ok {
		t.Error("SyncApps kept cached check success for removed app")
	}
}

func TestMigrateV4ToV5(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{schemaV1, schemaV2, schemaV3, schemaV4} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 4`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO apps (bundle_id, path, name, short_version) VALUES ('com.example.a', '/Applications/A.app', 'Alpha', '1.0')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveCheckSuccess("com.example.a", "1.0|", "2.0", model.SourceGitHub, &model.UpdateCandidate{Version: "2.0", DownloadURL: "https://example.com/a.dmg", Source: model.SourceGitHub}, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	if rec, ok, err := s.CheckSuccess("com.example.a"); err != nil || !ok || rec.LatestVersion != "2.0" {
		t.Errorf("state after v4→v5 migration = %+v, %v, %v", rec, ok, err)
	}
}

func TestMigrateV5ToV6(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO apps (bundle_id, path, name, short_version) VALUES ('com.example.a', '/Applications/A.app', 'Alpha', '1.0')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO source_overrides (bundle_id, kind, value, asset, updated_at) VALUES ('com.example.a', 'json', 'https://example.com/latest.json', '', 1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, ok, err := s.Override("com.example.a")
	if err != nil || !ok || got.Kind != model.SourceJSON || got.PublicKey != "" {
		t.Fatalf("override after v5→v6 = %+v, %v, %v", got, ok, err)
	}
	got.PublicKey = "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c"
	if err := s.SetOverride(got, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	if again, _, _ := s.Override("com.example.a"); again.PublicKey != got.PublicKey {
		t.Errorf("public_key round trip = %+v", again)
	}
}

func TestMigrateV6ToV7AndAppFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "farrier.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 6`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO apps (bundle_id, path, name, short_version) VALUES ('demo', '/home/u/Demo-1.0.AppImage', 'Demo', '1.0')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	apps, err := s.Apps()
	if err != nil || len(apps) != 1 || apps[0].Format != "" || apps[0].IconPath != "" {
		t.Fatalf("v6→v7 migration apps = %+v, %v", apps, err)
	}
	at := time.Unix(1_800_000_000, 0)
	app := model.InstalledApp{
		BundleID: "demo", Name: "Demo", Path: "/home/u/Demo-1.0.AppImage",
		ShortVersion: "1.0", Format: model.FormatAppImage, IconPath: "/usr/share/icons/demo.png",
	}
	if err := s.SyncApps([]model.InstalledApp{app}, at); err != nil {
		t.Fatal(err)
	}
	apps, err = s.Apps()
	if err != nil || len(apps) != 1 || apps[0].Format != model.FormatAppImage || apps[0].IconPath != app.IconPath {
		t.Fatalf("after SyncApps = %+v, %v", apps, err)
	}
	app.ShortVersion = "2.0"
	if err := s.UpsertApp(app, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	apps, _ = s.Apps()
	if len(apps) != 1 || apps[0].ShortVersion != "2.0" || apps[0].Format != model.FormatAppImage {
		t.Errorf("after UpsertApp = %+v", apps)
	}
}
