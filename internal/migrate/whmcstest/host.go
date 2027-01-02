// SPDX-License-Identifier: AGPL-3.0-only

// Package whmcstest makes up the database of a host with WHMCS, for tests and
// checks. Nobody of the project has WHMCS (ADR-0059): the tables are those
// that its public documentation names, their columns are the fields that its
// interface for programs documents, and the rest is assumed until reports of
// hosts show how it is.
//
// The host lives day by day by the rules of WHMCS's manual (ADR-0070): what is
// due is billed, clients pay, late, too much or not at all. So the sums in the
// database are what came of it, and Future says what comes. None of this uses
// the code that reads the database: the two were written apart, so that a
// mistake in one of them shows.
package whmcstest

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"time"
)

// Rules are the settings of the installation that are about money.
type Rules struct {
	Lead, DomainLead int // days before the due date
	Inclusive        bool
	Compound         bool // the second tax counts the first in
	PerLine          bool // tax is rounded for each line, and not for the bill
	Continuous       bool // bills go on although the last one is not paid
	TaxDomains       bool
	TaxItems         bool
	// CreditBeside says that a bill's total stays as it was when credit is used
	// for it, as we assume it of 9.0.
	CreditBeside bool
	// Resellers is how many services for resellers there are at most; 0 for as many as chance makes.
	Resellers int
	// Settled says that the host has put its books in order: nothing in them is billed in a way that we have not, or waits for somebody to say what becomes of it.
	Settled bool
}

// Currency is one that the host sells in.
type Currency struct {
	ID   int
	Code string
}

// TaxRule is a tax for a country, or a state of it. The rate is in thousandths
// of a percent.
type TaxRule struct {
	Level          int
	Name           string
	Country, State string
	Rate           int64
}

// Group is a group of clients.
type Group struct {
	ID       int
	Name     string
	Discount int64 // in hundredths of a percent
	Separate bool
}

// Client is a made-up client.
type Client struct {
	ID                                                   int
	First, Last, Company, Email, Street, City, Post, Tel string
	Country, State, TaxID, Notes                         string
	Status                                               string
	Credit                                               int64 // in cents
	Since                                                time.Time
	Currency, Group                                      int
	Exempt, Separate                                     bool
	Contact                                              string // the email address of one who gets the bills, too
}

// Product is something that the host sells, with its prices for a month and for
// a year in the first currency. In the second one, all costs a tenth more.
type Product struct {
	ID              int
	Name, Kind      string // Kind is hostingaccount, reselleraccount, server or other
	Module, Plan    string
	Monthly, Yearly int64
	Setup           int64
	Taxed           bool
}

// Service is what a client has.
type Service struct {
	ID, Client, Product int
	Domain, User        string
	Cycle               string
	Price               int64
	Since, Next         time.Time
	NextInvoice         time.Time
	Status              string
	Gateway             string
	Ends                bool // the client has asked for the end of it
}

// Extra is an addon of a service.
type Extra struct {
	ID, Client, Service int
	Name, Cycle         string
	Price               int64
	Taxed               bool
	Since, Next         time.Time
	NextInvoice         time.Time
	Status, Gateway     string
}

// Domain is a registered domain.
type Domain struct {
	ID, Client      int
	Name, Registrar string
	Price           int64
	Years           int
	Since, Ends     time.Time // Ends is its next due date, too
	NextInvoice     time.Time
	Status, Gateway string
	Leave           bool // it is not to be renewed
}

// Item is a billable item.
type Item struct {
	ID, Client int
	Text       string
	Amount     int64
	Action     int // 1 with the next run, 2 with the next bill, 3 on a day, 4 again and again
	Every      int
	Unit       string // Days, Weeks, Months or Years
	Times      int    // 0 for ever
	On         time.Time
	Billed     int
}

// Line is a line of a bill.
type Line struct {
	Kind, Text string
	For        int
	Amount     int64
	Taxed      bool
	Due        time.Time
}

