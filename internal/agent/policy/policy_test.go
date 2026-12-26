// SPDX-License-Identifier: AGPL-3.0-only

package policy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// The module is loaded once, where there is SELinux, and again if that failed
// or if it changed.
func TestEnsure(t *testing.T) {
	root := t.TempDir()
	var loaded []string
	var fails error
	p := Policy{Root: root, Load: func(_ context.Context, name string) error {
		b, err := os.ReadFile(name) //nolint:gosec // the test's
		if err != nil || filepath.Base(name) != file {
			t.Errorf("%s: %v", name, err)
		}
		loaded = append(loaded, string(b))
		return fails
	}}
	ensure := func(want int) {
		t.Helper()
		if err := p.Ensure(t.Context()); (err == nil) != (fails == nil) {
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
	name := filepath.Join(root, "etc/innkeeper/selinux", file)
	if err := os.WriteFile(name, []byte("; an older one"), 0o600); err != nil {
		t.Fatal(err)
	}
	ensure(3)
	if left, err := os.ReadDir(filepath.Dir(name)); err != nil || len(left) != 1 {
		t.Errorf("left behind: %v, %v", left, err)
	}
}

// Nothing is allowed to a project's programs, nor to anything but systemd, the bus
// and Postfix.
func TestModule(t *testing.T) {
	rules := regexp.MustCompile(`(?m)^ *\(allow .*$`).FindAllString(module, -1)
	want := []string{
		"(allow init_t root_t (file (create)))",
		"(allow system_dbusd_t unconfined_service_t (fifo_file (read write)))",
		"(allow init_t unconfined_service_t (fifo_file (read)))",
		"  (allow postfix_master_t postfix_spool_t (sock_file (write getattr)))",
		"  (allow postfix_smtpd_t postfix_spool_t (sock_file (write getattr)))",
		"  (allow postfix_cleanup_t postfix_spool_t (sock_file (write getattr)))",
		"  (allow postfix_master_t unconfined_service_t (unix_stream_socket (connectto)))",
		"  (allow postfix_smtpd_t unconfined_service_t (unix_stream_socket (connectto)))",
		"  (allow postfix_cleanup_t unconfined_service_t (unix_stream_socket (connectto))))",
		"  (allow dovecot_t var_run_t (sock_file (write getattr)))",
		"  (allow dovecot_t unconfined_service_t (unix_stream_socket (connectto))))",
	}
	if len(rules) != len(want) {
		t.Fatalf("%d rules: %q", len(rules), rules)
	}
	for i, r := range want {
		if rules[i] != r {
			t.Errorf("%s, not %s", rules[i], r)
		}
	}
}
