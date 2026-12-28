// SPDX-License-Identifier: GPL-3.0-or-later

// Package store keeps Farrier's SQLite database: the scanned apps, the
// latest known update for each, install history and settings.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers as "sqlite"

	"github.com/gexiaosen/farrier/internal/model"
)

const schemaVersion = 8

const schemaV1 = `
CREATE TABLE apps (
	bundle_id       TEXT PRIMARY KEY,
	path            TEXT NOT NULL,
	name            TEXT NOT NULL,
	short_version   TEXT NOT NULL DEFAULT '',
	build_version   TEXT NOT NULL DEFAULT '',
	team_id         TEXT NOT NULL DEFAULT '',
	signing_id      TEXT NOT NULL DEFAULT '',
	feed_url        TEXT NOT NULL DEFAULT '',
	public_key      TEXT NOT NULL DEFAULT '',
	min_os          TEXT NOT NULL DEFAULT '',
	source          TEXT NOT NULL DEFAULT '',
	latest_version  TEXT NOT NULL DEFAULT '',
	latest_url      TEXT NOT NULL DEFAULT '',
	latest_notes    TEXT NOT NULL DEFAULT '',
	skipped_version TEXT NOT NULL DEFAULT '',
	ignored         INTEGER NOT NULL DEFAULT 0,
	last_scanned_at INTEGER NOT NULL DEFAULT 0,
	last_checked_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE history (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	bundle_id    TEXT NOT NULL,
	from_version TEXT NOT NULL DEFAULT '',
	to_version   TEXT NOT NULL DEFAULT '',
	status       TEXT NOT NULL,
	error        TEXT NOT NULL DEFAULT '',
	at           INTEGER NOT NULL
);
CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// Store is a handle on the Farrier database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database at path and migrates it to
// the current schema.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("store: create dir: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	// One connection: SQLite allows a single writer, and this keeps
	// in-memory databases and pragmas consistent.
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		`PRAGMA busy_timeout = 5000`,
		`PRAGMA journal_mode = WAL`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("store: %s: %w", pragma, err)
		}
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// schemaV2 adds the size of the pending update archive so the UI can show
// it before a fresh check.
const schemaV2 = `ALTER TABLE apps ADD COLUMN latest_size INTEGER NOT NULL DEFAULT 0`

// schemaV3 adds scanned App Store/manager markers and per-app source
// overrides.
const schemaV3 = `
ALTER TABLE apps ADD COLUMN app_store INTEGER NOT NULL DEFAULT 0;
ALTER TABLE apps ADD COLUMN managed_by TEXT NOT NULL DEFAULT '';
CREATE TABLE source_overrides (
	bundle_id  TEXT PRIMARY KEY,
	kind       TEXT NOT NULL,
	value      TEXT NOT NULL DEFAULT '',
	asset      TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL DEFAULT 0
);
`

// schemaV4 keeps the last check error so a failed check is not mistaken for
// an up-to-date app after the window is reopened.
const schemaV4 = `ALTER TABLE apps ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`

// schemaV5 remembers each app's last successful check separately from the
// last attempt, so a recent success can satisfy repeated checks without
// hitting rate-limited update APIs. The candidate (including sha256 / EdDSA
// signature) is kept as JSON so an upgrade can proceed from the cached check.
const schemaV5 = `
CREATE TABLE check_success (
	bundle_id         TEXT PRIMARY KEY REFERENCES apps(bundle_id) ON DELETE CASCADE,
	checked_at        INTEGER NOT NULL DEFAULT 0,
	installed_version TEXT NOT NULL DEFAULT '',
	latest_version    TEXT NOT NULL DEFAULT '',
	source            TEXT NOT NULL DEFAULT '',
	candidate_json    TEXT NOT NULL DEFAULT ''
);`

// schemaV6 adds an optional trusted Ed25519 public key to source overrides
// (used by Tauri / generic JSON feeds).
const schemaV6 = `ALTER TABLE source_overrides ADD COLUMN public_key TEXT NOT NULL DEFAULT ''`

// schemaV7 stores the platform install format (empty for macOS .app bundles,
// "appimage" on Linux) and the Linux desktop-entry icon path.
const schemaV7 = `
ALTER TABLE apps ADD COLUMN format TEXT NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN icon_path TEXT NOT NULL DEFAULT '';
`

// schemaV8 stores Windows installer details (MSI/NSIS/Inno), install
// directory and uninstall command so installer-backed apps can be checked
// and upgraded without losing their metadata.
const schemaV8 = `
ALTER TABLE apps ADD COLUMN install_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN install_location TEXT NOT NULL DEFAULT '';
ALTER TABLE apps ADD COLUMN uninstall_command TEXT NOT NULL DEFAULT '';
`

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("store: read user_version: %w", err)
	}
	setVersion := func(n int) error {
		if _, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, n)); err != nil {
			return fmt.Errorf("store: set user_version: %w", err)
		}
		return nil
	}
	if v == 0 {
		if _, err := s.db.Exec(schemaV1); err != nil {
			return fmt.Errorf("store: create schema: %w", err)
		}
		v = 1
	}
	if v == 1 {
		if _, err := s.db.Exec(schemaV2); err != nil {
			return fmt.Errorf("store: migrate to v2: %w", err)
		}
		v = 2
	}
	if v == 2 {
		if _, err := s.db.Exec(schemaV3); err != nil {
			return fmt.Errorf("store: migrate to v3: %w", err)
		}
		v = 3
	}
	if v == 3 {
		if _, err := s.db.Exec(schemaV4); err != nil {
			return fmt.Errorf("store: migrate to v4: %w", err)
		}
		v = 4
	}
	if v == 4 {
		if _, err := s.db.Exec(schemaV5); err != nil {
			return fmt.Errorf("store: migrate to v5: %w", err)
		}
		v = 5
	}
	if v == 5 {
		if _, err := s.db.Exec(schemaV6); err != nil {
			return fmt.Errorf("store: migrate to v6: %w", err)
		}
		v = 6
	}
	if v == 6 {
		if _, err := s.db.Exec(schemaV7); err != nil {
			return fmt.Errorf("store: migrate to v7: %w", err)
		}
		v = 7
	}
	if v == 7 {
		if _, err := s.db.Exec(schemaV8); err != nil {
			return fmt.Errorf("store: migrate to v8: %w", err)
		}
		v = 8
	}
	if v > schemaVersion {
		return fmt.Errorf("store: database version %d is newer than this Farrier knows (%d)", v, schemaVersion)
	}
	if v != 0 {
		if err := setVersion(v); err != nil {
			return err
		}
	}
	return nil
}

// upsertAppSQL refreshes the scanned columns of one app and keeps user
// state (skipped_version, ignored, latest_*).
const upsertAppSQL = `
INSERT INTO apps (bundle_id, path, name, short_version, build_version, team_id,
	signing_id, feed_url, public_key, min_os, app_store, managed_by, format, icon_path,
	install_kind, install_location, uninstall_command, last_scanned_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(bundle_id) DO UPDATE SET
	path            = excluded.path,
	name            = excluded.name,
	short_version   = excluded.short_version,
	build_version   = excluded.build_version,
	team_id         = excluded.team_id,
	signing_id      = excluded.signing_id,
	feed_url        = excluded.feed_url,
	public_key      = excluded.public_key,
	min_os          = excluded.min_os,
	app_store       = excluded.app_store,
	managed_by      = excluded.managed_by,
	format            = excluded.format,
	icon_path         = excluded.icon_path,
	install_kind      = excluded.install_kind,
	install_location  = excluded.install_location,
	uninstall_command = excluded.uninstall_command,
	last_scanned_at   = excluded.last_scanned_at`

func upsertArgs(a model.InstalledApp, at time.Time) []any {
	return []any{
		a.BundleID, a.Path, a.Name, a.ShortVersion, a.BuildVersion,
		a.TeamID, a.SigningID, a.SparkleFeed, a.SparklePubKey, a.MinOS,
		a.AppStore, a.ManagedBy, a.Format, a.IconPath,
		a.InstallKind, a.InstallLocation, a.UninstallCommand, at.Unix(),
	}
}

// SyncApps records a scan: the scanned columns are refreshed, user state
// (skipped_version, ignored, latest_*) is kept, and apps that no longer
// exist are removed.
func (s *Store) SyncApps(apps []model.InstalledApp, at time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(upsertAppSQL)
	if err != nil {
		return fmt.Errorf("store: prepare upsert: %w", err)
	}
	defer stmt.Close()
	for _, a := range apps {
		if _, err := stmt.Exec(upsertArgs(a, at)...); err != nil {
			return fmt.Errorf("store: upsert %s: %w", a.BundleID, err)
		}
	}

	if len(apps) == 0 {
		if _, err := tx.Exec(`DELETE FROM apps`); err != nil {
			return fmt.Errorf("store: clear apps: %w", err)
		}
	} else {
		args := make([]any, len(apps))
		for i, a := range apps {
			args[i] = a.BundleID
		}
		query := `DELETE FROM apps WHERE bundle_id NOT IN (?` +
			strings.Repeat(", ?", len(apps)-1) + `)`
		if _, err := tx.Exec(query, args...); err != nil {
			return fmt.Errorf("store: remove missing apps: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// UpsertApp records one scanned app without touching the other rows. It is
// used after an upgrade to refresh just that app.
func (s *Store) UpsertApp(a model.InstalledApp, at time.Time) error {
	if _, err := s.db.Exec(upsertAppSQL, upsertArgs(a, at)...); err != nil {
		return fmt.Errorf("store: upsert %s: %w", a.BundleID, err)
	}
	return nil
}

// SaveHistory appends one install attempt to the history table.
func (s *Store) SaveHistory(bundleID, fromVersion, toVersion, status, errMsg string, at time.Time) error {
	_, err := s.db.Exec(`
INSERT INTO history (bundle_id, from_version, to_version, status, error, at)
VALUES (?, ?, ?, ?, ?, ?)`,
		bundleID, fromVersion, toVersion, status, errMsg, at.Unix())
	if err != nil {
		return fmt.Errorf("store: save history %s: %w", bundleID, err)
	}
	return nil
}

// ClearLatest forgets the recorded update candidate for an app, after it
// has been installed, and drops a skip that pointed at that version. The
// successful-check cache is dropped too because it described the old build.
func (s *Store) ClearLatest(bundleID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: clear latest %s: %w", bundleID, err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
UPDATE apps SET latest_version = '', latest_url = '', latest_notes = '', latest_size = 0, skipped_version = '', last_error = '' WHERE bundle_id = ?`, bundleID); err != nil {
		return fmt.Errorf("store: clear latest %s: %w", bundleID, err)
	}
	if _, err := tx.Exec(`DELETE FROM check_success WHERE bundle_id = ?`, bundleID); err != nil {
		return fmt.Errorf("store: clear check cache %s: %w", bundleID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: clear latest %s: %w", bundleID, err)
	}
	return nil
}

