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
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/inside"
)

const (
	outboundUnit  = "innkeeper-outbound.service"
	outboundTable = "innkeeper-outbound"
	outboundFile  = "/etc/innkeeper/outbound.nft"
)

// outbound holds projects to their limits on what they send to other machines
// (ADR-0035, decision 14): with rules of the kernel's firewall for the
// project's user, as whom its containers' network programs run too. What a
// project sends to the node itself, such as to its databases, is not limited here.
//
// Customers' projects do not reach the node's own network either, where a database or a printer
// may trust everybody who can reach it, nor the addresses at which a cloud provider tells the node
// about itself; and they make few connections to where others sign in (ADR-0052, decisions 19
// and 20).
type outbound struct{ *nftRules }

func newOutbound() *outbound {
	return &outbound{&nftRules{
		table: outboundTable, file: outboundFile, unit: outboundUnit, about: "what projects send to other machines", adr: "ADR-0035",
		// Without a limit, only the count of what was sent is missing.
		matters: func(rules string) bool {
			return strings.Contains(rules, " drop") || strings.Contains(rules, "@no_mail") || strings.Contains(rules, "@customers")
		},
		root: "/", log: slog.Default(), run: run, out: output,
	}}
}

// signInPorts are where others sign in over the network: SSH, Telnet, Windows with its files and
// its remote control, and remote desktops.
const signInPorts = "{ 22, 23, 135, 139, 445, 2222, 2323, 3389, 5900-5909, 5985, 5986 }"

// ownNetwork is what the node's own network has for customers' projects: the addresses that
// somebody opened, and those who resolve names.
type ownNetwork struct{ opened, resolvers []netip.Prefix }

// byFamily writes networks as nftables has them, for IPv4 and IPv6.
func byFamily(all []netip.Prefix) (four, six string) {
	var a, b []string
	for _, p := range inside.Distinct(all) {
		if p.Addr().Is4() {
			a = append(a, inside.Text(p))
		} else {
			b = append(b, inside.Text(p))
		}
	}
	return strings.Join(a, ", "), strings.Join(b, ", ")
}

// insideRules are a chain for what customers' projects send into the node's own network, and the
// rules that lead there.
func insideRules(n ownNetwork) (chain, rules string) {
	var b strings.Builder
	b.WriteString("\tchain inside {\n")
	to := func(networks []netip.Prefix, what string) {
		four, six := byFamily(networks)
		if four != "" {
			fmt.Fprintf(&b, "\t\tip daddr { %s } %sreturn\n", four, what)
		}
		if six != "" {
			fmt.Fprintf(&b, "\t\tip6 daddr { %s } %sreturn\n", six, what)
		}
	}
	// Whoever resolves names there does only that: at some providers, it is the machine that
	// tells the node about itself, too.
	to(n.resolvers, "meta l4proto { tcp, udp } th dport 53 ")
	to(n.opened, "")
	b.WriteString("\t\tcounter reject with icmpx type admin-prohibited\n\t}\n")
	four, six := inside.Closed()
	four4, _ := byFamily(four)
	_, six6 := byFamily(six)
	return b.String(), "\t\tmeta skuid @customers ip daddr { " + four4 + " } jump inside\n" +
		"\t\tmeta skuid @customers ip6 daddr { " + six6 + " } jump inside\n" +
		// More wait a little and go through: a connection asks again after some seconds.
		"\t\tct state new meta skuid @customers tcp dport " + signInPorts + " update @sign_ins { meta skuid limit rate over 10/minute burst 10 packets } counter drop\n"
}

