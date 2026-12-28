// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin && !linux && !windows

package host

// osVersion lands with the Windows (P2) port.
func osVersion() string { return "" }
