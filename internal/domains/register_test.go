// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider/openprovidertest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// madeUpHost makes no DNS, and remembers what was asked for.
type madeUpHost struct {
	// ready says that the name servers answer for the zone, and no why a zone cannot be made.
	ready  bool
	no     string
	noSite string
	gone   bool
	// elsewhere says that somebody else has the DNS of the domain here, without having the domain.
	elsewhere bool
	// leaving says that the DNS is not to be signed any more, and forgot that everybody knows.
	leaving, forgot bool
	// nameless says that the host has no name servers.
	nameless bool

	zones    []string
	dropped  int
	unsigned int
	claimed  map[string]uuid.UUID
	sites    []string

	// servers are the name servers that a domain has that somebody brings, here says that they are the
	// installation's, signed that its DNS has a key, and blind that nobody can say so. brought are the
	// records that went along.
	servers             []string
	here, signed, blind bool
	brought             map[string]string
	// notTheirs is why a customer cannot be given one that is there.
	notTheirs string
	// notHere is why one that somebody has already cannot lead here.
	notHere string
	// has is the project that has the DNS of all domains already.
	has *uuid.UUID
	// tookOver are the records of domains whose sites are here now.
	tookOver []string

	// moves are the domains to which a WordPress was to move. moved says that it is there.
	moves  []string
	moved  bool
	noMove error
}

const madeUpKey = "257 3 13 mdsswUyr3DPW132mOi8V9xESWE8jTo0dxCjjnopKl+GqJxpVXckHAeF+KkxLbxILfDLUT0rAK9iUzy1L53eKGQ=="

func (m *madeUpHost) NameServers(context.Context, *db.Queries, uuid.UUID) ([]string, error) {
	if m.nameless {
		return nil, nil
	}
	return []string{"ns1.ada.example", "ns2.ada.example"}, nil
}

func (m *madeUpHost) OwnNameServers(ctx context.Context, q *db.Queries) ([]string, error) {
	return m.NameServers(ctx, q, uuid.Nil)
}

func (m *madeUpHost) MayRegister(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) error {
	if m.no != "" {
		return connect.NewError(connect.CodeFailedPrecondition, m.no)
	}
	return nil
}

func (m *madeUpHost) MayHave(context.Context, *db.Queries, uuid.UUID, string) error {
	if m.notTheirs != "" {
		return connect.NewError(connect.CodeFailedPrecondition, m.notTheirs)
	}
	return nil
}

func (m *madeUpHost) MayBring(ctx context.Context, customer, project, site uuid.UUID, name string) error {
	if m.notHere != "" {
		return connect.NewError(connect.CodeFailedPrecondition, m.notHere)
	}
	return m.MayRegister(ctx, customer, project, site, name)
}

func (m *madeUpHost) HasZone(context.Context, *db.Queries, uuid.UUID, string) (*uuid.UUID, error) {
	return m.has, nil
}

func (m *madeUpHost) LeadsNow(context.Context, string) ([]string, bool, bool, error) {
	if m.blind {
		return nil, false, false, errors.New("no resolver answers")
	}
	return m.servers, m.here, m.signed, nil
}

func (m *madeUpHost) RecordsToBring(name string, records []*hostingv1.Record) ([]byte, error) {
	return (&hosting.Service{}).RecordsToBring(name, records)
}

func (m *madeUpHost) SiteTakesOver(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, brought []byte) error {
	m.tookOver = append(m.tookOver, string(brought))
	return nil
}

func (m *madeUpHost) RegisteredZone(ctx context.Context, tx pgx.Tx, _ *db.Queries, project uuid.UUID, name string, records []byte, now time.Time) (*uuid.UUID, bool, error) {
	if m.no != "" {
		return nil, false, connect.NewError(connect.CodeFailedPrecondition, m.no)
	}
	if m.elsewhere && m.claimed[name] == uuid.Nil {
		return nil, false, nil
	}
	m.leaving = false
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `UPDATE zones SET signing = 'on' WHERE account_id = $1 AND name = $2 AND removed_at IS NULL RETURNING id`, project, name).Scan(&id); err == nil {
		return &id, false, nil
	}
	m.zones = append(m.zones, name)
	if records != nil {
		m.brought[name] = string(records)
	}
	err := tx.QueryRow(ctx, `INSERT INTO zones (account_id, name, serial, created_at, updated_at, signing) VALUES ($1, $2, 1, $3, $3, 'on') RETURNING id`, project, name, now).Scan(&id)
	return &id, true, err
}

func (m *madeUpHost) ZoneNow(context.Context, *db.Queries, uuid.UUID) (hosting.ZoneNow, error) {
	out := hosting.ZoneNow{Ready: m.ready, Gone: m.gone, Key: madeUpKey, Signed: true}
	if m.leaving {
		out.Key, out.Signed = "", !m.forgot
	}
	return out, nil
}

