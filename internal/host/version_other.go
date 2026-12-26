// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package host

// osVersion lands with the Windows (P2) and Linux (P3) ports.
func osVersion() string { return "" }
