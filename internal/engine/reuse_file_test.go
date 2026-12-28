// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// A Linux AppImage stages as one regular file rather than a .app directory;
// "继续安装" must treat that regular file as reusable and not download
// again.
func TestContinueAfterAdhocReusesRegularFilePrepared(t *testing.T) {
	ts := releaseServer(t, "v2.0.0")
	defer ts.Close()
	e := newTestEngine(t, ts)
	app := seedApp(t, e, "1.0")

	staged := filepath.Join(t.TempDir(), "Tool-2.0.0.AppImage")
	if err := os.WriteFile(staged, []byte("\x7fELF fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	refusal := &verify.Report{OK: false, Checks: []verify.Check{
		{Name: "bundle_id", Status: verify.StatusPass, Detail: "com.acme.tool"},
		{Name: "identity", Status: verify.StatusFail, Detail: testAdhocRefusal},
	}}

	oldPrepare, oldFind, oldReverify, oldInstall := upgradePrepare, upgradeFindHelper, upgradeReverify, upgradeInstall
	t.Cleanup(func() {
		upgradePrepare, upgradeFindHelper, upgradeReverify, upgradeInstall = oldPrepare, oldFind, oldReverify, oldInstall
	})
	prepareCalls, installCalls := 0, 0
	upgradeFindHelper = func() (string, error) { return "/tmp/fake-farrier-helper", nil }
	upgradePrepare = func(_ context.Context, _ model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Prepared, error) {
		prepareCalls++
		return &update.Prepared{Candidate: cand, StagedPath: staged, Report: refusal}, update.ErrVerificationFailed
	}
	upgradeReverify = func(p *update.Prepared, _ model.InstalledApp, _ string, allow bool) *verify.Report {
		if !allow {
			t.Error("reverify should run with AllowUnverifiedIdentity=true")
		}
		return &verify.Report{OK: true}
	}
	upgradeInstall = func(_ context.Context, req install.Request) (*install.Outcome, error) {
		installCalls++
		if req.StagedPath != staged {
			t.Errorf("installed staged = %q, want %q", req.StagedPath, staged)
		}
		return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
	}

	if _, err := e.Upgrade(context.Background(), app, UpgradeOptions{}); err == nil {
		t.Fatalf("first upgrade should be refused")
	}
	res, err := e.Upgrade(context.Background(), app, UpgradeOptions{AllowUnverifiedIdentity: true})
	if err != nil {
		t.Fatalf("confirmed retry failed: %v", err)
	}
	if prepareCalls != 1 || installCalls != 1 {
		t.Errorf("prepare=%d install=%d, want prepare=1 (regular-file staged reused) install=1", prepareCalls, installCalls)
	}
	if res.Job == nil || res.Job.Status != model.JobOK {
		t.Errorf("retry result = %+v", res)
	}
}
