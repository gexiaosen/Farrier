// SPDX-License-Identifier: GPL-3.0-or-later

package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultGitHubAPI is where GitHub's REST API lives.
const DefaultGitHubAPI = "https://api.github.com"

const maxGitHubJSON = 4 << 20

var repoNameRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// GitHubAsset is one downloadable file of a release.
type GitHubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"` // "sha256:<hex>" when GitHub computed it
	BrowserDownloadURL string `json:"browser_download_url"`
}

// GitHubRelease is the part of GitHub's release JSON Farrier uses.
type GitHubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	Prerelease  bool          `json:"prerelease"`
	Draft       bool          `json:"draft"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt time.Time     `json:"published_at"`
	Assets      []GitHubAsset `json:"assets"`
}

// GitHubOptions configures FetchGitHubRelease.
type GitHubOptions struct {
	Client   *http.Client // nil = NewHTTPClient()
	Token    string       // "" = $GITHUB_TOKEN, then $GH_TOKEN
	CacheDir string       // ETag cache directory; "" disables caching
	APIBase  string       // "" = DefaultGitHubAPI (tests point it at an httptest server)
}

// versionSuffixRE matches a version at the end of a release tag, either the
// whole tag ("v1.2.3", "1.2.3-rc.1") or after a product prefix such as
// "spektralab-v2.5.0" or "app/1.2.3". The version must carry at least one
// dot so date-like or single-number tags are left alone.
var versionSuffixRE = regexp.MustCompile(`(?i)(?:^|[-_/ ])v?(\d+(?:\.\d+)+(?:[-+._][0-9A-Za-z.-]+)?)$`)

// NormalizeTag turns a release tag into the version people compare:
// "v1.2.3" → "1.2.3", "spektralab-v2.5.0" → "2.5.0"; a tag without a
// trailing version (like "vNext") is returned trimmed.
func NormalizeTag(tag string) string {
	t := strings.TrimSpace(tag)
	if m := versionSuffixRE.FindStringSubmatch(t); m != nil {
		return m[1]
	}
	return t
}

// PickAsset returns the first asset whose name matches re.
func (r *GitHubRelease) PickAsset(re *regexp.Regexp) (GitHubAsset, error) {
	var names []string
	for _, a := range r.Assets {
		if re.MatchString(a.Name) {
			return a, nil
		}
		if len(names) < 8 {
			names = append(names, a.Name)
		}
	}
	return GitHubAsset{}, fmt.Errorf("no asset matches %q in release %s (assets: %s)", re.String(), r.TagName, strings.Join(names, ", "))
}

type gitHubCacheEntry struct {
	ETag    string        `json:"etag"`
	Release GitHubRelease `json:"release"`
}

// FetchGitHubRelease asks GitHub for the latest release of repo
// ("owner/name"). When CacheDir is set the response's ETag is remembered
// and sent back as If-None-Match; a 304 Not Modified answers from the cache
// without spending rate limit quota. fromCache reports that case.
func FetchGitHubRelease(ctx context.Context, repo string, opts GitHubOptions) (rel *GitHubRelease, fromCache bool, err error) {
	if !repoNameRE.MatchString(repo) {
		return nil, false, fmt.Errorf("invalid repository %q: want owner/name", repo)
	}
	client := opts.Client
	if client == nil {
		client = NewHTTPClient()
	}
	base := strings.TrimRight(opts.APIBase, "/")
	if base == "" {
		base = DefaultGitHubAPI
	}
	apiURL := base + "/repos/" + repo + "/releases/latest"
	u, err := url.Parse(apiURL)
	if err != nil || u.Scheme != "https" {
		return nil, false, ErrInsecureURL
	}
	token := opts.Token
	if token == "" {
		token = firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
	}

	var cachePath string
	var cached gitHubCacheEntry
	haveCache := false
	if opts.CacheDir != "" {
		cachePath = filepath.Join(opts.CacheDir, strings.ReplaceAll(repo, "/", "__")+".json")
		if data, rerr := os.ReadFile(cachePath); rerr == nil {
			if json.Unmarshal(data, &cached) == nil && cached.ETag != "" && cached.Release.TagName != "" {
				haveCache = true
			}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if haveCache {
		req.Header.Set("If-None-Match", cached.ETag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		if !haveCache {
			return nil, false, errors.New("GitHub answered 304 but there is no cached release")
		}
		r := cached.Release
		return &r, true, nil
	case http.StatusOK:
	default:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, false, gitHubHTTPError(resp, body, repo)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubJSON+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxGitHubJSON {
		return nil, false, fmt.Errorf("GitHub response larger than %d bytes", maxGitHubJSON)
	}
	var release GitHubRelease
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, false, fmt.Errorf("parse GitHub release: %w", err)
	}
	if release.TagName == "" {
		return nil, false, errors.New("GitHub release has no tag_name")
	}
	if cachePath != "" {
		if etag := resp.Header.Get("ETag"); etag != "" {
			if err := os.MkdirAll(opts.CacheDir, 0o755); err == nil {
				entry := gitHubCacheEntry{ETag: etag, Release: release}
				if data, merr := json.Marshal(entry); merr == nil {
					_ = os.WriteFile(cachePath, data, 0o644)
				}
			}
		}
	}
	return &release, false, nil
}

func gitHubHTTPError(resp *http.Response, body []byte, repo string) error {
	var msg struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &msg)
	message := firstNonEmpty(msg.Message, http.StatusText(resp.StatusCode))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return fmt.Errorf("GitHub repository or release not found: %s", repo)
	case http.StatusForbidden, http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			hint := "set GITHUB_TOKEN to raise the limit"
			if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
				if sec, err := strconv.ParseInt(reset, 10, 64); err == nil {
					hint = fmt.Sprintf("resets at %s; %s", time.Unix(sec, 0).Format("15:04"), hint)
				}
			}
			return fmt.Errorf("GitHub API rate limit exceeded (%s)", hint)
		}
		return fmt.Errorf("GitHub API %d: %s", resp.StatusCode, message)
	default:
		return fmt.Errorf("GitHub API %d: %s", resp.StatusCode, message)
	}
}

var githubReleaseLinkRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/releases/tag/(.+?)/?$`)
var githubLatestReleaseLinkRE = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/releases/latest/?$`)

// RepoFromReleaseLink extracts owner/name and tag (empty for /releases/latest)
// from a GitHub release page URL such as the Sparkle releaseNotesLink S2Arm
// publishes.
func RepoFromReleaseLink(rawLink string) (repo, tag string, ok bool) {
	link := strings.TrimSpace(rawLink)
	if m := githubReleaseLinkRE.FindStringSubmatch(link); len(m) == 4 {
		return m[1] + "/" + m[2], m[3], true
	}
	if m := githubLatestReleaseLinkRE.FindStringSubmatch(link); len(m) == 3 {
		return m[1] + "/" + m[2], "", true
	}
	return "", "", false
}

// FetchGitHubReleaseNotesLink resolves a release page URL to its release
// notes body. It returns ("", false) when the link is not a GitHub release
// page or when fetching fails, so callers can keep the link as a fallback.
func FetchGitHubReleaseNotesLink(ctx context.Context, rawLink string, opts GitHubOptions) (string, bool) {
	repo, tag, ok := RepoFromReleaseLink(rawLink)
	if !ok {
		return "", false
	}
	var rel *GitHubRelease
	var err error
	if tag == "" {
		rel, _, err = FetchGitHubRelease(ctx, repo, opts)
	} else {
		rel, err = FetchGitHubReleaseByTag(ctx, repo, tag, opts)
	}
	if err != nil || rel == nil || strings.TrimSpace(rel.Body) == "" {
		return "", false
	}
	return rel.Body, true
}

// FetchGitHubReleaseByTag fetches one GitHub release by its tag, used when a
// Sparkle feed points its release notes at a GitHub release page.
func FetchGitHubReleaseByTag(ctx context.Context, repo, tag string, opts GitHubOptions) (*GitHubRelease, error) {
	if !repoNameRE.MatchString(repo) {
		return nil, fmt.Errorf("invalid repository %q: want owner/name", repo)
	}
	if strings.TrimSpace(tag) == "" {
		return nil, errors.New("empty tag")
	}
	client := opts.Client
	if client == nil {
		client = NewHTTPClient()
	}
	base := strings.TrimRight(opts.APIBase, "/")
	if base == "" {
		base = DefaultGitHubAPI
	}
	apiURL := base + "/repos/" + repo + "/releases/tags/" + url.PathEscape(tag)
	u, err := url.Parse(apiURL)
	if err != nil || u.Scheme != "https" {
		return nil, ErrInsecureURL
	}
	token := opts.Token
	if token == "" {
		token = firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, gitHubHTTPError(resp, body, repo)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxGitHubJSON+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxGitHubJSON {
		return nil, fmt.Errorf("GitHub response larger than %d bytes", maxGitHubJSON)
	}
	var release GitHubRelease
	if err := json.Unmarshal(data, &release); err != nil {
		return nil, fmt.Errorf("parse GitHub release: %w", err)
	}
	if release.TagName == "" {
		return nil, errors.New("GitHub release has no tag_name")
	}
	return &release, nil
}
