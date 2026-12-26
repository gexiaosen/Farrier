// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// tempDirs lists the cache subdirectories Farrier may delete freely:
// downloaded archives and unpacked staging copies. The github ETag cache
// and the cache root itself are left alone.
var tempDirs = []string{"downloads", "staging"}

// CacheUsage returns the bytes held by downloaded archives and staged
// copies under the active cache directory.
func (e *Engine) CacheUsage() (int64, error) {
	root := e.cacheRoot()
	var total int64
	for _, sub := range tempDirs {
		n, err := treeSize(filepath.Join(root, sub))
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// CleanCache removes downloaded archives and staged copies under the
// active cache directory and returns the bytes freed.
func (e *Engine) CleanCache() (int64, error) {
	root := e.cacheRoot()
	var freed int64
	for _, sub := range tempDirs {
		dir := filepath.Join(root, sub)
		n, err := treeSize(dir)
		if err != nil {
			return freed, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return freed, err
		}
		freed += n
	}
	return freed, nil
}

func treeSize(root string) (int64, error) {
	var total int64
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	return total, err
}
