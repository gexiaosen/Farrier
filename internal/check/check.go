// SPDX-License-Identifier: GPL-3.0-or-later

// Package check asks each app's update source whether a newer version is
// available. Sources are tried by authority: an explicit override first, then
// the Mac App Store, the app's Sparkle feed, a built-in recipe, metadata
// embedded in an Electron bundle, and finally the Homebrew Cask catalog.
package check

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/version"
	"github.com/gexiaosen/farrier/recipes"
)

// Status is the outcome of checking one app.
type Status string

const (
	StatusUpdateAvailable Status = "update_available"
	StatusUpToDate        Status = "up_to_date"
	StatusSkipped         Status = "skipped" // an update exists but the user skipped this version
	StatusError           Status = "error"
)

// Result is the outcome of checking one app.
type Result struct {
	App       model.InstalledApp     `json:"app"`
	Status    Status                 `json:"status"`
	Source    model.SourceKind       `json:"source,omitempty"`         // effective source kind, set even when up to date
	Latest    string                 `json:"latest_version,omitempty"` // version of the chosen release
	Candidate *model.UpdateCandidate `json:"candidate,omitempty"`
	Error     string                 `json:"error,omitempty"`
}

// Options controls Run.
type Options struct {
	OSVersion        string               // "" skips the minimum system version check
	Workers          int                  // concurrent fetches; <= 0 means 6
	Client           *http.Client         // nil uses source.NewHTTPClient()
	Recipes          []recipes.Recipe     // nil uses the built-in recipes
	GitHub           source.GitHubOptions // token, ETag cache, API base for GitHub recipes
	Overrides        []model.SourceOverride
	AppStoreBase     string // "" uses source.DefaultAppStoreBase
	HomebrewURL      string // non-empty enables the Homebrew Cask catalog fallback
	HomebrewCacheDir string
	// WingetPath non-empty enables winget as the last-resort Windows
	// fallback source (check only, never installs).
	WingetPath    string
	WingetTimeout time.Duration
}

// SourceInfo is one statically known update source for an app. Cask matches
// need the catalog download and are only added while checking.
type SourceInfo struct {
	Kind   model.SourceKind `json:"kind"`
	Detail string           `json:"detail,omitempty"`
}

// Describe returns the statically known update sources for app in priority
// order. It never makes network requests. list may be nil to use built-in
// recipes.
func Describe(app model.InstalledApp, list []recipes.Recipe, overrides []model.SourceOverride) []SourceInfo {
	if app.ManagedBy != "" {
		return nil
	}
	if o, ok := findOverride(overrides, app.BundleID); ok {
		return []SourceInfo{{Kind: o.Kind, Detail: overrideDetail(o)}}
	}
	var out []SourceInfo
	if app.AppStore {
		out = append(out, SourceInfo{Kind: model.SourceAppStore})
	}
	if app.SparkleFeed != "" {
		out = append(out, SourceInfo{Kind: model.SourceSparkle, Detail: app.SparkleFeed})
	}
	if list == nil {
		list, _ = recipes.All()
	}
	if r, ok := recipes.Find(list, app.BundleID); ok {
		switch r.Source {
		case "electron":
			out = append(out, SourceInfo{Kind: model.SourceElectron, Detail: r.FeedURL()})
		case "tauri":
			out = append(out, SourceInfo{Kind: model.SourceTauri, Detail: r.FeedURL()})
		case "json":
			out = append(out, SourceInfo{Kind: model.SourceJSON, Detail: r.FeedURL()})
		default:
			out = append(out, SourceInfo{Kind: model.SourceGitHub, Detail: r.Repo})
		}
	}
	if d, err := source.DiscoverElectron(app.Path); err == nil && d != nil {
		out = append(out, SourceInfo{Kind: d.Kind, Detail: discoveryDetail(d)})
	}
	return out
}

