// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The strangers with money (ADR-0069, decision 23): resellers who sell here, each as a firm of their own, beside
// that of the host.

// market is the hotel with three firms: Red is the host's, and Rosa and Pit are resellers. Each has one of
// everything that a firm has, and all of it says its name.
func market(t *testing.T) (h *hotel, reds, rosas, pits things) {
	t.Helper()
	h, _, _, _ = newHotel(t)
	h.exec(`UPDATE installation SET profile = 'commercial_shared'`)
	first := h.one(`UPDATE sellers SET (legal_name, address_lines, city, country, currency) = ROW('Red GmbH', '{Weg 1}', 'Berlin', 'DE', 'EUR') RETURNING id`)
	reds = h.firm("Red", first, h.one(`SELECT id FROM brands WHERE host IS NULL`))
	_, carls, _, danas := h.agencies()
	h.exec(`UPDATE reseller_plans SET own_brand = true, sells = true`)
	sells := func(name string, theirs things) things {
		seller := h.one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ($1, '{Quay 2}', 'Dublin', 'IE', 'EUR', $2, now(), now()) RETURNING id`,
			name+" Ltd", theirs[optionsv1.Names_NAMES_RESELLER])
		brand := h.one(`UPDATE brands SET seller_id = $2 WHERE id = $1 RETURNING id`, theirs[optionsv1.Names_NAMES_BRAND], seller)
		out := h.firm(name, seller, brand)
		for _, n := range []optionsv1.Names{optionsv1.Names_NAMES_RESELLER, optionsv1.Names_NAMES_BRAND, optionsv1.Names_NAMES_PLAN} {
			out[n] = theirs[n]
		}
		return out
	}
	return h, reds, sells("Rosa", carls), sells("Pit", danas)
}

// withMoney reports whether a method is about money, or about a firm that sells.
func (m method) withMoney() bool {
	return (auth.AboutMoney(m.rule.Permission) || auth.NamesSeller(m.desc)) && m.rule.Permission != "" && m.rule.Permission != auth.PermTermsAgree
}

// namesSomething reports whether a request can say what it is about.
func (m method) namesSomething() bool {
	return m.about() || slices.ContainsFunc(m.names, func(n optionsv1.Names) bool { return n >= optionsv1.Names_NAMES_SELLER })
}

// itsSecrets are what a firm's things say, and nobody else reads.
func itsSecrets(name string) (out []string) {
	for _, s := range []string{" product", "-1", " note", " terms", " tax", " payer", " payment", "-A1", " cancels", " withdraws", " reason"} {
		out = append(out, name+s)
	}
	return out
}

// inOrder has what reads go first, and what takes things away last: others need them.
func inOrder(ms []method) []method {
	late := func(m method) int {
		for i, begins := range []string{"List", "Read", "Save", "Create", "Set", "", "Retire", "Stop", "Refuse", "End", "Remove", "Disconnect"} {
			if begins != "" && strings.HasPrefix(m.name(), begins) {
				return i
			}
		}
		return 5
	}
	slices.SortStableFunc(ms, func(a, b method) int { return late(a) - late(b) })
	return ms
}

// ofHosts are services about sales that resellers do not have, and why.
var ofHosts = map[string]string{"innkeeper.oldbilling.v1": "hosts first: whoever has it uploads files of some gigabytes (ADR-0070)"}

const (
	theirSales = "a reseller sells that, or sells to them: what they do is between these two"
	notSelling = "you do not sell to them here"
)

// TestResellerSells: the owner of a reseller does with their firm what the staff do with that of the host, and
// finds nothing of the others. Their other people do not see money.
func TestResellerSells(t *testing.T) {
	h, reds, rosas, pits := market(t)
	let, kept, mixed := 0, 0, 0
	for _, m := range inOrder(contract()) {
		if !m.withMoney() || !m.namesSomething() {
			continue
		}
		open := m.forAll || m.rule.Resellers
		for _, theirs := range []things{reds, pits} {
			for _, way := range m.kinds(theirs) {
				a := h.call("rosa", m, request(t, m, way))
				if !a.refused() || open && a.message != notYours {
					t.Errorf("%s with the things of another firm = %+v", m.name(), a)
				}
			}
		}
		if !open {
			if ofNobody[m.name()] == "" && m.name() != "AddSeller" && m.name() != "GiveBrand" && ofFirst[string(m.desc.ParentFile().Package())] == "" && ofHosts[string(m.desc.ParentFile().Package())] == "" {
				t.Errorf("%s is for the staff alone: say why", m.name())
			}
			continue
		}
		for _, way := range m.kinds(rosas) {
			for n := range way {
				if len(way) < 2 || !slices.Contains(m.names, n) || slices.IndexFunc(m.names, func(o optionsv1.Names) bool { return o != n && way[o] != "" }) < 0 {
					continue
				}
				with := maps.Clone(way)
				for _, of := range []things{reds, pits} {
					if with[n] = of[n]; of[n] == "" {
						continue
					}
					if a := h.call("rosa", m, request(t, m, with)); a.code != "not_found" || a.message != notYours {
						t.Errorf("%s with %v of another firm among her own = %+v", m.name(), n, a)
					}
					mixed++
				}
			}
			for _, who := range []string{"max", "lea"} {
				if a := h.call(who, m, request(t, m, way)); !a.refused() {
					t.Errorf("%s as %s = %+v", m.name(), who, a)
				}
				kept++
			}
			a := h.call("rosa", m, request(t, m, way))
			if a.refused() || a.message == notSelling || a.message == theirSales {
				t.Errorf("%s = %+v, want it let through", m.name(), a)
			}
			for _, secret := range append(itsSecrets("Red"), itsSecrets("Pit")...) {
				if strings.Contains(a.body, secret) || strings.Contains(a.message, secret) {
					t.Errorf("%s tells of %s: %+v", m.name(), secret, a)
				}
			}
			let++
		}
	}
	if let < 110 || kept < 220 || mixed < 60 {
		t.Errorf("%d calls let her in, %d kept the others out, and %d mixed things", let, kept, mixed)
	}
	t.Logf("%d calls let her in, %d kept the others out, and %d mixed things", let, kept, mixed)
}

// TestHostSeesNoSales: the host sees the websites of a reseller's customers, and nothing of what these pay.
func TestHostSeesNoSales(t *testing.T) {
	h, reds, rosas, _ := market(t)
	asked, told := 0, 0
	for _, m := range inOrder(contract()) {
		if m.rule.Permission == "" {
			continue
		}
		reads := auth.AboutMoney(m.rule.Permission) || strings.HasSuffix(m.rule.Permission, ".read")
		if !reads || m.answers {
			continue
		}
		for _, way := range append(m.kinds(rosas), things{}) {
			a := h.call("olive", m, request(t, m, way))
			asked++
			for _, secret := range itsSecrets("Rosa") {
				if strings.Contains(a.body, secret) || strings.Contains(a.message, secret) {
					t.Errorf("%s tells of %s: %+v", m.name(), secret, a)
				}
			}
			if a.message == theirSales {
				told++
			} else if m.withMoney() && len(way) > 0 && m.namesSomething() && a.code == "" && !m.rule.FormerFirms && ofFirst[string(m.desc.ParentFile().Package())] == "" && m.name() != "GiveBrand" {
				t.Errorf("%s with the things of a reseller = %+v", m.name(), a)
			}
		}
	}
	if asked < 400 || told < 100 {
		t.Errorf("only %d calls, and %d were told that this is between others", asked, told)
	}

	// The log says who did something, and that it is about sales, and not what.
	h.as("rosa", "CreateVoucher", map[string]any{"sellerId": rosas[optionsv1.Names_NAMES_SELLER], "voucher": map[string]any{"code": "secret-code", "kind": "VOUCHER_KIND_PERCENT", "percent": 1000, "periods": 1}}, &struct{}{})
	h.as("olive", "CreateVoucher", map[string]any{"voucher": map[string]any{"code": "red-code", "kind": "VOUCHER_KIND_PERCENT", "percent": 1000, "periods": 1}}, &struct{}{})
	var log struct {
		Events []struct {
			Action, ActorName, Reseller string
			Details                     map[string]string
		}
	}
	h.as("olive", "ListEvents", struct{}{}, &log)
	if e := log.Events; len(e) < 2 || e[1].Action != "sales.voucher_created" || e[1].ActorName != "rosa" || e[1].Reseller != "rosas agency" || len(e[1].Details) != 0 || e[0].Reseller != "" || e[0].Details["code"] != "RED-CODE" {
		t.Errorf("the log says %+v", log)
	}

	// Programs of the host hear of its own bills, and not of theirs.
	h.exec(`UPDATE happenings SET n = seq`)
	rows, err := h.st.Queries().ListHappenings(t.Context(), db.ListHappeningsParams{Most: 1000})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.SubjectID.String()] = true
	}
	if seen[rosas[optionsv1.Names_NAMES_INVOICE]] || seen[rosas[optionsv1.Names_NAMES_SUBSCRIPTION]] || !seen[reds[optionsv1.Names_NAMES_INVOICE]] || !seen[reds[optionsv1.Names_NAMES_SUBSCRIPTION]] {
		t.Errorf("programs of the host hear of %+v", rows)
	}
}

// TestFormerCustomer: whoever is somebody else's customer by now still has the bills of the reseller, who sees
// these, and nothing of what comes after. For the host, it is the other way round.
func TestFormerCustomer(t *testing.T) {
	h, reds, rosas, _ := market(t)
	customer := rosas[optionsv1.Names_NAMES_CUSTOMER]
	h.exec(`UPDATE subscriptions SET ended_at = now() WHERE customer_id = $1`, customer)
	h.exec(`UPDATE organizations SET reseller_id = NULL, brand_id = (SELECT id FROM brands WHERE host IS NULL) WHERE id = $1`, customer)
	h.one(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner') RETURNING user_id`, h.person("cora"), customer)
	h.exec(`INSERT INTO invoices (seller_id, customer_id, kind, number, issued_at, issued_on, due_at, due_on, currency, net, tax, gross, language, parties, created_at, updated_at)
		VALUES ($1, $2, 'invoice', 'Red-2', now(), current_date, now(), current_date, 'EUR', 420, 80, 500, 'en', '{}', now(), now())`, reds[optionsv1.Names_NAMES_SELLER], customer)
	bills := func(who string) (out []string) {
		t.Helper()
		var res struct{ Invoices []struct{ ID, Number string } }
		h.as(who, "ListInvoices", map[string]any{"customerId": customer}, &res)
		for _, i := range res.Invoices {
			out = append(out, i.Number)
			if a := h.as(who, "ReadInvoice", map[string]any{"customerId": customer, "invoiceId": i.ID}, nil); a.code != "" {
				t.Errorf("%s reads %s = %+v", who, i.Number, a)
			}
		}
		slices.Sort(out)
		return out
	}
	for who, want := range map[string]string{"rosa": "Rosa-1", "olive": "Red-2", "cora": "Red-2 Rosa-1"} {
		if got := strings.Join(bills(who), " "); got != want {
			t.Errorf("%s sees %s, want %s", who, got, want)
		}
	}
	old := map[string]any{"customerId": customer, "invoiceId": rosas[optionsv1.Names_NAMES_INVOICE]}
	if a := h.as("olive", "ReadInvoice", old, nil); a.code != "not_found" {
		t.Errorf("the host reads her bill = %+v", a)
	}
	// She still looks after what is hers.
	if a := h.as("rosa", "CreditInvoice", old, nil); a.refused() || a.message == notSelling {
		t.Errorf("she credits it = %+v", a)
	}
	if a := h.as("olive", "CreditInvoice", old, nil); a.message != theirSales {
		t.Errorf("the host credits it = %+v", a)
	}
	for _, name := range []string{"ReadBuyer", "ReadWay", "ListGoods"} {
		if a := h.as("rosa", name, map[string]any{"customerId": customer}, nil); a.message != notSelling {
			t.Errorf("%s of somebody who does not buy from her = %+v", name, a)
		}
	}
}