func (m *madeUpHost) UnsignRegistered(ctx context.Context, tx pgx.Tx, _ *db.Queries, id uuid.UUID, _ time.Time) error {
	m.unsigned++
	_, err := tx.Exec(ctx, `UPDATE zones SET signing = '' WHERE id = $1`, id)
	return err
}

func (m *madeUpHost) LeaveSigning(ctx context.Context, tx pgx.Tx, _ *db.Queries, id uuid.UUID, now time.Time) error {
	m.leaving = true
	_, err := tx.Exec(ctx, `UPDATE zones SET signing = 'leaving', signers_seen_at = $2 WHERE id = $1`, id, now)
	return err
}

func (m *madeUpHost) DropRegisteredZone(context.Context, pgx.Tx, *db.Queries, uuid.UUID, time.Time) error {
	m.dropped++
	return nil
}

func (m *madeUpHost) DomainRegistered(_ context.Context, _ pgx.Tx, _ *db.Queries, customer uuid.UUID, name string, _ time.Time) error {
	m.claimed[name] = customer
	return nil
}

func (m *madeUpHost) AddRegisteredDomain(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, name string, _ time.Time) (string, error) {
	if m.noSite == "" {
		m.sites = append(m.sites, name)
	}
	return m.noSite, nil
}

func (m *madeUpHost) MoveToRegistered(_ context.Context, _ uuid.UUID, name string) (bool, error) {
	m.moves = append(m.moves, name)
	return m.moved, m.noMove
}

// first is the only seller of domains.
func (h *harness) first() uuid.UUID { return h.id(`SELECT seller_id FROM brands WHERE host IS NULL`) }

func (h *harness) id(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	h.ok(h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id))
	return id
}

// buyer is a customer with a project and a site.
type buyer struct{ customer, project, site uuid.UUID }

func (h *harness) buyer() buyer {
	h.t.Helper()
	b := buyer{customer: h.id(`INSERT INTO organizations (name, kind) VALUES ('Annas Tulips', 'customer') RETURNING id`)}
	node := h.id(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts, last_seen_at) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}', now()) RETURNING id`)
	b.project = h.id(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ('tulips', $1, 1, 1, 1, now(), now(), $2) RETURNING id`, node, b.customer)
	b.site = h.id(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'main', 'static', now(), now()) RETURNING id`, b.project)
	return b
}

func anna() *domainv1.Holder {
	return &domainv1.Holder{FirstName: "Anna", LastName: "Müller", Street: "Marktstr. 5a", Postcode: "10115", City: "Berlin", Country: "de", Email: "anna@tulips.example", Phone: "+49 30 1234567"}
}

func (b buyer) wish(name string) Wish {
	return Wish{Name: name, Holder: anna(), Project: b.project.String(), Site: b.site.String()}
}

// wants looks at a wish as the shop does before an order.
func (h *harness) wants(b buyer, w Wish) (Wanted, error) {
	q := h.st.Queries()
	got, err := h.s.Want(h.t.Context(), q, h.first(), false, w.Name, w.Code != "", func() error { return nil })
	if err != nil {
		return got, err
	}
	return h.s.Check(h.t.Context(), q, b.customer, w, got, "en")
}

