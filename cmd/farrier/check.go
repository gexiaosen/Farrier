// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/store"
)

// checkOutput is the shape of `farrier check --json`.
type checkOutput struct {
	Checked int            `json:"checked"`
	Updates int            `json:"updates"`
	Errors  int            `json:"errors"`
	Results []check.Result `json:"results"`
}

func newCheck(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Ask each app's update feed whether a newer version exists",
		Long: `Check asks the Sparkle feed of every app that has one whether a newer
version is available for this system. Results are saved so list and the
app know about them.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()

			st, err := store.Open(config.DBPath())
			if err != nil {
				return err
			}
			defer st.Close()

			apps, err := st.Apps()
			if err != nil {
				return err
			}
			if len(apps) == 0 { // first run: scan before checking
				scanned, err := scan.Scan()
				if err != nil {
					return err
				}
				if err := st.SyncApps(scanned, time.Now()); err != nil {
					return err
				}
				if apps, err = st.Apps(); err != nil {
					return err
				}
			}

			results := check.Run(ctx, apps, check.Options{OSVersion: host.OSVersion()})
			now := time.Now()
			out := checkOutput{Checked: len(results), Results: results}
			for i := range results {
				r := &results[i]
				var ver, url, notes string
				var src model.SourceKind
				switch r.Status {
				case check.StatusUpdateAvailable:
					out.Updates++
					ver, url, notes, src = r.Latest, r.Candidate.DownloadURL, r.Candidate.ReleaseNotes, r.Candidate.Source
				case check.StatusError:
					out.Errors++
				}
				if err := st.SaveCheck(r.App.BundleID, ver, url, notes, src, now); err != nil {
					return err
				}
			}

			w := cmd.OutOrStdout()
			if *jsonOut {
				return writeJSON(w, out)
			}
			printCheck(w, out)
			return nil
		},
	}
}

func printCheck(w io.Writer, out checkOutput) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tINSTALLED\tLATEST\tSTATUS")
	for _, r := range out.Results {
		status := "up to date"
		switch r.Status {
		case check.StatusUpdateAvailable:
			status = "update available"
		case check.StatusError:
			status = "error: " + r.Error
			if runes := []rune(status); len(runes) > 72 {
				status = string(runes[:69]) + "..."
			}
		}
		latest := r.Latest
		if latest == "" {
			latest = "—"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.App.Name, displayVersion(r.App), latest, status)
	}
	tw.Flush()
	fmt.Fprintf(w, "\n%d checked: %d update(s) available, %d error(s)\n", out.Checked, out.Updates, out.Errors)
}
