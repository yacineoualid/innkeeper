// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

const (
	// outboundUnit loads the rules for what projects send out at boot, before
	// the network and before anything of a project runs.
	outboundUnit  = "innkeeper-outbound.service"
	outboundTable = "innkeeper-outbound"
	outboundFile  = "/etc/innkeeper/outbound.nft"
	// outboundCheckEvery is how often the agent looks whether they are loaded.
	outboundCheckEvery = 30 * time.Second
)

// outbound holds projects to their limits on what they send to other machines
// (ADR-0035, decision 14): with rules of the kernel's firewall for the
// project's user, as whom its containers' network programs run too. What a
// project sends to the node itself, such as to its databases, is not limited.
type outbound struct {
	root string
	log  *slog.Logger
	run  func(ctx context.Context, name string, args ...string) error
	out  func(ctx context.Context, name string, args ...string) (string, error)

	mu sync.Mutex
}

func newOutbound() *outbound { return &outbound{root: "/", log: slog.Default(), run: run, out: output} }

func (o *outbound) path(p string) string { return filepath.Join(o.root, p) }

// outboundRules are the rules for accounts, or none without any.
func outboundRules(accounts []*agentv1.AccountSpec) string {
	var closed, few []string
	speeds := map[uint32]uint64{}
	for _, a := range accounts {
		id, l := strconv.FormatUint(uint64(a.GetUid()), 10), a.GetLimits()
		if l.GetNoDirectMail() {
			closed = append(closed, id)
		}
		if l.GetFewNewConnections() {
			few = append(few, id)
		}
		if n := l.GetNetworkBitsPerSecond(); n > 0 {
			speeds[a.GetUid()] = n
		}
	}
	var b strings.Builder
	b.WriteString(`#!/usr/sbin/nft -f
# Written by innkeeper-agent (ADR-0035): what projects send to other machines.
# Changes here are overwritten.
`)
	fmt.Fprintf(&b, "table inet %[1]s\ndelete table inet %[1]s\n", outboundTable)
	if len(accounts) == 0 {
		return b.String()
	}
	uids := slices.Sorted(maps.Keys(speeds))
	fmt.Fprintf(&b, "table inet %s {\n", outboundTable)
	var elements []string
	for _, id := range uids {
		// What comes at once may be as much as a quarter of a second takes, so
		// that a single connection gets near the limit.
		rate := max(speeds[id]/8/1000, 1) // kbytes
		fmt.Fprintf(&b, "\tlimit speed%d { rate over %d kbytes/second burst %d kbytes }\n", id, rate, max(rate/4, 256))
		elements = append(elements, fmt.Sprintf("%d : \"speed%d\"", id, id))
	}
	set := func(name, typ string, elements []string) {
		if len(elements) > 0 {
			fmt.Fprintf(&b, "\t%s { type %s; elements = { %s } }\n", name, typ, strings.Join(elements, ", "))
		}
	}
	set("map speeds", "uid : limit", elements)
	set("set no_mail", "uid", closed)
	set("set few", "uid", few)
	if len(few) > 0 {
		b.WriteString("\tset starts { type uid; size 65535; flags dynamic; timeout 1m; }\n")
	}
	// What each project sent, for its numbers.
	b.WriteString("\tset sent { type uid; size 65535; flags dynamic; }\n")
	b.WriteString("\tchain out {\n\t\ttype filter hook output priority filter; policy accept;\n\t\toifname \"lo\" accept\n")
	if len(closed) > 0 {
		b.WriteString("\t\tmeta skuid @no_mail tcp dport 25 counter reject with tcp reset\n")
	}
	if len(few) > 0 {
		b.WriteString("\t\tct state new meta skuid @few add @starts { meta skuid limit rate over 100/second burst 200 packets } counter drop\n")
	}
	if len(uids) > 0 {
		b.WriteString("\t\tlimit name meta skuid map @speeds counter drop\n")
	}
	fmt.Fprintf(&b, "\t\tmeta skuid %d-%d add @sent { meta skuid counter }\n\t}\n}\n", account.MinUID, account.MaxUID)
	return b.String()
}

const outboundUnitFile = `# Written by innkeeper-agent (ADR-0035).
[Unit]
Description=Innkeeper: what projects send to other machines
DefaultDependencies=no
Conflicts=shutdown.target
Before=network-pre.target shutdown.target
Wants=network-pre.target
After=nftables.service local-fs.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=` + nftProgram + ` -f ` + outboundFile + `
ExecReload=` + nftProgram + ` -f ` + outboundFile + `

[Install]
WantedBy=multi-user.target
`

