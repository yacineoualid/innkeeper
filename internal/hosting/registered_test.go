// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// registering is two customers who are strangers to each other, on a server with DNS.
func registering(t *testing.T) (*claiming, registry) {
	t.Helper()
	h := newClaiming(t)
	h.exec(`UPDATE nodes SET roles = roles || '{dns}'`)
	r := h.withNameServers("ns1.host.example", "ns2.host.example")
	h.svc.cfg.Domains = r
	return h, r
}

func (h *claiming) tx(do func(tx pgx.Tx, q *db.Queries) error) error {
	h.t.Helper()
	err := h.st.TxPgx(context.Background(), do)
	h.sync()
	return err
}

func (h *claiming) countOf(sql string) (n int64) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(bg, sql).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *claiming) zoned(who, name string) (id *uuid.UUID, made bool, err error) {
	h.t.Helper()
	err = h.tx(func(tx pgx.Tx, q *db.Queries) (err error) {
		id, made, err = h.svc.RegisteredZone(bg, tx, q, uuid.MustParse(h.projects[who]), name, h.brings, h.now)
		return err
	})
	return id, made, err
}

func (h *claiming) registered(customer, name string) {
	h.t.Helper()
	if err := h.tx(func(tx pgx.Tx, q *db.Queries) error {
		return h.svc.DomainRegistered(bg, tx, q, uuid.MustParse(customer), name, h.now)
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *claiming) gets(who, name string) string {
	h.t.Helper()
	var leftOut string
	if err := h.tx(func(tx pgx.Tx, q *db.Queries) (err error) {
		leftOut, err = h.svc.AddRegisteredDomain(bg, tx, q, uuid.MustParse(h.sites[who]), name, h.now)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return leftOut
}

func (h *claiming) may(customer, who, name string, site bool) string {
	h.t.Helper()
	id := uuid.Nil
	if site {
		id = uuid.MustParse(h.sites[who])
	}
	err := h.svc.MayRegister(bg, uuid.MustParse(customer), uuid.MustParse(h.projects[who]), id, name)
	if err == nil {
		return ""
	}
	if !isRefusal(err) {
		h.t.Fatal(err)
	}
	return refusalText(err)
}

// TestRegisteredDomain: the DNS is there and signed before the domain is, and then the site has it,
// and nobody has to show anything.
func TestRegisteredDomain(t *testing.T) {
	h, _ := registering(t)
	if why := h.may(h.tina, "tina", "tulips.example", true); why != "" {
		t.Fatalf("Tina may not: %s", why)
	}
	if n := h.countOf(`SELECT count(*) FROM zones`) + h.countOf(`SELECT count(*) FROM domain_claims`) + h.countOf(`SELECT sum(domains_added) FROM hosting_accounts`); n != 0 {
		t.Errorf("asking left %d things behind", n)
	}
	id, made, err := h.zoned("tina", "tulips.example")
	if err != nil || !made || id == nil {
		t.Fatal(id, made, err)
	}
	// Nobody did it who is signed in.
	h.byItself(audit.ActionZoneCreated, `{"name": "tulips.example", "project": "tina", "records": "0"}`)
	h.byItself(audit.ActionZoneSigned, `{"name": "tulips.example"}`)
	at := func() ZoneNow {
		t.Helper()
		z, err := h.svc.ZoneNow(bg, h.st.Queries(), *id)
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	if z := at(); z.Ready || z.Gone || !strings.HasPrefix(z.Key, "257 3 13 ") {
		t.Errorf("at first: %+v", z)
	}
	h.exec(`UPDATE node_objects SET observed_generation = generation, state = 'ready' WHERE kind = 'zone'`)
	if z := at(); !z.Ready {
		t.Errorf("once the server has it: %+v", z)
	}
	if again, made, err := h.zoned("tina", "tulips.example"); err != nil || made || again == nil || *again != *id {
		t.Errorf("a second time: %v, %v, %v", again, made, err)
	}

	h.registered(h.tina, "tulips.example")
	if s := h.state(h.tina, "tulips.example"); s != "proven registered" {
		t.Errorf("Tina's claim: %s", s)
	}
	if out := h.gets("tina", "tulips.example"); out != "" {
		t.Errorf("left out: %s", out)
	}
	if got, _ := h.has("tina"); got != "tulips.example* www.tulips.example" {
		t.Errorf("the site has %s", got)
	}
	if got := h.served("tina"); got != "tulips.example www.tulips.example" {
		t.Errorf("served: %s", got)
	}
	if out := h.gets("tina", "tulips.example"); out != "" {
		t.Errorf("a second time: %s", out)
	}
	// Another one stands beside it.
	if out := h.gets("tina", "roses.example"); out != "" {
		t.Errorf("a second domain: %s", out)
	}
	if got, _ := h.has("tina"); !strings.Contains(got, "tulips.example*") || !strings.Contains(got, "roses.example") || strings.Contains(got, "roses.example*") {
		t.Errorf("with two domains, the site has %s", got)
	}
	if _, body := h.zoneOn(h.node, id.String()); !strings.Contains(body, "\ntulips.example. A 192.0.2.10") || !strings.Contains(body, "\nwww.tulips.example. A 192.0.2.10") {
		t.Errorf("the DNS has %s", body)
	}
}

// TestRegisteredFromOthers: somebody entered the domain long ago, and never had it. Whoever has it
// registered gets it, and is told before if they cannot.
func TestRegisteredFromOthers(t *testing.T) {
	h, _ := registering(t)
	if err := h.adds("mallory", "tulips.example"); err != nil {
		t.Fatal(err)
	}
	h.registered(h.tina, "tulips.example")
	if out := h.gets("tina", "tulips.example"); out != "" {
		t.Errorf("Tina does not get it: %s", out)
	}
	if got, _ := h.has("tina"); !strings.HasPrefix(got, "tulips.example*") {
		t.Errorf("Tina has %s", got)
	}
	if got, _ := h.has("mallory"); strings.Contains(got, "tulips.example") {
		t.Errorf("Mallory has %s", got)
	}

	if len(h.told) != 1 || !strings.Contains(h.told[0], h.mallory+": tulips.example is not in your project mallory any more") || !strings.Contains(h.told[0], "Nobody had registered it") {
		t.Errorf("Mallory reads %q", h.told)
	}

	// The same with DNS that somebody made for a name that they do not have, and with names below.
	theirs, _, err := h.zoned("mallory", "roses.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.adds("mallory", "shop.roses.example"); err != nil {
		t.Fatal(err)
	}
	if why := h.may(h.tina, "tina", "roses.example", true); why != "" {
		t.Errorf("roses.example: %q", why)
	}
	if id, _, err := h.zoned("tina", "roses.example"); err != nil || id != nil {
		t.Errorf("before it is registered: %v, %v", id, err)
	}
	h.registered(h.tina, "roses.example")
	if id, made, err := h.zoned("tina", "roses.example"); err != nil || !made || id == nil {
		t.Errorf("once it is registered: %v, %v, %v", id, made, err)
	}
	if z, err := h.svc.ZoneNow(bg, h.st.Queries(), *theirs); err != nil || !z.Gone {
		t.Errorf("Mallory's DNS: %+v, %v", z, err)
	}
	if got, _ := h.has("mallory"); strings.Contains(got, "roses") {
		t.Errorf("Mallory has %s", got)
	}
	if all := strings.Join(h.told, " "); !strings.Contains(all, "The DNS of roses.example is not in your project mallory any more") || !strings.Contains(all, "shop.roses.example is not in your project") {
		t.Errorf("Mallory reads %q", h.told)
	}
	if n := h.countOf(`SELECT count(*) FROM domain_claims WHERE customer_id = '` + h.mallory + `'`); n != 0 {
		t.Errorf("Mallory claims %d names", n)
	}

	// Mail of somebody else stands in the way, and so does what the host has.
	h.exec(`INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES ($1, 'lilies.example', 's', 'p', 'p', now(), now())`, h.projects["mallory"])
	if why := h.may(h.tina, "tina", "lilies.example", false); why != "somebody else has mail for lilies.example here. Ask your host" {
		t.Errorf("lilies.example: %q", why)
	}
	h.exec(`UPDATE mail_domains SET removed_at = now()`)
	own := must[*hostingv1.CreateAccountResponse](h.harness)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "own"})).GetAccount().GetId()
	h.exec(`INSERT INTO zones (account_id, name, serial, created_at, updated_at) VALUES ($1, 'shop.daisies.example', 1, now(), now())`, own)
	if why := h.may(h.tina, "tina", "daisies.example", false); why != "the host has shop.daisies.example in a project. Ask them" {
		t.Errorf("daisies.example: %q", why)
	}
	// A customer has the DNS of a name in one project.
	second := must[*hostingv1.CreateAccountResponse](h.harness)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "second", CustomerId: h.tina})).GetAccount().GetId()
	h.projects["second"] = second
	if why := h.may(h.tina, "second", "roses.example", false); why != "the DNS of roses.example is in the project tina: choose that one" {
		t.Errorf("roses.example in another project: %q", why)
	}
	for what, got := range map[string]string{
		"another customer's project": h.may(h.tina, "mallory", "lilies.example", false),
		"a public suffix":            h.may(h.tina, "tina", "co.uk", false),
	} {
		if got == "" {
			t.Errorf("%s: nobody minds", what)
		}
	}
	if err := h.svc.MayRegister(bg, uuid.MustParse(h.tina), uuid.MustParse(h.projects["tina"]), uuid.MustParse(h.sites["mallory"]), "lilies.example"); !isRefusal(err) || !strings.Contains(err.Error(), "no such site") {
		t.Errorf("another customer's site: %v", err)
	}
	h.exec(`UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'x' WHERE name = 'tina'`)
	if why := h.may(h.tina, "tina", "lilies.example", false); why != "this project is suspended" {
		t.Errorf("a suspended project: %q", why)
	}
	h.exec(`UPDATE hosting_accounts SET suspended_at = NULL, suspended_for = ''`)
	h.exec(`UPDATE installation SET answers = '{}'`)
	if why := h.may(h.tina, "tina", "lilies.example", false); !strings.Contains(why, "no name servers yet") {
		t.Errorf("without name servers: %q", why)
	}
}

