// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// registry says where domains lead, and which DS records it has for them: those
// of example.com are at "example.com DS".
type registry map[string][]string

func (r registry) Delegation(_ context.Context, domain string) (zone.Delegation, error) {
	if len(r[domain]) > 0 && r[domain][0] == "?" {
		return zone.Delegation{}, errors.New("i/o timeout")
	}
	d := zone.Delegation{Servers: r[domain], Signers: r[domain+" DS"]}
	if domain == "signed.example" {
		d.Signers = []string{"4711 13 2 ABAB"}
	}
	return d, nil
}

// Texts are at "name TXT".
func (r registry) Texts(_ context.Context, name string) ([]string, error) {
	return r[name+" TXT"], nil
}

func (r registry) Find(ctx context.Context, domain string, names []string) (zone.Found, error) {
	d, err := r.Delegation(ctx, domain)
	if err != nil || len(d.Servers) == 0 {
		return zone.Found{Delegation: d}, err
	}
	out := zone.Found{Delegation: d, Records: []zone.Record{{Name: "@", Type: "MX", TTL: 300, Data: "10 mail.old.example."}}, LeftOut: []string{"HINFO record"}}
	for _, n := range names {
		out.Records = append(out.Records, zone.Record{Name: n, Type: "A", TTL: 300, Data: "203.0.113.5"})
	}
	return out, nil
}

// addressBook resolves the names of name servers.
type addressBook map[string]string

func (a addressBook) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a[host] == "" {
		return nil, errors.New("no such host")
	}
	return []netip.Addr{netip.MustParseAddr(a[host])}, nil
}

// withNameServers gives the installation names for its name servers, and returns
// what the registry says.
func (h *harness) withNameServers(names ...string) registry {
	h.t.Helper()
	h.exec(`UPDATE installation SET answers = jsonb_build_object('identity', jsonb_build_object(
		'nameservers', 'NAMESERVERS_OWN', 'nameserver_names', to_jsonb($1::text[]), 'public_ipv4', '192.0.2.10', 'public_ipv6', '2001:db8::10'))`, names)
	r := registry{}
	h.svc.cfg.Domains, h.svc.cfg.Resolver = r, addressBook{"dns.berts.example": "192.0.2.10", "ns.elsewhere.example": "198.51.100.1"}
	return r
}

// zoneOn is a zone as a server has it: each rrset on a line, or "" if it is to be
// gone or is not there.
func (h *harness) zoneOn(node uuid.UUID, id string) (db.NodeObject, string) {
	h.t.Helper()
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: zone.Kind, ObjectID: uuid.MustParse(id)})
	if err != nil || row.Deleted {
		return row, ""
	}
	obj := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, obj); err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, r := range obj.GetZone().GetRecords() {
		out = append(out, fmt.Sprintf("%s %s %s", r.GetName(), r.GetType(), strings.Join(r.GetContents(), ", ")))
	}
	return row, strings.Join(out, "\n")
}

func record(name, typ, data string) *hostingv1.Record {
	return &hostingv1.Record{Name: name, Type: typ, Data: data}
}

