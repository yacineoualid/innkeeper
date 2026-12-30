// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"bytes"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

var today = time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)

// readHost reads the database of a made-up host.
func readHost(t testing.TB, h *whmcstest.Host) (*whmcs.Book, *whmcs.Findings) {
	t.Helper()
	var out bytes.Buffer
	if err := h.Write(&out, whmcstest.MySQLDump); err != nil {
		t.Fatal(err)
	}
	b, err := whmcs.ReadBook(&out)
	if err != nil {
		t.Fatal(err)
	}
	return b, b.Find()
}

// hereAs is an Innkeeper that has a project for each service and each domain at a registrar, and takes the taxes that
// WHMCS takes: 19 percent in Germany, 20 in France, and none elsewhere.
func hereAs(h *whmcstest.Host) Here {
	out := Here{Domains: map[string]uuid.UUID{}, Accounts: map[string]time.Time{}, Endings: map[string]uuid.UUID{"com": id(41), "de": id(42), "net": id(43)}, Lead: 14}
	for _, s := range h.Services {
		out.Projects = append(out.Projects, Project{ID: uuid.New(), Name: s.User, Domains: []string{s.Domain}})
	}
	for _, d := range h.Domains {
		out.Accounts[d.Name] = time.Time{}
	}
	for _, p := range h.Products {
		if p.Module != "" {
			out.Plans = append(out.Plans, Plan{ID: uuid.New(), Name: strings.ToUpper(p.Plan)})
		}
	}
	out.Reselling = []Plan{{ID: uuid.New(), Name: "Resellers"}}
	out.Tax = func(b tax.Buyer) func(bool) tax.Decision {
		return func(bool) tax.Decision {
			rate := map[string]tax.Rate{"DE": 1900, "FR": 2000}[b.At.Country]
			if b.Proven || b.Firm && b.At.Country == "DE" && b.Proven {
				rate = 0
			}
			return tax.Decision{Kind: tax.Own, Country: b.At.Country, Name: "VAT", Rate: rate}
		}
	}
	return out
}

func hostWith(seed int64, clients int, rules whmcstest.Rules) *whmcstest.Host {
	return whmcstest.With(rand.New(rand.NewSource(seed)), "9.0.11", today, clients, rules) //nolint:gosec // made up
}