// HasSource reports whether app has a statically known update source. Homebrew
// Cask matches require the catalog and are handled by Run.
func HasSource(app model.InstalledApp, list []recipes.Recipe) bool {
	if app.ManagedBy != "" {
		return false
	}
	if app.AppStore || app.SparkleFeed != "" {
		return true
	}
	if list == nil {
		list, _ = recipes.All()
	}
	if _, ok := recipes.Find(list, app.BundleID); ok {
		return true
	}
	if d, err := source.DiscoverElectron(app.Path); err == nil && d != nil {
		return true
	}
	return false
}

func findOverride(overrides []model.SourceOverride, bundleID string) (model.SourceOverride, bool) {
	for _, o := range overrides {
		if o.BundleID == bundleID {
			return o, true
		}
	}
	return model.SourceOverride{}, false
}

func overrideDetail(o model.SourceOverride) string {
	if o.Kind == model.SourceHomebrew {
		return o.Value
	}
	return o.Value
}

func discoveryDetail(d *source.ElectronDiscovery) string {
	if d.FeedURL != "" {
		return d.FeedURL
	}
	return d.Repo
}

type plan struct {
	app      model.InstalledApp
	source   SourceInfo
	recipe   *recipes.Recipe
	override *model.SourceOverride
	electron *source.ElectronDiscovery
	cask     *source.Cask
	winget   *source.WingetPackage
	errMsg   string
}

// resolveStaticPlan picks the highest-priority static source without any
// network access. A nil result means no static source (possibly a Cask
// candidate or a covered/managed app).
func resolveStaticPlan(app model.InstalledApp, recipeList []recipes.Recipe, overrides []model.SourceOverride) *plan {
	if app.ManagedBy != "" {
		return nil
	}
	if o, ok := findOverride(overrides, app.BundleID); ok {
		oc := o
		return &plan{app: app, source: SourceInfo{Kind: oc.Kind, Detail: overrideDetail(oc)}, override: &oc}
	}
	if app.AppStore {
		return &plan{app: app, source: SourceInfo{Kind: model.SourceAppStore}}
	}
	if app.SparkleFeed != "" {
		return &plan{app: app, source: SourceInfo{Kind: model.SourceSparkle, Detail: app.SparkleFeed}}
	}
	if r, ok := recipes.Find(recipeList, app.BundleID); ok {
		rc := r
		switch rc.Source {
		case "electron":
			return &plan{app: app, source: SourceInfo{Kind: model.SourceElectron, Detail: rc.FeedURL()}, recipe: &rc}
		case "tauri":
			return &plan{app: app, source: SourceInfo{Kind: model.SourceTauri, Detail: rc.FeedURL()}, recipe: &rc}
		case "json":
			return &plan{app: app, source: SourceInfo{Kind: model.SourceJSON, Detail: rc.FeedURL()}, recipe: &rc}
		default:
			return &plan{app: app, source: SourceInfo{Kind: model.SourceGitHub, Detail: rc.Repo}, recipe: &rc}
		}
	}
	if d, err := source.DiscoverElectron(app.Path); err == nil && d != nil {
		return &plan{app: app, source: SourceInfo{Kind: d.Kind, Detail: discoveryDetail(d)}, electron: d}
	}
	return nil
}