// AppState is the per-app state Farrier keeps besides the scanned columns.
type AppState struct {
	LatestVersion  string `json:"latest_version,omitempty"`
	LatestURL      string `json:"latest_url,omitempty"`
	LatestNotes    string `json:"latest_notes,omitempty"`
	LatestSize     int64  `json:"latest_size,omitempty"`
	Source         string `json:"source,omitempty"`
	SkippedVersion string `json:"skipped_version,omitempty"`
	Ignored        bool   `json:"ignored"`
	LastError      string `json:"last_error,omitempty"`
	LastCheckedAt  int64  `json:"last_checked_at,omitempty"`
	LastScannedAt  int64  `json:"last_scanned_at,omitempty"`
}

// State returns the stored state of one app.
func (s *Store) State(bundleID string) (AppState, error) {
	var st AppState
	err := s.db.QueryRow(`
SELECT latest_version, latest_url, latest_notes, latest_size, source, skipped_version,
       ignored, last_error, last_checked_at, last_scanned_at
FROM apps WHERE bundle_id = ?`, bundleID).Scan(
		&st.LatestVersion, &st.LatestURL, &st.LatestNotes, &st.LatestSize, &st.Source,
		&st.SkippedVersion, &st.Ignored, &st.LastError, &st.LastCheckedAt, &st.LastScannedAt)
	if err != nil {
		return AppState{}, fmt.Errorf("store: state %s: %w", bundleID, err)
	}
	return st, nil
}

