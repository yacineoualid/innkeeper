// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
)

func limited(name string, uid uint32, l *agentv1.AccountLimits) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Id: name, Kind: "account", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: name, Uid: uid, Limits: l}}}
}

func TestOutboundRules(t *testing.T) {
	rules := outboundRules([]*agentv1.AccountSpec{
		limited("anna", 100000, &agentv1.AccountLimits{NoDirectMail: true, FewNewConnections: true, NetworkBitsPerSecond: 100e6}).GetAccount(),
		limited("bert", 100001, &agentv1.AccountLimits{NetworkBitsPerSecond: 1e6}).GetAccount(),
		limited("carl", 100002, &agentv1.AccountLimits{NoDirectMail: true}).GetAccount(),
		limited("dora", 100003, &agentv1.AccountLimits{}).GetAccount(),
	}, ownNetwork{})
	rules = newOutbound().text(rules)
	const want = `table inet innkeeper-outbound
delete table inet innkeeper-outbound
table inet innkeeper-outbound {
	limit speed100000 { rate over 12500 kbytes/second burst 3125 kbytes }
	limit speed100001 { rate over 125 kbytes/second burst 256 kbytes }
	map speeds { type uid : limit; elements = { 100000 : "speed100000", 100001 : "speed100001" } }
	set no_mail { type uid; elements = { 100000, 100002 } }
	set few { type uid; elements = { 100000 } }
	set starts { type uid; size 65535; flags dynamic; timeout 1m; }
	set sent { type uid; size 65535; flags dynamic; }
	chain out {
		type filter hook output priority filter; policy accept;
		meta skuid 910000000-910099999 meta l4proto != tcp counter reject
		meta skuid 910000000-910099999 oifname != "lo" counter reject with tcp reset
		meta skuid 910000000-910099999 tcp dport != { 143, 4190, 10587 } counter reject with tcp reset
		oifname "lo" tcp dport { 143, 4190, 10587 } meta skuid != { 0, 910000000-910099999 } counter reject with tcp reset
		oifname "lo" accept
		meta skuid @no_mail tcp dport 25 counter reject with tcp reset
		ct state new meta skuid @few add @starts { meta skuid limit rate over 100/second burst 200 packets } counter drop
		limit name meta skuid map @speeds counter drop
		meta skuid 100000-199999 add @sent { meta skuid counter }
	}
}
`
	if _, got, _ := strings.Cut(rules, "overwritten.\n"); got != want {
		t.Errorf("rules\n%s\nwant\n%s", got, want)
	}
	if got := newOutbound().text(outboundRules(nil, ownNetwork{})); strings.Contains(got, "chain") || !strings.Contains(got, "delete table") {
		t.Errorf("for nobody:\n%s", got)
	}
	nftTakes(t, rules)
}

