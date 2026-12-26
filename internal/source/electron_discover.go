// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gexiaosen/farrier/internal/model"
)

// ElectronConfig is the subset of electron-builder's app-update.yml Farrier
// reads from an installed bundle.
type ElectronConfig struct {
	Provider string `yaml:"provider"`
	URL      string `yaml:"url"`
	Owner    string `yaml:"owner"`
	Repo     string `yaml:"repo"`
	Channel  string `yaml:"channel"`
}

// ElectronDiscovery is a source discovered from an app bundle's own
// app-update.yml without a recipe or manual override.
type ElectronDiscovery struct {
	Kind    model.SourceKind
	FeedURL string // generic/static electron feed
	Repo    string // owner/repo for github provider
	Channel string
}

// DefaultElectronAssetPattern picks a macOS archive from an electron feed.
const DefaultElectronAssetPattern = `(?i)\.(zip|dmg|tar\.gz)$`

// DefaultGitHubAssetPattern picks a macOS archive from a GitHub release when
// no explicit asset regexp is configured.
const DefaultGitHubAssetPattern = `(?i)\.(zip|dmg|tar\.gz)$`

// ReadElectronConfig reads Contents/Resources/app-update.yml from appPath.
// It returns (nil, nil) when the bundle has no such file.
func ReadElectronConfig(appPath string) (*ElectronConfig, error) {
	if appPath == "" {
		return nil, nil
	}
	for _, rel := range []string{"Contents/Resources/app-update.yml", "Contents/Resources/app-update.yaml", "Contents/Resources/app/app-update.yml"} {
		data, err := os.ReadFile(filepath.Join(appPath, filepath.FromSlash(rel)))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		var cfg ElectronConfig
		if err := yaml.Unmarshal(data, &cfg); err != nil {
			return nil, err
		}
		cfg.Provider = strings.ToLower(strings.TrimSpace(cfg.Provider))
		cfg.URL = strings.TrimSpace(cfg.URL)
		cfg.Owner = strings.TrimSpace(cfg.Owner)
		cfg.Repo = strings.TrimSpace(cfg.Repo)
		cfg.Channel = strings.TrimSpace(cfg.Channel)
		return &cfg, nil
	}
	return nil, nil
}

// DiscoverElectron turns an app-update.yml config into a usable source.
// Empty or unsupported providers return nil: the app simply stays uncovered
// instead of showing a check error.
func DiscoverElectron(appPath string) (*ElectronDiscovery, error) {
	cfg, err := ReadElectronConfig(appPath)
	if err != nil || cfg == nil {
		return nil, err
	}
	return DiscoveryFromConfig(cfg), nil
}

// DiscoveryFromConfig resolves a parsed app-update.yml config.
func DiscoveryFromConfig(cfg *ElectronConfig) *ElectronDiscovery {
	if cfg == nil {
		return nil
	}
	switch cfg.Provider {
	case "github":
		repo := strings.Trim(strings.TrimSpace(cfg.Owner)+"/"+strings.TrimSpace(cfg.Repo), "/")
		if repo == "" || !strings.Contains(repo, "/") || strings.HasPrefix(repo, "/") || strings.HasSuffix(repo, "/") {
			return nil
		}
		return &ElectronDiscovery{Kind: model.SourceGitHub, Repo: repo, Channel: cfg.Channel}
	case "generic", "s3":
		feed := ElectronFeedURL(cfg.URL, cfg.Channel)
		if feed == "" {
			return nil
		}
		return &ElectronDiscovery{Kind: model.SourceElectron, FeedURL: feed, Channel: cfg.Channel}
	default:
		return nil
	}
}

// ElectronFeedURL resolves the feed URL referenced by an app-update.yml base
// URL and channel. A base already ending in .yml is used as is; otherwise
// electron-builder's latest-mac.yml (or <channel>-mac.yml) is appended.
func ElectronFeedURL(baseURL, channel string) string {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	lower := strings.ToLower(u.Path)
	if strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml") {
		return raw
	}
	name := "latest-mac.yml"
	if channel != "" && !strings.EqualFold(channel, "latest") {
		name = strings.TrimSpace(channel) + "-mac.yml"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + name
	return u.String()
}
