// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gexiaosen/farrier/internal/check"
	"github.com/gexiaosen/farrier/internal/download"
	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/update"
	"github.com/gexiaosen/farrier/internal/verify"
)

// Seams for tests: the real download and verification stay in place unless a
// test swaps them out.
var (
	queueDownload   = update.Download
	queueVerify     = update.Verify
	queueRunningPID = install.RunningPID
)

// defaultDownloadApps is how many apps download at the same time when
// QueueOptions.Downloads is zero, and MaxQueueDownloads is the most a queue
// accepts.
const (
	defaultDownloadApps = 3
	MaxQueueDownloads   = 8
)

// TaskState is where one upgrade in a queue stands.
type TaskState string

const (
	// TaskQueued: waiting for a download slot.
	TaskQueued TaskState = "queued"
	// TaskChecking: asking the update source and resolving the candidate.
	TaskChecking TaskState = "checking"
	// TaskDownloading: fetching the archive.
	TaskDownloading TaskState = "downloading"
	// TaskPausing: a pause was requested; the download stops at the next
	// byte boundary and keeps its partial file.
	TaskPausing TaskState = "pausing"
	// TaskPaused: paused; the partial download is kept for Resume.
	TaskPaused TaskState = "paused"
	// TaskVerifying: unpacking and running the verification chain.
	TaskVerifying TaskState = "verifying"
	// TaskReady: verified, waiting for its place in the install line;
	// QueueTask.Position says which place.
	TaskReady TaskState = "ready"
	// TaskWaitingConfirm: verification stopped at the ad-hoc identity gate;
	// Confirm installs it anyway.
	TaskWaitingConfirm TaskState = "waiting_confirm"
	// TaskInstalling: the helper is replacing the app.
	TaskInstalling TaskState = "installing"
	// TaskDone: installed.
	TaskDone TaskState = "done"
	// TaskFailed: stopped with an error.
	TaskFailed TaskState = "failed"
	// TaskCanceling: a cancel was requested; cleaning up.
	TaskCanceling TaskState = "canceling"
	// TaskCanceled: canceled by the user; nothing was changed.
	TaskCanceled TaskState = "canceled"
	// TaskUpToDate: the app is already the newest version.
	TaskUpToDate TaskState = "up_to_date"
	// TaskSkipped: the pending update was skipped by the user.
	TaskSkipped TaskState = "skipped"
	// TaskHandoff: the app is updated by an external manager (App Store,
	// winget, manual installer) and Farrier only reports where.
	TaskHandoff TaskState = "handoff"
)

// terminalState reports whether the task is finished for good.
func terminalState(st TaskState) bool {
	switch st {
	case TaskDone, TaskFailed, TaskCanceled, TaskUpToDate, TaskSkipped, TaskHandoff:
		return true
	}
	return false
}

// QueueTask is one app's place in a queue, as carried by
// QueueOptions.OnChange and QueueHandle.Tasks. Values are snapshots taken
// when something changed; they never alias the queue's live state.
type QueueTask struct {
	BundleID string
	Name     string
	From     string
	To       string
	State    TaskState
	// Revision grows with every reported snapshot of a task. Snapshots are
	// always fresh, but two goroutines may deliver them out of order; a
	// consumer that applies snapshots (a UI) drops any with a Revision not
	// above the last one it applied.
	Revision uint64
	// Position is the 1-based place in the install line while State is
	// TaskReady or TaskInstalling: 1 installs next (or is installing now).
	// Zero in every other state.
	Position   int
	Done       int64
	Total      int64
	Message    string // download URL while downloading
	PID        int    // running app's pid while installing, 0 when not running
	Checks     *verify.Report
	Prepared   *update.Prepared
	Job        *model.JobResult
	HandoffURL string
	Error      string
}

// QueueOptions configures one queue run.
type QueueOptions struct {
	// Relaunch, Wait and KeepBackups are passed to every install in the queue.
	Relaunch    bool
	Wait        time.Duration
	KeepBackups bool
	// Downloads is how many apps download at the same time; <= 0 means 3.
	Downloads int
	// Connections is the total number of parallel download connections
	// (threads) shared by every download in the queue; <= 0 means the
	// downloader default. One turns chunked downloads off. It is a global
	// cap for the whole queue, not a per-archive count: concurrent
	// downloads compete for the same pool of Connections requests.
	Connections int
	// OnChange, when set, is called as tasks start, progress and finish. It
	// is called from the queue's goroutines; a UI marshals to its main
	// thread. Snapshots are always fresh, so a repeated call is harmless.
	OnChange func(QueueTask)
}