// TestInsideRules: customers' projects do not reach the node's own network, but for what somebody
// opened, and few places where others sign in.
func TestInsideRules(t *testing.T) {
	anna, bert := limited("anna", 100000, nil).GetAccount(), limited("bert", 100001, nil).GetAccount()
	bert.OfCustomer = true
	o := newOutbound()
	o.root = t.TempDir()
	if err := os.MkdirAll(o.path("etc"), 0o750); err != nil {
		t.Fatal(err)
	}
	// Those who resolve names inside, on the node itself, and on the internet.
	if err := os.WriteFile(o.path("etc/resolv.conf"), []byte("# nameserver 10.9.9.9\nsearch example.com\nnameserver 169.254.169.254\nnameserver 127.0.0.53\nnameserver 1.1.1.1\nnameserver fe80::1%eth0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	network, err := o.network([]*agentv1.DesiredObject{
		{Kind: FirewallKind, Spec: &agentv1.DesiredObject_Firewall{Firewall: &agentv1.FirewallSpec{Inside: []string{"10.0.0.5", "10.0.0.0/24", "192.168.1.7", "fd12::5"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rules := outboundRules([]*agentv1.AccountSpec{anna, bert}, network)
	const want = `	set customers { type uid; elements = { 100001 } }
	set sign_ins { type uid; size 65535; flags dynamic; timeout 10m; }
	chain inside {
		ip daddr { 169.254.169.254 } meta l4proto { tcp, udp } th dport 53 return
		ip6 daddr { fe80::1 } meta l4proto { tcp, udp } th dport 53 return
		ip daddr { 10.0.0.0/24, 192.168.1.7 } return
		ip6 daddr { fd12::5 } return
		counter reject with icmpx type admin-prohibited
	}
	set sent { type uid; size 65535; flags dynamic; }
	chain out {
		type filter hook output priority filter; policy accept;
`
	const then = `		oifname "lo" accept
		meta skuid @customers ip daddr { 10.0.0.0/8, 100.64.0.0/10, 168.63.129.16, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.168.0.0/16, 224.0.0.0/4, 255.255.255.255 } jump inside
		meta skuid @customers ip6 daddr { fc00::/7, fe80::/10, fec0::/10, ff00::/8 } jump inside
		ct state new meta skuid @customers tcp dport { 22, 23, 135, 139, 445, 2222, 2323, 3389, 5900-5909, 5985, 5986 } update @sign_ins { meta skuid limit rate over 10/minute burst 10 packets } counter drop
		meta skuid 100000-199999 add @sent { meta skuid counter }
	}
`
	if !strings.HasPrefix(rules, want) || !strings.HasSuffix(rules, then) {
		t.Errorf("rules\n%s\nwant\n%s…\n%s", rules, want, then)
	}
	if !o.matters(rules) {
		t.Error("nobody would miss them")
	}
	nftTakes(t, o.text(rules))
	// The host's own have none of it.
	if rules := outboundRules([]*agentv1.AccountSpec{anna}, network); strings.Contains(rules, "inside") || strings.Contains(rules, "sign_ins") {
		t.Errorf("without a customer\n%s", rules)
	}
	nftTakes(t, o.text(outboundRules([]*agentv1.AccountSpec{bert}, ownNetwork{})))
	// Nothing goes into the rules that is not an address, nor what tells the node about itself.
	for _, bad := range []string{"10.0.0.5 } accept", "169.254.169.254", "0.0.0.0/0"} {
		if _, err := o.network([]*agentv1.DesiredObject{{Spec: &agentv1.DesiredObject_Firewall{Firewall: &agentv1.FirewallSpec{Inside: []string{bad}}}}}); err == nil {
			t.Errorf("took %q", bad)
		}
	}
}

// nftTakes has the kernel's own program read rules, where this may run it.
func nftTakes(t *testing.T, rules string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "rules.nft")
	if err := os.WriteFile(file, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("unshare", "-n", nftProgram, "list", "tables").Run(); err != nil {
		t.Skipf("cannot ask nft in a network of its own: %v", err)
	}
	if out, err := exec.Command("unshare", "-n", nftProgram, "-f", file).CombinedOutput(); err != nil { //nolint:gosec // the test's own file
		t.Errorf("nft: %v\n%s", err, out)
	}
}

func TestOutboundKeep(t *testing.T) {
	o := newOutbound()
	o.root, o.log = t.TempDir(), slog.New(slog.DiscardHandler)
	loaded, loads := false, 0
	var refuse error
	o.run = func(_ context.Context, name string, args ...string) error {
		if name != nftProgram || len(args) != 2 || args[0] != "-f" || args[1] != outboundFile {
			t.Errorf("ran %s %v", name, args)
		}
		loads++
		if refuse != nil {
			return refuse
		}
		b, err := os.ReadFile(o.path(outboundFile))
		if err != nil {
			t.Error(err)
		}
		loaded = strings.Contains(string(b), "chain out")
		return nil
	}
	o.out = func(context.Context, string, ...string) (string, error) {
		if !loaded {
			return "", errors.New("no such file or directory")
		}
		return "", nil
	}
	anna := limited("anna", 100000, &agentv1.AccountLimits{NoDirectMail: true})
	free := limited("bert", 100001, &agentv1.AccountLimits{})
	keep := func(want int, objects ...*agentv1.DesiredObject) {
		t.Helper()
		if err := o.keep(t.Context(), objects, nil); err != nil {
			t.Fatal(err)
		}
		if loads != want {
			t.Errorf("loaded %d times, want %d", loads, want)
		}
	}
	// Without nftables, only somebody with a limit misses it.
	keep(0, free)
	if err := o.keep(t.Context(), []*agentv1.DesiredObject{anna}, nil); err == nil || !strings.Contains(err.Error(), "install the nftables package") {
		t.Errorf("without nftables: %v", err)
	}
	if err := os.MkdirAll(o.path("usr/sbin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.path(nftProgram), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Without a project, nothing is written. What one sends is counted also if it
	// has no limit.
	keep(0)
	if _, err := os.Stat(o.path(outboundFile)); err == nil {
		t.Error("rules for nobody")
	}
	keep(1, free)
	if to, err := os.Readlink(o.path(unitDir + "/multi-user.target.wants/" + outboundUnit)); err != nil || to != unitDir+"/"+outboundUnit {
		t.Errorf("at boot: %q, %v", to, err)
	}
	keep(2, free, anna)
	keep(2, free, anna)
	loaded = false // somebody emptied the rule set
	o.check(t.Context())
	if loads != 3 || !loaded {
		t.Errorf("rules that were gone: loaded %d times", loads)
	}
	o.check(t.Context())
	// Another speed, and the kernel says no: the next try loads it.
	anna.GetAccount().Limits.NetworkBitsPerSecond = 5e6
	refuse = errors.New("Operation not supported")
	if err := o.keep(t.Context(), []*agentv1.DesiredObject{anna}, nil); err == nil {
		t.Error("rules that could not be loaded were kept")
	}
	refuse = nil
	keep(5, anna)
	// With nobody left there are none.
	anna.Deleted = true
	keep(6, anna)
	if loaded {
		t.Error("rules are left for nobody")
	}
	keep(6, anna)
	o.check(t.Context())
	if loads != 6 {
		t.Errorf("empty rules were loaded %d times", loads-5)
	}
}

func TestParseSent(t *testing.T) {
	const text = `{"nftables": [{"metainfo": {"version": "1.0.9", "json_schema_version": 1}}, {"set": {"family": "inet", "name": "sent",
		"table": "innkeeper-outbound", "type": "uid", "handle": 2, "size": 65535, "flags": ["dynamic"], "elem": [
		{"elem": {"val": 100000, "counter": {"packets": 5, "bytes": 640}}}, {"elem": {"val": 100001, "counter": {"packets": 3, "bytes": 384}}}]}}]}`
	got, err := parseSent([]byte(text))
	if want := map[uint32]uint64{100000: 640, 100001: 384}; err != nil || !maps.Equal(got, want) {
		t.Errorf("sent %v, %v; want %v", got, err, want)
	}
	// Nobody sent anything yet: the set has no elements.
	if got, err := parseSent([]byte(`{"nftables": [{"metainfo": {}}, {"set": {"name": "sent"}}]}`)); err != nil || len(got) != 0 {
		t.Errorf("of nobody: %v, %v", got, err)
	}
	if _, err := parseSent([]byte("nothing")); err == nil {
		t.Error("read what is not JSON")
	}
}

// TestAccountOutbound: an account that is applied or removed changes the rules,
// and other limits on PHP have its sites applied again.
func TestAccountOutbound(t *testing.T) {
	a, _, _, _ := testAccounts(t)
	a.outbound = newOutbound()
	a.outbound.root, a.outbound.log = a.root, slog.New(slog.DiscardHandler)
	loads := 0
	a.outbound.run = func(context.Context, string, ...string) error { loads++; return nil }
	a.outbound.out = func(context.Context, string, ...string) (string, error) { return "", nil }
	shop := accountObj("a", "shop", 100000, 1, false)
	blog := &agentv1.DesiredObject{Id: "s1", Kind: "site", Spec: &agentv1.DesiredObject_Site{Site: &agentv1.SiteSpec{Account: "shop"}}}
	other := &agentv1.DesiredObject{Id: "s2", Kind: "site", Spec: &agentv1.DesiredObject_Site{Site: &agentv1.SiteSpec{Account: "other"}}}
	a.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind == "site" {
			return []*agentv1.DesiredObject{other, blog}
		}
		return []*agentv1.DesiredObject{shop}
	})
	var again []string
	a.useRequeue(func(kind, id string) { again = append(again, kind+" "+id) })
	apply := func(state agentv1.ObjectState, wantLoads int, wantAgain ...string) {
		t.Helper()
		if r := a.Apply(bg, shop); r.State != state {
			t.Errorf("Apply = %+v", r)
		}
		if loads != wantLoads || !slices.Equal(again, wantAgain) {
			t.Errorf("rules loaded %d times and %v applied again, want %d and %v", loads, again, wantLoads, wantAgain)
		}
		again = nil
	}
	ready := agentv1.ObjectState_OBJECT_STATE_READY
	apply(ready, 0)
	l := shop.GetAccount().GetLimits()
	l.PhpRequests = 5
	apply(ready, 0, "site s1")
	apply(ready, 0)
	l.NoDirectMail = true
	apply(agentv1.ObjectState_OBJECT_STATE_DEGRADED, 0) // no nftables here
	if err := os.MkdirAll(a.path("usr/sbin"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.path(nftProgram), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	apply(ready, 1)
	shop.Deleted = true
	if r := a.Delete(bg, shop); r.State != agentv1.ObjectState_OBJECT_STATE_DELETED || loads != 2 {
		t.Errorf("Delete = %+v, rules loaded %d times", r, loads)
	}
	if b, err := os.ReadFile(a.path(outboundFile)); err != nil || strings.Contains(string(b), "100000") {
		t.Errorf("the rules still have the account: %v\n%s", err, b)
	}
}
