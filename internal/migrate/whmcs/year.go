// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"cmp"
	"slices"
	"strconv"
	"time"
)

// months are the cycles that come again.
var months = map[string]int{"Monthly": 1, "Quarterly": 3, "Semi-Annually": 6, "Annually": 12, "Biennially": 24, "Triennially": 36}

// MonthsOf is how many months a cycle has; 0 for one that does not come again.
func MonthsOf(cycle string) int { return months[cycle] }

// Renewal is something that will be billed, once or again and again.
type Renewal struct {
	Kind       string // Hosting, Addon, Domain or Item, as on a bill
	ID, Client int64
	Name       string
	// First is the first day for which it is not billed yet. It comes again after so many months or
	// days, if any, and so many times; 0 for always.
	First        time.Time
	Months, Days int
	Times        int64
	Price        Amount
	Discount     Amount // of the client's group
	Taxed        bool
	Gateway      string
	// Stuck is why WHMCS does not bill it, although the client has it; empty if it does.
	Stuck string

	// Joins says that it goes on the client's next bill, whichever that is.
	Joins bool
}

// next is the day after one, by WHMCS's rules; none if it does not come again.
func (r Renewal) next(d time.Time) time.Time {
	switch {
	case r.Months > 0:
		return later(d, r.Months)
	case r.Days > 0:
		return d.AddDate(0, 0, r.Days)
	}
	return time.Time{}
}

func (r Renewal) lines(due time.Time) []Line {
	out := []Line{{Kind: r.Kind, For: r.ID, Amount: r.Price, Taxed: r.Taxed, Due: due}}
	if r.Discount != 0 {
		out = append(out, Line{Kind: "GroupDiscount", For: r.ID, Amount: -r.Discount, Taxed: r.Taxed, Due: due})
	}
	return out
}

// Settle works out what the bills are needed for, and lets go of them: they are most of a book.
func (b *Book) Settle(f *Findings) {
	if b.Settled {
		return
	}
	b.Renewing, b.Summed, b.Owing = b.renewals(f.Way), b.Sums(f), b.owing()
	b.Settled, b.Invoices, b.Logged = true, nil, nil
}

// OldBill is a bill to read: what stood on it, and what became of it.
type OldBill struct {
	ID, Client      int64
	Number          string // what stands on it, and its ID if it has none
	Date, Due, Paid time.Time
	Status          string // as WHMCS calls it
	Currency        string
	// Net is what it was for without taxes, and Total with them. Credit is how much of that was paid with credit.
	Net, Tax, Total, Credit Amount
	Lines                   []OldLine
}

// OldLine is a line of one.
type OldLine struct {
	Text   string `json:"text"`
	Amount Amount `json:"amount"`
}

// OldBills are all bills that somebody has got, before Settle lets go of them.
func (b *Book) OldBills() []OldBill {
	var out []OldBill
	for _, i := range b.bills() {
		c := b.Clients[i.Client]
		if i.Status == "Draft" || c == nil || i.Date.IsZero() {
			continue
		}
		x := OldBill{
			ID: i.ID, Client: i.Client, Number: i.name(), Date: i.Date, Due: i.Due, Paid: i.Paid, Status: i.Status, Currency: b.CurrencyOf(c),
			Net: i.Subtotal, Tax: i.Tax.plus(i.Tax2), Total: i.Gross(), Credit: i.Credit, Lines: make([]OldLine, 0, len(i.Lines)),
		}
		if i.Status != "Paid" && i.Status != "Refunded" {
			x.Paid = time.Time{}
		}
		for _, l := range i.Lines {
			x.Lines = append(x.Lines, OldLine{l.Text, l.Amount})
		}
		out = append(out, x)
	}
	return out
}

// name is what stands on a bill, and its ID if it has no number.
func (i *Invoice) name() string {
	if i.Number == "" {
		return strconv.FormatInt(i.ID, 10)
	}
	return i.Number
}

// Owing is a bill that is to be paid.
type Owing struct {
	ID, Client int64
	// Number is what stands on it, and its ID if it has none.
	Number    string
	Date, Due time.Time
	// Open is what is still to be paid.
	Open  Amount
	Lines []Line
}

// owing are all of these, the oldest first: what Sum counts as owed.
func (b *Book) owing() []Owing {
	var out []Owing
	for _, i := range b.bills() {
		if i.Status != "Unpaid" || i.ForOthers() || i.Open() == 0 {
			continue
		}
		out = append(out, Owing{ID: i.ID, Client: i.Client, Number: i.name(), Date: i.Date, Due: i.Due, Open: i.Open(), Lines: i.Lines})
	}
	return out
}

