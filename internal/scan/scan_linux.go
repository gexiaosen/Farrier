// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package scan

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/gexiaosen/farrier/internal/model"
)

// defaultRoots lists XDG desktop-entry folders and the usual places people
// keep AppImages, in precedence order (user entries win over system ones).
func defaultRoots() []string {
	home, _ := os.UserHomeDir()
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" && home != "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	var dirs []string
	add := func(p string) {
		if p == "" {
			return
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			dirs = append(dirs, p)
		}
	}
	if dataHome != "" {
		add(filepath.Join(dataHome, "applications"))
		add(filepath.Join(dataHome, "flatpak", "exports", "share", "applications"))
		add(filepath.Join(dataHome, "Applications"))
	}
	if home != "" {
		add(filepath.Join(home, "Applications"))
		add(filepath.Join(home, "AppImages"))
		add(filepath.Join(home, "bin"))
	}
	dirs = append(dirs, splitDataDirs()...)
	add("/var/lib/flatpak/exports/share/applications")
	add("/var/lib/snapd/desktop/applications")
	add("/opt")
	return uniqueExistingStrings(dirs)
}

func splitDataDirs() []string {
	raw := os.Getenv("XDG_DATA_DIRS")
	if raw == "" {
		raw = "/usr/local/share:/usr/share"
	}
	var out []string
	for _, d := range strings.Split(raw, ":") {
		d = strings.TrimSpace(d)
		if d != "" {
			out = append(out, filepath.Join(d, "applications"))
		}
	}
	return out
}

func uniqueExistingStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range in {
		p = filepath.Clean(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// scanRoots discovers .desktop entries and AppImages under roots. With no
// explicit roots it uses the XDG and AppImage defaults.
func scanRoots(roots []string) ([]model.InstalledApp, error) {
	if len(roots) == 0 {
		roots = defaultRoots()
	}
	desktopFiles, appImages := collectLinuxEntries(roots)
	s := &linuxScanner{
		claimed:  map[string]bool{},
		seenIDs:  map[string]bool{},
		packages: map[string]pkgInfo{},
	}
	apps := make([]model.InstalledApp, 0)
	for _, p := range desktopFiles {
		app, ok := s.inspectDesktop(p)
		if !ok {
			continue
		}
		if s.seenIDs[app.BundleID] {
			continue
		}
		s.seenIDs[app.BundleID] = true
		if app.Format == model.FormatAppImage {
			s.claimed[app.Path] = true
		}
		apps = append(apps, app)
	}
	for _, p := range appImages {
		rp, err := filepath.EvalSymlinks(p)
		if err != nil {
			rp = filepath.Clean(p)
		}
		if s.claimed[rp] || s.claimed[p] {
			continue
		}
		app, ok := s.inspectAppImage(p, "", "", "")
		if !ok || s.seenIDs[app.BundleID] {
			continue
		}
		s.seenIDs[app.BundleID] = true
		s.claimed[rp] = true
		apps = append(apps, app)
	}
	return apps, nil
}

// collectLinuxEntries walks roots in precedence order, keeping the order
// within each root sorted. Symlinked directories are not followed.
func collectLinuxEntries(roots []string) (desktopFiles, appImages []string) {
	for _, root := range roots {
		fi, err := os.Stat(root)
		if err != nil {
			continue
		}
		if !fi.IsDir() {
			if isDesktopFile(root) {
				desktopFiles = append(desktopFiles, root)
			} else if isAppImageName(root) {
				if resolved, rerr := filepath.EvalSymlinks(root); rerr == nil {
					root = resolved
				}
				appImages = append(appImages, root)
			}
			continue
		}
		var df, ai []string
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if path != root && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				rel, rerr := filepath.Rel(root, path)
				if rerr == nil && rel != "." && strings.Count(rel, string(filepath.Separator)) >= 3 {
					return filepath.SkipDir
				}
				return nil
			}
			if isDesktopFile(path) {
				df = append(df, path)
			} else if isAppImageName(path) {
				if resolved, rerr := filepath.EvalSymlinks(path); rerr == nil {
					path = resolved
				}
				ai = append(ai, path)
			}
			return nil
		})
		sort.Strings(df)
		sort.Strings(ai)
		desktopFiles = append(desktopFiles, df...)
		appImages = append(appImages, ai...)
	}
	desktopFiles = uniqueStrings(desktopFiles)
	appImages = uniqueStrings(appImages)
	return desktopFiles, appImages
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func isDesktopFile(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".desktop")
}

