// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gexiaosen/farrier/internal/install"
	"github.com/gexiaosen/farrier/internal/model"
	"github.com/gexiaosen/farrier/internal/scan"
	"github.com/gexiaosen/farrier/internal/source"
	"github.com/gexiaosen/farrier/internal/store"
	"github.com/gexiaosen/farrier/recipes"
)

// TestUpgradeAppImageEndToEnd runs the full Linux path once: scan-backed
// AppImage verification with a source digest, unpacking, the real helper
// swapping the single-file AppImage, and the sidecar version record.
func TestUpgradeAppImageEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds farrier-helper")
	}
	helper := filepath.Join(t.TempDir(), "farrier-helper")
	build := exec.Command("go", "build", "-o", helper, "./cmd/farrier-helper")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}
	t.Setenv(install.HelperEnv, helper)
	home := t.TempDir()
	t.Setenv("FARRIER_HOME", home)

	newData := []byte("\x7fELF this is demo version 2 appimage payload")
	sum := sha256.Sum256(newData)
	wantSHA := hex.EncodeToString(sum[:])
	var ts *httptest.Server
	ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/demo/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v2.0.0",
				"name":     "v2.0.0",
				"body":     "AppImage update",
				"assets": []map[string]any{{
					"name":                 "Demo-2.0.0.AppImage",
					"size":                 len(newData),
					"digest":               "sha256:" + wantSHA,
					"browser_download_url": ts.URL + "/downloads/Demo-2.0.0.AppImage",
				}},
			})
		case "/downloads/Demo-2.0.0.AppImage":
			_, _ = w.Write(newData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	st, err := store.Open(filepath.Join(home, "farrier.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &Engine{
		Store:     st,
		OSVersion: "24.10",
		Recipes: []recipes.Recipe{{
			ID: "demo", BundleID: "demo", Source: "github", Repo: "acme/demo", Asset: `\.AppImage$`,
		}},
		GitHub:   source.GitHubOptions{Client: ts.Client(), APIBase: ts.URL, CacheDir: t.TempDir()},
		Client:   ts.Client(),
		CacheDir: t.TempDir(),
		Now:      func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
	target := filepath.Join(t.TempDir(), "Demo-1.0.0.AppImage")
	oldData := []byte("\x7fELF old appimage payload")
	if err := os.WriteFile(target, oldData, 0o755); err != nil {
		t.Fatal(err)
	}
	app := model.InstalledApp{
		BundleID: "demo", Name: "Demo", Path: target,
		Format: model.FormatAppImage, ShortVersion: "1.0.0",
	}
	if err := st.SyncApps([]model.InstalledApp{app}, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}

	res, err := e.Upgrade(context.Background(), app, UpgradeOptions{})
	if err != nil {
		t.Fatalf("Upgrade AppImage: %v (result %+v, checks %+v)", err, res, res.Checks)
	}
	if res.From != "1.0.0" || res.To != "2.0.0" || res.Job == nil || res.Job.Status != model.JobOK {
		t.Fatalf("Upgrade result = %+v", res)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(newData) {
		t.Errorf("target bytes after upgrade = %q, err=%v; want new payload", got, err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm()&0o111 == 0 {
		t.Errorf("upgraded AppImage should stay executable: %v, %v", fi, err)
	}
	inspected, ok := scan.InspectBundle(target)
	if !ok || inspected.ShortVersion != "2.0.0" {
		t.Errorf("InspectBundle after upgrade = %+v, %v; want version 2.0.0 from sidecar", inspected, ok)
	}
	apps, err := st.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].ShortVersion != "2.0.0" || apps[0].Format != model.FormatAppImage {
		t.Errorf("store app row after upgrade = %+v", apps)
	}
}
