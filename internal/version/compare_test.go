// SPDX-License-Identifier: AGPL-3.0-only

package version

import "testing"

func TestCompare(t *testing.T) {
	// Each comes before the next.
	order := []string{
		"0.0.0-dev", "0.1.0-alpha", "0.1.0-alpha.1", "0.1.0-alpha.1.dev.2", "0.1.0-alpha.2", "0.1.0-alpha.10", "0.1.0-alpha.beta", "0.1.0-beta",
		"0.1.0-rc.1", "0.1.0-rc.1.dev.2", "0.1.0-rc.2", "0.1.0", "0.1.1-dev.2", "0.1.1-dev.2.dirty", "0.1.1", "0.1.10", "0.2.0-alpha.1", "0.2.0", "0.10.0", "1.0.0",
	}
	for i, a := range order {
		for j, b := range order {
			got, err := Compare(a, b)
			if want := compareInt(i, j); err != nil || got != want {
				t.Errorf("Compare(%s, %s) = %d, %v, want %d", a, b, got, err, want)
			}
		}
	}
	for _, v := range []string{"", "dev", "v0.1.0", "0.1", "0.1.0.0", "01.0.0", "0.1.0-", "0.1.0-01", "0.1.0-a..b", "0.1.0+x", "0.1.0-a b", "0.1.0\n", "0.1.9999999999"} {
		if _, err := Compare(v, "0.1.0"); err == nil || Valid(v) {
			t.Errorf("%q is taken for a version", v)
		}
	}
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func TestPreRelease(t *testing.T) {
	for v, want := range map[string]bool{
		"0.1.0": false, "0.1.1-dev.5": false, "0.0.0-dev": false, "dev": false, "": false,
		"0.2.0-alpha.1": true, "0.2.0-rc.1": true, "0.2.0-rc.1.dev.5": true, "0.2.0-development": true,
	} {
		if got := PreRelease(v); got != want {
			t.Errorf("PreRelease(%q) = %v", v, got)
		}
	}
}
