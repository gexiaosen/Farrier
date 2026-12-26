// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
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
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// upgradeOutput is the shape of `farrier upgrade --json`.
type upgradeOutput struct {
	BundleID string           `json:"bundle_id"`
	UpToDate bool             `json:"up_to_date,omitempty"`
	From     string           `json:"from,omitempty"`
	To       string           `json:"to,omitempty"`
	Checks   *verify.Report   `json:"checks,omitempty"`
	Job      *model.JobResult `json:"job,omitempty"`
	Error    string           `json:"error,omitempty"`
}

func newUpgrade(jsonOut *bool) *cobra.Command {
	var (
		relaunch bool
		waitSec  int
	)
	cmd := &cobra.Command{
		Use:   "upgrade <app>",
		Short: "Download, verify and install the newest version of an app",
		Long: `Upgrade checks an app for updates, downloads the newest version, runs the
verification chain and, only if every check passes, hands the verified
bundle to farrier-helper: the helper waits for the running app to quit,
moves the old bundle to a backup, moves the new one into place, relaunches
it and rolls back if the swap fails. Only the latest backup per app is
kept.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			w := cmd.OutOrStdout()
			if waitSec < 0 {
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
			app, err := findApp(apps, args[0])
			if err != nil {
				return err
			}
			if app.SparkleFeed == "" {
				return fmt.Errorf("%s has no Sparkle update feed yet (GitHub sources arrive in M5)", app.Name)
			}

			res := check.Run(ctx, []model.InstalledApp{app}, check.Options{OSVersion: host.OSVersion()})[0]
			switch res.Status {
			case check.StatusError:
				return fmt.Errorf("check %s: %s", app.Name, res.Error)
			case check.StatusUpToDate:
				if *jsonOut {
					return writeJSON(w, upgradeOutput{BundleID: app.BundleID, UpToDate: true})
				}
				fmt.Fprintf(w, "%s %s is up to date\n", app.Name, displayVersion(app))
				return nil
			}

			cand := *res.Candidate
			from, to := displayVersion(app), candidateVersion(cand)
			// Fail before downloading anything when there is no helper to run.
			helper, err := install.FindHelper()
			if err != nil {
				return err
			}
			if !*jsonOut {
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
				if *jsonOut {
					_ = writeJSON(w, upgradeOutput{BundleID: app.BundleID, From: from, To: to, Checks: report, Error: msg})
					return fmt.Errorf("%s", msg)
				}
				if report != nil && !report.OK {
					printPrepared(w, prepared)
				}
				fmt.Fprintf(w, "\nnot installed: %s\n", msg)
				return fmt.Errorf("%s", msg)
			}
			if !*jsonOut {
				fmt.Fprintf(w, "  verified: %d checks passed\n", len(prepared.Report.Checks))
			}

			pid := install.RunningPID(app.Path)
			if !*jsonOut {
				if pid > 0 {
					fmt.Fprintf(w, "  %s is running (pid %d); waiting up to %ds for it to quit\n", app.Name, pid, waitSec)
				}
				fmt.Fprintln(w, "  installing…")
			}
			outcome, ierr := install.Run(ctx, install.Request{
				BundleID:         app.BundleID,
				TargetPath:       app.Path,
				StagedPath:       prepared.StagedPath,
				InstalledVersion: from,
				WaitPID:          pid,
				WaitTimeout:      time.Duration(waitSec) * time.Second,
				Relaunch:         relaunch,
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

			if *jsonOut {
				out := upgradeOutput{BundleID: app.BundleID, From: from, To: to, Checks: prepared.Report, Job: jobRes}
				if !ok {
					out.Error = errMsg
				}
				if werr := writeJSON(w, out); werr != nil {
					return werr
				}
				if !ok {
					return fmt.Errorf("%s", errMsg)
				}
				return nil
			}

			switch {
			case ok:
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
				return nil
			case jobRes != nil && jobRes.Status == model.JobRolledBack:
				fmt.Fprintf(w, "\n✗ install failed, previous version restored: %s\n", errMsg)
			case jobRes != nil && jobRes.Status == model.JobTimeout:
				fmt.Fprintf(w, "\n✗ %s\n", errMsg)
			default:
				fmt.Fprintf(w, "\n✗ install failed: %s\n", errMsg)
			}
			return fmt.Errorf("upgrade %s: %s", app.Name, errMsg)
		},
	}
	cmd.Flags().BoolVar(&relaunch, "relaunch", true, "reopen the app after upgrading")
	cmd.Flags().IntVar(&waitSec, "wait", 30, "seconds to wait for a running app to quit before giving up")
	return cmd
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