func TestZones(t *testing.T) {
	h := newHarness(t)
	first, second := h.addNode("main", time.Second, "control", "web", "dns"), h.addNode("second", time.Second, "dns")
	other := h.addNode("other", time.Second, "web")
	zones := zoneHandler{h.svc}
	project := h.mustCreate("shop", first.String()).GetId()
	create := func(name string, records ...*hostingv1.Record) (*hostingv1.Zone, error) {
		res, err := zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: name, Records: records})
		return res.GetZone(), err
	}
	if _, err := create("example.com"); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "no name servers yet") {
		t.Errorf("without names for the name servers: %v", err)
	}
	h.withNameServers("ns1.host.example", "ns2.example.com")
	z, err := create("Example.COM.", record("", "a", "192.0.2.10"), record("www", "CNAME", "example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if z.GetName() != "example.com" || z.GetVersion() != 1 || z.GetRecords() != 2 || z.GetState() != hostingv1.ZoneState_ZONE_STATE_APPLYING {
		t.Errorf("created %v", z)
	}
	if d := h.auditDetails("zones.created", "zone"); d["name"] != "example.com" || d["records"] != "2" || d["project"] != "shop" {
		t.Errorf("the audit log says %v", d)
	}
	if _, err := create("example.com"); code(err) != connect.CodeAlreadyExists {
		t.Errorf("again: %v", err)
	}
	for _, bad := range []string{"", "com", "192.0.2.1", "*.example.org", "a b.example"} {
		if _, err := create(bad); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: %v", bad, err)
		}
	}

	// Every name server gets it, with their names, and the address of the one that
	// is in the zone itself.
	h.sync()
	row, got := h.zoneOn(first, z.GetId())
	serial := fmt.Sprint(h.now.Unix())
	want := `example.com. SOA ns1.host.example. hostmaster.example.com. ` + serial + ` 10800 3600 1209600 3600
example.com. NS ns1.host.example., ns2.example.com.
example.com. A 192.0.2.10
ns2.example.com. A 192.0.2.10
ns2.example.com. AAAA 2001:db8::10
www.example.com. CNAME example.com.`
	if got != want || row.Generation != 1 {
		t.Errorf("generation %d:\n%s\nwant\n%s", row.Generation, got, want)
	}
	if _, same := h.zoneOn(second, z.GetId()); same != got {
		t.Errorf("the second name server has\n%s", same)
	}
	if _, none := h.zoneOn(other, z.GetId()); none != "" {
		t.Errorf("a server without the role has\n%s", none)
	}
	state := func() string {
		res, err := zones.GetZone(h.owner, &hostingv1.GetZoneRequest{ZoneId: z.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(res.GetZone().GetState().String(), "ZONE_STATE_") + " " + res.GetZone().GetMessage()
	}
	says := func(node uuid.UUID, generation int64, state, message string) {
		h.exec(`UPDATE node_objects SET observed_generation = $2, state = $3, message = $4 WHERE node_id = $1 AND kind = 'zone'`, node, generation, state, message)
	}
	says(first, 1, "ready", "")
	if s := state(); s != "APPLYING " {
		t.Errorf("with one of two: %s", s)
	}
	says(second, 1, "failed", "port 53 is taken")
	if s := state(); s != "FAILED second: port 53 is taken" {
		t.Errorf("with one that fails: %s", s)
	}
	says(second, 1, "ready", "")
	if s := state(); s != "READY " {
		t.Errorf("with both: %s", s)
	}

	// New versions.
	save := func(version uint32, of uint32, records ...*hostingv1.Record) (*hostingv1.Zone, error) {
		res, err := zones.SaveRecords(h.owner, &hostingv1.SaveRecordsRequest{ZoneId: z.GetId(), Version: version, Of: of, Records: records})
		return res.GetZone(), err
	}
	h.now = h.now.Add(time.Minute)
	second2, err := save(1, 0, record("@", "A", "192.0.2.11"), record("www", "CNAME", "example.com"), record("@", "MX", "10 mail.example.org"))
	if err != nil || second2.GetVersion() != 2 || second2.GetRecords() != 3 {
		t.Fatalf("saved %v, %v", second2, err)
	}
	if d := h.auditDetails("zones.changed", "zone"); d["added"] != "2" || d["removed"] != "1" || d["version"] != "2" {
		t.Errorf("the audit log says %v", d)
	}
	h.sync()
	if row, got := h.zoneOn(second, z.GetId()); row.Generation != 2 || !strings.Contains(got, "MX 10 mail.example.org.") || !strings.Contains(got, fmt.Sprint(h.now.Unix())) {
		t.Errorf("the new version, generation %d:\n%s", row.Generation, got)
	}
	if _, err := save(1, 0); code(err) != connect.CodeAborted {
		t.Errorf("from an old version: %v", err)
	}
	if same, err := save(2, 0, record("@", "MX", "10 mail.example.org."), record("@", "A", "192.0.2.11"), record("www", "cname", "example.com.")); err != nil || same.GetVersion() != 2 {
		t.Errorf("the same records: %v, %v", same, err)
	}
	_, err = save(2, 0, record("@", "A", "192.0.2.11"), record("@", "A", "nowhere"), record("@", "CNAME", "example.org"))
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeInvalidArgument || len(ce.Details()) != 1 || !strings.Contains(err.Error(), "2 records are not right. The first is the A record of example.com: it must be an IPv4 address") {
		t.Fatalf("with mistakes: %v", err)
	}
	if m, _ := connectproto.UnmarshalErrorDetail(ce.Details()[0]); len(m.(*hostingv1.RecordProblems).GetProblems()) != 2 || m.(*hostingv1.RecordProblems).GetProblems()[1].GetIndex() != 2 {
		t.Errorf("the problems are %v", m)
	}

	// Bringing one back.
	old := must[*hostingv1.GetZoneVersionResponse](h)(zones.GetZoneVersion(h.owner, &hostingv1.GetZoneVersionRequest{ZoneId: z.GetId(), Number: 1}))
	third, err := save(2, 1, old.GetRecords()...)
	if err != nil || third.GetVersion() != 3 {
		t.Fatalf("brought back: %v, %v", third, err)
	}
	if _, err := save(3, 77, record("@", "A", "192.0.2.12")); code(err) != connect.CodeNotFound {
		t.Errorf("of a version that never was: %v", err)
	}
	list := must[*hostingv1.ListZoneVersionsResponse](h)(zones.ListZoneVersions(h.owner, &hostingv1.ListZoneVersionsRequest{ZoneId: z.GetId()})).GetVersions()
	if len(list) != 3 || list[0].GetNumber() != 3 || list[0].GetOf() != 1 || list[0].GetBy() != "Olive Owner" || list[1].GetAdded() != 2 || list[1].GetRemoved() != 1 || list[2].GetAdded() != 2 {
		t.Errorf("versions %v", list)
	}

	// A hundred are kept.
	h.exec(`UPDATE zones SET version = 103; `)
	h.exec(`INSERT INTO zone_versions (zone_id, number, records, added, removed, created_at) SELECT id, n, '[]', 0, 0, now() FROM zones, generate_series(4, 103) n`)
	if _, err := save(103, 0, record("@", "A", "192.0.2.13")); err != nil {
		t.Fatal(err)
	}
	list = must[*hostingv1.ListZoneVersionsResponse](h)(zones.ListZoneVersions(h.owner, &hostingv1.ListZoneVersionsRequest{ZoneId: z.GetId()})).GetVersions()
	if len(list) != 100 || list[99].GetNumber() != 5 {
		t.Errorf("%d versions are kept, the oldest %v", len(list), list[len(list)-1])
	}

	// Removed, it goes from both, and is known until both say so.
	if _, err := zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: z.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	for _, node := range []uuid.UUID{first, second} {
		if row, _ := h.zoneOn(node, z.GetId()); !row.Deleted {
			t.Errorf("server %s still has it", node)
		}
	}
	if _, err := save(104, 0); code(err) != connect.CodeNotFound {
		t.Errorf("a removed one: %v", err)
	}
	if _, err := create("example.com"); err != nil {
		t.Errorf("made again: %v", err)
	}
}

// TestZonesFollowTheRole: a server that becomes a name server gets all zones, and
// one that is none any more gives them up.
func TestZonesFollowTheRole(t *testing.T) {
	h := newHarness(t)
	first := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	project := h.mustCreate("shop", first.String()).GetId()
	var ids []string
	for _, name := range []string{"example.com", "example.org"} {
		ids = append(ids, must[*hostingv1.CreateZoneResponse](h)(zoneHandler{h.svc}.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: name})).GetZone().GetId())
	}
	h.sync()
	second := h.addNode("second", time.Second, "web")
	has := func(node uuid.UUID) int {
		n := 0
		for _, id := range ids {
			if _, z := h.zoneOn(node, id); z != "" {
				n++
			}
		}
		return n
	}
	role := func(node uuid.UUID, roles ...string) {
		h.exec(`UPDATE nodes SET roles = $2 WHERE id = $1`, node, roles)
		if err := h.svc.SyncZones(bg, node); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		roles []string
		want  int
	}{{[]string{"web"}, 0}, {[]string{"web", "dns"}, 2}, {[]string{"web"}, 0}, {[]string{"dns"}, 2}} {
		role(second, step.roles...)
		if n := has(second); n != step.want {
			t.Errorf("with the roles %v it has %d zones, want %d", step.roles, n, step.want)
		}
	}

	// Other names for the name servers are in all zones at once.
	h.withNameServers("a.dns.example", "b.dns.example")
	if err := h.svc.syncNameServers(bg, jobs.Event{Type: setup.EventChanged, Data: map[string]string{"changed": "email,identity"}}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	for _, node := range []uuid.UUID{first, second} {
		if _, z := h.zoneOn(node, ids[0]); !strings.Contains(z, "NS a.dns.example., b.dns.example.") {
			t.Errorf("%s has\n%s", node, z)
		}
	}
	row, _ := h.zoneOn(first, ids[0])
	if err := h.svc.syncNameServers(bg, jobs.Event{Type: setup.EventChanged, Data: map[string]string{"changed": "email"}}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if again, _ := h.zoneOn(first, ids[0]); again.Generation != row.Generation {
		t.Error("another answer in setup changed the zones")
	}
}

// TestWhoseZone: a zone counts as a site's domain does, and nobody gets a domain
// that leads here and was never theirs (ADR-0036, decisions 11 to 13).
func TestWhoseZone(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "control", "web", "dns")
	leads := h.withNameServers("ns1.host.example", "ns2.host.example")
	zones, sites := zoneHandler{h.svc}, siteHandler{h.svc}
	project := func(name, customer string) string {
		return must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, CustomerId: customer})).GetAccount().GetId()
	}
	annas, berts := h.customer("Annas Bakery"), h.customer("Berts Bikes")
	anna, anna2, bert := project("anna", annas), project("anna2", annas), project("bert", berts)
	person := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	create := func(ctx context.Context, project, name string) error {
		_, err := zones.CreateZone(ctx, &hostingv1.CreateZoneRequest{ProjectId: project, Name: name})
		return err
	}
	site := func(project, name, domain string) error {
		_, err := sites.CreateSite(person, &hostingv1.CreateSiteRequest{ProjectId: project, Name: name, Domain: domain})
		return err
	}
	check := func(what string, err error, want connect.Code, says string) {
		t.Helper()
		if (err == nil) != (want == 0) || err != nil && (code(err) != want || !strings.Contains(err.Error(), says)) {
			t.Errorf("%s: %v, want %v with %q", what, err, want, says)
		}
	}
	const beside = connect.CodeFailedPrecondition
	check("Anna's", create(person, anna, "example.com"), 0, "")
	check("a site of hers in it", site(anna2, "main", "www.example.com"), 0, "")
	check("a site of hers with its name", site(anna2, "top", "example.com"), 0, "")
	check("Bert's site in it, before it leads here", site(bert, "login", "login.example.com"), beside, "never showed that it is theirs")
	h.exec(`UPDATE zones SET leads = 'used' WHERE name = 'example.com'`)
	check("Bert's site in it", site(bert, "login", "login.example.com"), beside, "is below example.com")
	check("Bert's zone in it", create(person, bert, "dev.example.com"), beside, "is below example.com")
	check("Bert's zone of the same name", create(person, bert, "example.com"), connect.CodeAlreadyExists, "is here already")
	check("a zone of a public ending", create(person, bert, "co.uk"), beside, "anybody can have a name below")
	check("Bert's site first", site(bert, "main", "bikes.example"), 0, "")
	check("Anna's zone then", create(person, anna, "bikes.example"), beside, "is somebody else's here")
	check("his own", create(person, bert, "bikes.example"), 0, "")

	// Domains that lead here before anybody has them.
	leads["early.example"] = []string{"ns1.host.example", "ns2.host.example"}
	leads["renamed.example"] = []string{"dns.berts.example"}
	leads["elsewhere.example"] = []string{"ns.elsewhere.example"}
	leads["silent.example"] = []string{"?"}
	check("one that leads here", create(person, bert, "early.example"), beside, "leads here already")
	check("one that leads here by another name", create(person, bert, "renamed.example"), beside, "leads here already")
	check("one that leads elsewhere", create(person, bert, "elsewhere.example"), 0, "")
	check("one of which the registry says nothing", create(person, bert, "silent.example"), beside, "try again")
	check("staff, who look for themselves", create(h.owner, bert, "early.example"), 0, "")

	// Whoever had it gets it back, and nobody else.
	remove := func(name string) {
		t.Helper()
		for _, z := range must[*hostingv1.ListZonesResponse](h)(zones.ListZones(person, &hostingv1.ListZonesRequest{ProjectId: bert})).GetZones() {
			if z.GetName() == name {
				must[*hostingv1.RemoveZoneResponse](h)(zones.RemoveZone(person, &hostingv1.RemoveZoneRequest{ZoneId: z.GetId()}))
			}
		}
	}
	remove("early.example")
	check("Anna after Bert", create(person, anna, "early.example"), beside, "leads here already")
	check("Bert again", create(person, bert, "early.example"), 0, "")
	remove("early.example")
	h.now = h.now.Add(31 * 24 * time.Hour)
	check("Bert after a month", create(person, bert, "early.example"), beside, "leads here already")
	delete(leads, "early.example")
	check("Anna once it leads nowhere", create(person, anna, "early.example"), 0, "")

	// Plans count zones as domains.
	p := h.withPlan("small", h.plan("Two", most(kindDomains, 2)).GetId())
	for i := range 3 {
		err := create(person, p, fmt.Sprintf("d%d.example", i))
		if i < 2 {
			check("within the plan", err, 0, "")
		} else {
			check("more than the plan has", err, connect.CodeResourceExhausted, "at most 2 domains, and has 2")
		}
	}
}

