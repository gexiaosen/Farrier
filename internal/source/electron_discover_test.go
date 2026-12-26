// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func writeUpdateYML(t *testing.T, body string) string {
	t.Helper()
	app := filepath.Join(t.TempDir(), "Demo.app")
	dir := filepath.Join(app, "Contents", "Resources")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app-update.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestDiscoverElectronGenericFeed(t *testing.T) {
	app := writeUpdateYML(t, "provider: generic\nurl: https://updates.example.com/releases/\nupdaterCacheDirName: demo-updater\n")
	d, err := DiscoverElectron(app)
	if err != nil || d == nil {
		t.Fatalf("DiscoverElectron = %v, %v", d, err)
	}
	if d.Kind != model.SourceElectron || d.FeedURL != "https://updates.example.com/releases/latest-mac.yml" {
		t.Errorf("discovery = %+v", d)
	}
}

func TestDiscoverElectronChannelAndDirectFeed(t *testing.T) {
	app := writeUpdateYML(t, "provider: generic\nurl: https://updates.example.com/releases\nchannel: beta\n")
	d, err := DiscoverElectron(app)
	if err != nil || d == nil {
		t.Fatalf("DiscoverElectron = %v, %v", d, err)
	}
	if d.FeedURL != "https://updates.example.com/releases/beta-mac.yml" {
		t.Errorf("channel feed = %q", d.FeedURL)
	}
	if got := ElectronFeedURL("https://updates.example.com/custom/feed.yml", "beta"); got != "https://updates.example.com/custom/feed.yml" {
		t.Errorf("direct feed = %q", got)
	}
	if got := ElectronFeedURL("https://updates.example.com/releases/", "latest"); got != "https://updates.example.com/releases/latest-mac.yml" {
		t.Errorf("latest channel = %q", got)
	}
}

func TestDiscoverElectronGitHubProvider(t *testing.T) {
	app := writeUpdateYML(t, "provider: github\nowner: acme\nrepo: demo\nupdaterCacheDirName: demo-updater\n")
	d, err := DiscoverElectron(app)
	if err != nil || d == nil {
		t.Fatalf("DiscoverElectron = %v, %v", d, err)
	}
	if d.Kind != model.SourceGitHub || d.Repo != "acme/demo" {
		t.Errorf("discovery = %+v", d)
	}
}

func TestDiscoverElectronIgnoresEmptyAndUnsupported(t *testing.T) {
	for _, body := range []string{
		"provider: generic\nurl: ''\n",
		"provider: github\nowner: ''\nrepo: ''\n",
		"provider: custom\nurl: https://updates.example.com/\n",
		"provider: generic\nurl: http://updates.example.com/\n",
	} {
		app := writeUpdateYML(t, body)
		d, err := DiscoverElectron(app)
		if err != nil || d != nil {
			t.Errorf("body %q: discovery = %+v, err = %v; want nil, nil", body, d, err)
		}
	}
	empty := filepath.Join(t.TempDir(), "Empty.app")
	d, err := DiscoverElectron(empty)
	if err != nil || d != nil {
		t.Errorf("missing app-update.yml: %+v, %v", d, err)
	}
}
