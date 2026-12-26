// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gexiaosen/farrier/internal/config"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
)

var (
	caskTokenRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	ghRepoRE    = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

func newSource(jsonOut *bool) *cobra.Command {
	var (
		sparkleURL, githubRepo, electronURL, caskToken, asset string
		appstore, clear                                       bool
	)
	cmd := &cobra.Command{
		Use:   "source <app>",
		Short: "Pin an app's update source manually (takes precedence over auto-detection)",
		Long: `Source records an explicit update source for one app. It is checked before
the app's Sparkle feed, App Store receipt, recipes, Electron metadata and the
Homebrew Cask catalog, and can repair a wrong or missing automatic match.

Examples:
  farrier source Foo --sparkle https://example.com/appcast.xml
  farrier source Foo --github owner/repo --asset '.*arm64\.dmg$'
  farrier source Foo --electron https://example.com/latest-mac.yml
  farrier source Foo --cask some-token
  farrier source Foo --appstore
  farrier source Foo --clear`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
			n := 0
			for _, on := range []bool{clear, appstore, sparkleURL != "", githubRepo != "", electronURL != "", caskToken != ""} {
				if on {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("give exactly one of --clear, --appstore, --sparkle, --github, --electron, --cask")
			}
			w := cmd.OutOrStdout()
			if clear {
				if err := st.DeleteOverride(app.BundleID); err != nil {
					return err
				}
				if *jsonOut {
					return writeJSON(w, map[string]any{"bundle_id": app.BundleID, "override": nil})
				}
				fmt.Fprintf(w, "cleared source override for %s\n", app.Name)
				return nil
			}
			o := model.SourceOverride{BundleID: app.BundleID, Asset: strings.TrimSpace(asset)}
			switch {
			case appstore:
				if asset != "" {
					return fmt.Errorf("--asset is only valid with --github or --electron")
				}
				o.Kind = model.SourceAppStore
			case sparkleURL != "":
				if err := requireHTTPS(sparkleURL, "sparkle"); err != nil {
					return err
				}
				o.Kind, o.Value = model.SourceSparkle, strings.TrimSpace(sparkleURL)
			case githubRepo != "":
				if !ghRepoRE.MatchString(strings.TrimSpace(githubRepo)) {
					return fmt.Errorf("github repository %q: want owner/name", githubRepo)
				}
				if o.Asset == "" {
					return fmt.Errorf("--github needs --asset <regexp> so the right macOS file is chosen")
				}
				if _, err := regexp.Compile(o.Asset); err != nil {
					return fmt.Errorf("asset regexp: %w", err)
				}
				o.Kind, o.Value = model.SourceGitHub, strings.TrimSpace(githubRepo)
			case electronURL != "":
				if err := requireHTTPS(electronURL, "electron"); err != nil {
					return err
				}
				if o.Asset != "" {
					if _, err := regexp.Compile(o.Asset); err != nil {
						return fmt.Errorf("asset regexp: %w", err)
					}
				}
				o.Kind, o.Value = model.SourceElectron, strings.TrimSpace(electronURL)
			case caskToken != "":
				tok := strings.TrimSpace(caskToken)
				if !caskTokenRE.MatchString(tok) {
					return fmt.Errorf("cask token %q: want lowercase letters, digits and dashes", tok)
				}
				if o.Asset != "" {
					return fmt.Errorf("--asset is only valid with --github or --electron")
				}
				o.Kind, o.Value = model.SourceHomebrew, tok
			}
			if err := st.SetOverride(o, nowFunc()); err != nil {
				return err
			}
			if *jsonOut {
				return writeJSON(w, map[string]any{"bundle_id": app.BundleID, "override": o})
			}
			fmt.Fprintf(w, "%s source → %s", app.Name, o.Kind.Label())
			if o.Value != "" {
				fmt.Fprintf(w, " (%s)", o.Value)
			}
			fmt.Fprintln(w)
			return nil
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "remove the source override")
	cmd.Flags().BoolVar(&appstore, "appstore", false, "use the Mac App Store (iTunes lookup by bundle id)")
	cmd.Flags().StringVar(&sparkleURL, "sparkle", "", "Sparkle appcast URL")
	cmd.Flags().StringVar(&githubRepo, "github", "", "GitHub repository owner/name")
	cmd.Flags().StringVar(&electronURL, "electron", "", "electron-updater latest-mac.yml URL")
	cmd.Flags().StringVar(&caskToken, "cask", "", "Homebrew Cask token")
	cmd.Flags().StringVar(&asset, "asset", "", "asset regexp for --github / --electron")
	return cmd
}

func requireHTTPS(raw, flag string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("--%s %q: want an https URL", flag, raw)
	}
	return nil
}
