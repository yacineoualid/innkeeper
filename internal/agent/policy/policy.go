// SPDX-License-Identifier: AGPL-3.0-only

// Package policy has what the agent needs beyond SELinux's own policy, on
// servers that have it.
package policy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// Three permissions that AlmaLinux 9's policy lacks, for systemd and the bus
// alone. The agent runs in unconfined_service_t.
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
		load = semodule
	}
	if err := load(ctx, name); err != nil {
		return fmt.Errorf("SELinux did not take Innkeeper's rules: %w", err)
	}
	return os.Rename(name, filepath.Join(dir, file))
}

func semodule(ctx context.Context, name string) error {
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "semodule", "-i", name) //nolint:gosec // the agent's own file
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return errors.Join(err, errors.New(strings.TrimSpace(out.String())))
	}
	return nil
}
