// SPDX-License-Identifier: GPL-3.0-or-later

// Package recipes holds Farrier's built-in update recipes: YAML files that
// map an installed app (by bundle id) to a GitHub Releases repository and
// tell Farrier which release asset belongs to this Mac.
//
// The YAML files next to this file are embedded into the binary and are
// also the templates for community recipes (validated against schema.json).
package recipes

import (
	"bytes"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/gexiaosen/farrier/internal/source"
	"gopkg.in/yaml.v3"
)

//go:embed *.yaml schema.json
var builtin embed.FS

// Recipe maps one app to an update source. GitHub recipes point at a
// repository; electron recipes read the app's electron-updater
// latest-mac.yml feed; tauri recipes read the Tauri updater JSON feed; json
// recipes read a generic JSON document with configurable field paths.
type Recipe struct {
	ID         string `yaml:"id" json:"id"`
	Name       string `yaml:"name,omitempty" json:"name,omitempty"`
	BundleID   string `yaml:"bundle_id" json:"bundle_id"`
	Source     string `yaml:"source,omitempty" json:"source,omitempty"` // "github" (default), "electron", "tauri" or "json"
	Repo       string `yaml:"repo,omitempty" json:"repo,omitempty"`     // "owner/name" for github recipes
	Feed       string `yaml:"feed,omitempty" json:"feed,omitempty"`     // feed URL for electron/tauri/json recipes
	FeedAMD64  string `yaml:"feed_amd64,omitempty" json:"feed_amd64,omitempty"`
	Asset      string `yaml:"asset" json:"asset"` // regexp on asset names or download URL path
	AssetAMD64 string `yaml:"asset_amd64,omitempty" json:"asset_amd64,omitempty"`
	Notes      string `yaml:"notes,omitempty" json:"notes,omitempty"`

	// PublicKey is the trusted Ed25519 public key (base64 or hex) for
	// tauri/json signatures over the archive bytes.
	PublicKey string `yaml:"public_key,omitempty" json:"public_key,omitempty"`

	// Field paths for generic JSON feeds (dot paths like "release.version" or
	// "files[0].url"). Empty fields fall back to DefaultJSONPaths().
	VersionPath   string `yaml:"version_path,omitempty" json:"version_path,omitempty"`
	URLPath       string `yaml:"url_path,omitempty" json:"url_path,omitempty"`
	SHA256Path    string `yaml:"sha256_path,omitempty" json:"sha256_path,omitempty"`
	SHA512Path    string `yaml:"sha512_path,omitempty" json:"sha512_path,omitempty"`
	SizePath      string `yaml:"size_path,omitempty" json:"size_path,omitempty"`
	NotesPath     string `yaml:"notes_path,omitempty" json:"notes_path,omitempty"`
	SignaturePath string `yaml:"signature_path,omitempty" json:"signature_path,omitempty"`
}

// JSONPaths returns the resolved field paths for a source: json recipe.
func (r Recipe) JSONPaths() source.JSONPaths {
	p := source.DefaultJSONPaths()
	set := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	set(&p.Version, r.VersionPath)
	set(&p.URL, r.URLPath)
	set(&p.SHA256, r.SHA256Path)
	set(&p.SHA512, r.SHA512Path)
	set(&p.Size, r.SizePath)
	set(&p.Notes, r.NotesPath)
	set(&p.Signature, r.SignaturePath)
	return p
}

