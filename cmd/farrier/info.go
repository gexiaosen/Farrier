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
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// infoOutput is the shape of `farrier info --json`.
type infoOutput struct {
	App     model.InstalledApp   `json:"app"`
	Recipe  *recipes.Recipe      `json:"recipe,omitempty"`
	State   store.AppState       `json:"state"`
	History []store.HistoryEntry `json:"history"`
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
			var rc *recipes.Recipe
			if app.SparkleFeed == "" {
				if list, err := recipes.All(); err == nil {
					if r, ok := recipes.Find(list, app.BundleID); ok {
						rc = &r
					}
				}
			}
			if *jsonOut {
				return writeJSON(w, infoOutput{App: app, Recipe: rc, State: state, History: history})
			}
			printInfo(w, app, rc, state, history)
			return nil
		},
	}
}

func printInfo(w io.Writer, a model.InstalledApp, r *recipes.Recipe, s store.AppState, history []store.HistoryEntry) {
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
	switch {
	case a.SparkleFeed != "":
		fmt.Fprintln(tw, "source\tsparkle")
		fmt.Fprintf(tw, "feed\t%s\n", a.SparkleFeed)
		if a.SparklePubKey != "" {
			fmt.Fprintln(tw, "ed25519 key\tyes")
		} else {
			fmt.Fprintln(tw, "ed25519 key\tno")
		}
	case r != nil:
		fmt.Fprintf(tw, "source\tgithub (recipe %s)\n", r.ID)
		fmt.Fprintf(tw, "repo\t%s\n", r.Repo)
		fmt.Fprintf(tw, "asset pattern\t%s\n", r.AssetPattern())
	default:
		fmt.Fprintln(tw, "source\tnone (no Sparkle feed, no recipe)")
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
