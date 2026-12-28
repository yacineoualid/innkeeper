// SPDX-License-Identifier: AGPL-3.0-only

// Package whmcstest makes up the database of a host with WHMCS, for tests and
// checks. Nobody of the project has WHMCS (ADR-0059): the tables are those
// that its public documentation names, their columns are the fields that its
// interface for programs documents, and the rest is assumed until reports of
// hosts show how it is.
//
// The sums in it fit together: what clients owe, what they have paid and what
// credit they have.
package whmcstest

import (
	"fmt"
	"io"
	"math/rand"
	"slices"
	"strings"
	"time"
)

// Client is a made-up client.
type Client struct {
	ID                                                   int
	First, Last, Company, Email, Street, City, Post, Tel string
	Country, TaxID, Notes                                string
	Status                                               string
	Credit                                               int64 // in cents
	Since                                                time.Time
}

// Product is something that the host sells.
type Product struct {
	ID              int
	Name, Kind      string // Kind is hostingaccount, reselleraccount, server or other
	Module, Plan    string
	Monthly, Yearly int64
}

// Service is what a client has.
type Service struct {
	ID, Client, Product int
	Domain, User        string
	Cycle               string // Monthly or Annually
	Price               int64
	Next                time.Time
	Status              string
	Gateway             string
}

// Domain is a registered domain.
type Domain struct {
	ID, Client      int
	Name, Registrar string
	Price           int64
	Ends            time.Time
	Status          string
}

// Line is a line of a bill.
type Line struct {
	Kind, Text string
	For        int
	Amount     int64
}

// Invoice is a bill. Its tax comes on top of its lines.
type Invoice struct {
	ID, Client          int
	Number              string
	Date, Due, Paid     time.Time
	Lines               []Line
	Subtotal, Tax       int64
	Credit, Total, Sent int64 // Sent is what came in for it
	Rate                int64 // in hundredths of a percent
	Status, Gateway     string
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
	Version  string // of WHMCS
	Today    time.Time
	Clients  []Client
	Products []Product
	Services []Service
	Domains  []Domain
	Invoices []Invoice
	Tickets  []Ticket
}

const letters = "abcdefghijklmnoprstuvwz"

func word(r *rand.Rand, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.Intn(len(letters))]
	}
	return string(b)
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// MakeUp returns a host with so many clients, and their bills of a year.
func MakeUp(r *rand.Rand, version string, today time.Time, clients int) *Host {
	h := &Host{Version: version, Today: today}
	h.Products = []Product{
		{1, "Small " + word(r, 6), "hostingaccount", "cpanel", word(r, 7), 599, 5990},
		{2, "Large " + word(r, 6), "hostingaccount", "cpanel", word(r, 7), 1499, 14990},
		{3, "Reseller " + word(r, 6), "reselleraccount", "cpanel", word(r, 7), 2999, 29990},
		{4, "Care " + word(r, 6), "other", "", "", 2500, 0},
	}
	for id := 1; id <= clients; id++ {
		c := Client{
			ID: id, First: capital(word(r, 6)), Last: capital(word(r, 7)), Street: capital(word(r, 8)) + " 12", City: capital(word(r, 7)),
			Post: fmt.Sprint(10000 + r.Intn(89999)), Tel: "+49." + fmt.Sprint(1000000+r.Intn(8999999)), Country: "DE", Status: "Active",
			Since: today.AddDate(-1-r.Intn(8), -r.Intn(12), -r.Intn(28)),
		}
		c.Email = strings.ToLower(c.First) + "@" + word(r, 9) + ".com"
		switch r.Intn(6) {
		case 0:
			c.Company, c.TaxID = capital(word(r, 9))+" GmbH", "DE"+fmt.Sprint(100000000+r.Intn(899999999))
		case 1:
			c.Notes = "Call " + word(r, 8) + " first"
		case 2:
			c.Country = "FR"
		}
		if r.Intn(12) == 0 {
			c.Status = "Closed"
		}
		h.Clients = append(h.Clients, c)
		if c.Status == "Active" {
			h.services(r, len(h.Clients)-1)
		}
	}
	slices.SortStableFunc(h.Invoices, func(a, b Invoice) int { return a.Date.Compare(b.Date) })
	for i := range h.Invoices {
		h.Invoices[i].ID = 1000 + i
		if h.Invoices[i].Status == "Paid" {
			h.Invoices[i].Number = fmt.Sprintf("%d-%05d", h.Invoices[i].Date.Year(), i+1)
		}
	}
	return h
}

