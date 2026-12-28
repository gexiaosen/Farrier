// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package install

import "github.com/gexiaosen/farrier/internal/model"

// runInstallerPackage is only implemented on Windows; other builds still
// compile the shared helper code so its tests can run everywhere.
func runInstallerPackage(kind, staged string, job model.Job) (status, warning, errMsg string) {
	return model.JobFailed, "", "MSI/NSIS installer jobs are only supported on Windows"
}
