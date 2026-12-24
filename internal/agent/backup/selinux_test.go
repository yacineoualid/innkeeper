// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The rule for the backups' sandbox is loaded once, where there is SELinux,
// and again if that failed or if it changed.
func TestPolicy(t *testing.T) {
	root := t.TempDir()
	var loaded []string
	var fails error
	h := &Host{Root: root, Tool: func(context.Context, string) error { return nil }, LoadPolicy: func(_ context.Context, name string) error {
		b, err := os.ReadFile(name) //nolint:gosec // the test's
		if err != nil || filepath.Base(name) != policyFile {
			t.Errorf("%s: %v", name, err)
		}
		loaded = append(loaded, string(b))
		return fails
	}}
	ensure := func(want int) {
		t.Helper()
		if err := h.EnsureTool(t.Context()); (err == nil) != (fails == nil) {
			t.Error(err)
		}
		if len(loaded) != want {
			t.Errorf("it was loaded %d times, not %d", len(loaded), want)
		}
	}
	ensure(0) // there is no SELinux
	if err := errors.Join(os.MkdirAll(filepath.Join(root, "sys/fs/selinux"), 0o700), os.WriteFile(filepath.Join(root, "sys/fs/selinux/enforce"), []byte("1"), 0o600)); err != nil {
		t.Fatal(err)
	}
	fails = errors.New("no space")
	ensure(1)
	fails = nil
	ensure(2)
	ensure(2)
	if !strings.Contains(loaded[1], "\n(allow init_t root_t (file (create)))\n") || strings.Count(loaded[1], "(allow ") != 1 {
		t.Errorf("the rule: %s", loaded[1])
	}
	name := filepath.Join(root, "etc/innkeeper/selinux", policyFile)
	if err := os.WriteFile(name, []byte("; an older one"), 0o600); err != nil {
		t.Fatal(err)
	}
	ensure(3)
	if left, err := os.ReadDir(filepath.Dir(name)); err != nil || len(left) != 1 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}