// Invoice is a bill.
type Invoice struct {
	ID, Client       int
	Number           string
	Date, Due, Paid  time.Time
	Lines            []Line
	Subtotal         int64
	Tax, Tax2        int64
	Credit, Total    int64
	Rate, Rate2      int64 // in thousandths of a percent
	Status, Gateway  string
	got              int64 // what came in for it
	payOn, suspendOn time.Time
	pays             int64 // of 100 parts
}

// Gross is what the bill was for, before credit was used for it.
func (i *Invoice) Gross() int64 { return i.Subtotal + i.Tax + i.Tax2 }

// Open is what is still to be paid.
func (i *Invoice) Open() int64 { return i.Gross() - i.Credit - i.got }

// Transaction is money that came in, or went out.
type Transaction struct {
	Client, Invoice int
	On              time.Time
	Gateway, Text   string
	In, Out         int64
}

// Credited is a line in the log of a client's credit.
type Credited struct {
	Client int
	On     time.Time
	Text   string
	Amount int64
}

// Ticket is a question of a client.
type Ticket struct {
	ID, Client            int
	Subject, Text, Answer string
	Status                string
	Asked                 time.Time
}

// Host is a made-up host with all that is in its database.
type Host struct {
	Version    string // of WHMCS
	Today      time.Time
	Rules      Rules
	Currencies []Currency
	Taxes      []TaxRule
	Groups     []Group
	Clients    []Client
	Products   []Product
	Services   []Service
	Extras     []Extra
	Domains    []Domain
	Items      []Item
	Invoices   []Invoice
	Money      []Transaction
	Credits    []Credited
	Tickets    []Ticket
	Methods    []Method // only for its interface: they are not in the tables that are read

	chance *rand.Rand
	billed map[string]bool // what was billed for which day
	of     []things        // what each client has, by its place in the lists
}

type things struct{ services, extras, domains, items []int }

const letters = "abcdefghijklmnoprstuvwz"

func word(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.Intn(len(letters))]
	}
	return string(b)
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func pick[T any](r *rand.Rand, of ...T) T { return of[r.Intn(len(of))] }

// MakeUp returns a host with so many clients, who has lived for fourteen months.
// The settings are the usual ones: taxes on top, and 14 days before.
func MakeUp(r *rand.Rand, version string, today time.Time, clients int) *Host {
	return With(r, version, today, clients, Rules{Lead: 14, DomainLead: 14, PerLine: true, TaxDomains: true, TaxItems: true, CreditBeside: version >= "9"})
}

// With is MakeUp with other rules.
func With(r *rand.Rand, version string, today time.Time, clients int, rules Rules) *Host {
	h := &Host{Version: version, Today: today, Rules: rules, chance: r, billed: map[string]bool{}}
	h.Currencies = []Currency{{1, "EUR"}, {2, "USD"}}
	h.Taxes = []TaxRule{{1, "MwSt.", "DE", "", 19000}, {1, "TVA", "FR", "", 20000}, {1, "GST", "CA", "", 5000}, {2, "QST", "CA", "Quebec", 9975}}
	if rules.Inclusive {
		h.Taxes = h.Taxes[:2] // the manual does not say what is in a price with two taxes
	}
	h.Groups = []Group{{1, "Friends " + word(r, 5), 1000, false}, {2, "Agencies " + word(r, 5), 0, true}}
	h.Products = []Product{
		{1, "Small " + word(r, 6), "hostingaccount", "cpanel", word(r, 7), 599, 5990, 0, true},
		{2, "Large " + word(r, 6), "hostingaccount", "cpanel", word(r, 7), 1499, 14990, 0, true},
		{3, "Reseller " + word(r, 6), reseller, "cpanel", word(r, 7), 2999, 29990, 1000, true},
		{4, "Care " + word(r, 6), "other", "", "", 2500, 0, 0, false},
	}
	begin := today.AddDate(0, -14, 0)
	for id := 1; id <= clients; id++ {
		h.client(id, begin)
	}
	h.live(begin, today, false)
	for i := range h.Invoices {
		if h.Invoices[i].Status == "Paid" {
			h.Invoices[i].Number = fmt.Sprintf("%d-%05d", h.Invoices[i].Date.Year(), i+1)
		}
	}
	return h
}

