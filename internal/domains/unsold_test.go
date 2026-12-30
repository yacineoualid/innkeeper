// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// old has the host have a domain at OpenSRS that is older than Innkeeper, until a day.
func (h *harness) old(name string, ends time.Time, more ...func(*registrartest.Domain)) {
	d := registrartest.Domain{
		ID: 900 + len(name), Name: name, State: registrar.StateActive, Since: h.now.AddDate(-3, 0, 0), Ends: ends, NameServers: []string{"ns1.old.example", "ns2.old.example"}, Code: "secret", Proven: h.now,
		Holder: registrar.Holder{FirstName: "Otto", LastName: "Alt", Street: "Altweg 1", Postcode: "10115", City: "Berlin", Country: "DE", Email: "otto@example.org", Phone: "+49 30 7654321"},
	}
	for _, change := range more {
		change(&d)
	}
	h.opensrs.World.Set(func(w *registrartest.World) { w.Show(d) })
}

func (h *harness) unsold() []*domainv1.UnsoldDomain {
	h.t.Helper()
	r, err := h.s.ListUnsoldDomains(h.ctx, &domainv1.ListUnsoldDomainsRequest{})
	h.ok(err)
	return r.GetDomains()
}

func (h *harness) unsoldNames() string {
	h.t.Helper()
	var out []string
	for _, u := range h.unsold() {
		out = append(out, u.GetName())
	}
	return strings.Join(out, " ")
}

func (h *harness) lookNow() {
	h.t.Helper()
	_, err := h.s.LookForUnsoldDomains(h.ctx, &domainv1.LookForUnsoldDomainsRequest{})
	h.ok(err)
}

// gives gives the first of them to somebody, as the page does.
func (h *harness) gives(b buyer, change func(*domainv1.GiveUnsoldDomainRequest)) (string, error) {
	h.t.Helper()
	u := h.unsold()[0]
	req := &domainv1.GiveUnsoldDomainRequest{RegistrarId: u.GetRegistrarId(), Name: u.GetName(), CustomerId: b.customer.String(), Tell: true}
	if len(u.GetPrices()) > 0 {
		req.PriceId = u.GetPrices()[0].GetId()
	}
	if change != nil {
		change(req)
	}
	r, err := h.s.GiveUnsoldDomain(h.ctx, req)
	return r.GetId(), err
}

func (h *harness) refuses(what string, err error, code connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, code, words)
	}
}

