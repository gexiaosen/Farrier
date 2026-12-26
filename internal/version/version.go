// SPDX-License-Identifier: GPL-3.0-or-later

// Package version compares version strings the way Sparkle does, so that an
// update Farrier offers is one Sparkle itself would offer.
package version

import "strings"

// Compare returns -1 if a < b, 0 if a == b and 1 if a > b.
//
// Versions are split on dots and compared component by component. Missing
// components count as "0"; two numeric components compare numerically (so
// 2.5.10 > 2.5.9); a numeric component sorts before a non-numeric one
// ("1.0b1" > "1.0", as in Sparkle's SUStandardVersionComparator); anything
// else compares case-insensitively.
func Compare(a, b string) int {
	as := strings.Split(strings.TrimSpace(a), ".")
	bs := strings.Split(strings.TrimSpace(b), ".")
	n := max(len(as), len(bs))
	for i := 0; i < n; i++ {
		ac, bc := "0", "0"
		if i < len(as) && as[i] != "" {
			ac = as[i]
		}
		if i < len(bs) && bs[i] != "" {
			bc = bs[i]
		}
		if ac == bc {
			continue
		}
		an, aNum := numeric(ac)
		bn, bNum := numeric(bc)
		switch {
		case aNum && bNum:
			if c := compareDigits(an, bn); c != 0 {
				return c
			}
		case aNum:
			return -1
		case bNum:
			return 1
		default:
			if c := strings.Compare(strings.ToLower(ac), strings.ToLower(bc)); c != 0 {
				return c
			}
		}
	}
	return 0
}

// IsNewer reports whether candidate is newer than current.
func IsNewer(candidate, current string) bool {
	return Compare(candidate, current) > 0
}

// numeric reports whether s is a run of ASCII digits and returns it without
// leading zeros ("007" -> "7"). Comparing digit strings by length then
// lexically avoids overflow for very large components.
func numeric(s string) (digits string, ok bool) {
	if s == "" {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		s = "0"
	}
	return s, true
}

func compareDigits(a, b string) int {
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
