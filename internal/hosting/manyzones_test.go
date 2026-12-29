// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

func TestRespelled(t *testing.T) {
	four, new4 := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("203.0.113.7")
	six, new6 := netip.MustParseAddr("2001:db8::10"), netip.MustParseAddr("2001:db8:1::7")
	for _, c := range []struct {
		text     string
		from, to netip.Addr
		want     string
	}{
		{"v=spf1 ip4:192.0.2.10 -all", four, new4, "v=spf1 ip4:203.0.113.7 -all"},
		{"v=spf1 +IP4:192.0.2.10 a mx ~all", four, new4, "v=spf1 +ip4:203.0.113.7 a mx ~all"},
		// A network, and another address, stay.
		{"v=spf1 ip4:192.0.2.0/24 ip4:192.0.2.100 -all", four, new4, "v=spf1 ip4:192.0.2.0/24 ip4:192.0.2.100 -all"},
		// The new one is there already.
		{"v=spf1 ip4:203.0.113.7 ip4:192.0.2.10 -all", four, new4, "v=spf1 ip4:203.0.113.7 -all"},
		{"v=spf1 ip6:2001:DB8:0::10 ip4:192.0.2.10 -all", six, new6, "v=spf1 ip6:2001:db8:1::7 ip4:192.0.2.10 -all"},
		{"v=spf1", four, new4, "v=spf1"},
	} {
		if got := respelled(c.text, c.from, c.to); got != c.want {
			t.Errorf("%q becomes %q, want %q", c.text, got, c.want)
		}
	}
}

// recordsOf writes a zone's records down, for a test.
func recordsOf(in []*hostingv1.Record) string {
	var out []string
	for _, r := range in {
		out = append(out, fmt.Sprintf("%s %d %s %s", r.GetName(), r.GetTtl(), r.GetType(), r.GetData()))
	}
	return strings.Join(out, "; ")
}