// Until says until which day a line of a bill is for something that renews: the day before the next one. False for what
// does not, or is gone.
func (l Line) Until(all []Renewal) (time.Time, bool) {
	t, ok := l.thing()
	if !ok || l.Due.IsZero() {
		return time.Time{}, false
	}
	for _, r := range all {
		if r.Kind == t.kind && r.ID == t.id {
			next := r.next(l.Due)
			return next.AddDate(0, 0, -1), !next.IsZero()
		}
	}
	return time.Time{}, false
}

// About is what a line is for: Hosting, Addon or Domain with its number, or nothing.
func (l Line) About() (kind string, id int64) {
	t, _ := l.thing()
	return t.kind, t.id
}

// Of is the part of a settled book that is about one client.
func (b *Book) Of(client int64) *Book {
	out := *b
	out.Clients = map[int64]*Client{}
	if c := b.Clients[client]; c != nil {
		out.Clients[client] = c
	}
	out.Services = only(b.Services, func(s *Service) bool { return s.Client == client })
	out.Addons = only(b.Addons, func(a *Addon) bool { return a.Client == client })
	out.Domains = only(b.Domains, func(d *Domain) bool { return d.Client == client })
	out.Items = only(b.Items, func(i *Item) bool { return i.Client == client })
	out.Renewing = only(b.Renewing, func(r Renewal) bool { return r.Client == client })
	out.Summed = only(b.Summed, func(s Sum) bool { return s.Client == client })
	out.Owing = only(b.Owing, func(o Owing) bool { return o.Client == client })
	return &out
}

func only[T any](all []T, want func(T) bool) []T {
	var out []T
	for _, x := range all {
		if want(x) {
			out = append(out, x)
		}
	}
	return out
}

// Until is the last day of the time that is looked ahead: a year after the dump.
func (b *Book) Until() time.Time { return b.Day.AddDate(1, 0, 0) }

// billed is what was billed for a day, and what became of the bill.
type billed struct {
	thing
	due time.Time
}

// tooOld is after how many days something that was due and never billed will not be
// billed any more by itself.
const tooOld = 62

// Renewals are all that clients have and that costs something, by WHMCS's rules.
func (b *Book) Renewals() []Renewal { return b.renewals(b.way()) }

