// SPDX-License-Identifier: GPL-3.0-or-later

// Package scan discovers the applications installed on the local machine.
package scan

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/gexiaosen/farrier/internal/model"
)

const (
	// MaxDepth is how many directory levels below a root are searched.
	MaxDepth = 3
	// workers bounds concurrent per-bundle work (Info.plist, codesign).
	workers = 8
)

// DefaultRoots returns the application folders that exist on this machine:
// /Applications and ~/Applications on macOS.
func DefaultRoots() []string { return defaultRoots() }

// InspectBundle reads one app bundle on disk: its Info.plist and its code
// signature. It returns false when the bundle has no readable Info.plist or
// no bundle id. Apple's own apps are not filtered out here; Scan filters
// them.
func InspectBundle(path string) (model.InstalledApp, bool) { return readBundle(path) }

// Scan walks each root (DefaultRoots when none is given), up to MaxDepth
// levels deep, and returns the app bundles it finds sorted by name. A bundle
// that cannot be parsed is skipped: one broken app must not fail the scan.
func Scan(roots ...string) ([]model.InstalledApp, error) {
	if len(roots) == 0 {
		roots = DefaultRoots()
	}
	var paths []string
	for _, root := range roots {
		walkRoot(root, &paths)
	}
	return inspectAll(paths), nil
}

// walkRoot appends every *.app bundle under root to out, without descending
// into bundles themselves.
func walkRoot(root string, out *[]string) {
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil // skip what we cannot read
		}
		if strings.HasSuffix(d.Name(), ".app") {
			*out = append(*out, path)
			return filepath.SkipDir
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		// rel counts from 1 for a direct child of root.
		if strings.Count(rel, string(filepath.Separator))+1 >= MaxDepth {
			return filepath.SkipDir
		}
		return nil
	})
}

func inspectAll(paths []string) []model.InstalledApp {
	if len(paths) == 0 {
		return nil
	}
	sem := make(chan struct{}, workers)
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		apps = make([]model.InstalledApp, 0, len(paths))
	)
	for _, p := range paths {
		wg.Add(1)
		sem <- struct{}{}
		go func(path string) {
			defer wg.Done()
			defer func() { <-sem }()
			if app, ok := inspectApp(path); ok {
				mu.Lock()
				apps = append(apps, app)
				mu.Unlock()
			}
		}(p)
	}
	wg.Wait()
	sort.Slice(apps, func(i, j int) bool {
		li, lj := strings.ToLower(apps[i].Name), strings.ToLower(apps[j].Name)
		if li != lj {
			return li < lj
		}
		if apps[i].Name != apps[j].Name {
			return apps[i].Name < apps[j].Name
		}
		return apps[i].BundleID < apps[j].BundleID
	})
	return apps
}