func isAppImageName(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".AppImage")
}

type pkgInfo struct {
	manager string
	name    string
	version string
	known   bool
}

type linuxScanner struct {
	claimed  map[string]bool
	seenIDs  map[string]bool
	packages map[string]pkgInfo
}

// desktopFile is the subset of a freedesktop .desktop entry Farrier reads.
type desktopFile struct {
	Name       string
	Exec       string
	Icon       string
	Type       string
	NoDisplay  bool
	Hidden     bool
	FlatpakID  string
	AppVersion string
}

// parseDesktop reads the [Desktop Entry] group of a .desktop file. Actions
// and other groups are ignored.
func parseDesktop(path string) (desktopFile, bool) {
	f, err := os.Open(path)
	if err != nil {
		return desktopFile{}, false
	}
	defer f.Close()
	var d desktopFile
	inEntry := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "Name":
			d.Name = val
		case "Exec":
			d.Exec = val
		case "Icon":
			d.Icon = val
		case "Type":
			d.Type = val
		case "NoDisplay":
			d.NoDisplay = isTrue(val)
		case "Hidden":
			d.Hidden = isTrue(val)
		case "X-Flatpak":
			d.FlatpakID = val
		case "X-AppImage-Version":
			d.AppVersion = val
		}
	}
	return d, d.Name != "" && d.Exec != ""
}

func isTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes":
		return true
	}
	return false
}

