// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import "testing"

func TestIsInvocation(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-psn_0_12345"}, false},
		{[]string{"-NSDocumentRevisionsDebugMode", "YES"}, false},
		{[]string{"list"}, true},
		{[]string{"--json", "list"}, true},
		{[]string{"check", "--json"}, true},
		{[]string{"--version"}, true},
		{[]string{"--help"}, true},
		{[]string{"doctor"}, true},
		{[]string{"/tmp/some-file"}, false},
		{[]string{"--unknown-flag"}, false},
	}
	for _, tc := range cases {
		if got := IsInvocation(tc.args); got != tc.want {
			t.Errorf("IsInvocation(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
