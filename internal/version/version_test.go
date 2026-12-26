// SPDX-License-Identifier: GPL-3.0-or-later

package version

import "testing"

func TestCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0", "1.0", 0},
		{"1.0", "1.0.0", 0},
		{"2.5.10", "2.5.9", 1},
		{"2.5.9", "2.5.10", -1},
		{"1.0.1", "1.0", 1},
		{"1.0", "1.0.1", -1},
		{"1.2", "1.10", -1},
		{"2.0", "1.99.99", 1},
		{" 1.2 ", "1.2", 0},
		{"1.0b1", "1.0", 1},    // numeric sorts before non-numeric (Sparkle)
		{"1.0b1", "1.0b2", -1}, // non-numeric components compare lexically
		{"1.0B2", "1.0b2", 0},  // ... case-insensitively
		{"1.0.0", "1.0.0.1", -1},
		{"01.2", "1.2", 0}, // leading zeros are not a difference
		{"99999999999999999999", "99999999999999999998", 1}, // no overflow
		{"", "0", 0},
		{"1.0", "", 1},
	}
	for _, tt := range tests {
		if got := Compare(tt.a, tt.b); got != tt.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestIsNewer(t *testing.T) {
	if !IsNewer("2.0", "1.9") {
		t.Error("2.0 should be newer than 1.9")
	}
	if IsNewer("1.9", "1.9") {
		t.Error("1.9 should not be newer than itself")
	}
	if IsNewer("1.9", "2.0") {
		t.Error("1.9 should not be newer than 2.0")
	}
}
