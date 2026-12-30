// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/download"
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
	Canceled int             `json:"canceled,omitempty"`
	Failed   int             `json:"failed"`
}

type upgradeOptions struct {
	relaunch                bool
	waitSec                 int
	allowUnverifiedIdentity bool
	keepBackup              bool
	jobs                    int // --all: apps downloading at the same time; 0 = settings
	connections             int // --all: total threads shared by all downloads; 0 = settings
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
kept. With --all every app that has an update source is upgraded through one
queue: up to --jobs apps download at the same time, sharing --connections
download threads in total across all of them (1 turns chunked downloads off;
downloads resume from where a paused or failed one stopped), verification
runs one app at a time and installs run strictly one after another in list
order; a failure on one app does not stop the others.`,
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
			if opts.jobs < 0 || opts.jobs > engine.MaxQueueDownloads {
				return fmt.Errorf("--jobs must be between 1 and %d", engine.MaxQueueDownloads)
			}
			if opts.connections < 0 || opts.connections > download.MaxConnections {
				return fmt.Errorf("--connections must be between 1 and %d", download.MaxConnections)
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

			// --all: every app with a source, through the upgrade queue.
			summary, aerr := runUpgradeAll(ctx, eng, apps, opts, w, *jsonOut)
			if *jsonOut {
				if werr := writeJSON(w, summary); werr != nil {
					return werr
				}
			}
			return aerr
		},
	}
	cmd.Flags().BoolVar(&opts.relaunch, "relaunch", true, "reopen the app after upgrading")
	cmd.Flags().IntVar(&opts.waitSec, "wait", 30, "seconds to wait for a running app to quit before giving up")
	cmd.Flags().BoolVar(&opts.allowUnverifiedIdentity, "allow-unverified-identity", false, "install an ad-hoc app whose update has no verifiable source signature after confirming the risk")
	cmd.Flags().BoolVar(&opts.keepBackup, "keep-backup", false, "keep the previous version backup after a successful upgrade (default removes it)")
	cmd.Flags().BoolVar(&all, "all", false, "upgrade every app that has an update, through the download and install queue")
	cmd.Flags().IntVar(&opts.jobs, "jobs", 0, "with --all: how many apps download at the same time (default: the download concurrency setting)")
	cmd.Flags().IntVar(&opts.connections, "connections", 0, "with --all: total download threads shared by all downloads, 1 turns chunked downloads off (default: the download thread setting)")
	return cmd
}

// runUpgradeAll upgrades every app with an update source through one engine
// queue: up to --jobs downloads at a time, verification one at a time and
// installs strictly one after another in queue order. A failure on one app
// does not stop the others.
func runUpgradeAll(ctx context.Context, eng *engine.Engine, apps []model.InstalledApp, opts upgradeOptions, w io.Writer, jsonOut bool) (upgradeAllOutput, error) {
	summary := upgradeAllOutput{Results: []upgradeOutput{}}
	jobs, conns := opts.jobs, opts.connections
	if jobs == 0 || conns == 0 {
		st := eng.Settings()
		if jobs == 0 {
			jobs = st.ConcurrentDownloads()
		}
		if conns == 0 {
			conns = st.DownloadThreads()
		}
	}
	targets := make([]model.InstalledApp, 0, len(apps))
	for _, app := range apps {
		if app.ManagedBy == "" {
			targets = append(targets, app)
		}
	}

	var (
		mu          sync.Mutex
		declined    = map[string]bool{}
		q           engine.QueueHandle
		printTo     func(engine.QueueTask)
		wasDeclined = func(id string) bool {
			mu.Lock()
			defer mu.Unlock()
			return declined[id]
		}
	)
	if !jsonOut {
		printTo = queuePrinter(w, opts.waitSec, wasDeclined)
	}
	q = eng.NewQueue(engine.QueueOptions{
		Relaunch:    opts.relaunch,
		Wait:        time.Duration(opts.waitSec) * time.Second,
		KeepBackups: opts.keepBackup,
		Downloads:   jobs,
		Connections: conns,
		OnChange: func(t engine.QueueTask) {
			if t.State == engine.TaskWaitingConfirm {
				// The CLI cannot ask for confirmation: the flag is the yes.
				if opts.allowUnverifiedIdentity {
					q.Confirm(t.BundleID)
				} else {
					mu.Lock()
					declined[t.BundleID] = true
					mu.Unlock()
					q.Cancel(t.BundleID)
				}
			}
			if printTo != nil {
				printTo(t)
			}
		},
	})
	q.Enqueue(targets)
	q.Start()
	stop := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			q.CancelAll()
		case <-stop:
		}
	}()
	q.Wait()
	close(stop)

	for _, t := range q.Tasks() {
		declined := wasDeclined(t.BundleID)
		summary.Results = append(summary.Results, queueUpgradeOutput(t, declined))
		switch {
		case t.State == engine.TaskDone:
			summary.Upgraded++
		case t.State == engine.TaskUpToDate:
			summary.UpToDate++
		case t.State == engine.TaskSkipped:
			summary.Skipped++
		case t.State == engine.TaskHandoff:
			summary.Handoff++
		case t.State == engine.TaskCanceled && !declined:
			summary.Canceled++
		default:
			// Failed, or an ad-hoc refusal nobody confirmed.
			summary.Failed++
		}
	}
	if jsonOut {
		return summary, nil
	}
	fmt.Fprintf(w, "\nupgrade all: %d upgraded, %d up to date, %d skipped, %d handoff, %d failed",
		summary.Upgraded, summary.UpToDate, summary.Skipped, summary.Handoff, summary.Failed)
	if summary.Canceled > 0 {
		fmt.Fprintf(w, ", %d canceled", summary.Canceled)
	}
	fmt.Fprintln(w)
	if summary.Failed > 0 {
		return summary, fmt.Errorf("%d upgrade(s) failed", summary.Failed)
	}
	if err := ctx.Err(); err != nil {
		return summary, err
	}
	return summary, nil
}

// queueUpgradeOutput maps a finished queue task to the per-app shape
// `upgrade --json` prints. declined marks an ad-hoc refusal the CLI declined
// on the user's behalf (--allow-unverified-identity was not given).
func queueUpgradeOutput(t engine.QueueTask, declined bool) upgradeOutput {
	out := upgradeOutput{
		BundleID:   t.BundleID,
		Name:       t.Name,
		From:       t.From,
		To:         t.To,
		Checks:     t.Checks,
		Job:        t.Job,
		HandoffURL: t.HandoffURL,
		Error:      t.Error,
	}
	switch t.State {
	case engine.TaskUpToDate:
		out.UpToDate = true
	case engine.TaskCanceled:
		if !declined && out.Error == "" {
			out.Error = "canceled"
		}
	}
	return out
}

// queuePrinter returns the OnChange printer for `upgrade --all`. Concurrent
// downloads interleave, so lines carry the app name; repeated snapshots of a
// state already printed (progress ticks, install-line position changes) are
// skipped.
func queuePrinter(w io.Writer, waitSec int, declined func(string) bool) func(engine.QueueTask) {
	var mu sync.Mutex
	last := map[string]engine.TaskState{}
	return func(t engine.QueueTask) {
		mu.Lock()
		defer mu.Unlock()
		if last[t.BundleID] == t.State {
			return
		}
		last[t.BundleID] = t.State
		switch t.State {
		case engine.TaskUpToDate:
			fmt.Fprintf(w, "%s %s is up to date\n", t.Name, t.From)
		case engine.TaskSkipped:
			fmt.Fprintf(w, "%s %s is skipped (run `farrier skip %s --clear` to allow upgrading)\n", t.Name, t.To, t.Name)
		case engine.TaskHandoff:
			fmt.Fprintf(w, "%s\n", t.Error)
		case engine.TaskDownloading:
			fmt.Fprintf(w, "%s %s → %s\n", t.Name, t.From, t.To)
			fmt.Fprintf(w, "  downloading %s\n", t.Message)
		case engine.TaskPaused:
			fmt.Fprintf(w, "  %s: paused\n", t.Name)
		case engine.TaskWaitingConfirm:
			fmt.Fprintf(w, "  %s: identity cannot be verified; installing anyway (--allow-unverified-identity)\n", t.Name)
		case engine.TaskReady:
			if t.Checks != nil {
				fmt.Fprintf(w, "  %s: verified, %d checks passed\n", t.Name, len(t.Checks.Checks))
			}
		case engine.TaskInstalling:
			if t.PID > 0 {
				fmt.Fprintf(w, "  %s is running (pid %d); waiting up to %ds for it to quit\n", t.Name, t.PID, waitSec)
			}
			fmt.Fprintf(w, "  %s: installing…\n", t.Name)
		case engine.TaskDone:
			fmt.Fprintf(w, "\n✓ upgraded %s: %s → %s\n", t.Name, t.From, t.To)
			if t.Job != nil && t.Job.BackupPath != "" {
				fmt.Fprintf(w, "  previous version kept at %s\n", t.Job.BackupPath)
			}
			if t.Job != nil && t.Job.Relaunched {
				fmt.Fprintf(w, "  %s relaunched\n", t.Name)
			}
			if t.Job != nil && t.Job.Warning != "" {
				fmt.Fprintf(w, "  note: %s\n", t.Job.Warning)
			}
		case engine.TaskFailed:
			printQueueFailure(w, t)
		case engine.TaskCanceled:
			if declined(t.BundleID) {
				printQueueFailure(w, t)
			} else {
				fmt.Fprintf(w, "✗ %s: canceled\n", t.Name)
			}
		}
	}
}

// printQueueFailure writes why a queued task did not install, in the same
// wording the single-app upgrade uses.
func printQueueFailure(w io.Writer, t engine.QueueTask) {
	switch {
	case t.Job != nil && t.Job.Status == model.JobRolledBack:
		fmt.Fprintf(w, "\n✗ install failed, previous version restored: %s\n", t.Error)
	case t.Job != nil && t.Job.Status == model.JobTimeout:
		fmt.Fprintf(w, "\n✗ %s\n", t.Error)
	case t.Job != nil:
		fmt.Fprintf(w, "\n✗ install failed: %s\n", t.Error)
	case t.Checks != nil && !t.Checks.OK:
		fmt.Fprintf(w, "\n%s:\n", t.Name)
		printChecks(w, t.Checks)
		fmt.Fprintln(w, "\nverification FAILED")
		fmt.Fprintf(w, "\nnot installed: %s\n", t.Error)
	default:
		fmt.Fprintf(w, "✗ %s: %s\n", t.Name, t.Error)
	}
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
