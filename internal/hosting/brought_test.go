// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *claiming) mayBring(customer, who, name string) string {
	h.t.Helper()
	err := h.svc.MayBring(bg, uuid.MustParse(customer), uuid.MustParse(h.projects[who]), uuid.Nil, name)
	if err == nil {
		return ""
	}
	if !isRefusal(err) && !strings.Contains(err.Error(), "registry") {
		h.t.Fatal(err)
	}
	return refusalText(err)
}

// TestBroughtDomain: the DNS of a domain that moves here has the records that go along, and the site
// here gets its own.
func TestBroughtDomain(t *testing.T) {
	h, r := registering(t)
	r["tulips.example"] = []string{"ns1.old.example"}
	in := []*hostingv1.Record{
		{Name: "@", Type: "A", Ttl: 300, Data: "203.0.113.5"},
		{Name: "@", Type: "AAAA", Ttl: 300, Data: "2001:db8::5"},
		{Name: "www", Type: "CNAME", Ttl: 300, Data: "old.example."},
		{Name: "@", Type: "MX", Ttl: 300, Data: "10 mail.old.example."},
		{Name: "blog", Type: "A", Ttl: 300, Data: "203.0.113.6"},
	}
	var err error
	if h.brings, err = h.svc.RecordsToBring("tulips.example", in); err != nil {
		t.Fatal(err)
	}
	if why := h.mayBring(h.tina, "tina", "tulips.example"); why != "" {
		t.Fatalf("Tina may not: %s", why)
	}
	id, made, err := h.zoned("tina", "tulips.example")
	if err != nil || !made || id == nil {
		t.Fatal(id, made, err)
	}
	h.byItself(audit.ActionZoneCreated, `{"name": "tulips.example", "project": "tina", "records": "5"}`)
	if n := h.countOf(`SELECT count(*) FROM zone_versions WHERE number = 1 AND added = 5`); n != 1 {
		t.Error("the first version does not say what it added")
	}
	h.registered(h.tina, "tulips.example")
	_, body := h.zoneOn(h.node, id.String())
	if !strings.Contains(body, "tulips.example. A 203.0.113.5") || !strings.Contains(body, "tulips.example. AAAA 2001:db8::5") || !strings.Contains(body, "www.tulips.example. CNAME old.example.") {
		t.Errorf("before it is here, the DNS has %s", body)
	}
	takes := func() {
		t.Helper()
		// Both at once: there is no moment at which nobody knows where the site is.
		if err := h.tx(func(tx pgx.Tx, q *db.Queries) error {
			if out, err := h.svc.AddRegisteredDomain(bg, tx, q, uuid.MustParse(h.sites["tina"]), "tulips.example", h.now); err != nil || out != "" {
				t.Fatal(out, err)
			}
			return h.svc.SiteTakesOver(bg, tx, q, *id, h.brings)
		}); err != nil {
			t.Fatal(err)
		}
	}
	takes()
	if n := h.countOf(`SELECT count(*) FROM zone_versions WHERE number = 2 AND removed = 3 AND added = 0`); n != 1 {
		t.Error("the second version does not say what it removed")
	}
	h.byItself(audit.ActionZoneChanged, `{"name": "tulips.example", "project": "tina", "version": "2", "added": "0", "removed": "3"}`)
	_, body = h.zoneOn(h.node, id.String())
	for _, want := range []string{"\ntulips.example. A 192.0.2.10", "\nwww.tulips.example. A 192.0.2.10", "\ntulips.example. MX 10 mail.old.example.", "\nblog.tulips.example. A 203.0.113.6"} {
		if !strings.Contains("\n"+body, want) {
			t.Errorf("without %q, the DNS has %s", want, body)
		}
	}
	if strings.Contains(body, "203.0.113.5") || strings.Contains(body, "2001:db8::5") || strings.Contains(body, "tulips.example. CNAME") {
		t.Errorf("the DNS still leads to the old server: %s", body)
	}

	takes()
	if n := h.countOf(`SELECT max(number) FROM zone_versions`); n != 2 {
		t.Errorf("a second time makes version %d", n)
	}

	// Without a site here, all goes along: the site stays where it is.
	h.brings, err = h.svc.RecordsToBring("roses.example", in)
	if err != nil {
		t.Fatal(err)
	}
	if id, _, err = h.zoned("tina", "roses.example"); err != nil {
		t.Fatal(err)
	}
	if _, body = h.zoneOn(h.node, id.String()); !strings.Contains(body, "roses.example. A 203.0.113.5") || !strings.Contains(body, "www.roses.example. CNAME old.example.") {
		t.Errorf("the DNS has %s", body)
	}
	if _, err := h.svc.RecordsToBring("roses.example", []*hostingv1.Record{{Name: "@", Type: "A", Ttl: 300, Data: "here"}}); !isRefusal(err) && !strings.Contains(err.Error(), "record") {
		t.Errorf("a record that is none: %v", err)
	}
	// What did not move goes, with its records.
	if err := h.tx(func(tx pgx.Tx, q *db.Queries) error { return h.svc.DropRegisteredZone(bg, tx, q, *id, h.now) }); err != nil {
		t.Fatal(err)
	}
	if z, err := h.svc.ZoneNow(bg, h.st.Queries(), *id); err != nil || !z.Gone {
		t.Errorf("it is still there: %+v, %v", z, err)
	}
}

