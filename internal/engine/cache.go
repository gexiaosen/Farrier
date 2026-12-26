// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/update"
)

// backupsRoot is where the install helper keeps previous app versions.
func backupsRoot() string {
	return filepath.Join(config.DataDir(), "backups")
}

// BackupUsage reports how many previous-version backups exist and how many
// bytes they hold.
func (e *Engine) BackupUsage() (int, int64) {
	return countBackups(backupsRoot())
}

// CleanBackups removes every previous-version backup and returns the bytes
// freed. Downloads and staging copies are cleaned by CleanCache instead.
func (e *Engine) CleanBackups() (int64, error) {
	_, size := countBackups(backupsRoot())
	if err := os.RemoveAll(backupsRoot()); err != nil {
		return 0, err
	}
	return size, nil
}

// removeBackup deletes one backup bundle's version folder under the
// backups root. It refuses paths outside the standard
// backups/<bundle>/<version>/<App.app> layout.
func removeBackup(backupPath string) error {
	if backupPath == "" {
		return nil
	}
	root := backupsRoot()
	rel, err := filepath.Rel(root, backupPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return fmt.Errorf("backup path %s is outside %s", backupPath, root)
	}
	if parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("backup path %s is not backups/<bundle>/<version>/<app>", backupPath)
	}
	versionDir := filepath.Dir(backupPath)
	if err := os.RemoveAll(versionDir); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(versionDir)) // per-app folder, only if empty
	return nil
}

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
	e.discardAllPending()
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

// CleanAppCache removes the downloads and staging cache for one app and
// returns the bytes freed. It is used when a paused update is cancelled.
func (e *Engine) CleanAppCache(bundleID string) (int64, error) {
	e.discardPending(bundleID)
	root := e.cacheRoot()
	downloads, staging := update.AppCacheDirs(root, bundleID)
	var freed int64
	for _, dir := range []string{downloads, staging} {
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
