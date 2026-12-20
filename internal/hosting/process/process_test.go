// SPDX-License-Identifier: AGPL-3.0-only

package process

import (
	"strings"
	"testing"
)

func TestCheckName(t *testing.T) {
	for _, ok := range []string{"api", "queue-worker", "a1", strings.Repeat("a", 32)} {
		if err := CheckName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a", "Api", "1api", "api-", "api_1", "api.js", strings.Repeat("a", 33)} {
		if CheckName(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCheckCommand(t *testing.T) {
	if err := CheckCommand("the command", "node server.js --port \"$PORT\""); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "  ", "a\nb", "a\rb", "a\x00b", strings.Repeat("x", 4097), "\xff"} {
		if CheckCommand("the command", bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCleanFolder(t *testing.T) {
	for in, want := range map[string]string{"": "", ".": "", "apps/api/": "apps/api", "./apps//api": "apps/api"} {
		got, err := CleanFolder(in)
		if err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"/srv", "../bob", "apps/../../bob", "a\x00"} {
		if _, err := CleanFolder(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCheckHealthPath(t *testing.T) {
	for _, ok := range []string{"", "/", "/healthz", "/api/health?full=1"} {
		if err := CheckHealthPath(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"healthz", "/a b", "/é", "/a\x00", "/" + strings.Repeat("a", 1024)} {
		if CheckHealthPath(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestCheckVariable(t *testing.T) {
	for _, ok := range []string{"DATABASE_URL", "_X", "node_env", "A1"} {
		if err := CheckVariable(ok, "x"); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "1A", "A-B", "A B", "PORT", "PATH", "HOME", "INNKEEPER_X", strings.Repeat("A", 129)} {
		if CheckVariable(bad, "x") == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	for _, bad := range []string{"a\x00b", strings.Repeat("x", MaxValue+1), "\xff"} {
		if CheckVariable("A", bad) == nil {
			t.Errorf("value %q was accepted", bad[:min(len(bad), 10)])
		}
	}
}

func TestCheckRuntime(t *testing.T) {
	php := []string{"8.4", "8.3"}
	for _, ok := range []Runtime{{"none", ""}, {"node", "22"}, {"node", "26"}, {"python", "3.12"}, {"php", "8.3"}} {
		if err := CheckRuntime(ok, php); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range []Runtime{{"", ""}, {"none", "1"}, {"node", "18"}, {"node", ""}, {"python", "2.7"}, {"php", "5.6"}, {"ruby", "3"}} {
		if CheckRuntime(bad, php) == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	if (Runtime{"node", "22"}).Name() != "node-22" || (Runtime{"none", ""}).Name() != "" {
		t.Error("runtime names")
	}
}
