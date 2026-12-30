// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"errors"
	"fmt"
	"html"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrTooLarge means that a database has more of something than a host has.
var ErrTooLarge = errors.New("the database is larger than Innkeeper reads")

// Book is what Innkeeper keeps of a WHMCS database (ADR-0070): who the clients
// are, what they have, and what is owed. Nothing secret is in it: passwords,
// cards, keys and the texts of tickets are skipped while reading.
type Book struct {
	Version string
	// Day is the day of the dump. Guessed says that the dump does not name it, so
	// that it is the latest day on which there was a bill or a payment.
	Day     time.Time
	Guessed bool
	// Missing are tables and columns that this program needs and did not find.
	Missing []Missing
	// Unknown are words that it does not understand, with how often they stand
	// there, such as "status of a bill: Halfpaid".
	Unknown map[string]int
	// Rows is how many rows the tables have that are only counted.
	Rows map[string]int

	Settings   map[string]string // those of wantedSettings
	Currencies map[int64]Currency
	Groups     map[int64]Group
	Taxes      []TaxRule
	Products   map[int64]*Product
	Clients    map[int64]*Client
	Services   []*Service
	Addons     []*Addon
	Domains    []*Domain
	Items      []*Item
	Invoices   map[int64]*Invoice

	// Ends are the services whose end somebody has asked for, and how.
	Ends map[int64]string
	// Logged is the sum of the log of credits for each client.
	Logged map[int64]Amount
	// Lone are lines and payments whose bill is not there.
	LoneLines, LonePayments int

	// What Settle has worked out: from then on, the bills are gone.
	Settled  bool
	Renewing []Renewal
	Summed   []Sum
	Owing    []Owing
}

// Missing is a table that is not there, or one of its columns.
type Missing struct {
	Table, Column string
}

func (m Missing) String() string {
	if m.Column == "" {
		return "the table " + m.Table
	}
	return "the column " + m.Column + " of " + m.Table
}

// Currency is one in which the host sells.
type Currency struct {
	Code    string
	Default bool
}

// Group is a group of clients.
type Group struct {
	Name     string
	Discount int64 // in hundredths of a percent
	Separate bool
}

// TaxRule is a tax of a country, or of a state. A rate is in thousandths of a
// percent everywhere in this package.
type TaxRule struct {
	Level          int64
	Name           string
	Country, State string
	Rate           int64
}

// Product is something that the host sells.
type Product struct {
	ID           int64
	Name, Kind   string
	Module, Plan string // Plan is the module's first setting, which is the package
	Group        int64
	Taxed        bool
	Hidden       bool
	Prices       map[int64]Prices // by currency
	Cycles       int64            // after so many it ends; 0 for never
}

// Prices are what something costs for each cycle, by its name. What cannot be
// had is not there.
type Prices map[string]Price

// Price is an amount, with a fee at the beginning.
type Price struct{ Amount, Setup Amount }

// Client is a client.
type Client struct {
	ID                         int64
	First, Last, Company       string
	Email, Phone               string
	Address1, Address2, City   string
	State, Postcode, Country   string
	TaxID, Status, Language    string
	Currency, Group            int64
	Credit                     Amount
	Exempt, Separate           bool
	Since                      time.Time
	Users, Contacts, BillsAlso int      // BillsAlso are contacts who get the bills
	Copies                     []string // the email addresses of these, as far as there are not too many
	Tickets                    int
}

// Name is what the client is called.
func (c *Client) Name() string {
	if c.Company != "" {
		return c.Company
	}
	return strings.TrimSpace(c.First + " " + c.Last)
}

// Service is something that a client has.
type Service struct {
	ID, Client, Product  int64
	Domain, User         string
	Cycle, Status        string
	Amount               Amount
	Since                time.Time
	NextDue, NextInvoice time.Time
	Gateway              string
	Promotion            int64
	Quantity             int64
}

// Addon belongs to a service.
type Addon struct {
	ID, Client, Service  int64
	Name, Cycle, Status  string
	Amount               Amount
	Taxed                bool
	Since                time.Time
	NextDue, NextInvoice time.Time
	Gateway              string
	Catalogue            int64 // which one of the host's list; 0 for one that was entered by hand
}

// Domain is a registered domain.
type Domain struct {
	ID, Client           int64
	Name, Registrar      string
	Status               string
	Amount               Amount
	Years                int64
	Since, Expires       time.Time
	NextDue, NextInvoice time.Time
	Gateway              string
	Leave                bool // it is not to be renewed
}