// QueueHandle is the part of a queue the CLI and the UI drive: create one
// with Engine.NewQueue, fill it with Enqueue, then Start it.
type QueueHandle interface {
	// Enqueue appends apps to the queue, in install order. It can be called
	// before Start or while the queue is still running: an app added later
	// joins the install line at its tail and takes a download slot as soon as
	// one frees up. It returns how many were added: apps without a bundle id,
	// Farrier itself, duplicates, and a queue that has finished or is being
	// canceled are skipped.
	Enqueue(apps []model.InstalledApp) int
	// Start begins scheduling downloads, verification and installs and
	// returns immediately.
	Start()
	// Wait blocks until every task reached a terminal state.
	Wait()
	// Tasks returns a snapshot of every task in enqueue order.
	Tasks() []QueueTask
	// Pause pauses one task: a queued task waits, a downloading task stops
	// at the next byte boundary and keeps its partial file. It reports
	// whether the task could be paused; installing cannot.
	Pause(bundleID string) bool
	// Resume continues one paused task, downloading from where it stopped.
	Resume(bundleID string) bool
	// Cancel cancels one task and removes its cached partial download. An
	// install already handed to the helper is not interrupted.
	Cancel(bundleID string) bool
	// Confirm lets a task waiting for the ad-hoc identity confirmation
	// install anyway, after re-running the verification chain with the
	// identity gate downgraded to a warning.
	Confirm(bundleID string) bool
	// PauseAll pauses every task that can pause and holds queued tasks and
	// ready installs until ResumeAll. An install in flight completes.
	PauseAll()
	// ResumeAll continues everything PauseAll paused.
	ResumeAll()
	// CancelAll cancels every task that has not started installing.
	CancelAll()
}

// NewQueue creates a queue for one batch of upgrades. Downloads run up to
// QueueOptions.Downloads apps at a time, verification runs one at a time and
// installs run strictly one after another in enqueue order.
func (e *Engine) NewQueue(opts QueueOptions) QueueHandle { return newQueue(e, opts) }

// queue is the running implementation of QueueHandle.
type queue struct {
	e    *Engine
	opts QueueOptions

	mu       sync.Mutex
	tasks    []*queueTask
	byID     map[string]*queueTask
	started  bool
	finished bool
	doneCh   chan struct{}
	pending  int // tasks not yet in a terminal state

	dlActive      int
	downloadLimit int
	connections   int // total threads shared by all downloads (the budget size)
	budget        *download.Budget

	verifyBusy  bool
	installBusy bool
	pausedAll   bool
	cancelAll   bool

	rev uint64 // last QueueTask.Revision handed out
}

// queueTask is one app's mutable state inside a queue. Every field is
// guarded by queue.mu; a worker takes a snapshot under the lock when it
// starts and reports changes through q.set / q.update.
type queueTask struct {
	app  model.InstalledApp
	from string
	to   string
	ver  string // cand.Version: key of the per-version cache folders

	state      TaskState
	done       int64
	total      int64
	message    string
	pid        int
	checks     *verify.Report
	prepared   *update.Prepared
	job        *model.JobResult
	handoffURL string
	errMsg     string

	cand   *model.UpdateCandidate
	helper string
	dl     *update.Downloaded

	ctx       context.Context
	cancel    context.CancelCauseFunc
	pauseReq  bool // Pause asked for this task individually
	cancelReq bool // Cancel asked while verifying: the worker finishes it
	verifying bool // a verify worker is unpacking this task now
	confirm   bool // the current verify pass is the explicit ad-hoc confirm
}

func newQueue(e *Engine, opts QueueOptions) *queue {
	dl := opts.Downloads
	if dl <= 0 {
		dl = defaultDownloadApps
	}
	if dl > MaxQueueDownloads {
		dl = MaxQueueDownloads
	}
	conn := opts.Connections
	if conn <= 0 {
		conn = download.DefaultConnections
	}
	if conn > download.MaxConnections {
		conn = download.MaxConnections
	}
	return &queue{
		e:             e,
		opts:          opts,
		byID:          map[string]*queueTask{},
		doneCh:        make(chan struct{}),
		downloadLimit: dl,
		connections:   conn,
		// One shared budget of Connections tokens across every task: the
		// total number of in-flight HTTP requests never exceeds the
		// setting, however many apps download at once.
		budget: download.NewBudget(conn),
	}
}