// TestUnsold: what the host has at the registrars, and nobody here, is found each night and on demand.
func TestUnsold(t *testing.T) {
	h, b := begin(t)
	r, err := h.s.ListUnsoldDomains(h.ctx, &domainv1.ListUnsoldDomainsRequest{})
	h.ok(err)
	if len(r.GetDomains()) != 0 || r.GetLookedAt() != nil {
		t.Errorf("before anybody looked: %v", r)
	}
	ends := time.Date(2027, 9, 14, 0, 0, 0, 0, time.UTC)
	h.old("ada.com", ends)
	h.old("over.com", h.now.Add(-time.Hour))
	h.old("bulbs.org", ends, func(d *registrartest.Domain) { d.Locked = true })
	h.orders(b, b.wish("tulips.com"))
	h.tend()
	h.ok(h.s.LookAtAll(t.Context()))
	if got := h.unsoldNames(); got != "ada.com bulbs.org" {
		t.Errorf("it finds %s", got)
	}
	r, err = h.s.ListUnsoldDomains(h.ctx, &domainv1.ListUnsoldDomainsRequest{})
	h.ok(err)
	u := r.GetDomains()[0]
	if u.GetRegistrar() != domainv1.RegistrarKind_REGISTRAR_KIND_OPENSRS || !u.GetEndsAt().AsTime().Equal(ends) || len(u.GetPrices()) != 1 || u.GetPrices()[0].GetAmount().GetUnits() != 16_90 || u.GetOwn() || u.GetTrial() || u.GetCustomerId() != "" {
		t.Errorf("ada.com is %v", u)
	}
	if !r.GetLookedAt().AsTime().Equal(h.now) || len(r.GetDomains()[1].GetPrices()) != 0 {
		t.Errorf("the list is %v", r)
	}

	// OpenSRS goes on listing some that ran out as if they were there.
	h.ok(h.s.saveUnsold(t.Context(), uuid.MustParse(u.GetRegistrarId()), map[string]registrar.Domain{
		"ada.com": {State: registrar.StateActive, Ends: ends}, "bulbs.org": {State: registrar.StateActive, Ends: ends}, "late.com": {State: registrar.StateActive, Ends: h.now},
		"moving.com": {State: registrar.StateMoving, Ends: ends},
	}))
	if got := h.unsoldNames(); got != "ada.com bulbs.org" {
		t.Errorf("with one that ran out, it finds %s", got)
	}

	// The host's own stay in the list, at its end.
	_, err = h.s.SaveUnsoldDomain(h.ctx, &domainv1.SaveUnsoldDomainRequest{RegistrarId: u.GetRegistrarId(), Name: "ada.com", Own: true})
	h.ok(err)
	h.old("roses.com", ends)
	h.opensrs.World.Set(func(w *registrartest.World) { w.Leave("bulbs.org") })
	h.lookNow()
	if got := h.unsold(); h.unsoldNames() != "roses.com ada.com" || !got[1].GetOwn() || got[0].GetOwn() {
		t.Errorf("the list is %v", got)
	}
	_, err = h.gives(b, func(r *domainv1.GiveUnsoldDomainRequest) { r.Name = "ada.com" })
	h.refuses("the host's own", err, connect.CodeFailedPrecondition, "marked as your own")

	// In a project of somebody's, it says whose it is likely to be, unless there are two.
	h.exec(`INSERT INTO zones (account_id, name, serial, created_at, updated_at) VALUES ($1, 'roses.com', 1, now(), now())`, b.project)
	if u := h.unsold()[0]; u.GetCustomerId() != b.customer.String() || u.GetCustomerName() != "Annas Tulips" {
		t.Errorf("roses.com is likely %v's", u)
	}
	h.exec(`UPDATE hosting_accounts SET customer_id = NULL`)
	if u := h.unsold()[0]; u.GetCustomerId() != "" || u.GetCustomerName() != "" {
		t.Errorf("in a project of the host's, it is %v's", u)
	}

	// What somebody orders while the list is read is theirs.
	_, err = h.s.SaveUnsoldDomain(h.ctx, &domainv1.SaveUnsoldDomainRequest{RegistrarId: u.GetRegistrarId(), Name: "tulips.com", Own: true})
	h.refuses("a customer's", err, connect.CodeNotFound, "nobody has to give")
	_, err = h.s.SaveUnsoldDomain(h.ctx, &domainv1.SaveUnsoldDomainRequest{RegistrarId: uuid.NewString(), Name: "ada.com", Own: true})
	h.refuses("no account", err, connect.CodeNotFound, "")
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	_, err = h.s.LookForUnsoldDomains(h.ctx, &domainv1.LookForUnsoldDomainsRequest{})
	h.refuses("a registrar who does not answer", err, connect.CodeUnavailable, "OpenSRS does not answer")
	if got := h.unsoldNames(); got != "roses.com ada.com" {
		t.Errorf("without an answer, the list has %s", got)
	}
}

