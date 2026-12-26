// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package scan

import "github.com/gexiaosen/farrier/internal/model"

// defaultRoots returns nothing until the Windows (P2) and Linux (P3)
// scanners land.
func defaultRoots() []string { return nil }

// inspectApp is not implemented off macOS yet.
func inspectApp(string) (model.InstalledApp, bool) { return model.InstalledApp{}, false }

// readBundle is not implemented off macOS yet.
func readBundle(string) (model.InstalledApp, bool) { return model.InstalledApp{}, false }
