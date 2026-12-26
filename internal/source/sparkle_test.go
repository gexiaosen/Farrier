// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

func readFixture(t *testing.T, file string) *Feed {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	feed, err := ParseAppcast(data)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return feed
}

// TestParseRealAppcasts parses real feeds captured on 2026-12-26
// (testdata/README.md lists their origins).
func TestParseRealAppcasts(t *testing.T) {
	tests := []struct {
		file       string
		minItems   int
		wantLatest string // Latest("27.0").DisplayVersion()
		wantBuild  string // Latest("27.0").BuildVersion
		wantEdSig  bool   // the latest item carries an EdDSA signature
	}{
		{"iina.xml", 16, "1.5.2", "184", true},
		{"daisydisk.xml", 5, "4.34.5", "4.34.5", false},
		{"downie4.xml", 2, "4.13.9", "5325", true},
		// PlayCover's own feed lists its prerelease without a sparkle:channel,
		// so Sparkle itself would offer it too.
		{"playcover.xml", 11, "4.0.0", "1633", true},
		{"compositor.xml", 1, "2.2.1", "96", true},
		{"buholaunchpad.xml", 1, "2.4.0", "66", true},
		{"s2arm.xml", 1, "0.8.6", "15508", true},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			feed := readFixture(t, tt.file)
			if len(feed.Items) < tt.minItems {
				t.Fatalf("got %d items, want at least %d", len(feed.Items), tt.minItems)
			}
			for i, it := range feed.Items {
				if !strings.HasPrefix(it.DownloadURL, "https://") {
					t.Errorf("item %d: download URL %q is not https", i, it.DownloadURL)
				}
				if it.BuildVersion == "" && it.ShortVersion == "" {
					t.Errorf("item %d has no version", i)
				}
			}
			latest, ok := feed.Latest("27.0")
			if !ok {
				t.Fatal("Latest found nothing")
			}
			if latest.DisplayVersion() != tt.wantLatest || latest.BuildVersion != tt.wantBuild {
				t.Errorf("Latest = %q (build %q), want %q (build %q)",
					latest.DisplayVersion(), latest.BuildVersion, tt.wantLatest, tt.wantBuild)
			}
			if got := latest.EdSignature != ""; got != tt.wantEdSig {
				t.Errorf("EdSignature present = %v, want %v", got, tt.wantEdSig)
			}
		})
	}
}

func TestAppcastQuirks(t *testing.T) {
	latest := func(file string) Item {
		t.Helper()
		it, ok := readFixture(t, file).Latest("27.0")
		if !ok {
			t.Fatalf("%s: Latest found nothing", file)
		}
		return it
	}

	// IINA nests delta enclosures inside <sparkle:deltas>; the item's own
	// enclosure must win.
	iina := latest("iina.xml")
	if iina.DownloadURL != "https://dl-portal.iina.io/IINA.v1.5.2.dmg" || iina.Size != 112444318 {
		t.Errorf("IINA enclosure = %q (%d bytes)", iina.DownloadURL, iina.Size)
	}
	if iina.MinOS != "12" || iina.ReleaseNotes == "" {
		t.Errorf("IINA minOS = %q, notes = %q", iina.MinOS, iina.ReleaseNotes)
	}

	// Compositor writes its release notes into <changes>.
	if notes := latest("compositor.xml").ReleaseNotes; !strings.Contains(notes, "Camera Raw") {
		t.Errorf("Compositor release notes = %q", notes)
	}

	// Downie and DaisyDisk put the version on the enclosure as attributes.
	downie := latest("downie4.xml")
	if downie.ShortVersion != "4.13.9" || downie.BuildVersion != "5325" {
		t.Errorf("Downie versions = %q / %q", downie.ShortVersion, downie.BuildVersion)
	}
	daisy := latest("daisydisk.xml")
	if daisy.ShortVersion != "4.34.5" || daisy.BuildVersion != "4.34.5" || daisy.EdSignature != "" {
		t.Errorf("DaisyDisk latest = %+v", daisy)
	}

	// Buho localizes the release notes link; one link is picked.
	if notes := latest("buholaunchpad.xml").ReleaseNotes; !strings.HasPrefix(notes, "https://www.drbuho.com/") {
		t.Errorf("Buho release notes = %q", notes)
	}
}

