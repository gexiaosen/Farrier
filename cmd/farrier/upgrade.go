// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// errSkipped marks an app whose pending update the user chose to skip.
var errSkipped = errors.New("skipped")

// upgradeOutput is the shape of `farrier upgrade --json` for one app.
type upgradeOutput struct {
	BundleID string           `json:"bundle_id"`
	Name     string           `json:"name,omitempty"`
	UpToDate bool             `json:"up_to_date,omitempty"`
	From     string           `json:"from,omitempty"`
	To       string           `json:"to,omitempty"`
	Checks   *verify.Report   `json:"checks,omitempty"`
	Job      *model.JobResult `json:"job,omitempty"`
	Error    string           `json:"error,omitempty"`
}

// upgradeAllOutput is the shape of `farrier upgrade --all --json`.
type upgradeAllOutput struct {
	Results  []upgradeOutput `json:"results"`
	Upgraded int             `json:"upgraded"`
	UpToDate int             `json:"up_to_date"`
	Skipped  int             `json:"skipped"`
	Failed   int             `json:"failed"`
}

type upgradeOptions struct {
	relaunch bool
	waitSec  int
}

func newUpgrade(jsonOut *bool) *cobra.Command {
	var (
		opts upgradeOptions
		all  bool
	)
	cmd := &cobra.Command{
		Use:   "upgrade <app> | --all",
		Short: "Download, verify and install the newest version of an app",
		Long: `Upgrade checks an app for updates, downloads the newest version, runs the
verification chain and, only if every check passes, hands the verified
bundle to farrier-helper: the helper waits for the running app to quit,
moves the old bundle to a backup, moves the new one into place, relaunches
it and rolls back if the swap fails. Only the latest backup per app is
kept. With --all every app that has an update source is upgraded one after
another; a failure on one app does not stop the others.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if all {
				if len(args) != 0 {
					return errors.New("--all takes no app argument")
				}
				return nil
			}
			if len(args) != 1 {
				return errors.New("give one app (see `farrier list`) or --all")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			w := cmd.OutOrStdout()
			if opts.waitSec < 0 {
				return fmt.Errorf("--wait must not be negative")
			}
			st, err := store.Open(config.DBPath())
			if err != nil {
				return err
			}
			defer st.Close()
			apps, err := st.Apps()
			if err != nil {
				return err
			}
			if len(apps) == 0 {
				return fmt.Errorf("no apps scanned yet: run `farrier list` first")
			}

			if !all {
				app, err := findApp(apps, args[0])
				if err != nil {
					return err
				}
				out, uerr := upgradeApp(ctx, st, app, opts, w, *jsonOut)
				if *jsonOut {
					if werr := writeJSON(w, out); werr != nil {
						return werr
					}
				}
				return uerr
			}

			// --all: every app with a source, one after another.
			summary := upgradeAllOutput{Results: []upgradeOutput{}}
			for _, app := range apps {
				if !check.HasSource(app, nil) {
					continue
				}
				out, uerr := upgradeApp(ctx, st, app, opts, w, *jsonOut)
				summary.Results = append(summary.Results, out)
				switch {
				case uerr == nil && out.UpToDate:
					summary.UpToDate++
				case uerr == nil:
					summary.Upgraded++
				case errors.Is(uerr, errSkipped):
					summary.Skipped++
				default:
					summary.Failed++
				}
			}
			if *jsonOut {
				return writeJSON(w, summary)
			}
			fmt.Fprintf(w, "\nupgrade all: %d upgraded, %d up to date, %d skipped, %d failed\n",
				summary.Upgraded, summary.UpToDate, summary.Skipped, summary.Failed)
			if summary.Failed > 0 {
				return fmt.Errorf("%d upgrade(s) failed", summary.Failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.relaunch, "relaunch", true, "reopen the app after upgrading")
	cmd.Flags().IntVar(&opts.waitSec, "wait", 30, "seconds to wait for a running app to quit before giving up")
	cmd.Flags().BoolVar(&all, "all", false, "upgrade every app that has an update, one after another")
	return cmd
}

// upgradeApp checks, verifies, installs and records one app. Text progress
// is written to w unless jsonOut is set; the returned output is what
// `--json` prints.
func upgradeApp(ctx context.Context, st *store.Store, app model.InstalledApp, opts upgradeOptions, w io.Writer, jsonOut bool) (upgradeOutput, error) {
	out := upgradeOutput{BundleID: app.BundleID, Name: app.Name}
	if !check.HasSource(app, nil) {
		err := fmt.Errorf("%s has no update source: no Sparkle feed and no built-in recipe", app.Name)
		out.Error = err.Error()
		return out, err
	}
	ghOpts := source.GitHubOptions{CacheDir: filepath.Join(config.CacheDir(), "github")}
	res := check.Run(ctx, []model.InstalledApp{app}, check.Options{OSVersion: host.OSVersion(), GitHub: ghOpts})[0]

	switch res.Status {
	case check.StatusError:
		out.Error = res.Error
		if !jsonOut {
			fmt.Fprintf(w, "✗ %s: check failed: %s\n", app.Name, res.Error)
		}
		return out, fmt.Errorf("check %s: %s", app.Name, res.Error)
	case check.StatusUpToDate:
		out.UpToDate = true
		if !jsonOut {
			fmt.Fprintf(w, "%s %s is up to date\n", app.Name, displayVersion(app))
		}
		return out, nil
	case check.StatusSkipped:
		err := fmt.Errorf("%s %s is skipped (run `farrier skip %s --clear` to allow upgrading): %w", app.Name, res.Latest, app.Name, errSkipped)
		out.To = res.Latest
		out.Error = err.Error()
		if !jsonOut {
			fmt.Fprintf(w, "%s %s is skipped (run `farrier skip %s --clear` to allow upgrading)\n", app.Name, res.Latest, app.Name)
		}
		return out, err
	}

	cand := *res.Candidate
	from, to := displayVersion(app), candidateVersion(cand)
	out.From, out.To = from, to
	// Fail before downloading anything when there is no helper to run.
	helper, err := install.FindHelper()
	if err != nil {
		out.Error = err.Error()
		return out, err
	}
	if !jsonOut {
		fmt.Fprintf(w, "%s %s → %s\n", app.Name, from, to)
		fmt.Fprintf(w, "  downloading %s\n", cand.DownloadURL)
	}
	prepared, perr := update.Prepare(ctx, app, cand, update.Options{OSVersion: host.OSVersion()})
	if perr != nil {
		msg := perr.Error()
		var report *verify.Report
		if prepared != nil {
			report = prepared.Report
		}
		if report != nil && !report.OK {
			msg = "verification failed: " + failedChecks(report)
		}
		out.Checks = report
		out.Error = msg
		if !jsonOut {
			if report != nil && !report.OK {
				printPrepared(w, prepared)
			}
			fmt.Fprintf(w, "\nnot installed: %s\n", msg)
		}
		return out, fmt.Errorf("%s", msg)
	}
	out.Checks = prepared.Report
	if !jsonOut {
		fmt.Fprintf(w, "  verified: %d checks passed\n", len(prepared.Report.Checks))
	}

	pid := install.RunningPID(app.Path)
	if !jsonOut {
		if pid > 0 {
			fmt.Fprintf(w, "  %s is running (pid %d); waiting up to %ds for it to quit\n", app.Name, pid, opts.waitSec)
		}
		fmt.Fprintln(w, "  installing…")
	}
	outcome, ierr := install.Run(ctx, install.Request{
		BundleID:         app.BundleID,
		TargetPath:       app.Path,
		StagedPath:       prepared.StagedPath,
		InstalledVersion: from,
		WaitPID:          pid,
		WaitTimeout:      time.Duration(opts.waitSec) * time.Second,
		Relaunch:         opts.relaunch,
		HelperPath:       helper,
	})

	now := time.Now()
	status, errMsg := model.JobFailed, ""
	var jobRes *model.JobResult
	if outcome != nil && outcome.Result.Status != "" {
		jobRes = &outcome.Result
		status, errMsg = jobRes.Status, jobRes.Error
		if ierr != nil {
			errMsg = strings.Trim(errMsg+"; "+ierr.Error(), "; ")
		}
	} else if ierr != nil {
		errMsg = ierr.Error()
	}
	_ = st.SaveHistory(app.BundleID, from, to, status, errMsg, now)
	ok := jobRes != nil && jobRes.Status == model.JobOK
	if ok {
		// Refresh the stored row for this app and drop the staging copy.
		if updated, found := scan.InspectBundle(app.Path); found {
			_ = st.UpsertApp(updated, now)
		}
		_ = st.ClearLatest(app.BundleID)
		_ = os.RemoveAll(filepath.Dir(prepared.StagedPath))
		_ = os.Remove(filepath.Dir(filepath.Dir(prepared.StagedPath)))
	}
	out.Job = jobRes

	if !ok {
		out.Error = errMsg
		if jsonOut {
			return out, fmt.Errorf("%s", errMsg)
		}
		switch {
		case jobRes != nil && jobRes.Status == model.JobRolledBack:
			fmt.Fprintf(w, "\n✗ install failed, previous version restored: %s\n", errMsg)
		case jobRes != nil && jobRes.Status == model.JobTimeout:
			fmt.Fprintf(w, "\n✗ %s\n", errMsg)
		default:
			fmt.Fprintf(w, "\n✗ install failed: %s\n", errMsg)
		}
		return out, fmt.Errorf("upgrade %s: %s", app.Name, errMsg)
	}

	if !jsonOut {
		fmt.Fprintf(w, "\n✓ upgraded %s: %s → %s\n", app.Name, from, to)
		if jobRes.BackupPath != "" {
			fmt.Fprintf(w, "  previous version kept at %s\n", jobRes.BackupPath)
		}
		if jobRes.Relaunched {
			fmt.Fprintf(w, "  %s relaunched\n", app.Name)
		}
		if jobRes.Warning != "" {
			fmt.Fprintf(w, "  note: %s\n", jobRes.Warning)
		}
	}
	return out, nil
}

// failedChecks summarises the failing checks of a verification report.
func failedChecks(r *verify.Report) string {
	var parts []string
	for _, c := range r.Checks {
		if c.Status == verify.StatusFail {
			parts = append(parts, c.Name+": "+c.Detail)
		}
	}
	if len(parts) == 0 {
		return "unknown failure"
	}
	return strings.Join(parts, "; ")
}
