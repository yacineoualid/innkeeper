// SPDX-License-Identifier: AGPL-3.0-only

package whmcstest

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}

func percent(rate int64) string { return fmt.Sprintf("%d.%03d", rate/1000, rate%1000) }

func on(b bool) string {
	if b {
		return "on"
	}
	return ""
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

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
	var out []*table
	add := func(name, columns string, rows ...[]any) *table {
		out = append(out, &table{name, columns, rows})
		return out[len(out)-1]
	}
	taxes := "Exclusive"
	if h.Rules.Inclusive {
		taxes = "Inclusive"
	}
	config := add("tblconfiguration", "id int, setting text, value text, created_at timestamp, updated_at timestamp")
	for i, s := range [][2]string{
		{"Version", h.Version + "-release.1"},
		{"CompanyName", "Made-up Hosting"},
		{"TaxEnabled", "on"},
		{"TaxType", taxes},
		{"TaxDomains", on(h.Rules.TaxDomains)},
		{"TaxBillableItems", on(h.Rules.TaxItems)},
		{"TaxL2Compound", on(h.Rules.Compound)},
		{"SequentialInvoiceNumbering", "on"},
		{"CreateInvoiceDaysBefore", fmt.Sprint(h.Rules.Lead)},
		{"CreateDomainInvoiceDaysBefore", fmt.Sprint(h.Rules.DomainLead)},
		{"ContinuousInvoiceGeneration", on(h.Rules.Continuous)},
		{"SMTPPassword", "b3VyIHNlY3JldCBwYXNzd29yZCBoZXJl"},
	} {
		config.rows = append(config.rows, []any{i + 1, s[0], s[1], "2020-01-01 00:00:00", "2020-01-01 00:00:00"})
	}
	currencies := add("tblcurrencies", "id int, code varchar(10), prefix varchar(10), suffix varchar(10), format tinyint, rate decimal(10,5), `default` tinyint")
	for i, c := range h.Currencies {
		currencies.rows = append(currencies.rows, []any{c.ID, c.Code, "€", "", 1, "1.00000", bit(i == 0)})
	}
	taxed := add("tbltax", "id int, level int, name text, state text, country text, taxrate decimal(10,3)")
	for i, x := range h.Taxes {
		taxed.rows = append(taxed.rows, []any{i + 1, x.Level, x.Name, x.State, x.Country, percent(x.Rate)})
	}
	groups := add("tblclientgroups", "id int, groupname varchar(45), groupcolour varchar(45), discountpercent decimal(10,2), susptermexempt text, separateinvoices text")
	for _, g := range h.Groups {
		groups.rows = append(groups.rows, []any{g.ID, g.Name, "#28C99B", money(g.Discount), "", on(g.Separate)})
	}
	gateways := add("tblpaymentgateways", "id int, gateway text, setting text, value text, `order` int")
	for i, g := range []string{"stripe", "banktransfer", "paypal"} {
		gateways.rows = append(gateways.rows, []any{2*i + 1, g, "name", capital(g), i}, []any{2*i + 2, g, "secretKey", "sk_live_nobodyshouldseethis", i})
	}
	clients := add("tblclients", "id int, uuid varchar(255), firstname text, lastname text, companyname text, email text, address1 text, address2 text, city text, state text, postcode text, country text, phonenumber text, tax_id varchar(128), password text, currency int, defaultgateway text, credit decimal(16,2), taxexempt tinyint, separateinvoices tinyint, disableautocc tinyint, datecreated date, notes text, billingcid int, groupid int, status enum('Active','Inactive','Closed'), language text, email_verified tinyint, created_at timestamp, updated_at timestamp")
	contacts := add("tblcontacts", "id int, userid int, firstname text, lastname text, companyname text, email text, address1 text, city text, state text, postcode text, country text, phonenumber text, domainemails tinyint, generalemails tinyint, invoiceemails tinyint, productemails tinyint, supportemails tinyint")
	users := add("tblusers", "id int, first_name varchar(255), last_name varchar(255), email varchar(255), password varchar(255), created_at timestamp")
	theirs := add("tblusers_clients", "id int, auth_user_id int, client_id int, owner tinyint, permissions text, created_at timestamp")
	for _, c := range h.Clients {
		clients.rows = append(clients.rows, []any{
			c.ID, fmt.Sprintf("%08x-0000-4000-8000-000000000000", c.ID), c.First, c.Last, c.Company, c.Email, c.Street, "", c.City, c.State, c.Post, c.Country, c.Tel, c.TaxID, passwordHash,
			c.Currency, "", money(c.Credit), bit(c.Exempt), bit(c.Separate), 0, day(c.Since), c.Notes, 0, c.Group, c.Status, "", 1, moment(c.Since), moment(c.Since),
		})
		users.rows = append(users.rows, []any{c.ID, c.First, c.Last, c.Email, passwordHash, moment(c.Since)})
		theirs.rows = append(theirs.rows, []any{c.ID, c.ID, c.ID, 1, "", moment(c.Since)})
		if c.Contact != "" {
			contacts.rows = append(contacts.rows, []any{len(contacts.rows) + 1, c.ID, "", c.Last, "", c.Contact, "", "", "", "", c.Country, "", 0, 0, 1, 0, 0})
		}
	}
	credit := add("tblcredit", "id int, clientid int, admin_id int, date date, description text, amount decimal(16,2), relid int")
	for i, x := range h.Credits {
		credit.rows = append(credit.rows, []any{i + 1, x.Client, 0, day(x.On), x.Text, money(x.Amount), 0})
	}
	add("tblproductgroups", "id int, name text, slug varchar(128), hidden tinyint, `order` int", []any{1, "Hosting", "hosting", 0, 0})
	products := add("tblproducts", "id int, type text, gid int, name text, description text, hidden tinyint, servertype text, configoption1 text, paytype text, tax tinyint, welcomeemail int, retired tinyint, recurringcycles int")
	pricing := add("tblpricing", "id int, type enum('product','addon','configoptions','domainregister','domaintransfer','domainrenew','domainaddons','usage'), currency int, relid int, msetupfee decimal(16,2), qsetupfee decimal(16,2), ssetupfee decimal(16,2), asetupfee decimal(16,2), bsetupfee decimal(16,2), tsetupfee decimal(16,2), monthly decimal(16,2), quarterly decimal(16,2), semiannually decimal(16,2), annually decimal(16,2), biennially decimal(16,2), triennially decimal(16,2)")
	for _, p := range h.Products {
		products.rows = append(products.rows, []any{p.ID, p.Kind, 1, p.Name, "Good for " + p.Name, 0, p.Module, p.Plan, "recurring", bit(p.Taxed), 0, 0, 0})
		for _, c := range h.Currencies {
			more := int64(c.ID - 1)
			yearly := "-1.00"
			if p.Yearly > 0 {
				yearly = money(p.Yearly + more*(p.Yearly/10))
			}
			pricing.rows = append(pricing.rows, []any{len(pricing.rows) + 1, "product", c.ID, p.ID, money(p.Setup), "0.00", "0.00", "0.00", "0.00", "0.00", money(p.Monthly + more*(p.Monthly/10)), "-1.00", "-1.00", yearly, "-1.00", "-1.00"})
		}
	}
	add("tblservers", "id int, name text, ipaddress text, hostname text, type text, username text, password text, accesshash text, secure text, active int, disabled int", []any{1, "One", "192.0.2.7", "one.host.example", "cpanel", "root", "bm90IGEgcmVhbCBwYXNzd29yZA==", "", "on", 1, 0})
	hosting := add("tblhosting", "id int, userid int, orderid int, packageid int, server int, regdate date, domain text, paymentmethod text, firstpaymentamount decimal(16,2), amount decimal(16,2), billingcycle text, nextduedate date, nextinvoicedate date, termination_date date, domainstatus enum('Pending','Active','Suspended','Terminated','Cancelled','Fraud','Completed'), username text, password text, notes text, subscriptionid text, promoid int, overideautosuspend tinyint, overidesuspenduntil date, dedicatedip text, assignedips text, qty int") //nolint:misspell // WHMCS calls it packageid
	ends := add("tblcancelrequests", "id int, date datetime, relid int, reason text, type text, created_at timestamp, updated_at timestamp")
	for _, s := range h.Services {
		hosting.rows = append(hosting.rows, []any{
			s.ID, s.Client, s.ID, s.Product, 1, day(s.Since), s.Domain, s.Gateway, money(s.Price), money(s.Price), s.Cycle, day(s.Next), day(h.nextInvoice(s.Next, s.NextInvoice)),
			"0000-00-00", s.Status, s.User, "c2VydmljZSBwYXNzd29yZCBoZXJl", "", "", 0, 0, "0000-00-00", "", "", 1,
		})
		if s.Ends {
			ends.rows = append(ends.rows, []any{len(ends.rows) + 1, moment(h.Today), s.ID, "Client Requested", "End of Billing Period", moment(h.Today), moment(h.Today)})
		}
	}
	extras := add("tblhostingaddons", "id int, orderid int, hostingid int, addonid int, userid int, server int, name text, qty int, setupfee decimal(16,2), recurring decimal(16,2), billingcycle text, tax text, status enum('Pending','Active','Suspended','Terminated','Cancelled','Fraud','Completed'), regdate date, nextduedate date, nextinvoicedate date, termination_date date, paymentmethod text, notes text")
	for _, x := range h.Extras {
		extras.rows = append(extras.rows, []any{x.ID, 0, x.Service, 0, x.Client, 0, x.Name, 1, "0.00", money(x.Price), x.Cycle, on(x.Taxed), x.Status, day(x.Since), day(x.Next), day(h.nextInvoice(x.Next, x.NextInvoice)), "0000-00-00", x.Gateway, ""})
	}
	domains := add("tbldomains", "id int, userid int, orderid int, type enum('Register','Transfer'), registrationdate date, domain text, firstpaymentamount decimal(16,2), recurringamount decimal(16,2), registrar text, registrationperiod int, expirydate date, nextduedate date, nextinvoicedate date, paymentmethod text, status varchar(64), dnsmanagement tinyint, emailforwarding tinyint, idprotection tinyint, donotrenew tinyint")
	for _, d := range h.Domains {
		domains.rows = append(domains.rows, []any{
			d.ID, d.Client, 0, "Register", day(d.Since), d.Name, money(d.Price), money(d.Price), d.Registrar, d.Years, day(d.Ends), day(d.Ends), day(h.nextInvoice(d.Ends, d.NextInvoice)), d.Gateway, d.Status, 0, 0, 1, bit(d.Leave),
		})
	}
	work := add("tblbillableitems", "id int, userid int, description text, hours decimal(5,1), amount decimal(16,2), recur int, recurcycle text, recurfor int, invoiceaction int, duedate date, invoicecount int")
	for _, i := range h.Items {
		unit := i.Unit
		if unit == "" {
			unit = "0"
		}
		work.rows = append(work.rows, []any{i.ID, i.Client, i.Text, "1.0", money(i.Amount), i.Every, unit, i.Times, i.Action, day(i.On), i.Billed})
	}
	invoices := add("tblinvoices", "id int, userid int, invoicenum text, date date, duedate date, datepaid datetime, last_capture_attempt timestamp, subtotal decimal(16,2), credit decimal(16,2), tax decimal(16,2), tax2 decimal(16,2), total decimal(16,2), taxrate decimal(10,3), taxrate2 decimal(10,3), status text, paymentmethod text, paymethodid int, notes text, created_at timestamp, updated_at timestamp")
	items := add("tblinvoiceitems", "id int, invoiceid int, userid int, type varchar(30), relid int, description text, amount decimal(16,2), taxed int, duedate date, paymentmethod text, notes text")
	for _, i := range h.Invoices {
		invoices.rows = append(invoices.rows, []any{
			i.ID, i.Client, i.Number, day(i.Date), day(i.Due), moment(i.Paid), "0000-00-00 00:00:00", money(i.Subtotal), money(i.Credit), money(i.Tax), money(i.Tax2), money(i.Total),
			percent(i.Rate), percent(i.Rate2), i.Status, i.Gateway, nil, "", moment(i.Date), moment(i.Date),
		})
		for _, l := range i.Lines {
			items.rows = append(items.rows, []any{len(items.rows) + 1, i.ID, i.Client, l.Kind, l.For, l.Text, money(l.Amount), bit(l.Taxed), day(l.Due), i.Gateway, ""})
		}
	}
	accounts := add("tblaccounts", "id int, userid int, currency int, gateway text, date datetime, description text, amountin decimal(16,2), fees decimal(16,2), amountout decimal(16,2), rate decimal(16,5), transid text, invoiceid int, refundid int")
	for i, x := range h.Money {
		accounts.rows = append(accounts.rows, []any{i + 1, x.Client, 0, x.Gateway, moment(x.On), x.Text, money(x.In), "0.30", money(x.Out), "1.00000", fmt.Sprintf("pi_%024d", i), x.Invoice, 0})
	}
	tickets := add("tbltickets", "id int, tid varchar(128), did int, userid int, contactid int, name text, email text, c text, date datetime, title text, message text, status varchar(64), urgency text, admin text, attachment text, lastreply datetime, flag int")
	replies := add("tblticketreplies", "id int, tid int, userid int, contactid int, name text, email text, date datetime, message text, admin text, attachment text, rating int")
	for _, x := range h.Tickets {
		tickets.rows = append(tickets.rows, []any{x.ID, fmt.Sprintf("ABC-%06d", x.ID), 1, x.Client, 0, "", "", "aBcDeF12", moment(x.Asked), x.Subject, x.Text, x.Status, "Medium", "", "", moment(x.Asked), 0})
		if x.Status != "Open" {
			replies.rows = append(replies.rows, []any{len(replies.rows) + 1, x.ID, 0, 0, "", "", moment(x.Asked.Add(time.Hour)), x.Answer, "Support", "", 0})
		}
	}
	add("mod_"+strings.ToLower(h.Clients[0].Last)+"_things", "id int, secret text", []any{1, "of a module"})
	// The programs write tables by their names, so lines come before their bills.
	slices.SortStableFunc(out, func(a, b *table) int { return cmp.Compare(a.name, b.name) })
	all := make([]table, 0, len(out))
	for _, t := range out {
		all = append(all, *t)
	}
	return all
}

