// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// DefaultAppStoreBase is the iTunes Lookup endpoint used to check Mac App
// Store apps. A storefront's lookup answer is the same data the App Store
// uses to offer an update.
const DefaultAppStoreBase = "https://itunes.apple.com"

// AppStoreRelease is the subset of an iTunes Lookup result Farrier uses.
type AppStoreRelease struct {
	TrackID       int64  `json:"trackId"`
	TrackName     string `json:"trackName"`
	BundleID      string `json:"bundleId"`
	Version       string `json:"version"`
	TrackViewURL  string `json:"trackViewUrl"`
	ReleaseNotes  string `json:"releaseNotes"`
	Kind          string `json:"kind"`
	MinimumOS     string `json:"minimumOsVersion"`
	FileSizeBytes string `json:"fileSizeBytes"`
}

type appStoreLookupResponse struct {
	ResultCount int               `json:"resultCount"`
	Results     []AppStoreRelease `json:"results"`
}

// LookupAppStore asks the iTunes Lookup API for the storefront version of
// bundleID. It tries the China storefront first and falls back to the US
// storefront, because an installed app may only be published in one of them.
// Results are filtered to the exact bundle id and prefer native mac-software
// entries when the same bundle id also exists as an iOS app.
func LookupAppStore(ctx context.Context, client *http.Client, base, bundleID string) (*AppStoreRelease, error) {
	if client == nil {
		client = NewHTTPClient()
	}
	if base == "" {
		base = DefaultAppStoreBase
	}
	base = strings.TrimRight(base, "/")
	bundleID = strings.TrimSpace(bundleID)
	if bundleID == "" {
		return nil, fmt.Errorf("App Store lookup: empty bundle id")
	}
	var lastErr error
	for _, country := range []string{"cn", "us"} {
		q := url.Values{}
		q.Set("bundleId", bundleID)
		q.Set("entity", "macSoftware")
		q.Set("country", country)
		q.Set("limit", "10")
		raw := base + "/lookup?" + q.Encode()
		data, err := get(ctx, client, raw, 2<<20)
		if err != nil {
			lastErr = err
			continue
		}
		var resp appStoreLookupResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, fmt.Errorf("parse App Store lookup: %w", err)
		}
		var pick, fallback *AppStoreRelease
		for i := range resp.Results {
			r := &resp.Results[i]
			if !strings.EqualFold(strings.TrimSpace(r.BundleID), bundleID) {
				continue
			}
			if strings.EqualFold(r.Kind, "mac-software") {
				pick = r
				break
			}
			if fallback == nil {
				fallback = r
			}
		}
		if pick == nil {
			pick = fallback
		}
		if pick != nil {
			if pick.TrackViewURL == "" && pick.TrackID > 0 {
				pick.TrackViewURL = fmt.Sprintf("https://apps.apple.com/app/id%d", pick.TrackID)
			}
			return pick, nil
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("App Store lookup: %w", lastErr)
	}
	return nil, fmt.Errorf("App Store 没有找到 %s", bundleID)
}