// SetSkipped records the version the user chose to skip; "" clears it.
func (s *Store) SetSkipped(bundleID, version string) error {
	res, err := s.db.Exec(`UPDATE apps SET skipped_version = ? WHERE bundle_id = ?`, version, bundleID)
	if err != nil {
		return fmt.Errorf("store: set skipped %s: %w", bundleID, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return fmt.Errorf("store: app %s not found", bundleID)
	}
	return nil
}

// HistoryEntry is one install attempt from the history table.
type HistoryEntry struct {
	ID       int64  `json:"id"`
	BundleID string `json:"bundle_id"`
	From     string `json:"from"`
	To       string `json:"to"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
	At       int64  `json:"at"`
}

// History returns the most recent install attempts for bundleID, newest
// first; limit <= 0 means 10.
func (s *Store) History(bundleID string, limit int) ([]HistoryEntry, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.Query(`
SELECT id, bundle_id, from_version, to_version, status, error, at
FROM history WHERE bundle_id = ? ORDER BY at DESC, id DESC LIMIT ?`, bundleID, limit)
	if err != nil {
		return nil, fmt.Errorf("store: history %s: %w", bundleID, err)
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var h HistoryEntry
		if err := rows.Scan(&h.ID, &h.BundleID, &h.From, &h.To, &h.Status, &h.Error, &h.At); err != nil {
			return nil, fmt.Errorf("store: scan history: %w", err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: history %s: %w", bundleID, err)
	}
	return out, nil
}

// AllHistory returns the most recent install attempts across every app,
// newest first; limit <= 0 means 50.
func (s *Store) AllHistory(limit int) ([]HistoryEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.Query(`
SELECT id, bundle_id, from_version, to_version, status, error, at
FROM history ORDER BY at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("store: all history: %w", err)
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var h HistoryEntry
		if err := rows.Scan(&h.ID, &h.BundleID, &h.From, &h.To, &h.Status, &h.Error, &h.At); err != nil {
			return nil, fmt.Errorf("store: scan history: %w", err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: all history: %w", err)
	}
	return out, nil
}

// Stats summarises the database for doctor.
type Stats struct {
	Apps           int   `json:"apps"`
	SparkleApps    int   `json:"sparkle_apps"`
	PendingUpdates int   `json:"pending_updates"`
	HistoryRows    int   `json:"history_rows"`
	LastCheckedAt  int64 `json:"last_checked_at"`
}

// Stats counts what is stored.
func (s *Store) Stats() (Stats, error) {
	var st Stats
	if err := s.db.QueryRow(`
SELECT COUNT(*),
       COALESCE(SUM(CASE WHEN feed_url != '' THEN 1 ELSE 0 END), 0),
       COALESCE(SUM(CASE WHEN latest_version != '' THEN 1 ELSE 0 END), 0),
       COALESCE(MAX(last_checked_at), 0)
FROM apps`).Scan(&st.Apps, &st.SparkleApps, &st.PendingUpdates, &st.LastCheckedAt); err != nil {
		return Stats{}, fmt.Errorf("store: stats apps: %w", err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM history`).Scan(&st.HistoryRows); err != nil {
		return Stats{}, fmt.Errorf("store: stats history: %w", err)
	}
	return st, nil
}

// SaveCheck records the outcome of a check for one app: latestVersion,
// latestURL, latestNotes and latestSize describe the update found (all
// empty or zero when the app is up to date), src is its source, and at is
// when it was checked.
func (s *Store) SaveCheck(bundleID, latestVersion, latestURL, latestNotes string, latestSize int64, src model.SourceKind, at time.Time) error {
	_, err := s.db.Exec(`
UPDATE apps
SET latest_version = ?, latest_url = ?, latest_notes = ?, latest_size = ?, source = ?,
    last_error = '', last_checked_at = ?
WHERE bundle_id = ?`,
		latestVersion, latestURL, latestNotes, latestSize, string(src), at.Unix(), bundleID)
	if err != nil {
		return fmt.Errorf("store: save check %s: %w", bundleID, err)
	}
	return nil
}

// CheckSuccess is the last successful check for one app. CandidateJSON is
// empty when the app was up to date.
type CheckSuccess struct {
	BundleID         string `json:"bundle_id"`
	CheckedAt        int64  `json:"checked_at"`
	InstalledVersion string `json:"installed_version"`
	LatestVersion    string `json:"latest_version"`
	Source           string `json:"source"`
	CandidateJSON    string `json:"candidate_json,omitempty"`
}

// SaveCheckSuccess records a successful check in both the visible apps row
// (latest_*, source, last_error, last_checked_at) and the separate
// check_success cache. installedVersion identifies the installed build the
// result belongs to; a newer installed build invalidates the cache.
func (s *Store) SaveCheckSuccess(bundleID, installedVersion, latestVersion string, src model.SourceKind, cand *model.UpdateCandidate, at time.Time) error {
	var latestURL, latestNotes, candidateJSON string
	var latestSize int64
	if cand != nil {
		latestURL = cand.DownloadURL
		latestNotes = cand.ReleaseNotes
		latestSize = cand.Size
		raw, err := json.Marshal(cand)
		if err != nil {
			return fmt.Errorf("store: encode candidate %s: %w", bundleID, err)
		}
		candidateJSON = string(raw)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: save check %s: %w", bundleID, err)
	}
	defer tx.Rollback()
	res, err := tx.Exec(`
UPDATE apps
SET latest_version = ?, latest_url = ?, latest_notes = ?, latest_size = ?, source = ?,
    last_error = '', last_checked_at = ?
WHERE bundle_id = ?`,
		latestVersion, latestURL, latestNotes, latestSize, string(src), at.Unix(), bundleID)
	if err != nil {
		return fmt.Errorf("store: save check %s: %w", bundleID, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return tx.Commit()
	}
	if _, err := tx.Exec(`
INSERT INTO check_success (bundle_id, checked_at, installed_version, latest_version, source, candidate_json)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(bundle_id) DO UPDATE SET
	checked_at = excluded.checked_at,
	installed_version = excluded.installed_version,
	latest_version = excluded.latest_version,
	source = excluded.source,
	candidate_json = excluded.candidate_json`,
		bundleID, at.Unix(), installedVersion, latestVersion, string(src), candidateJSON); err != nil {
		return fmt.Errorf("store: save check success %s: %w", bundleID, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: save check %s: %w", bundleID, err)
	}
	return nil
}

// CheckSuccess returns the last successful check for bundleID, if any.
func (s *Store) CheckSuccess(bundleID string) (CheckSuccess, bool, error) {
	var c CheckSuccess
	err := s.db.QueryRow(`
SELECT bundle_id, checked_at, installed_version, latest_version, source, candidate_json
FROM check_success WHERE bundle_id = ?`, bundleID).Scan(
		&c.BundleID, &c.CheckedAt, &c.InstalledVersion, &c.LatestVersion, &c.Source, &c.CandidateJSON)
	if err == sql.ErrNoRows {
		return CheckSuccess{}, false, nil
	}
	if err != nil {
		return CheckSuccess{}, false, fmt.Errorf("store: check success %s: %w", bundleID, err)
	}
	return c, true, nil
}

// SaveCheckError records a failed check for bundleID: any pending update is
// cleared and the source/error/time are kept so the failure stays visible
// after the app restarts. The last successful check cache is intentionally
// left intact.
func (s *Store) SaveCheckError(bundleID string, src model.SourceKind, errMsg string, at time.Time) error {
	_, err := s.db.Exec(`
UPDATE apps
SET latest_version = '', latest_url = '', latest_notes = '', latest_size = 0, source = ?,
    last_error = ?, last_checked_at = ?
WHERE bundle_id = ?`,
		string(src), errMsg, at.Unix(), bundleID)
	if err != nil {
		return fmt.Errorf("store: save check error %s: %w", bundleID, err)
	}
	return nil
}

// Overrides returns every user-supplied source override, sorted by bundle id.
func (s *Store) Overrides() ([]model.SourceOverride, error) {
	rows, err := s.db.Query(`SELECT bundle_id, kind, value, asset, public_key FROM source_overrides ORDER BY bundle_id`)
	if err != nil {
		return nil, fmt.Errorf("store: overrides: %w", err)
	}
	defer rows.Close()
	var out []model.SourceOverride
	for rows.Next() {
		var o model.SourceOverride
		if err := rows.Scan(&o.BundleID, &o.Kind, &o.Value, &o.Asset, &o.PublicKey); err != nil {
			return nil, fmt.Errorf("store: scan override: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: overrides: %w", err)
	}
	return out, nil
}

// Override returns the user-supplied source override for bundleID, if any.
func (s *Store) Override(bundleID string) (model.SourceOverride, bool, error) {
	var o model.SourceOverride
	err := s.db.QueryRow(`SELECT bundle_id, kind, value, asset, public_key FROM source_overrides WHERE bundle_id = ?`, bundleID).
		Scan(&o.BundleID, &o.Kind, &o.Value, &o.Asset, &o.PublicKey)
	if err == sql.ErrNoRows {
		return model.SourceOverride{}, false, nil
	}
	if err != nil {
		return model.SourceOverride{}, false, fmt.Errorf("store: override %s: %w", bundleID, err)
	}
	return o, true, nil
}

// SetOverride records or replaces the source override for its bundle id.
func (s *Store) SetOverride(o model.SourceOverride, at time.Time) error {
	if _, err := s.db.Exec(`
INSERT INTO source_overrides (bundle_id, kind, value, asset, public_key, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(bundle_id) DO UPDATE SET
	kind = excluded.kind, value = excluded.value, asset = excluded.asset,
	public_key = excluded.public_key, updated_at = excluded.updated_at`,
		o.BundleID, string(o.Kind), o.Value, o.Asset, o.PublicKey, at.Unix()); err != nil {
		return fmt.Errorf("store: set override %s: %w", o.BundleID, err)
	}
	if _, err := s.db.Exec(`DELETE FROM check_success WHERE bundle_id = ?`, o.BundleID); err != nil {
		return fmt.Errorf("store: clear check cache %s: %w", o.BundleID, err)
	}
	return nil
}

// DeleteOverride removes the source override for bundleID.
func (s *Store) DeleteOverride(bundleID string) error {
	if _, err := s.db.Exec(`DELETE FROM source_overrides WHERE bundle_id = ?`, bundleID); err != nil {
		return fmt.Errorf("store: delete override %s: %w", bundleID, err)
	}
	if _, err := s.db.Exec(`DELETE FROM check_success WHERE bundle_id = ?`, bundleID); err != nil {
		return fmt.Errorf("store: clear check cache %s: %w", bundleID, err)
	}
	return nil
}

// Apps returns every app in the database, sorted by name.
func (s *Store) Apps() ([]model.InstalledApp, error) {
	rows, err := s.db.Query(`
SELECT bundle_id, path, name, short_version, build_version, team_id,
       signing_id, feed_url, public_key, min_os, app_store, managed_by,
       format, icon_path, install_kind, install_location, uninstall_command,
       skipped_version
FROM apps
ORDER BY name COLLATE NOCASE, bundle_id`)
	if err != nil {
		return nil, fmt.Errorf("store: list apps: %w", err)
	}
	defer rows.Close()

	apps := []model.InstalledApp{}
	for rows.Next() {
		var a model.InstalledApp
		if err := rows.Scan(
			&a.BundleID, &a.Path, &a.Name, &a.ShortVersion, &a.BuildVersion,
			&a.TeamID, &a.SigningID, &a.SparkleFeed, &a.SparklePubKey, &a.MinOS,
			&a.AppStore, &a.ManagedBy, &a.Format, &a.IconPath,
			&a.InstallKind, &a.InstallLocation, &a.UninstallCommand,
			&a.SkippedVersion,
		); err != nil {
			return nil, fmt.Errorf("store: scan row: %w", err)
		}
		apps = append(apps, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list apps: %w", err)
	}
	return apps, nil
}
