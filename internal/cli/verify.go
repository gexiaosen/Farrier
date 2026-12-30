// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/host"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/settings"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// verifyOutput is the shape of `farrier verify --json`.
type verifyOutput struct {
	BundleID string           `json:"bundle_id"`
	UpToDate bool             `json:"up_to_date"`
	Prepared *update.Prepared `json:"prepared,omitempty"`
	Error    string           `json:"error,omitempty"`
}

func newVerify(jsonOut *bool) *cobra.Command {
	return &cobra.Command{
		Use:   "verify <app>",
		Short: "Download an update, unpack it and verify it without installing",
		Long: `Verify checks an app for updates, downloads the newest one, unpacks it
into the cache and runs the verification chain: bundle id, version, minimum
system version, code signature, source signature and identity continuity.
Nothing is installed; the staged app stays in the cache for the upgrade
step (M4).`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
			if len(apps) == 0 {
				return fmt.Errorf("no apps scanned yet: run `farrier list` first")
			}
			app, err := findApp(apps, args[0])
			if err != nil {
				return err
			}
			opts, err := cliCheckOptions(st)
			if err != nil {
				return err
			}
			results := check.Run(ctx, []model.InstalledApp{app}, opts)
			w := cmd.OutOrStdout()
			if len(results) == 0 {
				return fmt.Errorf("%s has no update source", app.Name)
			}
			res := results[0]
			switch res.Status {
			case check.StatusError:
				return fmt.Errorf("check %s: %s", app.Name, res.Error)
			case check.StatusUpToDate:
				if *jsonOut {
					return writeJSON(w, verifyOutput{BundleID: app.BundleID, UpToDate: true})
				}
				fmt.Fprintf(w, "%s %s is up to date\n", app.Name, displayVersion(app))
				return nil
			}

			cand := *res.Candidate
			if cand.Source == model.SourceAppStore {
				return fmt.Errorf("%s 由 App Store 更新，请打开 App Store 更新：%s", app.Name, cand.DownloadURL)
			}
			if !*jsonOut {
				fmt.Fprintf(w, "%s %s → %s\n", app.Name, displayVersion(app), candidateVersion(cand))
				fmt.Fprintf(w, "  downloading %s\n", cand.DownloadURL)
			}
			cacheDir, _ := settings.Load()
			prepared, perr := update.Prepare(ctx, app, cand, update.Options{
				Dir:       cacheDir.EffectiveCacheDir(),
				OSVersion: host.OSVersion(),
			})
			if prepared == nil {
				if *jsonOut {
					_ = writeJSON(w, verifyOutput{BundleID: app.BundleID, Error: perr.Error()})
				}
				return perr
			}
			if *jsonOut {
				out := verifyOutput{BundleID: app.BundleID, Prepared: prepared}
				if perr != nil {
					out.Error = perr.Error()
				}
				if err := writeJSON(w, out); err != nil {
					return err
				}
				return perr
			}
			printPrepared(w, prepared)
			return perr
		},
	}
}

// findApp finds one app by bundle id (exact) or by name (exact, case
// insensitive). An ambiguous name is an error that lists the bundle ids.
func findApp(apps []model.InstalledApp, query string) (model.InstalledApp, error) {
	for _, a := range apps {
		if strings.EqualFold(a.BundleID, query) {
			return a, nil
		}
	}
	var matches []model.InstalledApp
	for _, a := range apps {
		if strings.EqualFold(a.Name, query) {
			matches = append(matches, a)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return model.InstalledApp{}, fmt.Errorf("no installed app matches %q (see `farrier list`)", query)
	default:
		ids := make([]string, len(matches))
		for i, a := range matches {
			ids[i] = a.BundleID
		}
		return model.InstalledApp{}, fmt.Errorf("%q matches several apps (%s); pass the bundle id", query, strings.Join(ids, ", "))
	}
}

func candidateVersion(c model.UpdateCandidate) string {
	if c.ShortVersion != "" {
		return c.ShortVersion
	}
	return c.Version
}

// printChecks writes the per-check lines of a verification report.
func printChecks(w io.Writer, report *verify.Report) {
	for _, c := range report.Checks {
		mark := "✓"
		switch c.Status {
		case verify.StatusFail:
			mark = "✗"
		case verify.StatusWarn:
			mark = "!"
		case verify.StatusSkip:
			mark = "-"
		}
		fmt.Fprintf(w, "  %s %-15s %s\n", mark, c.Name, c.Detail)
	}
}

func printPrepared(w io.Writer, p *update.Prepared) {
	fmt.Fprintf(w, "\n  archive  %s (%.1f MB)\n", filepath.Base(p.ArchivePath), float64(p.ArchiveSize)/1e6)
	fmt.Fprintf(w, "  sha256   %s\n", p.ArchiveSHA256)
	fmt.Fprintf(w, "  staged   %s\n\n", p.StagedPath)
	printChecks(w, p.Report)
	if p.Report.OK {
		fmt.Fprintf(w, "\nverified: all %d checks passed; ready to install (M4)\n", len(p.Report.Checks))
	} else {
		fmt.Fprintln(w, "\nverification FAILED")
	}
}
