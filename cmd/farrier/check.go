// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
)

// checkOutput is the shape of `farrier check --json`.
type checkOutput struct {
	Checked int            `json:"checked"`
	Updates int            `json:"updates"`
	Skipped int            `json:"skipped"`
	Errors  int            `json:"errors"`
	Results []check.Result `json:"results"`
}

func newCheck(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Ask each app's update feed whether a newer version exists",
		Long: `Check asks every app with an update source whether a newer version is
available for this system. Sources are tried by authority: a manual override,
the Mac App Store receipt, the app's Sparkle feed, a built-in recipe, update
metadata inside an Electron bundle, and finally the Homebrew Cask catalog.
Results are saved so list, info and upgrade know about them.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()

			eng, err := engine.Open()
			if err != nil {
				return err
			}
			defer eng.Close()

			results, err := eng.Check(ctx)
			if err != nil {
				return err
			}
			out := checkOutput{Checked: len(results), Results: results}
			for i := range results {
				switch results[i].Status {
				case check.StatusUpdateAvailable:
					out.Updates++
				case check.StatusSkipped:
					out.Skipped++
				case check.StatusError:
					out.Errors++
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
	fmt.Fprintln(tw, "NAME\tINSTALLED\tLATEST\tSOURCE\tSTATUS")
	for _, r := range out.Results {
		status := "up to date"
		switch r.Status {
		case check.StatusUpdateAvailable:
			status = "update available"
			if r.Source == model.SourceAppStore {
				status = "update in App Store"
			}
		case check.StatusSkipped:
			status = "skipped"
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
		src := r.Source.Label()
		if src == "" {
			src = "—"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.App.Name, displayVersion(r.App), latest, src, status)
	}
	tw.Flush()
	fmt.Fprintf(w, "\n%d checked: %d update(s) available, %d skipped, %d error(s)\n", out.Checked, out.Updates, out.Skipped, out.Errors)
}