// TestBothSums has our own code write the bills of a year for what clients have in WHMCS, and compares with WHMCS's rules.
func TestBothSums(t *testing.T) {
	for name, c := range map[string]struct {
		rules whmcstest.Rules
		only  []Reason
	}{
		// We round for the bill, too. So nothing is left but the end of months, and a cent where bills are bundled otherwise.
		"for the bill":        {whmcstest.Rules{Lead: 14, DomainLead: 14, TaxDomains: true, TaxItems: true}, []Reason{ReasonYears, ReasonDays, ReasonCents}},
		"in it, for the bill": {whmcstest.Rules{Lead: 14, DomainLead: 14, Inclusive: true, TaxDomains: true, TaxItems: true}, []Reason{ReasonYears, ReasonDays, ReasonCents}},
		"for the line":        {whmcstest.Rules{Lead: 14, DomainLead: 14, PerLine: true, TaxDomains: true, TaxItems: true, Continuous: true}, []Reason{ReasonYears, ReasonDays, ReasonCents}},
	} {
		h := hostWith(11, 300, c.rules)
		h.Taxes = h.Taxes[:2]
		for i := range h.Products {
			h.Products[i].Taxed = true
		}
		for i := range h.Clients {
			if x := &h.Clients[i]; x.Exempt {
				x.TaxID = "DE123456789" // or it is a consumer to us
			}
		}
		b, f := readHost(t, h)
		f.Known = true // the taxes above are not those of its last year
		for _, i := range b.Invoices {
			for n := range i.Lines {
				i.Lines[n].Taxed = true
			}
		}
		for _, x := range b.Addons {
			x.Taxed = true
		}
		got, err := Look(b, f, hereAs(h), Answers{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Clients) != 300 || got.Open["service"] > 0 || got.Open["client"] > 0 || got.Open["domain"] > 20 {
			t.Errorf("%s: %d clients, to decide: %v", name, len(got.Clients), got.Open)
		}
		agree, cents, money := 0, 0, whmcs.Amount(0)
		for _, x := range got.Clients {
			var by whmcs.Amount
			for why, a := range x.By {
				by += a
				if x.Word != Behind && why != ReasonLeft && why != ReasonAgain && !slices.Contains(c.only, why) {
					t.Errorf("%s: client %d differs by %s, because of %s", name, x.Number, a, why)
				}
				if why == ReasonCents {
					cents++
				}
				if why == ReasonCents && (a > 3000 || a < -3000) {
					t.Errorf("%s: client %d differs by %s, and that is no rounding", name, x.Number, a)
				}
			}
			for _, y := range x.Things {
				if y.What != "item" && y.Since.IsZero() {
					t.Errorf("%s: nobody knows since when client %d has %s", name, x.Number, y.Name)
				}
			}
			if several := slices.ContainsFunc(x.Things, func(y *Thing) bool { return y.years > 1 && y.Word != Behind }); x.By[ReasonYears] != 0 && !several {
				t.Errorf("%s: client %d differs by domains of several years, and has none", name, x.Number)
			}
			if x.Here-x.Sum.Year != by {
				t.Errorf("%s: client %d is billed %s here and %s there, and the reasons make %s: %v", name, x.Number, x.Here, x.Sum.Year, by, x.By)
			}
			if len(x.By) == 0 && x.Here > 0 {
				agree++
			}
			money += x.Here
			if x.By[ReasonDays] != 0 && !slices.ContainsFunc(x.Things, func(y *Thing) bool { return y.Next.Day() > 28 }) {
				t.Errorf("%s: client %d differs by the end of a month, and has nothing then", name, x.Number)
			}
		}
		if !c.rules.PerLine && cents > 3 {
			t.Errorf("%s: %d clients differ by cents", name, cents)
		}
		if agree < 100 || money == 0 {
			t.Errorf("%s: %d clients agree, and all are billed %s", name, agree, money)
		}
		for currency, x := range got.Totals {
			var by whmcs.Amount
			for _, d := range x.By {
				by += d.Amount
			}
			if x.Here-x.There != by || x.Clients == 0 {
				t.Errorf("%s: in %s, %s come here and %s there, and the reasons make %s", name, currency, x.Here, x.There, by)
			}
		}
	}
}

// small is a database with one client, who has one service.
func small() (*whmcs.Book, *whmcs.Findings) {
	next := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	b := &whmcs.Book{
		Day: today, Settings: map[string]string{"TaxEnabled": "on", "TaxDomains": "on"}, Currencies: map[int64]whmcs.Currency{1: {Code: "EUR"}, 2: {Code: "JPY"}, 3: {Code: "XXY"}},
		Taxes:    []whmcs.TaxRule{{Level: 1, Country: "DE", Rate: 19_000}},
		Clients:  map[int64]*whmcs.Client{1: {ID: 1, First: "John", Last: "Smith", Email: "John@shoes.example", Status: "Active", Address1: "Hauptstraße 1", City: "Berlin", Country: "DE", Currency: 1}},
		Products: map[int64]*whmcs.Product{1: {ID: 1, Name: "Small", Kind: "hostingaccount", Module: "cpanel", Plan: "starter", Taxed: true}, 2: {ID: 2, Name: "Help", Kind: "other", Taxed: true}, 3: {ID: 3, Name: "Many", Kind: "reselleraccount", Module: "cpanel", Taxed: true}},
		Services: []*whmcs.Service{{ID: 7, Client: 1, Product: 1, Domain: "shoes.example", User: "shoes", Status: "Active", Cycle: "Monthly", Amount: 100_000, NextDue: next}},
		Invoices: map[int64]*whmcs.Invoice{},
	}
	return b, &whmcs.Findings{Known: true, Way: whmcs.Way{PerLine: true, Lead: 14, DomainLead: 14}}
}

func id(n byte) uuid.UUID { return uuid.UUID{15: n} }

func ptr(n byte) *uuid.UUID { x := id(n); return &x }

// german takes the same tax of everybody.
func german(tax.Buyer) func(bool) tax.Decision {
	return func(bool) tax.Decision { return tax.Decision{Kind: tax.Home, Country: "DE", Name: "VAT", Rate: 1900} }
}

// TestWhatBecomes goes through what can become of a client, a product, a service, an addon, a domain and an item.
func TestWhatBecomes(t *testing.T) {
	next := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		change func(*whmcs.Book, *Here, *Answers)
		// want has what becomes of the client, and of all that they have: "word: text; what word asks: text; …".
		want string
		here string // a year here
	}{
		"as it is":       {func(*whmcs.Book, *Here, *Answers) {}, "comes: They become a new customer.; service comes: It goes with the project shoes.", "142.80"},
		"nothing at all": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services = nil }, "behind: They have nothing, owe nothing, and have no credit.", "0.00"},
		"but everybody":  {func(b *whmcs.Book, _ *Here, a *Answers) { b.Services, a.Everybody = nil, true }, "comes: They become a new customer.", "0.00"},
		"has credit":     {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services, b.Clients[1].Credit = nil, 100 }, "comes: They become a new customer.", "0.00"},
		"owes something": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services = nil
			b.Invoices[1] = &whmcs.Invoice{ID: 1, Client: 1, Status: "Unpaid", Total: 100}
		}, "comes: They become a new customer.", "0.00"},
		"behind":                             {func(_ *whmcs.Book, _ *Here, a *Answers) { a.Clients = map[string]ClientAnswer{"1": {Behind: true}} }, "behind: They stay behind.; service behind: It goes with the project shoes.", "0.00"},
		"the module made them":               {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Clients["1"] = id(1) }, "comes: They are John, who is here. The module for WHMCS made them.; service comes: It goes with the project shoes.", "142.80"},
		"an address that somebody only said": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Customers[0].Said = []string{"john@shoes.example"} }, "comes: They become a new customer. An owner of John has given this email address, too. If they are the same, say so.; service comes: It goes with the project shoes.", "142.80"},
		"the same address":                   {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Customers[0].Email = "john@shoes.example" }, "comes: They are John, who is here. Their owner has the same email address.; service comes: It goes with the project shoes.", "142.80"},
		"the same address, but no": {func(_ *whmcs.Book, h *Here, a *Answers) {
			h.Customers[0].Email, a.Clients = "john@shoes.example", map[string]ClientAnswer{"1": {New: true}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.", "142.80"},
		"two with that address": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Customers[0].Email, h.Customers[1].Email = "john@shoes.example", "john@shoes.example"
		}, "decide: More than one customer has an owner with this email address. Which one is it?; service comes: It goes with the project shoes.", "142.80"},
		"two, and one of them": {func(_ *whmcs.Book, h *Here, a *Answers) {
			h.Customers[0].Email, h.Customers[1].Email = "john@shoes.example", "john@shoes.example"
			a.Clients = map[string]ClientAnswer{"1": {Customer: ptr(2)}}
		}, "comes: They are Mary, who is here. You have said so.; service comes: It goes with the project shoes.", "142.80"},
		"of another firm": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Clients["1"], h.Customers[0].Other = id(1), true }, "decide: John buys from another firm of yours. Is this the same customer, or a new one?; service comes: It goes with the project shoes.", "142.80"},
		"two clients, one customer": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Clients[2] = &whmcs.Client{ID: 2, Email: "x@x.example", Status: "Active", Currency: 1, Credit: 100}
			h.Clients["1"], h.Clients["2"] = id(1), id(1)
		}, "decide: 2 clients would become John. A customer has one currency and one address for bills: say who is a new one.; service comes: It goes with the project shoes.", "142.80"},
		"no address":      {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Email = "john" }, "decide: Their email address is none, and nobody could sign in. Correct it in WHMCS.; service comes: It goes with the project shoes.", "142.80"},
		"no currency":     {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Currency = 3 }, "decide: Their currency is not known here: XXY.; service comes: It goes with the project shoes.", "0.00"},
		"a closed client": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Status = "Closed" }, "behind: They have nothing, owe nothing, and have no credit.", "0.00"},

		"no plan": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Plans = h.Plans[1:] }, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Small decide: It is hosting. Which plan does it get here?)", "142.80"},
		"a package's plan": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Plans, h.Packages = h.Plans[1:], map[string]uuid.UUID{"starter": id(12)}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Small comes: It becomes a new product with the plan Large.)", "142.80"},
		"a product of that name": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Products = []Product{{ID: id(21), Name: "small", Kind: "hosting"}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Small comes: It becomes small, which is here.)", "142.80"},
		"one of that name that is none": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Products = []Product{{ID: id(21), Name: "small", Kind: "other"}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.", "142.80"},
		"another plan":              {func(_ *whmcs.Book, _ *Here, a *Answers) { a.Products = map[string]ProductAnswer{"1": {Plan: ptr(12)}} }, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Small comes: It becomes a new product with the plan Large.)", "142.80"},
		"another plan that is gone": {func(_ *whmcs.Book, _ *Here, a *Answers) { a.Products = map[string]ProductAnswer{"1": {Plan: ptr(99)}} }, "comes: They become a new customer.; service comes: It goes with the project shoes.", "142.80"},
		"the product stays":         {func(_ *whmcs.Book, _ *Here, a *Answers) { a.Products = map[string]ProductAnswer{"1": {Behind: true}} }, "behind: They have nothing, owe nothing, and have no credit.; service behind: Small stays behind.; (product Small behind: It stays behind, with whoever has it.)", "0.00"},
		"for resellers":             {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services[0].Product = 3 }, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Many decide: It is for resellers. Which plan do they get here?)", "142.80"},
		"help":                      {func(b *whmcs.Book, h *Here, _ *Answers) { b.Services[0].Product, h.Projects = 2, nil }, "comes: They become a new customer.; service comes: ; (product Help comes: It becomes a new product that is something else than hosting.)", "142.80"},

		"no project": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Projects = nil }, "comes: They become a new customer.; service decide project: Its account is not here yet. Move it first, or say which project it is.", "142.80"},
		"none, and that is right": {func(_ *whmcs.Book, h *Here, a *Answers) {
			h.Projects, a.Things = nil, map[string]ThingAnswer{"service:7": {None: true}}
		}, "comes: They become a new customer.; service comes: It has no project here.", "142.80"},
		"a project of another name": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Projects[0].Name = "boots" }, "comes: They become a new customer.; service decide project: Its account is not here yet. Move it first, or say which project it is.", "142.80"},
		"it had that name there":    {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Projects[0].Name, h.Projects[0].Account = "boots", "shoes" }, "comes: They become a new customer.; service comes: It goes with the project boots.", "142.80"},
		"another one, somebody says": {func(_ *whmcs.Book, h *Here, a *Answers) {
			h.Projects[0].Name, a.Things = "boots", map[string]ThingAnswer{"service:7": {Project: ptr(31)}}
		}, "comes: They become a new customer.; service comes: It goes with the project boots.", "142.80"},
		"two projects": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Projects = append(h.Projects, Project{ID: id(32), Name: "boots", Account: "shoes", Domains: []string{"shoes.example"}})
		}, "comes: They become a new customer.; service decide project: More than one project could be meant. Which one is it?", "142.80"},
		"two services, one project": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			s := *b.Services[0]
			s.ID = 8
			b.Services = append(b.Services, &s)
		}, "comes: They become a new customer.; service decide project: The project shoes would go to more than one service. Client 1 has it more than once in WHMCS. Say whose it is, and which one the others have, or none.; service decide project: The project shoes would go to more than one service. Client 1 has it more than once in WHMCS. Say whose it is, and which one the others have, or none.", "285.60"},
		"two services, and one of them has the project": {func(b *whmcs.Book, _ *Here, a *Answers) {
			s := *b.Services[0]
			s.ID, a.Things = 8, map[string]ThingAnswer{"service:7": {Project: ptr(31)}}
			b.Services = append(b.Services, &s)
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; service decide project: The project shoes would go to more than one service. Client 1 has it more than once in WHMCS. Say whose it is, and which one the others have, or none.", "285.60"},
		"a domain without an account": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services[0].User = "" }, "comes: They become a new customer.; service decide project: Its account is not here yet. Move it first, or say which project it is.", "142.80"},
		"the module knows it": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Projects, h.Services["7"] = append(h.Projects, Project{ID: id(32), Name: "boots"}), id(32)
		}, "comes: They become a new customer.; service comes: It goes with the project boots.", "142.80"},
		"somebody else's project": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Projects[0].Customer = ptr(2) }, "comes: They become a new customer.; service decide project: The project shoes belongs to Mary. Give it to this customer, or say that they are the same.", "142.80"},
		"not billed, and somebody else's": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services[0].NextDue, h.Projects[0].Customer = time.Time{}, ptr(2)
		}, "comes: They become a new customer.; service decide from: WHMCS does not bill it: it has no next due date. From when on do they pay for it here?", "0.00"},
		"their own project": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Projects[0].Customer, h.Clients["1"] = ptr(2), id(2) }, "comes: They are Mary, who is here. The module for WHMCS made them.; service comes: It goes with the project shoes.", "142.80"},

		"an order": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services[0].Status = "Pending" }, "comes: They become a new customer.; service decide: Nobody has accepted the order. Accept or refuse it in WHMCS.", "0.00"},
		"over":     {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services[0].Status = "Cancelled" }, "behind: They have nothing, owe nothing, and have no credit.", "0.00"},
		"free": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services[0].Cycle, b.Services[0].Amount = "Free Account", 0
		}, "comes: They become a new customer.; service comes: It costs nothing, and gets no bill.", "0.00"},
		"stays": {func(_ *whmcs.Book, _ *Here, a *Answers) {
			a.Things = map[string]ThingAnswer{"service:7": {Behind: true}}
		}, "behind: They have nothing, owe nothing, and have no credit.; service behind: It stays behind.", "0.00"},
		"not billed any more": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services[0].NextDue = next.AddDate(-1, 0, 0) }, "comes: They become a new customer.; service decide from: WHMCS does not bill it: it was due on 2026-01-05, and there is no bill. From when on do they pay for it here?", "0.00"},
		"not billed, but here": {func(b *whmcs.Book, _ *Here, a *Answers) {
			b.Services[0].NextDue, a.Things = next.AddDate(-1, 0, 0), map[string]ThingAnswer{"service:7": {From: "2027-02-01"}}
		}, "comes: They become a new customer.; service changed: WHMCS does not bill it. Here it is billed from 1 February 2027 on.", "130.90"},
		"not billed, nor here": {func(b *whmcs.Book, _ *Here, a *Answers) {
			b.Services[0].NextDue, a.Things = next.AddDate(-1, 0, 0), map[string]ThingAnswer{"service:7": {Unbilled: true}}
		}, "comes: They become a new customer.; service comes: It costs nothing here, as nobody pays for it there.", "0.00"},

		"an addon": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Annually", Amount: 200_000, Taxed: true, NextDue: next}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; addon comes: ; (addon Backup comes: It becomes a new product that is something else than hosting.)", "166.60"},
		"an addon of nothing": {func(b *whmcs.Book, _ *Here, a *Answers) {
			a.Things, b.Addons = map[string]ThingAnswer{"service:7": {Behind: true}}, []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Annually", Amount: 200_000, NextDue: next}}
		}, "behind: They have nothing, owe nothing, and have no credit.; service behind: It stays behind.; addon behind: It stays behind with its service.; (addon Backup comes: It becomes a new product that is something else than hosting.)", "0.00"},
		"an addon that is not billed": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Annually", Amount: 200_000}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; addon decide from: WHMCS does not bill it: it has no next due date. From when on do they pay for it here?; (addon Backup comes: It becomes a new product that is something else than hosting.)", "142.80"},
		"an addon as its service": {func(b *whmcs.Book, _ *Here, a *Answers) {
			b.Services[0].NextDue, a.Things = time.Time{}, map[string]ThingAnswer{"service:7": {From: "2027-02-01"}}
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Annually", Amount: 200_000}}
		}, "comes: They become a new customer.; service changed: WHMCS does not bill it. Here it is billed from 1 February 2027 on.; addon changed: WHMCS does not bill it. Here it is billed from 1 February 2027 on.; (addon Backup comes: It becomes a new product that is something else than hosting.)", "154.70"},

		"a domain": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Accounts["shoes.example"] = nil, time.Time{}
			b.Domains = domain(next)
		}, "comes: They become a new customer.; domain comes: ", "17.85"},
		"a domain elsewhere": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services, b.Domains = nil, domain(next) }, "comes: They become a new customer.; domain decide: It is in no account at a registrar that is connected here: it is at enom.", "17.85"},
		"a domain that stays": {func(b *whmcs.Book, _ *Here, a *Answers) {
			b.Services, b.Domains, a.Things = nil, domain(next), map[string]ThingAnswer{"domain:4": {Behind: true}}
		}, "behind: They have nothing, owe nothing, and have no credit.; domain behind: It stays where it is, and they pay for it elsewhere.", "0.00"},
		"an ending without a price": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Accounts["shoes.example"], h.Endings = nil, time.Time{}, nil
			b.Domains = domain(next)
		}, "comes: They become a new customer.; domain decide: Nothing that ends with .example is sold here. Give it a price first.", "17.85"},
		"a domain that they have here": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Clients["1"], h.Domains["shoes.example"] = nil, id(1), id(1)
			b.Domains = domain(next)
		}, "comes: They are John, who is here. The module for WHMCS made them.; domain comes: They have it here already.", "0.00"},
		"a domain of somebody's": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Domains["shoes.example"] = nil, id(2)
			b.Domains = domain(next)
		}, "comes: They become a new customer.; domain decide: Another customer has it here.", "17.85"},
		"a domain on its way": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Accounts["shoes.example"], b.Domains = nil, time.Time{}, domain(next)
			b.Domains[0].Status = "Pending Transfer"
		}, "comes: They become a new customer.; domain decide: It is not theirs yet, or not any more: WHMCS says Pending Transfer.", "0.00"},
		"a domain that ends": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Accounts["shoes.example"], b.Domains = nil, time.Time{}, domain(next)
			b.Domains[0].Leave = true
		}, "comes: They become a new customer.; domain changed: It ends when its year is over, as they do not renew it.", "0.00"},
		"a domain that is not billed": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Accounts["shoes.example"], b.Domains = nil, time.Time{}, domain(time.Time{})
			b.Domains[0].Expires = next
		}, "comes: They become a new customer.; domain changed: WHMCS does not bill it: it has no next due date. Here it is billed again before its year is over.", "17.85"},
		"a domain that ran out": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, h.Accounts["shoes.example"], b.Domains = nil, time.Time{}, domain(time.Time{})
			b.Domains[0].Expires = today.AddDate(0, 0, -1)
		}, "comes: They become a new customer.; domain decide: WHMCS does not bill it, and its year seems to be over.", "0.00"},

		"some work": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services, b.Items = nil, []*whmcs.Item{{ID: 5, Client: 1, Text: "Work", Amount: 500_000, Action: 1}}
		}, "comes: They become a new customer.; item comes: ; (item Billable items comes: It becomes a new product that is something else than hosting.)", "59.50"},
		"work for six months": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services, b.Items = nil, []*whmcs.Item{{ID: 5, Client: 1, Text: "Work", Amount: 500_000, Action: 4, Every: 1, Unit: "Months", Times: 6, Billed: 2, On: next}}
		}, "comes: They become a new customer.; item comes: ; (item Billable items comes: It becomes a new product that is something else than hosting.)", "238.00"},
		"work each week": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services, b.Items = nil, []*whmcs.Item{{ID: 5, Client: 1, Text: "Work", Amount: 500_000, Action: 4, Every: 1, Unit: "Weeks", On: next}}
		}, "comes: They become a new customer.; item decide: Its cycle has no counterpart: Innkeeper bills by the month, the quarter, half a year, or up to three years.; (item Billable items comes: It becomes a new product that is something else than hosting.)", "0.00"},
		"work that waits": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services, b.Items = nil, []*whmcs.Item{{ID: 5, Client: 1, Text: "Work", Amount: 500_000}}
		}, "comes: They become a new customer.; item decide: WHMCS does not bill it: it waits for somebody to bill it. Bill it there, or delete it.; (item Billable items comes: It becomes a new product that is something else than hosting.)", "0.00"},
		"less than nothing":      {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Services[0].Amount = -100 }, "comes: They become a new customer.; service decide: Its price is an amount below zero.", "0.00"},
		"half a yen":             {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Currency, b.Services[0].Amount = 2, 1_005_000 }, "comes: They become a new customer.; service decide: Its price is an amount that JPY does not have.", "0.00"},
		"no street":              {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Address1 = "" }, "decide: No bill can be written to them, as the street is missing. Correct that in WHMCS.; service comes: It goes with the project shoes.", "142.80"},
		"no city":                {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].City = "" }, "decide: No bill can be written to them, as the city is missing. Correct that in WHMCS.; service comes: It goes with the project shoes.", "142.80"},
		"a country that is none": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Country = "GERMANY" }, "decide: No bill can be written to them, as the country is missing. Correct that in WHMCS.; service comes: It goes with the project shoes.", "142.80"},
		"no street, and nothing to pay": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Clients[1].Address1, b.Services[0].Amount, b.Services[0].Cycle = "", 0, "Free Account"
		}, "comes: They become a new customer.; service comes: It costs nothing, and gets no bill.", "0.00"},
		"no street, and here already": {func(b *whmcs.Book, h *Here, _ *Answers) { b.Clients[1].Address1, h.Clients["1"] = "", id(1) }, "decide: John has no billing details here, and none can be taken from WHMCS, as the street is missing. Correct that there, or enter them here.; service comes: It goes with the project shoes.", "142.80"},
		"no street, and here with one": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Clients[1].Address1, h.Clients["1"], h.Customers[0].Buyer = "", id(1), &tax.Buyer{At: tax.Place{Country: "DE"}}
		}, "comes: They are John, who is here. The module for WHMCS made them.; service comes: It goes with the project shoes.", "142.80"},
		"here, and in France": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Clients["1"], h.Customers[0].Buyer = id(1), &tax.Buyer{At: tax.Place{Country: "FR"}}
			h.Tax = func(b tax.Buyer) func(bool) tax.Decision {
				rate := map[string]tax.Rate{"DE": 1900}[b.At.Country]
				return func(bool) tax.Decision { return tax.Decision{Kind: tax.Own, Country: "DE", Name: "VAT", Rate: rate} }
			}
		}, "comes: They are John, who is here. The module for WHMCS made them.; service comes: It goes with the project shoes.", "120.00"},
		"a street that is a novel": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Address1 = strings.Repeat("Straße ", 40) }, "decide: No bill can be written to them, as their details cannot be taken: a line of the address has more than 100 characters. Correct that in WHMCS.; service comes: It goes with the project shoes.", "142.80"},
		"here, and pays in yen":    {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Clients["1"], h.Customers[0].Currency = id(1), "JPY" }, "decide: John pays in JPY here, and in EUR there. Say that this is a new customer, or another one.; service comes: It goes with the project shoes.", "142.80"},
		"another client is John": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Clients["1"], h.Moved = id(1), map[int64]Came{2: {Customer: ptr(1), At: next}}
		}, "decide: Client 2 became John already. Say that this is a new customer, or another one.; service comes: It goes with the project shoes.", "142.80"},
		"here by a move":              {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Moved = map[int64]Came{1: {Customer: ptr(1), At: next}} }, "moved: They came on 5 January 2027.", "0.00"},
		"here by a move, and gone":    {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Moved = map[int64]Came{1: {At: next}} }, "moved: They came on 5 January 2027.", "0.00"},
		"a project that is sold here": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Projects[0].Sold = true }, "comes: They become a new customer.; service decide project: The project shoes belongs to something that its customer has here already. Say which project it is, or none.", "142.80"},
		"what others of it became": {func(_ *whmcs.Book, h *Here, _ *Answers) {
			h.Products, h.Became = []Product{{ID: id(21), Name: "Renamed", Kind: "hosting"}}, map[string]uuid.UUID{"1": id(21)}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Small comes: It becomes Renamed, which is here.)", "142.80"},
		"what became something that is gone": {func(_ *whmcs.Book, h *Here, _ *Answers) { h.Became = map[string]uuid.UUID{"1": id(21)} }, "comes: They become a new customer.; service comes: It goes with the project shoes.", "142.80"},
		"two for resellers": {func(b *whmcs.Book, h *Here, a *Answers) {
			b.Services[0].Product = 3
			b.Services = append(b.Services, &whmcs.Service{ID: 8, Client: 1, Product: 3, Domain: "shoes.example", User: "shoes", Status: "Active", Cycle: "Monthly", Amount: 100_000, NextDue: next})
			h.Products, a.Things = []Product{{ID: id(21), Name: "Many", Kind: "reselling"}}, map[string]ThingAnswer{"service:8": {None: true}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; service changed: They are a reseller by something else already. They go on paying for this one, and it adds nothing to their plan.; (product Many comes: It becomes Many, which is here.)", "285.60"},
		"one for resellers, who is one": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services[0].Product, h.Clients["1"], h.Customers[0].Resells = 3, id(1), true
			h.Products = []Product{{ID: id(21), Name: "Many", Kind: "reselling"}}
		}, "comes: They are John, who is here. The module for WHMCS made them.; service changed: They are a reseller by something else already. They go on paying for this one, and it adds nothing to their plan.; (product Many comes: It becomes Many, which is here.)", "142.80"},
		"cancelled": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Ends = map[int64]string{7: "End of Billing Period"}
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Monthly", Amount: 10_000, NextDue: next}}
		}, "comes: They become a new customer.; service comes: It ends on 4 January 2027, as they have cancelled it.; addon comes: It ends with its service.; (addon Backup comes: It becomes a new product that is something else than hosting.)", "0.00"},
		"cancelled, and over": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Ends, b.Services[0].NextDue = map[int64]string{7: "End of Billing Period"}, today
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Monthly", Amount: 10_000, NextDue: next}}
		}, "behind: They have nothing, owe nothing, and have no credit.; service behind: They have cancelled it, and it is over. End it in WHMCS.; addon behind: It stays behind with its service.; (addon Backup comes: It becomes a new product that is something else than hosting.)", "0.00"},
		"cancelled at once": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Ends = map[int64]string{7: "Immediate"} }, "behind: They have nothing, owe nothing, and have no credit.; service behind: They have cancelled it, and it is over. End it in WHMCS.", "0.00"},
		"an addon like an extra": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Monthly", Amount: 10_000, NextDue: next}}
			h.Products = []Product{{ID: id(21), Name: "Backup", Kind: "extra"}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; addon comes: ; (addon Backup comes: It becomes a new product that is something else than hosting.)", "157.08"},
		"a product for resellers here": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services[0].Product = 3
			h.Products = []Product{{ID: id(20), Name: "MANY", Kind: "hosting"}, {ID: id(21), Name: "Many", Kind: "reselling"}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.; (product Many comes: It becomes Many, which is here.)", "142.80"},
		"an answer that does not suit": {func(_ *whmcs.Book, h *Here, a *Answers) {
			h.Products = []Product{{ID: id(21), Name: "Backup", Kind: "extra"}}
			a.Products = map[string]ProductAnswer{"1": {Product: ptr(21)}}
		}, "comes: They become a new customer.; service comes: It goes with the project shoes.", "142.80"},
		"a plan for what is no hosting": {func(b *whmcs.Book, h *Here, a *Answers) {
			b.Services[0].Product, h.Projects, a.Products = 2, nil, map[string]ProductAnswer{"2": {Plan: ptr(11)}}
		}, "comes: They become a new customer.; service comes: ; (product Help comes: It becomes a new product that is something else than hosting.)", "142.80"},
		"no street, and owes something": {func(b *whmcs.Book, _ *Here, _ *Answers) {
			b.Services, b.Clients[1].Address1 = nil, ""
			b.Invoices[1] = &whmcs.Invoice{ID: 1, Client: 1, Status: "Unpaid", Total: 100}
		}, "decide: No bill can be written to them, as the street is missing. Correct that in WHMCS.", "0.00"},
		// The registrar knows better than WHMCS when its year ends: too late for a bill in the next twelve months.
		"a domain that is not billed, of the registrar's year": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(time.Time{}), next.AddDate(2, 0, 0)
			b.Domains[0].Expires = next
		}, "comes: They become a new customer.; domain changed: WHMCS does not bill it: it has no next due date. Here it is billed again before its year is over.", "0.00"},
		"a domain for two years": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(next), next
			b.Domains[0].Years, b.Domains[0].Amount = 2, 250_100
		}, "comes: They become a new customer.; domain changed: Here it is billed each year, for its part of the price.", "14.89"},
		"a domain that was not renewed there": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(next.AddDate(1, 0, 0)), next
		}, "comes: They become a new customer.; domain decide: They have paid until 5 January 2028, and at the registrar it ends on 5 January 2027. Renew it there first.", "0.00"},
		"a domain that was renewed for longer": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(next), next.AddDate(2, 0, 0)
		}, "comes: They become a new customer.; domain changed: They have paid until 5 January 2027, and at the registrar it goes on until 5 January 2029. Here it is billed from then on.", "0.00"},
		"a domain with some days between": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(next), next.AddDate(0, 0, -5)
		}, "comes: They become a new customer.; domain comes: ", "17.85"},
		"a domain whose next year is billed": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(next), next.AddDate(0, 0, 9)
			b.Invoices[1] = &whmcs.Invoice{ID: 1, Client: 1, Status: "Unpaid", Total: 178_500, Lines: []whmcs.Line{{Kind: "Domain", For: 4, Amount: 150_000, Due: next}}}
		}, "comes: They become a new customer.; domain comes: ", "0.00"},
		"a domain that costs nothing": {func(b *whmcs.Book, h *Here, _ *Answers) {
			b.Services, b.Domains, h.Accounts["shoes.example"] = nil, domain(next), next
			b.Domains[0].Amount = 0
		}, "comes: They become a new customer.; domain comes: It costs nothing, and gets no bill.", "0.00"},
		"whole yen": {func(b *whmcs.Book, _ *Here, _ *Answers) { b.Clients[1].Currency, b.Services[0].Amount = 2, 1_000_000 }, "comes: They become a new customer.; service comes: It goes with the project shoes.", "1428.00"},
	} {
		b, f := small()
		h := Here{
			Customers: []Customer{{ID: id(1), Name: "John"}, {ID: id(2), Name: "Mary"}}, Plans: []Plan{{ID: id(11), Name: "Starter"}, {ID: id(12), Name: "Large"}},
			Projects: []Project{{ID: id(31), Name: "shoes", Domains: []string{"shoes.example"}}},
			Clients:  map[string]uuid.UUID{}, Services: map[string]uuid.UUID{}, Domains: map[string]uuid.UUID{}, Accounts: map[string]time.Time{}, Endings: map[string]uuid.UUID{"example": id(41)}, Tax: german, Lead: 14,
		}
		a := Answers{}
		c.change(b, &h, &a)
		got, err := Look(b, f, h, a)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		x := got.Clients[0]
		said := []string{string(x.Word) + ": " + x.Text}
		open := 0
		for _, y := range x.Things {
			said = append(said, strings.TrimSpace(y.What+" "+string(y.Word)+" "+y.Asks)+": "+y.Text)
			if y.Word == Decide {
				open++
			}
		}
		if x.Word == Decide {
			open++
		}
		for _, k := range got.Products {
			if s := fmt.Sprintf("(%s %s %s: %s)", k.What, k.Name, k.Word, k.Text); s != "(product Small comes: It becomes a new product with the plan Starter.)" {
				said = append(said, s)
			}
		}
		if s := strings.Join(said, "; "); s != c.want {
			t.Errorf("%s:\n  got  %s\n  want %s", name, s, c.want)
		}
		if x.Here.String() != c.here {
			t.Errorf("%s: %s in a year, and not %s", name, x.Here, c.here)
		}
		if x.Open != open {
			t.Errorf("%s: %d things are open, and not %d", name, x.Open, open)
		}
		var by whmcs.Amount
		for _, v := range x.By {
			by += v
		}
		if x.Word != Moved && by != x.Here-x.Sum.Year {
			t.Errorf("%s: %s here, %s there, because of %v", name, x.Here, x.Sum.Year, maps.All(x.By))
		}
	}
}

