// SPDX-License-Identifier: AGPL-3.0-only

package brands_test

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t      *testing.T
	st     *store.Store
	s      *brands.Service
	now    time.Time
	staff  context.Context
	relay  bool
	events []string
	// sent are the people who got a link, by email address; full are those who had too many.
	sent []string
	full string
	// leads is where names lead; taken is one that stands in the way.
	leads map[string]string
	taken string
	users map[string]uuid.UUID
	// senders are those for whom links are sent.
	senders []string
}

func (h *harness) Publish(_ context.Context, _ pgx.Tx, e jobs.Event) error {
	h.events = append(h.events, e.Type+" "+e.Subject)
	return nil
}

func (h *harness) MayBePanel(_ context.Context, _ *db.Queries, host string) error {
	if host == h.taken {
		return connect.NewError(connect.CodeFailedPrecondition, "it stands in the way")
	}
	return nil
}

func (*harness) PanelAddresses(context.Context, *db.Queries) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("203.0.113.5"), netip.MustParseAddr("2001:db8::5")}, nil
}

func (h *harness) PanelLeads(_ context.Context, host string, want []netip.Addr) (bool, []string, string, error) {
	to, ok := h.leads[host]
	if !ok {
		return false, nil, "nobody has a record for it", nil
	}
	return to == want[0].String(), []string{to}, "", nil
}

func (h *harness) LookAtNames(_ context.Context, _ *db.Queries, names []string) ([]*hostingv1.NameServer, error) {
	var out []*hostingv1.NameServer
	for _, n := range names {
		out = append(out, &hostingv1.NameServer{Name: n, Addresses: []string{"203.0.113.5"}, LeadsThere: h.leads[n] == "203.0.113.5"})
	}
	return out, nil
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Now().UTC().Truncate(time.Microsecond), relay: true, leads: map[string]string{}, users: map[string]uuid.UUID{}, senders: []string{"Olive"}}
	h.s = brands.New(brands.NewBook(h.st, "https://panel.example.com/", slog.New(slog.DiscardHandler)), brands.Config{
		Now: func() time.Time { return h.now }, Events: h, Domains: h,
		Emails: func(context.Context, *db.Queries) (bool, error) { return h.relay, nil },
		SendBackIn: func(ctx context.Context, _ pgx.Tx, q *db.Queries, user uuid.UUID, by *uuid.UUID, _ *netip.Addr) error {
			u, err := q.GetUser(ctx, user)
			if err != nil {
				return err
			}
			if u.Email == h.full {
				return connect.NewError(connect.CodeResourceExhausted, "three emails in an hour are enough")
			}
			if by == nil || !slices.ContainsFunc(h.senders, func(name string) bool { return *by == h.users[name] }) {
				t.Errorf("sent for %v", by)
			}
			h.sent = append(h.sent, u.Email)
			return nil
		},
	})
	host := h.one(`INSERT INTO organizations (name, kind) VALUES ('Host', 'host') RETURNING id`)
	h.staff = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.user("Olive", brands.First), Role: auth.RoleOwner})
	h.member(host, "Olive")
	return h
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) text(sql string, args ...any) string {
	h.t.Helper()
	var s string
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&s); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
}

// user adds somebody who has shown that their address is theirs, with a passkey and a session.
func (h *harness) user(name string, brand uuid.UUID) uuid.UUID {
	h.t.Helper()
	id := h.one(`INSERT INTO users (email, email_confirmed_at, name, webauthn_handle, brand_id) VALUES ($1, now(), $2, $3, $4) RETURNING id`,
		strings.ToLower(name)+"@example.com", name, []byte(uuid.NewString()), brand)
	h.exec(`INSERT INTO sessions (user_id, token_hash, created_at, last_seen_at, expires_at) VALUES ($1, $2, now(), now(), now() + interval '1 day')`, id, []byte(uuid.NewString()))
	h.users[name] = id
	return id
}

func (h *harness) member(org uuid.UUID, name string) {
	h.t.Helper()
	h.exec(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'owner')`, org, h.users[name])
}

func (h *harness) customer(name string, brand uuid.UUID) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO organizations (name, kind, brand_id) VALUES ($1, 'customer', $2) RETURNING id`, name, brand)
}

func (h *harness) code(what string, err error, want connect.Code, words string) {
	h.t.Helper()
	if connect.CodeOf(err) != want || err == nil || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, want, words)
	}
}

func (h *harness) create(name, host string) *brandv1.Brand {
	h.t.Helper()
	res, err := h.s.CreateBrand(h.staff, &brandv1.CreateBrandRequest{Name: name, Host: host, Email: "hello@example.net"})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetBrand()
}

