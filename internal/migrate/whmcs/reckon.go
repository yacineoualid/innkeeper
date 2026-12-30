// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Way is how WHMCS reckons in this installation. The settings say a part of it. What
// they do not say, or say otherwise, shows in the bills that were written.
type Way struct {
	// Inclusive says that prices have their taxes in them. Compound says that the second
	// tax counts the first in, and PerLine that taxes are rounded for each line.
	Inclusive, Compound, PerLine bool
	// Continuous says that bills go on although the last one is not paid.
	Continuous bool
	// Lead is how many days before something renews it is billed.
	Lead, DomainLead int
	// Against are settings that say something else than the bills.
	Against []string
}

// Odd is something that does not add up, or cannot be understood.
type Odd struct {
	What string // in words
	// What it is about; 0 for nothing.
	Client, Invoice, Service, Addon, Domain, Item int64
	Is, Should                                    Amount
}

// Test is how often something agreed, and where it did not.
type Test struct {
	Good, All int
	Odd       []Odd
}

// add counts one, and keeps the first ones that do not agree.
func (t *Test) add(good bool, odd func() Odd) {
	t.All++
	if good {
		t.Good++
	} else if len(t.Odd) < mostOdd {
		t.Odd = append(t.Odd, odd())
	}
}

// Agrees says that at least so many of a hundred agree, and that there were any.
func (t *Test) Agrees(ofHundred int) bool { return t.All > 0 && t.Good*100 >= t.All*ofHundred }

const mostOdd = 5_000

// Findings are what the tests found that need nobody but the database itself.
type Findings struct {
	Way Way
	// Bills add up, and what is paid was paid. Credit is that of the clients, against the
	// log of it.
	Bills, Paid, Credit Test
	// Again are the bills of the last twelve months, with their taxes worked out anew from
	// their lines. Days are the days on which something renewed. Last is the last regular bill of
	// each client, made of what they have today.
	Again, Days, Last Test
	// Known says that we understand how this installation reckons: only then is there a sum of
	// what will be billed.
	Known bool
	// Lone are lines and payments whose bill is not there any more.
	LoneLines, LonePayments int
}

// enough is how many of a hundred bills have to agree with what we work out.
const enough = 95

// Find tests the book.
func (b *Book) Find() *Findings {
	f := &Findings{Way: b.way(), LoneLines: b.LoneLines, LonePayments: b.LonePayments}
	year := b.Day.AddDate(-1, 0, 0)
	for _, i := range b.bills() {
		if i.Status == "Draft" {
			continue
		}
		f.Bills.add(i.addsUp(f.Way), func() Odd {
			return Odd{What: "the bill is not the sum of its lines, taxes and credit", Client: i.Client, Invoice: i.ID, Is: i.Total, Should: i.reckon(f.Way).gross.less(i.Credit)}
		})
		if i.Status == "Paid" {
			f.Paid.add(i.Open() == 0, func() Odd {
				return Odd{What: "the bill is paid, and something is open or too much", Client: i.Client, Invoice: i.ID, Is: i.Open()}
			})
		}
		if i.Date.After(year) && len(i.Lines) > 0 && !i.ForOthers() {
			got := i.reckon(f.Way)
			f.Again.add(got.tax == i.Tax && got.tax2 == i.Tax2 && got.gross == i.Gross(), func() Odd {
				return Odd{What: "worked out anew, the bill is another one", Client: i.Client, Invoice: i.ID, Is: i.Gross(), Should: got.gross}
			})
		}
	}
	for _, c := range b.clients() {
		f.Credit.add(c.Credit == b.Logged[c.ID], func() Odd {
			return Odd{What: "the client's credit is not the sum of its log", Client: c.ID, Is: c.Credit, Should: b.Logged[c.ID]}
		})
	}
	b.days(f, year)
	f.Known = len(b.NoSums()) == 0 && f.Again.Agrees(enough) && f.Bills.Agrees(enough)
	if f.Known {
		b.last(f, year)
	}
	return f
}

// bills are the bills, the oldest first, and clients the clients by their numbers.
func (b *Book) bills() []*Invoice {
	out := make([]*Invoice, 0, len(b.Invoices))
	for _, i := range b.Invoices {
		out = append(out, i)
	}
	slices.SortFunc(out, func(x, y *Invoice) int { return cmp.Or(x.Date.Compare(y.Date), cmp.Compare(x.ID, y.ID)) })
	return out
}

