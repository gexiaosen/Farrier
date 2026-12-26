// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"howett.net/plist"
)

// processRunning reports whether pid is alive and is the app at targetPath:
// its main executable (CFBundleExecutable) is what pid runs. A different
// process that happens to reuse the pid, or a helper nested inside the
// bundle, does not count.
func processRunning(pid int, targetPath string) bool {
	if pid <= 0 {
		return false
	}
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
	if err != nil {
		return false
	}
	comm := strings.TrimSpace(string(out))
	if comm == "" {
		return false
	}
	if exes := executableForms(targetPath); len(exes) > 0 {
		rc := resolve(comm)
		for _, exe := range exes {
			if rc == resolve(exe) {
				return true
			}
		}
		return false
	}
	// No readable Info.plist: fall back to "anything under Contents/MacOS".
	return pathUnder(comm, targetPath)
}

// RunningPID returns the pid of the running app at targetPath, or 0. Only
// the app's main executable counts, so helpers nested in the bundle
// (Contents/MacOS/FooServer.app/...) are not mistaken for the app. Both the
// given path and its symlink-resolved form are matched, because argv[0]
// keeps whatever path was used to launch the app.
func RunningPID(targetPath string) int {
	if exes := executableForms(targetPath); len(exes) > 0 {
		alts := make([]string, len(exes))
		for i, exe := range exes {
			alts[i] = regexp.QuoteMeta(exe) + "( |$)"
		}
		return pgrep(`^(` + strings.Join(alts, "|") + `)`)
	}
	var alts []string
	for _, p := range bothForms(targetPath) {
		alts = append(alts, regexp.QuoteMeta(p+string(filepath.Separator))+"Contents/MacOS/")
	}
	return pgrep(`^(` + strings.Join(alts, "|") + `)`)
}

func pgrep(pattern string) int {
	out, err := exec.Command("pgrep", "-f", pattern).Output()
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if pid, err := strconv.Atoi(strings.TrimSpace(line)); err == nil && pid > 0 {
			return pid
		}
	}
	return 0
}

// executableForms returns the app's main executable path, once for the
// given bundle path and once for its symlink-resolved form. It returns nil
// when the bundle has no readable CFBundleExecutable.
func executableForms(targetPath string) []string {
	data, err := os.ReadFile(filepath.Join(targetPath, "Contents", "Info.plist"))
	if err != nil {
		return nil
	}
	var info struct {
		Executable string `plist:"CFBundleExecutable"`
	}
	if _, err := plist.Unmarshal(data, &info); err != nil || info.Executable == "" {
		return nil
	}
	bases := bothForms(targetPath)
	out := make([]string, len(bases))
	for i, b := range bases {
		out[i] = filepath.Join(b, "Contents", "MacOS", info.Executable)
	}
	return out
}

// relaunch opens the freshly installed app again.
func relaunch(targetPath string) error {
	return exec.Command("open", "-a", targetPath).Run()
}

// detach puts the helper in its own session so it outlives farrier.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// pathUnder reports whether file (an executable path) lives inside dir.
// Both sides are symlink-resolved because macOS reports /private/var for
// paths created under /var.
func pathUnder(file, dir string) bool {
	file = resolve(file)
	dir = resolve(dir)
	return strings.HasPrefix(file, dir+string(filepath.Separator))
}

func resolve(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// bothForms returns p and its symlink-resolved form, deduplicated.
func bothForms(p string) []string {
	p = filepath.Clean(p)
	r := resolve(p)
	if r == p {
		return []string{p}
	}
	return []string{p, r}
}