// TestRegisteredDNSGoes: what was made for a domain goes if the domain cannot be had, and the
// signatures go if the registry does not take the key.
func TestRegisteredDNSGoes(t *testing.T) {
	h, _ := registering(t)
	id, _, err := h.zoned("tina", "tulips.example")
	if err != nil {
		t.Fatal(err)
	}
	unsign := func() {
		t.Helper()
		if err := h.tx(func(tx pgx.Tx, q *db.Queries) error { return h.svc.UnsignRegistered(bg, tx, q, *id, h.now) }); err != nil {
			t.Fatal(err)
		}
	}
	unsign()
	z, err := h.svc.ZoneNow(bg, h.st.Queries(), *id)
	if err != nil || z.Key != "" || z.Gone {
		t.Errorf("without signatures: %+v, %v", z, err)
	}
	unsign() // nothing happens
	drop := func(id uuid.UUID) ZoneNow {
		t.Helper()
		if err := h.tx(func(tx pgx.Tx, q *db.Queries) error { return h.svc.DropRegisteredZone(bg, tx, q, id, h.now) }); err != nil {
			t.Fatal(err)
		}
		z, err := h.svc.ZoneNow(bg, h.st.Queries(), id)
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	if z := drop(*id); !z.Gone {
		t.Errorf("it is still there: %+v", z)
	}
	if row, body := h.zoneOn(h.node, id.String()); !row.Deleted {
		t.Errorf("the server keeps %s", body)
	}
	// Somebody put records in: that stays.
	if id, _, err = h.zoned("tina", "roses.example"); err != nil {
		t.Fatal(err)
	}
	must[*hostingv1.SaveRecordsResponse](h.harness)(zoneHandler{h.svc}.SaveRecords(h.owner, &hostingv1.SaveRecordsRequest{ZoneId: id.String(), Version: 1, Records: []*hostingv1.Record{record("@", "TXT", `"hello"`)}}))
	if z := drop(*id); z.Gone {
		t.Error("the records that somebody entered are gone")
	}
}

// TestMoveToRegistered: a new WordPress goes to its domain once a visitor would see it there, and
// not if somebody has done something else with it since.
func TestMoveToRegistered(t *testing.T) {
	h := newOrdering(t)
	o := h.ordered("Anna")
	o.WordPress = true
	made := h.must(o)
	home, problem, refused := h.state(made).Address, "no certificate yet", error(nil)
	preparing, absent := false, false
	registry := h.withNameServers("ns1.host.example", "ns2.host.example")
	visits := 0
	var moved []string
	h.svc.ask = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if node != h.node {
			t.Errorf("asked %s", node)
		}
		switch {
		case refused != nil:
			return nil, refused
		case req.GetVisitSite() != nil:
			if req.GetVisitSite().GetHost() != "tulips.example" {
				t.Errorf("visits %v", req)
			}
			visits++
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_VisitSite{VisitSite: &agentv1.VisitSiteResponse{Problem: problem}}}, nil
		case req.GetReadWordpress() != nil:
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadWordpress{ReadWordpress: &agentv1.ReadWordPressResponse{Home: home, Preparing: preparing, Absent: absent}}}, nil
		}
		moved = append(moved, req.GetStartWordpressJob().GetMove().GetUrl())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartWordpressJob{StartWordpressJob: &agentv1.StartWordPressJobResponse{}}}, nil
	}
	look := func(what string, over bool, wrong string, moves int) {
		t.Helper()
		got, err := h.svc.MoveToRegistered(bg, made.Site, "tulips.example")
		if got != over || (err == nil) != (wrong == "") || err != nil && !strings.Contains(err.Error(), wrong) || len(moved) != moves {
			t.Errorf("%s: over %v, %v, moved %v", what, got, err, moved)
		}
	}
	look("the site does not have the domain", true, "", 0)
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		leftOut, err := h.svc.AddRegisteredDomain(bg, tx, q, made.Site, "tulips.example", h.now)
		if leftOut != "" {
			t.Error(leftOut)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A visit has the edge ask for a certificate, and authorities count those who ask too early.
	look("nobody finds the domain", false, "does not say yet", 0)
	registry["tulips.example"] = []string{"?"}
	look("the registry does not answer", false, "timeout", 0)
	registry["tulips.example"] = []string{"ns.elsewhere.example"}
	look("it leads elsewhere", false, "does not say yet", 0)
	if visits != 0 {
		t.Errorf("it was visited %d times", visits)
	}
	registry["tulips.example"] = []string{"ns1.host.example", "ns2.host.example"}
	look("no visitor sees it there", false, "no certificate yet", 0)
	refused = nodes.ErrOffline
	look("its server is away", false, "not connected", 0)
	refused, problem, preparing = nil, "", true
	look("it cannot be read yet", false, "cannot be read", 0)
	preparing = false
	look("a visitor sees it there", false, "", 1)
	if moved[0] != "https://tulips.example" {
		t.Errorf("it moved to %v", moved)
	}
	var n int
	if err := h.st.Pool().QueryRow(bg, `SELECT count(*) FROM audit_events WHERE action = $1 AND actor_user_id IS NULL AND details->>'domain' = 'tulips.example'`, audit.ActionWordPressMoved).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d entries, %v", n, err)
	}
	was := home
	home = "https://tulips.example"
	look("it is there", true, "", 1)
	home = "https://elsewhere.example"
	look("they moved it somewhere else", true, "", 1)
	home, absent = was, true
	look("they removed it", true, "", 1)
	if over, err := h.svc.MoveToRegistered(bg, uuid.New(), "tulips.example"); !over || err != nil {
		t.Errorf("a site that is gone: %v, %v", over, err)
	}
}

