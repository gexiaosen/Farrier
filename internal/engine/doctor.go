// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// Statuses of a doctor check.
const (
	CheckOK   = "ok"
	CheckWarn = "warn"
	CheckFail = "fail"
	CheckSkip = "skip"
)

// Check names doctor looks at. The desktop UI keys its permission
// onboarding on AppManagementCheck and HelperCheck.
const (
	OSCheck            = "os"
	DatabaseCheck      = "database"
	SourcesCheck       = "sources"
	HelperCheck        = "helper"
	AppManagementCheck = "app management"
	StagingCheck       = "staging"
	BackupsCheck       = "backups"
)

// DoctorCheck is one line of the doctor report.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail | skip
	Detail string `json:"detail"`
}

// Doctor checks the machine Farrier runs on: directories are writable, the
// database opens, the built-in recipes match installed apps,
// farrier-helper is where it is expected, /Applications can be modified
// (App Management permission), a GitHub token is set or not, and what the
// caches and backups hold. It never changes apps.
func Doctor() []DoctorCheck { return DoctorAt(config.CacheDir()) }

// DoctorAt is Doctor with an explicit cache directory, used when the user
// moved the temp directory away from config.CacheDir().
func DoctorAt(cacheDir string) []DoctorCheck {
	if cacheDir == "" {
		cacheDir = config.CacheDir()
	}
	var checks []DoctorCheck
	add := func(name, status, detail string) {
		checks = append(checks, DoctorCheck{Name: name, Status: status, Detail: detail})
	}

	// OS
	if v := host.OSVersion(); v != "" {
		add(OSCheck, CheckOK, osName()+" "+v)
	} else {
		add(OSCheck, CheckWarn, "cannot determine the OS version")
	}

	// Directories
	for _, d := range []struct{ name, path string }{
		{"data dir", config.DataDir()},
		{"cache dir", cacheDir},
		{"log dir", config.LogDir()},
	} {
		if err := os.MkdirAll(d.path, 0o755); err != nil {
			add(d.name, CheckFail, fmt.Sprintf("%s: %v", d.path, err))
			continue
		}
		if err := probeWritable(d.path); err != nil {
			add(d.name, CheckFail, fmt.Sprintf("%s is not writable: %v", d.path, err))
			continue
		}
		add(d.name, CheckOK, d.path)
	}

	// Database and the scanned apps
	var apps []model.InstalledApp
	st, err := store.Open(config.DBPath())
	if err != nil {
		add(DatabaseCheck, CheckFail, err.Error())
	} else {
		defer st.Close()
		stats, serr := st.Stats()
		if serr != nil {
			add(DatabaseCheck, CheckFail, serr.Error())
		} else {
			detail := fmt.Sprintf("%d apps (%d with a Sparkle feed), %d pending update(s), %d history row(s)",
				stats.Apps, stats.SparkleApps, stats.PendingUpdates, stats.HistoryRows)
			status := CheckOK
			if stats.Apps == 0 {
				status = CheckWarn
				detail += "; run `farrier list` to scan"
			}
			add(DatabaseCheck, status, detail)
		}
		if a, aerr := st.Apps(); aerr == nil {
			apps = a
		}
	}

	// Sources: built-in recipes matched against the installed apps
	list, rerr := recipes.All()
	matched := 0
	for _, a := range apps {
		if a.SparkleFeed == "" {
			if _, ok := recipes.Find(list, a.BundleID); ok {
				matched++
			}
		}
	}
	if rerr != nil {
		add(SourcesCheck, CheckFail, "built-in recipes: "+rerr.Error())
	} else {
		add(SourcesCheck, CheckOK, fmt.Sprintf("%d built-in recipe(s), matching %d installed app(s)", len(list), matched))
	}

	// Helper binary
	if p, herr := install.FindHelper(); herr != nil {
		add(HelperCheck, CheckFail, herr.Error())
	} else {
		add(HelperCheck, CheckOK, p)
	}

	// App Management: can this process modify /Applications? Linux AppImage
	// updates live in user-writable locations, so no equivalent gate exists.
	if runtime.GOOS != "darwin" {
		switch runtime.GOOS {
		case "linux":
			add(AppManagementCheck, CheckSkip, "not required on Linux: AppImage updates run as the current user")
		case "windows":
			add(AppManagementCheck, CheckSkip, "not required on Windows: portable EXE updates run as the current user")
		default:
			add(AppManagementCheck, CheckSkip, "macOS only")
		}
	} else if fi, serr := os.Stat("/Applications"); serr != nil || !fi.IsDir() {
		add(AppManagementCheck, CheckSkip, "/Applications not found")
	} else if perr := probeWritable("/Applications"); perr != nil {
		add(AppManagementCheck, CheckFail, fmt.Sprintf("cannot modify /Applications: %v — allow Farrier (or the terminal app running it) in System Settings → Privacy & Security → App Management", perr))
	} else {
		add(AppManagementCheck, CheckOK, "/Applications is writable")
	}

	// GitHub token (optional)
	if os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("GH_TOKEN") != "" {
		add("github api", CheckOK, "token set (5000 requests/hour)")
	} else {
		add("github api", CheckOK, "anonymous (60 requests/hour); set GITHUB_TOKEN to raise the limit")
	}

	// Caches: staging leftovers and backups
	stagingDir := filepath.Join(cacheDir, "staging")
	staged := 0
	if entries, eerr := os.ReadDir(stagingDir); eerr == nil {
		staged = len(entries)
	}
	if staged > 0 {
		add(StagingCheck, CheckWarn, fmt.Sprintf("%d app(s) with staged files left in %s (kept from verify / failed installs)", staged, stagingDir))
	} else {
		add(StagingCheck, CheckOK, "no staged files left behind")
	}
	backupsDir := filepath.Join(config.DataDir(), "backups")
	nBackups, backupBytes := countBackups(backupsDir)
	if nBackups > 0 {
		add(BackupsCheck, CheckOK, fmt.Sprintf("%d backup(s), %.1f MB in %s", nBackups, float64(backupBytes)/(1<<20), backupsDir))
	} else {
		add(BackupsCheck, CheckOK, "no backups yet")
	}
	return checks
}

// FindCheck returns the named check from a doctor report.
func FindCheck(checks []DoctorCheck, name string) (DoctorCheck, bool) {
	for _, c := range checks {
		if c.Name == name {
			return c, true
		}
	}
	return DoctorCheck{}, false
}

// probeWritable checks that dir accepts new files by creating and removing
// a tiny one. It is how doctor notices a missing App Management permission
// without touching any app.
func probeWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".farrier-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

// countBackups counts app backups (directories directly under each app's
// backup folder that hold an .app) and their total size.
func countBackups(root string) (count int, size int64) {
	apps, err := os.ReadDir(root)
	if err != nil {
		return 0, 0
	}
	for _, app := range apps {
		if !app.IsDir() {
			continue
		}
		versions, verr := os.ReadDir(filepath.Join(root, app.Name()))
		if verr != nil {
			continue
		}
		for _, v := range versions {
			if !v.IsDir() {
				continue
			}
			count++
			_ = filepath.WalkDir(filepath.Join(root, app.Name(), v.Name()), func(_ string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if info, ierr := d.Info(); ierr == nil {
					size += info.Size()
				}
				return nil
			})
		}
	}
	return count, size
}

// osName is the human name of the current OS used in doctor's OS line.
func osName() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "linux":
		return "Linux"
	case "windows":
		return "Windows"
	default:
		return runtime.GOOS
	}
}
