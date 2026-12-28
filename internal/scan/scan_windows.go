// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package scan

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/gexiaosen/farrier/internal/model"
)

// defaultRoots lists the folders where people keep portable single-file
// Windows executables. Registry-installed programs are discovered separately
// from the Uninstall keys and listed as managed (their installer owns them).
func defaultRoots() []string {
	home, _ := os.UserHomeDir()
	var candidates []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Programs"))
	}
	if home != "" {
		candidates = append(candidates, filepath.Join(home, "Apps"), filepath.Join(home, "PortableApps"))
	}
	var roots []string
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && fi.IsDir() {
			roots = append(roots, c)
		}
	}
	return roots
}

// scanRoots reads the Windows Uninstall registry (when no explicit roots are
// given) plus portable .exe files directly inside roots. A single broken
// registry key or unreadable file never fails the scan.
func scanRoots(roots []string) ([]model.InstalledApp, error) {
	explicit := len(roots) > 0
	if !explicit {
		roots = defaultRoots()
	}
	apps := make([]model.InstalledApp, 0)
	seen := map[string]bool{}
	if !explicit {
		shortcuts := scanStartMenuShortcuts()
		regApps := scanRegistry(shortcuts)
		targets := map[string]bool{}
		for _, a := range regApps {
			if seen[a.BundleID] {
				continue
			}
			seen[a.BundleID] = true
			if isExeName(a.Path) {
				targets[strings.ToLower(filepath.Clean(a.Path))] = true
			}
			apps = append(apps, a)
		}
		for _, sc := range shortcuts {
			if targets[strings.ToLower(filepath.Clean(sc.Target))] {
				continue
			}
			a, ok := appFromShortcut(sc)
			if !ok || seen[a.BundleID] {
				continue
			}
			seen[a.BundleID] = true
			targets[strings.ToLower(filepath.Clean(sc.Target))] = true
			apps = append(apps, a)
		}
	}
	for _, p := range collectPortableExes(roots) {
		a, ok := inspectExe(p)
		if !ok || seen[a.BundleID] {
			continue
		}
		seen[a.BundleID] = true
		apps = append(apps, a)
	}
	return apps, nil
}

// collectPortableExes lists .exe files directly inside each root (and the
// roots themselves when they point at one file). Portable apps live as one
// flat executable; nested helper/uninstaller binaries are not touched.
func collectPortableExes(roots []string) []string {
	var out []string
	for _, root := range roots {
		fi, err := os.Stat(root)
		if err != nil {
			continue
		}
		if !fi.IsDir() {
			if isPortableExeName(filepath.Base(root)) {
				out = append(out, root)
			}
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !isPortableExeName(e.Name()) {
				continue
			}
			out = append(out, filepath.Join(root, e.Name()))
		}
	}
	return out
}

func isExeName(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".exe")
}

func isPortableExeName(name string) bool {
	if !isExeName(name) || strings.HasPrefix(name, ".") {
		return false
	}
	lower := strings.ToLower(name)
	if lower == "farrier-helper.exe" || strings.HasPrefix(lower, "unins") ||
		strings.HasPrefix(lower, "uninstall") || strings.HasPrefix(lower, "setup") ||
		strings.HasPrefix(lower, "update") {
		return false
	}
	return true
}

// inspectApp and readBundle let explicit roots and post-install inspection
// read one portable Windows executable.
func inspectApp(path string) (model.InstalledApp, bool) { return inspectExe(path) }
func readBundle(path string) (model.InstalledApp, bool) { return inspectExe(path) }

func inspectExe(path string) (model.InstalledApp, bool) {
	if path == "" || !isExeName(path) {
		return model.InstalledApp{}, false
	}
	abs, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		abs = filepath.Clean(path)
	}
	st, err := os.Stat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return model.InstalledApp{}, false
	}
	base := filepath.Base(abs)
	fname, fver := parseExeFilename(base)
	vi := fileVersionInfo(abs)
	name := strings.TrimSpace(vi.FileDescription)
	if name == "" {
		name = fname
	}
	ver := firstNonEmptyWindows(vi.ProductVersion, vi.FileVersion, fver)
	if ver != "" {
		ver = trimVersionZeros(ver)
	}
	bundleID := ""
	if sc, ok := readVersionSidecar(abs); ok && sc.Version != "" {
		if sc.Size <= 0 || sc.Size == st.Size() {
			ver = sc.Version
			bundleID = sc.BundleID
		}
	}
	if bundleID == "" {
		bundleID = "exe." + windowsSlug(fname)
	}
	return model.InstalledApp{
		BundleID:     bundleID,
		Name:         name,
		Path:         abs,
		Format:       model.FormatExe,
		ShortVersion: ver,
	}, true
}