// TestBuyers: what the tax office would know of a client.
func TestBuyers(t *testing.T) {
	at := tax.Place{Country: "FR", Region: "Alsace", Postcode: "67000"}
	for name, c := range map[string]struct {
		c    whmcs.Client
		want tax.Buyer
	}{
		"somebody":                           {whmcs.Client{}, tax.Buyer{At: at}},
		"a firm":                             {whmcs.Client{Company: "Chaussures"}, tax.Buyer{At: at, Firm: true}},
		"one with a number":                  {whmcs.Client{TaxID: "FR1"}, tax.Buyer{At: at, Firm: true}},
		"whose number was good":              {whmcs.Client{TaxID: "FR1", Exempt: true}, tax.Buyer{At: at, Firm: true, Proven: true}},
		"let off with a number that is none": {whmcs.Client{Company: "Croix-Rouge", Address1: "1 rue du Pain", City: "Strasbourg", TaxID: "FR1", Exempt: true}, tax.Buyer{At: at, Firm: true}},
		"let off with a good number":         {whmcs.Client{Company: "Croix-Rouge", Address1: "1 rue du Pain", City: "Strasbourg", TaxID: "FR12345678901", Exempt: true}, tax.Buyer{At: at, Firm: true, Proven: true}},
		"let off without a number":           {whmcs.Client{Company: "Croix-Rouge", Exempt: true}, tax.Buyer{At: at, Firm: true}},
	} {
		c.c.Country, c.c.State, c.c.Postcode = at.Country, at.Region, at.Postcode
		if got := buyer(&c.c); got != c.want {
			t.Errorf("%s: %+v, and not %+v", name, got, c.want)
		}
	}
}

