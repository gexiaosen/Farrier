// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// queueNow is the fixed clock shared by the queue fixtures.
var queueNow = time.Unix(1_800_000_000, 0)

// queueFixtures builds an engine with n apps that each carry a cached check
// result: installed 1.0, candidate 2.0.0 ready to download.
func queueFixtures(t *testing.T, n int) (*Engine, []model.InstalledApp) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &Engine{Store: st, OSVersion: "26.0", CacheDir: t.TempDir(), Now: func() time.Time { return queueNow }}
	apps := make([]model.InstalledApp, 0, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("com.acme.app%d", i)
		apps = append(apps, model.InstalledApp{
			BundleID:     id,
			Name:         fmt.Sprintf("App%d", i),
			Path:         fmt.Sprintf("/Applications/App%d.app", i),
			ShortVersion: "1.0",
		})
	}
	if err := e.Store.SyncApps(apps, queueNow); err != nil {
		t.Fatal(err)
	}
	for _, app := range apps {
		cand := model.UpdateCandidate{
			App: app, Version: "2.0.0", ShortVersion: "2.0.0",
			DownloadURL: "https://example.com/" + app.BundleID + ".dmg", Size: 1000,
		}
		if err := e.Store.SaveCheckSuccess(app.BundleID, appVersionKey(app), "2.0.0", model.SourceGitHub, &cand, queueNow); err != nil {
			t.Fatal(err)
		}
	}
	return e, apps
}

// queueSeams swaps the queue's download, verify, helper, install and
// running-process hooks for test doubles. Any nil hook takes the no-op
// default.
type queueSeams struct {
	download func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Downloaded, error)
	verify   func(dl *update.Downloaded, app model.InstalledApp, opts update.Options) (*update.Prepared, error)
	install  func(ctx context.Context, req install.Request) (*install.Outcome, error)
	pid      func(path string) int
}

func useQueueSeams(t *testing.T, s queueSeams) {
	t.Helper()
	oldDL, oldV, oldH, oldI, oldPID := queueDownload, queueVerify, upgradeFindHelper, upgradeInstall, queueRunningPID
	t.Cleanup(func() {
		queueDownload, queueVerify, upgradeFindHelper, upgradeInstall, queueRunningPID = oldDL, oldV, oldH, oldI, oldPID
	})
	upgradeFindHelper = func() (string, error) { return "/fake/farrier-helper", nil }
	queueRunningPID = func(string) int { return 0 }
	if s.pid != nil {
		queueRunningPID = s.pid
	}
	queueDownload = s.download
	if queueDownload == nil {
		queueDownload = func(_ context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID + ".dmg", ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		}
	}
	queueVerify = s.verify
	if queueVerify == nil {
		queueVerify = func(dl *update.Downloaded, _ model.InstalledApp, _ update.Options) (*update.Prepared, error) {
			return &update.Prepared{Candidate: dl.Candidate, StagedPath: "/fake/staged/" + dl.Candidate.App.BundleID, Report: &verify.Report{OK: true}}, nil
		}
	}
	upgradeInstall = s.install
	if upgradeInstall == nil {
		upgradeInstall = func(_ context.Context, req install.Request) (*install.Outcome, error) {
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		}
	}
}

// tracker records every OnChange snapshot per bundle id.
type tracker struct {
	mu     sync.Mutex
	states map[string][]TaskState
	snaps  map[string][]QueueTask
}

func newTracker() *tracker {
	return &tracker{states: map[string][]TaskState{}, snaps: map[string][]QueueTask{}}
}

func (tr *tracker) onChange(t QueueTask) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.states[t.BundleID] = append(tr.states[t.BundleID], t.State)
	tr.snaps[t.BundleID] = append(tr.snaps[t.BundleID], t)
}

func (tr *tracker) saw(id string, st TaskState) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, s := range tr.states[id] {
		if s == st {
			return true
		}
	}
	return false
}

// taskState returns one task's current state from the queue snapshot.
func taskState(q QueueHandle, id string) TaskState {
	for _, t := range q.Tasks() {
		if t.BundleID == id {
			return t.State
		}
	}
	return ""
}

// waitTaskState polls until the task is in want.
func waitTaskState(t *testing.T, q QueueHandle, id string, want TaskState) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if taskState(q, id) == want {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s never reached %s (now %s)", id, want, taskState(q, id))
}

