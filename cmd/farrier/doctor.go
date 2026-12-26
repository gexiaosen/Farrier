// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

const (
	checkOK   = "ok"
	checkWarn = "warn"
	checkFail = "fail"
	checkSkip = "skip"
)

// doctorCheck is one line of the doctor report.
type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail | skip
	Detail string `json:"detail"`
}

// doctorOutput is the shape of `farrier doctor --json`.
type doctorOutput struct {
	Checks []doctorCheck `json:"checks"`
}

func newDoctor(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the Farrier setup: helper, permissions, caches, sources",
		Long: `Doctor verifies that Farrier can do its job on this machine: data
directories are writable, the database opens, farrier-helper is where it is
expected, /Applications can be modified (App Management permission), and
which update sources the installed apps match. It never changes apps.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.OutOrStdout()
			checks := runDoctor()
			var fails int
			for _, c := range checks {
				if c.Status == checkFail {
					fails++
				}
			}
			if *jsonOut {
				if err := writeJSON(w, doctorOutput{Checks: checks}); err != nil {
					return err
				}
			} else {
				printDoctor(w, checks)
			}
			if fails > 0 {
				return fmt.Errorf("doctor found %d problem(s)", fails)
			}
			return nil
		},
	}
}

func printDoctor(w io.Writer, checks []doctorCheck) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, c := range checks {
		mark := "✓"
		switch c.Status {
		case checkWarn:
			mark = "!"
		case checkFail:
			mark = "✗"
		case checkSkip:
			mark = "-"
		}
		fmt.Fprintf(tw, "%s %s\t%s\n", mark, c.Name, c.Detail)
	}
	tw.Flush()
}

func runDoctor() []doctorCheck {
	var checks []doctorCheck
	add := func(name, status, detail string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail})
	}

	// OS
	if v := host.OSVersion(); v != "" {
		add("os", checkOK, "macOS "+v)
	} else {
		add("os", checkWarn, "cannot determine the OS version")
	}

	// Directories
	for _, d := range []struct{ name, path string }{
		{"data dir", config.DataDir()},
		{"cache dir", config.CacheDir()},
		{"log dir", config.LogDir()},
	} {
		if err := os.MkdirAll(d.path, 0o755); err != nil {
			add(d.name, checkFail, fmt.Sprintf("%s: %v", d.path, err))
			continue
		}
		if err := probeWritable(d.path); err != nil {
			add(d.name, checkFail, fmt.Sprintf("%s is not writable: %v", d.path, err))
			continue
		}
		add(d.name, checkOK, d.path)
	}

	// Database and the scanned apps
	var apps []model.InstalledApp
	st, err := store.Open(config.DBPath())
	if err != nil {
		add("database", checkFail, err.Error())
	} else {
		defer st.Close()
		stats, serr := st.Stats()
		if serr != nil {
			add("database", checkFail, serr.Error())
		} else {
			detail := fmt.Sprintf("%d apps (%d with a Sparkle feed), %d pending update(s), %d history row(s)",
				stats.Apps, stats.SparkleApps, stats.PendingUpdates, stats.HistoryRows)
			status := checkOK
			if stats.Apps == 0 {
				status = checkWarn
				detail += "; run `farrier list` to scan"
			}
			add("database", status, detail)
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
		add("sources", checkFail, "built-in recipes: "+rerr.Error())
	} else {
		add("sources", checkOK, fmt.Sprintf("%d built-in recipe(s), matching %d installed app(s)", len(list), matched))
	}

	// Helper binary
	if p, herr := install.FindHelper(); herr != nil {
		add("helper", checkFail, herr.Error())
	} else {
		add("helper", checkOK, p)
	}

	// App Management: can this process modify /Applications?
	if runtime.GOOS != "darwin" {
		add("app management", checkSkip, "macOS only")
	} else if fi, serr := os.Stat("/Applications"); serr != nil || !fi.IsDir() {
		add("app management", checkSkip, "/Applications not found")
	} else if perr := probeWritable("/Applications"); perr != nil {
		add("app management", checkFail, fmt.Sprintf("cannot modify /Applications: %v — allow Farrier (or the terminal app running it) in System Settings → Privacy & Security → App Management", perr))
	} else {
		add("app management", checkOK, "/Applications is writable")
	}

	// GitHub token (optional)
	if os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("GH_TOKEN") != "" {
		add("github api", checkOK, "token set (5000 requests/hour)")
	} else {
		add("github api", checkOK, "anonymous (60 requests/hour); set GITHUB_TOKEN to raise the limit")
	}

	// Caches: staging leftovers and backups
	stagingDir := filepath.Join(config.CacheDir(), "staging")
	staged := 0
	if entries, eerr := os.ReadDir(stagingDir); eerr == nil {
		staged = len(entries)
	}
	if staged > 0 {
		add("staging", checkWarn, fmt.Sprintf("%d app(s) with staged files left in %s (kept from verify / failed installs)", staged, stagingDir))
	} else {
		add("staging", checkOK, "no staged files left behind")
	}
	backupsDir := filepath.Join(config.DataDir(), "backups")
	nBackups, backupBytes := countBackups(backupsDir)
	if nBackups > 0 {
		add("backups", checkOK, fmt.Sprintf("%d backup(s), %.1f MB in %s", nBackups, float64(backupBytes)/(1<<20), backupsDir))
	} else {
		add("backups", checkOK, "no backups yet")
	}
	return checks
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
