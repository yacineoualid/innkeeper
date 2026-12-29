// SPDX-License-Identifier: AGPL-3.0-only

package corecmd

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Programs of resellers (ADR-0069, decision 21).

// ofReseller reports whether a program of a reseller can call a method.
func (m method) ofReseller() bool {
	if auth.ProgramOf(m.desc) == nil {
		return false
	}
	_, _, also := auth.Needs(m.desc)
	return slices.Contains(also, auth.ForReseller)
}

// TestProgramsOfResellers calls every method with keys of a reseller's programs: with what is theirs, as far as it is
// ticked, with what is somebody else's, and with nothing, which is about theirs.
func TestProgramsOfResellers(t *testing.T) {
	h, _, berts, _ := newHotel(t)
	rosas, carls, pits, danas := h.agencies()
	reseller := map[string]string{"resellerId": rosas[optionsv1.Names_NAMES_RESELLER]}
	h.program("rosa", "rosas-nothing", 0, reseller)
	h.program("rosa", "rosas-sees", auth.See, reseller)
	h.program("rosa", "rosas-changes", auth.Change, reseller)
	h.program("rosa", "rosas-all", auth.All, reseller)
	open, closed, mixed := 0, 0, 0
	for _, m := range inOrder(contract()) {
		if auth.ProgramOf(m.desc) == nil {
			continue // as with all programs: TestPrograms
		}
		if !m.ofReseller() {
			closed++
			if a := h.call("rosas-all", m, request(t, m, carls)); a.code != "permission_denied" || a.message != hostsOnly {
				t.Errorf("%s, for the host, = %+v", m.name(), a)
			}
			continue
		}
		if auth.AboutMoney(m.rule.Permission) {
			continue // she does not sell here: TestProgramsThatSell
		}
		open++
		for _, theirs := range []things{pits, danas, berts, without(rosas, optionsv1.Names_NAMES_RESELLER)} {
			for _, way := range m.kinds(theirs) {
				if a := h.call("rosas-all", m, request(t, m, way)); a.code != "not_found" && a.message != notRole {
					t.Errorf("%s with the things of somebody else = %+v", m.name(), a)
				}
			}
		}
		// What only reads, and is not marked so, needs no more than to see.
		ways := append(m.kinds(carls), things{})
		for _, way := range ways {
			for n := range way {
				if len(way) < 2 || !slices.Contains(m.names, n) || slices.IndexFunc(m.names, func(o optionsv1.Names) bool { return o != n && way[o] != "" }) < 0 {
					continue
				}
				with := maps.Clone(way)
				with[n] = danas[n]
				if a := h.call("rosas-all", m, request(t, m, with)); a.code != "not_found" || a.message != notYours {
					t.Errorf("%s with somebody else's %v among hers = %+v", m.name(), n, a)
				}
				mixed++
			}
			body := request(t, m, way)
			_, level, _ := auth.Needs(m.desc)
			for who, may := range map[string]auth.Level{"rosas-nothing": 0, "rosas-sees": auth.See, "rosas-changes": auth.Change} {
				if a := h.call(who, m, body); level > may && (a.code != "permission_denied" || !strings.HasPrefix(a.message, notTicked)) {
					t.Errorf("%s as %s = %+v", m.name(), who, a)
				}
			}
			a := h.call("rosas-all", m, body)
			if len(way) == 0 && a.message == notRole && !m.rule.Own && !slices.Contains(m.names, optionsv1.Names_NAMES_RESELLER) {
				continue // it would be about everybody
			}
			if (a.refused() || a.code == "permission_denied") && !gone(h, m, carls) {
				t.Errorf("%s with %v = %+v, want it let through", m.name(), way, a)
			}
			for _, secret := range []string{serverName, h.node.String(), bucketName, "pits", "danas", "berts", "annas", "Annas", "Berts"} {
				if strings.Contains(a.body, secret) || strings.Contains(a.message, secret) {
					t.Errorf("%s with %v shows %s: %+v", m.name(), way, secret, a)
				}
			}
		}
	}
	if open < 110 || closed < 13 || mixed < 20 {
		t.Errorf("%d methods for her programs, %d for the host's, %d mixed", open, closed, mixed)
	}
	t.Logf("%d methods for her programs, %d for the host's, %d mixed", open, closed, mixed)
}