// nextInvoice is the date that only moves by itself if bills go on all the time.
func (h *Host) nextInvoice(next, nextInvoice time.Time) time.Time {
	if h.Rules.Continuous {
		return nextInvoice
	}
	return next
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
	if kind == PHPMyAdmin {
		fmt.Fprintf(b, "-- phpMyAdmin SQL Dump\n-- version 5.2.1\n--\n-- Generation Time: %s\n", h.Today.Format("Jan 02, 2006 at 03:04 PM"))
	}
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
	b.WriteString("\nDELIMITER ;;\nCREATE TRIGGER nothing BEFORE INSERT ON tblclients FOR EACH ROW BEGIN SET NEW.notes = ';'; END ;;\nDELIMITER ;\n")
	if kind == MySQLDump {
		fmt.Fprintf(b, "-- Dump completed on %s\n", h.Today.Format("2006-01-02 15:04:05"))
	}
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
		out = append(out, c.First, c.Last, c.Company, c.Email, c.Street, c.City, c.Post, c.Tel, c.TaxID, c.Notes, c.Contact)
	}
	for _, p := range h.Products {
		out = append(out, p.Name, p.Plan)
	}
	for _, g := range h.Groups {
		out = append(out, g.Name)
	}
	for _, s := range h.Services {
		out = append(out, s.Domain, s.User)
	}
	for _, x := range h.Extras {
		out = append(out, x.Name)
	}
	for _, i := range h.Items {
		out = append(out, i.Text)
	}
	for _, d := range h.Domains {
		out = append(out, d.Name)
	}
	for _, t := range h.Tickets {
		out = append(out, t.Subject, t.Text, t.Answer)
	}
	return out
}