// Run checks every app that has a usable source, in parallel, and returns one
// result per checked app in input order. Apps covered by an external updater
// or with no matching source get no result.
func Run(ctx context.Context, apps []model.InstalledApp, opts Options) []Result {
	client := opts.Client
	if client == nil {
		client = source.NewHTTPClient()
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = 6
	}
	recipeList := opts.Recipes
	if recipeList == nil {
		recipeList, _ = recipes.All()
	}

	plans := make([]*plan, len(apps))
	var caskIdx []int
	for i, app := range apps {
		if app.ManagedBy != "" {
			continue
		}
		p := resolveStaticPlan(app, recipeList, opts.Overrides)
		if p != nil {
			if p.source.Kind == model.SourceHomebrew {
				plans[i] = p
				caskIdx = append(caskIdx, i)
			} else {
				plans[i] = p
			}
			continue
		}
		// No static source: the Homebrew Cask catalog is the fallback when it
		// is enabled for this run.
		if opts.HomebrewURL != "" && runtime.GOOS == "darwin" {
			plans[i] = &plan{app: app}
			caskIdx = append(caskIdx, i)
		}
	}
	if len(caskIdx) > 0 {
		cat, cerr := source.LoadCaskCatalog(ctx, source.HomebrewOptions{
			CatalogURL: opts.HomebrewURL,
			CacheDir:   opts.HomebrewCacheDir,
			Client:     client,
		})
		for _, idx := range caskIdx {
			p := plans[idx]
			if p == nil {
				continue
			}
			if cerr != nil {
				if p.override != nil {
					p.errMsg = "Homebrew Cask 目录暂时不可用：" + cerr.Error()
				} else {
					plans[idx] = nil
				}
				continue
			}
			if p.override != nil {
				token := strings.TrimSpace(p.override.Value)
				cask := cat.ByToken[token]
				if cask == nil || !cask.Usable() {
					p.errMsg = fmt.Sprintf("Homebrew Cask %q 不存在或不可用", token)
					continue
				}
				p.cask = cask
				continue
			}
			cask, ok := cat.ResolveCask(p.app.Path, installedCompareVersion(p.app), p.app.BundleID)
			if !ok {
				plans[idx] = nil
				continue
			}
			p.cask = cask
			p.source = SourceInfo{Kind: model.SourceHomebrew, Detail: cask.Token}
		}
	}

	// winget is the last-resort Windows fallback: only apps with no static
	// or catalog source are matched, and matching runs winget just once per
	// check pass.
	if strings.TrimSpace(opts.WingetPath) != "" {
		var wingetIdx []int
		for i, p := range plans {
			if p == nil && apps[i].ManagedBy == "" && apps[i].Format == model.FormatWin32 {
				wingetIdx = append(wingetIdx, i)
			}
		}
		if len(wingetIdx) > 0 {
			pkgs, werr := source.QueryWingetUpgrades(ctx, source.WingetOptions{
				Command: opts.WingetPath,
				Timeout: opts.WingetTimeout,
			})
			if werr == nil {
				for _, idx := range wingetIdx {
					if pkg, ok := source.MatchWinget(apps[idx], pkgs); ok {
						pk := pkg
						plans[idx] = &plan{
							app:    apps[idx],
							source: SourceInfo{Kind: model.SourceWinget, Detail: pk.ID},
							winget: &pk,
						}
					}
				}
			}
		}
	}

	var targets []plan
	for _, p := range plans {
		if p != nil {
			targets = append(targets, *p)
		}
	}
	results := make([]Result, len(targets))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = checkOne(ctx, client, t, opts)
		}()
	}
	wg.Wait()
	return results
}

// defaultGitHubAssetPattern picks an installable archive for this platform:
// macOS dmg/zip/tar.gz, Linux AppImage, Windows portable exe/zip.
func defaultGitHubAssetPattern() string {
	return defaultGitHubAssetPatternFor(model.InstalledApp{})
}

func defaultGitHubAssetPatternFor(app model.InstalledApp) string {
	switch runtime.GOOS {
	case "linux":
		return `(?i)\.AppImage$`
	case "windows":
		if app.Format == model.FormatWin32 {
			switch app.InstallKind {
			case model.InstallKindMSI:
				return `(?i)\.msi$`
			case model.InstallKindNSIS, model.InstallKindInno:
				return `(?i)\.exe$`
			default:
				return `(?i)\.(exe|zip|msi)$`
			}
		}
		return `(?i)\.(exe|zip)$`
	}
	return source.DefaultGitHubAssetPattern
}

func defaultElectronAssetPattern() string {
	switch runtime.GOOS {
	case "linux":
		return `(?i)\.AppImage$`
	case "windows":
		return `(?i)\.(exe|zip)$`
	}
	return source.DefaultElectronAssetPattern
}