func (h *harness) last() string {
	h.t.Helper()
	return h.text(`SELECT action || ' ' || details::text FROM audit_events ORDER BY id DESC LIMIT 1`)
}

func TestBrands(t *testing.T) {
	h := newHarness(t)
	list := func() []*brandv1.Brand {
		t.Helper()
		res, err := h.s.ListBrands(h.staff, &brandv1.ListBrandsRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetBrands()
	}
	if all := list(); len(all) != 1 || !all[0].GetFirst() || all[0].GetName() != "" || all[0].GetUrl() != "https://panel.example.com" || all[0].GetHost() != "panel.example.com" ||
		!all[0].GetLeadsHere() || all[0].GetPeople() != 1 || all[0].GetCustomers() != 0 || len(all[0].GetRecords()) != 0 {
		t.Fatalf("%v", all)
	}

	h.leads["panel.blue.example"] = "203.0.113.5"
	blue := h.create(" Blue Hosting ", "Panel.Blue.example.")
	if blue.GetName() != "Blue Hosting" || blue.GetHost() != "panel.blue.example" || blue.GetUrl() != "https://panel.blue.example" || blue.GetFirst() || !blue.GetLeadsHere() || blue.GetLookedAt() == nil ||
		len(blue.GetRecords()) != 2 || blue.GetRecords()[0].GetType() != "A" || blue.GetRecords()[1].GetType() != "AAAA" || blue.GetRecords()[1].GetName() != "panel.blue.example" {
		t.Errorf("%v", blue)
	}
	if got := h.last(); !strings.HasPrefix(got, "brands.created ") || !strings.Contains(got, `"host": "panel.blue.example"`) {
		t.Error(got)
	}
	if want := []string{"brands.changed " + blue.GetId()}; !slices.Equal(h.events, want) {
		t.Errorf("%q", h.events)
	}
	// It is there at once for whoever comes to its address, however they write it.
	for at, want := range map[string]string{"panel.blue.example": blue.GetId(), "PANEL.blue.example.:443": blue.GetId(), "panel.example.com": brands.First.String(), "127.0.0.1:8443": brands.First.String(), "": brands.First.String(), "x.panel.blue.example": brands.First.String()} {
		if got := brands.Here(h.s.At(t.Context(), at)); got.ID.String() != want {
			t.Errorf("at %q: %v", at, got)
		}
	}

	h.taken = "shop.example.org"
	for what, req := range map[string]*brandv1.CreateBrandRequest{
		"60 characters|" + strings.Repeat("x", 61): {Name: strings.Repeat("x", 61), Host: "panel.red.example"},
		"60 characters|none":                       {Name: " ", Host: "panel.red.example"},
		"60 characters|two lines":                  {Name: "Red\nHosting", Host: "panel.red.example"},
		"full host name|an address":                {Name: "Red", Host: "203.0.113.9"},
		"full host name|one label":                 {Name: "Red", Host: "panel"},
		"full host name|a URL":                     {Name: "Red", Host: "https://panel.red.example"},
		"email address|":                           {Name: "Red", Host: "panel.red.example", Email: "hello"},
	} {
		words, _, _ := strings.Cut(what, "|")
		_, err := h.s.CreateBrand(h.staff, req)
		h.code(what, err, connect.CodeInvalidArgument, words)
	}
	_, err := h.s.CreateBrand(h.staff, &brandv1.CreateBrandRequest{Name: "Red", Host: h.taken})
	h.code("in the way", err, connect.CodeFailedPrecondition, "stands in the way")
	_, err = h.s.CreateBrand(h.staff, &brandv1.CreateBrandRequest{Name: "blue hosting", Host: "panel.red.example"})
	h.code("the same name", err, connect.CodeAlreadyExists, "")
	_, err = h.s.CreateBrand(h.staff, &brandv1.CreateBrandRequest{Name: "Red", Host: "panel.blue.example"})
	h.code("the same address", err, connect.CodeAlreadyExists, "")

	// Its name does not lead here, and later it does.
	red := h.create("Red", "panel.red.example")
	if red.GetLeadsHere() || red.GetProblem() != "nobody has a record for it" {
		t.Errorf("%v", red)
	}
	h.leads["panel.red.example"] = "198.51.100.7"
	if res, err := h.s.LookAtBrand(h.staff, &brandv1.LookAtBrandRequest{Id: red.GetId()}); err != nil || res.GetBrand().GetLeadsHere() || res.GetBrand().GetProblem() != "" || !slices.Equal(res.GetBrand().GetFound(), []string{"198.51.100.7"}) {
		t.Errorf("%v, %v", res, err)
	}

	// The first one has its name from the seller, until somebody gives it another.
	h.exec(`INSERT INTO sellers (legal_name, trade_name, address_lines, city, country, currency, created_at, updated_at) VALUES ('Example Ltd', 'Example Hosting', '{A street}', 'Berlin', 'DE', 'EUR', now(), now())`)
	if all := list(); all[0].GetName() != "Example Hosting" || all[0].GetNameEntered() || len(all) != 3 {
		t.Errorf("%v", all[0])
	}
	change := func(id, name, host, email string) (*brandv1.ChangeBrandResponse, error) {
		return h.s.ChangeBrand(h.staff, &brandv1.ChangeBrandRequest{Id: id, Name: name, Host: host, Email: email})
	}
	if res, err := change(brands.First.String(), "Green", "", "us@example.com"); err != nil || res.GetBrand().GetName() != "Green" || !res.GetBrand().GetNameEntered() || res.GetNewPasskeys() != nil {
		t.Errorf("%v, %v", res, err)
	}
	if got := brands.Here(h.s.At(t.Context(), "panel.example.com")); got.Name != "Green" || got.Email != "us@example.com" {
		t.Errorf("%v", got)
	}
	_, err = change(brands.First.String(), "Green", "panel.green.example", "")
	h.code("the address of the first", err, connect.CodeInvalidArgument, "from the installer")
	_, err = h.s.RemoveBrand(h.staff, &brandv1.RemoveBrandRequest{Id: brands.First.String()})
	h.code("removing the first", err, connect.CodeFailedPrecondition, "it stays")
	_, err = change(uuid.NewString(), "X", "panel.x.example", "")
	h.code("changing none", err, connect.CodeNotFound, "")

	// Another name is no matter. With another address, nobody's passkey works any more.
	id := uuid.MustParse(blue.GetId())
	bakery := h.customer("Bakery", id)
	for _, name := range []string{"Tina", "Tom", "Una"} {
		h.user(name, id)
		h.member(bakery, name)
	}
	h.exec(`UPDATE users SET email_confirmed_at = NULL WHERE name = 'Tom'`)
	open := func() string {
		return h.text(`SELECT coalesce(string_agg(u.name, ',' ORDER BY u.name), '') FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.revoked_at IS NULL`)
	}
	if res, err := change(blue.GetId(), "Blue", "panel.blue.example", ""); err != nil || res.GetNewPasskeys() != nil || open() != "Olive,Tina,Tom,Una" {
		t.Errorf("%v, %v, %s", res, err, open())
	}
	n := len(h.events)
	if _, err := change(blue.GetId(), "Blue", "panel.blue.example", ""); err != nil || len(h.events) != n {
		t.Errorf("nothing new: %v, %q", err, h.events[n:])
	}
	h.full = "una@example.com"
	res, err := change(blue.GetId(), "Blue", "my.blue.example", "")
	if err != nil || res.GetNewPasskeys().GetEmailed() != 1 || !slices.Equal(h.sent, []string{"tina@example.com"}) || !slices.Equal(res.GetNewPasskeys().GetNotReached(), []string{"tom@example.com", "una@example.com"}) || open() != "Olive" {
		t.Errorf("%v, %v, sent %q, sessions of %s", res, err, h.sent, open())
	}
	if got := h.last(); !strings.Contains(got, `"host_was": "panel.blue.example"`) {
		t.Error(got)
	}
	if got := brands.Here(h.s.At(t.Context(), "panel.blue.example")); got.ID != brands.First {
		t.Errorf("the old address: %v", got)
	}

	// It goes once nobody is there.
	remove := func(id string) error {
		_, err := h.s.RemoveBrand(h.staff, &brandv1.RemoveBrandRequest{Id: id})
		return err
	}
	h.code("removing one with customers", remove(blue.GetId()), connect.CodeFailedPrecondition, "give them another brand first")
	if err := remove(red.GetId()); err != nil {
		t.Fatal(err)
	}
	h.code("removing it twice", remove(red.GetId()), connect.CodeNotFound, "")
	if all := list(); len(all) != 2 || brands.Here(h.s.At(t.Context(), "panel.red.example")).ID != brands.First {
		t.Errorf("%v", all)
	}
	h.create("Red", "panel.red.example") // both are free again
}

// TestGiveCustomer: a customer goes to another brand, and its people with it, whatever else they are.
func TestGiveCustomer(t *testing.T) {
	h := newHarness(t)
	blue := uuid.MustParse(h.create("Blue", "panel.blue.example").GetId())
	bakery, other := h.customer("Bakery", brands.First), h.customer("Other", brands.First)
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	shop := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ('shop', $1, 1, 1, 1, now(), now(), $2) RETURNING id`, node, bakery)

	// Anna is only with the bakery. Bea is with somebody else, too. Cleo has an account with the other
	// brand already, and so says somebody else that they are Dora. Emil is a guest in a project.
	for _, name := range []string{"Anna", "Bea", "Cleo", "Dora", "Emil"} {
		h.user(name, brands.First)
	}
	for _, name := range []string{"Anna", "Bea", "Cleo", "Dora"} {
		h.member(bakery, name)
	}
	h.member(other, "Bea")
	h.exec(`INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())`, shop, h.users["Emil"])
	first := map[string]uuid.UUID{"Bea": h.users["Bea"], "Cleo": h.users["Cleo"], "Dora": h.users["Dora"]}
	there := h.user("Cleo", blue)
	liar := h.user("Dora", blue)
	h.exec(`UPDATE users SET email_confirmed_at = NULL WHERE id = $1`, liar)

	give := func(to uuid.UUID) (*brandv1.NewPasskeys, error) {
		res, err := h.s.GiveCustomer(h.staff, &brandv1.GiveCustomerRequest{CustomerId: bakery.String(), BrandId: to.String()})
		return res.GetNewPasskeys(), err
	}
	who := func(org uuid.UUID) string {
		return h.text(`SELECT coalesce(string_agg(u.name || CASE WHEN u.brand_id = $2 THEN '' ELSE ' (other)' END, ', ' ORDER BY u.name), '') FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.organization_id = $1`, org, brands.First)
	}
	h.events = nil
	got, err := give(blue)
	if err != nil || got.GetEmailed() != 4 || len(got.GetNotReached()) != 0 {
		t.Fatalf("%v, %v", got, err)
	}
	slices.Sort(h.sent)
	if want := []string{"anna@example.com", "bea@example.com", "dora@example.com", "emil@example.com"}; !slices.Equal(h.sent, want) {
		t.Errorf("sent to %q, want %q", h.sent, want)
	}
	if who(bakery) != "Anna (other), Bea (other), Cleo (other), Dora (other)" || who(other) != "Bea" {
		t.Errorf("the bakery has %s, and the other %s", who(bakery), who(other))
	}
	if id := h.one(`SELECT m.user_id FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.organization_id = $1 AND u.name = 'Cleo'`, bakery); id != there {
		t.Error("Cleo has another account than the one that was there")
	}
	if id := h.one(`SELECT m.user_id FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.organization_id = $1 AND u.name = 'Dora'`, bakery); id == liar || id != first["Dora"] {
		t.Error("somebody who only said that they are Dora has her roles")
	}
	if n := h.text(`SELECT count(*)::text FROM project_members WHERE account_id = $1 AND user_id = $2`, shop, h.users["Emil"]); n != "1" {
		t.Errorf("Emil is a guest %s times", n)
	}
	// Whoever keeps an account keeps being signed in there, and nobody else.
	if s := h.text(`SELECT string_agg(u.name, ',' ORDER BY u.name, u.brand_id) FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.revoked_at IS NULL AND u.brand_id = $1`, brands.First); s != "Bea,Cleo,Olive" {
		t.Errorf("signed in at the first: %s", s)
	}
	if want := []string{"brands.customer " + bakery.String()}; !slices.Equal(h.events, want) {
		t.Errorf("%q", h.events)
	}
	if got := h.last(); !strings.HasPrefix(got, "customers.brand_changed ") || !strings.Contains(got, `"to": "Blue"`) {
		t.Error(got)
	}

	// Again is nothing, and back is the same way: Bea and Cleo have their old accounts there.
	h.sent = nil
	if got, err := give(blue); err != nil || got != nil || len(h.sent) != 0 {
		t.Errorf("again: %v, %v, %q", got, err, h.sent)
	}
	h.relay = false
	got, err = give(brands.First)
	if err != nil || got.GetEmailed() != 0 || len(got.GetNotReached()) != 3 || who(bakery) != "Anna, Bea, Cleo, Dora" {
		t.Errorf("back: %v, %v, %s", got, err, who(bakery))
	}
	for name, id := range first {
		if got := h.one(`SELECT m.user_id FROM memberships m JOIN users u ON u.id = m.user_id WHERE m.organization_id = $1 AND u.name = $2`, bakery, name); got != id {
			t.Errorf("%s has another account than before", name)
		}
	}

	_, err = give(uuid.New())
	h.code("a brand that is none", err, connect.CodeNotFound, "no brand")
	_, err = h.s.GiveCustomer(h.staff, &brandv1.GiveCustomerRequest{CustomerId: uuid.NewString(), BrandId: blue.String()})
	h.code("a customer that is none", err, connect.CodeNotFound, "no customer")
}

// TestWhoseBrand: of nobody, and of what is gone, it is the first.
func TestWhoseBrand(t *testing.T) {
	h := newHarness(t)
	id := uuid.MustParse(h.create("Blue", "panel.blue.example").GetId())
	bakery, tina := h.customer("Bakery", id), h.user("Tina", id)
	q := h.st.Queries()
	for what, want := range map[uuid.UUID]string{bakery: "Blue", uuid.New(): "", uuid.Nil: ""} {
		if b, err := h.s.OfCustomer(t.Context(), q, what); err != nil || b.Name != want || b.IsFirst() != (want == "") {
			t.Errorf("customer %s: %v, %v", what, b, err)
		}
	}
	for what, want := range map[uuid.UUID]string{tina: "https://panel.blue.example", h.users["Olive"]: "https://panel.example.com", uuid.New(): "https://panel.example.com"} {
		if b, err := h.s.OfUser(t.Context(), q, what); err != nil || b.URL != want {
			t.Errorf("user %s: %v, %v", what, b, err)
		}
	}
	if b, err := h.s.Get(t.Context(), q, uuid.New()); err != nil || !b.IsFirst() || b.URL != "https://panel.example.com" {
		t.Errorf("one that is gone: %v, %v", b, err)
	}
	if b := brands.Here(t.Context()); !b.IsFirst() || b.ID != brands.First {
		t.Errorf("where nobody says it: %v", b)
	}
}

// TestNamesOfNameServers: a brand gets names only if they lead to the servers here. Otherwise its
// customers' domains would be gone.
func TestNamesOfNameServers(t *testing.T) {
	h := newHarness(t)
	id := h.create("Blue", "panel.blue.example").GetId()
	h.events = nil
	set := func(names ...string) ([]string, error) {
		r, err := h.s.SetNameServers(h.staff, &brandv1.SetNameServersRequest{Id: id, Names: names})
		return r.GetBrand().GetNameServers(), err
	}
	h.leads["ns1.blue.example"] = "203.0.113.5"
	for _, bad := range [][]string{{"ns1.blue.example"}, {"ns1.blue.example", "ns1.blue.example."}, {"ns1", "ns2"}, {"blue.example", "ns1.blue.example"}, {"ns1.blue.example", "x y.blue.example"}} {
		if _, err := set(bad...); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := set("ns1.blue.example", "ns2.blue.example"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "ns2.blue.example does not lead to 203.0.113.5 yet") {
		t.Errorf("one that leads nowhere: %v", err)
	}
	h.leads["ns2.blue.example"] = "203.0.113.5"
	if got, err := set(" NS1.blue.example ", "ns2.blue.example", ""); err != nil || !slices.Equal(got, []string{"ns1.blue.example", "ns2.blue.example"}) || !slices.Equal(h.events, []string{brands.EventChanged + " " + id}) {
		t.Errorf("%v, %v, %v", got, err, h.events)
	}
	if got, err := set(); err != nil || len(got) != 0 || len(h.events) != 2 {
		t.Errorf("without: %v, %v, %v", got, err, h.events)
	}
	if _, err := h.s.SetNameServers(h.staff, &brandv1.SetNameServersRequest{Id: brands.First.String(), Names: []string{"ns1.blue.example", "ns2.blue.example"}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("of the first: %v", err)
	}
}

// TestPanelWithoutAName: where nobody comes to the panel by a name, the edge does not serve it, and
// would not serve that of a brand either.
func TestPanelWithoutAName(t *testing.T) {
	h := newHarness(t)
	for at, fine := range map[string]bool{"https://192.0.2.1:8443": false, "https://192.0.2.1": false, "https://host1.example.com:8443": false, "https://localhost": false, "https://panel.192-0-2-1.sslip.io": true, "https://panel.example.com/": true} {
		s := brands.New(brands.NewBook(h.st, at, slog.New(slog.DiscardHandler)), brands.Config{Events: h, Domains: h})
		h.exec(`UPDATE brands SET removed_at = now() WHERE host IS NOT NULL`)
		_, err := s.CreateBrand(h.staff, &brandv1.CreateBrandRequest{Name: "Blue", Host: "panel.blue.example"})
		if fine != (err == nil) || err != nil && !strings.Contains(err.Error(), "--domain") {
			t.Errorf("at %s: %v", at, err)
		}
	}
}
