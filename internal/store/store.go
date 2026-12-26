// SPDX-License-Identifier: GPL-3.0-or-later

// Package store keeps Farrier's SQLite database: the scanned apps, the
// latest known update for each, install history and settings.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, registers as "sqlite"

	"github.com/gexiaosen/farrier/internal/model"
)

const schemaVersion = 1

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

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("store: read user_version: %w", err)
	}
	if v == 0 {
		if _, err := s.db.Exec(schemaV1); err != nil {
			return fmt.Errorf("store: create schema: %w", err)
		}
		if _, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
			return fmt.Errorf("store: set user_version: %w", err)
		}
	}
	return nil
}

// upsertAppSQL refreshes the scanned columns of one app and keeps user
// state (skipped_version, ignored, latest_*).
const upsertAppSQL = `
INSERT INTO apps (bundle_id, path, name, short_version, build_version, team_id,
	signing_id, feed_url, public_key, min_os, last_scanned_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
	last_scanned_at = excluded.last_scanned_at`

func upsertArgs(a model.InstalledApp, at time.Time) []any {
	return []any{
		a.BundleID, a.Path, a.Name, a.ShortVersion, a.BuildVersion,
		a.TeamID, a.SigningID, a.SparkleFeed, a.SparklePubKey, a.MinOS,
		at.Unix(),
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
// has been installed.
func (s *Store) ClearLatest(bundleID string) error {
	_, err := s.db.Exec(`
UPDATE apps SET latest_version = '', latest_url = '', latest_notes = '' WHERE bundle_id = ?`, bundleID)
	if err != nil {
		return fmt.Errorf("store: clear latest %s: %w", bundleID, err)
	}
	return nil
}

// SaveCheck records the outcome of a check for one app: latestVersion,
// latestURL and latestNotes describe the update found (all empty when the
// app is up to date), src is its source, and at is when it was checked.
func (s *Store) SaveCheck(bundleID, latestVersion, latestURL, latestNotes string, src model.SourceKind, at time.Time) error {
	_, err := s.db.Exec(`
UPDATE apps
SET latest_version = ?, latest_url = ?, latest_notes = ?, source = ?, last_checked_at = ?
WHERE bundle_id = ?`,
		latestVersion, latestURL, latestNotes, string(src), at.Unix(), bundleID)
	if err != nil {
		return fmt.Errorf("store: save check %s: %w", bundleID, err)
	}
	return nil
}

// Apps returns every app in the database, sorted by name.
func (s *Store) Apps() ([]model.InstalledApp, error) {
	rows, err := s.db.Query(`
SELECT bundle_id, path, name, short_version, build_version, team_id,
       signing_id, feed_url, public_key, min_os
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