// orders has a customer order a domain, and returns its ID.
func (h *harness) orders(b buyer, w Wish) uuid.UUID {
	h.t.Helper()
	got, err := h.wants(b, w)
	h.ok(err)
	product := got.Sold.Product.ID
	price := h.id(`SELECT id FROM product_prices WHERE product_id = $1 AND period = 'year' AND ended_at IS NULL`, product)
	sub := h.id(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, $4) RETURNING id`, b.customer, product, price, h.now)
	order := h.id(`INSERT INTO orders (seller_id, number, customer_id, again, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, created_at, looked_at, state, accepted_at, subscription_id)
		VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1, $2, true, $3, $4, '{}', 'en', 'EUR', 1690, '{}', '[]', true, $5, $5, 'accepted', $5, $6) RETURNING id`, w.Name, b.customer, product, price, h.now, sub)
	h.ok(h.s.tx(h.t.Context(), func(_ pgx.Tx, q *db.Queries) error {
		if err := h.s.Keep(h.t.Context(), q, order, price, got); err != nil {
			return err
		}
		return h.s.Start(h.t.Context(), q, order, b.customer, sub, false, h.now)
	}))
	return h.id(`SELECT id FROM domains WHERE order_id = $1`, order)
}

func (h *harness) domain(id uuid.UUID) db.Domain {
	h.t.Helper()
	d, err := h.st.Queries().GetDomain(h.t.Context(), id)
	h.ok(err)
	return d
}

// tend goes on with the domains until nothing is due any more.
func (h *harness) tend() {
	h.t.Helper()
	for range 10 {
		h.ok(h.s.Tend(h.t.Context()))
		if ids, err := h.st.Queries().DomainsToTend(h.t.Context(), h.now); err != nil || len(ids) == 0 {
			h.ok(err)
			return
		}
	}
	h.t.Error("a domain is due again and again")
}

func (h *harness) step(id uuid.UUID) *Ordered {
	h.t.Helper()
	o, err := h.s.Ordered(h.t.Context(), h.st.Queries(), *h.domain(id).OrderID)
	h.ok(err)
	return o
}

func (h *harness) isFault(what string, err error, kind Fault, field string) {
	h.t.Helper()
	var f *OrderError
	if !errors.As(err, &f) || f.Kind != kind || f.Field != field {
		h.t.Errorf("%s: %v, and not fault %d of %q", what, err, kind, field)
	}
}

// begin has both registrars, some endings on sale, and somebody who wants a domain.
func begin(t *testing.T) (*harness, buyer) {
	h := newHarness(t)
	h.both()
	h.sells("com", "de", "eu", "us")
	return h, h.buyer()
}

// at is the world of the registrar who has an ending: .de is with Openprovider, the others are
// cheaper at OpenSRS.
func (h *harness) at(name string) *registrartest.World {
	if strings.HasSuffix(name, ".de") {
		return h.openprovider.World
	}
	return h.opensrs.World
}

// TestRegisters: the DNS comes first, then the registry, then the site, the key and the lock.
// With both registrars, whoever ordered has one email, and nothing is left to do.
func TestRegisters(t *testing.T) {
	for _, name := range []string{"tulips.de", "tulips.com"} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			h.host.ready, h.opensrs.Strict = false, true // it lists the kinds of keys that it takes, and ours is not among them
			id := h.orders(b, b.wish(name))
			if o := h.step(id); o.Step != StepDNS || o.Name != name {
				t.Errorf("at first: %+v", o)
			}
			h.tend()
			if len(h.host.zones) != 1 || h.at(name).Asked("register") != 0 {
				t.Errorf("the zones are %v", h.host.zones)
			}
			if _, there := h.at(name).Copy(name); there {
				t.Fatal("it is registered before its DNS is there")
			}
			h.host.ready = true
			h.pass(zoneLook)
			h.tend()
			got, there := h.at(name).Copy(name)
			if !there || !got.Locked || got.Itself || !slices.Equal(got.NameServers, []string{"ns1.ada.example", "ns2.ada.example"}) || got.Holder.LastName != "Müller" || got.Holder.Country != "DE" {
				t.Errorf("the registry has %+v", got)
			}
			d := h.domain(id)
			// Openprovider wants to hear of a renewal some days before the registry does, and nobody has
			// to confirm anything for .de.
			ends, proof := "2 January 2028", ""
			if name == "tulips.com" {
				ends, proof = "4 January 2028", "anna@tulips.example"
			}
			if d.State != stateActive || d.ReadyAt == nil || d.EndsAt == nil || d.EndsAt.Format("2 January 2006") != ends || !d.Locked || d.NextAt != nil || d.Problem != "" || !d.MadeZone {
				t.Errorf("Innkeeper has %+v", d)
			}
			if h.host.claimed[name] != b.customer || !slices.Equal(h.host.sites, []string{name}) {
				t.Errorf("claimed: %v, sites: %v", h.host.claimed, h.host.sites)
			}
			want, unsigned := keyThere, 0
			if name == "tulips.com" {
				want, unsigned = keyRefused, 1
			}
			if d.KeyState != want || h.host.unsigned != unsigned || (len(got.Keys) == 1) != (want == keyThere) {
				t.Errorf("the key is %q, taken back %d times, and at the registry are %v", d.KeyState, h.host.unsigned, got.Keys)
			}
			if o := h.step(id); o.Step != StepReady || o.Late || o.ProofOpen != (proof != "") {
				t.Errorf("at the end: %+v", o)
			}
			if len(h.letters) != 1 || !strings.Contains(h.letters[0], name+" is yours") || !strings.Contains(h.letters[0], ends) || strings.Contains(h.letters[0], "confirm your address there by 19 January 2027") != (proof != "") ||
				!strings.Contains(h.letters[0], "/panel/projects/"+b.project.String()+"/domains") {
				t.Errorf("the letters are %q", h.letters)
			}
			if len(h.staff) != 0 || h.number(`SELECT count(*) FROM audit_events WHERE action = 'domain.registered'`) != 1 {
				t.Errorf("the staff heard %q", h.staff)
			}
			h.isFault("the same again", errOf(h.wants(b, b.wish(name))), Taken, "")
		})
	}
}

func errOf[T any](_ T, err error) error { return err }

// TestZoneNotReady: the registry is asked after a while although a name server does not answer.
func TestZoneNotReady(t *testing.T) {
	h, b := begin(t)
	h.host.ready = false
	id := h.orders(b, b.wish("tulips.de"))
	h.tend()
	h.pass(zoneFor)
	h.tend()
	d := h.domain(id)
	if d.State != stateActive || d.ReadyAt == nil || d.KeyState != keyDue || d.NextAt == nil {
		t.Errorf("after two minutes: %+v", d)
	}
	if got, _ := h.openprovider.World.Copy("tulips.de"); len(got.Keys) != 0 {
		t.Error("the registry has a key that no name server has")
	} else if !got.Locked || !d.Locked {
		t.Error("it is not locked while its key waits")
	}
	h.host.ready = true
	h.pass(askSoon)
	h.tend()
	if d = h.domain(id); d.KeyState != keyThere || d.NextAt != nil || len(h.letters) != 1 {
		t.Errorf("with the DNS: %+v, letters %q", d, h.letters)
	}
}

// TestLostAnswer: the registrar registers it, and the answer is lost. It is not paid for twice.
func TestLostAnswer(t *testing.T) {
	for _, name := range []string{"tulips.de", "tulips.com"} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			id := h.orders(b, b.wish(name))
			w := h.at(name)
			before := w.Balance()
			// A holder, or a look, comes first: the answers are lost until the domain is there.
			for range 20 {
				w.Set(func(w *registrartest.World) { w.Lose(1) })
				h.ok(h.s.Tend(t.Context()))
				h.pass(askSoon)
				if _, there := w.Copy(name); there {
					break
				}
			}
			w.Set(func(w *registrartest.World) { w.Lose(0) })
			h.pass(askSoon)
			h.tend()
			d := h.domain(id)
			paid := before - w.Balance()
			if d.State != stateActive || d.ReadyAt == nil || paid > 9_77 || paid < 4_10 || len(h.undone) != 0 {
				t.Errorf("it is %+v, and cost %d", d, paid)
			}
		})
	}
}

// TestLeadsHere: without name servers, no domain can lead to a project here. The staff see that where
// they sell the endings.
func TestLeadsHere(t *testing.T) {
	h, _ := begin(t)
	for _, nameless := range []bool{false, true} {
		h.host.nameless = nameless
		r, err := h.s.ListTlds(h.ctx, &domainv1.ListTldsRequest{})
		h.ok(err)
		here, err := h.s.LeadsHere(h.ctx, h.st.Queries())
		h.ok(err)
		if r.GetNameServers() == nameless || here == nameless {
			t.Errorf("without name servers: %v, and it says %v and %v", nameless, r.GetNameServers(), here)
		}
	}
}

// TestRestoredDomains: a backup was put back, so what it says may be old. Nothing is registered, and
// nobody of the staff goes on with a domain, before somebody has said that the books are right.
func TestRestoredDomains(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, restored_from, updated_at) SELECT id, 14, '', now(), now() FROM sellers`)
	h.ok(h.s.Tend(t.Context()))
	if d := h.domain(id); d.State != stateOrdered || d.ZoneID != nil || d.AskedAt != nil {
		t.Errorf("after a restore, it is %+v", d)
	}
	if _, err := h.s.RetrySoldDomain(h.ctx, &domainv1.RetrySoldDomainRequest{Id: id.String()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("the staff go on with it: %v", err)
	}
	h.exec(`UPDATE billing_settings SET restored_from = NULL`)
	h.tend()
	if d := h.domain(id); d.State != stateActive {
		t.Errorf("once somebody said yes, it is %+v", d)
	}
}