// TestProgramsThatSell: the program of a reseller who sells here is about their firm, and says nothing of others.
func TestProgramsThatSell(t *testing.T) {
	h, reds, rosas, pits := market(t)
	h.program("rosa", "rosas-all", auth.All, map[string]string{"resellerId": rosas[optionsv1.Names_NAMES_RESELLER]})
	h.program("olive", "host-all", auth.All, nil)
	open := 0
	for _, m := range inOrder(contract()) {
		if !m.withMoney() || !m.ofReseller() {
			continue
		}
		for _, theirs := range []things{reds, pits} {
			for _, way := range m.kinds(theirs) {
				if a := h.call("rosas-all", m, request(t, m, way)); !a.refused() {
					t.Errorf("%s with the things of another firm = %+v", m.name(), a)
				}
			}
		}
		for _, way := range append(m.kinds(rosas), things{}) {
			a := h.call("rosas-all", m, request(t, m, way))
			if len(way) > 0 && (a.refused() || a.message == theirSales || a.message == notSelling) {
				t.Errorf("%s with %v = %+v, want it let through", m.name(), way, a)
			}
			for _, secret := range append(itsSecrets("Red"), itsSecrets("Pit")...) {
				if strings.Contains(a.body, secret) || strings.Contains(a.message, secret) {
					t.Errorf("%s with %v tells of %s: %+v", m.name(), way, secret, a)
				}
			}
			open++
			if len(way) == 0 {
				continue
			}
			// The host's programs reach none of it.
			if a := h.call("host-all", m, request(t, m, way)); a.code == "" && !m.rule.FormerFirms {
				t.Errorf("%s of a reseller for a program of the host = %+v", m.name(), a)
			}
		}
	}
	if open < 60 {
		t.Errorf("only %d calls", open)
	}
	t.Logf("%d calls", open)
	// Without a word about whose, a list is that of her firm.
	if a := h.path("rosas-all", http.MethodGet, "/bills", ""); !strings.Contains(a.body, "Rosa-1") || strings.Contains(a.body, "Red-1") {
		t.Errorf("all bills are %+v", a)
	}
}

// TestProgramOfAStoppedReseller: it does no more than their people, and nothing once they are no reseller.
func TestProgramOfAStoppedReseller(t *testing.T) {
	h, _, _, _ := newHotel(t)
	rosas, carls, _, _ := h.agencies()
	id := rosas[optionsv1.Names_NAMES_RESELLER]
	h.program("rosa", "runner", auth.All, map[string]string{"resellerId": id})
	rename := func() answer {
		return h.as("runner", "RenameCustomer", map[string]any{"id": carls[optionsv1.Names_NAMES_CUSTOMER], "name": "Cafe Carl"}, nil)
	}
	if a := rename(); a.code != "" {
		t.Fatalf("change something: %+v", a)
	}
	h.exec(`INSERT INTO reseller_stops (reseller_id, kind, at, reason) VALUES ($1, 'staff', now(), 'Wait.')`, id)
	if a := rename(); a.code != "failed_precondition" || !strings.Contains(a.message, "your host has stopped this for now") {
		t.Errorf("while they are stopped: %+v", a)
	}
	if a := h.path("runner", http.MethodGet, "/customers", ""); !strings.Contains(a.body, "Cafe Carl") {
		t.Errorf("their customers are %+v", a)
	}
	if a := h.ask("runner", http.MethodPut, "/elsewhere/services/1", order("carls plan", "", "7", "Carl", "carl@example.com")); !strings.Contains(a.Message, "your host has stopped this for now") {
		t.Errorf("sell something while they are stopped: %+v", a)
	}
	h.exec(`DELETE FROM reseller_stops`)
	h.exec(`UPDATE program_settings SET customers = false`)
	if a := rename(); a.code != "unauthenticated" {
		t.Errorf("with programs turned off: %+v", a)
	}
	h.exec(`UPDATE program_settings SET customers = true`)
	// A key is as good as its owner: with the reseller goes the program, and it does not come back with them.
	h.exec(`UPDATE organizations SET reseller_id = NULL WHERE reseller_id = $1`, id)
	h.as("olive", "EndReseller", map[string]any{"id": id}, &struct{}{})
	h.exec(`INSERT INTO resellers (organization_id, plan_id, since) SELECT $1, id, now() FROM reseller_plans`, id)
	if a := rename(); a.code != "unauthenticated" {
		t.Errorf("the key of somebody who is no reseller any more: %+v", a)
	}
	if n := h.text(`SELECT count(*)::text FROM hooks WHERE reseller_id = $1`, id); n != "0" {
		t.Errorf("%s of their webhooks are left", n)
	}
}