// TestFormerReseller: the books outlive the reseller (ADR-0069, decision 20).
func TestFormerReseller(t *testing.T) {
	h, _, rosas, _ := market(t)
	reseller, seller := rosas[optionsv1.Names_NAMES_RESELLER], rosas[optionsv1.Names_NAMES_SELLER]
	end := func() answer { return h.as("olive", "EndReseller", map[string]any{"id": reseller}, nil) }
	if a := end(); a.code != "failed_precondition" || !strings.Contains(a.message, "still has customers") {
		t.Errorf("end one with customers = %+v", a)
	}
	// Their customers go to the host, and with them all that they have ends.
	var theirs struct{ Customers []struct{ ID string } }
	h.as("rosa", "ListCustomers", map[string]any{"resellerId": reseller}, &theirs)
	ids := make([]string, len(theirs.Customers))
	for i, c := range theirs.Customers {
		ids[i] = c.ID
	}
	var given struct {
		Customers []struct{ ID, Name, Problem string }
	}
	h.as("olive", "GiveCustomers", map[string]any{"customerIds": ids}, &given)
	stayed := 0
	for _, c := range given.Customers {
		if strings.Contains(c.Problem, "contract with their reseller") {
			stayed++
		}
	}
	if stayed != 1 || len(given.Customers) != 2 {
		t.Fatalf("take over somebody with a contract = %+v", given)
	}
	given.Customers = nil
	h.as("olive", "GiveCustomers", map[string]any{"customerIds": ids, "endContracts": true}, &given)
	for _, c := range given.Customers {
		if c.Problem != "" {
			t.Errorf("take %s over: %s", c.Name, c.Problem)
		}
	}
	if a := end(); a.code != "" {
		t.Fatalf("end it = %+v", a)
	}
	var me struct {
		Customers []struct {
			FirmID, Name        string
			Reseller            bool
			ResellerPermissions []string
		}
	}
	h.as("rosa", "GetCurrentUser", struct{}{}, &me)
	if c := me.Customers; len(c) != 1 || c[0].Reseller || c[0].FirmID != seller || len(c[0].ResellerPermissions) != 4 {
		t.Errorf("she is %+v", me)
	}
	var bills struct{ Invoices []struct{ Number string } }
	h.as("rosa", "ListAllInvoices", map[string]any{"sellerId": seller}, &bills)
	if len(bills.Invoices) != 1 || bills.Invoices[0].Number != "Rosa-1" {
		t.Errorf("her bills are %+v", bills)
	}
	if a := h.as("rosa", "ListCustomers", map[string]any{"resellerId": reseller}, nil); !a.refused() {
		t.Errorf("her customers = %+v", a)
	}
	if a := h.as("rosa", "SetShop", map[string]any{"sellerId": seller, "settings": map[string]any{"open": true}}, nil); a.code != "failed_precondition" || !strings.Contains(a.message, "no reseller any more") {
		t.Errorf("open a shop = %+v", a)
	}
	// The host does not get to read them now either.
	if a := h.as("olive", "ListAllInvoices", map[string]any{"sellerId": seller}, nil); a.message != theirSales {
		t.Errorf("the host reads her bills = %+v", a)
	}
	// Nor can the host close them as a customer: the books have to be kept.
	if a := h.as("olive", "RemoveCustomer", map[string]any{"id": reseller}, nil); a.code != "failed_precondition" {
		t.Errorf("remove her = %+v", a)
	}
}