func TestQueueDownloadsInParallelAndInstallsOneAtATime(t *testing.T) {
	e, apps := queueFixtures(t, 3)
	var dlActive, dlPeak, verifyActive, verifyPeak, installActive, installPeak atomic.Int32
	peak := func(p *atomic.Int32, n int32) {
		for {
			old := p.Load()
			if n <= old || p.CompareAndSwap(old, n) {
				return
			}
		}
	}
	entered := make(chan string, len(apps))
	release := make(chan struct{})
	tr := newTracker()
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Downloaded, error) {
			peak(&dlPeak, dlActive.Add(1))
			defer dlActive.Add(-1)
			opts.Download.Progress(400, 1000)
			entered <- app.BundleID
			<-release
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
		verify: func(dl *update.Downloaded, app model.InstalledApp, _ update.Options) (*update.Prepared, error) {
			peak(&verifyPeak, verifyActive.Add(1))
			defer verifyActive.Add(-1)
			time.Sleep(5 * time.Millisecond)
			return &update.Prepared{Candidate: dl.Candidate, StagedPath: "/fake/staged/" + app.BundleID, Report: &verify.Report{OK: true}}, nil
		},
		install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
			peak(&installPeak, installActive.Add(1))
			defer installActive.Add(-1)
			time.Sleep(5 * time.Millisecond)
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	q := e.NewQueue(QueueOptions{Downloads: 3, Connections: 2, OnChange: tr.onChange})
	if n := q.Enqueue(apps); n != 3 {
		t.Fatalf("Enqueue = %d, want 3", n)
	}
	q.Start()
	// All three downloads must be in flight at once before any finishes.
	for range apps {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatalf("only some downloads started in parallel: %v", q.Tasks())
		}
	}
	close(release)
	q.Wait()

	for _, tk := range q.Tasks() {
		if tk.State != TaskDone {
			t.Errorf("%s state = %s, want done (err %q)", tk.BundleID, tk.State, tk.Error)
		}
		if tk.Checks == nil || !tk.Checks.OK {
			t.Errorf("%s checks = %+v", tk.BundleID, tk.Checks)
		}
	}
	if dlPeak.Load() != 3 {
		t.Errorf("peak parallel downloads = %d, want 3", dlPeak.Load())
	}
	if verifyPeak.Load() != 1 {
		t.Errorf("peak parallel verifies = %d, want 1", verifyPeak.Load())
	}
	if installPeak.Load() != 1 {
		t.Errorf("peak parallel installs = %d, want 1", installPeak.Load())
	}
	// Lifecycle seen through OnChange, in order.
	want := []TaskState{TaskChecking, TaskDownloading, TaskVerifying, TaskReady, TaskInstalling, TaskDone}
	for _, app := range apps {
		tr.mu.Lock()
		got := append([]TaskState(nil), tr.states[app.BundleID]...)
		tr.mu.Unlock()
		i := 0
		for _, s := range got {
			if i < len(want) && s == want[i] {
				i++
			}
		}
		if i != len(want) {
			t.Errorf("%s lifecycle %v does not contain %v in order", app.BundleID, got, want)
		}
	}
}