// keep writes the rules for the accounts that are in objects, and loads them
// unless they are loaded.
func (o *outbound) keep(ctx context.Context, objects []*agentv1.DesiredObject) error {
	var accounts []*agentv1.AccountSpec
	for _, obj := range objects {
		a := obj.GetAccount()
		if a == nil || obj.GetDeleted() || account.CheckUID(a.GetUid()) != nil {
			continue
		}
		accounts = append(accounts, a)
	}
	slices.SortFunc(accounts, func(a, b *agentv1.AccountSpec) int { return int(a.GetUid()) - int(b.GetUid()) })
	rules := outboundRules(accounts)
	none := len(accounts) == 0

	o.mu.Lock()
	defer o.mu.Unlock()
	if _, err := os.Stat(o.path(nftProgram)); err != nil {
		if none || !strings.Contains(rules, " drop") && !strings.Contains(rules, " reject") {
			return nil // without a limit, only the count of what was sent is missing
		}
		return errors.New("nftables is not installed: install the nftables package")
	}
	if _, err := os.Stat(o.path(outboundFile)); none && errors.Is(err, fs.ErrNotExist) {
		return nil // nobody was ever here
	}
	changed, err := writeIfChanged(o.path(outboundFile), []byte(rules))
	if err != nil {
		return err
	}
	// systemd reads the unit at the next boot; until then the agent loads the
	// rules itself.
	if _, err := writeIfChanged(o.path(filepath.Join(unitDir, outboundUnit)), []byte(outboundUnitFile)); err != nil {
		return err
	}
	link := o.path(filepath.Join(unitDir, "multi-user.target.wants", outboundUnit))
	if _, err := os.Lstat(link); err != nil {
		if err := sysfile.MkdirAll(filepath.Dir(link)); err != nil {
			return err
		}
		if err := os.Symlink(filepath.Join(unitDir, outboundUnit), link); err != nil {
			return err
		}
	}
	if !changed && (none || o.loaded(ctx)) {
		return nil
	}
	if err := o.run(ctx, nftProgram, "-f", outboundFile); err != nil {
		// The next try writes and loads them again.
		_ = os.Remove(o.path(outboundFile))
		return fmt.Errorf("load the rules for what projects send: %w", err)
	}
	return nil
}

func (o *outbound) loaded(ctx context.Context) bool {
	_, err := o.out(ctx, nftProgram, "list", "table", "inet", outboundTable)
	return err == nil
}

// background loads the rules again if they are gone, as when nftables's own
// service empties the rule set.
func (o *outbound) background(ctx context.Context) {
	for {
		if sleep(ctx, outboundCheckEvery); ctx.Err() != nil {
			return
		}
		o.check(ctx)
	}
}

func (o *outbound) check(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	b, err := os.ReadFile(o.path(outboundFile))
	if err != nil || !strings.Contains(string(b), "chain out") || o.loaded(ctx) {
		return
	}
	o.log.Warn("the rules for what projects send were gone; loading them again")
	if err := o.run(ctx, nftProgram, "-f", outboundFile); err != nil {
		o.log.Error("cannot load the rules for what projects send", "error", err)
	}
}

// sent returns how many bytes each account has sent to other machines since the
// rules were loaded, by its user ID.
func (o *outbound) sent(ctx context.Context) (map[uint32]uint64, error) {
	if _, err := os.Stat(o.path(outboundFile)); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	text, err := o.out(ctx, nftProgram, "--json", "--numeric", "list", "set", "inet", outboundTable, "sent")
	if err != nil {
		return nil, err
	}
	return parseSent([]byte(text))
}

func parseSent(b []byte) (map[uint32]uint64, error) {
	var list struct {
		Nftables []struct {
			Set *struct {
				Elem []struct {
					Elem struct {
						Val     uint32 `json:"val"`
						Counter struct {
							Bytes uint64 `json:"bytes"`
						} `json:"counter"`
					} `json:"elem"`
				} `json:"elem"`
			} `json:"set"`
		} `json:"nftables"`
	}
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("read what projects sent: %w", err)
	}
	out := map[uint32]uint64{}
	for _, n := range list.Nftables {
		if n.Set == nil {
			continue
		}
		for _, e := range n.Set.Elem {
			out[e.Elem.Val] = e.Elem.Counter.Bytes
		}
	}
	return out, nil
}