const syntheticFeed = `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
<channel>
	<item>
		<title>2.0</title>
		<sparkle:version>20</sparkle:version>
		<sparkle:shortVersionString>2.0</sparkle:shortVersionString>
		<enclosure url="https://example.com/2.0.dmg" length="100" sparkle:edSignature="c2lnMjA="/>
	</item>
	<item>
		<title>3.0b1</title>
		<sparkle:version>30</sparkle:version>
		<sparkle:shortVersionString>3.0b1</sparkle:shortVersionString>
		<sparkle:channel>beta</sparkle:channel>
		<enclosure url="https://example.com/3.0b1.dmg" length="100"/>
	</item>
	<item>
		<title>2.5</title>
		<sparkle:version>25</sparkle:version>
		<sparkle:shortVersionString>2.5</sparkle:shortVersionString>
		<sparkle:minimumSystemVersion>99.0</sparkle:minimumSystemVersion>
		<enclosure url="https://example.com/2.5.dmg" length="100"/>
	</item>
	<item>
		<title>1.0</title>
		<sparkle:version>10</sparkle:version>
		<sparkle:shortVersionString>1.0</sparkle:shortVersionString>
		<enclosure url="https://example.com/1.0.dmg" length="100"/>
	</item>
	<item>
		<title>no download url</title>
		<sparkle:version>99</sparkle:version>
	</item>
	<item>
		<title>no version</title>
		<enclosure url="https://example.com/nothing.dmg"/>
	</item>
</channel>
</rss>`

func TestParseAppcastDropsIncompleteItems(t *testing.T) {
	feed, err := ParseAppcast([]byte(syntheticFeed))
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Items) != 4 {
		t.Fatalf("got %d items, want 4 (two incomplete items dropped)", len(feed.Items))
	}
}

func TestLatest(t *testing.T) {
	feed, err := ParseAppcast([]byte(syntheticFeed))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, osVersion string
		want            string // DisplayVersion of the chosen item
	}{
		{"current OS skips beta and incompatible 2.5", "27.0", "2.0"},
		// Unknown OS: the minOS check is skipped entirely, beta is still out.
		{"unknown OS skips the minOS check but not beta", "", "2.5"},
		{"old OS cannot take 2.5", "2.0", "2.0"},
		{"new enough OS takes 2.5, beta stays excluded", "99.0", "2.5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			it, ok := feed.Latest(tt.osVersion)
			if !ok {
				t.Fatal("Latest found nothing")
			}
			if it.DisplayVersion() != tt.want {
				t.Errorf("Latest(%q) = %q, want %q", tt.osVersion, it.DisplayVersion(), tt.want)
			}
		})
	}
}

func TestLatestIgnoresItemOrder(t *testing.T) {
	const unordered = `<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle"><channel>
		<item><sparkle:version>99</sparkle:version><enclosure url="https://example.com/a.dmg"/></item>
		<item><sparkle:version>100</sparkle:version><enclosure url="https://example.com/b.dmg"/></item>
		<item><sparkle:version>98</sparkle:version><enclosure url="https://example.com/c.dmg"/></item>
	</channel></rss>`
	feed, err := ParseAppcast([]byte(unordered))
	if err != nil {
		t.Fatal(err)
	}
	it, ok := feed.Latest("27.0")
	if !ok {
		t.Fatal("Latest found nothing")
	}
	if it.BuildVersion != "100" {
		t.Errorf("Latest = build %q, want 100", it.BuildVersion)
	}
}

func TestNewer(t *testing.T) {
	tests := []struct {
		name string
		app  model.InstalledApp
		item Item
		want bool
	}{
		{"build newer", model.InstalledApp{BuildVersion: "19"}, Item{BuildVersion: "20"}, true},
		{"build equal", model.InstalledApp{BuildVersion: "20"}, Item{BuildVersion: "20"}, false},
		{"build older", model.InstalledApp{BuildVersion: "21"}, Item{BuildVersion: "20"}, false},
		{"build numbers compare numerically", model.InstalledApp{BuildVersion: "99"}, Item{BuildVersion: "100"}, true},
		{"no build version: marketing versions decide", model.InstalledApp{ShortVersion: "1.9"}, Item{ShortVersion: "2.0"}, true},
		{"nothing to compare", model.InstalledApp{}, Item{BuildVersion: "20"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Newer(tt.app, tt.item); got != tt.want {
				t.Errorf("Newer = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCandidate(t *testing.T) {
	feed, err := ParseAppcast([]byte(syntheticFeed))
	if err != nil {
		t.Fatal(err)
	}
	it, _ := feed.Latest("27.0")
	app := model.InstalledApp{BundleID: "com.example.app", Name: "App", BuildVersion: "19"}
	c := it.Candidate(app)
	if c.App.BundleID != "com.example.app" || c.Version != "20" || c.ShortVersion != "2.0" ||
		c.DownloadURL != "https://example.com/2.0.dmg" || c.Size != 100 ||
		c.EdSignature != "c2lnMjA=" || c.Source != model.SourceSparkle {
		t.Errorf("Candidate = %+v", c)
	}
}

func TestParseAppcastRejectsNonAppcast(t *testing.T) {
	for _, body := range []string{
		"<html><body>502 Bad Gateway</body></html>",
		"<rss><channel><item>", // truncated XML
		"not xml at all",
	} {
		if _, err := ParseAppcast([]byte(body)); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
}