// TestTakesOverWhatItWas: what somebody entered while the domain was on its way is theirs.
func TestTakesOverWhatItWas(t *testing.T) {
	h, _ := registering(t)
	var err error
	if h.brings, err = h.svc.RecordsToBring("tulips.example", []*hostingv1.Record{{Name: "@", Type: "A", Ttl: 300, Data: "203.0.113.5"}, {Name: "www", Type: "A", Ttl: 300, Data: "203.0.113.5"}}); err != nil {
		t.Fatal(err)
	}
	id, _, err := h.zoned("tina", "tulips.example")
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE zone_versions SET records = replace(records::text, '"www"', '"shop"')::jsonb`)
	takes := func() {
		t.Helper()
		if err := h.tx(func(tx pgx.Tx, q *db.Queries) error { return h.svc.SiteTakesOver(bg, tx, q, *id, h.brings) }); err != nil {
			t.Fatal(err)
		}
	}
	takes()
	if _, body := h.zoneOn(h.node, id.String()); strings.Contains(body, "\ntulips.example. A") || !strings.Contains(body, "shop.tulips.example. A 203.0.113.5") {
		t.Errorf("the DNS has %s", body)
	}
	h.exec(`UPDATE zone_versions SET records = '[{"name": "@", "type": "A", "ttl": 300, "data": "203.0.113.7"}]'`)
	takes()
	if n := h.countOf(`SELECT max(number) FROM zone_versions`); n != 2 {
		t.Errorf("what they entered goes with version %d", n)
	}
	h.exec(`UPDATE zones SET removed_at = now()`)
	takes()
}

// TestMayBring: whose a domain is shows only once it moves. One that leads here already is not given
// to whoever says that it is theirs.
func TestMayBring(t *testing.T) {
	h, r := registering(t)
	ours := []string{"ns1.host.example", "ns2.host.example"}
	r["tulips.example"], r["roses.example"], r["lilies.example"] = ours, []string{"ns1.old.example"}, []string{"?"}
	if why := h.mayBring(h.mallory, "mallory", "tulips.example"); why != refusalText(errLeadsHere) {
		t.Errorf("one that leads here: %q", why)
	}
	if why := h.mayBring(h.tina, "tina", "roses.example"); why != "" {
		t.Errorf("one that leads elsewhere: %q", why)
	}
	if why := h.mayBring(h.tina, "tina", "lilies.example"); why == "" {
		t.Error("nobody knows where it leads, and nobody minds")
	}
	if why := h.mayBring(h.tina, "mallory", "roses.example"); why == "" {
		t.Error("another customer's project")
	}

	// Tina has its DNS here, and moves the rest.
	if _, _, err := h.zoned("tina", "tulips.example"); err != nil {
		t.Fatal(err)
	}
	if why := h.mayBring(h.tina, "tina", "tulips.example"); why != "" {
		t.Errorf("her own: %q", why)
	}
	if why := h.mayBring(h.mallory, "mallory", "tulips.example"); why == "" {
		t.Error("somebody else may have it")
	}
	has := func(customer, name string) string {
		t.Helper()
		id, err := h.svc.HasZone(bg, h.svc.store.Queries(), uuid.MustParse(customer), name)
		if err != nil {
			t.Fatal(err)
		}
		if id == nil {
			return ""
		}
		return id.String()
	}
	if got := has(h.tina, "tulips.example"); got != h.projects["tina"] {
		t.Errorf("her DNS is in %q", got)
	}
	if got := has(h.mallory, "tulips.example") + has(h.tina, "roses.example"); got != "" {
		t.Errorf("DNS that is not there, or somebody else's: %q", got)
	}
	// Also if she removed it lately.
	h.exec(`UPDATE zones SET removed_at = $1`, h.now)
	h.now = h.now.Add(time.Hour)
	if why := h.mayBring(h.tina, "tina", "tulips.example"); why != "" {
		t.Errorf("her own of an hour ago: %q", why)
	}
	if why := h.mayBring(h.mallory, "mallory", "tulips.example"); why == "" {
		t.Error("somebody else may have it an hour later")
	}
}

func TestLeadsNow(t *testing.T) {
	h, r := registering(t)
	r["tulips.example"], r["roses.example"], r["lilies.example"] = []string{"ns1.host.example", "ns2.host.example"}, []string{"ns1.old.example", "ns2.old.example"}, []string{"?"}
	r["roses.example DS"] = []string{"4711 13 2 ABAB"}
	for name, want := range map[string]struct{ here, signed bool }{"tulips.example": {true, false}, "roses.example": {false, true}} {
		servers, here, signed, err := h.svc.LeadsNow(bg, name)
		if err != nil || here != want.here || signed != want.signed || !slices.Equal(servers, r[name]) {
			t.Errorf("%s: %v, %v, %v, %v", name, servers, here, signed, err)
		}
	}
	if _, _, _, err := h.svc.LeadsNow(bg, "lilies.example"); err == nil {
		t.Error("nobody answers, and it leads nowhere")
	}
}
