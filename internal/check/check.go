// SPDX-License-Identifier: GPL-3.0-or-later

// Package check asks each app's update source whether a newer version is
// available.
package check

import (
	"context"
	"net/http"
	"sync"

	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/source"
)

// Status is the outcome of checking one app.
type Status string

const (
	StatusUpdateAvailable Status = "update_available"
	StatusUpToDate        Status = "up_to_date"
	StatusError           Status = "error"
)

// Result is the outcome of checking one app.
type Result struct {
	App       model.InstalledApp     `json:"app"`
	Status    Status                 `json:"status"`
	Latest    string                 `json:"latest_version,omitempty"` // marketing version of the chosen release
	Candidate *model.UpdateCandidate `json:"candidate,omitempty"`
	Error     string                 `json:"error,omitempty"`
}

// Options controls Run.
type Options struct {
	OSVersion string       // "" skips the minimum system version check
	Workers   int          // concurrent fetches; <= 0 means 6
	Client    *http.Client // nil uses source.NewHTTPClient()
}

// Run checks every app that has a Sparkle feed, in parallel, and returns
// one result per checked app in input order. Apps without a feed are not
// checked and get no result.
func Run(ctx context.Context, apps []model.InstalledApp, opts Options) []Result {
	client := opts.Client
	if client == nil {
		client = source.NewHTTPClient()
	}
	workers := opts.Workers
	if workers <= 0 {
		workers = 6
	}

	var targets []model.InstalledApp
	for _, app := range apps {
		if app.SparkleFeed != "" {
			targets = append(targets, app)
		}
	}
	results := make([]Result, len(targets))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, app := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = checkOne(ctx, client, app, opts.OSVersion)
		}()
	}
	wg.Wait()
	return results
}

func checkOne(ctx context.Context, client *http.Client, app model.InstalledApp, osVersion string) Result {
	res := Result{App: app}
	feed, err := source.FetchAppcast(ctx, client, app.SparkleFeed)
	if err != nil {
		res.Status = StatusError
		res.Error = err.Error()
		return res
	}
	item, ok := feed.Latest(osVersion)
	if !ok {
		res.Status = StatusError
		res.Error = "no release in the appcast that this system can run"
		return res
	}
	res.Latest = item.DisplayVersion()
	if !source.Newer(app, item) {
		res.Status = StatusUpToDate
		return res
	}
	res.Status = StatusUpdateAvailable
	c := item.Candidate(app)
	res.Candidate = &c
	return res
}
