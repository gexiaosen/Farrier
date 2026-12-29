// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/gexiaosen/farrier/internal/engine"
)

func TestSelfUpdatePreview(t *testing.T) {
	dir := os.Getenv("FARRIER_SELF_UPDATE_PREVIEW_DIR")
	if dir == "" {
		t.Skip("set FARRIER_SELF_UPDATE_PREVIEW_DIR to render self-update previews")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	snap := func(name string, dark bool, setup func(*app)) {
		t.Helper()
		fb := fixture()
		a := newApp(fb)
		a.version = "0.0.2"
		if setup != nil {
			setup(a)
		}
		opts := ui.TesterOptions{Dark: dark}
		tt := ui.NewTesterWith(a.view, 1060, 700, opts)
		mustClick(t, tt, "设置")
		tt.Frame()
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, tt.Image(), &jpeg.Options{Quality: 92}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".jpg"), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	snap("01-idle", false, nil)
	snap("02-uptodate", false, func(a *app) {
		a.selfUpdate.Set(selfUpdateState{Checked: true})
	})
	snap("03-available", false, func(a *app) {
		a.selfUpdate.Set(selfUpdateState{Checked: true, Available: true, Latest: "0.0.3", Size: 12_300_000})
	})
	snap("04-checking", false, func(a *app) {
		a.selfChecking.Set(true)
	})
	snap("05-downloading", false, func(a *app) {
		a.busy.Set(true)
		a.setAct(engine.SelfBundleID, activity{Stage: "downloading", Done: 5_000_000, Total: 12_300_000})
	})
	snap("06-paused", false, func(a *app) {
		a.busy.Set(true)
		a.setAct(engine.SelfBundleID, activity{Stage: "paused", Done: 5_000_000, Total: 12_300_000})
	})
	snap("07-failed", false, func(a *app) {
		a.setAct(engine.SelfBundleID, activity{Stage: "failed", Err: "helper exited with status 1"})
	})
	snap("08-check-failed", false, func(a *app) {
		a.selfUpdate.Set(selfUpdateState{Checked: true, Err: context.DeadlineExceeded.Error()})
	})
	snap("09-available-dark", true, func(a *app) {
		a.selfUpdate.Set(selfUpdateState{Checked: true, Available: true, Latest: "0.0.3", Size: 12_300_000})
	})
	snap("10-downloading-dark", true, func(a *app) {
		a.busy.Set(true)
		a.setAct(engine.SelfBundleID, activity{Stage: "downloading", Done: 5_000_000, Total: 12_300_000})
	})
}