// TestLeavesSigning: once the key of a domain is taken from the registry, its DNS stays signed until
// everybody has forgotten that, and can be signed again with the same key meanwhile.
func TestLeavesSigning(t *testing.T) {
	h, r := registering(t)
	id, _, err := h.zoned("tina", "tulips.example")
	if err != nil {
		t.Fatal(err)
	}
	now := func() ZoneNow {
		t.Helper()
		z, err := h.svc.ZoneNow(bg, h.st.Queries(), *id)
		if err != nil {
			t.Fatal(err)
		}
		return z
	}
	leave := func() {
		t.Helper()
		if err := h.tx(func(tx pgx.Tx, q *db.Queries) error { return h.svc.LeaveSigning(bg, tx, q, *id, h.now) }); err != nil {
			t.Fatal(err)
		}
	}
	look := func() {
		t.Helper()
		if err := h.svc.lookAtZone(bg, *id, "tulips.example", leadsHere); err != nil {
			t.Fatal(err)
		}
		h.sync()
	}
	key := now().Key
	if key == "" || !now().Signed {
		t.Fatalf("at first, it is %+v", now())
	}
	leave()
	if z := now(); z.Key != "" || !z.Signed {
		t.Errorf("once the key is taken away, it is %+v", z)
	}
	if _, body := h.zoneOn(h.node, id.String()); body == "" {
		t.Error("the server has it no more")
	}
	if _, _, err := h.zoned("tina", "tulips.example"); err != nil || now().Key != key {
		t.Errorf("signed again, it is %+v, %v", now(), err)
	}
	leave()
	r["tulips.example"] = []string{"ns1.host.example", "ns2.host.example"}
	h.now = h.now.Add(47 * time.Hour)
	look()
	if !now().Signed {
		t.Error("some still have its key, and it is not signed any more")
	}
	h.now = h.now.Add(time.Hour)
	look()
	if z := now(); z.Signed || z.Gone {
		t.Errorf("two days later, it is %+v", z)
	}
	leave() // nothing happens
	if n := h.countOf(`SELECT count(*) FROM audit_events WHERE action = '` + audit.ActionZoneLeaving + `'`); n != 2 {
		t.Errorf("%d times it is in the audit log", n)
	}
}

