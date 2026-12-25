// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"encoding/base64"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// zoneSpec is a zone as a server has it.
func (h *harness) zoneSpec(node uuid.UUID, id string) *agentv1.ZoneSpec {
	h.t.Helper()
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: zone.Kind, ObjectID: uuid.MustParse(id)})
	if err != nil {
		h.t.Fatal(err)
	}
	obj := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, obj); err != nil {
		h.t.Fatal(err)
	}
	return obj.GetZone()
}

func (h *harness) ownAddresses(node uuid.UUID, addresses ...string) {
	h.t.Helper()
	h.exec(`UPDATE nodes SET facts = jsonb_build_object('addresses', to_jsonb($2::text[])) WHERE id = $1`, node, addresses)
}

// TestNameServers: each name is a server's, with its addresses, and the zones
// follow all changes (ADR-0036, decisions 18 to 21).
func TestNameServers(t *testing.T) {
	h := newHarness(t)
	first := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.example.com", "ns2.example.com")
	h.svc.cfg.Resolver = addressBook{"ns1.example.com": "192.0.2.10", "ns2.example.com": "192.0.2.10"}
	servers := nameServerHandler{h.svc}
	id := must[*hostingv1.CreateZoneResponse](h)(zoneHandler{h.svc}.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: h.mustCreate("shop", first.String()).GetId(), Name: "example.com"})).GetZone().GetId()
	refresh := func() {
		t.Helper()
		h.now = h.now.Add(time.Minute)
		if err := h.svc.refreshNameServers(bg); err != nil {
			t.Fatal(err)
		}
		h.sync()
	}
	about := func() *hostingv1.GetNameServersResponse {
		t.Helper()
		return must[*hostingv1.GetNameServersResponse](h)(servers.GetNameServers(h.owner, &hostingv1.GetNameServersRequest{}))
	}
	glue := func(node uuid.UUID) string {
		_, z := h.zoneOn(node, id)
		var out []string
		for _, l := range strings.Split(z, "\n") {
			if n, rest, _ := strings.Cut(l, ".example.com. "); strings.HasPrefix(l, "ns") {
				out = append(out, n+" "+rest)
			}
		}
		return strings.Join(out, ", ")
	}
	refresh()
	if g := glue(first); g != "ns1 A 192.0.2.10, ns1 AAAA 2001:db8::10, ns2 A 192.0.2.10, ns2 AAAA 2001:db8::10" {
		t.Errorf("one server by both names: %s", g)
	}
	a := about()
	if n := a.GetNames(); len(n) != 2 || n[1].GetNodeName() != "main" || !n[1].GetLeadsThere() || !a.GetOneAddress() || a.GetZones() != 1 || len(a.GetServers()) != 1 || !a.GetServers()[0].GetInSetup() {
		t.Errorf("one server: %v", a)
	}

	// Another one joins. It gets the zones, and the second name is its.
	second := h.addNode("second", time.Second, "dns")
	if a := about(); !a.GetServers()[1].GetNameless() || a.GetNames()[1].GetNodeName() != "main" {
		t.Errorf("a second one whose address is not known: %v", a)
	}
	h.ownAddresses(second, "10.0.0.5", "198.51.100.7", "2001:db8:7::5", "fd00::1")
	if err := h.svc.SyncZones(bg, second); err != nil {
		t.Fatal(err)
	}
	refresh()
	const both = "ns1 A 192.0.2.10, ns1 AAAA 2001:db8::10, ns2 A 198.51.100.7, ns2 AAAA 2001:db8:7::5"
	if g := glue(second); g != both || glue(first) != both {
		t.Errorf("two servers: %s, and at the first %s", g, glue(first))
	}
	a = about()
	if n := a.GetNames()[1]; n.GetNodeId() != second.String() || n.GetLeadsThere() || !slices.Equal(n.GetAddresses(), []string{"198.51.100.7", "2001:db8:7::5"}) || !slices.Equal(n.GetFound(), []string{"192.0.2.10"}) || a.GetServers()[1].GetNameless() {
		t.Errorf("the second name: %v", n)
	}
	// Behind a router, somebody has to say where it is.
	set := func(node uuid.UUID, v4, v6 string) error {
		h.now = h.now.Add(time.Minute)
		_, err := servers.SetServerAddresses(h.owner, &hostingv1.SetServerAddressesRequest{NodeId: node.String(), PublicIpv4: v4, PublicIpv6: v6})
		h.sync()
		return err
	}
	if err := set(second, " 203.0.113.9 ", "2001:db8:9::1"); err != nil {
		t.Fatal(err)
	}
	if g := glue(first); !strings.HasSuffix(g, "ns2 A 203.0.113.9, ns2 AAAA 2001:db8:9::1") {
		t.Errorf("with entered addresses: %s", g)
	}
	h.svc.cfg.Resolver = addressBook{"ns1.example.com": "192.0.2.10", "ns2.example.com": "203.0.113.9"}
	if a = about(); a.GetOneAddress() || !a.GetNames()[1].GetLeadsThere() || a.GetServers()[1].GetPublicIpv6() != "2001:db8:9::1" || len(a.GetServers()[1].GetOwnAddresses()) != 4 {
		t.Errorf("two servers: %v", a)
	}
	for _, bad := range [][2]string{{"x", ""}, {"2001:db8::1", ""}, {"", "192.0.2.1"}, {"127.0.0.1", ""}, {"0.0.0.0", ""}, {"", "::ffff:192.0.2.1"}} {
		if err := set(second, bad[0], bad[1]); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := set(uuid.New(), "", ""); code(err) != connect.CodeNotFound {
		t.Errorf("a server that is none: %v", err)
	}
	if d := h.auditDetails("name_servers.address_changed", "node"); d["name"] != "second" || d["ipv4"] != "203.0.113.9" {
		t.Errorf("the audit log says %v", d)
	}
	before, _ := h.zoneOn(first, id)
	refresh()
	if again, _ := h.zoneOn(first, id); again.Generation != before.Generation {
		t.Error("nothing changed, and there is a new version")
	}
	h.exec(`UPDATE nodes SET removed_at = now() WHERE id = $1`, second)
	refresh()
	if g := glue(first); !strings.HasSuffix(g, "ns2 A 192.0.2.10, ns2 AAAA 2001:db8::10") {
		t.Errorf("once the second one is gone: %s", g)
	}
}

