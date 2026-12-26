// SPDX-License-Identifier: GPL-3.0-or-later

// Package host reports facts about the machine Farrier runs on.
package host

// OSVersion returns the OS marketing version (`26.1` on macOS). It returns
// "" when it cannot be determined; callers must then skip minimum system
// version checks rather than guess.
func OSVersion() string { return osVersion() }