// TestWhoStopsAProgram: a reseller looks after the programs of their customers as the host does, and what the host
// stopped, only the host lets go on.
func TestWhoStopsAProgram(t *testing.T) {
	h, _, _, _ := newHotel(t)
	_, carls, _, _ := h.agencies()
	h.program("carl", "carls", auth.All, map[string]string{"customerId": carls[optionsv1.Names_NAMES_CUSTOMER]})
	var list struct{ Programs []struct{ ID, Name string } }
	h.as("rosa", "ListPrograms", map[string]any{"customerId": carls[optionsv1.Names_NAMES_CUSTOMER]}, &list)
	if len(list.Programs) != 1 || list.Programs[0].Name != "carls" {
		t.Fatalf("Rosa sees %+v", list)
	}
	id := map[string]any{"id": list.Programs[0].ID}
	works := func() bool { return h.path("carls", http.MethodGet, "/projects", "").status == http.StatusOK }
	do := func(who, what string) answer { return h.as(who, what, id, nil) }
	for _, c := range []struct {
		who, does string
		refused   bool
		works     bool
	}{
		{"rosa", "StopProgram", false, false},
		{"carl", "LetProgramGoOn", true, false},
		{"rosa", "LetProgramGoOn", false, true},
		{"rosa", "StopProgram", false, false},
		{"olive", "LetProgramGoOn", false, true},
		{"olive", "StopProgram", false, false},
		{"rosa", "LetProgramGoOn", true, false},
		{"carl", "LetProgramGoOn", true, false},
		{"olive", "LetProgramGoOn", false, true},
		{"carl", "StopProgram", false, false},
		{"carl", "LetProgramGoOn", false, true},
	} {
		if a := do(c.who, c.does); (a.code == "permission_denied") != c.refused || works() != c.works {
			t.Fatalf("%s as %s = %+v, and the program works: %v", c.does, c.who, a, works())
		}
	}
}