// services gives a client what they have, with the bills for it.
func (h *Host) services(r *rand.Rand, at int) {
	c := &h.Clients[at]
	for range 1 + r.Intn(3) {
		p := h.Products[r.Intn(len(h.Products))]
		s := Service{
			ID: len(h.Services) + 1, Client: c.ID, Product: p.ID, Domain: word(r, 10) + ".com", User: word(r, 8),
			Cycle: "Monthly", Price: p.Monthly, Status: "Active", Gateway: []string{"stripe", "banktransfer", "paypal"}[r.Intn(3)],
		}
		if p.Yearly > 0 && r.Intn(2) == 0 {
			s.Cycle, s.Price = "Annually", p.Yearly
		}
		if r.Intn(5) == 0 { // somebody who still pays the price of years ago
			s.Price -= 100
		}
		s.Next = h.Today.AddDate(0, 0, 1+r.Intn(27))
		if s.Cycle == "Annually" {
			s.Next = s.Next.AddDate(0, r.Intn(11), 0)
		}
		if r.Intn(9) == 0 {
			s.Status = "Terminated"
		}
		h.Services = append(h.Services, s)
		step := -1
		if s.Cycle == "Annually" {
			step = -12
		}
		for t := s.Next.AddDate(0, step, 0); t.After(h.Today.AddDate(-1, 0, 0)); t = t.AddDate(0, step, 0) {
			h.bill(r, c, s, p, t)
		}
	}
	if r.Intn(2) == 0 {
		d := Domain{
			ID: len(h.Domains) + 1, Client: c.ID, Name: word(r, 11) + []string{".com", ".de", ".net"}[r.Intn(3)],
			Registrar: []string{"enom", "openprovider", "opensrs"}[r.Intn(3)], Price: 1500, Ends: h.Today.AddDate(0, 1+r.Intn(11), 3), Status: "Active",
		}
		h.Domains = append(h.Domains, d)
	}
	if r.Intn(4) == 0 {
		h.Tickets = append(h.Tickets, Ticket{
			ID: len(h.Tickets) + 1, Client: c.ID, Subject: "My " + word(r, 8) + " is gone", Text: "Where is " + word(r, 9) + "?\r\nThe password is '" + word(r, 11) + "'.",
			Answer: "It is \"back\", " + c.First + ".", Status: []string{"Closed", "Answered", "Customer-Reply", "Open"}[r.Intn(4)], Asked: h.Today.AddDate(0, 0, -r.Intn(300)),
		})
	}
}

func (h *Host) bill(r *rand.Rand, c *Client, s Service, p Product, on time.Time) {
	i := Invoice{Client: c.ID, Date: on.AddDate(0, 0, -14), Due: on, Status: "Paid", Gateway: s.Gateway, Rate: 1900}
	if c.Country == "FR" {
		i.Rate = 2000
	}
	i.Lines = []Line{{"Hosting", p.Name + " - " + s.Domain, s.ID, s.Price}}
	if r.Intn(20) == 0 {
		i.Lines = append(i.Lines, Line{"Item", "Moved " + word(r, 7), 0, 4000})
	}
	for _, l := range i.Lines {
		i.Subtotal += l.Amount
	}
	i.Tax = (i.Subtotal*i.Rate + 5000) / 10000
	i.Total = i.Subtotal + i.Tax
	switch k := r.Intn(40); {
	case k == 0:
		i.Status = "Cancelled"
	case k == 1:
		i.Status = "Refunded"
	case on.After(h.Today) || k < 4:
		i.Status = "Unpaid"
	case k == 5: // paid too much, which is a credit now
		c.Credit += 500
		i.Sent = i.Total + 500
	}
	if i.Status == "Paid" {
		i.Paid = on.AddDate(0, 0, -r.Intn(10))
		if i.Sent == 0 {
			i.Sent = i.Total
		}
	}
	h.Invoices = append(h.Invoices, i)
}