// TestCopies: a name server elsewhere copies the zones, with its own key.
func TestCopies(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	servers := nameServerHandler{h.svc}
	add := func(name string, addresses ...string) (*hostingv1.AddCopyResponse, error) {
		h.now = h.now.Add(time.Minute)
		res, err := servers.AddCopy(h.owner, &hostingv1.AddCopyRequest{Name: name, Addresses: addresses})
		h.sync()
		return res, err
	}
	if _, err := add("ns.backup.example", "198.51.100.20"); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("without name servers of one's own: %v", err)
	}
	h.withNameServers("ns1.host.example", "ns2.host.example")
	id := must[*hostingv1.CreateZoneResponse](h)(zoneHandler{h.svc}.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: h.mustCreate("shop", node.String()).GetId(), Name: "example.com"})).GetZone().GetId()
	for name, addresses := range map[string][]string{
		"x": {"198.51.100.20"}, "ns.backup.example": {}, "a.backup.example": {"nowhere"}, "b.backup.example": {"127.0.0.1"}, "c.backup.example": {"192.0.2.10"},
		"d.backup.example": strings.Fields("198.51.100.1 198.51.100.2 198.51.100.3 198.51.100.4 198.51.100.5 198.51.100.6 198.51.100.7 198.51.100.8 198.51.100.9"),
	} {
		if _, err := add(name, addresses...); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s at %v: %v", name, addresses, err)
		}
	}
	if _, err := add("NS1.host.example", "198.51.100.20"); code(err) != connect.CodeAlreadyExists {
		t.Errorf("a name of ours: %v", err)
	}
	res, err := add("ns.backup.example.", "198.51.100.21", "198.51.100.20", "198.51.100.20")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := base64.StdEncoding.DecodeString(res.GetKey().GetSecret())
	if k := res.GetKey(); err != nil || len(secret) != 32 || k.GetAlgorithm() != "hmac-sha256" || !strings.HasPrefix(k.GetName(), "innkeeper-") || !slices.Equal(k.GetAddresses(), []string{"192.0.2.10", "2001:db8::10"}) {
		t.Errorf("the key %v, %v", k, err)
	}
	spec := h.zoneSpec(node, id)
	if _, z := h.zoneOn(node, id); !strings.Contains(z, "NS ns1.host.example., ns2.host.example., ns.backup.example.") {
		t.Errorf("the zone says\n%s", z)
	}
	c := spec.GetCopies()
	if len(c) != 1 || c[0].GetKeyName() != res.GetKey().GetName() || !slices.Equal(c[0].GetNotify(), []string{"198.51.100.20", "198.51.100.21"}) || c[0].GetSecret().GetValue() != "" {
		t.Fatalf("the zone's copies: %v", c)
	}
	if plain, err := h.svc.cfg.Keyring.Open(c[0].GetSecret().GetSealed(), c[0].GetSecret().GetAad()); err != nil || string(plain) != res.GetKey().GetSecret() {
		t.Errorf("the sealed key: %v", err)
	}
	again := must[*hostingv1.ShowCopyKeyResponse](h)(servers.ShowCopyKey(h.owner, &hostingv1.ShowCopyKeyRequest{Id: res.GetCopy().GetId()})).GetKey()
	if !proto.Equal(again, res.GetKey()) {
		t.Errorf("the key again: %v", again)
	}
	if d := h.auditDetails("name_servers.copy_key_shown", "name_server_copy"); d["name"] != "ns.backup.example" {
		t.Errorf("the audit log says %v", d)
	}
	h.now = h.now.Add(time.Minute)
	if _, err := servers.RemoveCopy(h.owner, &hostingv1.RemoveCopyRequest{Id: res.GetCopy().GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, z := h.zoneOn(node, id); strings.Contains(z, "backup") || len(h.zoneSpec(node, id).GetCopies()) != 0 {
		t.Errorf("without it, the zone says\n%s", z)
	}
	if _, err := servers.RemoveCopy(h.owner, &hostingv1.RemoveCopyRequest{Id: res.GetCopy().GetId()}); code(err) != connect.CodeNotFound {
		t.Errorf("removed twice: %v", err)
	}
}

func TestReachedAt(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("8.8.4.4"), netip.MustParseAddr("fd00::1"), netip.MustParseAddr("2606:4700::1")}
	for _, tc := range []struct {
		ipv4, ipv6 string
		inside     bool
		want       string
	}{
		{"", "", false, "8.8.4.4 2606:4700::1"},
		{"", "", true, "10.0.0.5 fd00::1"},
		{"9.9.9.9", "", false, "9.9.9.9 2606:4700::1"},
		{"9.9.9.9", "2620:fe::fe", false, "9.9.9.9 2620:fe::fe"},
	} {
		if got := strings.Join(addressTexts(reachedAt(tc.ipv4, tc.ipv6, own, tc.inside)), " "); got != tc.want {
			t.Errorf("%+v: %s", tc, got)
		}
	}
}