func (b *Book) renewals(w Way) []Renewal {
	if b.Settled {
		return b.Renewing
	}
	statuses := map[billed]string{}
	taxed := map[thing]bool{}
	for _, i := range b.bills() {
		for _, l := range i.Lines {
			if t, ok := l.thing(); ok {
				taxed[t] = l.Taxed // the last bill knows best
				statuses[billed{t, l.Due}] = i.Status
			}
		}
	}
	open := func(status string) bool {
		return status == "Unpaid" || status == "Payment Pending" || status == "Collections" || status == "Draft"
	}
	var out []Renewal
	// back are services that are suspended for a bill: they go on once it is paid.
	back := map[int64]bool{}
	// add works out from when on something is to be billed. Suspended says that it is, and that no bill
	// of its service's is why.
	add := func(r Renewal, t thing, suspended bool, due, invoice time.Time, asTaxed bool) {
		if r.Taxed = asTaxed; t.kind != "" {
			if was, ok := taxed[t]; ok {
				r.Taxed = was
			}
		}
		if c := b.Clients[r.Client]; c != nil {
			r.Discount = r.Price.part(b.Groups[c.Group].Discount, 10_000)
		}
		if r.First = due; w.Continuous && !invoice.IsZero() {
			r.First = invoice
		}
		waits := false // for a bill that is open
		for range 1000 {
			was, there := statuses[billed{t, r.First}]
			if !there || r.First.IsZero() {
				break
			}
			if !open(was) && !w.Continuous {
				r.Stuck = "its bill for " + r.First.Format(time.DateOnly) + " is " + map[bool]string{true: "paid, and the date has not moved", false: "cancelled or refunded"}[was == "Paid"]
				break
			}
			waits = waits || open(was)
			r.First = r.next(r.First)
		}
		if waits && r.Kind == "Hosting" {
			back[r.ID] = true
		}
		switch {
		case r.Stuck != "":
		case r.First.IsZero() && (r.Months > 0 || r.Days > 0):
			r.Stuck = "it has no next due date"
		case r.First.IsZero():
			return // once, and that is billed
		case suspended && !w.Continuous && !waits:
			r.Stuck = "it is suspended, and not for a bill"
		case !waits && r.First.AddDate(0, 0, tooOld).Before(b.Day):
			r.Stuck = "it was due on " + r.First.Format(time.DateOnly) + ", and there is no bill"
		}
		out = append(out, r)
	}
	alive := map[int64]*Service{}
	for _, s := range b.Services {
		if s.Status != "Active" && s.Status != "Suspended" || b.Ends[s.ID] != "" {
			continue
		}
		alive[s.ID] = s
		if s.Cycle == "Free Account" || s.Amount == 0 {
			continue
		}
		p := b.Products[s.Product]
		if p == nil {
			p = &Product{}
		}
		add(Renewal{Kind: "Hosting", ID: s.ID, Client: s.Client, Name: p.Name, Months: months[s.Cycle], Price: s.Amount, Gateway: s.Gateway}, thing{"Hosting", s.ID}, s.Status == "Suspended", s.NextDue, s.NextInvoice, p.Taxed)
	}
	for _, a := range b.Addons {
		s := alive[a.Service]
		if s == nil || a.Status != "Active" && a.Status != "Suspended" || a.Cycle == "Free Account" || a.Amount == 0 {
			continue
		}
		suspended := (s.Status == "Suspended" || a.Status == "Suspended") && !back[s.ID]
		add(Renewal{Kind: "Addon", ID: a.ID, Client: a.Client, Name: a.Name, Months: months[a.Cycle], Price: a.Amount, Gateway: a.Gateway}, thing{"Addon", a.ID}, suspended, a.NextDue, a.NextInvoice, a.Taxed)
	}
	for _, d := range b.Domains {
		if d.Status != "Active" || d.Leave || d.Amount == 0 {
			continue
		}
		add(Renewal{Kind: "Domain", ID: d.ID, Client: d.Client, Name: d.Name, Months: 12 * int(max(1, min(d.Years, 10))), Price: d.Amount, Gateway: d.Gateway}, thing{"Domain", d.ID}, false, d.NextDue, d.NextInvoice, b.setting("TaxDomains")) //nolint:gosec // ten at most
	}
	first := map[int64]Renewal{}
	for _, r := range out {
		if n, ok := first[r.Client]; r.Stuck == "" && (!ok || r.First.Before(n.First)) {
			first[r.Client] = r
		}
	}
	for _, i := range b.Items {
		r, ok := b.waiting(i)
		if !ok {
			continue
		}
		if r.Joins {
			if n, ok := first[i.Client]; ok {
				r.First, r.Gateway = n.First, n.Gateway
			} else {
				r.Stuck = "it waits for the client's next bill, and there is nothing else to bill"
			}
		}
		out = append(out, r)
	}
	return out
}

// waiting is what a billable item will still cost.
func (b *Book) waiting(i *Item) (Renewal, bool) {
	r := Renewal{Kind: "Item", ID: i.ID, Client: i.Client, Name: i.Text, First: i.On, Price: i.Amount, Taxed: b.setting("TaxBillableItems")}
	switch i.Action {
	case itemNextRun, itemNext, itemOnDay:
		if i.Billed > 0 {
			return r, false
		}
		if i.Action == itemNextRun {
			r.First = b.Day
		}
		r.Times, r.Joins = 1, i.Action == itemNext
	case itemAgain:
		if i.Times > 0 && i.Billed >= i.Times {
			return r, false
		}
		if i.Times > 0 {
			r.Times = i.Times - i.Billed
		}
		every := int(max(1, min(i.Every, 1000))) //nolint:gosec // a thousand at most
		switch i.Unit {
		case "Days":
			r.Days = every
		case "Weeks":
			r.Days = 7 * every
		case "Months":
			r.Months = every
		case "Years":
			r.Months = 12 * every
		default:
			r.Stuck = "nobody knows how often it comes"
		}
		if r.First.IsZero() {
			r.Stuck = "it has no next due date"
		}
	default:
		r.Stuck = "it waits for somebody to bill it"
	}
	return r, true
}

// Coming is a bill that WHMCS will write.
type Coming struct {
	Client  int64
	Due     time.Time
	Lines   []Line
	Tax     Amount
	Gross   Amount
	gateway string
}

// mostComing is how many bills there can be for one client in a year.
const mostComing = 5_000

// Year are the bills of the twelve months after the dump, if everybody pays on time: for
// each client, the first one first.
func (b *Book) Year(w Way) map[int64][]Coming { return b.YearOf(w, func(Renewal) bool { return true }) }

// YearOf is Year for a part of what clients have.
func (b *Book) YearOf(w Way, count func(Renewal) bool) map[int64][]Coming {
	return b.YearWith(w, func(r Renewal) (Renewal, bool) { return r, count(r) })
}

