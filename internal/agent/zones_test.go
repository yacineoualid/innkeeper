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
	"github.com/yacineoualid/innkeeper/internal/agent/powerdns"
)

type fakeNameServer struct {
	installed, runs, changed bool
	fail                     error
	zones                    map[string][]powerdns.RRSet
	last                     powerdns.Zone
}

func (f *fakeNameServer) Installed() bool { return f.installed }
func (f *fakeNameServer) Changed() bool   { return f.changed }

func (f *fakeNameServer) Ensure(context.Context) error {
	if f.fail != nil {
		return f.fail
	}
	f.installed, f.runs = true, true
	return nil
}

func (f *fakeNameServer) Stop(context.Context) error { f.runs = false; return nil }

func (f *fakeNameServer) ApplyZone(_ context.Context, z powerdns.Zone) error {
	f.zones[z.Name], f.last = z.Records, z
	return nil
}

func (f *fakeNameServer) DeleteZone(_ context.Context, name string) error {
	delete(f.zones, name)
	return nil
}

func (f *fakeNameServer) Zones(context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	for z := range f.zones {
		out[z] = true
	}
	return out, f.fail
}

func (f *fakeNameServer) has() string { return strings.Join(slices.Sorted(maps.Keys(f.zones)), " ") }

func zoneObj(id, name string, records ...*agentv1.ZoneRecords) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Id: id, Kind: "zone", Spec: &agentv1.DesiredObject_Zone{Zone: &agentv1.ZoneSpec{Name: name, Records: records}}}
}

