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
	ReleaseNotes string         `yaml:"-"`
}

// UnmarshalYAML accepts electron-builder feeds whose releaseNotes field is
// not text. Some publishers emit an empty mapping (`releaseNotes: {}`) or a
// list; those carry no markdown body and used to make the whole feed fail to
// parse, turning an available update into a check error.
func (f *ElectronFeed) UnmarshalYAML(node *yaml.Node) error {
	type rawFeed struct {
		Version     string         `yaml:"version"`
		Files       []ElectronFile `yaml:"files"`
		Path        string         `yaml:"path"`
		SHA512      string         `yaml:"sha512"`
		Size        int64          `yaml:"size"`
		ReleaseDate string         `yaml:"releaseDate"`
	}
	var raw rawFeed
	if err := node.Decode(&raw); err != nil {
		return err
	}
	*f = ElectronFeed{
		Version: raw.Version, Files: raw.Files, Path: raw.Path,
		SHA512: raw.SHA512, Size: raw.Size, ReleaseDate: raw.ReleaseDate,
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value != "releaseNotes" {
			continue
		}
		var notes string
		if err := node.Content[i+1].Decode(&notes); err == nil {
			f.ReleaseNotes = notes
		}
		break
	}
	return nil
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
