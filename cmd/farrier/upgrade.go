// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/verify"
)

// upgradeOutput is the shape of `farrier upgrade --json` for one app.
type upgradeOutput struct {
	BundleID   string           `json:"bundle_id"`
	Name       string           `json:"name,omitempty"`
	UpToDate   bool             `json:"up_to_date,omitempty"`
	From       string           `json:"from,omitempty"`
	To         string           `json:"to,omitempty"`
	Checks     *verify.Report   `json:"checks,omitempty"`
	Job        *model.JobResult `json:"job,omitempty"`
	HandoffURL string           `json:"handoff_url,omitempty"`
	Error      string           `json:"error,omitempty"`
}

// upgradeAllOutput is the shape of `farrier upgrade --all --json`.
type upgradeAllOutput struct {
	Results  []upgradeOutput `json:"results"`
	Upgraded int             `json:"upgraded"`
	UpToDate int             `json:"up_to_date"`
	Skipped  int             `json:"skipped"`
	Handoff  int             `json:"handoff,omitempty"`
	Failed   int             `json:"failed"`
}

type upgradeOptions struct {
	relaunch                bool
	waitSec                 int
	allowUnverifiedIdentity bool
	keepBackup              bool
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
			eng, err := engine.Open()
			if err != nil {
				return err
			}
			defer eng.Close()
			apps, err := eng.Apps()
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
				out, uerr := upgradeApp(ctx, eng, app, opts, w, *jsonOut)
				if *jsonOut {
					if werr := writeJSON(w, out); werr != nil {
						return werr
					}
				}
				if errors.Is(uerr, engine.ErrHandoff) {
					return nil
				}
				return uerr
			}

			// --all: every app with a source, one after another.
			summary := upgradeAllOutput{Results: []upgradeOutput{}}
			for _, app := range apps {
				if app.ManagedBy != "" {
					continue
				}
				out, uerr := upgradeApp(ctx, eng, app, opts, w, *jsonOut)
				summary.Results = append(summary.Results, out)
				switch {
				case errors.Is(uerr, engine.ErrHandoff):
					summary.Handoff++
				case uerr == nil && out.UpToDate:
					summary.UpToDate++
				case uerr == nil:
					summary.Upgraded++
				case errors.Is(uerr, engine.ErrSkipped):
					summary.Skipped++
				default:
					summary.Failed++
				}
			}
			if *jsonOut {
				return writeJSON(w, summary)
			}
			fmt.Fprintf(w, "\nupgrade all: %d upgraded, %d up to date, %d skipped, %d handoff, %d failed\n",
				summary.Upgraded, summary.UpToDate, summary.Skipped, summary.Handoff, summary.Failed)
			if summary.Failed > 0 {
				return fmt.Errorf("%d upgrade(s) failed", summary.Failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&opts.relaunch, "relaunch", true, "reopen the app after upgrading")
	cmd.Flags().IntVar(&opts.waitSec, "wait", 30, "seconds to wait for a running app to quit before giving up")
	cmd.Flags().BoolVar(&opts.allowUnverifiedIdentity, "allow-unverified-identity", false, "install an ad-hoc app whose update has no verifiable source signature after confirming the risk")
	cmd.Flags().BoolVar(&opts.keepBackup, "keep-backup", false, "keep the previous version backup after a successful upgrade (default removes it)")
	cmd.Flags().BoolVar(&all, "all", false, "upgrade every app that has an update, one after another")
	return cmd
}

// upgradeApp runs one upgrade through the engine, printing progress to w
// unless jsonOut is set, and returns what `--json` prints.
func upgradeApp(ctx context.Context, eng *engine.Engine, app model.InstalledApp, opts upgradeOptions, w io.Writer, jsonOut bool) (upgradeOutput, error) {
	out := upgradeOutput{BundleID: app.BundleID, Name: app.Name}
	uopts := engine.UpgradeOptions{
		Relaunch:                opts.relaunch,
		Wait:                    time.Duration(opts.waitSec) * time.Second,
		AllowUnverifiedIdentity: opts.allowUnverifiedIdentity,
		KeepBackups:             opts.keepBackup,
	}
	if !jsonOut {
		uopts.Progress = upgradePrinter(w, app, opts.waitSec)
	}
	res, err := eng.Upgrade(ctx, app, uopts)
	out.UpToDate = res.UpToDate
	out.From = res.From
	out.To = res.To
	out.Checks = res.Checks
	out.Job = res.Job
	out.HandoffURL = res.HandoffURL
	out.Error = res.Error
	return out, err
}

// upgradePrinter returns the progress callback that writes the text lines
// of one upgrade.
func upgradePrinter(w io.Writer, app model.InstalledApp, waitSec int) func(engine.Progress) {
	announced := false // the "X from → to / downloading" lines are printed once
	return func(p engine.Progress) {
		switch p.Stage {
		case engine.StageUpToDate:
			fmt.Fprintf(w, "%s %s is up to date\n", app.Name, displayVersion(app))
		case engine.StageSkipped:
			fmt.Fprintf(w, "%s %s is skipped (run `farrier skip %s --clear` to allow upgrading)\n", app.Name, p.To, app.Name)
		case engine.StageHandoff:
			fmt.Fprintf(w, "%s\n", p.Error)
		case engine.StageDownload:
			if !announced {
				announced = true
				fmt.Fprintf(w, "%s %s → %s\n", app.Name, p.From, p.To)
				fmt.Fprintf(w, "  downloading %s\n", p.Message)
			}
		case engine.StageVerified:
			fmt.Fprintf(w, "  verified: %d checks passed\n", len(p.Prepared.Report.Checks))
		case engine.StageInstalling:
			if p.PID > 0 {
				fmt.Fprintf(w, "  %s is running (pid %d); waiting up to %ds for it to quit\n", app.Name, p.PID, waitSec)
			}
			fmt.Fprintln(w, "  installing…")
		case engine.StageCheckFailed:
			fmt.Fprintf(w, "✗ %s: check failed: %s\n", app.Name, p.Error)
		case engine.StagePrepareFailed:
			if p.Prepared != nil && p.Prepared.Report != nil && !p.Prepared.Report.OK {
				printPrepared(w, p.Prepared)
			}
			fmt.Fprintf(w, "\nnot installed: %s\n", p.Error)
		case engine.StageInstallFailed:
			switch {
			case p.Job != nil && p.Job.Status == model.JobRolledBack:
				fmt.Fprintf(w, "\n✗ install failed, previous version restored: %s\n", p.Error)
			case p.Job != nil && p.Job.Status == model.JobTimeout:
				fmt.Fprintf(w, "\n✗ %s\n", p.Error)
			default:
				fmt.Fprintf(w, "\n✗ install failed: %s\n", p.Error)
			}
		case engine.StageDone:
			fmt.Fprintf(w, "\n✓ upgraded %s: %s → %s\n", app.Name, p.From, p.To)
			if p.Job != nil && p.Job.BackupPath != "" {
				fmt.Fprintf(w, "  previous version kept at %s\n", p.Job.BackupPath)
			}
			if p.Job != nil && p.Job.Relaunched {
				fmt.Fprintf(w, "  %s relaunched\n", app.Name)
			}
			if p.Job != nil && p.Job.Warning != "" {
				fmt.Fprintf(w, "  note: %s\n", p.Job.Warning)
			}
		}
	}
}