// TestPerhapsOurs: the registry says that somebody has it, right after an answer was lost. Nobody
// loses their order over that before it is certain that it was not Innkeeper itself.
func TestPerhapsOurs(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	w := h.at("tulips.de")
	w.Set(func(w *registrartest.World) { w.Lose(1) })
	h.ok(h.s.Tend(t.Context()))
	if d := h.domain(id); d.AskedAt == nil || d.State != stateAsked {
		t.Fatalf("after a lost answer it is %+v", d)
	}
	w.Set(func(w *registrartest.World) { w.Lose(0); w.Put("tulips.de", registrartest.Elsewhere{}) })
	h.pass(askSoon)
	h.ok(h.s.Tend(t.Context()))
	if d := h.domain(id); d.State != stateAsked || d.NextAt == nil || len(h.undone) != 0 {
		t.Errorf("a minute later it is %+v, undone: %v", d, h.undone)
	}
	h.pass(unsureFor)
	h.ok(h.s.Tend(t.Context()))
	if d := h.domain(id); d.State != stateLost || len(h.undone) != 1 {
		t.Errorf("once it is certain, it is %+v, undone: %v", d, h.undone)
	}
}

// TestTaken: somebody else was faster. The contract is taken back, the money goes back, and the
// customer hears of it.
func TestTaken(t *testing.T) {
	for name, set := range map[string]func(w *registrartest.World){
		"tulips.de":  func(w *registrartest.World) { w.Put("tulips.de", registrartest.Elsewhere{}) },
		"tulips.com": func(w *registrartest.World) { w.Put("tulips.com", registrartest.Elsewhere{}) },
		"roses.de":   func(w *registrartest.World) { w.Premium("roses.de") },
	} {
		t.Run(name, func(t *testing.T) {
			h, b := begin(t)
			id := h.orders(b, b.wish(name))
			h.at(name).Set(set)
			h.tend()
			d := h.domain(id)
			if d.State != stateLost || d.EndedAt == nil || d.NextAt != nil || h.host.dropped != 1 {
				t.Errorf("it is %+v, and the DNS was taken away %d times", d, h.host.dropped)
			}
			if h.undone[d.SubscriptionID] != "The domain "+name+" could not be registered." || !slices.Equal(h.sent, []uuid.UUID{d.SubscriptionID}) {
				t.Errorf("undone: %v, sent: %v", h.undone, h.sent)
			}
			if len(h.letters) != 1 || !strings.Contains(h.letters[0], name+" could not be registered") || !strings.Contains(h.letters[0], "What you paid for it goes back") {
				t.Errorf("the letters are %q", h.letters)
			}
			if o := h.step(id); o.Step != StepLost {
				t.Errorf("the page says %+v", o)
			}
			if h.number(`SELECT count(*) FROM audit_events WHERE action = 'domain.lost'`) != 1 {
				t.Error("the audit log does not have it")
			}
		})
	}
}