func defaultFeedAssetPattern() string {
	switch runtime.GOOS {
	case "linux":
		return `(?i)\.AppImage$`
	case "windows":
		return `(?i)\.(exe|zip)$`
	}
	return `\.(dmg|zip|tar\.gz)$`
}

func checkOne(ctx context.Context, client *http.Client, p plan, opts Options) Result {
	app := p.app
	res := Result{App: app, Source: p.source.Kind}
	if p.errMsg != "" {
		res.Status = StatusError
		res.Error = p.errMsg
		return res
	}
	var (
		latest string
		cand   *model.UpdateCandidate
		errMsg string
	)
	switch p.source.Kind {
	case model.SourceAppStore:
		latest, cand, errMsg = checkAppStore(ctx, client, app, opts.AppStoreBase)
	case model.SourceSparkle:
		feedURL := app.SparkleFeed
		if p.override != nil {
			feedURL = p.override.Value
		}
		latest, cand, errMsg = checkSparkleURL(ctx, client, app, feedURL, opts.OSVersion, opts.GitHub)
	case model.SourceGitHub:
		var r recipes.Recipe
		switch {
		case p.recipe != nil:
			r = *p.recipe
		case p.electron != nil:
			r = recipes.Recipe{ID: "electron-auto", BundleID: app.BundleID, Repo: p.electron.Repo, Asset: defaultGitHubAssetPatternFor(app)}
		case p.override != nil:
			asset := strings.TrimSpace(p.override.Asset)
			if asset == "" {
				asset = defaultGitHubAssetPatternFor(app)
			}
			r = recipes.Recipe{ID: "override", BundleID: app.BundleID, Repo: strings.TrimSpace(p.override.Value), Asset: asset}
		}
		latest, cand, errMsg = checkGitHub(ctx, client, app, r, opts.GitHub)
	case model.SourceElectron:
		var feedURL, asset string
		switch {
		case p.recipe != nil:
			feedURL, asset = p.recipe.FeedURL(), p.recipe.AssetPattern()
		case p.electron != nil:
			feedURL, asset = p.electron.FeedURL, defaultElectronAssetPattern()
		case p.override != nil:
			feedURL = strings.TrimSpace(p.override.Value)
			asset = strings.TrimSpace(p.override.Asset)
			if asset == "" {
				asset = defaultElectronAssetPattern()
			}
		}
		latest, cand, errMsg = checkElectron(ctx, client, app, feedURL, asset)
	case model.SourceTauri:
		var feedURL, asset, publicKey string
		switch {
		case p.recipe != nil:
			feedURL, asset, publicKey = p.recipe.FeedURL(), p.recipe.AssetPattern(), p.recipe.PublicKey
		case p.override != nil:
			feedURL = strings.TrimSpace(p.override.Value)
			asset = strings.TrimSpace(p.override.Asset)
			if asset == "" {
				asset = defaultFeedAssetPattern()
			}
			publicKey = strings.TrimSpace(p.override.PublicKey)
		}
		latest, cand, errMsg = checkTauri(ctx, client, app, feedURL, asset, publicKey)
	case model.SourceJSON:
		var feedURL, asset, publicKey string
		paths := source.DefaultJSONPaths()
		switch {
		case p.recipe != nil:
			feedURL, asset, publicKey = p.recipe.FeedURL(), p.recipe.AssetPattern(), p.recipe.PublicKey
			paths = p.recipe.JSONPaths()
		case p.override != nil:
			feedURL = strings.TrimSpace(p.override.Value)
			asset = strings.TrimSpace(p.override.Asset)
			if asset == "" {
				asset = defaultFeedAssetPattern()
			}
			publicKey = strings.TrimSpace(p.override.PublicKey)
		}
		latest, cand, errMsg = checkJSON(ctx, client, app, feedURL, asset, publicKey, paths)
	case model.SourceHomebrew:
		latest, cand, errMsg = checkHomebrew(app, p.cask)
	case model.SourceWinget:
		latest, cand, errMsg = checkWinget(app, p.winget)
	default:
		errMsg = fmt.Sprintf("unsupported update source %q", p.source.Kind)
	}
	res.Latest = latest
	if errMsg != "" {
		res.Status = StatusError
		res.Error = errMsg
		return res
	}
	if cand == nil {
		res.Status = StatusUpToDate
		return res
	}
	res.Candidate = cand
	if isSkipped(app, *cand) {
		res.Status = StatusSkipped
	} else {
		res.Status = StatusUpdateAvailable
	}
	return res
}

