// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/base64"
	"encoding/hex"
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
		sparkleURL, githubRepo, electronURL, tauriURL, jsonURL, caskToken, asset, publicKey string
		appstore, clear                                                                     bool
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
  farrier source Foo --tauri https://example.com/update.json --public-key <base64>
  farrier source Foo --json https://example.com/latest.json --asset '\.dmg$'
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
			for _, on := range []bool{clear, appstore, sparkleURL != "", githubRepo != "", electronURL != "", tauriURL != "", jsonURL != "", caskToken != ""} {
				if on {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("give exactly one of --clear, --appstore, --sparkle, --github, --electron, --tauri, --json, --cask")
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
			o := model.SourceOverride{
				BundleID:  app.BundleID,
				Asset:     strings.TrimSpace(asset),
				PublicKey: strings.TrimSpace(publicKey),
			}
			assetKind := githubRepo != "" || electronURL != "" || tauriURL != "" || jsonURL != ""
			keyKind := tauriURL != "" || jsonURL != ""
			if o.Asset != "" && !assetKind {
				return fmt.Errorf("--asset is only valid with --github, --electron, --tauri or --json")
			}
			if o.PublicKey != "" && !keyKind {
				return fmt.Errorf("--public-key is only valid with --tauri or --json")
			}
			if o.PublicKey != "" {
				if err := validateEd25519PublicKey(o.PublicKey); err != nil {
					return err
				}
			}
			switch {
			case appstore:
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
			case tauriURL != "":
				if err := requireHTTPS(tauriURL, "tauri"); err != nil {
					return err
				}
				if o.Asset != "" {
					if _, err := regexp.Compile(o.Asset); err != nil {
						return fmt.Errorf("asset regexp: %w", err)
					}
				}
				o.Kind, o.Value = model.SourceTauri, strings.TrimSpace(tauriURL)
			case jsonURL != "":
				if err := requireHTTPS(jsonURL, "json"); err != nil {
					return err
				}
				if o.Asset != "" {
					if _, err := regexp.Compile(o.Asset); err != nil {
						return fmt.Errorf("asset regexp: %w", err)
					}
				}
				o.Kind, o.Value = model.SourceJSON, strings.TrimSpace(jsonURL)
			case caskToken != "":
				tok := strings.TrimSpace(caskToken)
				if !caskTokenRE.MatchString(tok) {
					return fmt.Errorf("cask token %q: want lowercase letters, digits and dashes", tok)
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
	cmd.Flags().StringVar(&tauriURL, "tauri", "", "Tauri updater JSON URL")
	cmd.Flags().StringVar(&jsonURL, "json", "", "generic JSON update feed URL (top-level version/url/sha256/notes fields)")
	cmd.Flags().StringVar(&caskToken, "cask", "", "Homebrew Cask token")
	cmd.Flags().StringVar(&asset, "asset", "", "asset regexp for --github / --electron / --tauri / --json")
	cmd.Flags().StringVar(&publicKey, "public-key", "", "Ed25519 public key (base64 or 64-char hex) for --tauri / --json")
	return cmd
}

func requireHTTPS(raw, flag string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("--%s %q: want an https URL", flag, raw)
	}
	return nil
}

func validateEd25519PublicKey(raw string) error {
	raw = strings.TrimSpace(raw)
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(raw); err == nil && len(b) == 32 {
			return nil
		}
	}
	return fmt.Errorf("--public-key: want a 32-byte Ed25519 public key (base64 or 64-char hex)")
}