// Owed is what a client has to pay, in cents.
func (h *Host) Owed(client int) int64 {
	var sum int64
	for _, i := range h.Invoices {
		if i.Client == client && i.Status == "Unpaid" {
			sum += i.Total
		}
	}
	return sum
}

func money(cents int64) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

func day(t time.Time) string {
	if t.IsZero() {
		return "0000-00-00"
	}
	return t.Format("2006-01-02")
}

func moment(t time.Time) string {
	if t.IsZero() {
		return "0000-00-00 00:00:00"
	}
	return t.Format("2006-01-02 15:04:05")
}

// table is written as mysqldump writes it.
type table struct {
	name    string
	columns string // "name type, name type"
	rows    [][]any
}

// Passwords are kept as bcrypt has them. This one is nobody's.
const passwordHash = "$2y$10$abcdefghijklmnopqrstuuMZt1ZcZ1Q0m3Oe6c1Y5fN1dJ8u8W7rK"

func (h *Host) all() []table {
	t := map[string]*table{}
	var order []string
	add := func(name, columns string) *table {
		t[name] = &table{name: name, columns: columns}
		order = append(order, name)
		return t[name]
	}
	config := add("tblconfiguration", "id int, setting text, value text, created_at timestamp, updated_at timestamp")
	for i, s := range [][2]string{
		{"Version", h.Version + "-release.1"},
		{"CompanyName", "Made-up Hosting"},
		{"TaxEnabled", "on"},
		{"TaxType", "Exclusive"},
		{"SequentialInvoiceNumbering", "on"},
		{"CreateInvoiceDaysBefore", "14"},
		{"SMTPPassword", "b3VyIHNlY3JldCBwYXNzd29yZCBoZXJl"},
	} {
		config.rows = append(config.rows, []any{i + 1, s[0], s[1], "2020-01-01 00:00:00", "2020-01-01 00:00:00"})
	}
	add("tblcurrencies", "id int, code varchar(10), prefix varchar(10), suffix varchar(10), format tinyint, rate decimal(10,5), `default` tinyint").rows = [][]any{{1, "EUR", "€", "", 1, "1.00000", 1}}
	gateways := add("tblpaymentgateways", "id int, gateway text, setting text, value text, `order` int")
	for i, g := range []string{"stripe", "banktransfer", "paypal"} {
		gateways.rows = append(gateways.rows, []any{2*i + 1, g, "name", capital(g), i}, []any{2*i + 2, g, "secretKey", "sk_live_nobodyshouldseethis", i})
	}
	clients := add("tblclients", "id int, uuid varchar(255), firstname text, lastname text, companyname text, email text, address1 text, address2 text, city text, state text, postcode text, country text, phonenumber text, tax_id varchar(128), password text, currency int, defaultgateway text, credit decimal(16,2), taxexempt tinyint, separateinvoices tinyint, disableautocc tinyint, datecreated date, notes text, billingcid int, groupid int, status enum('Active','Inactive','Closed'), language text, email_verified tinyint, created_at timestamp, updated_at timestamp")
	credit := add("tblcredit", "id int, clientid int, admin_id int, date date, description text, amount decimal(16,2), relid int")
	for _, c := range h.Clients {
		clients.rows = append(clients.rows, []any{
			c.ID, fmt.Sprintf("%08x-0000-4000-8000-000000000000", c.ID), c.First, c.Last, c.Company, c.Email, c.Street, "", c.City, "", c.Post, c.Country, c.Tel, c.TaxID, passwordHash,
			1, "", money(c.Credit), 0, 0, 0, day(c.Since), c.Notes, 0, 0, c.Status, "", 1, moment(c.Since), moment(c.Since),
		})
		if c.Credit > 0 {
			credit.rows = append(credit.rows, []any{len(credit.rows) + 1, c.ID, 0, day(h.Today), "Invoice Overpayment", money(c.Credit), 0})
		}
	}
	add("tblproductgroups", "id int, name text, slug varchar(128), hidden tinyint, `order` int").rows = [][]any{{1, "Hosting", "hosting", 0, 0}}
	products := add("tblproducts", "id int, type text, gid int, name text, description text, hidden tinyint, servertype text, configoption1 text, paytype text, tax tinyint, welcomeemail int, retired tinyint")
	pricing := add("tblpricing", "id int, type enum('product','addon','configoptions','domainregister','domaintransfer','domainrenew','domainaddons','usage'), currency int, relid int, msetupfee decimal(16,2), qsetupfee decimal(16,2), ssetupfee decimal(16,2), asetupfee decimal(16,2), bsetupfee decimal(16,2), tsetupfee decimal(16,2), monthly decimal(16,2), quarterly decimal(16,2), semiannually decimal(16,2), annually decimal(16,2), biennially decimal(16,2), triennially decimal(16,2)")
	for _, p := range h.Products {
		products.rows = append(products.rows, []any{p.ID, p.Kind, 1, p.Name, "Good for " + p.Name, 0, p.Module, p.Plan, "recurring", 1, 0, 0})
		yearly := "-1.00"
		if p.Yearly > 0 {
			yearly = money(p.Yearly)
		}
		pricing.rows = append(pricing.rows, []any{p.ID, "product", 1, p.ID, "0.00", "0.00", "0.00", "0.00", "0.00", "0.00", money(p.Monthly), "-1.00", "-1.00", yearly, "-1.00", "-1.00"})
	}
	add("tblservers", "id int, name text, ipaddress text, hostname text, type text, username text, password text, accesshash text, secure text, active int, disabled int").rows = [][]any{{1, "One", "192.0.2.7", "one.host.example", "cpanel", "root", "bm90IGEgcmVhbCBwYXNzd29yZA==", "", "on", 1, 0}}
	hosting := add("tblhosting", "id int, userid int, orderid int, packageid int, server int, regdate date, domain text, paymentmethod text, firstpaymentamount decimal(16,2), amount decimal(16,2), billingcycle text, nextduedate date, nextinvoicedate date, termination_date date, domainstatus enum('Pending','Active','Suspended','Terminated','Cancelled','Fraud','Completed'), username text, password text, notes text, subscriptionid text, promoid int, overideautosuspend tinyint, overidesuspenduntil date, dedicatedip text, assignedips text, qty int") //nolint:misspell // WHMCS calls it packageid
	for _, s := range h.Services {
		hosting.rows = append(hosting.rows, []any{
			s.ID, s.Client, s.ID, s.Product, 1, day(h.Today.AddDate(-1, 0, 0)), s.Domain, s.Gateway, money(s.Price), money(s.Price), s.Cycle, day(s.Next), day(s.Next),
			"0000-00-00", s.Status, s.User, "c2VydmljZSBwYXNzd29yZCBoZXJl", "", "", 0, 0, "0000-00-00", "", "", 1,
		})
	}
	domains := add("tbldomains", "id int, userid int, orderid int, type enum('Register','Transfer'), registrationdate date, domain text, firstpaymentamount decimal(16,2), recurringamount decimal(16,2), registrar text, registrationperiod int, expirydate date, nextduedate date, nextinvoicedate date, paymentmethod text, status varchar(64), dnsmanagement tinyint, emailforwarding tinyint, idprotection tinyint, donotrenew tinyint")
	for _, d := range h.Domains {
		domains.rows = append(domains.rows, []any{
			d.ID, d.Client, 0, "Register", day(d.Ends.AddDate(-1, 0, 0)), d.Name, money(d.Price), money(d.Price), d.Registrar, 1, day(d.Ends), day(d.Ends), day(d.Ends), "banktransfer", d.Status, 0, 0, 1, 0,
		})
	}
	invoices := add("tblinvoices", "id int, userid int, invoicenum text, date date, duedate date, datepaid datetime, last_capture_attempt timestamp, subtotal decimal(16,2), credit decimal(16,2), tax decimal(16,2), tax2 decimal(16,2), total decimal(16,2), taxrate decimal(10,3), taxrate2 decimal(10,3), status text, paymentmethod text, paymethodid int, notes text, created_at timestamp, updated_at timestamp")
	items := add("tblinvoiceitems", "id int, invoiceid int, userid int, type varchar(30), relid int, description text, amount decimal(16,2), taxed int, duedate date, paymentmethod text, notes text")
	accounts := add("tblaccounts", "id int, userid int, currency int, gateway text, date datetime, description text, amountin decimal(16,2), fees decimal(16,2), amountout decimal(16,2), rate decimal(16,5), transid text, invoiceid int, refundid int")
	for _, i := range h.Invoices {
		invoices.rows = append(invoices.rows, []any{
			i.ID, i.Client, i.Number, day(i.Date), day(i.Due), moment(i.Paid), "0000-00-00 00:00:00", money(i.Subtotal), money(i.Credit), money(i.Tax), "0.00", money(i.Total),
			fmt.Sprintf("%d.%02d0", i.Rate/100, i.Rate%100), "0.000", i.Status, i.Gateway, nil, "", moment(i.Date), moment(i.Date),
		})
		for _, l := range i.Lines {
			items.rows = append(items.rows, []any{len(items.rows) + 1, i.ID, i.Client, l.Kind, l.For, l.Text, money(l.Amount), 1, day(i.Due), i.Gateway, ""})
		}
		if i.Sent > 0 {
			accounts.rows = append(accounts.rows, []any{len(accounts.rows) + 1, i.Client, 0, i.Gateway, moment(i.Paid), "Invoice Payment", money(i.Total), "0.30", "0.00", "1.00000", fmt.Sprintf("pi_%024d", i.ID), i.ID, 0})
		}
		if i.Sent > i.Total {
			accounts.rows = append(accounts.rows, []any{len(accounts.rows) + 1, i.Client, 0, i.Gateway, moment(i.Paid), "Overpayment", money(i.Sent - i.Total), "0.00", "0.00", "1.00000", "", 0, 0})
		}
	}
	tickets := add("tbltickets", "id int, tid varchar(128), did int, userid int, contactid int, name text, email text, c text, date datetime, title text, message text, status varchar(64), urgency text, admin text, attachment text, lastreply datetime, flag int")
	replies := add("tblticketreplies", "id int, tid int, userid int, contactid int, name text, email text, date datetime, message text, admin text, attachment text, rating int")
	for _, x := range h.Tickets {
		tickets.rows = append(tickets.rows, []any{x.ID, fmt.Sprintf("ABC-%06d", x.ID), 1, x.Client, 0, "", "", "aBcDeF12", moment(x.Asked), x.Subject, x.Text, x.Status, "Medium", "", "", moment(x.Asked), 0})
		if x.Status != "Open" {
			replies.rows = append(replies.rows, []any{len(replies.rows) + 1, x.ID, 0, 0, "", "", moment(x.Asked.Add(time.Hour)), x.Answer, "Support", "", 0})
		}
	}
	add("mod_"+strings.ToLower(h.Clients[0].Last)+"_things", "id int, secret text").rows = [][]any{{1, "of a module"}}
	out := make([]table, 0, len(order))
	for _, n := range order {
		out = append(out, *t[n])
	}
	return out
}