var (
	idRE   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	repoRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

// Validate checks a recipe for obvious mistakes.
func (r Recipe) Validate() error {
	if !idRE.MatchString(r.ID) {
		return fmt.Errorf("id %q: want lowercase letters, digits and dashes", r.ID)
	}
	if r.BundleID == "" {
		return errors.New("bundle_id is required")
	}
	hasJSONPaths := r.VersionPath != "" || r.URLPath != "" || r.SHA256Path != "" ||
		r.SHA512Path != "" || r.SizePath != "" || r.NotesPath != "" || r.SignaturePath != ""
	switch r.Source {
	case "", "github":
		if !repoRE.MatchString(r.Repo) {
			return fmt.Errorf("repo %q: want owner/name", r.Repo)
		}
		if r.Feed != "" || r.FeedAMD64 != "" {
			return errors.New("feed is only valid for source: electron, tauri or json")
		}
		if r.PublicKey != "" {
			return errors.New("public_key is only valid for source: tauri or json")
		}
		if hasJSONPaths {
			return errors.New("json field paths are only valid for source: json")
		}
	case "electron", "tauri", "json":
		if r.Repo != "" {
			return errors.New("repo is only valid for source: github")
		}
		if err := validateHTTPS(r.Feed); err != nil {
			return fmt.Errorf("feed: %w", err)
		}
		if r.FeedAMD64 != "" {
			if err := validateHTTPS(r.FeedAMD64); err != nil {
				return fmt.Errorf("feed_amd64: %w", err)
			}
		}
		if r.Source == "electron" {
			if r.PublicKey != "" {
				return errors.New("public_key is only valid for source: tauri or json")
			}
			if hasJSONPaths {
				return errors.New("json field paths are only valid for source: json")
			}
		}
		if r.Source == "tauri" && hasJSONPaths {
			return errors.New("json field paths are only valid for source: json")
		}
		if r.PublicKey != "" {
			if err := validateEd25519Key(r.PublicKey); err != nil {
				return fmt.Errorf("public_key: %w", err)
			}
		}
	default:
		return fmt.Errorf("source %q: only github, electron, tauri and json are supported", r.Source)
	}
	if r.Asset == "" {
		return errors.New("asset is required")
	}
	if _, err := regexp.Compile(r.Asset); err != nil {
		return fmt.Errorf("asset: %w", err)
	}
	if r.AssetAMD64 != "" {
		if _, err := regexp.Compile(r.AssetAMD64); err != nil {
			return fmt.Errorf("asset_amd64: %w", err)
		}
	}
	return nil
}

func validateEd25519Key(raw string) error {
	raw = strings.TrimSpace(raw)
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(raw); err == nil && len(b) == 32 {
			return nil
		}
	}
	return errors.New("want a 32-byte Ed25519 public key (base64 or 64-char hex)")
}

func validateHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%q: want an https URL", raw)
	}
	return nil
}

// FeedURL returns the electron/tauri feed URL for this architecture. The
// _amd64 fields describe macOS x86_64 feeds, so they only apply on darwin;
// Linux and other platforms use the portable Feed field or a user override.
func (r Recipe) FeedURL() string {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" && r.FeedAMD64 != "" {
		return r.FeedAMD64
	}
	return r.Feed
}

// AssetPattern returns the asset regexp for this machine's architecture.
func (r Recipe) AssetPattern() string {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" && r.AssetAMD64 != "" {
		return r.AssetAMD64
	}
	return r.Asset
}

// All returns the built-in recipes sorted by id.
func All() ([]Recipe, error) {
	return LoadFS(builtin)
}

// LoadFS parses every *.yaml file in fsys into recipes sorted by id.
// Unknown fields are rejected so typos do not silently disable a recipe.
func LoadFS(fsys fs.FS) ([]Recipe, error) {
	names, err := fs.Glob(fsys, "*.yaml")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []Recipe
	seen := map[string]string{}
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		var r Recipe
		if err := dec.Decode(&r); err != nil {
			return nil, fmt.Errorf("recipe %s: %w", filepath.Base(name), err)
		}
		if err := r.Validate(); err != nil {
			return nil, fmt.Errorf("recipe %s: %w", filepath.Base(name), err)
		}
		if prev, dup := seen[r.ID]; dup {
			return nil, fmt.Errorf("recipe %s: duplicate id %q (also in %s)", filepath.Base(name), r.ID, prev)
		}
		seen[r.ID] = name
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Find returns the recipe for bundleID.
func Find(list []Recipe, bundleID string) (Recipe, bool) {
	for _, r := range list {
		if r.BundleID == bundleID {
			return r, true
		}
	}
	return Recipe{}, false
}