var windowsVersionRE = regexp.MustCompile(`(?i)(?:^|[-_ .])v?(\d+(?:\.\d+){1,3})`)

// parseExeFilename derives a display name and version from a filename like
// "Demo Tool-2.3.1-x64.exe" or "Demo_2.0.0.exe".
func parseExeFilename(base string) (name, version string) {
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	all := windowsVersionRE.FindAllStringSubmatchIndex(stem, -1)
	if len(all) > 0 {
		last := all[len(all)-1]
		version = stem[last[2]:last[3]]
		stem = stem[:last[0]]
	}
	name = strings.Trim(stem, "-_. ")
	if name == "" {
		name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return name, version
}

func windowsSlug(s string) string {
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

func firstNonEmptyWindows(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// trimVersionZeros turns "2.0.0.0" into "2.0.0" when the trailing components
// are zero, matching the versions update feeds publish.
func trimVersionZeros(v string) string {
	parts := strings.Split(strings.TrimSpace(v), ".")
	for len(parts) > 2 && parts[len(parts)-1] == "0" {
		parts = parts[:len(parts)-1]
	}
	return strings.Join(parts, ".")
}

// startMenuShortcut is one parsed Start Menu .lnk entry.
type startMenuShortcut struct {
	Path   string
	Target string
	Icon   string
	Args   string
	Name   string
}

// scanStartMenuShortcuts reads user and machine Start Menu shortcuts and
// resolves the executable each one launches. Unreadable or broken links are
// skipped; a shortcut whose target is missing is ignored because it cannot
// enrich an installed app or launch anything.
func scanStartMenuShortcuts() []startMenuShortcut {
	var roots []string
	if appData := os.Getenv("APPDATA"); appData != "" {
		roots = append(roots, filepath.Join(appData, `Microsoft\Windows\Start Menu\Programs`))
	}
	if programData := os.Getenv("ProgramData"); programData != "" {
		roots = append(roots, filepath.Join(programData, `Microsoft\Windows\Start Menu\Programs`))
	}
	var out []startMenuShortcut
	seen := map[string]bool{}
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !strings.EqualFold(filepath.Ext(d.Name()), ".lnk") {
				return nil
			}
			data, rerr := os.ReadFile(path)
			if rerr != nil || len(data) > 2<<20 {
				return nil
			}
			parsed, ok := ParseShortcut(data, path)
			if !ok {
				return nil
			}
			target := ResolveShortcutPath(parsed, path)
			if target == "" || !isExeName(target) || isNoiseShortcut(path, target, parsed.Arguments) {
				return nil
			}
			if st, serr := os.Stat(target); serr != nil || st.IsDir() {
				return nil
			}
			key := strings.ToLower(filepath.Clean(path))
			if seen[key] {
				return nil
			}
			seen[key] = true
			icon := parsed.IconPath()
			if icon == "" || !fileExists(icon) {
				icon = target
			}
			stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
			out = append(out, startMenuShortcut{
				Path:   path,
				Target: filepath.Clean(target),
				Icon:   filepath.Clean(icon),
				Args:   parsed.Arguments,
				Name:   stem,
			})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Path) < strings.ToLower(out[j].Path)
	})
	return out
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// isNoiseShortcut filters Start Menu entries that are not an application
// launch point: uninstallers, readmes, websites, command shells and Windows
// inbox tools.
func isNoiseShortcut(lnkPath, target, args string) bool {
	base := strings.ToLower(filepath.Base(target))
	stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
	name := strings.ToLower(strings.TrimSuffix(filepath.Base(lnkPath), filepath.Ext(lnkPath)))
	if stem == "farrier-helper" || strings.HasPrefix(stem, "unins") ||
		strings.HasPrefix(stem, "uninstall") || strings.HasPrefix(stem, "setup") {
		return true
	}
	switch stem {
	case "cmd", "powershell", "pwsh", "wscript", "cscript", "msiexec", "explorer",
		"rundll32", "regsvr32", "mshta", "charmap", "notepad", "calc", "mspaint",
		"control", "taskmgr", "mmc", "winver", "snippingtool":
		return true
	}
	for _, bad := range []string{"uninstall", "卸载", "readme", "read me", "help", "帮助",
		"website", "官网", "homepage", "manual", "手册", "documentation", "文档",
		"release notes", "更新日志", "license", "许可", "repair", "修复"} {
		if strings.Contains(name, bad) {
			return true
		}
	}
	// Shell folders and inbox utilities under Windows are not user apps.
	winDir := strings.ToLower(os.Getenv("SystemRoot"))
	if winDir == "" {
		winDir = `c:\windows`
	}
	if strings.HasPrefix(strings.ToLower(target), winDir+`\`) {
		return true
	}
	_ = args
	return false
}

func appFromShortcut(sc startMenuShortcut) (model.InstalledApp, bool) {
	name := strings.TrimSpace(sc.Name)
	// Prefer the executable's FileDescription when the shortcut is just a
	// vendor folder alias like "Launch".
	vi := fileVersionInfo(sc.Target)
	if vi.FileDescription != "" && name == "" {
		name = vi.FileDescription
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(sc.Target), filepath.Ext(sc.Target))
	}
	ver := firstNonEmptyWindows(vi.ProductVersion, vi.FileVersion)
	if ver != "" {
		ver = trimVersionZeros(ver)
	} else if _, filenameVer := parseExeFilename(filepath.Base(sc.Target)); filenameVer != "" {
		// Shortcut-only apps whose executable carries no version resource
		// still often encode the version in their file name.
		ver = filenameVer
	}
	dir := filepath.Dir(sc.Target)
	return model.InstalledApp{
		BundleID:        "win." + windowsSlug(name),
		Name:            name,
		Path:            sc.Target,
		IconPath:        sc.Icon,
		Format:          model.FormatWin32,
		ShortVersion:    ver,
		SigningID:       vi.CompanyName,
		InstallLocation: dir,
	}, true
}

// scanRegistry reads installed programs from the machine and user Uninstall
// keys (64-bit and 32-bit views). MSI and NSIS entries become updatable once
// Farrier can match their installer; everything else stays externally managed.
func scanRegistry(shortcuts []startMenuShortcut) []model.InstalledApp {
	type root struct {
		key    registry.Key
		path   string
		access uint32
	}
	roots := []root{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, registry.WOW64_64KEY},
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`, registry.WOW64_32KEY},
		{registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall`, 0},
	}
	var apps []model.InstalledApp
	seen := map[string]bool{}
	for _, r := range roots {
		k, err := registry.OpenKey(r.key, r.path, registry.ENUMERATE_SUB_KEYS|registry.QUERY_VALUE|r.access)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		for _, sub := range names {
			sk, err := registry.OpenKey(k, sub, registry.QUERY_VALUE|r.access)
			if err != nil {
				continue
			}
			a, ok := readUninstallKey(sk, shortcuts)
			sk.Close()
			if !ok || seen[a.BundleID] {
				continue
			}
			seen[a.BundleID] = true
			apps = append(apps, a)
		}
		k.Close()
	}
	return apps
}

func readUninstallKey(k registry.Key, shortcuts []startMenuShortcut) (model.InstalledApp, bool) {
	getStr := func(name string) string {
		v, _, err := k.GetStringValue(name)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	name := getStr("DisplayName")
	if name == "" {
		return model.InstalledApp{}, false
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "update for ") || strings.Contains(lower, "security update") {
		return model.InstalledApp{}, false
	}
	if n, _, err := k.GetIntegerValue("SystemComponent"); err == nil && n == 1 {
		return model.InstalledApp{}, false
	}
	if getStr("ParentKeyName") != "" {
		return model.InstalledApp{}, false
	}
	if rt := strings.ToLower(getStr("ReleaseType")); strings.Contains(rt, "update") || strings.Contains(rt, "hotfix") {
		return model.InstalledApp{}, false
	}
	uninstall := getStr("UninstallString")
	installLoc := cleanInstallLocation(getStr("InstallLocation"))
	icon := displayIconPath(getStr("DisplayIcon"))
	if uninstall == "" && installLoc == "" && icon == "" {
		return model.InstalledApp{}, false
	}

	// Match a Start Menu shortcut by install directory first, then by
	// executable name; it gives us the real launch target and icon.
	var matched *startMenuShortcut
	bestScore := 0
	for i := range shortcuts {
		sc := &shortcuts[i]
		targetLower := strings.ToLower(filepath.Clean(sc.Target))
		score := 0
		if installLoc != "" && pathWithin(targetLower, strings.ToLower(installLoc)) {
			score = 100
			// Prefer a shortcut whose name resembles the DisplayName.
			if strings.Contains(normalizeCompare(name), normalizeCompare(sc.Name)) ||
				strings.Contains(normalizeCompare(sc.Name), normalizeCompare(name)) {
				score += 20
			}
		} else if icon != "" && strings.EqualFold(filepath.Clean(icon), sc.Target) {
			score = 80
		}
		if score > bestScore {
			bestScore = score
			matched = sc
		}
	}
	mainExe := ""
	if matched != nil {
		mainExe = matched.Target
	}
	if mainExe == "" && isExeName(icon) && fileExists(icon) &&
		(installLoc == "" || pathWithin(strings.ToLower(icon), strings.ToLower(installLoc))) {
		mainExe = icon
	}
	if mainExe == "" && installLoc != "" {
		mainExe = findMainExe(installLoc, name)
	}
	path := mainExe
	if path == "" {
		path = installLoc
	}
	if path == "" {
		path = icon
	}
	publisher := getStr("Publisher")
	kind := detectInstallerKind(uninstall, installLoc, mainExe, publisher)
	if isMSI, _, err := k.GetIntegerValue("WindowsInstaller"); err == nil && isMSI == 1 {
		kind = model.InstallKindMSI
	}
	managed := ""
	if kind == "" && strings.Contains(strings.ToLower(publisher), "microsoft") && strings.Contains(lower, "edge") {
		managed = "Microsoft Edge Update"
	}
	iconPath := ""
	if icon != "" && fileExists(icon) {
		iconPath = icon
	} else if matched != nil && fileExists(matched.Icon) {
		iconPath = matched.Icon
	} else if mainExe != "" && fileExists(mainExe) {
		iconPath = mainExe
	}
	ver := getStr("DisplayVersion")
	if ver == "" && mainExe != "" {
		vi := fileVersionInfo(mainExe)
		ver = firstNonEmptyWindows(vi.ProductVersion, vi.FileVersion)
		if ver != "" {
			ver = trimVersionZeros(ver)
		}
	}
	return model.InstalledApp{
		BundleID:         "win." + windowsSlug(name),
		Name:             name,
		Path:             path,
		IconPath:         iconPath,
		Format:           model.FormatWin32,
		ShortVersion:     ver,
		SigningID:        publisher,
		ManagedBy:        managed,
		InstallKind:      kind,
		InstallLocation:  installLoc,
		UninstallCommand: uninstall,
	}, true
}

func cleanInstallLocation(raw string) string {
	raw = strings.Trim(strings.TrimSpace(raw), `"`)
	if raw == "" {
		return ""
	}
	raw = filepath.Clean(raw)
	if st, err := os.Stat(raw); err == nil && st.IsDir() {
		return raw
	}
	// Some registry entries carry a quoted path with trailing arguments;
	// keep the leading directory-looking part when it exists.
	if i := strings.Index(raw, `"`); i > 0 {
		if st, err := os.Stat(raw[:i]); err == nil && st.IsDir() {
			return filepath.Clean(raw[:i])
		}
	}
	return raw
}

func pathWithin(pathLower, dirLower string) bool {
	if pathLower == "" || dirLower == "" {
		return false
	}
	dirLower = strings.TrimRight(dirLower, `\`)
	return strings.HasPrefix(pathLower, dirLower+`\`)
}

func normalizeCompare(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var winIgnoredExePrefixes = []string{
	"unins", "uninstall", "update", "setup", "install", "crash", "reporter",
	"helper", "service", "elevat", "launch", "restart", "upgrade", "bugreport",
	"vc_redist", "vcredist", "dxsetup", "repair",
}

func isMainExeCandidate(name string) bool {
	if !isExeName(name) || strings.HasPrefix(name, ".") {
		return false
	}
	lower := strings.ToLower(name)
	for _, p := range winIgnoredExePrefixes {
		if strings.HasPrefix(lower, p) {
			return false
		}
	}
	return true
}

func findMainExe(dir, displayName string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var candidates []string
	for _, e := range entries {
		if e.IsDir() || !isMainExeCandidate(e.Name()) {
			continue
		}
		candidates = append(candidates, filepath.Join(dir, e.Name()))
	}
	if len(candidates) == 0 {
		return ""
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	sort.Slice(candidates, func(i, j int) bool {
		si := exeNameScore(candidates[i], displayName)
		sj := exeNameScore(candidates[j], displayName)
		if si != sj {
			return si > sj
		}
		// Prefer binaries in the install root over nested helpers.
		fi, _ := os.Stat(candidates[i])
		fj, _ := os.Stat(candidates[j])
		var zi, zj int64
		if fi != nil {
			zi = fi.Size()
		}
		if fj != nil {
			zj = fj.Size()
		}
		return zi > zj
	})
	return candidates[0]
}

func exeNameScore(exe, displayName string) int {
	stem := strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))
	a, b := normalizeCompare(stem), normalizeCompare(displayName)
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 100
	}
	if strings.Contains(b, a) || strings.Contains(a, b) {
		return 60 + minInt(len(a), len(b))
	}
	// Longest common prefix of normalized names.
	n := minInt(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// detectInstallerKind classifies an Uninstall entry as MSI, NSIS or Inno.
// Per-user NSIS/Inno installers often omit InstallLocation, so the uninstall
// executable itself is inspected for the installer's embedded signature.
func detectInstallerKind(uninstall, installLoc, mainExe, publisher string) string {
	lowerUninstall := strings.ToLower(uninstall)
	if strings.Contains(lowerUninstall, "msiexec") {
		return model.InstallKindMSI
	}
	exe := uninstallerExe(uninstall)
	if exe == "" {
		return ""
	}
	if kind, ok := installerCache.load(exe); ok {
		return kind
	}
	kind := sniffInstallerFile(exe)
	installerCache.store(exe, kind)
	return kind
}

var installerCache = newInstallerCache()

type installerCacheMap struct {
	items map[string]string
}

func newInstallerCache() *installerCacheMap {
	return &installerCacheMap{items: map[string]string{}}
}

func (c *installerCacheMap) load(path string) (string, bool) {
	v, ok := c.items[strings.ToLower(filepath.Clean(path))]
	return v, ok
}

func (c *installerCacheMap) store(path, kind string) {
	c.items[strings.ToLower(filepath.Clean(path))] = kind
}

// uninstallerExe extracts the executable path from a Windows UninstallString
// such as `"C:\Program Files\App\unins000.exe" /S` or `C:\...\unins000.exe`.
func uninstallerExe(uninstall string) string {
	raw := strings.TrimSpace(uninstall)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, `"`) {
		if i := strings.Index(raw[1:], `"`); i >= 0 {
			raw = raw[1 : 1+i]
		} else {
			raw = strings.Trim(raw, `"`)
		}
	} else if i := strings.Index(raw, ".exe"); i >= 0 {
		raw = raw[:i+4]
	} else if i := strings.IndexAny(raw, " \t"); i > 0 {
		raw = raw[:i]
	}
	raw = strings.Trim(strings.TrimSpace(raw), `"`)
	if isExeName(raw) && fileExists(raw) {
		return filepath.Clean(raw)
	}
	return ""
}

// sniffInstallerFile looks for the Nullsoft/Inno signatures embedded in
// uninstaller binaries. Only the first 12 MiB are read, which is well past
// the PE resources that carry the marker.
func sniffInstallerFile(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 12<<20))
	if err != nil || len(data) == 0 {
		return ""
	}
	if hasASCIIOrUTF16(data, "nullsoft") {
		return model.InstallKindNSIS
	}
	if hasASCIIOrUTF16(data, "inno setup") || hasASCIIOrUTF16(data, "innounp") {
		return model.InstallKindInno
	}
	return ""
}

