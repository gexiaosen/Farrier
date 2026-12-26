// SPDX-License-Identifier: GPL-3.0-or-later

package model

// Job statuses written by farrier-helper into JobResult.Status and into the
// history table.
const (
	JobOK         = "ok"
	JobTimeout    = "timeout"
	JobRolledBack = "rolled_back"
	JobFailed     = "failed"
)

// Job tells farrier-helper which app to replace and where the pieces live.
// It is written by farrier as JSON and passed to the helper with --job.
type Job struct {
	JobID       string `json:"job_id"`
	BundleID    string `json:"bundle_id"`
	TargetPath  string `json:"target_path"` // installed app to replace
	StagedPath  string `json:"staged_path"` // verified new app, moved into place
	BackupPath  string `json:"backup_path"` // where the old app is kept
	WaitPID     int    `json:"wait_pid,omitempty"`
	WaitTimeout int    `json:"wait_timeout_seconds,omitempty"` // 0 = 30 s
	Relaunch    bool   `json:"relaunch"`
	ResultPath  string `json:"result_path"`
}

// JobResult is what farrier-helper writes back once a job has finished.
type JobResult struct {
	JobID      string `json:"job_id"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	Warning    string `json:"warning,omitempty"`
	RolledBack bool   `json:"rolled_back,omitempty"`
	Relaunched bool   `json:"relaunched,omitempty"`
	BackupPath string `json:"backup_path,omitempty"`
	At         int64  `json:"at"`
}
