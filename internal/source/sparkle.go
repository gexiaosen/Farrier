// SPDX-License-Identifier: GPL-3.0-or-later

// Package source reads update sources: Sparkle appcasts today; GitHub
// Releases and recipes join it in M5.
package source

import (
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/version"
)

// Feed is a parsed Sparkle appcast.
type Feed struct {
	Items []Item
}

// Item is one <item> of an appcast: one release.
type Item struct {
	Title        string
	BuildVersion string // sparkle:version, compared against CFBundleVersion
	ShortVersion string // sparkle:shortVersionString, for people
	MinOS        string // sparkle:minimumSystemVersion; "" when not stated
	Channel      string // sparkle:channel; "" is the default (stable) channel
	DownloadURL  string
	Size         int64
	EdSignature  string
	ReleaseNotes string
}

// DisplayVersion is the version people recognize: the marketing version, or
// the build number when the feed gives no marketing version.
func (it Item) DisplayVersion() string { return firstNonEmpty(it.ShortVersion, it.BuildVersion) }

func (it Item) compareVersion() string { return firstNonEmpty(it.BuildVersion, it.ShortVersion) }

// rssXML is the part of the appcast document Farrier reads.
type rssXML struct {
	XMLName xml.Name   `xml:"rss"`
	Channel channelXML `xml:"channel"`
}

type channelXML struct {
	Items []itemXML `xml:"item"`
}

// itemXML reads both spellings of the version numbers: <sparkle:version>
// child elements (current Sparkle) and sparkle:version attributes on the
// enclosure (older feeds such as DaisyDisk and Downie). Nested enclosures
// inside <sparkle:deltas> are not direct children and are ignored here.
type itemXML struct {
	Title        string         `xml:"title"`
	Description  string         `xml:"description"`
	Changes      string         `xml:"changes"`
	NotesLinks   []notesLinkXML `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle releaseNotesLink"`
	Version      string         `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle version"`
	ShortVersion string         `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle shortVersionString"`
	MinOS        string         `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle minimumSystemVersion"`
	Channel      string         `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle channel"`
	Enclosure    *enclosureXML  `xml:"enclosure"`
}

type notesLinkXML struct {
	Lang  string `xml:"lang,attr"`
	Value string `xml:",chardata"`
}

type enclosureXML struct {
	URL          string `xml:"url,attr"`
	Length       int64  `xml:"length,attr"`
	Type         string `xml:"type,attr"`
	EdSignature  string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle edSignature,attr"`
	Version      string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle version,attr"`
	ShortVersion string `xml:"http://www.andymatuschak.org/xml-namespaces/sparkle shortVersionString,attr"`
}

// ParseAppcast parses a Sparkle appcast. Items without a download URL, or
// with no version at all, are dropped. Release notes are the item's
// description, else its <changes>, else its release notes link (the first
// one when the feed localizes them).
func ParseAppcast(data []byte) (*Feed, error) {
	var doc rssXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse appcast: %w", err)
	}
	feed := &Feed{}
	for _, it := range doc.Channel.Items {
		item := Item{
			Title:        strings.TrimSpace(it.Title),
			BuildVersion: strings.TrimSpace(it.Version),
			ShortVersion: strings.TrimSpace(it.ShortVersion),
			MinOS:        strings.TrimSpace(it.MinOS),
			Channel:      strings.TrimSpace(it.Channel),
			ReleaseNotes: firstNonEmpty(
				strings.TrimSpace(it.Description),
				strings.TrimSpace(it.Changes),
				notesLink(it.NotesLinks),
			),
		}
		if e := it.Enclosure; e != nil {
			item.DownloadURL = strings.TrimSpace(e.URL)
			item.Size = e.Length
			item.EdSignature = strings.TrimSpace(e.EdSignature)
			item.BuildVersion = firstNonEmpty(item.BuildVersion, strings.TrimSpace(e.Version))
			item.ShortVersion = firstNonEmpty(item.ShortVersion, strings.TrimSpace(e.ShortVersion))
		}
		if item.DownloadURL == "" || (item.BuildVersion == "" && item.ShortVersion == "") {
			continue
		}
		feed.Items = append(feed.Items, item)
	}
	return feed, nil
}

// Latest picks the newest release on the default channel that runs on
// osVersion ("" skips the minimum system version check). Versions compare
// with Sparkle's rules and the order of items in the feed does not matter.
func (f *Feed) Latest(osVersion string) (Item, bool) {
	var best Item
	found := false
	for _, it := range f.Items {
		if it.Channel != "" {
			continue // beta and other side channels are not ours
		}
		if osVersion != "" && it.MinOS != "" && version.Compare(osVersion, it.MinOS) < 0 {
			continue
		}
		if !found || version.Compare(it.compareVersion(), best.compareVersion()) > 0 {
			best, found = it, true
		}
	}
	return best, found
}

// Newer reports whether item is an update over the app that is installed.
// Sparkle compares the item's sparkle:version with the app's CFBundleVersion;
// when either side has no build version this falls back to the marketing
// versions.
func Newer(app model.InstalledApp, item Item) bool {
	cand, cur := item.BuildVersion, app.BuildVersion
	if cand == "" || cur == "" {
		cand, cur = item.ShortVersion, app.ShortVersion
	}
	if cand == "" || cur == "" {
		return false
	}
	return version.IsNewer(cand, cur)
}

// Candidate describes item as an update for app.
func (it Item) Candidate(app model.InstalledApp) model.UpdateCandidate {
	return model.UpdateCandidate{
		App:          app,
		Version:      firstNonEmpty(it.BuildVersion, it.ShortVersion),
		ShortVersion: it.ShortVersion,
		DownloadURL:  it.DownloadURL,
		Size:         it.Size,
		EdSignature:  it.EdSignature,
		ReleaseNotes: it.ReleaseNotes,
		Source:       model.SourceSparkle,
	}
}

func notesLink(links []notesLinkXML) string {
	// Prefer the link with no language, fall back to the first one given.
	for _, l := range links {
		if strings.TrimSpace(l.Lang) == "" {
			if v := strings.TrimSpace(l.Value); v != "" {
				return v
			}
		}
	}
	for _, l := range links {
		if v := strings.TrimSpace(l.Value); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
