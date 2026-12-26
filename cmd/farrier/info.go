// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/changelog"
	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// infoOutput is the shape of `farrier info --json`.
type infoOutput struct {
	App      model.InstalledApp    `json:"app"`
	Sources  []check.SourceInfo    `json:"sources,omitempty"`
	Override *model.SourceOverride `json:"override,omitempty"`
	Recipe   *recipes.Recipe       `json:"recipe,omitempty"`
	State    store.AppState        `json:"state"`
	History  []store.HistoryEntry  `json:"history"`
}

func newInfo(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "info <app>",
		Short: "Show everything Farrier knows about one app",
		Long: `Info prints the scanned facts about an app (version, signature, update
source), the last recorded check result and skip, and the install history.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			w := cmd.OutOrStdout()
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
			state, err := st.State(app.BundleID)
			if err != nil {
				return err
			}
			history, err := st.History(app.BundleID, 10)
			if err != nil {
				return err
			}
			list, _ := recipes.All()
			overrides, err := st.Overrides()
			if err != nil {
				return err
			}
			var rc *recipes.Recipe
			if r, ok := recipes.Find(list, app.BundleID); ok {
				rc = &r
			}
			sources := check.Describe(app, list, overrides)
			var ov *model.SourceOverride
			for i := range overrides {
				if overrides[i].BundleID == app.BundleID {
					ov = &overrides[i]
					break
				}
			}
			if *jsonOut {
				return writeJSON(w, infoOutput{App: app, Sources: sources, Override: ov, Recipe: rc, State: state, History: history})
			}
			printInfo(w, app, rc, sources, state, history)
			return nil
		},
	}
}

func printInfo(w io.Writer, a model.InstalledApp, r *recipes.Recipe, sources []check.SourceInfo, s store.AppState, history []store.HistoryEntry) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "name\t%s\n", a.Name)
	fmt.Fprintf(tw, "bundle id\t%s\n", a.BundleID)
	fmt.Fprintf(tw, "path\t%s\n", a.Path)
	fmt.Fprintf(tw, "version\t%s\n", displayVersion(a))
	if a.BuildVersion != "" && a.BuildVersion != a.ShortVersion {
		fmt.Fprintf(tw, "build\t%s\n", a.BuildVersion)
	}
	if a.TeamID != "" {
		fmt.Fprintf(tw, "team id\t%s\n", a.TeamID)
	}
	if a.SigningID != "" {
		fmt.Fprintf(tw, "signing id\t%s\n", a.SigningID)
	}
	if a.MinOS != "" {
		fmt.Fprintf(tw, "min os\t%s\n", a.MinOS)
	}
	if a.ManagedBy != "" {
		fmt.Fprintf(tw, "managed by\t%s\n", a.ManagedBy)
	}
	if len(sources) == 0 {
		if a.ManagedBy == "" {
			fmt.Fprintln(tw, "source\tnone (or Homebrew Cask only, checked during `farrier check`)")
		}
	} else {
		for i, src := range sources {
			label := "source"
			if i > 0 {
				label = "fallback"
			}
			fmt.Fprintf(tw, "%s\t%s\n", label, src.Kind.Label())
			if src.Detail != "" {
				if src.Kind == model.SourceSparkle {
					fmt.Fprintf(tw, "feed\t%s\n", src.Detail)
				} else if i == 0 {
					fmt.Fprintln(tw, "detail\t"+src.Detail)
				}
			}
		}
	}
	if a.SparkleFeed != "" && a.SparklePubKey != "" {
		fmt.Fprintln(tw, "ed25519 key\tyes")
	} else if a.SparkleFeed != "" {
		fmt.Fprintln(tw, "ed25519 key\tno")
	}
	if r != nil {
		fmt.Fprintf(tw, "recipe\t%s\n", r.ID)
	}
	if s.LatestVersion != "" {
		fmt.Fprintf(tw, "pending update\t%s\n", s.LatestVersion)
		if s.LatestURL != "" {
			fmt.Fprintf(tw, "download\t%s\n", s.LatestURL)
		}
	} else {
		fmt.Fprintln(tw, "pending update\tnone")
	}
	if s.SkippedVersion != "" {
		fmt.Fprintf(tw, "skipped\t%s\n", s.SkippedVersion)
	}
	if s.LastCheckedAt > 0 {
		fmt.Fprintf(tw, "last checked\t%s\n", time.Unix(s.LastCheckedAt, 0).Format("2006-01-02 15:04"))
	}
	tw.Flush()

	if notes := strings.TrimSpace(s.LatestNotes); notes != "" {
		// HTML release notes are converted to Markdown so the terminal does
		// not print raw <p>/<ul>/<style> markup; Markdown stays as written.
		if kind, body := changelog.Prepare(notes); kind == changelog.KindHTML || kind == changelog.KindMarkdown {
			notes = body
		}
		if runes := []rune(notes); len(runes) > 800 {
			notes = string(runes[:797]) + "..."
		}
		fmt.Fprintf(w, "\nrelease notes:\n%s\n", notes)
	}
	if len(history) == 0 {
		fmt.Fprintln(w, "\nno install history")
		return
	}
	fmt.Fprintln(w, "\ninstall history:")
	htw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(htw, "WHEN\tFROM\tTO\tSTATUS\tERROR")
	for _, h := range history {
		er := h.Error
		if runes := []rune(er); len(runes) > 60 {
			er = string(runes[:57]) + "..."
		}
		fmt.Fprintf(htw, "%s\t%s\t%s\t%s\t%s\n", time.Unix(h.At, 0).Format("2006-01-02 15:04"), h.From, h.To, h.Status, er)
	}
	htw.Flush()
}