func TestQueueWaitsForReadyAppsInEnqueueOrder(t *testing.T) {
	e, apps := queueFixtures(t, 3) // x, a, b
	x, a, b := apps[0], apps[1], apps[2]
	var mu sync.Mutex
	var order []string
	tr := newTracker()
	releaseX := make(chan struct{})
	xInstalling := make(chan struct{})
	var onceX sync.Once
	bothVerifying := make(chan struct{})
	var onceV sync.Once
	onChange := func(tk QueueTask) {
		tr.onChange(tk)
		if tk.BundleID == x.BundleID && tk.State == TaskInstalling {
			onceX.Do(func() { close(xInstalling) })
		}
	}
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
			if app.BundleID != x.BundleID {
				// x installs first; the other two only fetch once it is.
				select {
				case <-xInstalling:
				case <-time.After(3 * time.Second):
					return nil, errors.New("x never started installing")
				}
			}
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
		verify: func(dl *update.Downloaded, app model.InstalledApp, _ update.Options) (*update.Prepared, error) {
			if app.BundleID != x.BundleID {
				// Hold the verify lane until both later apps are queued for
				// verification, so both are ready before x finishes installing
				// regardless of which one the lane picked first.
				want := 0
				for _, tk := range qTasksFromTracker(tr) {
					if (tk.BundleID == a.BundleID || tk.BundleID == b.BundleID) && tk.State == TaskVerifying {
						want++
					}
				}
				if want < 2 {
					select {
					case <-bothVerifying:
					case <-time.After(3 * time.Second):
					}
				}
			}
			return &update.Prepared{Candidate: dl.Candidate, StagedPath: "/fake/staged/" + app.BundleID, Report: &verify.Report{OK: true}}, nil
		},
		install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
			mu.Lock()
			order = append(order, req.BundleID)
			mu.Unlock()
			if req.BundleID == x.BundleID {
				<-releaseX
			}
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	// Close bothVerifying as soon as both a and b report verifying.
	prev := onChange
	q := e.NewQueue(QueueOptions{OnChange: func(tk QueueTask) {
		prev(tk)
		if tk.BundleID != a.BundleID && tk.BundleID != b.BundleID {
			return
		}
		n := 0
		for _, s := range qTasksFromTracker(tr) {
			if (s.BundleID == a.BundleID || s.BundleID == b.BundleID) && s.State == TaskVerifying {
				n++
			}
		}
		if n == 2 {
			onceV.Do(func() { close(bothVerifying) })
		}
	}})
	q.Enqueue(apps)
	q.Start()
	waitTaskState(t, q, x.BundleID, TaskInstalling)
	// Both later apps verify and line up while x is still installing.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if taskState(q, a.BundleID) == TaskReady && taskState(q, b.BundleID) == TaskReady {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("later apps never reached ready: a=%s b=%s", taskState(q, a.BundleID), taskState(q, b.BundleID))
		}
		time.Sleep(time.Millisecond)
	}
	// While x installs, a is second in line and b third (enqueue order).
	if tk := queueTaskSnapshot(q, a.BundleID); tk.Position != 2 {
		t.Errorf("a position while x installs = %d, want 2", tk.Position)
	}
	if tk := queueTaskSnapshot(q, b.BundleID); tk.Position != 3 {
		t.Errorf("b position while x installs = %d, want 3", tk.Position)
	}
	close(releaseX)
	q.Wait()
	// Once a is picked, b moves up to first place.
	if !tr.sawAt(b.BundleID, TaskReady, 1) {
		tr.mu.Lock()
		t.Logf("b snapshots: %+v", tr.snaps[b.BundleID])
		tr.mu.Unlock()
		t.Error("b never reported ready at position 1 after a was picked")
	}
	mu.Lock()
	defer mu.Unlock()
	wantOrder := []string{x.BundleID, a.BundleID, b.BundleID}
	if len(order) != 3 || order[0] != wantOrder[0] || order[1] != wantOrder[1] || order[2] != wantOrder[2] {
		t.Errorf("install order = %v, want %v", order, wantOrder)
	}
}

// qTasksFromTracker reconstructs the latest snapshot per bundle id that the
// tracker saw.
func qTasksFromTracker(tr *tracker) []QueueTask {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := make([]QueueTask, 0, len(tr.snaps))
	for _, list := range tr.snaps {
		if len(list) > 0 {
			out = append(out, list[len(list)-1])
		}
	}
	return out
}

// sawAt reports whether a snapshot of id was seen in state st at position pos.
func (tr *tracker) sawAt(id string, st TaskState, pos int) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, s := range tr.snaps[id] {
		if s.State == st && s.Position == pos {
			return true
		}
	}
	return false
}

func queueTaskSnapshot(q QueueHandle, id string) QueueTask {
	for _, t := range q.Tasks() {
		if t.BundleID == id {
			return t
		}
	}
	return QueueTask{}
}

func TestQueuePauseAllAndResumeAll(t *testing.T) {
	e, apps := queueFixtures(t, 2)
	var attempts atomic.Int32
	release := make(chan struct{})
	tr := newTracker()
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Downloaded, error) {
			attempts.Add(1)
			opts.Download.Progress(500, 1000)
			select {
			case <-ctx.Done():
				return nil, context.Cause(ctx)
			case <-release:
			}
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
	})
	q := e.NewQueue(QueueOptions{OnChange: tr.onChange})
	q.Enqueue(apps)
	q.Start()
	for _, app := range apps {
		waitTaskState(t, q, app.BundleID, TaskDownloading)
	}
	q.PauseAll()
	for _, app := range apps {
		waitTaskState(t, q, app.BundleID, TaskPaused)
	}
	for _, tk := range q.Tasks() {
		if tk.Done != 500 || tk.Total != 1000 {
			t.Errorf("%s paused at %d/%d, want 500/1000 kept", tk.BundleID, tk.Done, tk.Total)
		}
	}
	// Paused tasks do not start again on their own.
	time.Sleep(20 * time.Millisecond)
	if got := attempts.Load(); got != 2 {
		t.Errorf("download attempts while paused = %d, want 2", got)
	}
	q.ResumeAll()
	for _, app := range apps {
		waitTaskState(t, q, app.BundleID, TaskDownloading)
	}
	close(release)
	q.Wait()
	if got := attempts.Load(); got != 4 {
		t.Errorf("download attempts after resume = %d, want 4", got)
	}
	for _, tk := range q.Tasks() {
		if tk.State != TaskDone {
			t.Errorf("%s state = %s, want done", tk.BundleID, tk.State)
		}
	}
	for _, app := range apps {
		if !tr.saw(app.BundleID, TaskPausing) || !tr.saw(app.BundleID, TaskPaused) {
			t.Errorf("%s never reported pausing/paused", app.BundleID)
		}
	}
}