// TestChangeRecords: the same request changes one thing in each of many zones, says before what that is,
// and can be taken back.
func TestChangeRecords(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	zones := zoneHandler{h.svc}
	project := h.mustCreate("shop", node.String()).GetId()
	made, err := zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com", Records: []*hostingv1.Record{
		{Name: "@", Type: "A", Ttl: 600, Data: "192.0.2.10"}, record("www", "A", "192.0.2.10"), record("old", "A", "192.0.2.11"), record("@", "TXT", "v=spf1 ip4:192.0.2.10 -all"), record("note", "TXT", "at 192.0.2.10"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetZone().GetId()
	do := func(req *hostingv1.ChangeRecordsRequest) (*hostingv1.ChangeRecordsResponse, error) {
		req.ZoneId = id
		return zones.ChangeRecords(h.owner, req)
	}
	has := func() string {
		t.Helper()
		return recordsOf(must[*hostingv1.GetZoneResponse](h)(zones.GetZone(h.owner, &hostingv1.GetZoneRequest{ZoneId: id})).GetRecords())
	}
	first := has()
	address := &hostingv1.ChangeRecordsRequest_Address{Address: &hostingv1.NewAddress{From: "192.0.2.10", To: " 203.0.113.7"}}

	// To try it changes nothing.
	const gone, come = "@ 600 A 192.0.2.10; @ 3600 TXT v=spf1 ip4:192.0.2.10 -all; www 3600 A 192.0.2.10", "@ 600 A 203.0.113.7; @ 3600 TXT v=spf1 ip4:203.0.113.7 -all; www 3600 A 203.0.113.7"
	res := must[*hostingv1.ChangeRecordsResponse](h)(do(&hostingv1.ChangeRecordsRequest{Change: address, Try: true}))
	if recordsOf(res.GetGone()) != gone || recordsOf(res.GetCome()) != come || res.GetZone().GetVersion() != 1 || has() != first {
		t.Errorf("tried: %v; it has %s", res, has())
	}
	res = must[*hostingv1.ChangeRecordsResponse](h)(do(&hostingv1.ChangeRecordsRequest{Change: address}))
	if recordsOf(res.GetGone()) != gone || recordsOf(res.GetCome()) != come || res.GetZone().GetVersion() != 2 || !strings.Contains(has(), "note 3600 TXT at 192.0.2.10") {
		t.Errorf("changed: %v; it has %s", res, has())
	}
	// Once more, there is nothing to change, and no version is made for that.
	if res := must[*hostingv1.ChangeRecordsResponse](h)(do(&hostingv1.ChangeRecordsRequest{Change: address})); len(res.GetGone())+len(res.GetCome()) != 0 || res.GetZone().GetVersion() != 2 {
		t.Errorf("once more: %v", res)
	}

	// Back, as a version of its own that says whose records it has.
	back := &hostingv1.ChangeRecordsRequest_TakeBack{TakeBack: 2}
	res = must[*hostingv1.ChangeRecordsResponse](h)(do(&hostingv1.ChangeRecordsRequest{Change: back}))
	if res.GetZone().GetVersion() != 3 || has() != first || recordsOf(res.GetCome()) != gone {
		t.Errorf("taken back: %v; it has %s", res, has())
	}
	if v := must[*hostingv1.ListZoneVersionsResponse](h)(zones.ListZoneVersions(h.owner, &hostingv1.ListZoneVersionsRequest{ZoneId: id})).GetVersions()[0]; v.GetOf() != 1 {
		t.Errorf("the newest version is %v", v)
	}
	if _, err := do(&hostingv1.ChangeRecordsRequest{Change: back}); code(err) != connect.CodeAborted {
		t.Errorf("back once more: %v", err)
	}

	// Set, add and remove.
	set := func(r *hostingv1.Record) *hostingv1.ChangeRecordsRequest {
		return &hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Set{Set: r}}
	}
	must[*hostingv1.ChangeRecordsResponse](h)(do(&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Add{Add: record("@", "A", "192.0.2.12")}}))
	if got := has(); !strings.HasPrefix(got, "@ 600 A 192.0.2.10; @ 600 A 192.0.2.12; ") {
		t.Errorf("with one more: %s", got)
	}
	res = must[*hostingv1.ChangeRecordsResponse](h)(do(set(record("@", "a", "198.51.100.1"))))
	if recordsOf(res.GetGone()) != "@ 600 A 192.0.2.10; @ 600 A 192.0.2.12" || recordsOf(res.GetCome()) != "@ 600 A 198.51.100.1" {
		t.Errorf("only one: %v", res)
	}
	res = must[*hostingv1.ChangeRecordsResponse](h)(do(&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Remove{Remove: &hostingv1.RecordsToRemove{Name: "old", Type: "A"}}}))
	if recordsOf(res.GetGone()) != "old 3600 A 192.0.2.11" || len(res.GetCome()) != 0 {
		t.Errorf("without old: %v", res)
	}

	was := has()
	for what, c := range map[string]struct {
		req   *hostingv1.ChangeRecordsRequest
		words string
	}{
		"nothing":               {&hostingv1.ChangeRecordsRequest{}, "say what is to change"},
		"two kinds of address":  {&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Address{Address: &hostingv1.NewAddress{From: "192.0.2.10", To: "2001:db8::1"}}}, "of the same kind"},
		"the same address":      {&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Address{Address: &hostingv1.NewAddress{From: "192.0.2.10", To: "::ffff:192.0.2.10"}}}, "two different addresses"},
		"no address":            {&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Address{Address: &hostingv1.NewAddress{From: "shop"}}}, "two different addresses"},
		"another name's CNAME":  {set(record("www", "CNAME", "example.org.")), "www.example.com"},
		"a name in another one": {set(record("www.example.org.", "A", "192.0.2.1")), "is not in example.com"},
		"before the first":      {&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_TakeBack{TakeBack: 1}}, "no version before"},
		"all of a zone":         {&hostingv1.ChangeRecordsRequest{Change: &hostingv1.ChangeRecordsRequest_Remove{Remove: &hostingv1.RecordsToRemove{}}}, "say of which name and type"},
	} {
		for _, try := range []bool{true, false} {
			c.req.Try = try
			if _, err := do(c.req); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), c.words) {
				t.Errorf("%s, try %v: %v", what, try, err)
			}
		}
	}
	if has() != was {
		t.Errorf("what was refused changed something: %s", has())
	}
	for _, id := range []string{"x", uuid.NewString()} {
		if _, err := zones.ChangeRecords(h.owner, &hostingv1.ChangeRecordsRequest{ZoneId: id, Change: address, Try: true}); code(err) != connect.CodeNotFound {
			t.Errorf("no zone: %v", err)
		}
	}
}