// TestNoMoney: without money at the registrar the domain waits, the staff hear of it once, and it
// goes on by itself.
func TestNoMoney(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.openprovider.World.Set(func(w *registrartest.World) { w.SetBalance(1) })
	h.tend()
	d := h.domain(id)
	if d.State != stateOrdered || !d.Stuck || !strings.Contains(d.Problem, "not enough money in your account at Openprovider") || d.NextAt == nil {
		t.Errorf("it is %+v", d)
	}
	h.pass(askLater)
	h.tend()
	if len(h.staff) != 1 || !strings.Contains(h.staff[0], "A customer waits for the domain tulips.de") || !strings.Contains(h.staff[0], "/console/sales/domains") ||
		!strings.Contains(h.staff[0], "was ordered on 4 January 2027 at 10:00 UTC, and is not registered yet. This keeps it: there is not enough money in your account at Openprovider. Put some in.\n") {
		t.Errorf("the staff heard %q", h.staff)
	}
	if o := h.step(id); o.Step != StepRegistry || !o.Late {
		t.Errorf("the page says %+v", o)
	}
	h.openprovider.World.Set(func(w *registrartest.World) { w.SetBalance(100_00) })
	_, err := h.s.RetrySoldDomain(h.ctx, &domainv1.RetrySoldDomainRequest{Id: id.String()})
	h.ok(err)
	h.tend()
	if d = h.domain(id); d.State != stateActive || d.Problem != "" || d.Stuck {
		t.Errorf("with money: %+v", d)
	}
	if _, err := h.s.RetrySoldDomain(h.ctx, &domainv1.RetrySoldDomainRequest{Id: id.String()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("once it is there: %v", err)
	}
	if _, err := h.s.GiveUpSoldDomain(h.ctx, &domainv1.GiveUpSoldDomainRequest{Id: id.String()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("give up what is there: %v", err)
	}
}

// TestGiveUp: the staff give an order up that does not go on, unless the domain is there after all.
func TestGiveUp(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.openprovider.World.Set(func(w *registrartest.World) { w.SetBalance(1) })
	h.tend()
	give := func() error {
		_, err := h.s.GiveUpSoldDomain(h.ctx, &domainv1.GiveUpSoldDomainRequest{Id: id.String()})
		return err
	}
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(true) })
	if err := give(); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("while nobody can say whether it is there: %v", err)
	}
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(false) })
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, restored_from, updated_at) SELECT id, 14, '', now(), now() FROM sellers`)
	if err := give(); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "backup") {
		t.Errorf("after a restore: %v", err)
	}
	h.exec(`UPDATE billing_settings SET restored_from = NULL`)
	h.ok(give())
	d := h.domain(id)
	if d.State != stateLost || len(h.undone) != 1 || len(h.letters) != 1 || !strings.Contains(h.letters[0], "The registry did not take the order") {
		t.Errorf("given up: %+v, %q", d, h.letters)
	}
	l, err := h.s.ListSoldDomains(h.ctx, &domainv1.ListSoldDomainsRequest{})
	h.ok(err)
	if len(l.GetDomains()) != 1 || l.GetDomains()[0].GetState() != domainv1.SoldDomainState_SOLD_DOMAIN_STATE_LOST || l.GetDomains()[0].GetCustomerName() != "Annas Tulips" || l.GetDomains()[0].GetProjectName() != "tulips" {
		t.Errorf("the list has %v", l.GetDomains())
	}
	h.now = h.now.Add(lostFor)
	if l, err = h.s.ListSoldDomains(h.ctx, &domainv1.ListSoldDomainsRequest{}); err != nil || len(l.GetDomains()) != 0 {
		t.Errorf("after a month, the list has %v, %v", l.GetDomains(), err)
	}
	storetest.Happened(t, h.st, "customer.created project.created site.created subscription.started domain.failed subscription.ended")
}

// TestSlowRegistry: the registry takes an hour. The staff hear of it, and nobody asks twice.
func TestSlowRegistry(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.openprovider.World.Set(func(w *registrartest.World) { w.Slow(true) })
	h.tend()
	if d := h.domain(id); d.State != stateAsked || d.Problem == "" || d.Stuck {
		t.Errorf("on its way: %+v", d)
	}
	for range 8 {
		h.pass(askLater)
		h.tend()
	}
	d := h.domain(id)
	if d.State != stateActive || d.ReadyAt == nil || len(h.staff) != 1 || h.openprovider.World.Balance() != 100_00-4_10 {
		t.Errorf("after an hour: %+v, the staff heard %q, and there are %d left", d, h.staff, h.openprovider.World.Balance())
	}
}

// TestLeadsElsewhere: a domain without a project goes to the name servers that were entered.
func TestLeadsElsewhere(t *testing.T) {
	h, b := begin(t)
	w := Wish{Name: "tulips.de", Holder: anna(), NameServers: []string{" NS1.elsewhere.example. ", "ns2.elsewhere.example", "ns2.elsewhere.example", ""}}
	id := h.orders(b, w)
	if o := h.step(id); o.Step != StepRegistry {
		t.Errorf("at first: %+v", o)
	}
	h.tend()
	got, _ := h.openprovider.World.Copy("tulips.de")
	d := h.domain(id)
	if !slices.Equal(got.NameServers, []string{"ns1.elsewhere.example", "ns2.elsewhere.example"}) || len(got.Keys) != 0 || d.KeyState != keyNone || d.ReadyAt == nil || len(h.host.zones) != 0 || len(h.host.sites) != 0 {
		t.Errorf("the registry has %+v, and Innkeeper %+v", got, d)
	}
	if !strings.Contains(h.letters[0], "ns1.elsewhere.example, ns2.elsewhere.example") {
		t.Errorf("the letter says %q", h.letters[0])
	}
	for what, servers := range map[string][]string{"none": nil, "one": {"ns1.elsewhere.example"}, "many": {"a.x.example", "b.x.example", "c.x.example", "d.x.example", "e.x.example", "f.x.example", "g.x.example"}} {
		h.isFault(what, errOf(h.wants(b, Wish{Name: "roses.de", Holder: anna(), NameServers: servers})), NoTarget, "")
	}
	h.isFault("one below itself", errOf(h.wants(b, Wish{Name: "roses.de", Holder: anna(), NameServers: []string{"ns1.roses.de", "ns2.x.example"}})), WrongServer, "ns1.roses.de")
	h.isFault("no name", errOf(h.wants(b, Wish{Name: "roses.de", Holder: anna(), NameServers: []string{"1 2", "ns2.x.example"}})), WrongServer, "1 2")
}

// TestCannotOrder: what is wrong is said before anybody pays.
func TestCannotOrder(t *testing.T) {
	h, b := begin(t)
	for _, tc := range []struct {
		name  string
		kind  Fault
		field string
		do    func(w *Wish)
	}{
		{"tulips.xyz", NotSold, "", nil},
		{"tulips", NotSold, "", nil},
		{"-tulips.de", NotAName, "", nil},
		{"tu lips.de", NotAName, "", nil},
		{"xn--mller-kva.de", NotAName, "", nil},
		{"shop.tulips.de", NotSold, "", nil},
		{"roses.de", Missing, FieldFirstName, func(w *Wish) { w.Holder.FirstName = "  " }},
		{"roses.de", Missing, FieldPhone, func(w *Wish) { w.Holder.Phone = "" }},
		{"roses.de", Missing, FieldFirstName, func(w *Wish) { w.Holder = nil }},
		{"roses.de", Wrong, FieldCity, func(w *Wish) { w.Holder.City = strings.Repeat("x", 101) }},
		{"roses.de", Wrong, FieldCountry, func(w *Wish) { w.Holder.Country = "Germany" }},
		{"roses.de", Wrong, FieldEmail, func(w *Wish) { w.Holder.Email = "Anna <anna@x.example>" }},
		{"roses.de", Wrong, FieldEmail, func(w *Wish) { w.Holder.Email = "anna@tülips.example" }},
		{"roses.de", WrongPhone, "", func(w *Wish) { w.Holder.Phone = "030 1234567" }},
		{"roses.de", Refused, "", func(w *Wish) { w.Holder.Street = "Marktplatz" }}, // Openprovider wants a number
		{"roses.us", Refused, "", nil},
		{"roses.eu", Refused, "", func(w *Wish) { w.Holder.Country = "US" }},
		{"roses.de", NoTarget, "", func(w *Wish) { w.Project = "x" }},
		{"roses.de", NoTarget, "", func(w *Wish) { w.Site = "x" }},
	} {
		w := b.wish(tc.name)
		if tc.do != nil {
			tc.do(&w)
		}
		h.isFault(tc.name, errOf(h.wants(b, w)), tc.kind, tc.field)
	}
	h.ok(errOf(h.wants(b, func() Wish {
		w := b.wish("roses.us")
		w.Holder.Answers = []*domainv1.DomainAnswer{{Question: domainv1.DomainQuestion_DOMAIN_QUESTION_US_NEXUS, Value: "c12"}, {Question: domainv1.DomainQuestion_DOMAIN_QUESTION_US_PURPOSE, Value: "P1"}, {Value: "x"}}
		return w
	}())))
	h.host.no = "this plan has no room"
	err := errOf(h.wants(b, b.wish("roses.de")))
	h.isFault("no room", err, NoPlace, "")
	h.host.no = ""
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(true) })
	h.isFault("nobody answers", errOf(h.wants(b, b.wish("lilies.de"))), NobodyKnows, "")
	h.openprovider.World.Set(func(w *registrartest.World) { w.Down(false); w.Put("lilies.de", registrartest.Elsewhere{}) })
	h.isFault("taken", errOf(h.wants(b, b.wish("lilies.de"))), Taken, "")
}

// TestUnpaid: whoever has not paid for three domains has to do that first.
func TestUnpaid(t *testing.T) {
	h, b := begin(t)
	for _, name := range []string{"a-one.de", "a-two.de", "a-three.de"} {
		id := h.orders(b, b.wish(name))
		invoice := h.id(`INSERT INTO invoices (id, seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at)
			SELECT o.invoice_id, (SELECT id FROM sellers), $2, 'invoice', 'EUR', 1420, 270, 1690, 'en', now(), now() FROM orders o JOIN domains d ON d.order_id = o.id WHERE d.id = $1 RETURNING id`, id, b.customer)
		h.exec(`WITH e AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1::text, 'issued', $2, now(), now()) RETURNING id)
			INSERT INTO ledger_entries (movement_id, account, currency, amount, customer_id, invoice_id) SELECT id, 'receivable', 'EUR', 1690, $2::uuid, $1::uuid FROM e
			UNION ALL SELECT id, 'income', 'EUR', -1690, $2::uuid, NULL FROM e`, invoice, b.customer)
	}
	h.isFault("a fourth", errOf(h.wants(b, b.wish("a-four.de"))), PayFirst, "")
	h.exec(`WITH one AS (SELECT invoice_id, customer_id FROM ledger_entries WHERE account = 'receivable' LIMIT 1), m AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) SELECT seller_of_customer(customer_id), 'paid', 'received', customer_id, now(), now() FROM one RETURNING id)
		INSERT INTO ledger_entries (movement_id, account, currency, amount, customer_id, invoice_id) SELECT m.id, a.account, 'EUR', a.amount, one.customer_id, CASE WHEN a.account = 'receivable' THEN one.invoice_id END FROM m, one, (VALUES ('receivable', -1690), ('bank', 1690)) AS a (account, amount)`)
	h.ok(errOf(h.wants(b, b.wish("a-four.de"))))
}

// TestTwoWantIt: of two customers here who order the same name, one is told at once.
func TestTwoWantIt(t *testing.T) {
	h, b := begin(t)
	got, err := h.wants(b, b.wish("tulips.de"))
	h.ok(err)
	h.orders(b, b.wish("tulips.de"))
	price := h.id(`SELECT id FROM product_prices WHERE product_id = $1 AND period = 'year'`, got.Sold.Product.ID)
	err = h.s.tx(t.Context(), func(_ pgx.Tx, q *db.Queries) error {
		order := h.id(`INSERT INTO orders (seller_id, number, customer_id, again, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, created_at, looked_at)
			VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'second', $1, true, $2, $3, '{}', 'en', 'EUR', 1690, '{}', '[]', true, now(), now()) RETURNING id`, b.customer, got.Sold.Product.ID, price)
		sub := h.id(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, b.customer, got.Sold.Product.ID, price)
		if err := h.s.Keep(t.Context(), q, order, price, got); err != nil {
			return err
		}
		return h.s.Start(t.Context(), q, order, b.customer, sub, false, h.now)
	})
	h.isFault("the second", err, Taken, "")
}

// TestNoZone: the DNS cannot be made any more. The staff have to see to it, and nothing is
// registered meanwhile.
func TestNoZone(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.host.no = "this project does not exist"
	h.tend()
	if d := h.domain(id); d.State != stateOrdered || !d.Stuck || d.Problem != "this project does not exist" || d.AskedAt != nil {
		t.Errorf("it is %+v", d)
	}
	// The customer ended it meanwhile: there is nothing to register.
	h.exec(`UPDATE subscriptions SET ended_at = now()`)
	h.pass(askLater)
	h.tend()
	if d := h.domain(id); d.State != stateLost || len(h.undone) != 0 || len(h.letters) != 0 {
		t.Errorf("after the end: %+v, %v", d, h.undone)
	}
}

// TestSiteWithoutIt: the site cannot have the domain. It is registered all the same, and the email
// says so.
func TestSiteWithoutIt(t *testing.T) {
	h, b := begin(t)
	h.host.noSite = "this plan has no room for another domain"
	id := h.orders(b, b.wish("tulips.de"))
	h.tend()
	if o := h.step(id); o.Step != StepReady || o.LeftOut != h.host.noSite || !strings.Contains(h.letters[0], h.host.noSite) {
		t.Errorf("%+v, %q", o, h.letters)
	}
}

// TestZoneOfOthers: somebody else has the DNS of the name here, without the domain. It is registered
// all the same, and then the DNS is made anew.
func TestZoneOfOthers(t *testing.T) {
	h, b := begin(t)
	h.host.elsewhere = true
	id := h.orders(b, b.wish("tulips.de"))
	h.tend()
	d := h.domain(id)
	got, _ := h.openprovider.World.Copy("tulips.de")
	if d.State != stateActive || d.ZoneID == nil || d.KeyState != keyThere || len(got.Keys) != 1 || !slices.Equal(h.host.zones, []string{"tulips.de"}) || len(got.NameServers) != 2 {
		t.Errorf("%+v, %+v, %v", d, got, h.host.zones)
	}
}

// TestDisconnected: with the account gone, the domain waits for it to come back.
func TestDisconnected(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.exec(`UPDATE registrars SET disconnected_at = now(), secret_sealed = NULL WHERE kind = 'openprovider'`)
	h.tend()
	if d := h.domain(id); !d.Stuck || !strings.Contains(d.Problem, "is not connected any more") {
		t.Errorf("it is %+v", d)
	}
	_, err := h.connect(domainv1.RegistrarKind_REGISTRAR_KIND_OPENPROVIDER, openprovidertest.Username, openprovidertest.Password, false)
	h.ok(err)
	h.pass(askRarely)
	h.tend()
	if d := h.domain(id); d.State != stateActive {
		t.Errorf("with the account: %+v", d)
	}
}

// TestWordPressMoves: a WordPress that was made for a domain moves there once it can, and nobody
// waits for that, or hears of it if it never can.
func TestWordPressMoves(t *testing.T) {
	h, b := begin(t)
	id := h.orders(b, b.wish("tulips.de"))
	h.exec(`UPDATE domains SET move_at = $1`, h.now)
	h.host.ready = false
	h.tend()
	if len(h.host.moves) != 0 {
		t.Error("it is to move before the domain is there")
	}
	h.host.ready, h.host.noMove = true, errors.New("no certificate yet")
	h.pass(zoneLook)
	h.tend()
	if d := h.domain(id); d.ReadyAt == nil || d.MoveAt == nil || d.Problem != "" || h.step(id).Step != StepReady {
		t.Fatalf("the domain is %+v", d)
	}
	if len(h.letters) != 1 || !strings.Contains(h.letters[0], "WordPress moves there by itself then.") {
		t.Errorf("the letters are %q", h.letters)
	}
	h.tend() // it is asked for in the next round at the latest
	if !slices.Equal(h.host.moves, []string{"tulips.de"}) {
		t.Fatalf("it is asked for %v", h.host.moves)
	}
	next := func(after time.Duration) {
		t.Helper()
		if d := h.domain(id); d.MoveAt == nil || !d.MoveAt.Equal(h.now.Add(after)) {
			t.Errorf("it looks again at %v, now is %v", d.MoveAt, h.now)
		}
	}
	next(moveLook)
	h.pass(moveSoon)
	h.tend()
	next(moveLater)
	calls := h.at("tulips.de").Asked("look")
	h.host.noMove = nil
	h.pass(moveLater)
	h.tend()
	next(moveLater) // it was begun, and whether it came of it shows later
	h.host.moved = true
	h.pass(moveLater)
	h.tend()
	if d := h.domain(id); d.MoveAt != nil || len(h.host.moves) != 4 {
		t.Errorf("it is there, and is looked at again at %v, after %v", d.MoveAt, h.host.moves)
	}
	if n := h.at("tulips.de").Asked("look"); n != calls || len(h.staff) != 0 {
		t.Errorf("the registrar was asked %d times for it, and the staff heard %q", n-calls, h.staff)
	}
	h.host.moved = false
	h.exec(`UPDATE domains SET move_at = $1`, h.now)
	h.pass(moveFor)
	h.tend()
	if d := h.domain(id); d.MoveAt != nil {
		t.Error("it tries for ever")
	}
	h.exec(`UPDATE domains SET move_at = $1, left_out = 'no room'`, h.now)
	h.tend()
	if d := h.domain(id); d.MoveAt != nil || len(h.host.moves) != 5 {
		t.Errorf("without the domain at the site, it is asked for %v", h.host.moves)
	}
}
