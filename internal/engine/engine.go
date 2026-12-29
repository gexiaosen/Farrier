// SPDX-License-Identifier: GPL-3.0-or-later

// Package engine is Farrier's application core: the operations behind the
// CLI and the desktop UI, callable in-process. It owns the store, runs
// checks, drives upgrades and reports their progress, and answers the
// doctor checks.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/settings"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// defaultCheckFreshness is how long a successful check result satisfies
// repeated checks without contacting the update source again. Ten minutes
// cuts repeated GitHub API calls during one session while keeping results
// reasonably current.
const defaultCheckFreshness = 10 * time.Minute

// ErrSkipped is returned by Upgrade (wrapped) when the pending update of an
// app is one the user chose to skip.
var ErrSkipped = errors.New("skipped")

// ErrHandoff is returned by Upgrade (wrapped) when the update belongs to an
// external manager such as the Mac App Store and must be installed there.
var ErrHandoff = errors.New("external updater handoff")

// Engine ties the store to the update sources. The zero value is not
// usable; start from Open or fill the fields of a literal.
type Engine struct {
	Store     *store.Store
	OSVersion string               // "" skips the minimum system version check
	Recipes   []recipes.Recipe     // nil uses the built-in recipes
	GitHub    source.GitHubOptions // token, ETag cache, API base
	Client    *http.Client         // nil uses the default https-only clients
	CacheDir  string               // download/staging root; "" means config.CacheDir()
	Now       func() time.Time     // nil means time.Now
	// CheckFreshness overrides defaultCheckFreshness when > 0.
	CheckFreshness time.Duration
	// AppStoreBase and HomebrewURL override the public endpoints; tests and
	// self-hosted mirrors set them to a local server. "" means the default.
	AppStoreBase string
	HomebrewURL  string
	// WingetPath overrides the winget executable used as the last-resort
	// Windows update source. "" auto-detects winget on Windows and disables
	// the fallback elsewhere.
	WingetPath string

	mu    sync.RWMutex
	prefs *settings.Settings // nil until loaded or saved; literal engines see defaults

	// pending holds an unpacked update whose verification only failed the
	// ad-hoc identity gate. Retrying with explicit user confirmation reuses
	// it instead of downloading the archive again.
	pendingMu sync.Mutex
	pending   map[string]*pendingUpgrade
}

// Open opens the database at config.DBPath() and returns an Engine with the
// default locations.
func Open() (*Engine, error) {
	st, err := store.Open(config.DBPath())
	if err != nil {
		return nil, err
	}
	prefs, err := settings.Load()
	if err != nil {
		// A corrupt or unreadable settings file never blocks startup.
		prefs = settings.Default()
	}
	cacheDir := prefs.EffectiveCacheDir()
	return &Engine{
		Store:     st,
		OSVersion: host.OSVersion(),
		GitHub:    source.GitHubOptions{CacheDir: filepath.Join(cacheDir, "github")},
		CacheDir:  cacheDir,
		prefs:     &prefs,
	}, nil
}

// Close closes the underlying store.
func (e *Engine) Close() error { return e.Store.Close() }

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Apps returns the scanned apps as the store last saw them. Farrier itself
// is managed by the self-update path in Settings and never appears here.
func (e *Engine) Apps() ([]model.InstalledApp, error) {
	apps, err := e.Store.Apps()
	if err != nil {
		return nil, err
	}
	return filterSelfApps(apps), nil
}

// Scan scans the default application folders and syncs the store with what
// is installed now. Farrier itself is left out of the managed app list. It
// returns the number of apps found.
func (e *Engine) Scan() (int, error) {
	apps, err := scan.Scan()
	if err != nil {
		return 0, err
	}
	apps = filterSelfApps(apps)
	if err := e.Store.SyncApps(apps, e.now()); err != nil {
		return 0, err
	}
	return len(apps), nil
}

