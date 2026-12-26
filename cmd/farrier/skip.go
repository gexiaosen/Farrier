// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/store"
)

// skipOutput is the shape of `farrier skip --json`.
type skipOutput struct {
	BundleID string `json:"bundle_id"`
	Skipped  string `json:"skipped_version"`
}

func newSkip(jsonOut *bool) *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "skip <app>",
		Short: "Skip the pending update of an app until a newer version appears",
		Long: `Skip remembers that you do not want to install the update currently
offered for an app: farrier check then reports it as skipped instead of
update available, and farrier upgrade refuses it. A newer version is
offered again. --clear removes the skip.`,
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
			version := ""
			if !clear {
				state, err := st.State(app.BundleID)
				if err != nil {
					return err
				}
				if state.LatestVersion == "" {
					return fmt.Errorf("no pending update recorded for %s: run `farrier check` first", app.Name)
				}
				version = state.LatestVersion
			}
			if err := st.SetSkipped(app.BundleID, version); err != nil {
				return err
			}
			if *jsonOut {
				return writeJSON(w, skipOutput{BundleID: app.BundleID, Skipped: version})
			}
			if version == "" {
				fmt.Fprintf(w, "%s: skip cleared\n", app.Name)
			} else {
				fmt.Fprintf(w, "%s: skipping %s (a newer version will be offered again)\n", app.Name, version)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "stop skipping and offer the pending update again")
	return cmd
}
