// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package verify

import "errors"

// codesignVerify is not available off macOS yet; the Windows (Authenticode)
// and Linux (P3) verifiers arrive with those ports.
func codesignVerify(string) error {
	return errors.New("code signature checks are not implemented on this platform yet")
}

func isNotarized(string) bool { return false }
