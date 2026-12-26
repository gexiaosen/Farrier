// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The view runs without a window in tests, which click and type as a user
// would.
func TestViewShowsApps(t *testing.T) {
	a := newApp()
	tt := ui.NewTester(a.view, 560, 480)
	if !tt.HasText("Farrier") {
		t.Errorf("window does not show the title: %q", tt.Texts())
	}
	if !tt.HasText("Example App 001") {
		t.Errorf("list does not show its first row: %q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside any binding, at %v", u)
	}
}