// Enqueue appends apps to the queue in install order. See QueueHandle.
func (q *queue) Enqueue(apps []model.InstalledApp) int {
	q.mu.Lock()
	if q.finished || q.cancelAll {
		q.mu.Unlock()
		return 0
	}
	added := 0
	for _, app := range apps {
		if app.BundleID == "" || isSelfBundleID(app.BundleID) {
			continue
		}
		if _, dup := q.byID[app.BundleID]; dup {
			continue
		}
		t := &queueTask{app: app, state: TaskQueued, from: displayVersion(app)}
		q.tasks = append(q.tasks, t)
		q.byID[app.BundleID] = t
		q.pending++
		added++
	}
	started := q.started
	q.mu.Unlock()
	if added > 0 && started {
		// The queue is already running: give the new task a download slot
		// when one is free and put it on screen as queued.
		q.schedule()
	}
	return added
}

// Start begins scheduling and returns immediately. See QueueHandle.
func (q *queue) Start() {
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return
	}
	q.started = true
	if q.pending == 0 {
		q.finished = true
		close(q.doneCh)
		q.mu.Unlock()
		return
	}
	q.mu.Unlock()
	q.schedule()
}

// Wait blocks until every task reached a terminal state.
func (q *queue) Wait() { <-q.doneCh }

// Tasks returns a snapshot of every task in enqueue order.
func (q *queue) Tasks() []QueueTask {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]QueueTask, 0, len(q.tasks))
	for _, t := range q.tasks {
		out = append(out, q.snapshotLocked(t))
	}
	return out
}

// Pause pauses one task. See QueueHandle.
func (q *queue) Pause(bundleID string) bool {
	q.mu.Lock()
	t := q.byID[bundleID]
	if t == nil || q.cancelAll {
		q.mu.Unlock()
		return false
	}
	switch t.state {
	case TaskQueued:
		t.state = TaskPaused
		q.mu.Unlock()
		q.emit(t)
		return true
	case TaskChecking, TaskDownloading:
		t.state = TaskPausing
		t.pauseReq = true
		cancel := t.cancel
		q.mu.Unlock()
		q.emit(t)
		if cancel != nil {
			cancel(ErrPaused)
		}
		return true
	}
	q.mu.Unlock()
	return false
}

// Resume continues one paused task. See QueueHandle.
func (q *queue) Resume(bundleID string) bool {
	q.mu.Lock()
	t := q.byID[bundleID]
	if t == nil || q.cancelAll || q.pausedAll || t.state != TaskPaused {
		q.mu.Unlock()
		return false
	}
	t.state = TaskQueued
	t.pauseReq = false
	q.mu.Unlock()
	q.emit(t)
	q.schedule()
	return true
}

// Confirm starts the explicit ad-hoc install of a task waiting for it.
func (q *queue) Confirm(bundleID string) bool {
	q.mu.Lock()
	t := q.byID[bundleID]
	if t == nil || t.state != TaskWaitingConfirm || q.cancelAll || t.prepared == nil {
		q.mu.Unlock()
		return false
	}
	prepared, app := t.prepared, t.app
	t.confirm = true
	t.state = TaskVerifying
	q.mu.Unlock()
	q.emit(t)
	go q.runConfirm(t, prepared, app)
	return true
}

// Cancel cancels one task. See QueueHandle.
func (q *queue) Cancel(bundleID string) bool {
	q.mu.Lock()
	t := q.byID[bundleID]
	if t == nil || q.cancelAll || terminalState(t.state) || t.state == TaskInstalling || t.state == TaskCanceling {
		q.mu.Unlock()
		return false
	}
	changed, cancel, cleanup := q.cancelLocked(t)
	q.mu.Unlock()
	if !changed {
		return false
	}
	q.emit(t)
	if cancel != nil {
		cancel(context.Canceled)
	}
	if cleanup != nil {
		cleanup()
	}
	q.schedule()
	return true
}

