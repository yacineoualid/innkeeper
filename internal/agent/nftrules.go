// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// nftCheckEvery is how often the agent looks whether its rules are loaded.
const nftCheckEvery = 30 * time.Second

// nftRules keeps a table of rules in the kernel's firewall: in a file, loaded at
// boot by a unit of its own, before the network and before anything of a project
// runs.
type nftRules struct {
	table, file, unit string
	// about says what the rules are for, as in "what projects send to other
	// machines", and adr where that was decided.
	about, adr string
	// matters reports whether anything is lost without these rules.
	matters func(rules string) bool

	root string
	log  *slog.Logger
	run  func(ctx context.Context, name string, args ...string) error
	out  func(ctx context.Context, name string, args ...string) (string, error)

	mu sync.Mutex
}

func (n *nftRules) path(p string) string { return filepath.Join(n.root, p) }

// text is the file with rules: the table's content, or "" for no table.
func (n *nftRules) text(content string) string {
	head := fmt.Sprintf(`#!/usr/sbin/nft -f
# Written by innkeeper-agent (%[1]s): %[2]s.
# Changes here are overwritten.
table inet %[3]s
delete table inet %[3]s
`, n.adr, n.about, n.table)
	if content == "" {
		return head
	}
	return head + "table inet " + n.table + " {\n" + content + "}\n"
}

func (n *nftRules) unitFile() string {
	return `# Written by innkeeper-agent (` + n.adr + `).
[Unit]
Description=Innkeeper: ` + n.about + `
DefaultDependencies=no
Conflicts=shutdown.target
Before=network-pre.target shutdown.target
Wants=network-pre.target
After=nftables.service local-fs.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + nftProgram + ` -f ` + n.file + `
ExecReload=` + nftProgram + ` -f ` + n.file + `

[Install]
WantedBy=multi-user.target
`
}

// keep writes the table's content, "" for no table, and loads it unless it is
// loaded.
func (n *nftRules) keep(ctx context.Context, content string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	none := content == ""
	if _, err := os.Stat(n.path(nftProgram)); err != nil {
		if none || n.matters != nil && !n.matters(content) {
			return nil
		}
		return errors.New("nftables is not installed: install the nftables package")
	}
	if _, err := os.Stat(n.path(n.file)); none && errors.Is(err, fs.ErrNotExist) {
		return nil // there never were any
	}
	changed, err := writeIfChanged(n.path(n.file), []byte(n.text(content)))
	if err != nil {
		return err
	}
	// systemd reads the unit at the next boot; until then the agent loads the
	// rules itself.
	if _, err := writeIfChanged(n.path(filepath.Join(unitDir, n.unit)), []byte(n.unitFile())); err != nil {
		return err
	}
	link := n.path(filepath.Join(unitDir, "multi-user.target.wants", n.unit))
	if _, err := os.Lstat(link); err != nil {
		if err := sysfile.MkdirAll(filepath.Dir(link)); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(unitDir, n.unit), link); err != nil {
			return err
		}
	}
	if !changed && (none || n.loaded(ctx)) {
		return nil
	}
	if err := n.run(ctx, nftProgram, "-f", n.file); err != nil {
		// The next try writes and loads them again.
		_ = os.Remove(n.path(n.file))
		return fmt.Errorf("load the rules for %s: %w", n.about, err)
	}
	return nil
}

func (n *nftRules) loaded(ctx context.Context) bool {
	_, err := n.out(ctx, nftProgram, "list", "table", "inet", n.table)
	return err == nil
}

// background loads the rules again if they are gone, as when nftables's own
// service empties the rule set.
func (n *nftRules) background(ctx context.Context) {
	for {
		if sleep(ctx, nftCheckEvery); ctx.Err() != nil {
			return
		}
		n.check(ctx)
	}
}

func (n *nftRules) check(ctx context.Context) {
	n.mu.Lock()
	defer n.mu.Unlock()
	b, err := os.ReadFile(n.path(n.file))
	if err != nil || !strings.Contains(string(b), "\tchain ") || n.loaded(ctx) {
		return
	}
	n.log.Warn("rules were gone; loading them again", "rules", n.about)
	if err := n.run(ctx, nftProgram, "-f", n.file); err != nil {
		n.log.Error("cannot load rules", "rules", n.about, "error", err)
	}
}
