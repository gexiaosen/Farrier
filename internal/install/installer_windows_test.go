// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package install

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gexiaosen/farrier/internal/model"
)

// TestRunInstallerModeNSIS runs a real NSIS installer through the helper
// copy path when FARRIER_TEST_NSIS_INSTALLER and FARRIER_TEST_NSIS_TARGET
// point at a preview installer and an installed Farrier.exe on Windows.
// The installed Farrier is replaced in place, so it also proves the helper
// survives the installer closing processes in the target folder.
func TestRunInstallerModeNSIS(t *testing.T) {
	installer := os.Getenv("FARRIER_TEST_NSIS_INSTALLER")
	target := os.Getenv("FARRIER_TEST_NSIS_TARGET")
	if installer == "" || target == "" {
		t.Skip("set FARRIER_TEST_NSIS_INSTALLER and FARRIER_TEST_NSIS_TARGET to run")
	}
	helper := filepath.Join(filepath.Dir(target), "bin", "farrier-helper.exe")
	if _, err := os.Stat(helper); err != nil {
		t.Fatalf("installed helper missing: %v", err)
	}
	jobDir := t.TempDir()
	out, err := Run(context.Background(), Request{
		BundleID:         "win.farrier",
		TargetPath:       target,
		StagedPath:       installer,
		InstalledVersion: "test",
		Mode:             "installer",
		InstallerKind:    model.InstallKindNSIS,
		HelperPath:       helper,
		JobsDir:          jobDir,
		LogDir:           jobDir,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.Result.Status != model.JobOK || out.Result.Error != "" {
		t.Fatalf("installer result = %+v", out.Result)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("target missing after installer: %v", err)
	}
}
