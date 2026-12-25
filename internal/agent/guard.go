// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

const (
	// GuardKind is the kind of the object with the bans, whose ID is the
	// node's.
	GuardKind = "guard"

	guardTable = "innkeeper-guard"
	// guardFile has the bans as nftables reads them. The agent writes it anew
	// after each start of the node, with the time that is left of each.
	guardFile = "/run/innkeeper-guard.nft"
)

// guard keeps banned addresses from SSH, the panel and the agents' port
// (ADR-0029, decisions 14 to 16). Its table is apart from the firewall's, and
// what it drops stays dropped whatever ufw, firewalld or others accept.
type guard struct {
	root string
	log  *slog.Logger
	now  func() time.Time
	run  func(ctx context.Context, name string, args ...string) error
	out  func(ctx context.Context, name string, args ...string) (string, error)
	// sshPorts finds the ports of sshd.
	sshPorts func(ctx context.Context) ([]uint32, error)
	requeue  func(kind, id string)

	mu sync.Mutex
	// id is the object's, and ports and bans are what was loaded last.
	id    string
	ports []uint32
	bans  map[string]time.Time
}

func newGuard(sshPorts func(ctx context.Context) ([]uint32, error)) *guard {
	return &guard{log: slog.Default(), now: time.Now, run: run, out: output, sshPorts: sshPorts}
}

func (g *guard) useRequeue(requeue func(kind, id string)) { g.requeue = requeue }

func (g *guard) path(p string) string { return filepath.Join(g.root, p) }

// Apply has nftables drop new connections of the banned addresses.
func (g *guard) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetGuard()
	if spec == nil {
		return failed("BadSpec", "the object has no bans")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	ssh, err := g.sshPorts(ctx)
	if err != nil {
		return failed("SystemError", err.Error())
	}
	ports := slices.Compact(slices.Sorted(slices.Values(append(ssh, spec.GetPorts()...))))
	now, bans := g.now(), map[string]time.Time{}
	for _, b := range spec.GetBans() {
		p, err := parseSource(b.GetAddress())
		if err != nil {
			return failed("BadSpec", err.Error())
		}
		if until := b.GetUntil().AsTime(); until.After(now) {
			bans[p.String()] = until
		}
	}
	g.id = obj.GetId()
	if _, err := os.Stat(g.path(nftProgram)); errors.Is(err, os.ErrNotExist) {
		if len(bans) == 0 {
			return ready()
		}
		return failed("SystemError", "nftables is not installed: install the nftables package")
	}
	if g.same(ports, bans, now) && g.loaded(ctx) {
		return ready()
	}
	if err := g.load(ctx, ports, bans, now); err != nil {
		return failed("SystemError", err.Error())
	}
	return ready()
}

// same reports whether these are the bans that nftables has. It ends each by
// itself, so those that are over make no difference.
func (g *guard) same(ports []uint32, bans map[string]time.Time, now time.Time) bool {
	if g.bans == nil || !slices.Equal(ports, g.ports) {
		return false
	}
	last := 0
	for a, until := range g.bans {
		if !until.After(now) {
			continue
		}
		last++
		if !bans[a].Equal(until) {
			return false
		}
	}
	return last == len(bans)
}

func (g *guard) load(ctx context.Context, ports []uint32, bans map[string]time.Time, now time.Time) error {
	if err := sysfile.Write(g.path(guardFile), []byte(guardRules(ports, bans, now)), 0o600); err != nil {
		return err
	}
	if err := g.run(ctx, nftProgram, "-f", guardFile); err != nil {
		g.bans = nil
		return fmt.Errorf("nftables refuses the bans: %w", err)
	}
	g.ports, g.bans = ports, bans
	return nil
}

func (g *guard) loaded(ctx context.Context) bool {
	_, err := g.out(ctx, nftProgram, "list", "chain", "inet", guardTable, "input")
	return err == nil
}

// Delete takes all bans off the node.
func (g *guard) Delete(ctx context.Context, _ *agentv1.DesiredObject) Result {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.id, g.bans = "", nil
	if _, err := os.Stat(g.path(nftProgram)); errors.Is(err, os.ErrNotExist) {
		return deleted()
	}
	if err := sysfile.Write(g.path(guardFile), []byte(guardHeader), 0o600); err != nil {
		return failed("SystemError", err.Error())
	}
	if err := g.run(ctx, nftProgram, "-f", guardFile); err != nil {
		return failed("SystemError", err.Error())
	}
	return deleted()
}

// background loads the bans again if they are gone, and when sshd is on another
// port.
func (g *guard) background(ctx context.Context) {
	for {
		if sleep(ctx, firewallCheckEvery); ctx.Err() != nil {
			return
		}
		g.check(ctx)
	}
}

func (g *guard) check(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.id == "" || g.bans == nil || g.requeue == nil {
		return
	}
	ssh, err := g.sshPorts(ctx)
	if err != nil {
		return
	}
	moved := slices.ContainsFunc(ssh, func(p uint32) bool { return !slices.Contains(g.ports, p) })
	if moved || !g.loaded(ctx) {
		g.bans = nil
		g.requeue(GuardKind, g.id)
	}
}

const guardHeader = `#!/usr/sbin/nft -f
# Written by innkeeper-agent (ADR-0029): addresses that failed to sign in again
# and again. "innkeeper-core guard unban ADDRESS" lifts a ban.
table inet ` + guardTable + `
delete table inet ` + guardTable + `
`

// guardRules writes the bans. Connections that are open stay, and so does
// everything but the ports.
func guardRules(ports []uint32, bans map[string]time.Time, now time.Time) string {
	if len(ports) == 0 {
		return guardHeader
	}
	var v4, v6 []string
	for a, until := range bans {
		// nftables takes no part of a second.
		e := fmt.Sprintf("%s timeout %ds", strings.TrimSuffix(a, "/32"), max(int(until.Sub(now).Round(time.Second).Seconds()), 1))
		if strings.Contains(a, ":") {
			v6 = append(v6, e)
		} else {
			v4 = append(v4, e)
		}
	}
	set := func(name, kind string, list []string) string {
		s := "\tset " + name + " {\n\t\ttype " + kind + "\n\t\tflags interval, timeout\n"
		if len(list) > 0 {
			slices.Sort(list)
			s += "\t\telements = {\n\t\t\t" + strings.Join(list, ",\n\t\t\t") + "\n\t\t}\n"
		}
		return s + "\t}\n"
	}
	names := make([]string, 0, len(ports))
	for _, p := range ports {
		names = append(names, strconv.FormatUint(uint64(p), 10))
	}
	return guardHeader + "table inet " + guardTable + " {\n" + set("banned4", "ipv4_addr", v4) + set("banned6", "ipv6_addr", v6) + `	chain input {
		type filter hook input priority filter - 10; policy accept;
		iifname "lo" accept
		ct state != new accept
		tcp dport != { ` + strings.Join(names, ", ") + ` } accept
		ip saddr @banned4 drop
		ip6 saddr @banned6 drop
	}
}
`
}