// TestSoldByAReseller: a program such as WHMCS that is a reseller's makes projects with their plans for their customers,
// within what the host lets them have, and loses them with the customer.
func TestSoldByAReseller(t *testing.T) {
	h, _, _, _ := newShopfloor(t)
	rosas, carls, _, _ := h.agencies()
	id := rosas[optionsv1.Names_NAMES_RESELLER]
	sells := []map[string]any{{"area": "elsewhere", "level": int(auth.All)}, {"area": "letting_in", "level": int(auth.Change)}}
	var made struct {
		Key     string
		Program struct{ ID string }
	}
	h.as("rosa", "CreateProgram", map[string]any{"name": "Shop", "resellerId": id, "may": sells, "keyLife": map[string]any{"days": 30}}, &made)
	h.keys["shop"] = made.Key
	h.program("pit", "pits shop", auth.All, map[string]string{"resellerId": h.text(`SELECT id::text FROM organizations WHERE name = 'pits agency'`)})

	first := h.ask("shop", http.MethodPut, "/elsewhere/services/1", order("carls plan", "violin.example", "7", "Nora", "nora@violin.example"))
	if first.status != http.StatusOK {
		t.Fatalf("sell something: %+v", first)
	}
	if got := h.text(`SELECT c.name || ' of ' || r.name || ' at ' || b.name || ' with ' || p.name FROM elsewhere_services e JOIN hosting_accounts a ON a.id = e.project_id
		JOIN organizations c ON c.id = a.customer_id JOIN organizations r ON r.id = c.reseller_id JOIN brands b ON b.id = c.brand_id JOIN plans p ON p.id = a.plan_id WHERE e.number = '1'`); got != "Nora of rosas agency at carls hosting with carls plan" {
		t.Errorf("it made %s", got)
	}
	for _, plan := range []string{"berts largest", "danas plan"} {
		if a := h.ask("shop", http.MethodPut, "/elsewhere/services/2", order(plan, "", "8", "Otto", "otto@example.com")); a.status != http.StatusBadRequest || !strings.Contains(a.Message, "These are the plans: carls plan") {
			t.Errorf("a plan of somebody else's: %+v", a)
		}
	}
	// Nobody else's program finds it, or is given it.
	if a := h.ask("pits shop", http.MethodGet, "/elsewhere/services/1", ""); a.status != http.StatusNotFound {
		t.Errorf("another reseller's program finds it: %+v", a)
	}
	// So many, and no more.
	h.exec(`UPDATE reseller_plans SET most_projects = 2`)
	if a := h.ask("shop", http.MethodPut, "/elsewhere/services/2", order("carls plan", "", "8", "Otto", "otto@example.com")); a.status == http.StatusOK || !strings.Contains(a.Message, "at most 2 projects") {
		t.Errorf("more than they may have: %+v", a)
	}
	h.exec(`UPDATE reseller_plans SET most_projects = NULL, most_customers = 2`)
	if a := h.ask("shop", http.MethodPut, "/elsewhere/services/2", order("carls plan", "", "8", "Otto", "otto@example.com")); a.status == http.StatusOK || !strings.Contains(a.Message, "at most 2 customers") {
		t.Errorf("more customers than they may have: %+v", a)
	}

	// What was here before, she gives to it. That of others she cannot.
	project := carls[optionsv1.Names_NAMES_PROJECT]
	var sold struct {
		Sold, Free []struct{ ProjectName, Name string }
	}
	h.as("rosa", "ListSold", map[string]any{"programId": made.Program.ID}, &sold)
	if len(sold.Sold) != 1 || len(sold.Free) != 1 || sold.Free[0].Name != "carls" {
		t.Errorf("it sells, and could have, %+v", sold)
	}
	for _, theirs := range []string{h.text(`SELECT id::text FROM hosting_accounts WHERE name = 'danas'`), h.text(`SELECT id::text FROM hosting_accounts WHERE name = 'berts'`)} {
		if a := h.as("rosa", "GiveProjects", map[string]any{"programId": made.Program.ID, "projectIds": []string{project, theirs}}, nil); a.code != "not_found" {
			t.Errorf("give it somebody else's project: %+v", a)
		}
	}
	var given struct{ Given int }
	// Nor does the host sell what is a reseller's in a program of its own.
	h.as("olive", "GiveProjects", map[string]any{"programId": h.text(`SELECT p.id::text FROM programs p JOIN users u ON u.id = p.id WHERE u.name = 'WHMCS'`), "projectIds": []string{project}}, &given)
	if given.Given != 0 {
		t.Error("a program of the host sells a project of a reseller's customer")
	}
	h.as("rosa", "GiveProjects", map[string]any{"programId": made.Program.ID, "projectIds": []string{project}}, &given)
	if a := h.ask("shop", http.MethodPost, "/elsewhere/services/3/suspend", `{"reason": "Bill 5.", "known": {"userName": "carls", "domain": "carls.example"}}`); given.Given != 1 || a.status != http.StatusNotFound {
		t.Errorf("%d given; without a site of that domain, it is not found: %+v", given.Given, a)
	}

	// The click opens her panel, at her address.
	in := h.ask("shop", http.MethodPost, "/elsewhere/services/1/let-in", `{"client": {"number": "7", "name": "Nora", "email": "nora@violin.example"}}`)
	if !strings.HasPrefix(in.URL, "https://panel.carl.example/enter#token=") {
		t.Fatalf("let her in: %+v", in)
	}

	// The program suspends it. Then the host takes her over: her website goes on, and the program finds nothing more.
	if a := h.ask("shop", http.MethodPost, "/elsewhere/services/1/suspend", `{"reason": "Bill 6."}`); a.status != http.StatusOK {
		t.Fatalf("suspend: %+v", a)
	}
	nora := h.text(`SELECT customer_id::text FROM elsewhere_clients WHERE number = '7'`)
	type gave struct{ Customers []struct{ Problem string } }
	var went gave
	h.as("olive", "GiveCustomers", map[string]any{"customerIds": []string{nora}}, &went)
	if len(went.Customers) != 1 || !strings.Contains(went.Customers[0].Problem, "in a program of their own") {
		t.Errorf("without a word about it: %+v", went)
	}
	went = gave{}
	h.as("olive", "GiveCustomers", map[string]any{"customerIds": []string{nora}, "endContracts": true}, &went)
	if len(went.Customers) != 1 || went.Customers[0].Problem != "" {
		t.Fatalf("take her over: %+v", went)
	}
	if got := h.text(`SELECT count(*)::text FROM suspensions u JOIN hosting_accounts a ON a.id = u.account_id WHERE a.customer_id = $1`, nora); got != "0" {
		t.Errorf("%s reasons keep her website from going on", got)
	}
	if a := h.ask("shop", http.MethodGet, "/elsewhere/services/1", ""); a.status != http.StatusNotFound {
		t.Errorf("the program finds it still: %+v", a)
	}
	// The number is free, and somebody else in her shop gets a customer of their own.
	h.exec(`UPDATE reseller_plans SET most_customers = NULL`)
	if a := h.ask("shop", http.MethodPut, "/elsewhere/services/1", order("carls plan", "", "7", "Nora", "nora@violin.example")); a.status != http.StatusOK || h.text(`SELECT customer_id::text FROM elsewhere_clients WHERE number = '7'`) == nora {
		t.Errorf("sell it anew: %+v", a)
	}
	// Even if it knows a customer who is somebody else's, it makes nothing for them.
	h.exec(`UPDATE hosting_accounts SET plan_id = NULL WHERE customer_id = (SELECT customer_id FROM elsewhere_clients WHERE number = '7')`)
	h.exec(`UPDATE organizations SET reseller_id = NULL, name = 'Another Nora', brand_id = (SELECT id FROM brands WHERE host IS NULL) WHERE id = (SELECT customer_id FROM elsewhere_clients WHERE number = '7')`)
	if a := h.ask("shop", http.MethodPut, "/elsewhere/services/5", order("carls plan", "", "7", "Nora", "nora@violin.example")); a.status != http.StatusBadRequest || !strings.Contains(a.Message, "somebody else looks after this client's customer") {
		t.Errorf("sell something to somebody else's customer: %+v", a)
	}
}