// PauseAll pauses every task that can pause and holds queued tasks and ready
// installs until ResumeAll. See QueueHandle.
func (q *queue) PauseAll() {
	q.mu.Lock()
	if !q.started || q.finished || q.cancelAll || q.pausedAll {
		q.mu.Unlock()
		return
	}
	q.pausedAll = true
	var changed []*queueTask
	var cancels []context.CancelCauseFunc
	for _, t := range q.tasks {
		switch t.state {
		case TaskQueued:
			t.state = TaskPaused
			changed = append(changed, t)
		case TaskChecking, TaskDownloading:
			t.state = TaskPausing
			changed = append(changed, t)
			if t.cancel != nil {
				cancels = append(cancels, t.cancel)
			}
		}
	}
	q.mu.Unlock()
	for _, t := range changed {
		q.emit(t)
	}
	for _, c := range cancels {
		c(ErrPaused)
	}
}

// ResumeAll continues everything PauseAll paused.
func (q *queue) ResumeAll() {
	q.mu.Lock()
	if !q.started || q.finished || q.cancelAll {
		q.mu.Unlock()
		return
	}
	q.pausedAll = false
	var changed []*queueTask
	for _, t := range q.tasks {
		if t.state == TaskPaused {
			t.state = TaskQueued
			t.pauseReq = false
			changed = append(changed, t)
		}
	}
	q.mu.Unlock()
	for _, t := range changed {
		q.emit(t)
	}
	q.schedule()
}

// CancelAll cancels every task that has not started installing.
func (q *queue) CancelAll() {
	q.mu.Lock()
	if !q.started || q.finished || q.cancelAll {
		q.mu.Unlock()
		return
	}
	q.cancelAll = true
	q.pausedAll = false
	var changed []*queueTask
	var cancels []context.CancelCauseFunc
	var cleanups []func()
	for _, t := range q.tasks {
		if c, cancel, cleanup := q.cancelLocked(t); c {
			changed = append(changed, t)
			if cancel != nil {
				cancels = append(cancels, cancel)
			}
			if cleanup != nil {
				cleanups = append(cleanups, cleanup)
			}
		}
	}
	q.mu.Unlock()
	for _, t := range changed {
		q.emit(t)
	}
	for _, c := range cancels {
		c(context.Canceled)
	}
	for _, f := range cleanups {
		f()
	}
	q.schedule()
}

// cancelLocked moves one task towards cancellation. A nil cancel means the
// cancellation is immediate: the state is already final and cleanup (when
// set) removes what was downloaded. With a cancel the worker unwinding the
// check or download finishes the cancellation itself.
func (q *queue) cancelLocked(t *queueTask) (changed bool, cancel context.CancelCauseFunc, cleanup func()) {
	switch t.state {
	case TaskQueued, TaskPaused:
		app, ver := t.app, t.ver
		t.state = TaskCanceled
		q.retireLocked(t)
		if ver != "" {
			cleanup = func() { cleanupDownloadDir(q.e.cacheRoot(), app.BundleID, ver) }
		}
		return true, nil, cleanup
	case TaskReady, TaskWaitingConfirm:
		app, ver, prepared := t.app, t.ver, t.prepared
		t.prepared = nil
		t.state = TaskCanceled
		q.retireLocked(t)
		if prepared != nil {
			cleanup = func() { prepared.Cleanup() }
		} else if ver != "" {
			cleanup = func() { cleanupDownloadDir(q.e.cacheRoot(), app.BundleID, ver) }
		}
		return true, nil, cleanup
	case TaskChecking, TaskDownloading:
		t.state = TaskCanceling
		return true, t.cancel, nil
	case TaskVerifying:
		t.state = TaskCanceling
		t.cancelReq = true
		return true, nil, nil
	}
	return false, nil, nil
}