// TestZonesOfRemovedProjects: they go with their project and come back with it.
func TestZonesOfRemovedProjects(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	project := h.mustCreate("shop", node.String()).GetId()
	zones := zoneHandler{h.svc}
	var ids []string
	for _, name := range []string{"example.com", "example.org"} {
		ids = append(ids, must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: name, Records: []*hostingv1.Record{record("", "A", "192.0.2.10")}})).GetZone().GetId())
	}
	h.backedUp(project)
	h.remove(&hostingv1.RemoveAccountRequest{Id: project, SkipLastBackup: true})
	h.confirmAll()
	if _, z := h.zoneOn(node, ids[0]); z != "" {
		t.Errorf("after the removal:\n%s", z)
	}
	// Nobody else gets them meanwhile, but staff can decide so.
	other := h.withPlan("other", h.plan("Any").GetId())
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, h.customer("Annas Bakery"), other)
	person := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	if _, err := zones.CreateZone(person, &hostingv1.CreateZoneRequest{ProjectId: other, Name: "example.org"}); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "can come back") {
		t.Errorf("a removed project's: %v", err)
	}
	must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: other, Name: "example.org", BesideOthers: true}))

	left, err := h.revive(project)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(left, func(s string) bool { return strings.Contains(s, "The DNS of example.org stays") }) {
		t.Errorf("what did not come back: %v", left)
	}
	h.sync()
	if _, z := h.zoneOn(node, ids[0]); !strings.Contains(z, "example.com. A 192.0.2.10") {
		t.Errorf("after it came back:\n%s", z)
	}
	if list := must[*hostingv1.ListZonesResponse](h)(zones.ListZones(h.owner, &hostingv1.ListZonesRequest{ProjectId: project})); len(list.GetZones()) != 1 || !slices.Equal(list.GetNameServers(), []string{"ns1.host.example", "ns2.host.example"}) {
		t.Errorf("%v", list)
	}
}