// YearWith is YearOf, with something changed about what clients have.
func (b *Book) YearWith(w Way, change func(Renewal) (Renewal, bool)) map[int64][]Coming {
	last := b.Until()
	many := map[int64]int{}
	var all []Due
	for _, r := range b.renewals(w) {
		if c := b.Clients[r.Client]; r.Stuck != "" || c == nil || c.Status == "Closed" {
			continue
		}
		r, ok := change(r)
		if !ok {
			continue
		}
		left := r.Times
		for on := r.First; !on.After(last) && many[r.Client] < mostComing; {
			all = append(all, Due{r, on})
			many[r.Client]++
			if left--; left == 0 {
				break
			}
			if on = r.next(on); on.IsZero() {
				break
			}
		}
	}
	return b.Bills(w, all)
}

// Due is something that is billed for a day.
type Due struct {
	Renewal

	On time.Time
}

// Bills are the bills that WHMCS would write for all of that: for each client, the first one first. What has the same day
// and the same way to pay is on one, unless a client wants them apart.
func (b *Book) Bills(w Way, all []Due) map[int64][]Coming {
	type day struct {
		client  int64
		due     time.Time
		gateway string
		kind    string // what is billed apart, as it is billed on another day
		alone   thing
	}
	at := map[day]*Coming{}
	for _, x := range all {
		c := b.Clients[x.Client]
		if c == nil {
			continue
		}
		k := day{client: x.Client, due: x.On, gateway: x.Gateway}
		if x.Kind == "Domain" && w.DomainLead != w.Lead || x.Kind == "Item" && !x.Joins {
			k.kind = x.Kind
		}
		if c.Separate || b.Groups[c.Group].Separate {
			k.alone = thing{x.Kind, x.ID}
		}
		if at[k] == nil {
			at[k] = &Coming{Client: x.Client, Due: x.On, gateway: x.Gateway}
		}
		at[k].Lines = append(at[k].Lines, x.lines(x.On)...)
	}
	out := map[int64][]Coming{}
	for _, x := range at {
		one, two := b.rates(b.Clients[x.Client])
		t := w.reckon(x.Lines, one, two)
		x.Tax, x.Gross = t.tax.plus(t.tax2), t.gross
		out[x.Client] = append(out[x.Client], *x)
	}
	for _, all := range out {
		slices.SortFunc(all, func(x, y Coming) int {
			return cmp.Or(x.Due.Compare(y.Due), cmp.Compare(x.gateway, y.gateway), cmp.Compare(x.Lines[0].Kind, y.Lines[0].Kind), cmp.Compare(x.Lines[0].For, y.Lines[0].For))
		})
	}
	return out
}

// TaxOf are the two rates that hold for a client today, in thousandths of a percent.
func (b *Book) TaxOf(c *Client) (one, two int64) { return b.rates(c) }

// Sum is what one client owes, has, and will be billed.
type Sum struct {
	Client   int64
	Currency string
	// Owed is what is open of bills that are to be paid, and Bills how many these are. Held is what is
	// open of those that somebody else collects, or whose payment is on its way.
	Owed, Held Amount
	Bills      int
	Credit     Amount
	// Year is what comes in the twelve months after the dump.
	Year Amount
}

// Sums are those of each client who has any, by their numbers. Without knowing how WHMCS
// reckons here, there is none of the year.
func (b *Book) Sums(f *Findings) []Sum {
	if b.Settled {
		return b.Summed
	}
	all := map[int64]*Sum{}
	of := func(id int64) *Sum {
		if all[id] == nil {
			all[id] = &Sum{Client: id}
			if c := b.Clients[id]; c != nil {
				all[id].Currency, all[id].Credit = b.CurrencyOf(c), c.Credit
			}
		}
		return all[id]
	}
	for _, c := range b.Clients {
		if c.Credit != 0 {
			of(c.ID)
		}
	}
	for _, i := range b.Invoices {
		if i.ForOthers() {
			continue
		}
		switch i.Status {
		case "Unpaid":
			s := of(i.Client)
			s.Owed, s.Bills = s.Owed.plus(i.Open()), s.Bills+1
		case "Collections", "Payment Pending":
			s := of(i.Client)
			s.Held = s.Held.plus(i.Open())
		}
	}
	if f.Known {
		for id, year := range b.Year(f.Way) {
			s := of(id)
			for _, c := range year {
				s.Year = s.Year.plus(c.Gross)
			}
		}
	}
	out := make([]Sum, 0, len(all))
	for _, s := range all {
		out = append(out, *s)
	}
	slices.SortFunc(out, func(x, y Sum) int { return cmp.Compare(x.Client, y.Client) })
	return out
}
