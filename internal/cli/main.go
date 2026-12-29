// SPDX-License-Identifier: GPL-3.0-or-later

// Command farrier is the command-line face of Farrier: it scans the apps
// installed on this machine, checks them for updates, verifies what it
// downloads and installs it.
package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// version is stamped at build time:
// -ldflags "-X github.com/gexiaosen/farrier/internal/cli.version=0.0.2".
var version = "0.0.2-dev"

// SetVersion overrides the version reported by --version and the user agent.
// The desktop app passes MyGo's packaged version before dispatching CLI
// arguments, so both faces of the binary report the same version.
func SetVersion(v string) {
	if v = strings.TrimSpace(v); v != "" {
		version = v
	}
}

// Main runs the CLI with args and returns the process exit code. It never
// initializes a GUI toolkit, so it works over SSH and in other headless
// environments.
func Main(args []string) int {
	root := newRoot()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "farrier:", err)
		return 1
	}
	return 0
}

// IsInvocation reports whether args ask for a CLI subcommand rather than a
// desktop launch. Finder and desktop launchers may append platform flags
// such as -psn_0_12345; those are ignored so the GUI still opens.
func IsInvocation(args []string) bool {
	for _, a := range args {
		if a == "" {
			continue
		}
		if strings.HasPrefix(a, "-psn_") || strings.HasPrefix(a, "-NS") || strings.HasPrefix(a, "-Apple") {
			continue
		}
		if a == "--json" {
			continue
		}
		if a == "--help" || a == "-h" || a == "--version" {
			return true
		}
		if strings.HasPrefix(a, "-") {
			return false
		}
		switch a {
		case "list", "check", "verify", "upgrade", "skip", "info", "doctor", "source", "help", "completion":
			return true
		}
		return false
	}
	return false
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
		newSkip(&jsonOut), newInfo(&jsonOut), newDoctor(&jsonOut), newSource(&jsonOut))
	return root
}

func nowFunc() time.Time { return time.Now() }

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
			states := make(map[string]store.AppState, len(apps))
			for _, a := range apps {
				if stt, serr := st.State(a.BundleID); serr == nil {
					states[a.BundleID] = stt
				}
			}
			printList(cmd.OutOrStdout(), apps, states)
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

func printList(w io.Writer, apps []model.InstalledApp, states map[string]store.AppState) {
	list, _ := recipes.All()
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tVERSION\tSOURCE\tBUNDLE ID")
	for _, a := range apps {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Name, displayVersion(a), sourceLabel(a, list, states[a.BundleID]), a.BundleID)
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

func sourceLabel(a model.InstalledApp, list []recipes.Recipe, state store.AppState) string {
	if a.ManagedBy != "" {
		return "managed: " + a.ManagedBy
	}
	if state.Source != "" {
		kind := model.SourceKind(state.Source)
		if kind == model.SourceRecipe {
			kind = model.SourceElectron
		}
		return kind.Label()
	}
	if desc := check.Describe(a, list, nil); len(desc) > 0 {
		return desc[0].Kind.Label()
	}
	return "—"
}