func hasASCIIOrUTF16(data []byte, needle string) bool {
	low := strings.ToLower(needle)
	if bytes.Contains(bytes.ToLower(data), []byte(low)) {
		return true
	}
	units := utf16.Encode([]rune(low))
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(buf[i*2:], u)
	}
	return bytes.Contains(data, buf)
}

// displayIconPath strips a trailing ",0" icon index and surrounding quotes
// from the registry DisplayIcon value.
func displayIconPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if i := strings.LastIndex(raw, ","); i > 0 {
		if _, err := fmt.Sscanf(strings.TrimSpace(raw[i+1:]), "%d", new(int)); err == nil {
			raw = strings.TrimSpace(raw[:i])
		}
	}
	raw = strings.Trim(raw, `"`)
	if fi, err := os.Stat(raw); err == nil && !fi.IsDir() {
		return raw
	}
	return ""
}

type peVersionInfo struct {
	FileDescription string
	ProductVersion  string
	FileVersion     string
	CompanyName     string
}

// fileVersionInfo reads the PE version resource using the Win32 version
// APIs. Portable Go/Rust/C++ apps usually fill in FileDescription and
// ProductVersion; plain cross-compiled binaries have a zero fixed version,
// in which case the filename fallback is used.
func fileVersionInfo(path string) peVersionInfo {
	var zero windows.Handle
	size, err := windows.GetFileVersionInfoSize(path, &zero)
	if err != nil || size == 0 {
		return peVersionInfo{}
	}
	buf := make([]byte, size)
	if err := windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buf[0])); err != nil {
		return peVersionInfo{}
	}
	out := peVersionInfo{}
	if ptr, n, ok := queryVersionValue(buf, `\VarFileInfo\Translation`); ok && n >= 4 && ptr != nil {
		lang := binary.LittleEndian.Uint16(ptr[:2])
		codepage := binary.LittleEndian.Uint16(ptr[2:4])
		prefix := fmt.Sprintf(`\StringFileInfo\%04x%04x\`, lang, codepage)
		out.FileDescription = queryVersionString(buf, prefix+"FileDescription")
		out.ProductVersion = queryVersionString(buf, prefix+"ProductVersion")
		out.FileVersion = queryVersionString(buf, prefix+"FileVersion")
		out.CompanyName = queryVersionString(buf, prefix+"CompanyName")
	}
	if out.ProductVersion == "" || out.FileVersion == "" {
		if ptr, n, ok := queryVersionValue(buf, `\`); ok && n >= 24 && ptr != nil {
			if binary.LittleEndian.Uint32(ptr[:4]) == 0xFEEF04BD {
				fvMS := binary.LittleEndian.Uint32(ptr[8:12])
				fvLS := binary.LittleEndian.Uint32(ptr[12:16])
				pvMS := binary.LittleEndian.Uint32(ptr[16:20])
				pvLS := binary.LittleEndian.Uint32(ptr[20:24])
				fv := fmt.Sprintf("%d.%d.%d.%d", fvMS>>16, fvMS&0xffff, fvLS>>16, fvLS&0xffff)
				pv := fmt.Sprintf("%d.%d.%d.%d", pvMS>>16, pvMS&0xffff, pvLS>>16, pvLS&0xffff)
				if fv != "0.0.0.0" && out.FileVersion == "" {
					out.FileVersion = fv
				}
				if pv != "0.0.0.0" && out.ProductVersion == "" {
					out.ProductVersion = pv
				}
			}
		}
	}
	return out
}

// queryVersionValue returns a view into block for a VerQueryValue request.
// The returned slice aliases block; callers copy or read it immediately.
func queryVersionValue(block []byte, sub string) ([]byte, uint32, bool) {
	if len(block) == 0 {
		return nil, 0, false
	}
	var ptr unsafe.Pointer
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&block[0]), sub, unsafe.Pointer(&ptr), &n); err != nil || ptr == nil || n == 0 {
		return nil, 0, false
	}
	base := uintptr(unsafe.Pointer(&block[0]))
	start := uintptr(ptr)
	if start < base || start >= base+uintptr(len(block)) {
		return nil, 0, false
	}
	off := start - base
	avail := uintptr(len(block)) - off
	// VerQueryValue reports a byte count for binary blocks; clamp to what
	// is actually inside the buffer.
	want := uintptr(n)
	if want > avail {
		want = avail
	}
	if want == 0 {
		return nil, 0, false
	}
	// Build a Go slice from the pointer returned inside block.
	return unsafe.Slice((*byte)(ptr), want), n, true
}

func queryVersionString(block []byte, sub string) string {
	if len(block) == 0 {
		return ""
	}
	var ptr unsafe.Pointer
	var n uint32
	if err := windows.VerQueryValue(unsafe.Pointer(&block[0]), sub, unsafe.Pointer(&ptr), &n); err != nil || ptr == nil || n == 0 {
		return ""
	}
	base := uintptr(unsafe.Pointer(&block[0]))
	start := uintptr(ptr)
	if start < base || start >= base+uintptr(len(block)) {
		return ""
	}
	off := int(start - base)
	// For a string value VerQueryValue reports its length in UTF-16
	// characters (including the terminating NUL), not bytes.
	chars := int(n)
	if maxChars := (len(block) - off) / 2; chars > maxChars {
		chars = maxChars
	}
	units := make([]uint16, 0, chars)
	for i := 0; i < chars; i++ {
		u := binary.LittleEndian.Uint16(block[off+2*i : off+2*i+2])
		if u == 0 {
			break
		}
		units = append(units, u)
	}
	return strings.TrimSpace(windows.UTF16ToString(units))
}
