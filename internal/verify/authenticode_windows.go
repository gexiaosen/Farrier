// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package verify

import (
	"os/exec"
	"strings"
)

// authenticodeVerify asks Windows whether the staged executable carries a
// valid Authenticode signature. Unsigned portable executables are only a
// warning: the source digest or Ed25519 signature is the identity gate, just
// like unsigned AppImages on Linux. A present-but-invalid signature (hash
// mismatch / untrusted) fails the chain.
func authenticodeVerify(path string) Check {
	c := Check{Name: "code_signature"}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		"$s = Get-AuthenticodeSignature -LiteralPath $env:FARRIER_SIGNATURE_PATH; if ($s) { Write-Output $s.Status }")
	cmd.Env = append(cmd.Environ(), "FARRIER_SIGNATURE_PATH="+path)
	out, err := cmd.Output()
	if err != nil {
		// PowerShell is part of Windows, but never turn an inability to ask
		// into a block: the digest/Ed25519 gate still protects the update.
		c.Status = StatusWarn
		c.Detail = "could not query Authenticode status: " + err.Error()
		return c
	}
	status := strings.TrimSpace(string(out))
	switch status {
	case "Valid":
		c.Status = StatusPass
		c.Detail = "Authenticode signature is valid"
	case "HashMismatch":
		c.Status = StatusFail
		c.Detail = "Authenticode signature hash mismatch: the executable was modified after signing"
	case "NotTrusted":
		c.Status = StatusFail
		c.Detail = "Authenticode signature is present but the signer is not trusted"
	case "NotSigned", "":
		c.Status = StatusWarn
		c.Detail = "portable executable has no Authenticode signature (source digest or Ed25519 signature authorizes the swap)"
	default:
		c.Status = StatusWarn
		c.Detail = "Authenticode status: " + status
	}
	return c
}