// TestPutZoneBack: a domain that somebody removed by mistake comes back with its records.
func TestPutZoneBack(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	project, other := h.mustCreate("shop", node.String()).GetId(), h.mustCreate("other", node.String()).GetId()
	zones := zoneHandler{h.svc}
	removed := func(project string) []*hostingv1.RemovedZone {
		t.Helper()
		return must[*hostingv1.ListZonesResponse](h)(zones.ListZones(h.owner, &hostingv1.ListZonesRequest{ProjectId: project})).GetRemoved()
	}
	add := func(project, value string) string {
		t.Helper()
		return must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com", Records: []*hostingv1.Record{record("", "A", value), record("", "TXT", "\"x\"")}})).GetZone().GetId()
	}
	for _, v := range []string{"192.0.2.10", "192.0.2.11"} { // the last one counts
		must[*hostingv1.RemoveZoneResponse](h)(zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: add(project, v)}))
		h.now = h.now.Add(time.Minute)
	}
	list := removed(project)
	if len(list) != 1 || list[0].GetName() != "example.com" || list[0].GetRecords() != 2 || len(removed(other)) != 0 {
		t.Fatalf("removed: %v", list)
	}
	z := must[*hostingv1.PutZoneBackResponse](h)(zones.PutZoneBack(h.owner, &hostingv1.PutZoneBackRequest{ZoneId: list[0].GetId()})).GetZone()
	h.sync()
	if _, got := h.zoneOn(node, z.GetId()); !strings.Contains(got, "example.com. A 192.0.2.11") || !strings.Contains(got, "TXT") {
		t.Errorf("it came back as\n%s", got)
	}
	if len(removed(project)) != 0 {
		t.Error("it is still on the list")
	}
	if _, err := zones.PutZoneBack(h.owner, &hostingv1.PutZoneBackRequest{ZoneId: z.GetId()}); code(err) != connect.CodeNotFound {
		t.Errorf("a zone that is there: %v", err)
	}
	// Somebody else has it by now, or it is too long ago.
	must[*hostingv1.RemoveZoneResponse](h)(zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: z.GetId()}))
	id := removed(project)[0].GetId()
	theirs := add(other, "192.0.2.12")
	if _, err := zones.PutZoneBack(h.owner, &hostingv1.PutZoneBackRequest{ZoneId: id}); err == nil || len(removed(project)) != 0 {
		t.Errorf("somebody else's: %v, %v", err, removed(project))
	}
	must[*hostingv1.RemoveZoneResponse](h)(zones.RemoveZone(h.owner, &hostingv1.RemoveZoneRequest{ZoneId: theirs}))
	h.now = h.now.Add(removedZoneFor + time.Minute)
	if _, err := zones.PutZoneBack(h.owner, &hostingv1.PutZoneBackRequest{ZoneId: id}); code(err) != connect.CodeNotFound || len(removed(project)) != 0 {
		t.Errorf("after 30 days: %v", err)
	}
}

