// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gexiaosen/farrier/internal/engine"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/verify"
)

func TestQueuePrinterPrintsEachStateOnce(t *testing.T) {
	var buf bytes.Buffer
	declined := map[string]bool{}
	print := queuePrinter(&buf, 30, func(id string) bool { return declined[id] })
	checks := &verify.Report{OK: true, Checks: []verify.Check{
		{Name: "bundle_id", Status: verify.StatusPass, Detail: "com.acme.tool"},
		{Name: "code_signature", Status: verify.StatusPass, Detail: "Developer ID"},
	}}
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskQueued})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskChecking})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskDownloading, Message: "https://example.com/a.dmg", Done: 1, Total: 10})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskDownloading, Message: "https://example.com/a.dmg", Done: 5, Total: 10})
	print(engine.QueueTask{BundleID: "b", Name: "Beta", From: "1.0", To: "3.0", State: engine.TaskDownloading, Message: "https://example.com/b.dmg"})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskVerifying})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskReady, Checks: checks, Position: 1})
	// Position moves re-emit ready/installing snapshots: no duplicate lines.
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskReady, Checks: checks, Position: 2})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskInstalling, Checks: checks, Position: 1})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskInstalling, PID: 99, Checks: checks})
	print(engine.QueueTask{BundleID: "a", Name: "Alpha", From: "1.0", To: "2.0.0", State: engine.TaskDone,
		Job: &model.JobResult{Status: model.JobOK, BackupPath: "/tmp/backup", Relaunched: true}})
	print(engine.QueueTask{BundleID: "b", Name: "Beta", From: "1.0", To: "3.0", State: engine.TaskUpToDate})
	print(engine.QueueTask{BundleID: "c", Name: "Gamma", From: "1.0", To: "4.0", State: engine.TaskFailed, Error: "network unreachable"})
	declined["d"] = true
	print(engine.QueueTask{BundleID: "d", Name: "Delta", From: "1.0", To: "5.0", State: engine.TaskCanceled,
		Checks: &verify.Report{Checks: []verify.Check{{Name: "identity", Status: verify.StatusFail, Detail: "no source signature"}}},
		Error:  "verification failed: identity: no source signature"})
	print(engine.QueueTask{BundleID: "e", Name: "Echo", From: "1.0", To: "6.0", State: engine.TaskCanceled})

	out := buf.String()
	for _, want := range []string{
		"Alpha 1.0 → 2.0.0\n  downloading https://example.com/a.dmg\n",
		"Beta 1.0 → 3.0\n  downloading https://example.com/b.dmg\n",
		"  Alpha: verified, 2 checks passed\n",
		"  Alpha: installing…\n",
		"✓ upgraded Alpha: 1.0 → 2.0.0\n  previous version kept at /tmp/backup\n  Alpha relaunched\n",
		"Beta 1.0 is up to date\n",
		"✗ Gamma: network unreachable\n",
		"  ✗ identity        no source signature\n",
		"\nnot installed: verification failed: identity: no source signature\n",
		"✗ Echo: canceled\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n%s", want, out)
		}
	}
	if n := strings.Count(out, "✓ upgraded Alpha"); n != 1 {
		t.Errorf("Alpha done line printed %d times, want 1", n)
	}
	if n := strings.Count(out, "downloading https://example.com/a.dmg"); n != 1 {
		t.Errorf("Alpha downloading line printed %d times, want 1", n)
	}
	if strings.Contains(out, "Gamma: cancel") || strings.Contains(out, "Echo: network") {
		t.Errorf("lines leaked across tasks:\n%s", out)
	}
}

func TestQueueUpgradeOutputMapping(t *testing.T) {
	up := queueUpgradeOutput(engine.QueueTask{BundleID: "a", Name: "A", From: "1.0", To: "2.0.0", State: engine.TaskUpToDate}, false)
	if !up.UpToDate || up.Error != "" {
		t.Errorf("up_to_date = %+v", up)
	}
	declined := queueUpgradeOutput(engine.QueueTask{BundleID: "a", State: engine.TaskCanceled, Error: "verification failed: identity", Checks: &verify.Report{}}, true)
	if declined.Error != "verification failed: identity" {
		t.Errorf("declined error = %q", declined.Error)
	}
	canceled := queueUpgradeOutput(engine.QueueTask{BundleID: "a", State: engine.TaskCanceled}, false)
	if canceled.Error != "canceled" {
		t.Errorf("canceled error = %q, want canceled", canceled.Error)
	}
	done := queueUpgradeOutput(engine.QueueTask{BundleID: "a", Name: "A", From: "1.0", To: "2.0.0", State: engine.TaskDone, Job: &model.JobResult{Status: model.JobOK}}, false)
	if done.Error != "" || done.To != "2.0.0" || done.Job == nil {
		t.Errorf("done = %+v", done)
	}
}
