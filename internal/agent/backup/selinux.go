// SPDX-License-Identifier: AGPL-3.0-only

package backup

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

// The services that make and read backups see an empty root, onto which
// systemd mounts the few files and folders that they need. That root has the
// label of "/". SELinux's policy on AlmaLinux 9 lets systemd make folders with
// this label, and no files, so nothing could be mounted over a single file and
// the service did not start. This is what it lacks, and nothing more.
const (
	policyFile = "innkeeper-backup.cil"
	policy     = `; Written by innkeeper-agent (ADR-0028): systemd makes the empty files over
; which it mounts what the backups' services see.
(allow init_t root_t (file (create)))
`
)

// policies is held while a policy module is loaded.
var policies sync.Mutex

// ensurePolicy loads Innkeeper's policy module for backups, on a server with
// SELinux. The file in place says that it is loaded.
func (h *Host) ensurePolicy(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(h.Root, "sys/fs/selinux/enforce")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	policies.Lock()
	defer policies.Unlock()
	dir := filepath.Join(h.Root, "etc/innkeeper/selinux")
	if was, err := os.ReadFile(filepath.Join(dir, policyFile)); err == nil && string(was) == policy { //nolint:gosec // root's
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
	name := filepath.Join(made, policyFile)
	if err := os.WriteFile(name, []byte(policy), 0o600); err != nil {
		return err
	}
	load := h.LoadPolicy
	if load == nil {
		load = semodule
	}
	if err := load(ctx, name); err != nil {
		return fmt.Errorf("SELinux did not take Innkeeper's rule for backups: %w", err)
	}
	return os.Rename(name, filepath.Join(dir, policyFile))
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