// outboundRules are the rules for accounts, or "" without any.
func outboundRules(accounts []*agentv1.AccountSpec, network ownNetwork) string {
	if len(accounts) == 0 {
		return ""
	}
	var closed, few, customers []string
	speeds := map[uint32]uint64{}
	for _, a := range accounts {
		id, l := strconv.FormatUint(uint64(a.GetUid()), 10), a.GetLimits()
		if l.GetNoDirectMail() {
			closed = append(closed, id)
		}
		if l.GetFewNewConnections() {
			few = append(few, id)
		}
		if a.GetOfCustomer() {
			customers = append(customers, id)
		}
		if n := l.GetNetworkBitsPerSecond(); n > 0 {
			speeds[a.GetUid()] = n
		}
	}
	var b strings.Builder
	uids := slices.Sorted(maps.Keys(speeds))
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
	var toInside string
	if len(customers) > 0 {
		set("set customers", "uid", customers)
		b.WriteString("\tset sign_ins { type uid; size 65535; flags dynamic; timeout 10m; }\n")
		var chain string
		chain, toInside = insideRules(network)
		b.WriteString(chain)
	}
	// What each project sent, for its numbers.
	b.WriteString("\tset sent { type uid; size 65535; flags dynamic; }\n")
	b.WriteString("\tchain out {\n\t\ttype filter hook output priority filter; policy accept;\n" + webmailRules() + "\t\toifname \"lo\" accept\n")
	if len(closed) > 0 {
		b.WriteString("\t\tmeta skuid @no_mail tcp dport 25 counter reject with tcp reset\n")
	}
	b.WriteString(toInside)
	if len(few) > 0 {
		b.WriteString("\t\tct state new meta skuid @few add @starts { meta skuid limit rate over 100/second burst 200 packets } counter drop\n")
	}
	if len(uids) > 0 {
		b.WriteString("\t\tlimit name meta skuid map @speeds counter drop\n")
	}
	fmt.Fprintf(&b, "\t\tmeta skuid %d-%d add @sent { meta skuid counter }\n\t}\n", account.MinUID, account.MaxUID)
	return b.String()
}

// webmailRules let projects' webmail reach the mail server on the loopback, and nothing
// else: a program that all the internet talks to must not talk to the server's others
// (ADR-0039, decision 5).
//
// Those doors are for webmail alone. Nobody counts wrong passwords there.
func webmailRules() string {
	first, _ := post.WebmailUserID(account.MinUID)
	last, _ := post.WebmailUserID(account.MaxUID)
	of := fmt.Sprintf("\t\tmeta skuid %d-%d ", first, last)
	doors := fmt.Sprintf("{ %d, %d, %d }", post.WebmailIMAP, post.WebmailSieve, post.WebmailSMTP)
	return of + "meta l4proto != tcp counter reject\n" + of + "oifname != \"lo\" counter reject with tcp reset\n" +
		of + "tcp dport != " + doors + " counter reject with tcp reset\n" +
		fmt.Sprintf("\t\toifname \"lo\" tcp dport %s meta skuid != { 0, %d-%d } counter reject with tcp reset\n", doors, first, last)
}

// keep writes the rules for the accounts that are in objects, and loads them
// unless they are loaded.
func (o *outbound) keep(ctx context.Context, objects, firewalls []*agentv1.DesiredObject) error {
	var accounts []*agentv1.AccountSpec
	for _, obj := range objects {
		a := obj.GetAccount()
		if a == nil || obj.GetDeleted() || account.CheckUID(a.GetUid()) != nil {
			continue
		}
		accounts = append(accounts, a)
	}
	slices.SortFunc(accounts, func(a, b *agentv1.AccountSpec) int { return int(a.GetUid()) - int(b.GetUid()) })
	network, err := o.network(firewalls)
	if err != nil {
		return err
	}
	return o.nftRules.keep(ctx, outboundRules(accounts, network))
}

// network reads what customers' projects reach in the node's own network.
func (o *outbound) network(firewalls []*agentv1.DesiredObject) (ownNetwork, error) {
	var n ownNetwork
	for _, f := range firewalls {
		if f.GetDeleted() {
			continue
		}
		for _, s := range f.GetFirewall().GetInside() {
			// The control plane checked them. Once more, as they go into the firewall's rules.
			ok, err := inside.Check(s)
			if err != nil {
				return n, err
			}
			p, err := inside.Parse(ok)
			if err != nil {
				return n, err
			}
			n.opened = append(n.opened, p)
		}
	}
	// Of systemd-resolved, it has an address on the node itself.
	b, err := os.ReadFile(o.path("/etc/resolv.conf"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return n, err
	}
	for line := range strings.Lines(string(b)) {
		w := strings.Fields(line)
		if len(w) < 2 || w[0] != "nameserver" {
			continue
		}
		if a, err := netip.ParseAddr(w[1]); err == nil && inside.Is(a) {
			a = a.Unmap().WithZone("")
			n.resolvers = append(n.resolvers, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return n, nil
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