func domain(next time.Time) []*whmcs.Domain {
	return []*whmcs.Domain{{ID: 4, Client: 1, Name: "shoes.example", Registrar: "enom", Status: "Active", Amount: 150_000, Years: 1, NextDue: next, Expires: next}}
}

// TestWhyTheyDiffer: each reason for another sum is found for itself.
func TestWhyTheyDiffer(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*whmcs.Book, *Answers)
		by     map[Reason]string
		tax    tax.Decision
	}{
		"nothing":     {func(*whmcs.Book, *Answers) {}, nil, tax.Decision{Rate: 1900}},
		"another tax": {func(*whmcs.Book, *Answers) {}, map[Reason]string{ReasonTax: "1.20"}, tax.Decision{Rate: 2000}},
		"two of them there": {func(b *whmcs.Book, _ *Answers) {
			b.Taxes = append(b.Taxes, whmcs.TaxRule{Level: 2, Country: "DE", Rate: 1000})
		}, map[Reason]string{ReasonTax: "-1.20"}, tax.Decision{Rate: 1900}},
		"one in the USA":  {func(*whmcs.Book, *Answers) {}, map[Reason]string{ReasonAsked: "-22.80"}, tax.Decision{Kind: tax.Asked}},
		"not taxed there": {func(b *whmcs.Book, _ *Answers) { b.Products[1].Taxed = false }, map[Reason]string{ReasonTax: "22.80"}, tax.Decision{Rate: 1900}},
		"left":            {func(_ *whmcs.Book, a *Answers) { a.Things = map[string]ThingAnswer{"service:7": {Behind: true}} }, map[Reason]string{ReasonLeft: "-142.80"}, tax.Decision{Rate: 1900}},
		"billed once again": {func(b *whmcs.Book, a *Answers) {
			b.Services[0].NextDue, a.Things = time.Time{}, map[string]ThingAnswer{"service:7": {From: "2027-12-01"}}
		}, map[Reason]string{ReasonAgain: "11.90"}, tax.Decision{Rate: 1900}},
		// There, 31 January is followed by 3 March, and here by 28 February: twelve bills in place of thirteen until 2 January.
		"the end of January": {func(b *whmcs.Book, _ *Answers) {
			b.Day, b.Services[0].NextDue = time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
		}, map[Reason]string{ReasonDays: "11.90"}, tax.Decision{Rate: 1900}},
		// For two years it is 30.00 there, and here 15.00 for the first one.
		"two years": {func(b *whmcs.Book, _ *Answers) {
			b.Domains = domain(b.Services[0].NextDue)
			b.Domains[0].Years, b.Domains[0].Amount, b.Services = 2, 300_000, nil
		}, map[Reason]string{ReasonYears: "-17.85"}, tax.Decision{Rate: 1900}},
		"cents": {func(b *whmcs.Book, _ *Answers) {
			b.Services[0].Amount = 100_200
			b.Services[0].Cycle = "Annually"
			b.Addons = []*whmcs.Addon{{ID: 3, Client: 1, Service: 7, Name: "Backup", Status: "Active", Cycle: "Annually", Amount: 100_200, Taxed: true, NextDue: b.Services[0].NextDue}}
		}, map[Reason]string{ReasonCents: "0.01"}, tax.Decision{Rate: 1900}},
	} {
		b, f := small()
		h := Here{Tax: func(tax.Buyer) func(bool) tax.Decision { return func(bool) tax.Decision { return c.tax } }, Lead: 14}
		a := Answers{}
		c.change(b, &a)
		got, err := Look(b, f, h, a)
		if err != nil {
			t.Fatal(err)
		}
		by := map[Reason]string{}
		for why, v := range got.Clients[0].By {
			by[why] = v.String()
		}
		if !maps.Equal(by, c.by) {
			t.Errorf("%s: %v, and not %v (%s here, %s there)", name, by, c.by, got.Clients[0].Here, got.Clients[0].Sum.Year)
		}
	}
}
