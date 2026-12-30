// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/engine"
)

func TestSelfCheckDailyGate(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	now := time.Unix(1_800_000_000, 0)
	if !selfCheckDue(now) {
		t.Fatal("missing state file should be due")
	}
	recordSelfCheck(now)
	if selfCheckDue(now.Add(23 * time.Hour)) {
		t.Error("check should not be due before 24h")
	}
	if !selfCheckDue(now.Add(25 * time.Hour)) {
		t.Error("check should be due after 24h")
	}
	if err := os.WriteFile(selfCheckStatePath(), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !selfCheckDue(now) {
		t.Error("corrupt state file should be treated as due")
	}
}

func TestScheduleSelfCheckOncePerDay(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	old := autoCheckDelay
	autoCheckDelay = 5 * time.Millisecond
	t.Cleanup(func() { autoCheckDelay = old })

	fb := fixture()
	fb.selfInfo = engine.SelfUpdateInfo{Current: "0.0.2", Latest: "0.0.3", Available: true, AssetSize: 12_300_000}
	a := newApp(fb)
	a.version = "0.0.2"
	tt := newTestTester(a)
	a.scheduleSelfCheck()
	waitFor(t, tt, "first automatic self check", func() bool {
		return fb.selfChecks.Load() == 1 && !a.selfChecking.Peek()
	})

	fb2 := fixture()
	fb2.selfInfo = fb.selfInfo
	a2 := newApp(fb2)
	a2.version = "0.0.2"
	tt2 := newTestTester(a2)
	a2.scheduleSelfCheck()
	deadline := time.Now().Add(40 * time.Millisecond)
	for time.Now().Before(deadline) {
		tt2.Frame()
		time.Sleep(2 * time.Millisecond)
	}
	if fb2.selfChecks.Load() != 0 {
		t.Errorf("second launch the same day ran %d self checks, want 0", fb2.selfChecks.Load())
	}
}

func TestSettingsSelfUpdateCheckAndInstall(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	oldQuit := quitApp
	var quitCalls atomic.Int32
	quitApp = func() { quitCalls.Add(1) }
	t.Cleanup(func() { quitApp = oldQuit })

	fb := fixture()
	fb.selfInfo = engine.SelfUpdateInfo{
		Current: "0.0.2", Latest: "0.0.3", Available: true,
		AssetName: "farrier-0.0.3-macos-arm64.dmg", AssetSize: 12_300_000,
	}
	release := make(chan struct{})
	fb.selfUpgradeFn = func(ctx context.Context, current string, opts engine.UpgradeOptions) (engine.UpgradeResult, error) {
		opts.Progress(engine.Progress{Stage: engine.StageDownload, From: current, To: "0.0.3", Done: 5_000_000, Total: 12_300_000})
		<-release
		opts.Progress(engine.Progress{Stage: engine.StageVerified, From: current, To: "0.0.3"})
		opts.Progress(engine.Progress{Stage: engine.StageInstalling, From: current, To: "0.0.3"})
		if opts.OnHelperStarted != nil {
			opts.OnHelperStarted()
		}
		return engine.UpgradeResult{BundleID: engine.SelfBundleID, Name: "Farrier", From: current, To: "0.0.3"}, nil
	}

	a := newApp(fb)
	a.version = "0.0.2"
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	waitFor(t, tt, "about card self-update action", func() bool {
		return tt.HasText("GPL-3.0-or-later") && tt.HasText("检查更新") && !tt.HasText("Farrier 自更新")
	})
	scrollSettingsToBottom(tt)

	mustClick(t, tt, "检查更新")
	waitFor(t, tt, "self check result", func() bool {
		return fb.selfChecks.Load() == 1 && tt.HasText("可更新 0.0.3") && tt.HasText("立即更新")
	})

	mustClick(t, tt, "立即更新")
	waitFor(t, tt, "self update downloading", func() bool {
		return tt.HasText("正在下载…") && tt.HasText("40% · 5.0 MB / 12.3 MB")
	})
	close(release)
	waitFor(t, tt, "self update finished", func() bool {
		return fb.selfUpgrades == 1 && !a.busy.Peek() && tt.HasText("已是最新")
	})
	if quitCalls.Load() != 1 {
		t.Errorf("quit calls = %d, want 1", quitCalls.Load())
	}
	if len(fb.selfUpgradeOpts) != 1 {
		t.Fatalf("self upgrade options = %d, want 1", len(fb.selfUpgradeOpts))
	}
	uo := fb.selfUpgradeOpts[0]
	if !uo.Relaunch || uo.OnHelperStarted == nil {
		t.Errorf("self upgrade opts = +%v, want Relaunch and OnHelperStarted", uo)
	}
}

func TestSelfUpdateFailureShowsErrorInAbout(t *testing.T) {
	t.Setenv("FARRIER_HOME", t.TempDir())
	fb := fixture()
	fb.selfInfo = engine.SelfUpdateInfo{Current: "0.0.2", Latest: "0.0.3", Available: true}
	fb.selfCheckErr = context.DeadlineExceeded
	a := newApp(fb)
	a.version = "0.0.2"
	tt := newTestTester(a)
	mustClick(t, tt, "设置")
	scrollSettingsToBottom(tt)
	mustClick(t, tt, "检查更新")
	waitFor(t, tt, "self check failure", func() bool {
		return fb.selfChecks.Load() == 1 && tt.HasText("检查失败") && tt.HasText("检查更新")
	})
}