func TestQueuePauseAndResumeOneTask(t *testing.T) {
	e, apps := queueFixtures(t, 2)
	slow, fast := apps[0], apps[1]
	var slowAttempts atomic.Int32
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Downloaded, error) {
			if app.BundleID == slow.BundleID {
				if slowAttempts.Add(1) == 1 {
					opts.Download.Progress(250, 1000)
					<-ctx.Done()
					return nil, context.Cause(ctx)
				}
			}
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
	})
	q := e.NewQueue(QueueOptions{})
	q.Enqueue(apps)
	q.Start()
	waitTaskState(t, q, slow.BundleID, TaskDownloading)
	if !q.Pause(slow.BundleID) {
		t.Fatal("Pause(slow) returned false")
	}
	waitTaskState(t, q, slow.BundleID, TaskPaused)
	if tk := queueTaskSnapshot(q, slow.BundleID); tk.Done != 250 || tk.Total != 1000 {
		t.Errorf("paused at %d/%d, want 250/1000", tk.Done, tk.Total)
	}
	// The other app is not held up by the pause.
	waitTaskState(t, q, fast.BundleID, TaskDone)
	if q.Pause(fast.BundleID) {
		t.Error("Pause on a finished task returned true")
	}
	if !q.Resume(slow.BundleID) {
		t.Fatal("Resume(slow) returned false")
	}
	q.Wait()
	if slowAttempts.Load() != 2 {
		t.Errorf("slow download attempts = %d, want 2", slowAttempts.Load())
	}
	if tk := queueTaskSnapshot(q, slow.BundleID); tk.State != TaskDone {
		t.Errorf("slow state = %s, want done", tk.State)
	}
}

