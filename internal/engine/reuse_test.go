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

const testAdhocRefusal = "ad-hoc app (no team id) without a verifiable source signature (EdDSA, Ed25519 or digest): refusing automatic install"

func TestContinueAfterAdhocReusesPreparedWithoutDownloading(t *testing.T) {
	ts := releaseServer(t, "v2.0.0")
	defer ts.Close()
	e := newTestEngine(t, ts)
	app := seedApp(t, e, "1.0")

	staged := filepath.Join(t.TempDir(), "Tool.app")
	if err := os.MkdirAll(staged, 0o755); err != nil {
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

	prepareCalls, reverifyCalls, installCalls := 0, 0, 0
	var installedStaged string
	upgradeFindHelper = func() (string, error) { return "/tmp/fake-farrier-helper", nil }
	upgradePrepare = func(_ context.Context, _ model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Prepared, error) {
		prepareCalls++
		return &update.Prepared{Candidate: cand, StagedPath: staged, Report: refusal}, update.ErrVerificationFailed
	}
	upgradeReverify = func(p *update.Prepared, _ model.InstalledApp, _ string, allow bool) *verify.Report {
		reverifyCalls++
		if !allow {
			t.Error("reverify should run with AllowUnverifiedIdentity=true")
		}
		return &verify.Report{OK: true}
	}
	upgradeInstall = func(_ context.Context, req install.Request) (*install.Outcome, error) {
		installCalls++
		installedStaged = req.StagedPath
		return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
	}

	var firstStages []Stage
	res, err := e.Upgrade(context.Background(), app, UpgradeOptions{Progress: func(p Progress) {
		firstStages = append(firstStages, p.Stage)
	}})
	if err == nil || res.Checks == nil || !res.Checks.AdHocIdentityRefusal() {
		t.Fatalf("first upgrade should be refused at identity: res=%+v err=%v", res, err)
	}
	if prepareCalls != 1 || installCalls != 0 {
		t.Fatalf("after refusal: prepare=%d install=%d", prepareCalls, installCalls)
	}
	if len(firstStages) == 0 || firstStages[len(firstStages)-1] != StagePrepareFailed {
		t.Fatalf("first stages = %v", firstStages)
	}

	var secondStages []Stage
	res, err = e.Upgrade(context.Background(), app, UpgradeOptions{
		AllowUnverifiedIdentity: true,
		Progress:                func(p Progress) { secondStages = append(secondStages, p.Stage) },
	})
	if err != nil {
		t.Fatalf("confirmed retry failed: %v", err)
	}
	if prepareCalls != 1 {
		t.Errorf("confirmed retry called Prepare %d times, want 1 (no second download)", prepareCalls)
	}
	if reverifyCalls != 1 || installCalls != 1 || installedStaged != staged {
		t.Errorf("reverify=%d install=%d staged=%q", reverifyCalls, installCalls, installedStaged)
	}
	if res.From != "1.0" || res.To != "2.0.0" || res.Job == nil || res.Job.Status != model.JobOK {
		t.Errorf("retry result = %+v", res)
	}
	for _, st := range secondStages {
		if st == StageDownload {
			t.Errorf("confirmed retry emitted StageDownload: %v", secondStages)
		}
	}
}
