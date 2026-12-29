// SPDX-License-Identifier: AGPL-3.0-only

package brands_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// agency makes a reseller for whom Rosa works, with a customer of whom Anna is the owner. ownBrand says
// that their plan has a name of their own.
func (h *harness) agency(ownBrand bool) (rosa context.Context, agency, bakery uuid.UUID) {
	h.t.Helper()
	plan := h.one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Large', now(), now()) RETURNING id`)
	much := h.one(`INSERT INTO reseller_plans (name, largest_id, own_brand, created_at, updated_at) VALUES ('Much', $1, $2, now(), now()) RETURNING id`, plan, ownBrand)
	agency = h.customer("Rosas Agency", brands.First)
	h.exec(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now())`, agency, much)
	h.user("Rosa", brands.First)
	h.member(agency, "Rosa")
	bakery = h.customer("Annas Bakery", brands.First)
	h.exec(`UPDATE organizations SET reseller_id = $1 WHERE id = $2`, agency, bakery)
	h.user("Anna", brands.First)
	h.member(bakery, "Anna")
	h.senders = []string{"Rosa", "Olive"}
	return auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: h.users["Rosa"], Email: "rosa@example.com"}), agency, bakery
}

func (h *harness) brandOf(org uuid.UUID) string {
	h.t.Helper()
	return h.text(`SELECT coalesce(nullif(b.name, ''), 'the first') FROM organizations o JOIN brands b ON b.id = o.brand_id WHERE o.id = $1`, org)
}

// TestBrandOfAReseller: a reseller has a name of their own, and all their customers know the panel by it.
func TestBrandOfAReseller(t *testing.T) {
	h := newHarness(t)
	rosa, agency, bakery := h.agency(true)
	other := h.customer("Berts Bikes", brands.First)
	req := func(change func(r *brandv1.CreateBrandRequest)) *brandv1.CreateBrandRequest {
		r := &brandv1.CreateBrandRequest{Name: "Rosa Hosting", Host: "panel.rosa.example", Email: "hello@rosa.example", ResellerId: agency.String()}
		if change != nil {
			change(r)
		}
		return r
	}
	// Its address has to lead here before.
	_, err := h.s.CreateBrand(rosa, req(nil))
	h.code("an address that nobody has entered", err, connect.CodeFailedPrecondition, "nobody has entered an address for it. Enter 203.0.113.5 and 2001:db8::5 where")
	h.leads["panel.rosa.example"] = "198.51.100.7"
	_, err = h.s.CreateBrand(rosa, req(nil))
	h.code("an address that leads elsewhere", err, connect.CodeFailedPrecondition, "it leads to 198.51.100.7")
	h.leads["panel.rosa.example"] = "203.0.113.5"

	// Whoever is not on the staff does not hear in whose way a name stands.
	h.taken = "panel.rosa.example"
	_, err = h.s.CreateBrand(rosa, req(nil))
	h.code("in the way", err, connect.CodeFailedPrecondition, "cannot be the address of a panel here")
	h.taken = ""
	h.now = h.now.Add(72 * time.Hour) // three times are enough for a day
	h.leads["panel.paypal-login.example"] = "203.0.113.5"
	for what, change := range map[string]func(r *brandv1.CreateBrandRequest){
		"PayPal by name":    func(r *brandv1.CreateBrandRequest) { r.Name = "PayPal Security" },
		"PayPal by address": func(r *brandv1.CreateBrandRequest) { r.Host = "panel.paypal-login.example" },
	} {
		_, err = h.s.CreateBrand(rosa, req(change))
		h.code(what, err, connect.CodeInvalidArgument, "looks like PayPal")
	}
	for _, id := range []string{"x", bakery.String(), uuid.NewString()} {
		_, err = h.s.CreateBrand(h.staff, req(func(r *brandv1.CreateBrandRequest) { r.ResellerId = id }))
		h.code("for nobody", err, connect.CodeNotFound, "no reseller")
	}

	_, err = h.s.CreateBrand(h.staff, req(func(r *brandv1.CreateBrandRequest) { r.Email = "" }))
	h.code("without an address to write to", err, connect.CodeInvalidArgument, "enter an email address")

	res, err := h.s.CreateBrand(rosa, req(nil))
	if err != nil {
		t.Fatal(err)
	}
	b := res.GetBrand()
	if b.GetResellerId() != agency.String() || b.GetResellerName() != "Rosas Agency" || b.GetShopOpen() || !b.GetLeadsHere() || b.GetCustomers() != 1 || res.GetNewPasskeys().GetEmailed() != 1 || !slices.Equal(h.sent, []string{"anna@example.com"}) {
		t.Errorf("%v, %v, %q", b, res.GetNewPasskeys(), h.sent)
	}
	// Rosa herself knows the host by its own name, and her customers by hers.
	if h.brandOf(agency) != "the first" || h.brandOf(bakery) != "Rosa Hosting" {
		t.Errorf("the agency: %s, the bakery: %s", h.brandOf(agency), h.brandOf(bakery))
	}
	h.leads["panel2.rosa.example"] = "203.0.113.5"
	_, err = h.s.CreateBrand(h.staff, req(func(r *brandv1.CreateBrandRequest) { r.Name, r.Host = "Second", "panel2.rosa.example" }))
	h.code("a second one", err, connect.CodeAlreadyExists, "has a brand already")

	list := func(ctx context.Context, of string) (out []string) {
		t.Helper()
		res, err := h.s.ListBrands(ctx, &brandv1.ListBrandsRequest{ResellerId: of})
		if err != nil || !slices.Equal(res.GetAddresses(), []string{"203.0.113.5", "2001:db8::5"}) {
			t.Fatalf("%v, %v", res, err)
		}
		for _, b := range res.GetBrands() {
			out = append(out, b.GetName())
		}
		return out
	}
	if got := list(rosa, agency.String()); !slices.Equal(got, []string{"Rosa Hosting"}) {
		t.Errorf("hers: %q", got)
	}
	if got := list(h.staff, ""); !slices.Equal(got, []string{"", "Rosa Hosting"}) {
		t.Errorf("all: %q", got)
	}

	// Nobody else's customer can have it, whoever asks.
	_, err = h.s.GiveCustomer(h.staff, &brandv1.GiveCustomerRequest{CustomerId: other.String(), BrandId: b.GetId()})
	h.code("a customer of the host's", err, connect.CodeFailedPrecondition, "belongs to a reseller")
	if _, err := h.st.Pool().Exec(t.Context(), `UPDATE organizations SET brand_id = $1 WHERE id = $2`, b.GetId(), other); err == nil {
		t.Error("the database lets a customer of the host's have it")
	}
	// The reseller gets another brand of the host's, and their customers keep theirs.
	blue := h.create("Blue", "panel.blue.example")
	if _, err := h.s.GiveCustomer(h.staff, &brandv1.GiveCustomerRequest{CustomerId: agency.String(), BrandId: blue.GetId()}); err != nil {
		t.Fatal(err)
	}
	if h.brandOf(agency) != "Blue" || h.brandOf(bakery) != "Rosa Hosting" {
		t.Errorf("the agency: %s, the bakery: %s", h.brandOf(agency), h.brandOf(bakery))
	}
	_, err = h.s.OpenShop(h.staff, &brandv1.OpenShopRequest{Id: b.GetId(), Open: true})
	h.code("a shop of the host's there", err, connect.CodeFailedPrecondition, "a reseller sells")

	// Another address has to lead here, too, and nobody can have it change all day.
	change := func(host string) error {
		_, err := h.s.ChangeBrand(rosa, &brandv1.ChangeBrandRequest{Id: b.GetId(), Name: "Rosas Hosting", Host: host, Email: "hello@rosa.example"})
		return err
	}
	h.code("another address", change("new.rosa.example"), connect.CodeFailedPrecondition, "does not lead here yet")
	if err := change("panel.rosa.example"); err != nil {
		t.Errorf("another name alone: %v", err)
	}
	for range 3 {
		err = change("new.rosa.example")
	}
	h.code("again and again", err, connect.CodeResourceExhausted, "try again tomorrow")

	// Without it, her customers know the host as she does. Whoever has an account there and no role any
	// more comes along.
	h.sent = nil
	idle := h.user("Ida", uuid.MustParse(b.GetId()))
	if _, err := h.s.RemoveBrand(rosa, &brandv1.RemoveBrandRequest{Id: b.GetId()}); err != nil {
		t.Fatal(err)
	}
	if h.brandOf(bakery) != "Blue" || !slices.Equal(h.sent, []string{"anna@example.com"}) || h.text(`SELECT brand_id::text FROM users WHERE id = $1`, idle) != blue.GetId() {
		t.Errorf("the bakery: %s, sent %q", h.brandOf(bakery), h.sent)
	}
}

// TestBrandNotInPlan: the host says who can have one, and gives one itself to whom it wants.
func TestBrandNotInPlan(t *testing.T) {
	h := newHarness(t)
	rosa, agency, bakery := h.agency(false)
	h.leads["panel.rosa.example"] = "203.0.113.5"
	req := &brandv1.CreateBrandRequest{Name: "Rosa Hosting", Host: "panel.rosa.example", Email: "hello@rosa.example", ResellerId: agency.String()}
	_, err := h.s.CreateBrand(rosa, req)
	h.code("Rosa", err, connect.CodeFailedPrecondition, "ask your host for it")
	if h.brandOf(bakery) != "the first" {
		t.Errorf("the bakery: %s", h.brandOf(bakery))
	}
	res, err := h.s.CreateBrand(h.staff, req)
	if err != nil || h.brandOf(bakery) != "Rosa Hosting" {
		t.Fatalf("the staff: %v, the bakery: %s", err, h.brandOf(bakery))
	}
	// What a reseller leaves behind is the host's.
	h.exec(`UPDATE organizations SET reseller_id = NULL, brand_id = $1 WHERE reseller_id = $2`, brands.First, agency)
	h.exec(`DELETE FROM resellers WHERE organization_id = $1`, agency)
	if got := h.text(`SELECT (reseller_id IS NULL)::text FROM brands WHERE id = $1`, res.GetBrand().GetId()); got != "true" {
		t.Errorf("without a reseller: %s", got)
	}
}

// TestSenderOfAReseller: the relay of the installation sends only for the domain of their address, and
// another relay is reached only on the internet.
func TestSenderOfAReseller(t *testing.T) {
	h := newHarness(t)
	rosa, agency, _ := h.agency(true)
	h.leads["panel.rosa.example"] = "203.0.113.5"
	res, err := h.s.CreateBrand(rosa, &brandv1.CreateBrandRequest{Name: "Rosa Hosting", Host: "panel.rosa.example", Email: "hello@rosa.example", ResellerId: agency.String()})
	if err != nil {
		t.Fatal(err)
	}
	id := res.GetBrand().GetId()
	set := func(ctx context.Context, s *brandv1.Sender) error {
		_, err := h.s.SetSender(ctx, &brandv1.SetSenderRequest{Id: id, Sender: s})
		return err
	}
	for address, fine := range map[string]bool{"hello@rosa.example": true, "hello@panel.rosa.example": true, "hello@bert.example": false, "hello@a.rosa.example": false, "hello@xrosa.example": false} {
		for _, who := range []context.Context{rosa, h.staff} {
			err := set(who, &brandv1.Sender{Address: address})
			if fine && err != nil {
				t.Errorf("%s: %v", address, err)
			} else if !fine {
				h.code(address, err, connect.CodeInvalidArgument, "the address has to be of the domain of panel.rosa.example")
			}
		}
	}
	h.code("a port of something else", set(rosa, &brandv1.Sender{Address: "a@bert.example", Host: "relay.example.org", Port: 6379}), connect.CodeInvalidArgument, "enter a port of a relay")
	for host, words := range map[string]string{"127.0.0.1": "", "localhost": ""} {
		if err := set(rosa, &brandv1.Sender{Address: "a@bert.example", Host: host, Port: 587}); err != nil {
			continue // such a name is no relay for anybody
		}
		r := h.relayOf(id)
		err := r.Send(t.Context(), mailer.Email{To: "x@example.org"})
		if err == nil || !strings.Contains(err.Error(), "is not on the internet") {
			t.Errorf("%s%s: %v", host, words, err)
		}
	}
	if err := set(rosa, &brandv1.Sender{Address: "a@bert.example", Host: "relay.example.org"}); err != nil {
		t.Fatal(err)
	}
	if r := h.relayOf(id); r.Control == nil || r.Control(t.Context(), "tcp", "10.0.0.6:587", nil) == nil || r.Control(t.Context(), "tcp", "9.9.9.9:587", nil) != nil {
		t.Error("its relay can be a machine in the host's network")
	}
	// The staff know their network, and have relays there for brands of the host's.
	blue := h.create("Blue", "panel.blue.example")
	if _, err := h.s.SetSender(h.staff, &brandv1.SetSenderRequest{Id: blue.GetId(), Sender: &brandv1.Sender{Address: "a@elsewhere.example", Host: "relay.example.org"}}); err != nil {
		t.Fatal(err)
	}
	if h.relayOf(blue.GetId()).Control != nil {
		t.Error("a relay of the host's own is looked at")
	}
}

func (h *harness) relayOf(brand string) mailer.Relay {
	h.t.Helper()
	var r mailer.Relay
	err := h.st.TxPgx(h.t.Context(), func(_ pgx.Tx, q *db.Queries) error {
		var own bool
		var err error
		if r, own, err = brands.Relay(h.t.Context(), q, nil, mailer.Relay{Host: "main.example.com", Port: 587}, uuid.MustParse(brand)); err == nil && !own {
			h.t.Errorf("%s has no sender", brand)
		}
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}