// TestWhatResellersHear: a reseller's program and webhook hear of their customers and their sales, and of nothing
// else; and the host does not hear of what they sell.
func TestWhatResellersHear(t *testing.T) {
	h, reds, rosas, pits := market(t)
	h.program("rosa", "rosas", auth.See, map[string]string{"resellerId": rosas[optionsv1.Names_NAMES_RESELLER]})
	h.program("olive", "hosts", auth.See, nil)
	for name, of := range map[string]any{"hers": rosas[optionsv1.Names_NAMES_RESELLER], "all": nil} {
		h.exec(`INSERT INTO hooks (name, url, secret, reseller_id, created_at) VALUES ($1, 'https://127.0.0.1:1/', 'x', $2, now())`, name, of)
	}
	h.exec(`UPDATE organizations SET name = name || '!' WHERE id = ANY ($1::uuid[])`, []string{reds[optionsv1.Names_NAMES_CUSTOMER], rosas[optionsv1.Names_NAMES_CUSTOMER], pits[optionsv1.Names_NAMES_CUSTOMER]})
	gone := h.one(`INSERT INTO organizations (name, kind, brand_id, reseller_id) SELECT 'Gone', 'customer', brand_id, reseller_id FROM organizations WHERE id = $1 RETURNING id`, rosas[optionsv1.Names_NAMES_CUSTOMER]).String()
	h.exec(`DELETE FROM organizations WHERE id = $1`, gone)
	h.exec(`UPDATE happenings SET n = seq`)
	var numbers []int64
	if err := h.st.Pool().QueryRow(t.Context(), `SELECT array_agg(n) FROM happenings`).Scan(&numbers); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Queries().DeliverHappenings(t.Context(), db.DeliverHappeningsParams{Now: time.Now(), Numbers: numbers}); err != nil {
		t.Fatal(err)
	}
	kinds := func(who string) (out map[string][]string) {
		var res struct {
			Events []struct {
				Type string
				Data struct{ ID, CustomerID string }
			}
		}
		a := h.path(who, http.MethodGet, "/events?most=1000", "")
		if err := json.Unmarshal([]byte(a.body), &res); err != nil {
			t.Fatalf("%s: %v in %+v", who, err, a)
		}
		out = map[string][]string{}
		for _, e := range res.Events {
			out[e.Data.ID] = append(out[e.Data.ID], e.Type)
		}
		return out
	}
	hers, hosts := kinds("rosas"), kinds("hosts")
	for what, c := range map[string]struct {
		id         string
		hers, host bool
	}{
		"her customer":      {rosas[optionsv1.Names_NAMES_CUSTOMER], true, true},
		"her bill":          {rosas[optionsv1.Names_NAMES_INVOICE], true, false},
		"her subscription":  {rosas[optionsv1.Names_NAMES_SUBSCRIPTION], true, false},
		"one who is gone":   {gone, true, true},
		"Pit's customer":    {pits[optionsv1.Names_NAMES_CUSTOMER], false, true},
		"Pit's bill":        {pits[optionsv1.Names_NAMES_INVOICE], false, false},
		"the host's client": {reds[optionsv1.Names_NAMES_CUSTOMER], false, true},
		"the host's bill":   {reds[optionsv1.Names_NAMES_INVOICE], false, true},
	} {
		if len(hers[c.id]) > 0 != c.hers || len(hosts[c.id]) > 0 != c.host {
			t.Errorf("of %s, her program hears %v, and the host's %v", what, hers[c.id], hosts[c.id])
		}
		for hook, want := range map[string]bool{"hers": c.hers, "all": c.host} {
			if n := h.text(`SELECT count(*)::text FROM hook_deliveries d JOIN hooks k ON k.id = d.hook_id JOIN happenings h ON h.id = d.happening_id WHERE k.name = $1 AND h.subject_id = $2`, hook, c.id); (n != "0") != want {
				t.Errorf("of %s, the webhook %s gets %s", what, hook, n)
			}
		}
	}
	if !slices.Contains(hers[gone], "customer.removed") {
		t.Errorf("of one who is gone, she hears %v", hers[gone])
	}
	// Hers has to be on the internet.
	if a := h.as("rosa", "CreateHook", map[string]any{"name": "x", "url": "https://books.example/", "inside": true, "resellerId": rosas[optionsv1.Names_NAMES_RESELLER]}, nil); a.code != "permission_denied" {
		t.Errorf("a webhook in the network of the server: %+v", a)
	}
	var list struct{ Hooks []struct{ Name string } }
	h.as("rosa", "ListHooks", map[string]any{"resellerId": rosas[optionsv1.Names_NAMES_RESELLER]}, &list)
	if len(list.Hooks) != 2 { // that of the hotel, and hers
		t.Errorf("her webhooks are %+v", list)
	}
}