func TestZones(t *testing.T) {
	server := &fakeNameServer{zones: map[string][]powerdns.RRSet{}}
	z := &zones{server: server, log: slog.New(slog.DiscardHandler)}
	var desired []*agentv1.DesiredObject
	var again []string
	z.useDesired(func(string) []*agentv1.DesiredObject { return desired })
	z.useRequeue(func(kind, id string) { again = append(again, kind+" "+id) })
	loads, rules := 0, ""
	z.limit = &nftRules{table: "innkeeper-dns", file: "/etc/innkeeper/dns.nft", unit: "innkeeper-dns.service", root: t.TempDir(), log: z.log}
	z.limit.out = func(context.Context, string, ...string) (string, error) { return "", nil }
	z.limit.run = func(context.Context, string, ...string) error {
		b, err := os.ReadFile(z.limit.path(z.limit.file))
		loads, rules = loads+1, string(b)
		return err
	}
	a := &agentv1.ZoneRecords{Name: "www.example.com.", Type: "A", Ttl: 60, Contents: []string{"192.0.2.1"}}
	one, two := zoneObj("z1", "example.com", a), zoneObj("z2", "example.org")
	expect := func(what string, r Result, want agentv1.ObjectState, says string) {
		t.Helper()
		if r.State != want || !strings.Contains(r.Message, says) {
			t.Errorf("%s: %+v, want %v with %q", what, r, want, says)
		}
	}
	const isReady, isFailed, isDeleted = agentv1.ObjectState_OBJECT_STATE_READY, agentv1.ObjectState_OBJECT_STATE_FAILED, agentv1.ObjectState_OBJECT_STATE_DELETED

	// Nobody is answered before there is a limit.
	expect("without nftables", z.Apply(bg, one), isFailed, "install the nftables package")
	if server.installed {
		t.Error("a name server without a limit")
	}
	if err := os.MkdirAll(z.limit.path("/usr/sbin"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(z.limit.path(nftProgram), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	expect("removed before there ever was one", z.Delete(bg, one), isDeleted, "")
	desired = []*agentv1.DesiredObject{one, two}
	expect("a zone", z.Apply(bg, one), isReady, "")
	expect("another", z.Apply(bg, two), isReady, "")
	if got := server.zones["example.com"]; len(got) != 1 || got[0].Name != "www.example.com." || got[0].TTL != 60 || got[0].Contents[0] != "192.0.2.1" || loads != 1 || !strings.Contains(rules, "udp dport 53") {
		t.Errorf("the name server has %+v; rules loaded %d times:\n%s", server.zones, loads, rules)
	}
	signed := zoneObj("z1", "example.com", a)
	signed.GetZone().Key = &agentv1.ZoneKey{Dnskey: "257 3 13 AAAA", Private: &agentv1.SealedValue{Value: "secret"}, Leaving: true}
	signed.GetZone().Copies = []*agentv1.ZoneCopy{{KeyName: "k1", Secret: &agentv1.SealedValue{Value: "c2VjcmV0"}, Notify: []string{"198.51.100.1"}}}
	expect("a signed one that is copied", z.Apply(bg, signed), isReady, "")
	if l := server.last; l.Key == nil || *l.Key != (powerdns.Key{DNSKEY: "257 3 13 AAAA", Private: "secret", Leaving: true}) || len(l.Copies) != 1 || l.Copies[0].Secret != "c2VjcmV0" || l.Copies[0].Notify[0] != "198.51.100.1" {
		t.Errorf("the name server got %+v", l)
	}
	for _, bad := range []*agentv1.DesiredObject{
		zoneObj("z3", ""), zoneObj("z3", "Example.net"), zoneObj("z3", "com"),
		{Id: "z3", Kind: "zone"},
		zoneObj("z3", "example.net", a), zoneObj("z3", "example.net", &agentv1.ZoneRecords{Name: "myexample.net.", Type: "A"}),
	} {
		expect("not a zone", z.Apply(bg, bad), isFailed, "")
	}
	server.fail = errors.New("port 53 is taken")
	expect("without a name server", z.Apply(bg, one), isFailed, "port 53 is taken")
	server.fail = nil

	// What is lost comes again, and what is nobody's goes.
	delete(server.zones, "example.org")
	server.zones["left.example"] = nil
	z.check(bg)
	if !slices.Equal(again, []string{"zone z2"}) || server.has() != "example.com" {
		t.Errorf("applied again: %v; the name server has %s", again, server.has())
	}
	again = nil
	server.zones["example.org"] = nil
	z.check(bg)
	if again != nil {
		t.Errorf("all is well, but %v", again)
	}
	server.changed = true
	z.check(bg)
	server.changed, server.fail = false, errors.New("PowerDNS does not run")
	z.check(bg)
	if !slices.Equal(again, []string{"zone z1", "zone z1"}) {
		t.Errorf("with other addresses, and when it does not run: %v", again)
	}
	server.fail = nil

	// Removed, and added again as another zone before the server heard of it.
	one.Deleted = true
	desired = append(desired, zoneObj("z4", "example.com"))
	server.zones["example.com"] = nil
	expect("removed", z.Delete(bg, one), isDeleted, "")
	if server.has() != "example.com example.org" || !server.runs {
		t.Errorf("the zone that is there again is gone: %s", server.has())
	}
	desired = []*agentv1.DesiredObject{one, two}
	expect("removed", z.Delete(bg, one), isDeleted, "")
	if server.has() != "example.org" || !server.runs {
		t.Errorf("the name server has %s, runs %v", server.has(), server.runs)
	}
	// Without a zone there is nothing to answer for.
	two.Deleted = true
	expect("the last", z.Delete(bg, two), isDeleted, "")
	if server.has() != "" || server.runs || strings.Contains(rules, "chain") {
		t.Errorf("left: %q, runs %v, rules:\n%s", server.has(), server.runs, rules)
	}
	server.zones["left.example"] = nil
	z.check(bg)
	if server.has() != "left.example" {
		t.Error("a name server that is somebody else's lost a zone")
	}
}

// TestDNSLimit has the kernel's own program read the rules, where this may run
// it.
func TestDNSLimit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rules.nft")
	if err := os.WriteFile(file, []byte(newZones().limit.text(dnsLimit)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("unshare", "-n", nftProgram, "list", "tables").Run(); err != nil {
		t.Skipf("cannot ask nft in a network of its own: %v", err)
	}
	if out, err := exec.Command("unshare", "-n", nftProgram, "-f", file).CombinedOutput(); err != nil { //nolint:gosec // the test's own file
		t.Errorf("nft: %v\n%s", err, out)
	}
}
