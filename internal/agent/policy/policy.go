// SPDX-License-Identifier: AGPL-3.0-only

// Package policy has what the agent needs beyond SELinux's own policy, on
// servers that have it.
package policy

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

// What AlmaLinux 9's policy lacks, for systemd, the bus and Postfix alone. The
// agent and ik-mail run in unconfined_service_t.
const (
	file   = "innkeeper-agent.cil"
	module = `; Written by innkeeper-agent. Changes here are overwritten.
;
; The services that make and read backups see an empty root (ADR-0028), onto
; which systemd mounts the few files and folders that they need. That root has
; the label of "/". systemd may make folders with this label, but no files over
; which it could mount one.
(allow init_t root_t (file (create)))
; The agent has systemd run Podman, and what reads backups, with pipes of its own
; as their input and output (ADR-0026). The bus's broker passes the pipes on,
; and systemd takes them.
(allow system_dbusd_t unconfined_service_t (fifo_file (read write)))
(allow init_t unconfined_service_t (fifo_file (read)))
; Postfix asks ik-mail which domains there are, and shows it what goes out
; (ADR-0037), over sockets below its queue.
(optional innkeeper_mail
  (allow postfix_master_t postfix_spool_t (sock_file (write getattr)))
  (allow postfix_smtpd_t postfix_spool_t (sock_file (write getattr)))
  (allow postfix_cleanup_t postfix_spool_t (sock_file (write getattr)))
  (allow postfix_master_t unconfined_service_t (unix_stream_socket (connectto)))
  (allow postfix_smtpd_t unconfined_service_t (unix_stream_socket (connectto)))
  (allow postfix_cleanup_t unconfined_service_t (unix_stream_socket (connectto))))
; Dovecot brings ik-mail messages that somebody moved into Junk or out of it
; (ADR-0038).
(optional innkeeper_mail_learn
  (allow dovecot_t var_run_t (sock_file (write getattr)))
  (allow dovecot_t unconfined_service_t (unix_stream_socket (connectto))))
`
)

// Policy loads the agent's module once.
type Policy struct {
	// Root is where the file system starts: "/", or a test's folder.
	Root string
	// Load loads a module from a file; nil has semodule do it.
	Load func(ctx context.Context, name string) error
}

// loading is held while a module is loaded.
var loading sync.Mutex

// Ensure loads the module on a server with SELinux, unless it is loaded. The
// file in place says that it is.
func (p Policy) Ensure(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(p.Root, "sys/fs/selinux/enforce")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	loading.Lock()
	defer loading.Unlock()
	dir := filepath.Join(p.Root, "etc/innkeeper/selinux")
	if was, err := os.ReadFile(filepath.Join(dir, file)); err == nil && string(was) == module { //nolint:gosec // root's
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // nothing in it is secret
		return err
	}
	// The module has the name of its file.
	made, err := os.MkdirTemp(dir, ".new-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(made) }()
	name := filepath.Join(made, file)
	if err := os.WriteFile(name, []byte(module), 0o600); err != nil {
		return err
	}
	load := p.Load
	if load == nil {
		load = func(ctx context.Context, name string) error {
			return webstack.ExecRunner{}.Run(ctx, nil, "semodule", "-i", name)
		}
	}
	if err := load(ctx, name); err != nil {
		return fmt.Errorf("SELinux did not take Innkeeper's rules: %w", err)
	}
	return os.Rename(name, filepath.Join(dir, file))
}
