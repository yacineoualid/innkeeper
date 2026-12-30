// SPDX-License-Identifier: AGPL-3.0-only

package whmcs_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

func book(t testing.TB, h *whmcstest.Host, kind whmcstest.Kind) *whmcs.Book {
	t.Helper()
	b, err := whmcs.ReadBook(bytes.NewReader(dump(t, h, kind)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func cents(t testing.TB, a whmcs.Amount) int64 {
	t.Helper()
	n, whole := a.Cents()
	if !whole {
		t.Errorf("%s has a part of a cent", a)
	}
	return n
}

// TestSums compares what the reader works out with what the made-up host knows, and with what
// then happens there in a year.
func TestSums(t *testing.T) {
	usual := whmcstest.Rules{Lead: 14, DomainLead: 14, PerLine: true, TaxDomains: true, TaxItems: true}
	// More of them, and larger ones, by hand: IK_WHMCS_FROM=1000 IK_WHMCS_CLIENTS=400.
	clients, n := 150, int64(0)
	if s := os.Getenv("IK_WHMCS_CLIENTS"); s != "" {
		clients, _ = strconv.Atoi(s)
	}
	if s := os.Getenv("IK_WHMCS_FROM"); s != "" {
		n, _ = strconv.ParseInt(s, 10, 64)
	}
	for _, version := range []string{"8.13.1", "9.0.11", "9.1.3"} {
		for name, change := range map[string]func(*whmcstest.Rules){
			"usual":                        func(*whmcstest.Rules) {},
			"taxes in the prices":          func(r *whmcstest.Rules) { r.Inclusive = true },
			"taxes for the bill":           func(r *whmcstest.Rules) { r.PerLine = false },
			"in the prices, for the bill":  func(r *whmcstest.Rules) { r.Inclusive, r.PerLine = true, false },
			"a tax on the tax":             func(r *whmcstest.Rules) { r.Compound = true },
			"bills go on":                  func(r *whmcstest.Rules) { r.Continuous = true },
			"domains earlier, and untaxed": func(r *whmcstest.Rules) { r.DomainLead, r.TaxDomains, r.Lead = 40, false, 7 },
		} {
			n++
			t.Run(version+", "+name, func(t *testing.T) {
				t.Parallel()
				rules := usual
				rules.CreditBeside = version >= "9"
				change(&rules)
				day := time.Date(2026, time.Month(1+n%12), 28, 0, 0, 0, 0, time.UTC)
				h := whmcstest.With(rand.New(rand.NewSource(n)), version, day, clients, rules) //nolint:gosec // made up
				b := book(t, h, whmcstest.Kind(n%3))
				if b.Version != version || len(b.Missing) > 0 || len(b.Unknown) > 0 || len(b.Clients) != clients {
					t.Fatalf("version %s, missing %v, unknown %v, %d clients", b.Version, b.Missing, b.Unknown, len(b.Clients))
				}
				if whmcstest.Kind(n%3) != whmcstest.OneByOne && (!b.Day.Equal(day) || b.Guessed) {
					t.Fatalf("it is of %s, and not of %s", b.Day, day)
				}
				b.Day = day
				f := b.Find()
				for what, x := range map[string]whmcs.Test{"bills": f.Bills, "paid": f.Paid, "credit": f.Credit, "again": f.Again, "days": f.Days} {
					if x.Good != x.All || x.All < 50 {
						t.Errorf("%s: %d of %d, such as %+v", what, x.Good, x.All, x.Odd[:min(3, len(x.Odd))])
					}
				}
				if !f.Last.Agrees(99) {
					t.Errorf("the last bill: %d of %d, such as %+v", f.Last.Good, f.Last.All, f.Last.Odd[:min(3, len(f.Last.Odd))])
				}
				if w := f.Way; !f.Known || w.Inclusive != rules.Inclusive || w.Compound != rules.Compound || w.PerLine != rules.PerLine || w.Continuous != rules.Continuous || len(w.Against) > 0 {
					t.Fatalf("it reckons as %+v, known: %v", f.Way, f.Known)
				}
				future := h.Future()
				sums := map[int64]whmcs.Sum{}
				for _, s := range b.Sums(f) {
					sums[s.Client] = s
				}
				year, wrong := b.Year(f.Way), 0
				var owed, credit, coming int64
				for _, c := range h.Clients {
					id := int64(c.ID)
					s := sums[id]
					owed, credit, coming = owed+h.Owed(c.ID), credit+c.Credit, coming+future[c.ID]
					if cents(t, s.Owed) != h.Owed(c.ID) || cents(t, s.Credit) != c.Credit || cents(t, s.Year) != future[c.ID] {
						if wrong++; wrong < 4 {
							t.Errorf("client %d owes %s, has %s, and gets %s, and not %d, %d and %d: %s", id, s.Owed, s.Credit, s.Year, h.Owed(c.ID), c.Credit, future[c.ID], told(h, year[id], c.ID))
						}
					}
				}
				if wrong > 0 || owed == 0 || credit == 0 || coming == 0 {
					t.Errorf("%d clients are wrong; all owe %d, have %d and get %d", wrong, owed, credit, coming)
				}
			})
		}
	}
}

func told(h *whmcstest.Host, year []whmcs.Coming, client int) string {
	var out bytes.Buffer
	for _, c := range year {
		fmt.Fprintf(&out, "\n  %s %s %+v", c.Due.Format(time.DateOnly), c.Gross, c.Lines)
	}
	for _, s := range h.Services {
		if s.Client == client {
			fmt.Fprintf(&out, "\n  has %+v", s)
		}
	}
	for _, s := range h.Extras {
		if s.Client == client {
			fmt.Fprintf(&out, "\n  has %+v", s)
		}
	}
	for _, s := range h.Domains {
		if s.Client == client {
			fmt.Fprintf(&out, "\n  has %+v", s)
		}
	}
	for _, s := range h.Items {
		if s.Client == client {
			fmt.Fprintf(&out, "\n  has %+v", s)
		}
	}
	return out.String()
}

func usualHost(seed int64, clients int) *whmcstest.Host {
	return whmcstest.MakeUp(rand.New(rand.NewSource(seed)), "8.13.1", today, clients) //nolint:gosec // made up
}

func read(t testing.TB, sql string) *whmcs.Book {
	t.Helper()
	b, err := whmcs.ReadBook(strings.NewReader(sql))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestWhatWeDoNotUnderstand: where this program does not know how the host's WHMCS reckons, it says
// so, and gives no sum of what comes.
func TestWhatWeDoNotUnderstand(t *testing.T) {
	h := usualHost(3, 150)
	whole := string(dump(t, h, whmcstest.PHPMyAdmin))
	year := func(b *whmcs.Book, f *whmcs.Findings) (sum whmcs.Amount) {
		for _, s := range b.Sums(f) {
			sum += s.Year
		}
		return sum
	}
	b := read(t, whole)
	f := b.Find()
	coming := year(b, f)
	if !f.Known || coming == 0 {
		t.Fatalf("known: %v, %s come", f.Known, coming)
	}

	// The setting says that taxes are in the prices, and the bills say that they are not.
	b = read(t, strings.Replace(whole, "'TaxType','Exclusive'", "'TaxType','Inclusive'", 1))
	if f = b.Find(); !f.Known || f.Way.Inclusive || len(f.Way.Against) != 1 || year(b, f) != coming {
		t.Errorf("with a setting that is wrong: %+v, known: %v, %s come", f.Way, f.Known, year(b, f))
	}
	b = read(t, strings.Replace(whole, "'TaxType','Exclusive'", "'Taxes','Exclusive'", 1))
	if f = b.Find(); !f.Known || f.Way.Inclusive || year(b, f) != coming {
		t.Errorf("without the setting: %+v, known: %v, %s come", f.Way, f.Known, year(b, f))
	}

	// Taxes that nobody can work out: each of them is a cent too low.
	b = read(t, whole)
	n := 0
	for _, i := range b.Invoices {
		if i.Tax > 0 {
			i.Tax, i.Total = i.Tax-100, i.Total-100
			n++
		}
	}
	if f = b.Find(); n < 100 || f.Known || f.Again.Good == f.Again.All || len(f.Again.Odd) == 0 || year(b, f) != 0 {
		t.Errorf("with %d other taxes: known: %v, %d of %d again, %s come", n, f.Known, f.Again.Good, f.Again.All, year(b, f))
	}
	owed := false
	for _, s := range b.Sums(f) {
		owed = owed || s.Owed > 0
	}
	if !owed {
		t.Error("what is owed does not need that, and is not there")
	}

	// A table is not in the dump, and a column has another name.
	cut := func(sql, table string) string {
		from := strings.Index(sql, "\nDROP TABLE IF EXISTS `"+table+"`")
		to := strings.Index(sql[from+1:], "\nDROP TABLE")
		if to < 0 {
			to = strings.Index(sql[from+1:], "\nDELIMITER")
		}
		return sql[:from] + sql[from+1+to:]
	}
	for sql, want := range map[string]string{
		cut(whole, "tblhostingaddons"):                            "the table tblhostingaddons",
		strings.ReplaceAll(whole, "`donotrenew`", "`neveragain`"): "the column donotrenew of tbldomains",
	} {
		b = read(t, sql)
		if f = b.Find(); f.Known || len(b.NoSums()) != 1 || b.NoSums()[0].String() != want || year(b, f) != 0 {
			t.Errorf("missing %v, and not %s; known: %v", b.NoSums(), want, f.Known)
		}
	}
	if b = read(t, cut(whole, "tblcontacts")); len(b.Missing) != 1 || len(b.NoSums()) != 0 || !b.Find().Known {
		t.Errorf("without contacts: %v", b.Missing)
	}

	// Until version 8, clients signed in themselves.
	for version, missing := range map[string]int{"7.10.2": 0, "8.13.1": 1} {
		if b = read(t, strings.Replace(cut(whole, "tblusers_clients"), "8.13.1", version, 1)); len(b.Missing) != missing {
			t.Errorf("version %s without a table for people: %v", version, b.Missing)
		}
	}

	// Words that are new to us.
	sql := strings.Replace(whole, "'Unpaid'", "'Halfpaid'", 1)
	sql = strings.Replace(sql, "'Hosting',", "'Rocket',", 1)
	sql = strings.Replace(sql, "'Monthly'", "'Fortnightly'", 1)
	b = read(t, sql)
	for _, w := range []string{"status of a bill: Halfpaid", "kind of a line: Rocket", "cycle: Fortnightly"} {
		if b.Unknown[w] != 1 {
			t.Errorf("no word of %q in %v", w, b.Unknown)
		}
	}
	if _, err := whmcs.ReadBook(strings.NewReader("CREATE TABLE wp_posts (id int); INSERT INTO wp_posts VALUES (1);")); !errors.Is(err, whmcs.ErrFormat) {
		t.Errorf("the database of another program: %v", err)
	}
}

// TestStuck: what clients have and WHMCS does not bill any more.
func TestStuck(t *testing.T) {
	//nolint:misspell // WHMCS calls it packageid
	const tables = `CREATE TABLE tblconfiguration (setting text, value text); INSERT INTO tblconfiguration VALUES ('Version','8.13.1-release.1');
		CREATE TABLE tblclients (id int, currency int); INSERT INTO tblclients VALUES (1,1),(2,1);
		CREATE TABLE tblproducts (id int, name text); INSERT INTO tblproducts VALUES (1,'Small');
		CREATE TABLE tblhosting (id int, userid int, packageid int, amount text, billingcycle text, nextduedate date, nextinvoicedate date, domainstatus text);
		CREATE TABLE tblinvoices (id int, userid int, date date, duedate date, status text, total text, subtotal text);
		CREATE TABLE tblinvoiceitems (invoiceid int, type text, relid int, amount text, taxed int, duedate date);
		CREATE TABLE tblbillableitems (id int, userid int, amount text, invoiceaction int, invoicecount int);
		CREATE TABLE tblcancelrequests (relid int, type text); INSERT INTO tblcancelrequests VALUES (9,'Immediate');
		CREATE TABLE tblaccounts (invoiceid int, date datetime); INSERT INTO tblaccounts VALUES (0,'2026-12-20 10:00:00');
	`
	service := func(id int, cycle, due, status string) string {
		return fmt.Sprintf("INSERT INTO tblhosting VALUES (%d,1,1,'5.00','%s','%s','%s','%s');", id, cycle, due, due, status)
	}
	bill := func(id, service int, due, status string) string {
		return fmt.Sprintf("INSERT INTO tblinvoices VALUES (%d,1,'2026-12-01','%s','%s','5.00','5.00'); INSERT INTO tblinvoiceitems VALUES (%d,'Hosting',%d,'5.00',0,'%s');", id, due, status, id, service, due)
	}
	const goesOn = "INSERT INTO tblconfiguration VALUES ('ContinuousInvoiceGeneration','on');"
	// two has two dates: when it is due, and when it is billed next.
	two := func(due, invoice string) string {
		return fmt.Sprintf("INSERT INTO tblhosting VALUES (1,1,1,'5.00','Monthly','%s','%s','Active');", due, invoice)
	}
	for name, c := range map[string]struct{ sql, first, stuck string }{
		"bills go on":            {goesOn + two("2026-12-05", "2027-02-05"), "2027-02-05", ""},
		"they do not":            {two("2026-12-05", "2027-02-05"), "2026-12-05", ""},
		"on, after a paid one":   {goesOn + two("2027-01-05", "2027-01-05") + bill(1, 1, "2027-01-05", "Paid"), "2027-02-05", ""},
		"on, and long ago paid":  {goesOn + two("2026-06-05", "2026-06-05") + bill(1, 1, "2026-06-05", "Paid"), "2026-07-05", "it was due on 2026-07-05, and there is no bill"},
		"on, and at rest for it": {goesOn + strings.Replace(two("2027-01-05", "2027-01-05"), "Active", "Suspended", 1), "2027-01-05", ""},
		"usual":                  {service(1, "Monthly", "2027-01-05", "Active"), "2027-01-05", ""},
		"billed already":         {service(1, "Monthly", "2027-01-05", "Active") + bill(1, 1, "2027-01-05", "Unpaid"), "2027-02-05", ""},
		"suspended for a bill":   {service(1, "Monthly", "2026-12-05", "Suspended") + bill(1, 1, "2026-12-05", "Unpaid"), "2027-01-05", ""},
		"suspended for spam":     {service(1, "Monthly", "2027-01-05", "Suspended"), "2027-01-05", "it is suspended, and not for a bill"},
		"its bill cancelled":     {service(1, "Monthly", "2027-01-05", "Active") + bill(1, 1, "2027-01-05", "Cancelled"), "2027-01-05", "its bill for 2027-01-05 is cancelled or refunded"},
		"paid, and not moved":    {service(1, "Monthly", "2026-12-05", "Active") + bill(1, 1, "2026-12-05", "Paid"), "2026-12-05", "its bill for 2026-12-05 is paid, and the date has not moved"},
		"long ago":               {service(1, "Annually", "2025-03-01", "Active"), "2025-03-01", "it was due on 2025-03-01, and there is no bill"},
		"no date":                {service(1, "Annually", "0000-00-00", "Active"), "", "it has no next due date"},
		"once, and billed":       {service(1, "One Time", "0000-00-00", "Active"), "-", ""},
		"free":                   {service(1, "Free Account", "0000-00-00", "Active"), "-", ""},
		"over":                   {service(1, "Monthly", "2027-01-05", "Terminated"), "-", ""},
		"to be ended":            {service(9, "Monthly", "2027-01-05", "Active"), "-", ""},
		"by hand":                {"INSERT INTO tblbillableitems VALUES (1,1,'7.00',0,0);", "", "it waits for somebody to bill it"},
		"with the next":          {"INSERT INTO tblbillableitems VALUES (1,1,'7.00',2,0);", "", "it waits for the client's next bill, and there is nothing else to bill"},
		"was billed":             {"INSERT INTO tblbillableitems VALUES (1,1,'7.00',1,1);", "-", ""},
	} {
		b := read(t, tables+c.sql)
		if !b.Day.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)) || !b.Guessed {
			t.Fatalf("a dump that does not say when it was made is of %s", b.Day)
		}
		got := b.Renewals()
		if c.first == "-" {
			if len(got) != 0 {
				t.Errorf("%s: %+v", name, got)
			}
			continue
		}
		if len(got) != 1 {
			t.Errorf("%s: %+v", name, got)
			continue
		}
		first := ""
		if !got[0].First.IsZero() {
			first = got[0].First.Format(time.DateOnly)
		}
		if first != c.first || got[0].Stuck != c.stuck {
			t.Errorf("%s: from %q, stuck: %q", name, first, got[0].Stuck)
		}
	}
}

// TestApart: what is billed on another day is on another bill, and its taxes are rounded apart.
func TestApart(t *testing.T) {
	day := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	b := &whmcs.Book{
		Day: day.AddDate(0, 0, -20), Settings: map[string]string{"TaxEnabled": "on", "TaxDomains": "on"}, Taxes: []whmcs.TaxRule{{Level: 1, Country: "DE", Rate: 19_000}},
		Clients:  map[int64]*whmcs.Client{1: {ID: 1, Status: "Active", Country: "DE"}},
		Products: map[int64]*whmcs.Product{1: {ID: 1, Taxed: true}},
		Services: []*whmcs.Service{{ID: 1, Client: 1, Product: 1, Status: "Active", Cycle: "Biennially", Amount: 100_200, NextDue: day}},
		Domains:  []*whmcs.Domain{{ID: 1, Client: 1, Status: "Active", Years: 2, Amount: 100_200, NextDue: day}},
	}
	for lead, want := range map[int][]string{14: {"23.85"}, 30: {"11.92", "11.92"}} {
		var got []string
		for _, c := range b.Year(whmcs.Way{Lead: 14, DomainLead: lead})[1] {
			got = append(got, c.Gross.String())
		}
		if !slices.Equal(got, want) {
			t.Errorf("with domains %d days before: %v, and not %v", lead, got, want)
		}
	}
}

// TestSmallThings has one client, and what the made-up host does not come across.
func TestSmallThings(t *testing.T) {
	//nolint:misspell // WHMCS calls it packageid
	const tables = `CREATE TABLE tblconfiguration (setting text, value text); INSERT INTO tblconfiguration VALUES ('Version','8.13.1-release.1'),('TaxDomains','on'),('TaxType','Exclusive');
		CREATE TABLE tblcurrencies (id int, code text, ` + "`default`" + ` int); INSERT INTO tblcurrencies VALUES (1,'eur',1);
		CREATE TABLE tblclientgroups (id int, groupname text, discountpercent text, separateinvoices text);
		CREATE TABLE tbltax (level int, name text, state text, country text, taxrate text);
		CREATE TABLE tblproducts (id int, type text, gid int, name text, servertype text, configoption1 text, tax int); INSERT INTO tblproducts VALUES (1,'other',1,'Small','','',1),(2,'other',1,'Help','','',0);
		CREATE TABLE tblpricing (type text, currency int, relid int, monthly text, annually text);
		CREATE TABLE tblclients (id int, firstname text, lastname text, companyname text, email text, country text, state text, currency int, credit text, taxexempt int, separateinvoices int, groupid int, status text);
		CREATE TABLE tblcontacts (userid int, invoiceemails int);
		CREATE TABLE tblusers_clients (client_id int);
		CREATE TABLE tblcredit (clientid int, amount text);
		CREATE TABLE tblhosting (id int, userid int, packageid int, domain text, username text, paymentmethod text, amount text, billingcycle text, nextduedate date, nextinvoicedate date, domainstatus text);
		CREATE TABLE tblhostingaddons (id int, hostingid int, name text, recurring text, billingcycle text, status text, nextduedate date, nextinvoicedate date, paymentmethod text, tax text);
		CREATE TABLE tbldomains (id int, userid int, domain text, recurringamount text, registrar text, registrationperiod int, nextduedate date, nextinvoicedate date, paymentmethod text, status text, donotrenew int);
		CREATE TABLE tblbillableitems (id int, userid int, description text, amount text, recur int, recurcycle text, recurfor int, invoiceaction int, duedate date, invoicecount int);
		CREATE TABLE tblcancelrequests (relid int, type text);
		CREATE TABLE tblinvoices (id int, userid int, date date, duedate date, subtotal text, credit text, tax text, tax2 text, total text, taxrate text, taxrate2 text, status text, paymentmethod text);
		CREATE TABLE tblinvoiceitems (invoiceid int, type text, relid int, amount text, taxed int, duedate date);
		CREATE TABLE tblaccounts (invoiceid int, date datetime, amountin text, amountout text);
	`
	const (
		on       = `INSERT INTO tblconfiguration VALUES ('TaxEnabled','on');`
		client   = `INSERT INTO tblclients VALUES (1,'John','O&#039;Neill','','john@shoes.example','DE','Bavaria',1,'0.00',0,0,0,'Active');`
		closed   = `INSERT INTO tblclients VALUES (1,'John','Smith','','john@shoes.example','DE','',1,'0.00',0,0,0,'Closed');`
		grouped  = `INSERT INTO tblclients VALUES (1,'John','Smith','','john@shoes.example','DE','',1,'0.00',0,0,4,'Active'); INSERT INTO tblclientgroups VALUES (4,'Friends','12.50','');`
		small    = `INSERT INTO tblhosting VALUES (7,1,1,'shoes.example','shoes','stripe','10.00','Monthly','2027-01-05','2027-01-05','Active');`
		help     = `INSERT INTO tblhosting VALUES (8,1,2,'','','stripe','10.00','Monthly','2027-01-05','2027-01-05','Active');`
		german   = `INSERT INTO tbltax VALUES (1,'MwSt','','DE','19.000');`
		everyone = `INSERT INTO tbltax VALUES (1,'Tax','','','10.000');`
		bavarian = `INSERT INTO tbltax VALUES (1,'Bier','Bavaria','DE','25.000'),(1,'Wein','Hesse','DE','30.000');`
		second   = `INSERT INTO tbltax VALUES (2,'More','','DE','5.500');`
		// One that is over, so that the last twelve months have something to look at.
		before = `INSERT INTO tblinvoices VALUES (90,1,'2026-12-20','2026-12-20','3.00','0.00','0.00','0.00','3.00','0.000','0.000','Paid','stripe'); INSERT INTO tblinvoiceitems VALUES (90,'',0,'3.00',0,'2026-12-20'); INSERT INTO tblaccounts VALUES (90,'2026-12-20 10:00:00','3.00','0.00');`
	)
	for name, c := range map[string]struct {
		sql, owed, credit, year string
		odd                     string // what is found besides, if anything
	}{
		"no taxes":                 {client + small + german, "0.00", "0.00", "120.00", ""},
		"a tax":                    {on + client + small + german, "0.00", "0.00", "142.80", ""},
		"a tax for everyone":       {on + client + small + everyone, "0.00", "0.00", "132.00", ""},
		"the country's goes first": {on + client + small + everyone + german, "0.00", "0.00", "142.80", ""},
		"and before it the state":  {on + client + small + everyone + german + bavarian, "0.00", "0.00", "150.00", ""},
		"two of them":              {on + client + small + german + second, "0.00", "0.00", "149.40", ""},
		"not taxed":                {on + client + help + german, "0.00", "0.00", "120.00", ""},
		"was taxed on the last bill": {
			on + client + help + german + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-05','2026-12-05','10.00','0.00','1.90','0.00','11.90','19.000','0.000','Paid','stripe'); INSERT INTO tblinvoiceitems VALUES (1,'Hosting',8,'10.00',1,'2026-12-05');
			INSERT INTO tblaccounts VALUES (1,'2026-12-05 10:00:00','11.90','0.00');`, "0.00", "0.00", "142.80", "",
		},
		"a closed client":  {closed + small, "", "", "", ""},
		"a group":          {grouped + small, "0.00", "0.00", "105.00", ""},
		"nobody has it":    {small, "0.00", "0.00", "0.00", ""},
		"credit":           {client + `UPDATE x SET y = 1; INSERT INTO tblcredit VALUES (1,'4.00');`, "", "", "", "the client's credit is not the sum of its log"},
		"an addon":         {client + small + `INSERT INTO tblhostingaddons VALUES (3,7,'Backup','2.00','Monthly','Active','2027-01-05','2027-01-05','stripe','');`, "0.00", "0.00", "144.00", ""},
		"an addon at rest": {client + strings.Replace(small, "'Active'", "'Suspended'", 1) + `INSERT INTO tblhostingaddons VALUES (3,7,'Backup','2.00','Monthly','Active','2027-01-05','2027-01-05','stripe','');`, "", "", "", ""},
		"a bill without days": {
			client + small + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-20','2027-01-05','10.00','0.00','0.00','0.00','10.00','0.000','0.000','Unpaid','stripe'); INSERT INTO tblinvoiceitems VALUES (1,'Hosting',7,'10.00',0,'0000-00-00');`, "10.00", "0.00", "110.00", "",
		},
		"money that went back": {
			client + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-20','2027-01-05','10.00','0.00','0.00','0.00','10.00','0.000','0.000','Unpaid','stripe'); INSERT INTO tblinvoiceitems VALUES (1,'',0,'10.00',0,'2027-01-05');
			INSERT INTO tblaccounts VALUES (1,'2026-12-21 10:00:00','7.00','0.00'),(1,'2026-12-22 10:00:00','0.00','2.00');`, "5.00", "0.00", "0.00", "",
		},
		"paid, and not all of it": {
			client + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-20','2027-01-05','10.00','0.00','0.00','0.00','10.00','0.000','0.000','Paid','stripe'); INSERT INTO tblinvoiceitems VALUES (1,'',0,'10.00',0,'2027-01-05');`, "", "", "", "the bill is paid, and something is open or too much",
		},
		"the wrong one of two taxes": {
			client + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-20','2027-01-05','100.00','0.00','5.50','19.00','124.50','19.000','5.500','Draft','stripe'),(2,1,'2026-12-20','2027-01-05','100.00','0.00','5.50','19.00','124.50','19.000','5.500','Cancelled','stripe');
			INSERT INTO tblinvoiceitems VALUES (1,'',0,'100.00',1,'2027-01-05'),(2,'',0,'100.00',1,'2027-01-05');`, "", "", "", "worked out anew, the bill is another one",
		},
		"not its lines": {
			client + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-20','2027-01-05','10.00','0.00','0.00','0.00','10.00','0.000','0.000','Cancelled','stripe'); INSERT INTO tblinvoiceitems VALUES (1,'',0,'9.00',0,'2027-01-05');`, "", "", "", "the bill is not the sum of its lines, taxes and creditworked out anew, the bill is another one",
		},
		"a bill for others": {
			client + `INSERT INTO tblinvoices VALUES (1,1,'2026-12-20','2027-01-05','10.00','0.00','0.00','0.00','10.00','0.000','0.000','Unpaid','stripe'),(2,1,'2026-12-20','2027-01-05','10.00','0.00','0.00','0.00','10.00','0.000','0.000','Unpaid','stripe');
			INSERT INTO tblinvoiceitems VALUES (1,'',0,'10.00',0,'2027-01-05'),(2,'Invoice',1,'10.00',0,'2027-01-05');`, "10.00", "0.00", "0.00", "",
		},
	} {
		b := read(t, tables+c.sql+before)
		f := b.Find()
		if len(b.Missing) > 0 || len(b.Unknown) > 0 {
			t.Fatalf("%s: missing %v, unknown %v", name, b.Missing, b.Unknown)
		}
		odd := ""
		for _, x := range []whmcs.Test{f.Bills, f.Paid, f.Credit, f.Again, f.Days, f.Last} {
			for _, o := range x.Odd {
				odd += o.What
			}
		}
		if odd != c.odd {
			t.Errorf("%s: %q, and not %q", name, odd, c.odd)
		}
		if c.odd == "" && !f.Known {
			t.Errorf("%s: it is not known how this one reckons", name)
		}
		sums := b.Sums(f)
		if c.odd != "" {
			continue
		}
		if c.owed == "" || c.year == "0.00" && c.owed == "0.00" {
			if len(sums) != 0 {
				t.Errorf("%s: %+v", name, sums)
			}
			continue
		}
		if len(sums) != 1 || sums[0].Owed.String() != c.owed || sums[0].Credit.String() != c.credit || sums[0].Year.String() != c.year || sums[0].Currency != "EUR" {
			t.Errorf("%s: %+v", name, sums)
		}
		if b.Clients[1] != nil && c.sql[:len(client)] == client && b.Clients[1].Name() != "John O'Neill" {
			t.Errorf("the client is called %q", b.Clients[1].Name())
		}
	}
}

// TestNothingSecret: what is kept has none of the secrets, and no word of a ticket.
func TestNothingSecret(t *testing.T) {
	h := usualHost(5, 60)
	b := book(t, h, whmcstest.MySQLDump)
	kept, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(kept), h.Clients[0].Email) || !strings.Contains(string(kept), h.Services[0].Domain) {
		t.Fatal("the clients are not in it")
	}
	secret := []string{"sk_live", "b3VyIHNlY3", "$2y$", "c2VydmljZSBwYXNz", "bm90IGEg", "192.0.2.7", "pi_0000", "of a module", "Made-up Hosting"}
	for _, x := range h.Tickets {
		secret = append(secret, x.Subject, x.Text[:20], x.Answer[:12])
	}
	if len(secret) < 12 {
		t.Fatal("there are no tickets")
	}
	for _, s := range secret {
		if q, _ := json.Marshal(s); strings.Contains(string(kept), strings.Trim(string(q), `"`)) {
			t.Errorf("%q is kept", s)
		}
	}
}

// TestWhoAndSinceWhen reads who else gets a client's bills, and when things began.
func TestWhoAndSinceWhen(t *testing.T) {
	h := usualHost(6, 150)
	h.Clients[0].Contact = "Books@Shoes.example"
	b := book(t, h, whmcstest.MySQLDump)
	copies, since := 0, 0
	for _, c := range h.Clients {
		var want []string
		if c.Contact != "" {
			want = []string{strings.ToLower(c.Contact)}
			copies++
		}
		if got := b.Clients[int64(c.ID)]; !slices.Equal(got.Copies, want) || got.BillsAlso != len(want) {
			t.Errorf("bills of client %d go to %v as well, and not to %v", c.ID, got.Copies, want)
		}
	}
	for i, d := range h.Domains {
		if !b.Domains[i].Since.Equal(d.Since) {
			t.Errorf("%s is there since %s, and not since %s", d.Name, b.Domains[i].Since, d.Since)
		}
		since++
	}
	for i, x := range h.Extras {
		if !b.Addons[i].Since.Equal(x.Since) {
			t.Errorf("addon %d is there since %s, and not since %s", x.ID, b.Addons[i].Since, x.Since)
		}
		since++
	}
	if copies < 2 || since < 50 {
		t.Errorf("only %d contacts, and %d things", copies, since)
	}
	// A client who has a hundred of them does not send each bill to a hundred people.
	var dump strings.Builder
	dump.WriteString("CREATE TABLE `tblclients` (`id` int, `email` text);\nINSERT INTO `tblclients` VALUES (1,'john@shoes.example');\nCREATE TABLE `tblcontacts` (`userid` int, `email` text, `invoiceemails` int);\n")
	for i := range 100 {
		fmt.Fprintf(&dump, "INSERT INTO `tblcontacts` VALUES (1,'%d@shoes.example',1),(1,'%d@shoes.example',1),(1,'no@shoes.example',0),(1,'',1);\n", i, i)
	}
	many, err := whmcs.ReadBook(strings.NewReader(dump.String()))
	if err != nil {
		t.Fatal(err)
	}
	if got := many.Clients[1].Copies; !slices.Equal(got, []string{"0@shoes.example", "1@shoes.example", "2@shoes.example", "3@shoes.example", "4@shoes.example"}) {
		t.Errorf("a hundred contacts: %v", got)
	}
}

// TestDamagedBook damages dumps by chance, and works out all sums: that must end soon, without a
// panic, whatever comes of it.
func TestDamagedBook(t *testing.T) {
	h := usualHost(7, 25)
	seed := time.Now().UnixNano()
	r := rand.New(rand.NewSource(seed)) //nolint:gosec // chance, not a secret
	t.Logf("seed %d", seed)
	whole := dump(t, h, whmcstest.PHPMyAdmin)
	odd := []string{"99999999999999", "-9223372036854775808", "9223372036854775807", "'1970-01-01'", "'2199-12-31'", "'0000-00-00'", "NULL", "''", "'Days'", "'Triennially'", "'-9999999999999.99'", "'9999999999999.99'", "'\xff\xfe'", "1", "0", "'Unpaid'", "'Active'"}
	read := 0
	for range 200 {
		b := bytes.Clone(whole)
		if r.Intn(3) == 0 {
			for range 1 + r.Intn(4) {
				i := r.Intn(len(b))
				copy(b[i:min(len(b), i+1+r.Intn(300))], b[r.Intn(len(b)):])
			}
		}
		// Values that nobody expects, in the places of others.
		parts := bytes.Split(b, []byte(","))
		for range 1 + r.Intn(200) {
			if i := r.Intn(len(parts)); !bytes.ContainsAny(parts[i], "()\n`") {
				parts[i] = []byte(odd[r.Intn(len(odd))])
			}
		}
		start := time.Now()
		x, err := whmcs.ReadBook(bytes.NewReader(bytes.Join(parts, []byte(","))))
		if err == nil {
			read++
			f := x.Find()
			f.Known = true
			_ = x.Sums(f)
			_, _ = json.Marshal(x)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("a damaged dump took %v", d)
		}
	}
	if read < 50 {
		t.Errorf("only %d of 200 could be read", read)
	}
}

// TestTooMuch: sums of what cannot be do not turn round.
func TestTooMuch(t *testing.T) {
	h := usualHost(9, 20)
	b := book(t, h, whmcstest.MySQLDump)
	most, ok := whmcs.ParseAmount("9999999999999.99")
	if !ok {
		t.Fatal("that can be read")
	}
	for _, i := range b.Invoices {
		i.Status, i.Total, i.Credit, i.In = "Unpaid", most, 0, 0
		if i.Client = 1; len(i.Lines) > 0 {
			i.Lines = []whmcs.Line{{Amount: most, Taxed: true}}
		}
	}
	for n := range 2000 {
		b.Invoices[int64(-n-1)] = &whmcs.Invoice{ID: int64(-n - 1), Client: 1, Status: "Unpaid", Total: most, Date: b.Day, Rate: 1_000_000}
	}
	for _, s := range b.Sums(b.Find()) {
		if s.Client == 1 && s.Owed != math.MaxInt64 {
			t.Errorf("they owe %s", s.Owed)
		}
	}
}

func TestAmounts(t *testing.T) {
	for in, want := range map[string]string{"12.3": "12.30", "-0.05": "-0.05", "7": "7.00", "1.2345": "1.2345", "-1000.5": "-1000.50", "0": "0.00"} {
		if a, ok := whmcs.ParseAmount(in); !ok || a.String() != want {
			t.Errorf("%s is %s, and not %s", in, a, want)
		}
	}
}