func installedCompareVersion(app model.InstalledApp) string {
	if app.ShortVersion != "" {
		return app.ShortVersion
	}
	return app.BuildVersion
}

func checkAppStore(ctx context.Context, client *http.Client, app model.InstalledApp, base string) (latest string, cand *model.UpdateCandidate, errMsg string) {
	rel, err := source.LookupAppStore(ctx, client, base, app.BundleID)
	if err != nil {
		return "", nil, err.Error()
	}
	// Universal-purchase apps (iPhone/iPad + Mac under one App Store ID)
	// return the iOS version from Lookup; ask the Mac storefront page for the
	// Mac version so we never report an iOS-only update the Mac App Store
	// does not offer (IT之家 9.56 vs Mac 9.31, TencentMeeting 3.50.10 vs 3.50.0).
	installed := installedCompareVersion(app)
	if rel.NeedsMacVersionPage() {
		lookupLatest := strings.TrimSpace(rel.Version)
		macVer, pageErr := source.FetchMacAppStoreVersion(ctx, client, rel.TrackViewURL)
		if pageErr == nil {
			rel.Version = macVer
		} else if installed == "" || lookupLatest == "" || version.IsNewer(lookupLatest, installed) {
			// The lookup value claims an update but we could not verify the
			// Mac version; fail instead of reporting a possible iOS-only update.
			return "", nil, "无法读取 Mac App Store 版本：" + pageErr.Error()
		}
		// Otherwise the lookup version is not newer than what is installed,
		// so there is no update to report even if the Mac page is unavailable
		// (e.g. an app whose storefront page redirects away).
	}
	latest = strings.TrimSpace(rel.Version)
	if latest == "" || installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	c := model.UpdateCandidate{
		App:          app,
		Version:      latest,
		ShortVersion: latest,
		DownloadURL:  source.AppStoreDeepLink(rel.TrackID, rel.TrackViewURL),
		ReleaseNotes: rel.ReleaseNotes,
		Source:       model.SourceAppStore,
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(rel.FileSizeBytes), 10, 64); err == nil && n > 0 {
		c.Size = n
	}
	return latest, &c, ""
}

// checkWinget turns a winget upgrade row into a check-only candidate. The
// pseudo URL "winget:<id>" carries the package id to the UI for copying a
// manual upgrade command; the engine never downloads or installs it.
func checkWinget(app model.InstalledApp, pkg *source.WingetPackage) (latest string, cand *model.UpdateCandidate, errMsg string) {
	if pkg == nil || strings.TrimSpace(pkg.AvailableVersion) == "" {
		return "", nil, "winget 没有返回可用版本"
	}
	latest = strings.TrimSpace(pkg.AvailableVersion)
	installed := installedCompareVersion(app)
	if installed == "" {
		installed = strings.TrimSpace(pkg.InstalledVersion)
	}
	if installed != "" && !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	id := strings.TrimSpace(pkg.ID)
	c := model.UpdateCandidate{
		App:          app,
		Version:      latest,
		ShortVersion: latest,
		DownloadURL:  "winget:" + id,
		Source:       model.SourceWinget,
		WingetID:     id,
	}
	return latest, &c, ""
}