// TestMayHave: the staff give a domain that the host has at the registrar to a customer, unless its name
// is with somebody else here.
func TestMayHave(t *testing.T) {
	h, _ := registering(t)
	may := func(customer, name string) string {
		t.Helper()
		err := h.svc.MayHave(bg, h.st.Queries(), uuid.MustParse(customer), name)
		if err == nil {
			return ""
		}
		if !isRefusal(err) {
			t.Fatal(err)
		}
		return refusalText(err)
	}
	if why := may(h.tina, "tulips.example"); why != "" {
		t.Errorf("a name that nobody uses: %s", why)
	}
	for _, name := range []string{"tulips.example", "shop.roses.example"} {
		if err := h.adds("mallory", name); err != nil {
			t.Fatal(err)
		}
	}
	for name, at := range map[string]string{"tulips.example": "tulips.example", "roses.example": "www.shop.roses.example"} {
		if why := may(h.tina, name); !strings.HasPrefix(why, at+" is in the project mallory of ") || !strings.HasSuffix(why, "If the domain is theirs, give it to them") {
			t.Errorf("%s of another customer: %q", name, why)
		}
		if why := may(h.mallory, name); why != "" {
			t.Errorf("%s of their own: %q", name, why)
		}
	}
	own := must[*hostingv1.CreateAccountResponse](h.harness)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "own"})).GetAccount().GetId()
	h.exec(`INSERT INTO zones (account_id, name, serial, created_at, updated_at) VALUES ($1, 'daisies.example', 1, now(), now())`, own)
	if why := may(h.tina, "daisies.example"); !strings.HasPrefix(why, "daisies.example is in your own project own.") {
		t.Errorf("one in a project of the host's: %q", why)
	}
	h.exec(`UPDATE zones SET removed_at = now()`)
	if why := may(h.tina, "daisies.example"); why != "" {
		t.Errorf("once it is not there any more: %q", why)
	}
	if why := may(h.tina, "co.uk"); why == "" {
		t.Error("an ending")
	}
}