// Kind says which program wrote the dump.
type Kind int

// Kinds of dumps.
const (
	MySQLDump  Kind = iota // many rows in one INSERT, without the names of columns
	PHPMyAdmin             // with the names of columns, in other places
	OneByOne               // an INSERT for each row, as programs in PHP write them
)

// Write writes the database as a dump.
func (h *Host) Write(w io.Writer, kind Kind) error {
	b := &strings.Builder{}
	b.WriteString("-- MySQL dump 10.13  Distrib 8.0.36, for Linux (x86_64)\n--\n-- Host: localhost    Database: whmcs\n\n/*!40101 SET NAMES utf8mb4 */;\n/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;\n")
	for _, t := range h.all() {
		var names []string
		var lines []string
		for _, c := range split(t.columns) {
			name, kind, _ := strings.Cut(c, " ")
			name = strings.Trim(name, "`")
			names = append(names, "`"+name+"`")
			extra := " NOT NULL"
			if name == "paymethodid" || strings.HasSuffix(name, "_at") {
				extra = " DEFAULT NULL"
			}
			if name == "id" {
				extra = " NOT NULL AUTO_INCREMENT"
			}
			lines = append(lines, "  `"+name+"` "+kind+extra)
		}
		fmt.Fprintf(b, "\nDROP TABLE IF EXISTS `%s`;\nCREATE TABLE `%s` (\n%s,\n  PRIMARY KEY (`id`),\n  KEY `some` (`id`,`%s`)\n) ENGINE=InnoDB AUTO_INCREMENT=9 DEFAULT CHARSET=utf8mb4 COMMENT='it''s; (one)';\n",
			t.name, t.name, strings.Join(lines, ",\n"), strings.Trim(names[1], "`"))
		into := "INSERT INTO `" + t.name + "` "
		if kind == PHPMyAdmin {
			into += "(" + strings.Join(names, ", ") + ") "
		}
		into += "VALUES"
		if kind == PHPMyAdmin {
			into += "\n"
		} else {
			into += " "
		}
		for n, row := range t.rows {
			switch {
			case n == 0 || kind == OneByOne || n%500 == 0:
				if n > 0 && kind != OneByOne {
					b.WriteString(";\n")
				}
				b.WriteString(into)
			case kind == PHPMyAdmin:
				b.WriteString(",\n")
			default:
				b.WriteString(",")
			}
			b.WriteString("(")
			for i, v := range row {
				if i > 0 {
					b.WriteString(",")
				}
				switch v := v.(type) {
				case nil:
					b.WriteString("NULL")
				case int:
					fmt.Fprint(b, v)
				case string:
					if kind != MySQLDump || !decimal(v) {
						b.WriteString(quote(v))
					} else {
						b.WriteString(v)
					}
				}
			}
			b.WriteString(")")
			if kind == OneByOne {
				b.WriteString(";\n")
			}
		}
		if len(t.rows) > 0 && kind != OneByOne {
			b.WriteString(";\n")
		}
		if b.Len() > 1<<20 {
			if _, err := io.WriteString(w, b.String()); err != nil {
				return err
			}
			b.Reset()
		}
	}
	b.WriteString("\nDELIMITER ;;\nCREATE TRIGGER nothing BEFORE INSERT ON tblclients FOR EACH ROW BEGIN SET NEW.notes = ';'; END ;;\nDELIMITER ;\n-- Dump completed\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func decimal(v string) bool {
	return v != "" && strings.Count(v, ".") == 1 && strings.Trim(v, "0123456789.-") == ""
}

func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`, "\n", `\n`, "\r", `\r`, `"`, `\"`).Replace(v) + "'"
}

// split cuts a list at commas outside brackets.
func split(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, c := range s {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

// Names returns every name and secret in the database. None of it may be in a
// report of the form.
func (h *Host) Names() []string {
	out := []string{"Made-up Hosting", "sk_live_nobodyshouldseethis", "b3VyIHNlY3JldCBwYXNzd29yZCBoZXJl", passwordHash, "192.0.2.7", "one.host.example"}
	for _, c := range h.Clients {
		out = append(out, c.First, c.Last, c.Company, c.Email, c.Street, c.City, c.Post, c.Tel, c.TaxID, c.Notes)
	}
	for _, p := range h.Products {
		out = append(out, p.Name, p.Plan)
	}
	for _, s := range h.Services {
		out = append(out, s.Domain, s.User)
	}
	for _, d := range h.Domains {
		out = append(out, d.Name)
	}
	for _, t := range h.Tickets {
		out = append(out, t.Subject, t.Text, t.Answer)
	}
	return out
}