// TestListAllZones: each sees the zones of the projects that they see, and reads which of them they may
// change.
func TestListAllZones(t *testing.T) {
	a := newAgency(t, 0, 0, false)
	shop := a.mustMake("shop", a.mustOwn("Small", most(kindDisk, 5<<30), most(kindSites, 1), most(planv1.LimitKind_LIMIT_KIND_DOMAINS, 3)))
	bikes, err := a.make(a.owner, "bikes", a.customer("Berts Bikes"), a.large)
	if err != nil {
		t.Fatal(err)
	}
	mine, err := a.make(a.owner, "website", a.id, a.large)
	if err != nil {
		t.Fatal(err)
	}
	a.addNode("names", time.Second, "dns")
	a.withNameServers("ns1.host.example", "ns2.host.example")
	zones := zoneHandler{a.svc}
	for name, project := range map[string]string{"bakery.example": shop, "bikes.example": bikes, "agency.example": mine} {
		must[*hostingv1.CreateZoneResponse](a.harness)(zones.CreateZone(a.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: name, Records: []*hostingv1.Record{
			record("@", "AAAA", "2001:db8::1"), record("@", "A", "192.0.2.10"), record("www", "A", "192.0.2.11"),
		}}))
	}
	guest := a.person("gerd", a.customer("Gerd"))
	p, _ := auth.PrincipalFrom(guest)
	a.one(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'read_only', now()) RETURNING account_id`, bikes, p.UserID)
	list := func(ctx context.Context, of string) string {
		t.Helper()
		res := must[*hostingv1.ListAllZonesResponse](a.harness)(zones.ListAllZones(ctx, &hostingv1.ListAllZonesRequest{ResellerId: of}))
		var out []string
		for _, z := range res.GetZones() {
			if !slices.Equal(z.GetAddresses(), []string{"192.0.2.10", "2001:db8::1"}) || z.GetRecords() != 3 || z.GetVersion() != 1 {
				t.Errorf("a zone is %v", z)
			}
			one := z.GetName() + " of " + z.GetProjectName() + ", " + z.GetCustomerName()
			if !z.GetCanChange() {
				one += " (to look at)"
			}
			out = append(out, one)
		}
		return strings.Join(out, "; ")
	}
	for _, c := range []struct {
		who  string
		ctx  context.Context
		of   string
		want string
	}{
		{"the staff", a.owner, "", "agency.example of website, Rosas Agency; bakery.example of shop, Annas Bakery; bikes.example of bikes, Berts Bikes"},
		{"the staff, of the reseller", a.owner, a.id, "bakery.example of shop, Annas Bakery"},
		{"the reseller", a.rosa, a.id, "bakery.example of shop, Annas Bakery"},
		{"the reseller, of their own", a.rosa, "", "agency.example of website, Rosas Agency"},
		{"the customer", a.anna, "", "bakery.example of shop, Annas Bakery"},
		{"somebody who is let in to look", guest, "", "bikes.example of bikes, Berts Bikes (to look at)"},
	} {
		if got := list(c.ctx, c.of); got != c.want {
			t.Errorf("%s: %q, want %q", c.who, got, c.want)
		}
	}
}