// TestGives: a customer gets a domain that was there, with a contract that is paid until its day, and has
// it like any other.
func TestGives(t *testing.T) {
	h, b := begin(t)
	ends := time.Date(2027, 9, 14, 0, 0, 0, 0, time.UTC)
	h.old("ada.com", ends)
	h.lookNow()
	h.letters, h.staff = nil, nil
	id, err := h.gives(b, func(r *domainv1.GiveUnsoldDomainRequest) {
		r.Agreed = euros(9_00)
	})
	h.ok(err)
	h.tend()
	o := &having{harness: h, buyer: b, ctx: h.ctx, id: uuid.MustParse(id), name: "ada.com"}
	d := h.domain(o.id)
	if d.State != stateActive || !d.Brought || d.ReadyAt == nil || d.ProjectID != nil || !slices.Equal(d.NameServers, []string{"ns1.old.example", "ns2.old.example"}) || d.OrderID != nil || !d.RegisteredAt.Equal(h.now.AddDate(-3, 0, 0)) || !d.Locked || d.Problem != "" || d.LeadSince != nil {
		t.Errorf("the domain is %+v", d)
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE id = $1 AND billed_to = '2027-09-13' AND anchor = 14 AND NOT fresh AND agreed_amount = 900 AND started_by IS NOT NULL`, d.SubscriptionID); n != 1 {
		t.Error("its contract is another one")
	}
	r := o.read()
	if hold := r.GetHolder(); hold.GetLastName() != "Alt" || hold.GetStreet() != "Altweg 1" || hold.GetCountry() != "DE" || hold.GetPhone() == "" {
		t.Errorf("its holder is %v", r.GetHolder())
	}
	if m := r.GetDomain(); m.GetState() != domainv1.OwnDomainState_OWN_DOMAIN_STATE_THERE || m.GetRenewal() != domainv1.DomainRenewal_DOMAIN_RENEWAL_RENEWS {
		t.Errorf("its page has %v", m)
	}
	o.says("ada.com is in your panel now", "registered until 14 September 2027, and paid until then", "/panel/domains/"+b.customer.String()+"/"+id)
	if h.unsoldNames() != "" || h.host.claimed["ada.com"] != b.customer || len(h.host.zones) != 0 || o.inLog("domain.given") != 1 || len(h.staff) != 0 {
		t.Errorf("left are %q, claimed %v, zones %v, the staff read %q", h.unsoldNames(), h.host.claimed, h.host.zones, h.staff)
	}
	// One that a customer got while the list was read is in the table until the next look.
	h.exec(`INSERT INTO unsold_domains (registrar_id, name, ends_at, locked, found_at) SELECT registrar_id, name, ends_at, false, now() FROM domains`)
	h.lookNow()
	if h.unsoldNames() != "" {
		t.Errorf("it is found again: %s", h.unsoldNames())
	}
	// It was theirs before, so it does not go back to its registry.
	h.ok(h.s.LookAtAll(t.Context()))
	if d = h.domain(o.id); d.Noticed != "" {
		t.Errorf("the staff are to look at it: %+v", d)
	}
}

// TestGivesWhereItLeads: with our name servers, it leads to the project that has its DNS.
func TestGivesWhereItLeads(t *testing.T) {
	h, b := begin(t)
	zone := h.id(`INSERT INTO zones (account_id, name, serial, created_at, updated_at) VALUES ($1, 'ada.com', 1, now(), now()) RETURNING id`, b.project)
	h.host.has = &b.project
	ours := func(d *registrartest.Domain) { d.NameServers = []string{"ns2.ada.example", "ns1.ada.example"} }
	h.old("ada.com", h.now.AddDate(0, 5, 0), ours, func(d *registrartest.Domain) { d.Since = time.Time{} })
	h.lookNow()
	id, err := h.gives(b, func(r *domainv1.GiveUnsoldDomainRequest) { r.Tell = false })
	h.ok(err)
	h.tend()
	d := h.domain(uuid.MustParse(id))
	if d.ProjectID == nil || *d.ProjectID != b.project || d.ZoneID == nil || *d.ZoneID != zone || len(d.NameServers) != 0 || d.MadeZone || len(h.letters) != 0 {
		t.Errorf("the domain is %+v, letters %q", d, h.letters)
	}
	if !d.RegisteredAt.Equal(h.now.AddDate(0, 5, 0).AddDate(-1, 0, 0)) {
		t.Errorf("nobody says since when, and it is since %v", d.RegisteredAt)
	}
	// Without DNS here, it keeps the name servers that it has.
	h.host.has = nil
	h.old("roses.com", h.now.AddDate(0, 5, 0), ours)
	h.lookNow()
	id, err = h.gives(b, nil)
	h.ok(err)
	if d := h.domain(uuid.MustParse(id)); d.ProjectID != nil || len(d.NameServers) != 2 {
		t.Errorf("without DNS here, it is %+v", d)
	}
}

// TestDoesNotGive: what stands in the way, and that nothing is left behind then.
func TestDoesNotGive(t *testing.T) {
	h, b := begin(t)
	h.old("ada.com", h.now.AddDate(0, 5, 0))
	h.lookNow()
	com := h.unsold()[0].GetPrices()[0].GetId()
	eu := h.endings()["eu"].GetPrices()[0].GetId()
	back := h.id(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) SELECT product_id, 'EUR', 'once', 5000, 0, true, now() FROM domain_endings WHERE name = 'com' RETURNING id`).String()
	for what, c := range map[string]struct {
		change func(*domainv1.GiveUnsoldDomainRequest)
		code   connect.Code
		words  string
	}{
		"to nobody":              {func(r *domainv1.GiveUnsoldDomainRequest) { r.CustomerId = "" }, connect.CodeInvalidArgument, "choose the customer"},
		"to a customer who left": {func(r *domainv1.GiveUnsoldDomainRequest) { r.CustomerId = uuid.NewString() }, connect.CodeNotFound, "no customer"},
		"a price of another one": {func(r *domainv1.GiveUnsoldDomainRequest) { r.PriceId = eu }, connect.CodeFailedPrecondition, "price"},
		"without a price":        {func(r *domainv1.GiveUnsoldDomainRequest) { r.PriceId = "" }, connect.CodeFailedPrecondition, "price"},
		"for getting it back":    {func(r *domainv1.GiveUnsoldDomainRequest) { r.PriceId = back }, connect.CodeInvalidArgument, "what a year costs"},
		"agreed in another money": {func(r *domainv1.GiveUnsoldDomainRequest) {
			r.Agreed = &salesv1.Money{Units: 1, Currency: "USD"}
		}, connect.CodeInvalidArgument, "the price is in EUR"},
		"another name": {func(r *domainv1.GiveUnsoldDomainRequest) { r.Name = "tulips.com" }, connect.CodeNotFound, "nobody has to give"},
	} {
		_, err := h.gives(b, c.change)
		h.refuses(what, err, c.code, c.words)
	}
	h.host.notTheirs = "ada.com is in the project roses of Rosa. If the domain is theirs, give it to them"
	_, err := h.gives(b, nil)
	h.refuses("in somebody else's project", err, connect.CodeFailedPrecondition, "of Rosa")
	h.host.notTheirs = ""
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, restored_from, updated_at) SELECT id, 14, '', now(), now() FROM sellers`)
	_, err = h.gives(b, nil)
	h.refuses("after a restore", err, connect.CodeFailedPrecondition, "")
	_, err = h.s.LookForUnsoldDomains(h.ctx, &domainv1.LookForUnsoldDomainsRequest{})
	h.refuses("looking after a restore", err, connect.CodeFailedPrecondition, "")
	h.exec(`UPDATE billing_settings SET restored_from = NULL`)
	if _, err := h.s.GiveUnsoldDomain(context.Background(), &domainv1.GiveUnsoldDomainRequest{}); err == nil {
		t.Error("nobody is signed in")
	}
	if n := h.number(`SELECT (SELECT count(*) FROM subscriptions) + (SELECT count(*) FROM domains)`); n != 0 || len(h.letters) != 0 || h.host.claimed["ada.com"] != uuid.Nil {
		t.Errorf("%d things are left, and letters %q", n, h.letters)
	}

	// It went away since the list was read.
	h.opensrs.World.Set(func(w *registrartest.World) { w.Leave("ada.com") })
	_, err = h.gives(b, nil)
	h.refuses("one that is gone", err, connect.CodeNotFound, "not in your account any more")
	h.old("ada.com", h.now.AddDate(0, 5, 0))
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(true) })
	_, err = h.gives(b, nil)
	h.refuses("without an answer", err, connect.CodeUnavailable, "OpenSRS does not answer")
	h.opensrs.World.Set(func(w *registrartest.World) { w.Down(false) })

	then := h.now
	h.now = then.AddDate(0, 5, 0)
	_, err = h.gives(b, nil)
	h.refuses("one that ran out", err, connect.CodeNotFound, "not in your account any more")
	h.now = then

	// An ending that nobody added.
	h.old("ada.org", h.now.AddDate(0, 5, 0))
	h.lookNow()
	_, err = h.gives(b, func(r *domainv1.GiveUnsoldDomainRequest) { r.Name = "ada.org" })
	h.refuses("an ending without a price", err, connect.CodeFailedPrecondition, "the ending .org has no price here")
	// One that is not on sale has a price all the same.
	h.ok(h.sell(false, h.endings()["com"].GetId()))
	id, err := h.gives(b, func(r *domainv1.GiveUnsoldDomainRequest) { r.PriceId = com })
	h.ok(err)
	_, err = h.gives(b, func(r *domainv1.GiveUnsoldDomainRequest) { r.Name, r.PriceId = "ada.com", com })
	h.refuses("a second time", err, connect.CodeNotFound, "with a customer already")
	if d := h.domain(uuid.MustParse(id)); d.Name != "ada.com" {
		t.Errorf("they got %s", d.Name)
	}
}

// TestUnsoldAtOnce: whoever has just connected an account sees what is in it, and does not wait for the night.
func TestUnsoldAtOnce(t *testing.T) {
	h := newHarness(t)
	h.old("ada.com", h.now.AddDate(0, 8, 0))
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() {
		defer close(over)
		h.s.Run(ctx)
	}()
	defer func() { stop(); <-over }()
	h.both()
	for end := time.Now().Add(20 * time.Second); h.unsoldNames() != "ada.com"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("after 20 seconds, it knows of %q: %s", h.unsoldNames(), h.logged.String())
		}
	}
}