func TestQueueCancelOneAndCancelAll(t *testing.T) {
	t.Run("cancel a downloading task keeps the rest going", func(t *testing.T) {
		e, apps := queueFixtures(t, 2)
		useQueueSeams(t, queueSeams{
			download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
				if app.BundleID == apps[0].BundleID {
					<-ctx.Done()
					return nil, context.Cause(ctx)
				}
				return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
			},
		})
		q := e.NewQueue(QueueOptions{})
		q.Enqueue(apps)
		q.Start()
		waitTaskState(t, q, apps[0].BundleID, TaskDownloading)
		if !q.Cancel(apps[0].BundleID) {
			t.Fatal("Cancel returned false")
		}
		waitTaskState(t, q, apps[0].BundleID, TaskCanceled)
		q.Wait()
		if tk := queueTaskSnapshot(q, apps[0].BundleID); tk.State != TaskCanceled {
			t.Errorf("canceled task state = %s", tk.State)
		}
		if tk := queueTaskSnapshot(q, apps[1].BundleID); tk.State != TaskDone {
			t.Errorf("other task state = %s, want done", tk.State)
		}
	})

	t.Run("cancel a verified task removes its staged copy and skips installing it", func(t *testing.T) {
		e, apps := queueFixtures(t, 3) // x installing, a ready (canceled), b ready (installed)
		x, a, b := apps[0], apps[1], apps[2]
		releaseX := make(chan struct{})
		xInstalling := make(chan struct{})
		var onceX sync.Once
		var mu sync.Mutex
		installed := map[string]bool{}
		useQueueSeams(t, queueSeams{
			download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
				if app.BundleID != x.BundleID {
					select {
					case <-xInstalling:
					case <-time.After(3 * time.Second):
						return nil, errors.New("x never started installing")
					}
				}
				return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
			},
			install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
				mu.Lock()
				installed[req.BundleID] = true
				mu.Unlock()
				if req.BundleID == x.BundleID {
					<-releaseX
				}
				return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
			},
		})
		q := e.NewQueue(QueueOptions{OnChange: func(tk QueueTask) {
			if tk.BundleID == x.BundleID && tk.State == TaskInstalling {
				onceX.Do(func() { close(xInstalling) })
			}
		}})
		q.Enqueue(apps)
		q.Start()
		waitTaskState(t, q, x.BundleID, TaskInstalling)
		waitTaskState(t, q, a.BundleID, TaskReady)
		waitTaskState(t, q, b.BundleID, TaskReady)
		if !q.Cancel(a.BundleID) {
			t.Fatal("Cancel(ready task) returned false")
		}
		if taskState(q, a.BundleID) != TaskCanceled {
			t.Fatalf("a state = %s, want canceled immediately", taskState(q, a.BundleID))
		}
		// An install in flight cannot be canceled.
		if q.Cancel(x.BundleID) {
			t.Error("Cancel on an installing task returned true")
		}
		close(releaseX)
		q.Wait()
		mu.Lock()
		defer mu.Unlock()
		if installed[a.BundleID] {
			t.Error("a canceled ready task was still installed")
		}
		if !installed[x.BundleID] || !installed[b.BundleID] {
			t.Errorf("installed = %v, want x and b", installed)
		}
	})

	t.Run("cancel all lets the install in flight finish", func(t *testing.T) {
		e, apps := queueFixtures(t, 3)
		releaseX := make(chan struct{})
		useQueueSeams(t, queueSeams{
			download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
				if app.BundleID != apps[0].BundleID {
					<-ctx.Done()
					return nil, context.Cause(ctx)
				}
				return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
			},
			install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
				<-releaseX
				return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
			},
		})
		q := e.NewQueue(QueueOptions{})
		q.Enqueue(apps)
		q.Start()
		waitTaskState(t, q, apps[0].BundleID, TaskInstalling)
		waitTaskState(t, q, apps[1].BundleID, TaskDownloading)
		q.CancelAll()
		waitTaskState(t, q, apps[1].BundleID, TaskCanceled)
		waitTaskState(t, q, apps[2].BundleID, TaskCanceled)
		if taskState(q, apps[0].BundleID) != TaskInstalling {
			t.Errorf("install in flight state = %s, want installing", taskState(q, apps[0].BundleID))
		}
		// Starting the queue again after cancel all adds nothing.
		if n := q.Enqueue(apps[:1]); n != 0 {
			t.Errorf("Enqueue after start = %d, want 0", n)
		}
		close(releaseX)
		q.Wait()
		if taskState(q, apps[0].BundleID) != TaskDone {
			t.Errorf("install in flight finished as %s, want done", taskState(q, apps[0].BundleID))
		}
	})
}