// Item is something that was entered to be billed.
type Item struct {
	ID, Client int64
	Text       string
	Amount     Amount
	Action     int64 // as in itemActions
	Every      int64
	Unit       string
	Times      int64
	Billed     int64
	On         time.Time
}

// Invoice is a bill.
type Invoice struct {
	ID, Client          int64
	Number              string
	Date, Due, Paid     time.Time
	Subtotal, Tax, Tax2 Amount
	Credit, Total       Amount
	Rate, Rate2         int64
	Status, Gateway     string
	Lines               []Line
	In, Out             Amount // what came in for it, and what went back
}

// Line is a line of a bill.
type Line struct {
	Kind   string // as WHMCS calls it, such as Hosting; Other for a word that is not known
	For    int64
	Text   string `json:",omitempty"` // what stands there; empty if the database has too many of them
	Amount Amount
	Taxed  bool
	Due    time.Time
}

// What a database may have at most. A host with fifty thousand clients and ten
// years of bills has less.
const (
	mostRows   = 6_000_000 // of one table
	mostKept   = 1_000_000 // of what is kept whole
	mostText   = 300       // letters of a name
	allTexts   = 256 << 20 // bytes of all names together
	lineTexts  = 128 << 20 // until then, the texts of lines are kept
	mostCopies = 5         // of a client's bills
)

// table says what is read of a table: which columns have to be there, and what
// becomes of a row.
type table struct {
	need string
	row  func(*reader) error
	// sums says that the sums of money need it.
	sums bool
	// since is the first version that has it.
	since int64
}

// wanted are the tables that are read. No other is, but some are counted.
var wanted = map[string]table{
	"tblconfiguration":  {need: "setting value", row: (*reader).setting, sums: true},
	"tblcurrencies":     {need: "id code default", row: (*reader).currency, sums: true},
	"tblclientgroups":   {need: "id groupname discountpercent separateinvoices", row: (*reader).group, sums: true},
	"tbltax":            {need: "level name state country taxrate", row: (*reader).tax, sums: true},
	"tblproducts":       {need: "id type gid name servertype configoption1 tax", row: (*reader).product, sums: true},
	"tblpricing":        {need: "type currency relid monthly annually", row: (*reader).pricing},
	"tblclients":        {need: "id firstname lastname companyname email country state currency credit taxexempt separateinvoices groupid status", row: (*reader).client, sums: true},
	"tblcontacts":       {need: "userid invoiceemails", row: (*reader).contact},
	"tblusers_clients":  {need: "client_id", row: (*reader).user, since: 8},
	"tblcredit":         {need: "clientid amount", row: (*reader).credit, sums: true},
	"tblhosting":        {need: "id userid packageid domain username paymentmethod amount billingcycle nextduedate nextinvoicedate domainstatus", row: (*reader).service, sums: true}, //nolint:misspell // WHMCS calls it packageid
	"tblhostingaddons":  {need: "id hostingid name recurring billingcycle status nextduedate nextinvoicedate paymentmethod", row: (*reader).addon, sums: true},
	"tbldomains":        {need: "id userid domain recurringamount registrar registrationperiod nextduedate nextinvoicedate paymentmethod status donotrenew", row: (*reader).domain, sums: true},
	"tblbillableitems":  {need: "id userid description amount recur recurcycle recurfor invoiceaction duedate invoicecount", row: (*reader).item, sums: true},
	"tblcancelrequests": {need: "relid type", row: (*reader).ending, sums: true},
	"tblinvoices":       {need: "id userid date duedate subtotal credit tax tax2 total taxrate taxrate2 status paymentmethod", row: (*reader).invoice, sums: true},
	"tblinvoiceitems":   {need: "invoiceid type relid amount taxed duedate", row: (*reader).line, sums: true},
	"tblaccounts":       {need: "invoiceid date amountin amountout", row: (*reader).payment, sums: true},
}