// client makes somebody up, who came before the host's first day or later.
func (h *Host) client(id int, begin time.Time) {
	r := h.chance
	c := Client{
		ID: id, First: capital(word(r, 6)), Last: capital(word(r, 7)), Street: capital(word(r, 8)) + " 12", City: capital(word(r, 7)),
		Post: fmt.Sprint(10000 + r.Intn(89999)), Tel: "+49." + fmt.Sprint(1000000+r.Intn(8999999)), Country: "DE", Status: "Active", Currency: 1,
		Since: begin.AddDate(-r.Intn(8), -r.Intn(12), -r.Intn(28)),
	}
	if r.Intn(4) == 0 {
		c.Since = begin.AddDate(0, 0, 1+r.Intn(400))
	}
	c.Email = strings.ToLower(c.First) + "@" + word(r, 9) + ".com"
	switch r.Intn(8) {
	case 0:
		c.Company, c.TaxID = capital(word(r, 9))+" GmbH", "DE"+fmt.Sprint(100000000+r.Intn(899999999))
	case 1:
		c.Notes = "Call " + word(r, 8) + " first"
	case 2:
		c.Country = "FR"
	case 3:
		c.Country, c.State, c.Currency = "CA", pick(r, "Quebec", "Ontario"), 2
	case 4:
		c.Country, c.State, c.Currency = "US", "Texas", 2
	case 5:
		c.Company, c.Exempt, c.Group = capital(word(r, 9))+" SARL", true, r.Intn(3)
	case 6:
		c.Group = 1 + r.Intn(2)
	}
	if r.Intn(6) == 0 {
		c.Contact = "bills@" + word(r, 9) + ".com"
	}
	if r.Intn(15) == 0 {
		c.Separate = true
	}
	if r.Intn(12) == 0 {
		c.Status = "Closed"
	}
	h.Clients = append(h.Clients, c)
	if c.Status == "Active" {
		h.has(&h.Clients[len(h.Clients)-1], begin)
	}
}

// price is what something costs a client. Some still pay the price of years ago.
func (h *Host) price(c *Client, amount int64) int64 {
	if c.Currency == 2 {
		amount += amount / 10
	}
	if h.chance.Intn(5) == 0 {
		amount -= 100
	}
	return amount
}

// first is the day on which something that is there already renews for the first
// time after the host began: any day of the month.
func (h *Host) first(c *Client, begin time.Time, months int) (since, next time.Time) {
	if c.Since.After(begin) {
		return c.Since, c.Since // the first bill is for the day of the order
	}
	next = begin.AddDate(0, 0, h.chance.Intn(months*28))
	return next.AddDate(-1, 0, 0), next
}

const reseller = "reselleraccount"

// sold is how many services of a kind there are already.
func (h *Host) sold(kind string) (n int) {
	for _, s := range h.Services {
		if h.Products[s.Product-1].Kind == kind {
			n++
		}
	}
	return n
}