// TestZoneUse: Innkeeper looks from time to time whether a domain leads here.
func TestZoneUse(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	leads := h.withNameServers("ns1.host.example", "ns2.host.example")
	zones := zoneHandler{h.svc}
	project := h.mustCreate("shop", node.String()).GetId()
	id := must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com"})).GetZone().GetId()
	use := func() string {
		z := must[*hostingv1.GetZoneResponse](h)(zones.GetZone(h.owner, &hostingv1.GetZoneRequest{ZoneId: id})).GetZone()
		return strings.TrimPrefix(z.GetUse().String(), "ZONE_USE_") + " " + strings.Join(z.GetFoundServers(), ",")
	}
	if u := use(); u != "UNSPECIFIED " {
		t.Errorf("before anybody looked: %s", u)
	}
	const minute = time.Minute
	for _, step := range []struct {
		after   time.Duration
		servers string
		want    string
	}{
		{minute, "", "NOT_YET "},
		{minute, "ns1.host.example ns2.host.example", "NOT_YET "}, // it is not looked at each minute
		{10 * minute, "ns1.host.example ns2.host.example", "USED ns1.host.example,ns2.host.example"},
		{10 * minute, "ns.elsewhere.example", "USED ns1.host.example,ns2.host.example"},
		{time.Hour, "?", "USED ns1.host.example,ns2.host.example"}, // what is known stays
		{61 * minute, "ns.elsewhere.example", "NO_LONGER ns.elsewhere.example"},
		{61 * minute, "ns1.host.example ns.elsewhere.example", "PARTLY ns1.host.example,ns.elsewhere.example"},
		{61 * minute, "", "NO_LONGER "},
		{61 * minute, "dns.berts.example", "USED dns.berts.example"},
	} {
		h.now = h.now.Add(step.after)
		leads["example.com"] = strings.Fields(step.servers)
		if err := h.svc.lookAtZones(bg); err != nil {
			t.Fatal(err)
		}
		if u := use(); u != step.want {
			t.Errorf("after %v, with %q: %s, want %s", step.after, step.servers, u, step.want)
		}
	}
	leads["example.com"] = []string{"ns.elsewhere.example"}
	look := func() (string, error) {
		res, err := zones.LookAtZone(h.owner, &hostingv1.LookAtZoneRequest{ZoneId: id})
		return strings.TrimPrefix(res.GetZone().GetUse().String(), "ZONE_USE_"), err
	}
	if u, err := look(); err != nil || u != "USED" {
		t.Errorf("a second after the last look: %s, %v", u, err)
	}
	h.now = h.now.Add(time.Minute)
	if u, err := look(); err != nil || u != "NO_LONGER" {
		t.Errorf("when somebody asks: %s, %v", u, err)
	}
	leads["example.com"] = []string{"?"}
	h.now = h.now.Add(time.Minute)
	if _, err := look(); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "did not say where example.com leads") {
		t.Errorf("when the registry says nothing: %v", err)
	}
}

// TestFindRecords: before a domain is added, the panel shows what it has.
func TestFindRecords(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "control", "web", "dns")
	leads := h.withNameServers("ns1.host.example", "ns2.host.example")
	zones, sites := zoneHandler{h.svc}, siteHandler{h.svc}
	project := h.mustCreate("shop", "").GetId()
	bert := must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "bert", CustomerId: h.customer("Berts Bikes")})).GetAccount().GetId()
	must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "main", Domain: "rare.example.com"}))
	person := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	find := func(project, domain string) (*hostingv1.FindRecordsResponse, error) {
		return zones.FindRecords(person, &hostingv1.FindRecordsRequest{ProjectId: project, Domain: domain})
	}
	leads["example.com"], leads["signed.example"] = []string{"ns1.old.example"}, []string{"ns1.old.example"}
	got, err := find(project, "Example.com")
	if err != nil || got.GetDomain() != "example.com" || len(got.GetRecords()) != 2 || got.GetRecords()[1].GetName() != "rare" || len(got.GetLeftOut()) != 1 || got.GetLeadsHere() || got.GetRegistrySigned() || got.GetIncomplete() {
		t.Errorf("found %v, %v", got, err)
	}
	if got, err := find(project, "signed.example"); err != nil || !got.GetRegistrySigned() {
		t.Errorf("a signed domain: %v, %v", got, err)
	}
	if got, err := find(project, "free.example"); err != nil || len(got.GetNameServers()) != 0 || len(got.GetRecords()) != 0 {
		t.Errorf("one that nobody has: %v, %v", got, err)
	}
	if _, err := find(bert, "example.com"); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "somebody else here has a name below") {
		t.Errorf("above somebody else's site: %v", err)
	}
	leads["early.example"] = []string{"ns1.host.example"}
	if _, err := find(bert, "early.example"); code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "leads here already") {
		t.Errorf("one that leads here: %v", err)
	}
	if got, err := zones.FindRecords(h.owner, &hostingv1.FindRecordsRequest{ProjectId: bert, Domain: "early.example"}); err != nil || !got.GetLeadsHere() {
		t.Errorf("the same for the staff: %v, %v", got, err)
	}

	// Files.
	read, err := zones.ReadZoneFile(person, &hostingv1.ReadZoneFileRequest{ProjectId: project, Domain: "example.com", File: "@ 300 IN MX 10 mail.old.example.\n@ IN SPF \"v=spf1\"\n"})
	if err != nil || len(read.GetRecords()) != 1 || len(read.GetLeftOut()) != 1 {
		t.Errorf("read %v, %v", read, err)
	}
	if _, err := zones.ReadZoneFile(person, &hostingv1.ReadZoneFileRequest{ProjectId: project, Domain: "example.com", File: "<html>"}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("read a page: %v", err)
	}
	z := must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(person, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com", Records: read.GetRecords()})).GetZone()
	file := must[*hostingv1.WriteZoneFileResponse](h)(zones.WriteZoneFile(person, &hostingv1.WriteZoneFileRequest{ZoneId: z.GetId()})).GetFile()
	if !strings.HasPrefix(file, "$ORIGIN example.com.\n@\t3600\tIN\tSOA\tns1.host.example. ") || !strings.Contains(file, "@\t300\tIN\tMX\t10 mail.old.example.\n") || !strings.Contains(file, "rare\t3600\tIN\tA\t192.0.2.10\n") {
		t.Errorf("wrote\n%s", file)
	}
	list := must[*hostingv1.ListZonesResponse](h)(zones.ListZones(person, &hostingv1.ListZonesRequest{ProjectId: project}))
	if !list.GetOneAddress() {
		t.Error("two names of one server count as two servers")
	}
	h.svc.cfg.Resolver = addressBook{"ns1.host.example": "192.0.2.10", "ns2.host.example": "198.51.100.7"}
	h.now = h.now.Add(time.Hour)
	if list := must[*hostingv1.ListZonesResponse](h)(zones.ListZones(person, &hostingv1.ListZonesRequest{ProjectId: project})); list.GetOneAddress() {
		t.Error("two servers count as one")
	}
}