// Check asks every app that has an update source whether a newer version
// exists and saves the answers in the store. On a first run, an empty store
// is scanned first. It returns one result per checked app.
func (e *Engine) Check(ctx context.Context) ([]check.Result, error) {
	apps, err := e.Apps()
	if err != nil {
		return nil, err
	}
	if len(apps) == 0 {
		if _, err := e.Scan(); err != nil {
			return nil, err
		}
		if apps, err = e.Apps(); err != nil {
			return nil, err
		}
	}
	gh, client, _ := e.sourceSnapshot()
	opts, err := e.checkOptions(gh, client)
	if err != nil {
		return nil, err
	}
	now := e.now()
	var fresh []model.InstalledApp
	cached := map[string]check.Result{}
	for _, app := range apps {
		if res, rec, ok := e.cachedCheck(app, now); ok {
			cached[app.BundleID] = res
			// Restore the visible row if a later failed attempt had cleared it;
			// keep the original success timestamp so the freshness window does
			// not slide forward on cache hits.
			if err := e.Store.SaveCheckSuccess(app.BundleID, appVersionKey(app), rec.LatestVersion,
				model.SourceKind(rec.Source), res.Candidate, time.Unix(rec.CheckedAt, 0)); err != nil {
				return nil, err
			}
			continue
		}
		fresh = append(fresh, app)
	}
	freshResults := check.Run(ctx, fresh, opts)
	freshByID := make(map[string]check.Result, len(freshResults))
	for _, r := range freshResults {
		freshByID[r.App.BundleID] = r
		if r.Status == check.StatusError {
			if err := e.Store.SaveCheckError(r.App.BundleID, r.Source, r.Error, now); err != nil {
				return nil, err
			}
			continue
		}
		if err := e.saveCheckSuccess(r, now); err != nil {
			return nil, err
		}
	}
	results := make([]check.Result, 0, len(apps))
	for _, app := range apps {
		if r, ok := cached[app.BundleID]; ok {
			results = append(results, r)
		} else if r, ok := freshByID[app.BundleID]; ok {
			results = append(results, r)
		}
	}
	return results, nil
}

func appVersionKey(a model.InstalledApp) string {
	return strings.TrimSpace(a.ShortVersion) + "|" + strings.TrimSpace(a.BuildVersion)
}

func (e *Engine) checkFreshness() time.Duration {
	if e.CheckFreshness > 0 {
		return e.CheckFreshness
	}
	return defaultCheckFreshness
}

// cachedCheck rebuilds a recent successful check result for app. It only
// trusts records for the exact installed version/build and within the
// freshness window; entries with a parse error or unknown source are misses.
func (e *Engine) cachedCheck(app model.InstalledApp, now time.Time) (check.Result, store.CheckSuccess, bool) {
	if app.ManagedBy != "" {
		return check.Result{}, store.CheckSuccess{}, false
	}
	rec, ok, err := e.Store.CheckSuccess(app.BundleID)
	if err != nil || !ok || rec.CheckedAt <= 0 || rec.Source == "" {
		return check.Result{}, store.CheckSuccess{}, false
	}
	if rec.InstalledVersion != appVersionKey(app) {
		return check.Result{}, store.CheckSuccess{}, false
	}
	age := now.Sub(time.Unix(rec.CheckedAt, 0))
	if age < 0 || age >= e.checkFreshness() {
		return check.Result{}, store.CheckSuccess{}, false
	}
	src := model.SourceKind(rec.Source)
	res := check.Result{App: app, Source: src, Latest: rec.LatestVersion}
	if rec.CandidateJSON == "" {
		res.Status = check.StatusUpToDate
		return res, rec, true
	}
	var cand model.UpdateCandidate
	if err := json.Unmarshal([]byte(rec.CandidateJSON), &cand); err != nil {
		return check.Result{}, store.CheckSuccess{}, false
	}
	cand.App = app
	if cand.Source == "" {
		cand.Source = src
	}
	res.Candidate = &cand
	if app.SkippedVersion != "" && (app.SkippedVersion == cand.Version ||
		(cand.ShortVersion != "" && app.SkippedVersion == cand.ShortVersion) ||
		app.SkippedVersion == rec.LatestVersion) {
		res.Status = check.StatusSkipped
	} else {
		res.Status = check.StatusUpdateAvailable
	}
	return res, rec, true
}

// saveCheckSuccess persists one successful check, including the candidate's
// digest / EdDSA signature, tied to the installed version it was checked for.
func (e *Engine) saveCheckSuccess(r check.Result, now time.Time) error {
	var ver string
	var cand *model.UpdateCandidate
	src := r.Source
	if r.Status == check.StatusUpdateAvailable || r.Status == check.StatusSkipped {
		ver = r.Latest
		cand = r.Candidate
		if cand != nil && cand.Source != "" {
			src = cand.Source
		}
	}
	return e.Store.SaveCheckSuccess(r.App.BundleID, appVersionKey(r.App), ver, src, cand, now)
}

