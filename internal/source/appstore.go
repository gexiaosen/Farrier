// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// DefaultAppStoreBase is the iTunes Lookup endpoint used to check Mac App
// Store apps.
//
// For universal-purchase apps (the same App Store record ships on iPhone,
// iPad and Mac), Lookup only returns one version — usually the iOS version —
// even with entity=macSoftware. The Mac version is read from the storefront
// page with platform=mac; see FetchMacAppStoreVersion.
const DefaultAppStoreBase = "https://itunes.apple.com"

// AppStoreRelease is the subset of an iTunes Lookup result Farrier uses.
type AppStoreRelease struct {
	TrackID          int64    `json:"trackId"`
	TrackName        string   `json:"trackName"`
	BundleID         string   `json:"bundleId"`
	Version          string   `json:"version"`
	TrackViewURL     string   `json:"trackViewUrl"`
	ReleaseNotes     string   `json:"releaseNotes"`
	Kind             string   `json:"kind"`
	MinimumOS        string   `json:"minimumOsVersion"`
	FileSizeBytes    string   `json:"fileSizeBytes"`
	Features         []string `json:"features"`
	SupportedDevices []string `json:"supportedDevices"`
}

// NeedsMacVersionPage reports whether the Lookup answer may carry the iOS
// version instead of the Mac version. That happens for universal-purchase
// apps (kind software / features includes iosUniversal, available on Mac):
// the Mac release cadence and version number can differ.
func (r *AppStoreRelease) NeedsMacVersionPage() bool {
	if r == nil || r.TrackViewURL == "" {
		return false
	}
	if strings.EqualFold(r.Kind, "mac-software") {
		return false
	}
	for _, d := range r.SupportedDevices {
		if strings.HasPrefix(d, "MacDesktop") {
			return true
		}
	}
	for _, f := range r.Features {
		if strings.EqualFold(f, "iosUniversal") {
			return true
		}
	}
	return false
}

// AppStoreDeepLink returns the macappstore:// URL that opens this app's page
// in the native Mac App Store (not the web storefront).
func AppStoreDeepLink(trackID int64, trackViewURL string) string {
	if trackID > 0 {
		return fmt.Sprintf("macappstore://apps.apple.com/app/id%d?mt=12", trackID)
	}
	if u, err := url.Parse(strings.TrimSpace(trackViewURL)); err == nil && u.Host != "" {
		u.Scheme = "macappstore"
		q := u.Query()
		q.Set("mt", "12")
		u.RawQuery = q.Encode()
		return u.String()
	}
	return strings.TrimSpace(trackViewURL)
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

const appStorePageLimit = 8 << 20

var (
	reSerializedData = regexp.MustCompile(`(?s)<script[^>]*id="serialized-server-data"[^>]*>(.*?)</script>`)
	reMacVersion     = regexp.MustCompile(`(?i)(?:版本|version)\s*([0-9]+(?:\.[0-9A-Za-z]+)+)`)
	reLegacyVersion  = regexp.MustCompile(`(?s)whats-new__latest__version[^>]*>\s*([^<]+)`)
	reLeadingVersion = regexp.MustCompile(`([0-9]+(?:\.[0-9A-Za-z]+)+)\s*$`)
)

// FetchMacAppStoreVersion reads the Mac version from the app's App Store
// page with platform=mac. Universal-purchase apps publish separate iOS and
// Mac versions under one App Store ID; iTunes Lookup does not expose the Mac
// one, so the storefront page is authoritative for what the Mac App Store
// offers.
func FetchMacAppStoreVersion(ctx context.Context, client *http.Client, pageURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(pageURL))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid App Store page URL %q", pageURL)
	}
	if u.Scheme != "https" {
		return "", ErrInsecureURL
	}
	q := u.Query()
	q.Set("platform", "mac")
	u.RawQuery = q.Encode()
	if client == nil {
		client = NewHTTPClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	// apps.apple.com returns an empty page for non-browser agents; use a
	// normal Mac Safari user agent and ask for HTML.
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/26.0 Safari/605.1.15")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, appStorePageLimit+1))
	if err != nil {
		return "", err
	}
	if int64(len(body)) > appStorePageLimit {
		return "", fmt.Errorf("App Store page larger than %d bytes", appStorePageLimit)
	}
	v := parseMacVersionHTML(body)
	if v == "" {
		return "", fmt.Errorf("App Store 页面没有 Mac 版本信息")
	}
	return v, nil
}

// parseMacVersionHTML extracts the current Mac version from the server
// rendered App Store page. The page embeds a serialized-server-data JSON
// blob whose shelfMapping.mostRecentVersion.items[0].primarySubtitle is
// "版本 9.31" / "Version 9.31"; older page layouts had a
// whats-new__latest__version element.
func parseMacVersionHTML(body []byte) string {
	if m := reSerializedData.FindSubmatch(body); len(m) == 2 {
		var payload struct {
			Data []struct {
				Data struct {
					ShelfMapping struct {
						MostRecentVersion struct {
							Items []struct {
								PrimarySubtitle string `json:"primarySubtitle"`
							} `json:"items"`
						} `json:"mostRecentVersion"`
					} `json:"shelfMapping"`
				} `json:"data"`
			} `json:"data"`
		}
		if err := json.Unmarshal(m[1], &payload); err == nil {
			for _, d := range payload.Data {
				items := d.Data.ShelfMapping.MostRecentVersion.Items
				if len(items) == 0 {
					continue
				}
				if v := versionFromSubtitle(items[0].PrimarySubtitle); v != "" {
					return v
				}
			}
		}
	}
	if m := reLegacyVersion.FindSubmatch(body); len(m) == 2 {
		if v := versionFromSubtitle(string(m[1])); v != "" {
			return v
		}
	}
	if m := reMacVersion.FindSubmatch(body); len(m) == 2 {
		return string(m[1])
	}
	return ""
}

func versionFromSubtitle(s string) string {
	s = strings.TrimSpace(s)
	if m := reLeadingVersion.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	if m := reMacVersion.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	return ""
}