func TestQueueAdhocConfirmInstallsWaitingTask(t *testing.T) {
	e, apps := queueFixtures(t, 1)
	app := apps[0]
	refusal := &verify.Report{OK: false, Checks: []verify.Check{
		{Name: "bundle_id", Status: verify.StatusPass, Detail: app.BundleID},
		{Name: "identity", Status: verify.StatusFail, Detail: testAdhocRefusal},
	}}
	oldReverify := upgradeReverify
	t.Cleanup(func() { upgradeReverify = oldReverify })
	var reverifyAllow atomic.Bool
	var reverifyCalls atomic.Int32
	upgradeReverify = func(p *update.Prepared, _ model.InstalledApp, _ string, allow bool) *verify.Report {
		reverifyCalls.Add(1)
		reverifyAllow.Store(allow)
		return &verify.Report{OK: true}
	}
	var installCalls atomic.Int32
	var staged string
	useQueueSeams(t, queueSeams{
		verify: func(dl *update.Downloaded, _ model.InstalledApp, _ update.Options) (*update.Prepared, error) {
			return &update.Prepared{Candidate: dl.Candidate, StagedPath: "/fake/staged/" + app.BundleID, Report: refusal}, update.ErrVerificationFailed
		},
		install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
			installCalls.Add(1)
			staged = req.StagedPath
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	q := e.NewQueue(QueueOptions{})
	q.Enqueue(apps)
	q.Start()
	waitTaskState(t, q, app.BundleID, TaskWaitingConfirm)
	if tk := queueTaskSnapshot(q, app.BundleID); tk.Checks == nil || !tk.Checks.AdHocIdentityRefusal() {
		t.Fatalf("waiting task checks = %+v", tk.Checks)
	}
	if installCalls.Load() != 0 {
		t.Fatal("installed before confirmation")
	}
	if !q.Confirm(app.BundleID) {
		t.Fatal("Confirm returned false")
	}
	q.Wait()
	if tk := queueTaskSnapshot(q, app.BundleID); tk.State != TaskDone {
		t.Errorf("state = %s, want done (err %q)", tk.State, tk.Error)
	}
	if !reverifyAllow.Load() || reverifyCalls.Load() != 1 {
		t.Errorf("reverify calls = %d allow = %v, want 1 / true", reverifyCalls.Load(), reverifyAllow.Load())
	}
	if installCalls.Load() != 1 || staged != "/fake/staged/"+app.BundleID {
		t.Errorf("install calls = %d staged = %q", installCalls.Load(), staged)
	}
}

func TestQueueAdhocConfirmCanStillFailVerification(t *testing.T) {
	e, apps := queueFixtures(t, 1)
	app := apps[0]
	refusal := &verify.Report{OK: false, Checks: []verify.Check{
		{Name: "identity", Status: verify.StatusFail, Detail: testAdhocRefusal},
	}}
	oldReverify := upgradeReverify
	t.Cleanup(func() { upgradeReverify = oldReverify })
	upgradeReverify = func(p *update.Prepared, _ model.InstalledApp, _ string, _ bool) *verify.Report {
		return &verify.Report{OK: false, Checks: []verify.Check{{Name: "identity", Status: verify.StatusFail, Detail: testAdhocRefusal}}}
	}
	var installCalls atomic.Int32
	useQueueSeams(t, queueSeams{
		verify: func(dl *update.Downloaded, _ model.InstalledApp, _ update.Options) (*update.Prepared, error) {
			return &update.Prepared{Candidate: dl.Candidate, StagedPath: "/fake/staged/" + app.BundleID, Report: refusal}, update.ErrVerificationFailed
		},
		install: func(_ context.Context, _ install.Request) (*install.Outcome, error) {
			installCalls.Add(1)
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	q := e.NewQueue(QueueOptions{})
	q.Enqueue(apps)
	q.Start()
	waitTaskState(t, q, app.BundleID, TaskWaitingConfirm)
	if !q.Confirm(app.BundleID) {
		t.Fatal("Confirm returned false")
	}
	q.Wait()
	tk := queueTaskSnapshot(q, app.BundleID)
	if tk.State != TaskFailed || tk.Error == "" {
		t.Errorf("state = %s err = %q, want failed with a message", tk.State, tk.Error)
	}
	if installCalls.Load() != 0 {
		t.Error("install ran after the confirm re-verification failed")
	}
}

func TestQueueUpToDateSkippedAndHandoff(t *testing.T) {
	e, apps := queueFixtures(t, 3)
	upToDate, skipped, handoff := apps[0], apps[1], apps[2]

	// up to date: a successful check without a candidate.
	if err := e.Store.SaveCheckSuccess(upToDate.BundleID, appVersionKey(upToDate), "1.0", model.SourceGitHub, nil, queueNow); err != nil {
		t.Fatal(err)
	}
	// skipped: a candidate the user skipped.
	if _, err := e.Skip(skipped.BundleID); err != nil {
		t.Fatal(err)
	}
	// handoff: an App Store candidate Farrier does not install itself.
	storeCand := model.UpdateCandidate{
		Version: "2.0.0", ShortVersion: "2.0.0", Source: model.SourceAppStore,
		DownloadURL: "https://apps.apple.com/app/id42",
	}
	if err := e.Store.SaveCheckSuccess(handoff.BundleID, appVersionKey(handoff), "2.0.0", model.SourceAppStore, &storeCand, queueNow); err != nil {
		t.Fatal(err)
	}
	downloaded := atomic.Int32{}
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Downloaded, error) {
			downloaded.Add(1)
			return nil, errors.New("must not download")
		},
	})
	q := e.NewQueue(QueueOptions{})
	q.Enqueue(apps)
	q.Start()
	q.Wait()

	if n := downloaded.Load(); n != 0 {
		t.Errorf("downloads = %d, want 0", n)
	}
	if tk := queueTaskSnapshot(q, upToDate.BundleID); tk.State != TaskUpToDate {
		t.Errorf("up to date state = %s, want up_to_date", tk.State)
	}
	if tk := queueTaskSnapshot(q, skipped.BundleID); tk.State != TaskSkipped || tk.Error == "" || tk.To != "2.0.0" {
		t.Errorf("skipped = %+v", tk)
	}
	if tk := queueTaskSnapshot(q, handoff.BundleID); tk.State != TaskHandoff || tk.HandoffURL != storeCand.DownloadURL || tk.Error == "" {
		t.Errorf("handoff = %+v", tk)
	}
}

func TestQueueDefersInstallOfRunningApp(t *testing.T) {
	e, apps := queueFixtures(t, 3) // y first, x running, a not running
	y, x, a := apps[0], apps[1], apps[2]
	var mu sync.Mutex
	var order []string
	var waitPIDs = map[string]int{}
	releaseY := make(chan struct{})
	yInstalling := make(chan struct{})
	var onceY sync.Once
	useQueueSeams(t, queueSeams{
		pid: func(path string) int {
			if path == x.Path {
				return 4242
			}
			return 0
		},
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
			if app.BundleID != y.BundleID {
				select {
				case <-yInstalling:
				case <-time.After(3 * time.Second):
					return nil, errors.New("y never started installing")
				}
			}
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
		install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
			mu.Lock()
			order = append(order, req.BundleID)
			waitPIDs[req.BundleID] = req.WaitPID
			mu.Unlock()
			if req.BundleID == y.BundleID {
				<-releaseY
			}
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	readyA := make(chan struct{})
	readyX := make(chan struct{})
	var onceA, onceX sync.Once
	q := e.NewQueue(QueueOptions{OnChange: func(tk QueueTask) {
		if tk.BundleID == y.BundleID && tk.State == TaskInstalling {
			onceY.Do(func() { close(yInstalling) })
		}
		if tk.State != TaskReady {
			return
		}
		switch tk.BundleID {
		case a.BundleID:
			onceA.Do(func() { close(readyA) })
		case x.BundleID:
			onceX.Do(func() { close(readyX) })
		}
	}})
	q.Enqueue(apps)
	q.Start()
	waitTaskState(t, q, y.BundleID, TaskInstalling)
	for _, ch := range []chan struct{}{readyX, readyA} {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("apps never reached ready")
		}
	}
	close(releaseY)
	// x is still running: a goes first even though x was queued earlier.
	q.Wait()
	mu.Lock()
	defer mu.Unlock()
	want := []string{y.BundleID, a.BundleID, x.BundleID}
	if len(order) != 3 || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Errorf("install order = %v, want %v", order, want)
	}
	if waitPIDs[x.BundleID] != 4242 {
		t.Errorf("x WaitPID = %d, want 4242 (the helper waits for it)", waitPIDs[x.BundleID])
	}
	if waitPIDs[a.BundleID] != 0 {
		t.Errorf("a WaitPID = %d, want 0", waitPIDs[a.BundleID])
	}
}

func TestQueueInstallFailureAndHistory(t *testing.T) {
	e, apps := queueFixtures(t, 2)
	useQueueSeams(t, queueSeams{
		install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
			if req.BundleID == apps[1].BundleID {
				res := model.JobResult{Status: model.JobRolledBack, Error: "helper exited with status 1"}
				return &install.Outcome{Result: res}, nil
			}
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	q := e.NewQueue(QueueOptions{})
	q.Enqueue(apps)
	q.Start()
	q.Wait()
	if tk := queueTaskSnapshot(q, apps[1].BundleID); tk.State != TaskFailed || tk.Job == nil || tk.Job.Status != model.JobRolledBack || tk.Error == "" {
		t.Errorf("failed task = %+v", tk)
	}
	hist, err := e.Store.AllHistory(10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hist {
		if h.BundleID == apps[1].BundleID && h.Status == model.JobRolledBack && h.From == "1.0" && h.To == "2.0.0" {
			found = true
		}
	}
	if !found {
		t.Errorf("history = %+v, want a rolled_back entry for %s", hist, apps[1].BundleID)
	}
}

func TestQueueEmptyAndEnqueueRules(t *testing.T) {
	e, apps := queueFixtures(t, 1)
	q := e.NewQueue(QueueOptions{})
	if n := q.Enqueue([]model.InstalledApp{{Name: "No ID"}, {BundleID: SelfBundleID}}); n != 0 {
		t.Errorf("Enqueue invalid = %d, want 0", n)
	}
	if n := q.Enqueue(apps); n != 1 {
		t.Errorf("Enqueue = %d, want 1", n)
	}
	if n := q.Enqueue(apps); n != 0 {
		t.Errorf("duplicate Enqueue = %d, want 0", n)
	}
	empty := e.NewQueue(QueueOptions{})
	empty.Start()
	empty.Wait() // must return immediately on an empty queue
	if len(empty.Tasks()) != 0 {
		t.Errorf("empty tasks = %v", empty.Tasks())
	}
}

func TestQueueAcceptsEnqueueWhileRunning(t *testing.T) {
	e, apps := queueFixtures(t, 2)
	first := apps[0]
	second := apps[1]
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var once sync.Once
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, _ update.Options) (*update.Downloaded, error) {
			if app.BundleID == first.BundleID {
				once.Do(func() { close(firstStarted) })
				<-releaseFirst
			}
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
	})
	q := e.NewQueue(QueueOptions{Downloads: 1})
	q.Enqueue([]model.InstalledApp{first})
	q.Start()
	select {
	case <-firstStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("first download never started")
	}

	// Joining mid-flight works; joining twice or re-adding a queued app does not.
	if n := q.Enqueue([]model.InstalledApp{second}); n != 1 {
		t.Fatalf("Enqueue while running = %d, want 1", n)
	}
	if n := q.Enqueue([]model.InstalledApp{second, first}); n != 0 {
		t.Errorf("duplicate Enqueue while running = %d, want 0", n)
	}
	if got := taskState(q, second.BundleID); got != TaskQueued && got != TaskChecking {
		t.Errorf("second task state = %s, want queued/checking before the slot frees", got)
	}
	close(releaseFirst)
	q.Wait()

	for _, tk := range q.Tasks() {
		if tk.State != TaskDone {
			t.Errorf("%s state = %s, want done (err %q)", tk.BundleID, tk.State, tk.Error)
		}
	}
	// A finished queue accepts nothing more.
	if n := q.Enqueue(apps); n != 0 {
		t.Errorf("Enqueue after Wait = %d, want 0", n)
	}
}

// TestQueueSharesOneThreadBudgetAcrossDownloads pins the global thread cap:
// every task in a queue gets the same Budget sized to QueueOptions.Connections
// (not Downloads×Connections), so at most that many HTTP requests are in
// flight no matter how many apps download at the same time.
func TestQueueSharesOneThreadBudgetAcrossDownloads(t *testing.T) {
	e, apps := queueFixtures(t, 3)
	type taskOpts struct {
		id          string
		connections int
		budget      *download.Budget
	}
	var mu sync.Mutex
	var seen []taskOpts
	entered := make(chan struct{}, len(apps))
	release := make(chan struct{})
	useQueueSeams(t, queueSeams{
		download: func(ctx context.Context, app model.InstalledApp, cand model.UpdateCandidate, opts update.Options) (*update.Downloaded, error) {
			mu.Lock()
			seen = append(seen, taskOpts{app.BundleID, opts.Download.Connections, opts.Download.Budget})
			mu.Unlock()
			entered <- struct{}{}
			<-release
			return &update.Downloaded{Candidate: cand, ArchivePath: "/fake/" + app.BundleID, ArchiveSize: 1000, ArchiveSHA256: "aa"}, nil
		},
		verify: func(dl *update.Downloaded, app model.InstalledApp, _ update.Options) (*update.Prepared, error) {
			return &update.Prepared{Candidate: dl.Candidate, StagedPath: "/fake/staged/" + app.BundleID, Report: &verify.Report{OK: true}}, nil
		},
		install: func(_ context.Context, req install.Request) (*install.Outcome, error) {
			return &install.Outcome{Result: model.JobResult{Status: model.JobOK}}, nil
		},
	})
	q := e.NewQueue(QueueOptions{Downloads: 3, Connections: 4, OnChange: func(QueueTask) {}})
	if n := q.Enqueue(apps); n != 3 {
		t.Fatalf("Enqueue = %d, want 3", n)
	}
	q.Start()
	for range apps {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("not all downloads started")
		}
	}
	close(release)
	q.Wait()

	mu.Lock()
	got := append([]taskOpts(nil), seen...)
	mu.Unlock()
	if len(got) != len(apps) {
		t.Fatalf("download calls = %d, want %d", len(got), len(apps))
	}
	first := got[0]
	if first.connections != 4 {
		t.Errorf("per-task Connections = %d, want 4", first.connections)
	}
	if first.budget == nil {
		t.Fatal("queue download has no shared thread budget")
	}
	if first.budget.Capacity() != 4 {
		t.Errorf("shared thread budget capacity = %d, want 4 (the total thread setting, not downloads × threads)", first.budget.Capacity())
	}
	for _, s := range got[1:] {
		if s.budget != first.budget {
			t.Errorf("%s got a different budget; every download must share one total thread pool", s.id)
		}
		if s.connections != first.connections {
			t.Errorf("%s Connections = %d, want %d", s.id, s.connections, first.connections)
		}
	}
}
