// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package verify

// authenticodeVerify is only meaningful on Windows; unit tests on other
// platforms exercise the EXE path with this explicit skip.
func authenticodeVerify(string) Check {
	return Check{Name: "code_signature", Status: StatusSkip, Detail: "Authenticode verification runs on Windows"}
}
