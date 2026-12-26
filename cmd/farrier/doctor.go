// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/engine"
)

// doctorOutput is the shape of `farrier doctor --json`.
type doctorOutput struct {
	Checks []engine.DoctorCheck `json:"checks"`
}

func newDoctor(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the Farrier setup: helper, permissions, caches, sources",
		Long: `Doctor verifies that Farrier can do its job on this machine: data
directories are writable, the database opens, farrier-helper is where it is
expected, /Applications can be modified (App Management permission), and
which update sources the installed apps match. It never changes apps.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.OutOrStdout()
			checks := engine.Doctor()
			var fails int
			for _, c := range checks {
				if c.Status == engine.CheckFail {
					fails++
				}
			}
			if *jsonOut {
				if err := writeJSON(w, doctorOutput{Checks: checks}); err != nil {
					return err
				}
			} else {
				printDoctor(w, checks)
			}
			if fails > 0 {
				return fmt.Errorf("doctor found %d problem(s)", fails)
			}
			return nil
		},
	}
}

func printDoctor(w io.Writer, checks []engine.DoctorCheck) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, c := range checks {
		mark := "✓"
		switch c.Status {
		case engine.CheckWarn:
			mark = "!"
		case engine.CheckFail:
			mark = "✗"
		case engine.CheckSkip:
			mark = "-"
		}
		fmt.Fprintf(tw, "%s %s\t%s\n", mark, c.Name, c.Detail)
	}
	tw.Flush()
}