// TestSitesInZones: a site's domain has its records by itself if the zone is
// here, and the zone's own records come first (ADR-0036, decision 8).
func TestSitesInZones(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	zones, sites := zoneHandler{h.svc}, siteHandler{h.svc}
	annas, berts := h.customer("Annas Bakery"), h.customer("Berts Bikes")
	project := func(name, customer string) string {
		return must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, CustomerId: customer})).GetAccount().GetId()
	}
	anna, anna2, bert, host := project("anna", annas), project("anna2", annas), project("bert", berts), project("host", "")
	create := func(project, name string, records ...*hostingv1.Record) string {
		return must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: name, Records: records})).GetZone().GetId()
	}
	site := func(project, name, domain string, www bool) string {
		return must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: name, Domain: domain, AddWww: www, BesideOthers: true})).GetSite().GetId()
	}
	// The addresses that a name server gives out, but for the name servers' own.
	addresses := func(zone string) string {
		_, all := h.zoneOn(node, zone)
		var out []string
		for l := range strings.Lines(all) {
			if f := strings.Fields(l); f[1] == "A" || f[1] == "CNAME" {
				out = append(out, f[0]+" "+f[2])
			}
		}
		return strings.Join(out, ", ")
	}
	expect := func(what, zone, want string) {
		t.Helper()
		h.sync()
		h.sync() // what the first round changed
		if got := addresses(zone); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	site(anna, "early", "early.example.com", false)
	hosts, theirs := create(host, "host.example"), create(anna, "example.com",
		record("old", "A", "203.0.113.80"), record("alias", "CNAME", "old.example.com"), record("cloud", "NS", "ns.cloud.example"), record("own", "A", "192.0.2.10"))
	expect("a site that was there before the zone", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.10, old.example.com. 203.0.113.80, own.example.com. 192.0.2.10")
	shop := site(anna2, "shop", "shop.example.com", true)
	for i, d := range []string{"old", "alias", "own", "git.cloud"} {
		site(anna2, fmt.Sprintf("site%d", i), d+".example.com", false)
	}
	site(anna, "photos", "photos.host.example", false)
	site(bert, "bikes", "bikes.host.example", false)
	expect("sites of two projects", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.10, old.example.com. 203.0.113.80, own.example.com. 192.0.2.10, shop.example.com. 192.0.2.10, www.shop.example.com. 192.0.2.10")
	expect("customers in the host's zone", hosts, "bikes.host.example. 192.0.2.10, ns1.host.example. 192.0.2.10, ns2.host.example. 192.0.2.10, photos.host.example. 192.0.2.10")

	person := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	got := must[*hostingv1.GetZoneResponse](h)(zones.GetZone(person, &hostingv1.GetZoneRequest{ZoneId: theirs}))
	var by, elsewhere []string
	for _, r := range got.GetSiteRecords() {
		by = append(by, fmt.Sprintf("%s %s %s/%s", r.GetRecord().GetName(), r.GetRecord().GetType(), r.GetProject(), r.GetSite()))
	}
	for _, e := range got.GetElsewhere() {
		elsewhere = append(elsewhere, e.GetName()+" "+e.GetSite())
	}
	if want := "early A anna/early, early AAAA anna/early, shop A anna2/shop, shop AAAA anna2/shop, www.shop A anna2/shop, www.shop AAAA anna2/shop"; strings.Join(by, ", ") != want {
		t.Errorf("by itself: %q, want %q", by, want)
	}
	if want := "alias site1, git.cloud site3, old site0"; strings.Join(elsewhere, ", ") != want {
		t.Errorf("elsewhere: %q, want %q", elsewhere, want)
	}
	// Who else has sites in the host's zone is nobody's business.
	if r := must[*hostingv1.GetZoneResponse](h)(zones.GetZone(person, &hostingv1.GetZoneRequest{ZoneId: hosts})).GetSiteRecords(); len(r) != 4 || r[0].GetSite() != "" || r[0].GetProject() != "" {
		t.Errorf("the host's zone shows %v", r)
	}

	// What a site says of its domains.
	domains := map[string]string{}
	for _, st := range must[*hostingv1.ListSitesResponse](h)(sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: anna2})).GetSites() {
		if len(st.GetDnsRecords()) != 0 {
			t.Errorf("%s wants records %v elsewhere", st.GetName(), st.GetDnsRecords())
		}
		for _, d := range st.GetDomains() {
			domains[d.GetName()] = fmt.Sprintf("%s %t %t", d.GetZone(), d.GetZoneUsed(), d.GetZoneRecords())
		}
	}
	if domains["shop.example.com"] != "example.com false true" || domains["old.example.com"] != "example.com false false" {
		t.Errorf("domains %v", domains)
	}

	// The zone's own record goes, and Innkeeper's comes.
	records := got.GetRecords()[:0]
	for _, r := range got.GetRecords() {
		if r.GetName() != "old" && r.GetName() != "own" {
			records = append(records, r)
		}
	}
	must[*hostingv1.SaveRecordsResponse](h)(zones.SaveRecords(person, &hostingv1.SaveRecordsRequest{ZoneId: theirs, Version: 1, Records: records}))
	expect("without the old record", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.10, old.example.com. 192.0.2.10, own.example.com. 192.0.2.10, shop.example.com. 192.0.2.10, www.shop.example.com. 192.0.2.10")

	// A nearer zone has the names in it, until it is removed.
	near := create(anna, "shop.example.com")
	expect("beside a nearer zone", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.10, old.example.com. 192.0.2.10, own.example.com. 192.0.2.10")
	expect("the nearer zone", near, "shop.example.com. 192.0.2.10, www.shop.example.com. 192.0.2.10")
	must[*hostingv1.RemoveZoneResponse](h)(zones.RemoveZone(person, &hostingv1.RemoveZoneRequest{ZoneId: near}))
	must[*hostingv1.RemoveSiteResponse](h)(sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: shop}))
	expect("without the site", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.10, old.example.com. 192.0.2.10, own.example.com. 192.0.2.10")

	// A project that is somebody else's now takes its sites out of the zone.
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, berts, anna2)
	if err := h.svc.syncZoneSites(bg, jobs.Event{Type: customers.EventProjectMoved, Subject: anna2}); err != nil {
		t.Fatal(err)
	}
	expect("without the other project", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.10")

	// Another address of the server is in all of them.
	h.withNameServers("ns1.host.example", "ns2.host.example")
	h.exec(`UPDATE installation SET answers = jsonb_set(answers, '{identity,public_ipv4}', '"192.0.2.99"')`)
	if err := h.svc.syncNameServers(bg, jobs.Event{Type: setup.EventChanged, Data: map[string]string{"changed": "identity"}}); err != nil {
		t.Fatal(err)
	}
	expect("with another address", theirs, "alias.example.com. old.example.com., early.example.com. 192.0.2.99")
}

// TestNamesBelow: a site can have all names below a domain whose DNS is here, and
// the records that its certificate takes go into the zone and out again
// (ADR-0036, decision 9).
func TestNamesBelow(t *testing.T) {
	h := newHarness(t)
	node, other := h.addNode("main", time.Second, "web", "dns", "edge"), h.addNode("second", time.Second, "dns")
	leads := h.withNameServers("ns1.host.example", "ns2.host.example")
	zones, sites := zoneHandler{h.svc}, siteHandler{h.svc}
	person := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	project := must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "anna", NodeId: node.String(), CustomerId: h.customer("Annas Bakery")})).GetAccount().GetId()
	refused := func(what string, err error, want connect.Code, says string) {
		t.Helper()
		if code(err) != want || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want %v with %q", what, err, want, says)
		}
	}
	_, err := sites.CreateSite(person, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "shop", Domain: "*.shop.example.com"})
	refused("as a first domain", err, connect.CodeInvalidArgument, "add that first")
	site := must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(person, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "shop", Domain: "shop.example.com"})).GetSite().GetId()
	add := func(domain string) error {
		_, err := sites.AddDomain(person, &hostingv1.AddDomainRequest{SiteId: site, Domain: domain})
		return err
	}
	refused("without the zone", add("*.shop.example.com"), connect.CodeFailedPrecondition, "needs the DNS of shop.example.com, or of the domain above it, to be here")
	zone := must[*hostingv1.CreateZoneResponse](h)(zones.CreateZone(person, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com"})).GetZone().GetId()
	if err := add("*.Shop.example.com"); err != nil {
		t.Fatal(err)
	}
	_, err = sites.AddDomain(person, &hostingv1.AddDomainRequest{SiteId: site, Domain: "*.example.com", AddWww: true})
	refused("with www.", err, connect.CodeInvalidArgument, "leave www. out")
	h.sync()
	h.sync()
	if _, z := h.zoneOn(node, zone); !strings.Contains(z, "*.shop.example.com. A 192.0.2.10") {
		t.Errorf("the zone has\n%s", z)
	}

	// The edge gets a certificate once the domain leads here.
	wildcards := func() string {
		rows, err := h.st.Queries().WildcardsOnNode(bg, node)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, " ")
	}
	if w := wildcards(); w != "" {
		t.Errorf("certificates for %q before the domain leads here", w)
	}
	leads["example.com"] = []string{"ns1.host.example", "ns2.host.example"}
	h.events.take()
	must[*hostingv1.LookAtZoneResponse](h)(zones.LookAtZone(person, &hostingv1.LookAtZoneRequest{ZoneId: zone}))
	if e := h.events.take(); len(e) != 1 || e[0].Type != EventZoneLeads || wildcards() != "*.shop.example.com" {
		t.Errorf("once it leads here: %v, certificates for %q", e, wildcards())
	}

	// Its server asks for a record, and later for none.
	const value = "LPJNul-wow4m6DsqxbninhsWHlwfp0JecwQzYpOLmCQ"
	report := func(node uuid.UUID, wants ...*agentv1.DnsChallenge) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.EdgeReport{Challenges: wants})
		if err != nil {
			t.Fatal(err)
		}
		h.exec(`INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, report) VALUES ($1, 'edge', $1, 1, '', 1, $2)
			ON CONFLICT (node_id, kind, object_id) DO UPDATE SET report = EXCLUDED.report`, node, b)
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.edgeReported(bg, tx, q, node, h.now) }); err != nil {
			t.Fatal(err)
		}
	}
	texts := func(node uuid.UUID) string {
		_, z := h.zoneOn(node, zone)
		var out []string
		for l := range strings.Lines(z) {
			if strings.Contains(l, " TXT ") {
				out = append(out, strings.TrimSpace(l))
			}
		}
		return strings.Join(out, "; ")
	}
	wants := &agentv1.DnsChallenge{Name: "_acme-challenge.shop.example.com", Value: value}
	report(node, wants, &agentv1.DnsChallenge{Name: "_acme-challenge.example.com", Value: value}, &agentv1.DnsChallenge{Name: "www.example.com", Value: value},
		&agentv1.DnsChallenge{Name: "_acme-challenge.shop.example.com", Value: "v=spf1 -all"})
	report(other, wants) // which has no such site
	if e := h.events.events; len(e) != 1 || e[0].Type != EventZoneChanged {
		t.Errorf("published %v", e)
	}
	h.sync()
	for _, n := range []uuid.UUID{node, other} {
		if got, want := texts(n), `_acme-challenge.shop.example.com. TXT "`+value+`"`; got != want {
			t.Errorf("a name server has %q, want %q", got, want)
		}
	}
	report(node, wants)
	if e := h.events.take(); len(e) != 0 {
		t.Errorf("the same again: %v", e)
	}
	// It is no record of the zone's, for people.
	if z := must[*hostingv1.GetZoneResponse](h)(zones.GetZone(person, &hostingv1.GetZoneRequest{ZoneId: zone})); len(z.GetRecords()) != 0 {
		t.Errorf("people see %v", z.GetRecords())
	}
	report(node)
	h.sync()
	if got := texts(node) + texts(other); got != "" {
		t.Errorf("left: %q", got)
	}

	if _, err := sites.CheckDomains(person, &hostingv1.CheckDomainsRequest{SiteId: site}); err != nil {
		t.Error(err)
	}
	must[*hostingv1.RemoveDomainResponse](h)(sites.RemoveDomain(person, &hostingv1.RemoveDomainRequest{SiteId: site, Domain: "*.shop.example.com"}))
	if w := wildcards(); w != "" {
		t.Errorf("certificates for %q after the name was removed", w)
	}
}

