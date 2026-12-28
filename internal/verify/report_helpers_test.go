// SPDX-License-Identifier: GPL-3.0-or-later

package verify

import "testing"

func checkOf(t *testing.T, r *Report, name string) Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no %q check in report: %+v", name, r.Checks)
	return Check{}
}

func wantStatus(t *testing.T, r *Report, name string, want Status) Check {
	t.Helper()
	c := checkOf(t, r, name)
	if c.Status != want {
		t.Errorf("%s = %s (%s), want %s", name, c.Status, c.Detail, want)
	}
	return c
}