func (b *Book) clients() []*Client {
	out := make([]*Client, 0, len(b.Clients))
	for _, c := range b.Clients {
		out = append(out, c)
	}
	slices.SortFunc(out, func(x, y *Client) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

// Gross is what a bill was for, before credit was used for it.
func (i *Invoice) Gross() Amount { return i.Subtotal.plus(i.Tax).plus(i.Tax2) }

// Open is what is still to be paid. Some versions take the credit off the total, and some
// leave it: each bill shows which.
func (i *Invoice) Open() Amount {
	left := i.Total
	if i.Credit != 0 && i.Total == i.Gross() {
		left = left.less(i.Credit)
	}
	return left.less(i.In).plus(i.Out)
}

// ForOthers says that the bill is there to pay other bills with it.
func (i *Invoice) ForOthers() bool {
	return slices.ContainsFunc(i.Lines, func(l Line) bool { return l.Kind == "Invoice" })
}

// addsUp says that a bill's own numbers fit together, whatever its taxes are.
func (i *Invoice) addsUp(w Way) bool {
	if i.Total != i.Gross() && i.Total != i.Gross().less(i.Credit) {
		return false
	}
	if len(i.Lines) == 0 {
		return true // the lines of old bills may be gone
	}
	var sum Amount
	for _, l := range i.Lines {
		sum = sum.plus(l.Amount)
	}
	if w.Inclusive {
		return sum == i.Gross()
	}
	return sum == i.Subtotal
}

// total is a bill that was worked out.
type total struct{ tax, tax2, gross Amount }

// reckon works a bill out from its lines and its rates.
func (i *Invoice) reckon(w Way) total { return w.reckon(i.Lines, i.Rate, i.Rate2) }

const whole = 100_000 // a hundred percent, in thousandths of one

// reckon is how WHMCS's manual says that taxes are worked out.
func (w Way) reckon(lines []Line, rate, rate2 int64) total {
	var out total
	var sum, together Amount
	on := func(a Amount) {
		if w.Inclusive {
			// What is in a price with two taxes is not in the manual. This takes both of them
			// for shares of the same price without them.
			out.tax = out.tax.plus(a.part(rate, whole+rate+rate2))
			out.tax2 = out.tax2.plus(a.part(rate2, whole+rate+rate2))
			return
		}
		one := a.part(rate, whole)
		out.tax = out.tax.plus(one)
		if w.Compound {
			a = a.plus(one)
		}
		out.tax2 = out.tax2.plus(a.part(rate2, whole))
	}
	for _, l := range lines {
		sum = sum.plus(l.Amount)
		if !l.Taxed {
			continue
		}
		if w.PerLine {
			on(l.Amount)
		} else {
			together = together.plus(l.Amount)
		}
	}
	if !w.PerLine {
		on(together)
	}
	if out.gross = sum; !w.Inclusive {
		out.gross = sum.plus(out.tax).plus(out.tax2)
	}
	return out
}

// way finds out how WHMCS reckons here: of all ways, the one with which the most bills of
// the last year come out as they are. Where two do equally well, older bills decide, and then the settings.
func (b *Book) way() Way {
	said := Way{
		Inclusive: b.Settings["TaxType"] == "Inclusive", Compound: b.setting("TaxL2Compound"), PerLine: true, Continuous: b.setting("ContinuousInvoiceGeneration"),
		Lead: b.leadDays("CreateInvoiceDaysBefore", 14),
	}
	said.DomainLead = b.leadDays("CreateDomainInvoiceDaysBefore", said.Lead)
	year := b.Day.AddDate(-1, 0, 0)
	var look, older []*Invoice
	for _, i := range b.Invoices {
		if i.Status != "Draft" && i.Rate > 0 && slices.ContainsFunc(i.Lines, func(l Line) bool { return l.Taxed }) {
			if i.Date.After(year) {
				look = append(look, i)
			} else {
				older = append(older, i)
			}
		}
	}
	best, most, before := said, -1, -1
	for n := range 8 {
		w := said
		w.Inclusive, w.Compound, w.PerLine = said.Inclusive != (n&1 > 0), said.Compound != (n&2 > 0), said.PerLine != (n&4 > 0)
		good := func(all []*Invoice) (n int) {
			for _, i := range all {
				if got := i.reckon(w); got.tax == i.Tax && got.tax2 == i.Tax2 && got.gross == i.Gross() {
					n++
				}
			}
			return n
		}
		// What was long ago says little if the way has changed since. It only counts where the last year says nothing.
		if a, b := good(look), good(older); a > most || a == most && b > before {
			best, most, before = w, a, b
		}
	}
	if best.Inclusive != said.Inclusive {
		best.Against = append(best.Against, "whether taxes are in the prices")
	}
	if best.Compound != said.Compound {
		best.Against = append(best.Against, "whether the second tax counts the first in")
	}
	return best
}

// thing is something that renews: a service, an addon or a domain.
type thing struct {
	kind string // Hosting, Addon or Domain
	id   int64
}

func (l Line) thing() (thing, bool) {
	switch l.Kind {
	case "Hosting", "Addon", "Domain":
		return thing{l.Kind, l.For}, true
	case "DomainRegister", "DomainTransfer":
		return thing{"Domain", l.For}, true
	}
	return thing{}, false
}

// later adds a cycle to a day, as PHP does it: 29 January and a month are 1 March.
func later(d time.Time, months int) time.Time { return d.AddDate(0, months, 0) }

// days tests the days on which things renewed in the last year.
func (b *Book) days(f *Findings, year time.Time) {
	cycle := map[thing]int{}
	for _, s := range b.Services {
		cycle[thing{"Hosting", s.ID}] = months[s.Cycle]
	}
	for _, a := range b.Addons {
		cycle[thing{"Addon", a.ID}] = months[a.Cycle]
	}
	for _, d := range b.Domains {
		cycle[thing{"Domain", d.ID}] = 12 * int(min(d.Years, 10)) //nolint:gosec // ten at most
	}
	billed := map[thing][]time.Time{}
	where := map[thing]*Invoice{}
	for _, i := range b.bills() {
		if i.Status == "Draft" {
			continue
		}
		for _, l := range i.Lines {
			if t, ok := l.thing(); ok && cycle[t] > 0 && !l.Due.Before(later(year, -cycle[t])) && !l.Due.IsZero() {
				billed[t] = append(billed[t], l.Due)
				where[t] = i
			}
		}
	}
	for t, days := range billed {
		slices.SortFunc(days, time.Time.Compare)
		for n := 1; n < len(days); n++ {
			if days[n].Before(year) || days[n].Equal(days[n-1]) {
				continue
			}
			f.Days.add(days[n].Equal(later(days[n-1], cycle[t])), func() Odd {
				o := Odd{What: fmt.Sprintf("it renewed on %s, and before that on %s", days[n].Format(time.DateOnly), days[n-1].Format(time.DateOnly)), Client: where[t].Client}
				o.about(t)
				return o
			})
		}
	}
	slices.SortFunc(f.Days.Odd, func(x, y Odd) int {
		return cmp.Or(cmp.Compare(x.Client, y.Client), cmp.Compare(x.Service, y.Service), cmp.Compare(x.Addon, y.Addon), cmp.Compare(x.Domain, y.Domain), cmp.Compare(x.What, y.What))
	})
}

func (o *Odd) about(t thing) {
	switch t.kind {
	case "Hosting":
		o.Service = t.id
	case "Addon":
		o.Addon = t.id
	case "Domain":
		o.Domain = t.id
	}
}

// last makes the last regular bill of each client anew, from what they have today. This is
// the code that says what comes, tried on what has come.
func (b *Book) last(f *Findings, year time.Time) {
	last := map[int64]*Invoice{}
	for _, i := range b.bills() {
		if i.Status == "Draft" || !i.Date.After(year) || len(i.Lines) == 0 {
			continue
		}
		if regular := !slices.ContainsFunc(i.Lines, func(l Line) bool {
			_, ok := l.thing()
			return !ok && l.Kind != "GroupDiscount" || l.Kind == "DomainRegister" || l.Kind == "DomainTransfer"
		}); regular {
			last[i.Client] = i
		}
	}
	price := map[thing]Renewal{}
	for _, r := range b.renewals(f.Way) {
		if t, ok := (Line{Kind: r.Kind, For: r.ID}).thing(); ok {
			price[t] = r
		}
	}
	for _, c := range b.clients() {
		i := last[c.ID]
		if i == nil {
			continue
		}
		var lines []Line
		gone := false
		for _, l := range i.Lines {
			if t, ok := l.thing(); ok {
				r, there := price[t]
				gone = gone || !there
				lines = append(lines, r.lines(l.Due)...)
			}
		}
		if gone {
			continue // something on it has ended since
		}
		one, two := b.rates(c)
		got := f.Way.reckon(lines, one, two)
		f.Last.add(got.gross == i.Gross(), func() Odd {
			o := Odd{What: "made of what the client has today, the last bill is another one", Client: c.ID, Invoice: i.ID, Is: i.Gross(), Should: got.gross}
			if one != i.Rate || two != i.Rate2 {
				o.What = "the client's taxes are others today than on the last bill"
			}
			return o
		})
	}
}

// rates are the taxes of a client, by the rules: those of their state before those of their
// country, and these before those that hold everywhere.
func (b *Book) rates(c *Client) (one, two int64) {
	if c.Exempt || !b.setting("TaxEnabled") {
		return 0, 0
	}
	rate := func(level int64) int64 {
		best, found := 0, int64(0)
		for _, t := range b.Taxes {
			n := 0
			switch {
			case t.Level != level:
				continue
			case t.Country == c.Country && t.State != "" && t.State == c.State:
				n = 3
			case t.Country == c.Country && t.State == "":
				n = 2
			case t.Country == "":
				n = 1
			}
			if n > best {
				best, found = n, t.Rate
			}
		}
		return found
	}
	return rate(1), rate(2)
}
