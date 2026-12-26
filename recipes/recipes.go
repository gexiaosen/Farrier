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
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"

	"gopkg.in/yaml.v3"
)

//go:embed *.yaml schema.json
var builtin embed.FS

// Recipe maps one app to a GitHub Releases repository.
type Recipe struct {
	ID         string `yaml:"id" json:"id"`
	Name       string `yaml:"name,omitempty" json:"name,omitempty"`
	BundleID   string `yaml:"bundle_id" json:"bundle_id"`
	Source     string `yaml:"source,omitempty" json:"source,omitempty"` // "github" (the default)
	Repo       string `yaml:"repo" json:"repo"`                         // "owner/name"
	Asset      string `yaml:"asset" json:"asset"`                       // regexp on asset names: arm64 / universal
	AssetAMD64 string `yaml:"asset_amd64,omitempty" json:"asset_amd64,omitempty"`
	Notes      string `yaml:"notes,omitempty" json:"notes,omitempty"`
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
	if r.Source != "" && r.Source != "github" {
		return fmt.Errorf("source %q: only github is supported", r.Source)
	}
	if !repoRE.MatchString(r.Repo) {
		return fmt.Errorf("repo %q: want owner/name", r.Repo)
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

// AssetPattern returns the asset regexp for this machine's architecture.
func (r Recipe) AssetPattern() string {
	if runtime.GOARCH == "amd64" && r.AssetAMD64 != "" {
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
