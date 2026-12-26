// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package verify

import (
	"fmt"
	"os/exec"
	"strings"
)

// codesignVerify checks that the bundle's code signature is valid for every
// architecture, nested code included.
func codesignVerify(path string) error {
	out, err := exec.Command("codesign", "--verify", "--deep", "--strict", "--all-architectures", path).CombinedOutput()
	if err != nil {
		detail := lastLine(string(out))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("codesign: %s", detail)
	}
	return nil
}

// isNotarized reports whether Gatekeeper assesses path as "Notarized
// Developer ID". It still answers that when Gatekeeper enforcement is
// switched off ("override=security disabled"), as on a developer machine.
func isNotarized(path string) bool {
	if path == "" {
		return false
	}
	out, _ := exec.Command("spctl", "--assess", "--type", "execute", "--verbose=2", path).CombinedOutput()
	return strings.Contains(string(out), "source=Notarized Developer ID")
}

func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