// TestBeginToSell: a reseller says so themselves, once the host lets them, and with a name of their own.
func TestBeginToSell(t *testing.T) {
	h, _, _, _ := newHotel(t)
	h.exec(`UPDATE installation SET profile = 'commercial_shared'`)
	_, carls, _, _ := h.agencies()
	reseller := map[string]any{"resellerId": carls[optionsv1.Names_NAMES_RESELLER]}
	begin := func(who string) answer { return h.as(who, "BeginToSell", reseller, nil) }
	refused := func(who, words string) {
		t.Helper()
		if a := begin(who); a.code == "" || !strings.Contains(a.message, words) {
			t.Errorf("begin as %s = %+v, want %q", who, a, words)
		}
	}
	refused("rosa", "not in what you may have")
	h.exec(`UPDATE reseller_plans SET own_brand = true, sells = true`)
	refused("max", notRole)
	refused("pit", notYours)
	refused("olive", "only the reseller can say so")
	h.exec(`INSERT INTO reseller_stops (reseller_id, kind, at, reason) VALUES ($1, 'staff', now(), 'Wait.')`, reseller["resellerId"])
	refused("rosa", "your host has stopped this for now")
	h.exec(`DELETE FROM reseller_stops`)
	h.exec(`UPDATE brands SET removed_at = now() WHERE reseller_id = $1`, reseller["resellerId"])
	refused("rosa", "a name of your own first")
	h.exec(`UPDATE brands SET removed_at = NULL WHERE reseller_id = $1`, reseller["resellerId"])
	h.exec(`UPDATE organizations SET brand_id = $2 WHERE id = $1`, carls[optionsv1.Names_NAMES_CUSTOMER], carls[optionsv1.Names_NAMES_BRAND])

	var began struct{ SellerID string }
	h.as("rosa", "BeginToSell", reseller, &began)
	again := struct{ SellerID string }{}
	h.as("rosa", "BeginToSell", reseller, &again)
	if began.SellerID == "" || again != began {
		t.Errorf("begin twice: %v, %v", began, again)
	}
	var r struct {
		Reseller struct {
			Firm struct {
				SellerID, Name string
				ShopOpen       bool
			}
		}
	}
	h.as("olive", "ReadReseller", map[string]any{"id": reseller["resellerId"]}, &r)
	if f := r.Reseller.Firm; f.SellerID != began.SellerID || f.Name != "" || f.ShopOpen {
		t.Errorf("the host sees %+v", r)
	}
	// Carl can buy from her now, and from nobody else.
	if a := h.as("carl", "ReadBuyer", map[string]any{"customerId": carls[optionsv1.Names_NAMES_CUSTOMER]}, nil); a.code != "" {
		t.Errorf("Carl reads what his bills say = %+v", a)
	}
	// Her customers' brand is hers, and goes to no other firm.
	if a := h.as("olive", "GiveBrand", map[string]any{"brandId": carls[optionsv1.Names_NAMES_BRAND], "sellerId": h.one(`SELECT seller_id FROM brands WHERE host IS NULL`)}, nil); a.code != "failed_precondition" {
		t.Errorf("another firm for her brand = %+v", a)
	}
	var all struct{ Sellers []struct{ ID string } }
	h.as("olive", "ListSellers", struct{}{}, &all)
	if len(all.Sellers) != 1 || all.Sellers[0].ID == began.SellerID {
		t.Errorf("the firms of the host are %+v", all)
	}
	if b, _ := json.Marshal(all); strings.Contains(string(b), uuid.Nil.String()) {
		t.Errorf("a firm without an ID: %s", b)
	}
}
