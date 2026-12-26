// SPDX-License-Identifier: GPL-3.0-or-later

// Command farrier is the command-line face of Farrier: it scans the apps
// installed on this machine, checks them for updates, verifies what it
// downloads and installs it.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// version is stamped at build time: -ldflags "-X main.version=0.1.0".
var version = "0.1.0-dev"

func main() {
	if err := newRoot().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "farrier:", err)
		os.Exit(1)
	}
}

func newRoot() *cobra.Command {
	source.UserAgent = "Farrier/" + version + " (+https://github.com/gexiaosen/Farrier)"
	download.UserAgent = source.UserAgent
	var jsonOut bool
	root := &cobra.Command{
		Use:   "farrier",
		Short: "Keep the apps installed on this machine up to date.",
		Long: `Farrier scans the applications installed on this machine, asks each
app's own update feed whether there is a newer version, verifies the
download's signature and swaps it in.`,
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&jsonOut, "json", false, "print JSON instead of a table")
	root.AddCommand(newList(&jsonOut), newCheck(&jsonOut), newVerify(&jsonOut), newUpgrade(&jsonOut),
		newSkip(&jsonOut), newInfo(&jsonOut), newDoctor(&jsonOut))
	return root
}

// listOutput is the shape of `farrier list --json`.
type listOutput struct {
	Apps []model.InstalledApp `json:"apps"`
}

func newList(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Scan installed apps and list them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			apps, err := scan.Scan()
			if err != nil {
				return err
			}
			st, err := store.Open(config.DBPath())
			if err != nil {
				return err
			}
			defer st.Close()
			if err := st.SyncApps(apps, time.Now()); err != nil {
				return err
			}
			apps, err = st.Apps()
			if err != nil {
				return err
			}
			if *jsonOut {
				return writeJSON(cmd.OutOrStdout(), listOutput{Apps: apps})
			}
			printList(cmd.OutOrStdout(), apps)
			return nil
		},
	}
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func printList(w io.Writer, apps []model.InstalledApp) {
	list, _ := recipes.All()
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVERSION\tSOURCE\tBUNDLE ID")
	for _, a := range apps {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Name, displayVersion(a), sourceLabel(a, list), a.BundleID)
	}
	tw.Flush()
	fmt.Fprintf(w, "\n%d apps\n", len(apps))
}

func displayVersion(a model.InstalledApp) string {
	if a.ShortVersion != "" {
		return a.ShortVersion
	}
	if a.BuildVersion != "" {
		return "(" + a.BuildVersion + ")"
	}
	return "—"
}

func sourceLabel(a model.InstalledApp, list []recipes.Recipe) string {
	if a.SparkleFeed != "" {
		return string(model.SourceSparkle)
	}
	if _, ok := recipes.Find(list, a.BundleID); ok {
		return string(model.SourceGitHub)
	}
	return "—"
}