// TestOneRecord adds one record, and takes it out, beside those that are there.
func TestOneRecord(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "dns")
	h.withNameServers("ns1.host.example", "ns2.host.example")
	zones := zoneHandler{h.svc}
	made, err := zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: h.mustCreate("shop", node.String()).GetId(), Name: "example.com", Records: []*hostingv1.Record{
		record("@", "A", "192.0.2.10"), {Name: "@", Type: "MX", Ttl: 600, Data: "10 mail.example.org"}, record("www", "CNAME", "example.com"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetZone().GetId()
	has := func() string {
		t.Helper()
		res, err := zones.GetZone(h.owner, &hostingv1.GetZoneRequest{ZoneId: id})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range res.GetRecords() {
			out = append(out, fmt.Sprintf("%s %d %s %s", r.GetName(), r.GetTtl(), r.GetType(), r.GetData()))
		}
		return fmt.Sprint(res.GetZone().GetVersion(), " ", strings.Join(out, "; "))
	}
	const mail, www = "@ 600 MX 10 mail.example.org.", "; www 3600 CNAME example.com."
	for i, c := range []struct {
		add  *hostingv1.Record
		want string
	}{
		{record("_acme-challenge", "TXT", "one"), "2 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 3600 TXT one" + www},
		{record("_ACME-challenge.example.com.", "txt", "one"), "2 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 3600 TXT one" + www},
		{&hostingv1.Record{Name: "_acme-challenge", Type: "TXT", Data: "one", Ttl: 60}, "3 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 60 TXT one" + www},
		{record("_acme-challenge", "TXT", "two"), "4 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 60 TXT one; _acme-challenge 60 TXT two" + www},
	} {
		if _, err := zones.AddRecord(h.owner, &hostingv1.AddRecordRequest{ZoneId: id, Record: c.add}); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
		if got := has(); got != c.want {
			t.Errorf("%d: it has\n%s\nwant\n%s", i, got, c.want)
		}
	}
	for want, r := range map[string]*hostingv1.Record{
		"it must be an IPv4 address": record("a", "A", "nowhere"),
		"CNAME":                      record("www", "A", "192.0.2.1"),
		"it must be an IPv6 address": record("", "AAAA", "nowhere"),
		"write _acme-challenge.example.com., or leave out example.com": record("_acme-challenge.example.com", "TXT", "one"),
	} {
		if _, err := zones.AddRecord(h.owner, &hostingv1.AddRecordRequest{ZoneId: id, Record: r}); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", r, err)
		}
	}
	for i, c := range []struct {
		name, kind, data string
		removed          uint32
		want             string
	}{
		{"_acme-challenge", "TXT", "three", 0, "4 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 60 TXT one; _acme-challenge 60 TXT two" + www},
		{"_acme-challenge.example.com.", "TXT", "one", 1, "5 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 60 TXT two" + www},
		{"_acme-challenge", "A", "", 0, "5 @ 3600 A 192.0.2.10; " + mail + "; _acme-challenge 60 TXT two" + www},
		{"_acme-challenge", "txt", "", 1, "6 @ 3600 A 192.0.2.10; " + mail + www},
		{"@", "A", "", 1, "7 " + mail + www},
	} {
		res, err := zones.RemoveRecord(h.owner, &hostingv1.RemoveRecordRequest{ZoneId: id, Name: c.name, Type: c.kind, Data: c.data})
		if err != nil || res.GetRemoved() != c.removed {
			t.Errorf("%d: %d removed, %v", i, res.GetRemoved(), err)
		}
		if got := has(); got != c.want {
			t.Errorf("%d: it has\n%s\nwant\n%s", i, got, c.want)
		}
	}
	if _, err := zones.AddRecord(h.owner, &hostingv1.AddRecordRequest{ZoneId: id}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("no record: %v", err)
	}
	// One more of a kind that others remember for longer than usual, and then one for less.
	for i, c := range []struct {
		ttl  uint32
		want string
	}{{7200, "8 * 7200 TXT 0"}, {0, "9 * 7200 TXT 0; * 7200 TXT 1"}, {60, "10 * 60 TXT 0; * 60 TXT 1; * 60 TXT 2"}} {
		if _, err := zones.AddRecord(h.owner, &hostingv1.AddRecordRequest{ZoneId: id, Record: &hostingv1.Record{Name: "*", Type: "TXT", Data: fmt.Sprint(i), Ttl: c.ttl}}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Replace(has(), mail, "", 1); got != strings.Replace(c.want, " ", " ; ", 1)+www {
			t.Errorf("with %d: %s", c.ttl, got)
		}
	}
	// Nobody empties a zone because their program forgot a word.
	for _, r := range []*hostingv1.RemoveRecordRequest{{ZoneId: id}, {ZoneId: id, Name: "www"}, {ZoneId: id, Type: "MX"}, {ZoneId: id, Name: "www.example.com", Type: "CNAME"}, {ZoneId: id, Name: "www", Type: "A", Data: "x"}} {
		if _, err := zones.RemoveRecord(h.owner, r); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: %v", r, err)
		}
	}
}