// Tables are the names of the tables that Innkeeper reads. A dump needs no others: those of
// tickets are counted if they are there, and have what people wrote in them.
func Tables() []string {
	out := make([]string, 0, len(wanted))
	for name := range wanted {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// counted are tables of which only the number of rows is wanted.
var counted = regexp.MustCompile(`^tbl(tickets|quotes|affiliates|promotions|knowledgebase|announcements|billingnotes|creditcards|bankaccts|paymethods)$`)

// wantedSettings are the settings that are read. The others can have anything in
// them, also keys.
var wantedSettings = []string{
	"Version", "TaxEnabled", "TaxType", "TaxDomains", "TaxBillableItems", "TaxL2Compound", "TaxInclusiveDeduct", "CreateInvoiceDaysBefore", "CreateDomainInvoiceDaysBefore", "ContinuousInvoiceGeneration",
}

// ReadBook reads a dump. The day is today, for a dump that does not say when it was
// made.
func ReadBook(in io.Reader) (*Book, error) {
	b := &Book{
		Unknown: map[string]int{}, Rows: map[string]int{}, Settings: map[string]string{}, Currencies: map[int64]Currency{}, Groups: map[int64]Group{}, Products: map[int64]*Product{},
		Clients: map[int64]*Client{}, Invoices: map[int64]*Invoice{}, Ends: map[int64]string{}, Logged: map[int64]Amount{},
	}
	r := &reader{b: b, seen: map[string]map[string]bool{}, rows: map[string]int{}, prices: map[int64]map[int64]Prices{}, words: map[string]string{}}
	if err := ReadDump(in, r); err != nil {
		return nil, err
	}
	if len(r.seen) == 0 {
		return nil, fmt.Errorf("%w: it has none of the tables of WHMCS", ErrFormat)
	}
	r.finish()
	return b, nil
}

// reader is the Handler that fills a Book.
type reader struct {
	b    *Book
	seen map[string]map[string]bool // the tables with their columns
	rows map[string]int

	// The row that is read.
	t      *Table
	at     map[string]int
	values []Value

	lines    []loneLine
	payments []lonePayment
	prices   map[int64]map[int64]Prices // of products, until these are known
	users    map[int64]int
	contacts map[int64]contacts
	tickets  map[int64]int
	words    map[string]string // so that a word is kept once, and not a million times
	texts    int               // bytes of names that are kept
	latest   time.Time         // of bills and payments
	said     time.Time         // by the dump
}

// contacts are those of a client.
type contacts struct {
	all, bills int
	copies     []string
}

// A line and a payment can come before their bill.
type loneLine struct {
	invoice int64
	Line
}

type lonePayment struct {
	invoice int64
	in, out Amount
}

var (
	completed = regexp.MustCompile(`^-- Dump completed on (\d{4}-\d\d-\d\d) `)
	generated = regexp.MustCompile(`^-- Generation Time: ([A-Z][a-z]{2} \d\d, \d{4}) at `)
)

// Remark is told the remarks of a dump. Two programs say in one when it was made.
func (r *reader) Remark(line string) {
	if m := completed.FindStringSubmatch(line); m != nil {
		r.said, _ = time.Parse(time.DateOnly, m[1])
	}
	if m := generated.FindStringSubmatch(line); m != nil {
		r.said, _ = time.Parse("Jan 02, 2006", m[1])
	}
}

func (r *reader) Table(t *Table) error {
	if _, ok := wanted[t.Name]; !ok {
		return nil
	}
	have := map[string]bool{}
	for _, c := range t.Columns {
		have[c.Name] = true
	}
	r.seen[t.Name] = have
	return nil
}

func (r *reader) Row(t *Table, values []Value) error {
	if counted.MatchString(t.Name) {
		r.b.Rows[t.Name]++
	}
	w, ok := wanted[t.Name]
	if !ok && t.Name != "tbltickets" {
		return nil
	}
	if r.rows[t.Name]++; r.rows[t.Name] > mostRows {
		return fmt.Errorf("%w: %s has more than %d rows", ErrTooLarge, t.Name, mostRows)
	}
	if r.texts > allTexts {
		return fmt.Errorf("%w: its names take more than %d MiB", ErrTooLarge, allTexts>>20)
	}
	if r.t != t {
		r.t, r.at = t, map[string]int{}
		for i, c := range t.Columns {
			r.at[c.Name] = i
		}
	}
	r.values = values
	if t.Name == "tbltickets" {
		if r.tickets == nil {
			r.tickets = map[int64]int{}
		}
		if len(r.tickets) < mostKept {
			r.tickets[r.number("userid")]++
		}
		return nil
	}
	return w.row(r)
}

func (r *reader) raw(column string) string {
	if i, ok := r.at[column]; ok {
		return r.values[i].Text
	}
	return ""
}

// text is a name or the like, as people wrote it. WHMCS keeps some of them as they
// stand in a page.
func (r *reader) text(column string) string {
	s := r.raw(column)
	if len(s) > 4*mostText {
		s = s[:4*mostText]
	}
	s = strings.TrimSpace(html.UnescapeString(strings.ToValidUTF8(s, "")))
	if letters := []rune(s); len(letters) > mostText {
		s = string(letters[:mostText])
	}
	r.texts += len(s)
	return strings.Clone(s)
}

// word is a value of which there are few, such as a status.
func (r *reader) word(column string) string {
	s := r.raw(column)
	if len(s) > 64 {
		s = s[:64]
	}
	if w, ok := r.words[s]; ok {
		return w
	}
	s = strings.Clone(strings.ToValidUTF8(s, ""))
	if len(r.words) < 10_000 {
		r.words[s] = s
	}
	return s
}

// known is a word that has to be one of some; of others it is noted that they are
// there.
func (r *reader) known(what, column string, of ...string) string {
	s := r.word(column)
	for _, k := range of {
		if strings.EqualFold(s, k) {
			return k
		}
	}
	r.unknown(what + ": " + s)
	return s
}

func (r *reader) unknown(what string) {
	if _, ok := r.b.Unknown[what]; ok || len(r.b.Unknown) < 100 {
		r.b.Unknown[what]++
	}
}

func (r *reader) number(column string) int64 { return number(r.raw(column)) }

func (r *reader) yes(column string) bool {
	s := r.raw(column)
	return s == "1" || strings.EqualFold(s, "on") || strings.EqualFold(s, "true") || strings.EqualFold(s, "yes")
}

func (r *reader) amount(column string) Amount {
	s := r.raw(column)
	a, ok := ParseAmount(s)
	if !ok && s != "" {
		r.unknown("an amount that is none, in " + r.t.Name + "." + column)
	}
	return a
}

// rate reads a percentage with up to three decimals, in thousandths.
func (r *reader) rate(column string) int64 {
	a, ok := ParseAmount(r.raw(column))
	if !ok || a < 0 || a > 1000*10_000 || a%10 != 0 {
		if r.raw(column) != "" {
			r.unknown("a percentage that is none, in " + r.t.Name + "." + column)
		}
		return 0
	}
	return int64(a / 10)
}

func (r *reader) day(column string) time.Time {
	s := r.raw(column)
	if len(s) > 10 {
		s = s[:10]
	}
	if s == "" || s == "0000-00-00" {
		return time.Time{}
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil || d.Year() < 1970 || d.Year() > 2200 {
		r.unknown("a day that is none, in " + r.t.Name + "." + column)
		return time.Time{}
	}
	return d
}

func (r *reader) lately(d time.Time) {
	if d.After(r.latest) {
		r.latest = d
	}
}

func (r *reader) setting() error {
	if s := r.word("setting"); slices.Contains(wantedSettings, s) {
		r.b.Settings[s] = strings.Clone(r.word("value"))
	}
	return nil
}

func (r *reader) currency() error {
	if len(r.b.Currencies) < 1000 {
		r.b.Currencies[r.number("id")] = Currency{Code: strings.ToUpper(strings.TrimSpace(r.word("code"))), Default: r.yes("default")}
	}
	return nil
}

func (r *reader) group() error {
	if len(r.b.Groups) < 10_000 {
		r.b.Groups[r.number("id")] = Group{Name: r.text("groupname"), Discount: r.rate("discountpercent") / 10, Separate: r.yes("separateinvoices")}
	}
	return nil
}

func (r *reader) tax() error {
	if len(r.b.Taxes) < 100_000 {
		r.b.Taxes = append(r.b.Taxes, TaxRule{Level: r.number("level"), Name: r.text("name"), Country: r.word("country"), State: r.text("state"), Rate: r.rate("taxrate")})
	}
	return nil
}

func (r *reader) product() error {
	if len(r.b.Products) >= 100_000 {
		return fmt.Errorf("%w: it has too many products", ErrTooLarge)
	}
	p := &Product{ID: r.number("id"), Name: r.text("name"), Kind: r.word("type"), Module: r.word("servertype"), Plan: r.text("configoption1"), Group: r.number("gid"), Taxed: r.yes("tax"), Hidden: r.yes("hidden") || r.yes("retired"), Cycles: r.number("recurringcycles")}
	r.b.Products[p.ID] = p
	return nil
}

// cycleColumns are the columns of tblpricing, with the fee at the beginning, and the
// names that the cycles have elsewhere.
var cycleColumns = []struct{ column, fee, name string }{
	{"monthly", "msetupfee", "Monthly"},
	{"quarterly", "qsetupfee", "Quarterly"},
	{"semiannually", "ssetupfee", "Semi-Annually"},
	{"annually", "asetupfee", "Annually"},
	{"biennially", "bsetupfee", "Biennially"},
	{"triennially", "tsetupfee", "Triennially"},
}

func (r *reader) pricing() error {
	if r.word("type") != "product" || len(r.prices) >= 100_000 {
		return nil
	}
	p := Prices{}
	for _, c := range cycleColumns {
		if a, ok := ParseAmount(r.raw(c.column)); ok && a >= 0 {
			p[c.name] = Price{a, r.amount(c.fee)}
		}
	}
	id := r.number("relid")
	if r.prices[id] == nil {
		r.prices[id] = map[int64]Prices{}
	}
	if len(r.prices[id]) < 1000 {
		r.prices[id][r.number("currency")] = p
	}
	return nil
}

func (r *reader) client() error {
	if len(r.b.Clients) >= mostKept {
		return fmt.Errorf("%w: it has too many clients", ErrTooLarge)
	}
	c := &Client{
		ID: r.number("id"), First: r.text("firstname"), Last: r.text("lastname"), Company: r.text("companyname"), Email: r.text("email"), Phone: r.text("phonenumber"),
		Address1: r.text("address1"), Address2: r.text("address2"), City: r.text("city"), State: r.text("state"), Postcode: r.text("postcode"), Country: strings.ToUpper(r.word("country")),
		TaxID: r.text("tax_id"), Status: r.known("status of a client", "status", "Active", "Inactive", "Closed"), Language: r.word("language"), Currency: r.number("currency"), Group: r.number("groupid"),
		Credit: r.amount("credit"), Exempt: r.yes("taxexempt"), Separate: r.yes("separateinvoices"), Since: r.day("datecreated"),
	}
	r.b.Clients[c.ID] = c
	return nil
}

func (r *reader) contact() error {
	if r.contacts == nil {
		r.contacts = map[int64]contacts{}
	}
	if len(r.contacts) < mostKept {
		id := r.number("userid")
		n := r.contacts[id]
		n.all++
		if r.yes("invoiceemails") {
			n.bills++
			if e := strings.ToLower(r.text("email")); e != "" && len(n.copies) < mostCopies && !slices.Contains(n.copies, e) {
				n.copies = append(n.copies, e)
			}
		}
		r.contacts[id] = n
	}
	return nil
}

func (r *reader) user() error {
	if r.users == nil {
		r.users = map[int64]int{}
	}
	if len(r.users) < mostKept {
		r.users[r.number("client_id")]++
	}
	return nil
}

func (r *reader) credit() error {
	if len(r.b.Logged) < mostKept {
		id := r.number("clientid")
		r.b.Logged[id] = r.b.Logged[id].plus(r.amount("amount"))
	}
	return nil
}

var (
	serviceStatuses = []string{"Active", "Suspended", "Pending", "Terminated", "Cancelled", "Fraud", "Completed"}
	domainStatuses  = []string{"Active", "Pending", "Pending Registration", "Pending Transfer", "Grace", "Redemption", "Grace Period", "Redemption Period", "Expired", "Transferred Away", "Cancelled", "Fraud"}
	invoiceStatuses = []string{"Unpaid", "Paid", "Draft", "Cancelled", "Refunded", "Collections", "Payment Pending"}
	cycleNames      = []string{"Monthly", "Quarterly", "Semi-Annually", "Annually", "Biennially", "Triennially", "One Time", "Free Account"}
	lineKinds       = []string{"Hosting", "Addon", "Domain", "DomainRegister", "DomainTransfer", "Setup", "Item", "Upgrade", "PromoHosting", "PromoDomain", "GroupDiscount", "LateFee", "AddFunds", "Invoice", "DomainGraceFee", "DomainRedemptionFee", ""}
)

func (r *reader) service() error {
	if len(r.b.Services) >= mostKept {
		return fmt.Errorf("%w: it has too many services", ErrTooLarge)
	}
	r.b.Services = append(r.b.Services, &Service{
		ID: r.number("id"), Client: r.number("userid"), Product: r.number("packageid"), Domain: strings.ToLower(r.text("domain")), User: r.text("username"), //nolint:misspell // WHMCS calls it packageid
		Cycle: r.cycle(), Status: r.known("status of a service", "domainstatus", serviceStatuses...), Amount: r.amount("amount"), Since: r.day("regdate"),
		NextDue: r.day("nextduedate"), NextInvoice: r.day("nextinvoicedate"), Gateway: r.word("paymentmethod"), Promotion: r.number("promoid"), Quantity: r.number("qty"),
	})
	return nil
}

// cycle is the cycle of a service or an addon. The documentation writes some of them
// in two ways.
func (r *reader) cycle() string {
	switch s := strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(r.word("billingcycle"))); s {
	case "onetime":
		return "One Time"
	case "free", "freeaccount", "":
		return "Free Account"
	case "semiannually":
		return "Semi-Annually"
	}
	return r.known("cycle", "billingcycle", cycleNames...)
}

func (r *reader) addon() error {
	if len(r.b.Addons) >= mostKept {
		return fmt.Errorf("%w: it has too many addons", ErrTooLarge)
	}
	r.b.Addons = append(r.b.Addons, &Addon{
		ID: r.number("id"), Client: r.number("userid"), Service: r.number("hostingid"), Name: r.text("name"), Cycle: r.cycle(), Status: r.known("status of an addon", "status", serviceStatuses...),
		Amount: r.amount("recurring"), Taxed: r.yes("tax"), Since: r.day("regdate"), NextDue: r.day("nextduedate"), NextInvoice: r.day("nextinvoicedate"), Gateway: r.word("paymentmethod"), Catalogue: r.number("addonid"),
	})
	return nil
}

func (r *reader) domain() error {
	if len(r.b.Domains) >= mostKept {
		return fmt.Errorf("%w: it has too many domains", ErrTooLarge)
	}
	r.b.Domains = append(r.b.Domains, &Domain{
		ID: r.number("id"), Client: r.number("userid"), Name: strings.ToLower(r.text("domain")), Registrar: strings.ToLower(r.word("registrar")), Status: r.known("status of a domain", "status", domainStatuses...),
		Amount: r.amount("recurringamount"), Years: r.number("registrationperiod"), Since: r.day("registrationdate"), Expires: r.day("expirydate"), NextDue: r.day("nextduedate"), NextInvoice: r.day("nextinvoicedate"),
		Gateway: r.word("paymentmethod"), Leave: r.yes("donotrenew"),
	})
	return nil
}

// What a billable item waits for.
const (
	itemWaits   = 0 // for somebody to bill it
	itemNextRun = 1
	itemNext    = 2 // for the next bill of the client
	itemOnDay   = 3
	itemAgain   = 4
)

func (r *reader) item() error {
	if len(r.b.Items) >= mostKept {
		return fmt.Errorf("%w: it has too many billable items", ErrTooLarge)
	}
	i := &Item{
		ID: r.number("id"), Client: r.number("userid"), Text: r.text("description"), Amount: r.amount("amount"), Action: r.number("invoiceaction"),
		Every: r.number("recur"), Unit: r.word("recurcycle"), Times: r.number("recurfor"), Billed: r.number("invoicecount"), On: r.day("duedate"),
	}
	if i.Action < itemWaits || i.Action > itemAgain {
		r.unknown("when a billable item is billed: " + r.word("invoiceaction"))
	}
	if i.Action == itemAgain {
		i.Unit = r.known("how often a billable item is billed", "recurcycle", "Days", "Weeks", "Months", "Years")
	}
	r.b.Items = append(r.b.Items, i)
	return nil
}

func (r *reader) ending() error {
	if len(r.b.Ends) < mostKept {
		r.b.Ends[r.number("relid")] = r.word("type")
	}
	return nil
}

func (r *reader) invoice() error {
	if len(r.b.Invoices) >= mostKept {
		return fmt.Errorf("%w: it has too many bills", ErrTooLarge)
	}
	i := &Invoice{
		ID: r.number("id"), Client: r.number("userid"), Number: r.text("invoicenum"), Date: r.day("date"), Due: r.day("duedate"), Paid: r.day("datepaid"), Subtotal: r.amount("subtotal"), Tax: r.amount("tax"), Tax2: r.amount("tax2"),
		Credit: r.amount("credit"), Total: r.amount("total"), Rate: r.rate("taxrate"), Rate2: r.rate("taxrate2"), Status: r.known("status of a bill", "status", invoiceStatuses...), Gateway: r.word("paymentmethod"),
	}
	r.b.Invoices[i.ID] = i
	r.lately(i.Date)
	return nil
}

func (r *reader) line() error {
	id := r.number("invoiceid")
	if id == 0 {
		return nil // waits to be billed, or was taken off a bill
	}
	if len(r.lines) >= mostRows {
		return fmt.Errorf("%w: it has too many lines of bills", ErrTooLarge)
	}
	kind := r.word("type")
	if !slices.Contains(lineKinds, kind) {
		r.unknown("kind of a line: " + kind)
		kind = "Other"
	}
	text := ""
	if r.texts < lineTexts {
		text = r.text("description")
	}
	r.lines = append(r.lines, loneLine{id, Line{Kind: kind, For: r.number("relid"), Text: text, Amount: r.amount("amount"), Taxed: r.yes("taxed"), Due: r.day("duedate")}})
	return nil
}

func (r *reader) payment() error {
	r.lately(r.day("date"))
	if id := r.number("invoiceid"); id != 0 {
		r.payments = append(r.payments, lonePayment{id, r.amount("amountin"), r.amount("amountout")})
	}
	return nil
}

// finish joins what came in the order of the dump, and says what is not there.
func (r *reader) finish() {
	b := r.b
	b.Version, _, _ = strings.Cut(b.Settings["Version"], "-")
	major, _, _ := strings.Cut(b.Version, ".")
	for name, w := range wanted {
		have, ok := r.seen[name]
		if !ok {
			if number(major) >= w.since {
				b.Missing = append(b.Missing, Missing{Table: name})
			}
			continue
		}
		for _, c := range strings.Fields(w.need) {
			if !have[c] {
				b.Missing = append(b.Missing, Missing{name, c})
			}
		}
	}
	slices.SortFunc(b.Missing, func(x, y Missing) int { return strings.Compare(x.Table+" "+x.Column, y.Table+" "+y.Column) })
	if b.Day = r.said; b.Day.IsZero() {
		b.Day, b.Guessed = r.latest, true
	}
	for id, p := range r.prices {
		if x := b.Products[id]; x != nil {
			x.Prices = p
		}
	}
	for id, c := range b.Clients {
		c.Users, c.Contacts, c.BillsAlso, c.Tickets = r.users[id], r.contacts[id].all, r.contacts[id].bills, r.tickets[id]
		c.Copies = r.contacts[id].copies
	}
	for _, l := range r.lines {
		i := b.Invoices[l.invoice]
		if i == nil {
			b.LoneLines++
			continue
		}
		if l.Due.IsZero() {
			l.Due = i.Due
		}
		i.Lines = append(i.Lines, l.Line)
	}
	for _, p := range r.payments {
		i := b.Invoices[p.invoice]
		if i == nil {
			b.LonePayments++
			continue
		}
		i.In, i.Out = i.In.plus(p.in), i.Out.plus(p.out)
	}
	// An addon says itself whose it is only in newer versions.
	owner := map[int64]int64{}
	for _, s := range b.Services {
		owner[s.ID] = s.Client
	}
	for _, a := range b.Addons {
		if a.Client == 0 {
			a.Client = owner[a.Service]
		}
	}
	slices.SortFunc(b.Services, func(x, y *Service) int { return int(sign(x.ID - y.ID)) })
	slices.SortFunc(b.Addons, func(x, y *Addon) int { return int(sign(x.ID - y.ID)) })
	slices.SortFunc(b.Domains, func(x, y *Domain) int { return int(sign(x.ID - y.ID)) })
	slices.SortFunc(b.Items, func(x, y *Item) int { return int(sign(x.ID - y.ID)) })
}

func sign(n int64) int64 {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// NoSums is what is missing for the sums; empty if nothing is.
func (b *Book) NoSums() []Missing {
	var out []Missing
	for _, m := range b.Missing {
		if wanted[m.Table].sums {
			out = append(out, m)
		}
	}
	return out
}

// CurrencyOf is the code of a client's currency.
func (b *Book) CurrencyOf(c *Client) string { return b.Currencies[c.Currency].Code }

func (b *Book) setting(name string) bool {
	s := b.Settings[name]
	return s == "on" || s == "1"
}

func (b *Book) leadDays(name string, otherwise int) int {
	n, err := strconv.Atoi(b.Settings[name])
	if err != nil || n < 0 || n > 365 {
		return otherwise
	}
	return n
}