// splitExec splits an Exec= value into arguments, honouring quotes and
// backslash escapes. Field codes serve as arguments only and stay harmlessly
// in the token list.
func splitExec(line string) []string {
	var (
		out     []string
		cur     strings.Builder
		quote   rune
		escaped bool
		inToken bool
	)
	flush := func() {
		if inToken {
			out = append(out, cur.String())
			cur.Reset()
			inToken = false
		}
	}
	for _, r := range line {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		switch {
		case r == '\\' && quote != '\'':
			escaped = true
			inToken = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			inToken = true
		case r == '"' || r == '\'':
			quote = r
			inToken = true
		case r == ' ' || r == '\t' || r == '\n':
			flush()
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	flush()
	return out
}

var fieldCodeRE = regexp.MustCompile(`%[fFuUdDnNickvm]`)

// execCommand extracts the executable from an Exec= line: it strips env and
// variable assignments, expands ~ and $HOME, and resolves bare names on PATH.
func execCommand(line string) (cmd string, rest []string) {
	tokens := splitExec(os.ExpandEnv(line))
	if len(tokens) == 0 {
		return "", nil
	}
	if strings.HasSuffix(tokens[0], "/env") || tokens[0] == "env" {
		tokens = tokens[1:]
	}
	for len(tokens) > 0 && strings.Contains(tokens[0], "=") && !strings.HasPrefix(tokens[0], "/") {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return "", nil
	}
	cmd = fieldCodeRE.ReplaceAllString(tokens[0], "")
	if cmd == "" {
		return "", nil
	}
	if strings.HasPrefix(cmd, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			cmd = filepath.Join(home, strings.TrimPrefix(cmd, "~/"))
		}
	}
	if !filepath.IsAbs(cmd) {
		if strings.ContainsRune(cmd, filepath.Separator) {
			if abs, err := filepath.Abs(cmd); err == nil {
				cmd = abs
			}
		} else if p, err := exec.LookPath(cmd); err == nil {
			cmd = p
		} else {
			return cmd, tokens[1:]
		}
	}
	return filepath.Clean(cmd), tokens[1:]
}

func desktopID(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func (s *linuxScanner) inspectDesktop(path string) (model.InstalledApp, bool) {
	d, ok := parseDesktop(path)
	if !ok || d.NoDisplay || d.Hidden || (d.Type != "" && d.Type != "Application") {
		return model.InstalledApp{}, false
	}
	cmd, _ := execCommand(d.Exec)
	cmdBase := strings.ToLower(filepath.Base(cmd))
	id := desktopID(path)
	if id == "" {
		return model.InstalledApp{}, false
	}

	// Flatpak and Snap own their updates; report them without treating the
	// executable as an AppImage or checking them directly.
	slashPath := filepath.ToSlash(path)
	if d.FlatpakID != "" || strings.Contains(slashPath, "/flatpak/exports/") || cmdBase == "flatpak" {
		return model.InstalledApp{
			BundleID:  id,
			Name:      d.Name,
			Path:      cmd,
			IconPath:  resolveIcon(d.Icon),
			ManagedBy: "Flatpak",
		}, true
	}
	if strings.Contains(slashPath, "/snapd/desktop/") || strings.HasPrefix(cmd, "/snap/") || cmdBase == "snap" {
		return model.InstalledApp{
			BundleID:  id,
			Name:      d.Name,
			Path:      cmd,
			IconPath:  resolveIcon(d.Icon),
			ManagedBy: "Snap",
		}, true
	}

	if isAppImageName(cmd) {
		return s.inspectAppImage(cmd, id, d.Name, d.Icon)
	}

	if cmd == "" {
		return model.InstalledApp{}, false
	}
	resolved := cmd
	if r, err := filepath.EvalSymlinks(cmd); err == nil {
		resolved = r
	}
	if _, err := os.Stat(resolved); err != nil {
		return model.InstalledApp{}, false
	}
	if mgr, pkg := s.packageOwner(cmd, resolved); mgr != "" {
		ver := ""
		if pkg != "" {
			ver = s.packageVersion(mgr, pkg)
		}
		return model.InstalledApp{
			BundleID:     id,
			Name:         d.Name,
			Path:         cmd,
			IconPath:     resolveIcon(d.Icon),
			ShortVersion: ver,
			ManagedBy:    mgr,
		}, true
	}
	// Unknown desktop executables that are not AppImages and not owned by a
	// package manager are outside Farrier's Linux update model for now.
	return model.InstalledApp{}, false
}

func (s *linuxScanner) packageOwner(cmd, resolved string) (manager, pkg string) {
	if _, ok := s.packages[resolved]; ok {
		pi := s.packages[resolved]
		return pi.manager, pi.name
	}
	pi := detectPackageOwner(cmd, resolved)
	s.packages[resolved] = pi
	return pi.manager, pi.name
}

func detectPackageOwner(cmd, resolved string) pkgInfo {
	if !isSystemExecutable(cmd) && !isSystemExecutable(resolved) {
		return pkgInfo{known: true}
	}
	if _, err := exec.LookPath("dpkg-query"); err == nil {
		for _, p := range uniqueStrings([]string{cmd, resolved}) {
			out, err := exec.Command("dpkg-query", "-S", p).Output()
			if err != nil {
				continue
			}
			line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
			if pkg, _, ok := strings.Cut(line, ":"); ok && pkg != "" {
				return pkgInfo{manager: "APT", name: strings.TrimSpace(pkg), known: true}
			}
		}
	}
	if _, err := exec.LookPath("rpm"); err == nil {
		for _, p := range uniqueStrings([]string{cmd, resolved}) {
			out, err := exec.Command("rpm", "-qf", "--qf", "%{NAME}", p).Output()
			if err != nil {
				continue
			}
			if name := strings.TrimSpace(string(out)); name != "" {
				return pkgInfo{manager: "RPM", name: name, known: true}
			}
		}
	}
	return pkgInfo{known: true}
}

func isSystemExecutable(p string) bool {
	for _, prefix := range []string{"/usr/", "/bin/", "/sbin/", "/lib/", "/opt/"} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func (s *linuxScanner) packageVersion(manager, pkg string) string {
	if pkg == "" {
		return ""
	}
	if pi, ok := s.packages["v:"+manager+":"+pkg]; ok {
		return pi.version
	}
	ver := ""
	switch manager {
	case "APT":
		if out, err := exec.Command("dpkg-query", "-W", "-f=${Version}", pkg).Output(); err == nil {
			ver = strings.TrimSpace(string(out))
		}
	case "RPM":
		if out, err := exec.Command("rpm", "-q", "--qf", "%{VERSION}", pkg).Output(); err == nil {
			ver = strings.TrimSpace(string(out))
		}
	}
	s.packages["v:"+manager+":"+pkg] = pkgInfo{version: ver, known: true}
	return ver
}

// inspectAppImage builds an InstalledApp for a single AppImage file. An
// explicit bundleID/name/icon come from a matching .desktop entry; without
// one they are derived from the filename.
func (s *linuxScanner) inspectAppImage(path, bundleID, name, icon string) (model.InstalledApp, bool) {
	if path == "" || !isAppImageName(path) {
		return model.InstalledApp{}, false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		resolved = filepath.Clean(path)
	}
	st, err := os.Stat(resolved)
	if err != nil || !st.Mode().IsRegular() {
		return model.InstalledApp{}, false
	}
	derivedName, derivedVersion := parseAppImageFilename(filepath.Base(resolved))
	if name == "" {
		name = derivedName
	}
	ver := derivedVersion
	if sc, ok := readSidecar(resolved); ok && sc.Version != "" {
		if sc.Size <= 0 || sc.Size == st.Size() {
			ver = sc.Version
			if bundleID == "" && sc.BundleID != "" {
				bundleID = sc.BundleID
			}
		}
	}
	if bundleID == "" {
		bundleID = "appimage." + slug(name)
	}
	return model.InstalledApp{
		BundleID:     bundleID,
		Name:         name,
		Path:         resolved,
		Format:       model.FormatAppImage,
		IconPath:     resolveIcon(icon),
		ShortVersion: ver,
	}, true
}

// inspectApp lets explicit scan roots find standalone AppImages. Desktop
// entries are handled by linuxScanner.inspectDesktop.
func inspectApp(path string) (model.InstalledApp, bool) {
	if !isAppImageName(path) {
		return model.InstalledApp{}, false
	}
	s := &linuxScanner{}
	return s.inspectAppImage(path, "", "", "")
}

// readBundle allows InspectBundle to read an AppImage file on Linux.
func readBundle(path string) (model.InstalledApp, bool) {
	if !isAppImageName(path) {
		return model.InstalledApp{}, false
	}
	s := &linuxScanner{}
	return s.inspectAppImage(path, "", "", "")
}

func readSidecar(appPath string) (appImageSidecar, bool) {
	data, err := os.ReadFile(sidecarPath(appPath))
	if err != nil {
		return appImageSidecar{}, false
	}
	var sc appImageSidecar
	if err := json.Unmarshal(data, &sc); err != nil || strings.TrimSpace(sc.Version) == "" {
		return appImageSidecar{}, false
	}
	return sc, true
}

var appImageVersionRE = regexp.MustCompile(`(?i)(?:^|[-_ .])v?(\d+(?:\.\d+){1,3})`)

// parseAppImageFilename derives a display name and version from a filename
// like "Demo-2.3.1-x86_64.AppImage".
func parseAppImageFilename(base string) (name, version string) {
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	all := appImageVersionRE.FindAllStringSubmatchIndex(stem, -1)
	if len(all) > 0 {
		last := all[len(all)-1]
		version = stem[last[2]:last[3]]
		// Strip the last version token and everything after it (arch,
		// revision, etc.) for the display name.
		stem = stem[:last[0]]
	}
	name = strings.Trim(stem, "-_. ")
	if name == "" {
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return name, version
}

func slug(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "app"
	}
	return out
}

// resolveIcon turns a .desktop Icon= value into a real PNG path when it can,
// searching the XDG icon themes and pixmaps directories.
func resolveIcon(icon string) string {
	icon = strings.TrimSpace(icon)
	if icon == "" {
		return ""
	}
	if filepath.IsAbs(icon) {
		if isPNGFile(icon) {
			return icon
		}
		return ""
	}
	icon = strings.TrimSuffix(icon, ".png")
	var bases []string
	if home, err := os.UserHomeDir(); err == nil {
		if dh := os.Getenv("XDG_DATA_HOME"); dh != "" {
			bases = append(bases, dh)
		} else {
			bases = append(bases, filepath.Join(home, ".local", "share"))
		}
		bases = append(bases, filepath.Join(home, ".local", "share", "flatpak", "exports", "share"))
	}
	raw := os.Getenv("XDG_DATA_DIRS")
	if raw == "" {
		raw = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(raw, ":") {
		if d = strings.TrimSpace(d); d != "" {
			bases = append(bases, d)
		}
	}
	bases = append(bases, "/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop")
	sizes := []string{"256x256", "128x128", "96x96", "64x64", "48x48", "32x32"}
	for _, base := range bases {
		for _, size := range sizes {
			p := filepath.Join(base, "icons", "hicolor", size, "apps", icon+".png")
			if isPNGFile(p) {
				return p
			}
		}
		for _, p := range []string{
			filepath.Join(base, "pixmaps", icon+".png"),
			filepath.Join(base, "icons", icon+".png"),
			filepath.Join(base, "icons", "hicolor", "scalable", "apps", icon+".png"),
		} {
			if isPNGFile(p) {
				return p
			}
		}
	}
	return ""
}

func isPNGFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}