func checkHomebrew(app model.InstalledApp, cask *source.Cask) (latest string, cand *model.UpdateCandidate, errMsg string) {
	if cask == nil || !cask.Usable() {
		return "", nil, "Homebrew Cask 信息不可用"
	}
	latest = cask.CompareVersion()
	installed := installedCompareVersion(app)
	if latest == "" || installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	digest := cask.DownloadSHA256()
	if digest != "" {
		digest = "sha256:" + digest
	}
	c := model.UpdateCandidate{
		App:          app,
		Version:      latest,
		ShortVersion: latest,
		DownloadURL:  strings.TrimSpace(cask.URL),
		SHA256:       digest,
		Source:       model.SourceHomebrew,
	}
	return latest, &c, ""
}

func checkSparkleURL(ctx context.Context, client *http.Client, app model.InstalledApp, feedURL, osVersion string, gh source.GitHubOptions) (latest string, cand *model.UpdateCandidate, errMsg string) {
	feed, err := source.FetchAppcast(ctx, client, feedURL)
	if err != nil {
		return "", nil, err.Error()
	}
	item, ok := feed.Latest(osVersion)
	if !ok {
		return "", nil, "no release in the appcast that this system can run"
	}
	latest = item.DisplayVersion()
	if !source.Newer(app, item) {
		return latest, nil, ""
	}
	c := item.Candidate(app)
	// Sparkle feeds often use releaseNotesLink instead of embedding notes.
	// When that link is a GitHub Release page (S2Arm and several other apps),
	// fetch the release body so the inspector shows the real notes instead
	// of only a web link; network/API failures keep the link fallback.
	if strings.HasPrefix(strings.TrimSpace(c.ReleaseNotes), "https://") {
		if gh.Client == nil {
			gh.Client = client
		}
		if body, ok := source.FetchGitHubReleaseNotesLink(ctx, c.ReleaseNotes, gh); ok {
			c.ReleaseNotes = body
		}
	}
	return latest, &c, ""
}

func checkGitHub(ctx context.Context, client *http.Client, app model.InstalledApp, r recipes.Recipe, opts source.GitHubOptions) (latest string, cand *model.UpdateCandidate, errMsg string) {
	if opts.Client == nil {
		opts.Client = client
	}
	rel, _, err := source.FetchGitHubRelease(ctx, r.Repo, opts)
	if err != nil {
		return "", nil, err.Error()
	}
	re, err := regexp.Compile(r.AssetPattern())
	if err != nil {
		return "", nil, "recipe asset: " + err.Error()
	}
	asset, err := rel.PickAsset(re)
	if err != nil {
		return "", nil, err.Error()
	}
	latest = source.NormalizeTag(rel.TagName)
	installed := installedCompareVersion(app)
	if installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	c := model.UpdateCandidate{
		App:          app,
		Version:      latest,
		ShortVersion: latest,
		DownloadURL:  asset.BrowserDownloadURL,
		Size:         asset.Size,
		SHA256:       asset.Digest,
		ReleaseNotes: rel.Body,
		Source:       model.SourceGitHub,
	}
	return latest, &c, ""
}

// checkTauri reads a Tauri updater JSON feed (version, url, size, notes,
// signature). A configured public key verifies the Ed25519 signature over
// the archive bytes during the verification chain; without one it falls back
// to HTTPS plus the staged app's Apple code signature/team continuity.
func checkTauri(ctx context.Context, client *http.Client, app model.InstalledApp, feedURL, assetPattern, publicKey string) (latest string, cand *model.UpdateCandidate, errMsg string) {
	feed, err := source.FetchJSONFeed(ctx, client, feedURL, source.DefaultJSONPaths())
	if err != nil {
		return "", nil, "Tauri 更新源：" + err.Error()
	}
	u, err := url.Parse(feed.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", nil, "Tauri 更新源下载地址必须是 HTTPS"
	}
	if assetPattern != "" {
		re, err := regexp.Compile(assetPattern)
		if err != nil {
			return "", nil, "update asset: " + err.Error()
		}
		if !re.MatchString(u.Path) {
			return "", nil, "Tauri 更新源下载地址不匹配安装包规则"
		}
	}
	latest = source.NormalizeTag(feed.Version)
	installed := installedCompareVersion(app)
	if installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	c := model.UpdateCandidate{
		App:              app,
		Version:          latest,
		ShortVersion:     latest,
		DownloadURL:      feed.URL,
		Size:             feed.Size,
		SHA256:           normalizeSHA256(feed.SHA256),
		SHA512:           strings.TrimSpace(feed.SHA512),
		Ed25519Signature: strings.TrimSpace(feed.Signature),
		Ed25519PublicKey: strings.TrimSpace(publicKey),
		ReleaseNotes:     feed.Notes,
		Source:           model.SourceTauri,
	}
	return latest, &c, ""
}