// Overrides returns the user's manual source overrides.
func (e *Engine) Overrides() ([]model.SourceOverride, error) {
	return e.Store.Overrides()
}

// checkOptions builds the checker options shared by Check and Upgrade,
// including source overrides and the Homebrew cask catalog cache.
func (e *Engine) checkOptions(gh source.GitHubOptions, client *http.Client) (check.Options, error) {
	overrides, err := e.Store.Overrides()
	if err != nil {
		return check.Options{}, err
	}
	homebrewURL := e.HomebrewURL
	if homebrewURL == "" && runtime.GOOS == "darwin" {
		homebrewURL = source.DefaultCaskCatalogURL
	}
	return check.Options{
		OSVersion:        e.OSVersion,
		Recipes:          e.Recipes,
		GitHub:           gh,
		Client:           client,
		Overrides:        overrides,
		AppStoreBase:     e.AppStoreBase,
		HomebrewURL:      homebrewURL,
		HomebrewCacheDir: filepath.Join(e.cacheRoot(), "homebrew"),
		WingetPath:       e.wingetCommand(),
	}, nil
}

// wingetCommand returns the winget executable to use for fallback checks.
// Only Windows enables it automatically; tests and mirrors can set
// Engine.WingetPath explicitly on any platform.
func (e *Engine) wingetCommand() string {
	if strings.TrimSpace(e.WingetPath) != "" {
		return strings.TrimSpace(e.WingetPath)
	}
	if runtime.GOOS != "windows" {
		return ""
	}
	if p, err := exec.LookPath("winget"); err == nil {
		return p
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		p := filepath.Join(local, "Microsoft", "WindowsApps", "winget.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// States returns the stored check/skip state of every scanned app.
func (e *Engine) States() (map[string]store.AppState, error) {
	apps, err := e.Store.Apps()
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.AppState, len(apps))
	for _, a := range apps {
		s, err := e.Store.State(a.BundleID)
		if err != nil {
			return nil, err
		}
		out[a.BundleID] = s
	}
	return out, nil
}

// Skip records that the pending update of an app should not be offered
// until a newer version appears. It returns the version skipped; an app
// with no recorded pending update is an error.
func (e *Engine) Skip(bundleID string) (string, error) {
	state, err := e.Store.State(bundleID)
	if err != nil {
		return "", err
	}
	if state.LatestVersion == "" {
		return "", fmt.Errorf("no pending update recorded: run a check first")
	}
	if err := e.Store.SetSkipped(bundleID, state.LatestVersion); err != nil {
		return "", err
	}
	// Skipping abandons any retained ad-hoc preparation for this version.
	e.discardPending(bundleID)
	return state.LatestVersion, nil
}

// ClearSkip offers the pending update of an app again.
func (e *Engine) ClearSkip(bundleID string) error {
	return e.Store.SetSkipped(bundleID, "")
}

// History returns the most recent install attempts for one app, newest
// first; limit <= 0 means 10.
func (e *Engine) History(bundleID string, limit int) ([]store.HistoryEntry, error) {
	return e.Store.History(bundleID, limit)
}

// HistoryAll returns the most recent install attempts across every app,
// newest first; limit <= 0 means 50.
func (e *Engine) HistoryAll(limit int) ([]store.HistoryEntry, error) {
	return e.Store.AllHistory(limit)
}

// Doctor checks the machine Farrier runs on; see the package function. The
// cache checks follow the engine's active cache directory.
func (e *Engine) Doctor() []DoctorCheck { return DoctorAt(e.cacheRoot()) }

// RecipeList returns the recipes the engine knows: its own or the built-in
// ones.
func (e *Engine) RecipeList() []recipes.Recipe {
	if e.Recipes != nil {
		return e.Recipes
	}
	list, _ := recipes.All()
	return list
}

// displayVersion is the version people see for an installed app.
func displayVersion(a model.InstalledApp) string {
	if a.ShortVersion != "" {
		return a.ShortVersion
	}
	if a.BuildVersion != "" {
		return "(" + a.BuildVersion + ")"
	}
	return "—"
}

// candidateVersion is the version people see for a candidate.
func candidateVersion(c model.UpdateCandidate) string {
	if c.ShortVersion != "" {
		return c.ShortVersion
	}
	return c.Version
}