// has gives a client what they have.
func (h *Host) has(c *Client, begin time.Time) {
	r := h.chance
	gateway := pick(r, "stripe", "banktransfer", "paypal")
	for range 1 + r.Intn(3) {
		p := h.Products[r.Intn(len(h.Products))]
		if n := h.Rules.Resellers; n > 0 && p.Kind == reseller && h.sold(reseller) >= n {
			p = h.Products[0]
		}
		s := Service{
			ID: len(h.Services) + 1, Client: c.ID, Product: p.ID, Domain: word(r, 10) + ".com", User: word(r, 8),
			Cycle: "Monthly", Price: h.price(c, p.Monthly), Status: "Active", Gateway: gateway,
		}
		months := 1
		switch k := r.Intn(12); {
		case k < 5 && p.Yearly > 0:
			s.Cycle, s.Price, months = "Annually", h.price(c, p.Yearly), 12
		case k == 5:
			s.Cycle, s.Price, months = "Quarterly", 3*s.Price, 3
		case k == 6:
			s.Cycle, s.Price, months = "Semi-Annually", 6*s.Price, 6
		case k == 7:
			s.Cycle, s.Price, months = "Biennially", 20*s.Price, 24
		case k == 8 && p.Kind == "other":
			s.Cycle = "One Time"
		case k == 9 && p.Kind != "other":
			s.Cycle, s.Price = "Free Account", 0
		}
		if r.Intn(20) == 0 {
			s.Gateway = pick(r, "stripe", "banktransfer")
		}
		s.Since, s.Next = h.first(c, begin, months)
		switch s.Cycle {
		case "Free Account":
			s.Next = time.Time{}
		case "One Time":
			if s.Next != s.Since {
				s.Next = time.Time{}
			}
		}
		s.NextInvoice = s.Next
		if r.Intn(14) == 0 {
			s.Status = "Terminated"
		}
		h.Services = append(h.Services, s)
		if s.Status == "Active" && months < 24 && s.Cycle != "Free Account" && s.Cycle != "One Time" && r.Intn(6) == 0 {
			x := Extra{ID: len(h.Extras) + 1, Client: c.ID, Service: s.ID, Name: "Backup " + word(r, 5), Cycle: s.Cycle, Price: int64(199 * months), Taxed: r.Intn(4) > 0, Since: s.Since, Next: s.Next, NextInvoice: s.Next, Status: "Active", Gateway: s.Gateway}
			h.Extras = append(h.Extras, x)
		}
	}
	if r.Intn(2) == 0 {
		d := Domain{ID: len(h.Domains) + 1, Client: c.ID, Name: word(r, 11) + pick(r, ".com", ".de", ".net"), Registrar: pick(r, "enom", "openprovider", "opensrs"), Price: h.price(c, 1500), Years: 1, Status: "Active", Gateway: gateway}
		if r.Intn(9) == 0 {
			d.Years, d.Price = 2, 2*d.Price
		}
		d.Since, d.Ends = h.first(c, begin, 12*d.Years)
		d.NextInvoice, d.Leave = d.Ends, r.Intn(12) == 0
		h.Domains = append(h.Domains, d)
	}
	if r.Intn(10) == 0 {
		i := Item{ID: len(h.Items) + 1, Client: c.ID, Text: "Work for " + word(r, 7), Amount: int64(1000 + 5*r.Intn(900)), Action: 1 + r.Intn(4), On: h.after(c, begin)}
		if i.Action < 3 && i.On.After(h.Today) {
			i.Action = 3 // nobody has entered yet what is to go on the next bill then
		}
		if i.Action == 4 {
			i.Every, i.Unit, i.Times = 1+r.Intn(3), pick(r, "Weeks", "Months", "Months", "Years"), pick(r, 0, 0, 6)
		}
		if h.Rules.Settled {
			switch {
			case i.Action == 2:
				i.Action = 1 // there may be no next bill
			case i.Unit == "Weeks", i.Unit == "Months" && i.Every == 2:
				i.Every, i.Unit = 3, "Months"
			}
		}
		h.Items = append(h.Items, i)
	}
	if r.Intn(4) == 0 {
		h.Tickets = append(h.Tickets, Ticket{
			ID: len(h.Tickets) + 1, Client: c.ID, Subject: "My " + word(r, 8) + " is gone", Text: "Where is " + word(r, 9) + "?\r\nThe password is '" + word(r, 11) + "'.",
			Answer: "It is \"back\", " + c.First + ".", Status: pick(r, "Closed", "Answered", "Customer-Reply", "Open"), Asked: h.Today.AddDate(0, 0, -r.Intn(300)),
		})
	}
}

// after is some day on which both the client and the host are there.
func (h *Host) after(c *Client, begin time.Time) time.Time {
	if c.Since.After(begin) {
		begin = c.Since
	}
	return begin.AddDate(0, 0, h.chance.Intn(430))
}

// Owed is what a client has to pay, in cents.
func (h *Host) Owed(client int) int64 {
	var sum int64
	for i := range h.Invoices {
		if x := &h.Invoices[i]; x.Client == client && x.Status == "Unpaid" && !x.forOthers() {
			sum += x.Open()
		}
	}
	return sum
}

// forOthers says that the bill is only there to pay other bills with it.
func (i *Invoice) forOthers() bool {
	return slices.ContainsFunc(i.Lines, func(l Line) bool { return l.Kind == "Invoice" })
}