// checkJSON reads a generic JSON update feed with recipe-configured field
// paths (or the conventional top-level names for overrides).
func checkJSON(ctx context.Context, client *http.Client, app model.InstalledApp, feedURL, assetPattern, publicKey string, paths source.JSONPaths) (latest string, cand *model.UpdateCandidate, errMsg string) {
	feed, err := source.FetchJSONFeed(ctx, client, feedURL, paths)
	if err != nil {
		return "", nil, "JSON 更新源：" + err.Error()
	}
	u, err := url.Parse(feed.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", nil, "JSON 更新源下载地址必须是 HTTPS"
	}
	if assetPattern != "" {
		re, err := regexp.Compile(assetPattern)
		if err != nil {
			return "", nil, "update asset: " + err.Error()
		}
		if !re.MatchString(u.Path) {
			return "", nil, "JSON 更新源下载地址不匹配安装包规则"
		}
	}
	latest = source.NormalizeTag(feed.Version)
	installed := installedCompareVersion(app)
	if installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	c := model.UpdateCandidate{
		App:              app,
		Version:          latest,
		ShortVersion:     latest,
		DownloadURL:      feed.URL,
		Size:             feed.Size,
		SHA256:           normalizeSHA256(feed.SHA256),
		SHA512:           strings.TrimSpace(feed.SHA512),
		Ed25519Signature: strings.TrimSpace(feed.Signature),
		Ed25519PublicKey: strings.TrimSpace(publicKey),
		ReleaseNotes:     feed.Notes,
		Source:           model.SourceJSON,
	}
	return latest, &c, ""
}

func normalizeSHA256(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(strings.ToLower(raw), "sha256:") {
		raw = "sha256:" + raw
	}
	return raw
}

func checkElectron(ctx context.Context, client *http.Client, app model.InstalledApp, feedURL, assetPattern string) (latest string, cand *model.UpdateCandidate, errMsg string) {
	feed, err := source.FetchElectronFeed(ctx, client, feedURL)
	if err != nil {
		return "", nil, err.Error()
	}
	re, err := regexp.Compile(assetPattern)
	if err != nil {
		return "", nil, "update asset: " + err.Error()
	}
	file, err := feed.PickFile(re)
	if err != nil {
		return "", nil, err.Error()
	}
	latest = source.NormalizeTag(feed.Version)
	installed := installedCompareVersion(app)
	if installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	c := model.UpdateCandidate{
		App:          app,
		Version:      latest,
		ShortVersion: latest,
		DownloadURL:  file.URL,
		Size:         file.Size,
		SHA256:       normalizeSHA256(file.SHA256),
		SHA512:       strings.TrimSpace(file.SHA512),
		ReleaseNotes: feed.ReleaseNotes,
		Source:       model.SourceElectron,
	}
	return latest, &c, ""
}

// isSkipped reports whether the user chose to skip candidate version c.
func isSkipped(app model.InstalledApp, c model.UpdateCandidate) bool {
	if app.SkippedVersion == "" {
		return false
	}
	return app.SkippedVersion == c.Version || (c.ShortVersion != "" && app.SkippedVersion == c.ShortVersion)
}
