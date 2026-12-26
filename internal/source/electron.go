// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"
)

// ElectronFile is one macOS artifact listed in an electron-updater
// latest-mac.yml feed.
type ElectronFile struct {
	URL    string `yaml:"url"`
	SHA512 string `yaml:"sha512"`
	SHA256 string `yaml:"sha256"`
	Size   int64  `yaml:"size"`
}

// ElectronFeed is the parsed subset of electron-builder's latest-mac.yml.
type ElectronFeed struct {
	Version      string         `yaml:"version"`
	Files        []ElectronFile `yaml:"files"`
	Path         string         `yaml:"path"`
	SHA512       string         `yaml:"sha512"`
	Size         int64          `yaml:"size"`
	ReleaseDate  string         `yaml:"releaseDate"`
	ReleaseNotes string         `yaml:"releaseNotes"`
}

// PickFile returns the first listed file whose name matches re.
func (f *ElectronFeed) PickFile(re interface{ MatchString(string) bool }) (ElectronFile, error) {
	for _, file := range f.Files {
		if file.URL != "" && re.MatchString(file.URL) {
			return file, nil
		}
	}
	return ElectronFile{}, fmt.Errorf("no asset matches in Electron feed %s", f.Version)
}

// FetchElectronFeed downloads and parses an electron-updater latest-mac.yml.
// Relative file URLs are resolved against the feed URL and must remain https.
func FetchElectronFeed(ctx context.Context, client *http.Client, feedURL string) (*ElectronFeed, error) {
	if client == nil {
		client = NewHTTPClient()
	}
	base, err := url.Parse(feedURL)
	if err != nil {
		return nil, fmt.Errorf("invalid feed URL: %w", err)
	}
	if base.Scheme != "https" || base.Host == "" {
		return nil, ErrInsecureURL
	}
	data, err := get(ctx, client, feedURL, maxAppcastBytes)
	if err != nil {
		return nil, err
	}
	var feed ElectronFeed
	if err := yaml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("parse Electron feed: %w", err)
	}
	if strings.TrimSpace(feed.Version) == "" {
		return nil, fmt.Errorf("Electron feed %s has no version", feedURL)
	}
	if len(feed.Files) == 0 && feed.Path != "" {
		feed.Files = []ElectronFile{{URL: feed.Path, SHA512: feed.SHA512, Size: feed.Size}}
	}
	for i := range feed.Files {
		raw := strings.TrimSpace(feed.Files[i].URL)
		if raw == "" {
			continue
		}
		ref, err := url.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid Electron feed file URL %q: %w", raw, err)
		}
		resolved := base.ResolveReference(ref)
		if resolved.Scheme != "https" || resolved.Host == "" {
			return nil, ErrInsecureURL
		}
		feed.Files[i].URL = resolved.String()
	}
	return &feed, nil
}
