// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// DefaultCaskCatalogURL is Homebrew's public Cask JSON catalog. Unlike
// `brew`, this endpoint needs no local Homebrew installation.
const DefaultCaskCatalogURL = "https://formulae.brew.sh/api/cask.json"

const (
	maxCaskCatalogBytes = 64 << 20
	caskCatalogTTL      = 12 * time.Hour
)

// HomebrewOptions configures LoadCaskCatalog.
type HomebrewOptions struct {
	CatalogURL string // "" means DefaultCaskCatalogURL
	CacheDir   string // "" disables the on-disk cache
	Client     *http.Client
	Now        func() time.Time // nil means time.Now
}

// Cask is the subset of one Homebrew Cask needed to check and verify an app.
type Cask struct {
	Token              string            `json:"token"`
	Version            string            `json:"version"`
	BundleShortVersion string            `json:"bundle_short_version"`
	URL                string            `json:"url"`
	SHA256             string            `json:"sha256"`
	AutoUpdates        bool              `json:"auto_updates"`
	Deprecated         bool              `json:"deprecated"`
	Disabled           bool              `json:"disabled"`
	Artifacts          []json.RawMessage `json:"artifacts"`

	appNames  []string
	bundleIDs []string
}

var bundleIDPattern = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9-]*(?:\.[A-Za-z0-9][A-Za-z0-9-]*)+`)

// AppNames extracts the .app bundle names from the cask's artifacts.
func (c *Cask) AppNames() []string {
	if c.appNames != nil {
		return c.appNames
	}
	var out []string
	for _, raw := range c.Artifacts {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			continue
		}
		appRaw, ok := obj["app"]
		if !ok {
			continue
		}
		var one string
		if err := json.Unmarshal(appRaw, &one); err == nil {
			if one != "" {
				out = append(out, one)
			}
			continue
		}
		var many []string
		if err := json.Unmarshal(appRaw, &many); err == nil {
			out = append(out, many...)
		}
	}
	c.appNames = out
	return out
}

// BundleIDs extracts bundle identifiers mentioned by the cask's zap and
// uninstall cleanup metadata (for example ~/Library/Caches/com.example.App or
// ~/Library/Preferences/com.example.App.plist). Homebrew's catalog has no
// dedicated bundle_id field, and cleanup paths are the portable identity hint
// available for disambiguating casks that share an .app file name.
func (c *Cask) BundleIDs() []string {
	if c.bundleIDs != nil {
		return c.bundleIDs
	}
	seen := map[string]bool{}
	var walk func(any, bool)
	walk = func(v any, cleanup bool) {
		switch x := v.(type) {
		case string:
			if !cleanup {
				return
			}
			for _, id := range bundleIDsFromText(x) {
				seen[id] = true
			}
		case []any:
			for _, item := range x {
				walk(item, cleanup)
			}
		case map[string]any:
			for key, val := range x {
				walk(val, cleanup || key == "zap" || key == "uninstall")
			}
		}
	}
	for _, raw := range c.Artifacts {
		var v any
		if err := json.Unmarshal(raw, &v); err == nil {
			walk(v, false)
		}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	c.bundleIDs = ids
	return ids
}

func bundleIDsFromText(s string) []string {
	var out []string
	for _, match := range bundleIDPattern.FindAllString(s, -1) {
		id := strings.ToLower(match)
		for _, suffix := range []string{".plist", ".savedstate"} {
			id = strings.TrimSuffix(id, suffix)
		}
		if strings.Count(id, ".") < 2 || strings.HasPrefix(id, "com.apple.") {
			continue
		}
		out = append(out, id)
	}
	return out
}

// CompareVersion is the marketing version of the cask used for comparisons
// and display. Casks often append a build number or a comma-separated hash
// ("2.3.1,25428", "7.0.0_260812_01,9.9.33,..."); only the leading version is
// comparable with the installed CFBundleShortVersionString.
func (c *Cask) CompareVersion() string {
	v := strings.TrimSpace(c.Version)
	if i := strings.IndexAny(v, ",_- "); i > 0 {
		v = v[:i]
	}
	v = NormalizeTag(v)
	return strings.TrimRight(strings.TrimSpace(v), ".")
}

// DownloadSHA256 returns a normalized sha256 for the cask artifact, or "" when
// Homebrew marks it no_check / absent.
func (c *Cask) DownloadSHA256() string {
	h := strings.ToLower(strings.TrimSpace(c.SHA256))
	if len(h) != 64 {
		return ""
	}
	for _, r := range h {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return ""
		}
	}
	return h
}

// Usable reports whether the cask has a concrete macOS download this Farrier
// build can check: not disabled/deprecated, concrete numeric version, https
// URL with no unresolved placeholders.
func (c *Cask) Usable() bool {
	if c == nil || c.Deprecated || c.Disabled || c.Token == "" {
		return false
	}
	v := c.CompareVersion()
	if v == "" || !(v[0] >= '0' && v[0] <= '9') {
		return false
	}
	rawURL := strings.TrimSpace(c.URL)
	if strings.Contains(rawURL, "#{") {
		return false
	}
	u, err := url.Parse(rawURL)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// CaskCatalog indexes one downloaded casks.json by token and .app artifact
// name. Ambiguous artifact names are deliberately not matched.
type CaskCatalog struct {
	ByToken map[string]*Cask
	byApp   map[string][]*Cask
}

// NewCaskCatalog parses and indexes a casks.json payload.
func NewCaskCatalog(data []byte) (*CaskCatalog, error) {
	var casks []*Cask
	if err := json.Unmarshal(data, &casks); err != nil {
		return nil, fmt.Errorf("parse Homebrew cask catalog: %w", err)
	}
	cat := &CaskCatalog{ByToken: make(map[string]*Cask, len(casks)), byApp: map[string][]*Cask{}}
	for _, c := range casks {
		if c == nil || c.Token == "" {
			continue
		}
		cat.ByToken[c.Token] = c
		if !c.Usable() {
			continue
		}
		seen := map[string]bool{}
		for _, name := range c.AppNames() {
			key := strings.ToLower(strings.TrimSpace(name))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			cat.byApp[key] = append(cat.byApp[key], c)
		}
	}
	return cat, nil
}

// MatchCask finds the cask whose .app artifact has the same file name as appPath.
// It returns false when no cask matches or when more than one active cask
// claims that bundle name; callers can resolve ambiguity with ResolveCask or
// an explicit override.
func (c *CaskCatalog) MatchCask(appPath string) (*Cask, bool) {
	return c.matchCask(appPath, "", "")
}

// ResolveCask is MatchCask with disambiguation for casks that share an .app
// file name. When several usable casks claim the same name it prefers, in
// order: a cask whose cleanup metadata names the installed bundle ID (casks
// whose metadata names a different bundle ID are discarded); the cask whose
// version equals the installed marketing version; the only cask without an @
// channel suffix. It refuses to guess when ambiguity remains.
func (c *CaskCatalog) ResolveCask(appPath, installedVersion, bundleID string) (*Cask, bool) {
	return c.matchCask(appPath, strings.TrimSpace(installedVersion), strings.TrimSpace(bundleID))
}

func (c *CaskCatalog) matchCask(appPath, installedVersion, bundleID string) (*Cask, bool) {
	if c == nil || appPath == "" {
		return nil, false
	}
	base := strings.ToLower(filepath.Base(appPath))
	if !strings.HasSuffix(base, ".app") {
		return nil, false
	}
	matches := c.byApp[base]
	var usable []*Cask
	for _, m := range matches {
		if m.Usable() {
			usable = append(usable, m)
		}
	}
	switch len(usable) {
	case 0:
		return nil, false
	case 1:
		return usable[0], true
	}
	if bundleID != "" {
		var matching, unknown []*Cask
		for _, m := range usable {
			ids := m.BundleIDs()
			if len(ids) == 0 {
				unknown = append(unknown, m)
				continue
			}
			for _, id := range ids {
				if strings.EqualFold(id, bundleID) {
					matching = append(matching, m)
					break
				}
			}
		}
		switch len(matching) {
		case 1:
			return matching[0], true
		case 0:
			if len(unknown) == 0 {
				return nil, false
			}
			usable = unknown
		default:
			usable = matching
		}
	}
	if installedVersion != "" {
		var exact []*Cask
		for _, m := range usable {
			if m.CompareVersion() == installedVersion {
				exact = append(exact, m)
			}
		}
		if len(exact) == 1 {
			return exact[0], true
		}
	}
	var stable []*Cask
	for _, m := range usable {
		if !strings.Contains(m.Token, "@") {
			stable = append(stable, m)
		}
	}
	if len(stable) == 1 {
		return stable[0], true
	}
	return nil, false
}

type caskMeta struct {
	ETag      string `json:"etag"`
	FetchedAt int64  `json:"fetched_at"`
}

// LoadCaskCatalog returns the Homebrew cask catalog, caching the download on
// disk for 12 hours and revalidating with ETag after that. Network failures
// fall back to a stale cache when one exists.
func LoadCaskCatalog(ctx context.Context, opts HomebrewOptions) (*CaskCatalog, error) {
	endpoint := opts.CatalogURL
	if endpoint == "" {
		endpoint = DefaultCaskCatalogURL
	}
	client := opts.Client
	if client == nil {
		client = NewHTTPClient()
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	dataPath, metaPath := "", ""
	if opts.CacheDir != "" {
		dataPath = filepath.Join(opts.CacheDir, "cask.json")
		metaPath = filepath.Join(opts.CacheDir, "cask.meta.json")
	}
	cached, _ := os.ReadFile(dataPath)
	if len(cached) > 0 {
		var meta caskMeta
		_ = json.Unmarshal(mustReadFile(metaPath), &meta)
		if meta.FetchedAt > 0 && now().Unix()-meta.FetchedAt < int64(caskCatalogTTL/time.Second) {
			if cat, err := NewCaskCatalog(cached); err == nil {
				return cat, nil
			}
		}
	}

	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		if len(cached) > 0 {
			if cat, cerr := NewCaskCatalog(cached); cerr == nil {
				return cat, nil
			}
		}
		return nil, ErrInsecureURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	var oldMeta caskMeta
	if len(cached) > 0 {
		_ = json.Unmarshal(mustReadFile(metaPath), &oldMeta)
		if oldMeta.ETag != "" {
			req.Header.Set("If-None-Match", oldMeta.ETag)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		if len(cached) > 0 {
			if cat, cerr := NewCaskCatalog(cached); cerr == nil {
				return cat, nil
			}
		}
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		if len(cached) == 0 {
			return nil, errors.New("Homebrew cask catalog answered 304 without a cache")
		}
		cat, err := NewCaskCatalog(cached)
		if err != nil {
			return nil, errors.New("Homebrew cask catalog cache is unreadable")
		}
		// The cached catalog is still current: refresh its timestamp so the
		// TTL starts again instead of revalidating on every later check.
		if metaPath != "" {
			meta := oldMeta
			meta.FetchedAt = now().Unix()
			if b, merr := json.Marshal(meta); merr == nil {
				_ = writeFileAtomic(metaPath, b)
			}
		}
		return cat, nil
	case http.StatusOK:
	default:
		if len(cached) > 0 {
			if cat, cerr := NewCaskCatalog(cached); cerr == nil {
				return cat, nil
			}
		}
		return nil, fmt.Errorf("Homebrew cask catalog: HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCaskCatalogBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxCaskCatalogBytes {
		return nil, fmt.Errorf("Homebrew cask catalog larger than %d bytes", maxCaskCatalogBytes)
	}
	cat, err := NewCaskCatalog(body)
	if err != nil {
		return nil, err
	}
	if dataPath != "" {
		if err := writeFileAtomic(dataPath, body); err == nil {
			meta := caskMeta{ETag: resp.Header.Get("ETag"), FetchedAt: now().Unix()}
			if b, merr := json.Marshal(meta); merr == nil {
				_ = writeFileAtomic(metaPath, b)
			}
		}
	}
	return cat, nil
}

func mustReadFile(path string) []byte {
	if path == "" {
		return nil
	}
	b, _ := os.ReadFile(path)
	return b
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
