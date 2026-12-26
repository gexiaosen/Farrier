// SPDX-License-Identifier: GPL-3.0-or-later

// Package check asks each app's update source whether a newer version is
// available: the app's own Sparkle appcast when it has a feed, otherwise a
// built-in recipe that maps it to a GitHub Releases repository.
package check

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"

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
	Latest    string                 `json:"latest_version,omitempty"` // version of the chosen release
	Candidate *model.UpdateCandidate `json:"candidate,omitempty"`
	Error     string                 `json:"error,omitempty"`
}

// Options controls Run.
type Options struct {
	OSVersion string               // "" skips the minimum system version check
	Workers   int                  // concurrent fetches; <= 0 means 6
	Client    *http.Client         // nil uses source.NewHTTPClient()
	Recipes   []recipes.Recipe     // nil uses the built-in recipes
	GitHub    source.GitHubOptions // token, ETag cache, API base for GitHub recipes
}

// HasSource reports whether app can be checked: it has a Sparkle feed or a
// recipe matches its bundle id. list may be nil to use the built-in recipes.
func HasSource(app model.InstalledApp, list []recipes.Recipe) bool {
	if app.SparkleFeed != "" {
		return true
	}
	if list == nil {
		list, _ = recipes.All()
	}
	_, ok := recipes.Find(list, app.BundleID)
	return ok
}

// Run checks every app that has a Sparkle feed or a matching GitHub recipe,
// in parallel, and returns one result per checked app in input order. Apps
// with no source are not checked and get no result.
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

	type target struct {
		app    model.InstalledApp
		recipe *recipes.Recipe
	}
	var targets []target
	for _, app := range apps {
		if app.SparkleFeed != "" {
			targets = append(targets, target{app: app})
			continue
		}
		if r, ok := recipes.Find(recipeList, app.BundleID); ok {
			r := r
			targets = append(targets, target{app: app, recipe: &r})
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
			results[i] = checkOne(ctx, client, t.app, opts.OSVersion, t.recipe, opts.GitHub)
		}()
	}
	wg.Wait()
	return results
}

func checkOne(ctx context.Context, client *http.Client, app model.InstalledApp, osVersion string, recipe *recipes.Recipe, gh source.GitHubOptions) Result {
	res := Result{App: app}
	var (
		latest string
		cand   *model.UpdateCandidate
		errMsg string
	)
	if recipe != nil {
		if recipe.Source == "electron" {
			latest, cand, errMsg = checkElectron(ctx, client, app, *recipe)
		} else {
			latest, cand, errMsg = checkGitHub(ctx, client, app, *recipe, gh)
		}
	} else {
		latest, cand, errMsg = checkSparkle(ctx, client, app, osVersion, gh)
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

func checkSparkle(ctx context.Context, client *http.Client, app model.InstalledApp, osVersion string, gh source.GitHubOptions) (latest string, cand *model.UpdateCandidate, errMsg string) {
	feed, err := source.FetchAppcast(ctx, client, app.SparkleFeed)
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
	installed := app.ShortVersion
	if installed == "" {
		installed = app.BuildVersion
	}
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

func checkElectron(ctx context.Context, client *http.Client, app model.InstalledApp, r recipes.Recipe) (latest string, cand *model.UpdateCandidate, errMsg string) {
	feed, err := source.FetchElectronFeed(ctx, client, r.FeedURL())
	if err != nil {
		return "", nil, err.Error()
	}
	re, err := regexp.Compile(r.AssetPattern())
	if err != nil {
		return "", nil, "recipe asset: " + err.Error()
	}
	file, err := feed.PickFile(re)
	if err != nil {
		return "", nil, err.Error()
	}
	latest = source.NormalizeTag(feed.Version)
	installed := app.ShortVersion
	if installed == "" {
		installed = app.BuildVersion
	}
	if installed == "" || !version.IsNewer(latest, installed) {
		return latest, nil, ""
	}
	digest := strings.TrimSpace(file.SHA256)
	if digest != "" && !strings.HasPrefix(strings.ToLower(digest), "sha256:") {
		digest = "sha256:" + digest
	}
	c := model.UpdateCandidate{
		App:          app,
		Version:      latest,
		ShortVersion: latest,
		DownloadURL:  file.URL,
		Size:         file.Size,
		SHA256:       digest,
		ReleaseNotes: feed.ReleaseNotes,
		Source:       model.SourceRecipe,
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
