// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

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

// TestUpgradeExeEndToEnd runs the full Windows portable-EXE path once:
// scan-backed EXE verification with a source digest, unpacking, the real
// farrier-helper.exe swapping the file, and the sidecar version record.
func TestUpgradeExeEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds farrier-helper.exe")
	}
	helper := filepath.Join(t.TempDir(), "farrier-helper.exe")
	build := exec.Command("go", "build", "-o", helper, "./cmd/farrier-helper")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build helper: %v\n%s", err, out)
	}
	t.Setenv(install.HelperEnv, helper)
	home := t.TempDir()
	t.Setenv("FARRIER_HOME", home)

	newData := []byte("MZ\x90\x00 this is demo version 2 executable payload")
	sum := sha256.Sum256(newData)
	wantSHA := hex.EncodeToString(sum[:])
	var ts *httptest.Server
	ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/demo/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v2.0.0",
				"name":     "v2.0.0",
				"body":     "Windows EXE update",
				"assets": []map[string]any{{
					"name":                 "Demo-2.0.0.exe",
					"size":                 len(newData),
					"digest":               "sha256:" + wantSHA,
					"browser_download_url": ts.URL + "/downloads/Demo-2.0.0.exe",
				}},
			})
		case "/downloads/Demo-2.0.0.exe":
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
		OSVersion: "11 (26100)",
		Recipes: []recipes.Recipe{{
			ID: "demo", BundleID: "exe.demo", Source: "github", Repo: "acme/demo", Asset: `\.exe$`,
		}},
		GitHub:   source.GitHubOptions{Client: ts.Client(), APIBase: ts.URL, CacheDir: t.TempDir()},
		Client:   ts.Client(),
		CacheDir: t.TempDir(),
		Now:      func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
	target := filepath.Join(t.TempDir(), "Demo-1.0.0.exe")
	oldData := []byte("MZ\x90\x00 old executable payload")
	if err := os.WriteFile(target, oldData, 0o755); err != nil {
		t.Fatal(err)
	}
	app := model.InstalledApp{
		BundleID: "exe.demo", Name: "Demo", Path: target,
		Format: model.FormatExe, ShortVersion: "1.0.0",
	}
	if err := st.SyncApps([]model.InstalledApp{app}, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatal(err)
	}

	res, err := e.Upgrade(context.Background(), app, UpgradeOptions{})
	if err != nil {
		t.Fatalf("Upgrade EXE: %v (result %+v, checks %+v)", err, res, res.Checks)
	}
	if res.From != "1.0.0" || res.To != "2.0.0" || res.Job == nil || res.Job.Status != model.JobOK {
		t.Fatalf("Upgrade result = %+v", res)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(newData) {
		t.Errorf("target bytes after upgrade = %q, err=%v; want new payload", got, err)
	}
	inspected, ok := scan.InspectBundle(target)
	if !ok || inspected.ShortVersion != "2.0.0" {
		t.Errorf("InspectBundle after upgrade = %+v, %v; want version 2.0.0 from sidecar", inspected, ok)
	}
	apps, err := st.Apps()
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 1 || apps[0].ShortVersion != "2.0.0" || apps[0].Format != model.FormatExe {
		t.Errorf("store app row after upgrade = %+v", apps)
	}
}
