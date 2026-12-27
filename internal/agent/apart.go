// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/neighbours"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// apartUnit has the kernel keep projects apart before anything of a project runs: what one opened
// to another's program before that would stay open.
const apartUnit = "innkeeper-neighbours.service"

// apart keeps the programs of one project from reaching what those of another open on the node,
// once there is a project that is not the host's own (ADR-0052, decision 18).
type apart struct {
	root string
	log  *slog.Logger
	// kernel has it so, or not. It does nothing if all is as it should be.
	kernel func(on bool) error

	mu sync.Mutex
	on bool
}

func newApart() *apart {
	return &apart{root: "/", log: slog.Default(), kernel: KeepApart}
}

// KeepApart has the kernel of this node keep projects apart, or not. The unit's program calls it at
// boot.
func KeepApart(on bool) error { return neighbours.Keep(neighbours.Root, account.MinUID, on) }

func (a *apart) unitFile() string {
	return `# Written by innkeeper-agent (ADR-0052).
[Unit]
Description=Innkeeper: keeps the programs of different projects apart
DefaultDependencies=no
Conflicts=shutdown.target
Before=basic.target network-pre.target shutdown.target
Wants=user.slice network-pre.target
After=user.slice local-fs.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/bin/innkeeperd neighbours

[Install]
WantedBy=multi-user.target
`
}

// keep looks at the node's accounts, and has them apart if one is a customer's.
func (a *apart) keep(objects []*agentv1.DesiredObject) error {
	on := slices.ContainsFunc(objects, func(o *agentv1.DesiredObject) bool { return !o.GetDeleted() && o.GetAccount().GetOfCustomer() })
	a.mu.Lock()
	defer a.mu.Unlock()
	a.on = on
	unit := filepath.Join(a.root, unitDir, apartUnit)
	link := filepath.Join(a.root, unitDir, "multi-user.target.wants", apartUnit)
	if !on {
		_, err := os.Lstat(unit)
		if errors.Is(err, fs.ErrNotExist) {
			return nil // they never were
		}
		// The unit goes last: with it, this is tried again.
		return errors.Join(err, a.kernel(false), remove(link), remove(unit))
	}
	if _, err := writeIfChanged(unit, []byte(a.unitFile())); err != nil {
		return err
	}
	if _, err := os.Lstat(link); err != nil {
		if err := sysfile.MkdirAll(filepath.Dir(link)); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(unitDir, apartUnit), link); err != nil {
			return err
		}
	}
	return a.kernel(true)
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// background has them apart again if somebody took the program away, or if the control group that
// has all projects is another one.
func (a *apart) background(ctx context.Context) {
	failed := false
	for {
		if sleep(ctx, nftCheckEvery); ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		var err error
		if a.on {
			err = a.kernel(true)
		}
		a.mu.Unlock()
		if err != nil && !failed {
			a.log.Error("projects on this server can reach what others open there", "error", err)
		}
		failed = err != nil
	}
}