// schedule launches whatever the pool sizes and the pause switches allow: a
// download worker for the next queued task, the verifier for a downloaded
// task, the installer for the next ready task. It is cheap to call after
// every state change.
func (q *queue) schedule() {
	q.mu.Lock()
	if !q.started || q.finished {
		q.mu.Unlock()
		return
	}
	var launches []func()
	var changed []*queueTask
	var cleanups []func()

	// Downloads: queued tasks fill free download slots.
	if !q.pausedAll && !q.cancelAll {
		for _, t := range q.tasks {
			if q.dlActive >= q.downloadLimit {
				break
			}
			if t.state != TaskQueued {
				continue
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			t.ctx, t.cancel = ctx, cancel
			t.state = TaskChecking
			q.dlActive++
			changed = append(changed, t)
			tt := t
			launches = append(launches, func() { q.runDownload(tt) })
		}
	}

	// Canceled while waiting for the verifier: nothing to unpack, finish it.
	for _, t := range q.tasks {
		if t.state == TaskCanceling && t.cancelReq && !t.verifying && !t.confirm {
			app, ver, prepared := t.app, t.ver, t.prepared
			t.prepared = nil
			t.state = TaskCanceled
			q.retireLocked(t)
			changed = append(changed, t)
			if prepared != nil {
				cleanups = append(cleanups, func() { prepared.Cleanup() })
			} else if ver != "" {
				cleanups = append(cleanups, func() { cleanupDownloadDir(q.e.cacheRoot(), app.BundleID, ver) })
			}
		}
	}

	// Verification: one at a time.
	if !q.verifyBusy && !q.cancelAll {
		for _, t := range q.tasks {
			if t.state == TaskVerifying && !t.confirm && !t.verifying {
				q.verifyBusy = true
				t.verifying = true
				tt := t
				launches = append(launches, func() { q.runVerify(tt) })
				break
			}
		}
	}

	// Installs: strictly one at a time, in enqueue order; held while the
	// queue is paused or being canceled.
	picked := false
	if !q.installBusy && !q.pausedAll && !q.cancelAll {
		if t := q.pickInstallLocked(); t != nil {
			q.installBusy = true
			t.state = TaskInstalling
			changed = append(changed, t)
			picked = true
			tt := t
			launches = append(launches, func() { q.runInstall(tt) })
		}
	}
	q.mu.Unlock()

	for _, t := range changed {
		q.emit(t)
	}
	for _, f := range cleanups {
		f()
	}
	for _, fn := range launches {
		go fn()
	}
	if picked || len(changed) > 0 {
		q.emitPositions()
	}
}

// pickInstallLocked chooses the next task to install: the first ready one in
// enqueue order whose app is not running. An app that is still running is
// deferred to the tail of the line so it does not hold the apps behind it;
// when every ready app is running the first one goes anyway and the helper
// waits for it to quit.
func (q *queue) pickInstallLocked() *queueTask {
	var first *queueTask
	for _, t := range q.tasks {
		if t.state != TaskReady {
			continue
		}
		if first == nil {
			first = t
		}
		if queueRunningPID(t.app.Path) == 0 {
			return t
		}
	}
	return first
}

// set moves t to st (running mutate first, under the queue lock) and reports
// the new snapshot. A task already in a terminal state is left alone: a
// worker returning late never overwrites a cancellation.
func (q *queue) set(t *queueTask, st TaskState, mutate func()) {
	q.mu.Lock()
	if terminalState(t.state) {
		q.mu.Unlock()
		return
	}
	if mutate != nil {
		mutate()
	}
	t.state = st
	if terminalState(st) {
		q.retireLocked(t)
	}
	q.mu.Unlock()
	q.emit(t)
	q.emitPositions()
}

// update changes fields of t without a state change and reports them.
func (q *queue) update(t *queueTask, mutate func()) {
	q.mu.Lock()
	if terminalState(t.state) {
		q.mu.Unlock()
		return
	}
	mutate()
	q.mu.Unlock()
	q.emit(t)
}

// retireLocked takes a task that just reached a terminal state out of the
// pending count and closes doneCh when it was the last one.
func (q *queue) retireLocked(t *queueTask) {
	q.pending--
	if q.pending <= 0 && !q.finished {
		q.finished = true
		close(q.doneCh)
	}
}

// snapshotLocked builds the reported snapshot of t and gives it the next
// revision.
func (q *queue) snapshotLocked(t *queueTask) QueueTask {
	q.rev++
	qt := QueueTask{
		Revision:   q.rev,
		BundleID:   t.app.BundleID,
		Name:       t.app.Name,
		From:       t.from,
		To:         t.to,
		State:      t.state,
		Done:       t.done,
		Total:      t.total,
		Message:    t.message,
		PID:        t.pid,
		Checks:     t.checks,
		Prepared:   t.prepared,
		Job:        t.job,
		HandoffURL: t.handoffURL,
		Error:      t.errMsg,
	}
	if t.state == TaskReady || t.state == TaskInstalling {
		qt.Position = q.positionLocked(t)
	}
	return qt
}

// positionLocked is the 1-based place of t in the install line. The line
// follows pickInstallLocked: tasks whose app is not running come first, in
// enqueue order, then the running apps deferred to the tail.
func (q *queue) positionLocked(t *queueTask) int {
	running := queueRunningPID(t.app.Path) != 0
	pos := 1
	for _, o := range q.tasks {
		if o == t {
			break
		}
		if o.state != TaskReady && o.state != TaskInstalling {
			continue
		}
		if o.state == TaskInstalling || running == (queueRunningPID(o.app.Path) != 0) {
			pos++
		}
	}
	return pos
}

// emit reports one task's fresh snapshot to OnChange.
func (q *queue) emit(t *queueTask) {
	cb := q.opts.OnChange
	if cb == nil {
		return
	}
	q.mu.Lock()
	snap := q.snapshotLocked(t)
	q.mu.Unlock()
	cb(snap)
}

// emitPositions refreshes the reported install-line positions after a task
// entered or left the line.
func (q *queue) emitPositions() {
	cb := q.opts.OnChange
	if cb == nil {
		return
	}
	q.mu.Lock()
	var snaps []QueueTask
	for _, t := range q.tasks {
		if t.state == TaskReady || t.state == TaskInstalling {
			snaps = append(snaps, q.snapshotLocked(t))
		}
	}
	q.mu.Unlock()
	for _, s := range snaps {
		cb(s)
	}
}

// queuePlan is what preparing a task resolved: the app as the store knows
// it, the candidate to download, the helper to install with and the client
// downloads use.
type queuePlan struct {
	app    model.InstalledApp
	cand   model.UpdateCandidate
	helper string
	client *http.Client
	from   string
	to     string
	ver    string // cand.Version: key of the per-version cache folders
}

// prepareTask refreshes the app from the store, asks its update source and
// resolves what to do next. It returns false when the task finished on the
// way (up to date, skipped, handoff, failed) or was interrupted; otherwise
// the plan is ready for the download.
func (q *queue) prepareTask(t *queueTask) (queuePlan, bool) {
	e := q.e
	ctx := t.ctx
	app := t.app
	if current, err := e.Store.Apps(); err == nil {
		for _, a := range current {
			if a.BundleID == app.BundleID {
				app = a
				break
			}
		}
	}
	// A fresh attempt supersedes any retained ad-hoc preparation for this app.
	e.discardPending(app.BundleID)

	fail := func(msg string) (queuePlan, bool) {
		q.set(t, TaskFailed, func() {
			t.app = app
			t.errMsg = msg
		})
		return queuePlan{}, false
	}
	if q.interrupted(t) {
		return queuePlan{}, false
	}
	gh, sourceClient, downloadClient := e.sourceSnapshot()
	checkOpts, err := e.checkOptions(gh, sourceClient)
	if err != nil {
		return fail(err.Error())
	}
	now := e.now()
	var results []check.Result
	if res, rec, ok := e.cachedCheck(app, now); ok {
		if err := e.Store.SaveCheckSuccess(app.BundleID, appVersionKey(app), rec.LatestVersion,
			model.SourceKind(rec.Source), res.Candidate, time.Unix(rec.CheckedAt, 0)); err != nil {
			return fail(err.Error())
		}
		results = []check.Result{res}
	} else {
		results = check.Run(ctx, []model.InstalledApp{app}, checkOpts)
		if q.interrupted(t) {
			return queuePlan{}, false
		}
		if len(results) > 0 {
			if results[0].Status == check.StatusError {
				_ = e.Store.SaveCheckError(results[0].App.BundleID, results[0].Source, results[0].Error, now)
			} else {
				_ = e.saveCheckSuccess(results[0], now)
			}
		}
	}
	if len(results) == 0 {
		return fail(fmt.Sprintf("%s has no update source", app.Name))
	}
	res := results[0]
	switch res.Status {
	case check.StatusError:
		return fail(res.Error)
	case check.StatusUpToDate:
		q.set(t, TaskUpToDate, func() { t.app = app })
		return queuePlan{}, false
	case check.StatusSkipped:
		q.set(t, TaskSkipped, func() {
			t.app = app
			t.to = res.Latest
			t.errMsg = fmt.Sprintf("%s %s is skipped (run `farrier skip %s --clear` to allow upgrading)", app.Name, res.Latest, app.Name)
		})
		return queuePlan{}, false
	}

	cand := *res.Candidate
	from, to := displayVersion(app), candidateVersion(cand)
	handoff := func(url, msg string) (queuePlan, bool) {
		q.set(t, TaskHandoff, func() {
			t.app, t.from, t.to = app, from, to
			t.handoffURL = url
			t.errMsg = msg
		})
		return queuePlan{}, false
	}
	if cand.Source == model.SourceAppStore {
		return handoff(cand.DownloadURL, fmt.Sprintf("%s 由 App Store 更新，请在 App Store 中完成", app.Name))
	}
	if cand.Source == model.SourceWinget {
		cmd := wingetCommandForCandidate(cand)
		return handoff(cand.DownloadURL, fmt.Sprintf("%s 由 winget 检查到更新，请在终端运行：%s", app.Name, cmd))
	}
	if app.Format == model.FormatWin32 && app.InstallKind != model.InstallKindMSI && app.InstallKind != model.InstallKindNSIS {
		msg := fmt.Sprintf("%s 暂不支持自动安装，请手动更新", app.Name)
		if strings.HasPrefix(strings.TrimSpace(cand.DownloadURL), "http") {
			msg = fmt.Sprintf("%s 是 Windows 安装程序，暂不支持自动安装，请前往下载页手动更新", app.Name)
		}
		return handoff(cand.DownloadURL, msg)
	}
	helper, err := upgradeFindHelper()
	if err != nil {
		return fail(err.Error())
	}
	q.update(t, func() {
		t.app, t.from, t.to, t.ver = app, from, to, cand.Version
		t.cand = &cand
		t.helper = helper
		t.message = cand.DownloadURL
		t.total = cand.Size
	})
	return queuePlan{app: app, cand: cand, helper: helper, client: downloadClient, from: from, to: to, ver: cand.Version}, true
}

// interrupted reports whether the task's context was paused or canceled and
// moves the task to the matching state.
func (q *queue) interrupted(t *queueTask) bool {
	ctx := t.ctx
	if ctx == nil || ctx.Err() == nil {
		return false
	}
	if errors.Is(context.Cause(ctx), ErrPaused) {
		q.mu.Lock()
		stillPaused := q.pausedAll || t.pauseReq
		if !stillPaused {
			// The pause was lifted while the download was winding down:
			// queue the task again instead of parking it.
			t.state = TaskQueued
			t.pauseReq = false
			q.mu.Unlock()
			q.emit(t)
			return true
		}
		q.mu.Unlock()
		q.set(t, TaskPaused, func() { t.pauseReq = false })
		return true
	}
	app, ver := t.app, t.ver
	q.set(t, TaskCanceled, nil)
	if ver != "" {
		cleanupDownloadDir(q.e.cacheRoot(), app.BundleID, ver)
	}
	return true
}

// beginDownload moves a task from checking to downloading, unless a pause or
// cancel already moved it on. It reports whether the download may start.
func (q *queue) beginDownload(t *queueTask) bool {
	q.mu.Lock()
	if t.state != TaskChecking {
		q.mu.Unlock()
		return false
	}
	t.state = TaskDownloading
	q.mu.Unlock()
	q.emit(t)
	return true
}

// runDownload drives one task from the check phase through the download. It
// runs in its own goroutine on one of the download slots.
func (q *queue) runDownload(t *queueTask) {
	defer func() {
		q.mu.Lock()
		q.dlActive--
		q.mu.Unlock()
		q.schedule()
	}()
	plan, ok := q.prepareTask(t)
	if !ok {
		return
	}
	if !q.beginDownload(t) {
		q.interrupted(t)
		return
	}
	e := q.e
	opts := update.Options{
		Dir:       e.cacheRoot(),
		OSVersion: e.OSVersion,
		Client:    plan.client,
		Download: download.Options{
			Connections: q.connections,
			Budget:      q.budget,
			Progress: func(done, total int64) {
				q.update(t, func() {
					t.done, t.total = done, total
				})
			},
		},
	}
	dl, err := queueDownload(t.ctx, plan.app, plan.cand, opts)
	if err != nil {
		if q.interrupted(t) {
			return
		}
		q.set(t, TaskFailed, func() { t.errMsg = err.Error() })
		return
	}
	q.set(t, TaskVerifying, func() { t.dl = dl })
}

// runVerify unpacks and verifies one downloaded archive. It runs alone: the
// verify lane processes one task at a time.
func (q *queue) runVerify(t *queueTask) {
	defer func() {
		q.mu.Lock()
		t.verifying = false
		q.verifyBusy = false
		q.mu.Unlock()
		q.schedule()
	}()
	e := q.e
	q.mu.Lock()
	dl, app, ver, prepared := t.dl, t.app, t.ver, t.prepared
	canceled := t.cancelReq
	q.mu.Unlock()
	if canceled {
		if prepared != nil {
			prepared.Cleanup()
		} else if ver != "" {
			cleanupDownloadDir(e.cacheRoot(), app.BundleID, ver)
		}
		q.set(t, TaskCanceled, nil)
		return
	}
	if dl == nil {
		q.set(t, TaskFailed, func() { t.errMsg = "verification: no downloaded archive" })
		return
	}
	p, err := queueVerify(dl, app, update.Options{Dir: e.cacheRoot(), OSVersion: e.OSVersion})

	q.mu.Lock()
	canceled = t.cancelReq
	q.mu.Unlock()
	if canceled {
		if p != nil {
			p.Cleanup()
		} else {
			cleanupDownloadDir(e.cacheRoot(), app.BundleID, ver)
		}
		q.set(t, TaskCanceled, nil)
		return
	}
	var report *verify.Report
	if p != nil {
		report = p.Report
	}
	if err != nil {
		if p != nil && report != nil && report.AdHocIdentityRefusal() {
			msg := "verification failed: " + failedChecks(report)
			q.set(t, TaskWaitingConfirm, func() {
				t.prepared = p
				t.checks = report
				t.errMsg = msg
			})
			return
		}
		msg := err.Error()
		if report != nil && !report.OK {
			msg = "verification failed: " + failedChecks(report)
		}
		if p != nil {
			p.Cleanup()
		} else {
			cleanupDownloadDir(e.cacheRoot(), app.BundleID, ver)
		}
		q.set(t, TaskFailed, func() {
			t.checks = report
			t.errMsg = msg
		})
		return
	}
	q.set(t, TaskReady, func() {
		t.prepared = p
		t.checks = p.Report
		t.errMsg = ""
	})
}

// runConfirm re-runs the verification chain with the identity gate
// downgraded to a warning, then lets the task join the install line.
func (q *queue) runConfirm(t *queueTask, prepared *update.Prepared, app model.InstalledApp) {
	defer func() {
		q.mu.Lock()
		t.confirm = false
		q.mu.Unlock()
		q.schedule()
	}()
	report := upgradeReverify(prepared, app, q.e.OSVersion, true)
	q.mu.Lock()
	canceled := t.cancelReq
	q.mu.Unlock()
	if canceled {
		prepared.Cleanup()
		q.set(t, TaskCanceled, nil)
		return
	}
	if report != nil && report.OK {
		q.set(t, TaskReady, func() {
			t.prepared = prepared
			t.checks = report
			t.errMsg = ""
		})
		return
	}
	msg := "verification failed: unknown failure"
	if report != nil && !report.OK {
		msg = "verification failed: " + failedChecks(report)
	}
	prepared.Cleanup()
	q.set(t, TaskFailed, func() {
		t.prepared = nil
		t.checks = report
		t.errMsg = msg
	})
}

// runInstall hands one verified staging copy to the helper. It runs alone:
// the install lane processes one task at a time.
func (q *queue) runInstall(t *queueTask) {
	defer func() {
		q.mu.Lock()
		q.installBusy = false
		q.mu.Unlock()
		q.schedule()
	}()
	e := q.e
	q.mu.Lock()
	app, prepared, helper, from, to := t.app, t.prepared, t.helper, t.from, t.to
	q.mu.Unlock()
	if prepared == nil || helper == "" {
		q.set(t, TaskFailed, func() { t.errMsg = "install: nothing staged" })
		return
	}

	pid := queueRunningPID(app.Path)
	q.update(t, func() { t.pid = pid })

	opts := UpgradeOptions{
		Relaunch:    q.opts.Relaunch,
		Wait:        q.opts.Wait,
		KeepBackups: q.opts.KeepBackups,
	}
	req := buildInstallRequest(app, prepared, helper, opts, pid, from)
	outcome, ierr := upgradeInstall(context.Background(), req)
	jobRes, errMsg, ok := e.finishInstall(app, prepared, from, to, opts.KeepBackups, outcome, ierr)
	if ok {
		q.set(t, TaskDone, func() {
			t.job = jobRes
			t.prepared = nil
		})
		return
	}
	q.set(t, TaskFailed, func() {
		t.job = jobRes
		t.prepared = nil
		t.errMsg = errMsg
	})
}
