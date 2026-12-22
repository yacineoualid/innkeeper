// SPDX-License-Identifier: AGPL-3.0-only

package container

import (
	"math"
	"strings"
	"testing"
)

func TestIDBase(t *testing.T) {
	if b := IDBase(0); b != 1_000_000_000 {
		t.Errorf("first range %d", b)
	}
	if a, b := IDBase(1), IDBase(2); b-a != IDCount {
		t.Errorf("ranges %d and %d overlap or leave a gap", a, b)
	}
	if last := uint64(IDBase(IDRanges-1)) + IDCount - 1; last > math.MaxInt32 {
		t.Errorf("the last range ends at %d, above 2^31", last)
	}
}

func TestCheckVariable(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		secret, ok  bool
	}{
		{"POSTGRES_PASSWORD", "x", true, true},
		{"port", "", false, true},
		{"_x", "line\nline", false, true},
		{"A", strings.Repeat("x", MaxValue), false, true},
		{"A", strings.Repeat("x", MaxValue+1), false, false},
		{"A", "", true, false},
		{"A", "a\x00b", false, false},
		{"A", "\xff", false, false},
		{"1A", "x", false, false},
		{"A-B", "x", false, false},
		{"", "x", false, false},
	} {
		if err := CheckVariable(tc.name, tc.value, tc.secret); (err == nil) != tc.ok {
			t.Errorf("%q, secret %v: %v", tc.name, tc.secret, err)
		}
	}
}

func TestCleanRegistry(t *testing.T) {
	for in, want := range map[string]string{
		"ghcr.io":                     "ghcr.io",
		" GHCR.io ":                   "ghcr.io",
		"https://ghcr.io/":            "ghcr.io",
		"registry.example.com:5000":   "registry.example.com:5000",
		"10.0.0.5:5000":               "10.0.0.5:5000",
		"docker.io":                   Docker,
		"https://index.docker.io/v1/": Docker,
		"registry-1.docker.io":        Docker,
		"":                            "",
		"library":                     "",
		"ghcr.io/owner":               "",
		"http://ghcr.io":              "",
		"ghcr.io:0":                   "",
		"ghcr.io:99999":               "",
		"ghcr.io:":                    "",
		"-x.example.com":              "",
		"user@ghcr.io":                "",
		"ghcr.io\nx":                  "",
	} {
		got, err := CleanRegistry(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestCheckLogin(t *testing.T) {
	for _, tc := range []struct {
		user, password string
		ok             bool
	}{
		{"me", "token", true},
		{"", "token", false},
		{"me:x", "token", false},
		{"me\n", "token", false},
		{"me", "", false},
		{"me", "a\nb", false},
		{"me", strings.Repeat("x", 4097), false},
	} {
		if err := CheckLogin(tc.user, tc.password); (err == nil) != tc.ok {
			t.Errorf("%q: %v", tc.user, err)
		}
	}
}
