// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !linux && !windows

package scan

import "github.com/gexiaosen/farrier/internal/model"

// defaultRoots returns nothing until the Windows (P2) scanner lands.
func defaultRoots() []string { return nil }

// scanRoots is not implemented on Windows yet.
func scanRoots([]string) ([]model.InstalledApp, error) { return nil, nil }

// inspectApp is not implemented off macOS/Linux yet.
func inspectApp(string) (model.InstalledApp, bool) { return model.InstalledApp{}, false }

// readBundle is not implemented off macOS/Linux yet.
func readBundle(string) (model.InstalledApp, bool) { return model.InstalledApp{}, false }
