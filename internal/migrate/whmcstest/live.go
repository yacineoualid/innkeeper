// SPDX-License-Identifier: AGPL-3.0-only

package whmcstest

import (
	"fmt"
	"slices"
	"time"
)

// cycles is how many months the cycles have that come again.
var cycles = map[string]int{"Monthly": 1, "Quarterly": 3, "Semi-Annually": 6, "Annually": 12, "Biennially": 24, "Triennially": 36}

// live goes through the days, from the first to the last. If all are on time,
// each bill is paid on the day on which it is written, and nothing is made up any
// more.
func (h *Host) live(first, last time.Time, onTime bool) {
	h.of = make([]things, len(h.Clients)+1)
	for i, s := range h.Services {
		h.of[s.Client].services = append(h.of[s.Client].services, i)
	}
	for i, x := range h.Extras {
		h.of[x.Client].extras = append(h.of[x.Client].extras, i)
	}
	for i, x := range h.Domains {
		h.of[x.Client].domains = append(h.of[x.Client].domains, i)
	}
	for i, x := range h.Items {
		h.of[x.Client].items = append(h.of[x.Client].items, i)
	}
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		if !onTime {
			h.happens(d)
		}
		h.pay(d, onTime)
		h.bill(d)
		if onTime {
			// What is paid may be due again: whoever was behind gets several.
			for n := len(h.Invoices) + 1; n != len(h.Invoices); {
				n = len(h.Invoices)
				h.pay(d, true)
				h.bill(d)
			}
		} else {
			h.suspend(d)
		}
	}
}

// Future lives another year, in which everybody pays on time, and returns what
// each client is billed for until the same day next year.
func (h *Host) Future() map[int]int64 {
	f := *h
	f.Clients, f.Services, f.Extras, f.Domains, f.Items = slices.Clone(h.Clients), slices.Clone(h.Services), slices.Clone(h.Extras), slices.Clone(h.Domains), slices.Clone(h.Items)
	f.Invoices, f.Money, f.Credits = slices.Clone(h.Invoices), slices.Clone(h.Money), slices.Clone(h.Credits)
	f.billed = map[string]bool{}
	for k := range h.billed {
		f.billed[k] = true
	}
	end := h.Today.AddDate(1, 0, 0)
	f.live(h.Today.AddDate(0, 0, 1), end, true)
	out := map[int]int64{}
	for i := len(h.Invoices); i < len(f.Invoices); i++ {
		if x := &f.Invoices[i]; !x.Due.After(end) {
			out[x.Client] += x.Gross()
		}
	}
	return out
}

func (h *Host) clientOf(id int) *Client { return &h.Clients[id-1] }

// happens is what people do on a day.
func (h *Host) happens(d time.Time) {
	r := h.chance
	if len(h.Clients) == 0 {
		return
	}
	switch c := &h.Clients[r.Intn(len(h.Clients))]; {
	case c.Status != "Active" || c.Since.After(d):
	case r.Intn(40) == 0: // somebody pays in advance
		h.write(d, d, c, "banktransfer", []Line{{Kind: "AddFunds", Text: "Add Funds", Amount: int64(1000 * (1 + r.Intn(5))), Due: d}})
	case r.Intn(60) == 0: // the staff give something
		h.credit(c, d, "Sorry for "+word(r, 6), int64(100*(1+r.Intn(20))))
	case d.After(h.Today.AddDate(0, 0, -20)): // one bill for all that is open
		var all []Line
		for i := range h.Invoices {
			if x := &h.Invoices[i]; x.Client == c.ID && x.Status == "Unpaid" && !x.forOthers() {
				all = append(all, Line{Kind: "Invoice", Text: fmt.Sprintf("Invoice #%d", x.ID), For: x.ID, Amount: x.Open(), Due: d})
			}
		}
		if len(all) > 1 {
			h.write(d, d, c, "banktransfer", all)
			h.Invoices[len(h.Invoices)-1].payOn = time.Time{}
		}
	}
	if s := r.Intn(25 * len(h.Services)); s < len(h.Services) && cycles[h.Services[s].Cycle] > 0 && d.After(h.Today.AddDate(0, -3, 0)) {
		h.Services[s].Ends = h.Services[s].Status == "Active"
	}
}

func key(kind string, id int, due time.Time) string {
	return fmt.Sprintf("%s %d %s", kind, id, due.Format(time.DateOnly))
}

// due is something that is to be on a bill.
type due struct {
	line    Line
	gateway string
}

// bill writes what is due within the days before.
func (h *Host) bill(d time.Time) {
	for at := range h.Clients {
		c := &h.Clients[at]
		if c.Status != "Active" || c.Since.After(d) {
			continue
		}
		var all []due
		add := func(kind string, id int, text, gateway string, amount int64, taxed bool, on time.Time) {
			h.billed[key(kind, id, on)] = true
			all = append(all, due{Line{Kind: kind, Text: text, For: id, Amount: amount, Taxed: taxed, Due: on}, gateway})
			if g := h.discount(c); g > 0 && kind != "Item" {
				all = append(all, due{Line{Kind: "GroupDiscount", Text: "Group Discount", For: id, Amount: -half(amount*g, 10000), Taxed: taxed, Due: on}, gateway})
			}
		}
		// ready says for which day something is billed, if it is.
		ready := func(kind string, id int, status string, next, nextInvoice *time.Time, months, lead int) (time.Time, bool) {
			on := *next
			if h.Rules.Continuous {
				on = *nextInvoice
			}
			if on.IsZero() || on.AddDate(0, 0, -lead).After(d) || status != "Active" && (status != "Suspended" || !h.Rules.Continuous) || h.billed[key(kind, id, on)] {
				return on, false
			}
			if h.Rules.Continuous {
				if months == 0 {
					*nextInvoice = time.Time{}
				} else {
					*nextInvoice = on.AddDate(0, months, 0)
				}
			}
			return on, true
		}
		of := h.of[c.ID]
		for _, i := range of.services {
			s := &h.Services[i]
			p := h.Products[s.Product-1]
			if s.Ends && s.Status == "Active" {
				if !s.Next.After(d) {
					s.Status = "Cancelled"
				}
				continue
			}
			if on, yes := ready("Hosting", s.ID, s.Status, &s.Next, &s.NextInvoice, cycles[s.Cycle], h.Rules.Lead); yes {
				add("Hosting", s.ID, p.Name+" - "+s.Domain, s.Gateway, s.Price, p.Taxed, on)
				if p.Setup > 0 && on.Equal(s.Since) {
					all = append(all, due{Line{Kind: "Setup", Text: p.Name + " Setup Fee", For: s.ID, Amount: p.Setup, Taxed: p.Taxed, Due: on}, s.Gateway})
				}
			}
			for _, j := range of.extras {
				if x := &h.Extras[j]; x.Service == s.ID {
					x.Status = s.Status // it goes with its service
					if on, yes := ready("Addon", x.ID, x.Status, &x.Next, &x.NextInvoice, cycles[x.Cycle], h.Rules.Lead); yes {
						add("Addon", x.ID, x.Name, x.Gateway, x.Price, x.Taxed, on)
					}
				}
			}
		}
		for _, i := range of.domains {
			if x := &h.Domains[i]; !x.Leave {
				if on, yes := ready("Domain", x.ID, x.Status, &x.Ends, &x.NextInvoice, 12*x.Years, h.Rules.DomainLead); yes {
					kind := "Domain"
					if on.Equal(x.Since) {
						kind = "DomainRegister"
					}
					h.billed[key("Domain", x.ID, on)] = true
					add(kind, x.ID, x.Name, x.Gateway, x.Price, h.Rules.TaxDomains, on)
				}
			}
		}
		with := due{gateway: "banktransfer"} // the next bill, if there is one today
		if len(all) > 0 {
			with = all[0]
		}
		h.items(d, c, with.line.Due, func(i *Item, on time.Time) {
			gateway := "banktransfer"
			if i.Action == 2 {
				gateway = with.gateway
			}
			all = append(all, due{Line{Kind: "Item", Text: i.Text, For: i.ID, Amount: i.Amount, Taxed: h.Rules.TaxItems, Due: on}, gateway})
		})
		// One bill for each day and way to pay, unless they want them apart.
		for len(all) > 0 {
			first, rest := all[0], []due(nil)
			lines := []Line{first.line}
			for _, x := range all[1:] {
				part := x.line.Kind == "GroupDiscount" || x.line.Kind == "Setup"
				if x.line.Due.Equal(first.line.Due) && x.gateway == first.gateway && (!h.separate(c) || part && x.line.For == first.line.For) {
					lines = append(lines, x.line)
				} else {
					rest = append(rest, x)
				}
			}
			h.write(d, first.line.Due, c, first.gateway, lines)
			all = rest
		}
	}
}

func (h *Host) discount(c *Client) int64 {
	if c.Group == 0 {
		return 0
	}
	return h.Groups[c.Group-1].Discount
}

func (h *Host) separate(c *Client) bool {
	return c.Separate || c.Group > 0 && h.Groups[c.Group-1].Separate
}

// items goes through what is billed by hand. Next is the day of the client's next bill, if it is
// written now.
func (h *Host) items(d time.Time, c *Client, next time.Time, add func(*Item, time.Time)) {
	for _, n := range h.of[c.ID].items {
		i := &h.Items[n]
		if i.On.After(d.AddDate(0, 0, h.Rules.Lead)) || i.Action != 4 && i.Billed > 0 {
			continue
		}
		switch i.Action {
		case 1:
			if i.On.After(d) {
				continue
			}
			add(i, d)
		case 2:
			if i.On.After(d) || next.IsZero() {
				continue
			}
			add(i, next)
		case 3:
			add(i, i.On)
		case 4:
			if i.Times > 0 && i.Billed >= i.Times {
				continue
			}
			add(i, i.On)
			switch i.Unit {
			case "Weeks":
				i.On = i.On.AddDate(0, 0, 7*i.Every)
			case "Months":
				i.On = i.On.AddDate(0, i.Every, 0)
			case "Years":
				i.On = i.On.AddDate(i.Every, 0, 0)
			}
		}
		i.Billed++
	}
}

// half is a/b, and a half is rounded away from zero.
func half(a, b int64) int64 {
	if a < 0 {
		return -half(-a, b)
	}
	return (2*a + b) / (2 * b)
}

// rates are the taxes of a client.
func (h *Host) rates(c *Client) (one, two int64) {
	if c.Exempt {
		return 0, 0
	}
	for _, t := range h.Taxes {
		if t.Country != c.Country || t.State != "" && t.State != c.State {
			continue
		}
		if t.Level == 1 {
			one = t.Rate
		} else {
			two = t.Rate
		}
	}
	return one, two
}

// write writes a bill.
func (h *Host) write(on, dueOn time.Time, c *Client, gateway string, lines []Line) {
	i := Invoice{ID: 1000 + len(h.Invoices), Client: c.ID, Date: on, Due: dueOn, Lines: lines, Status: "Unpaid", Gateway: gateway}
	i.Rate, i.Rate2 = h.rates(c)
	var sum int64
	var taxed []int64
	for _, l := range lines {
		sum += l.Amount
		if !l.Taxed {
			continue
		}
		if h.Rules.PerLine || len(taxed) == 0 {
			taxed = append(taxed, l.Amount)
		} else {
			taxed[0] += l.Amount
		}
	}
	const whole = 100_000
	for _, a := range taxed {
		if h.Rules.Inclusive {
			i.Tax += half(a*i.Rate, whole+i.Rate)
			continue
		}
		one := half(a*i.Rate, whole)
		i.Tax += one
		if h.Rules.Compound {
			a += one
		}
		i.Tax2 += half(a*i.Rate2, whole)
	}
	i.Subtotal = sum
	if h.Rules.Inclusive {
		i.Subtotal -= i.Tax
	}
	if r := h.chance; true {
		switch k := r.Intn(100); {
		case k < 3: // never
		case k < 6: // a part of it, and that was all
			i.payOn, i.pays = dueOn, 40
		case k < 9: // too much
			i.payOn, i.pays = dueOn, 110
		case k < 20: // late
			i.payOn, i.pays = dueOn.AddDate(0, 0, 1+r.Intn(20)), 100
		default:
			i.payOn, i.pays = dueOn.AddDate(0, 0, -r.Intn(10)), 100
		}
		i.suspendOn = dueOn.AddDate(0, 0, 5)
	}
	// Credit is used by itself.
	forCredit := slices.ContainsFunc(lines, func(l Line) bool { return l.Kind == "AddFunds" || l.Kind == "Invoice" })
	if use := min(c.Credit, i.Gross()); use > 0 && !forCredit {
		i.Credit = use
		h.credit(c, on, fmt.Sprintf("Credit Applied to Invoice #%d", i.ID), -use)
	}
	i.Total = i.Gross()
	if !h.Rules.CreditBeside {
		i.Total -= i.Credit
	}
	h.Invoices = append(h.Invoices, i)
	if x := &h.Invoices[len(h.Invoices)-1]; x.Open() == 0 {
		h.paid(x, on)
	}
}

func (h *Host) credit(c *Client, on time.Time, text string, amount int64) {
	c.Credit += amount
	h.Credits = append(h.Credits, Credited{c.ID, on, text, amount})
}

// pay has clients pay.
func (h *Host) pay(d time.Time, all bool) {
	for n := range h.Invoices {
		i := &h.Invoices[n]
		if i.Status != "Unpaid" || i.forOthers() && !all || !all && (i.payOn.IsZero() || i.payOn.After(d)) {
			continue
		}
		if i.forOthers() {
			i.Status = "Cancelled" // each of the others is paid by itself
			continue
		}
		amount := i.Open()
		if !all {
			amount = i.Open() * i.pays / 100
			i.payOn = time.Time{}
		}
		if amount <= 0 {
			continue
		}
		over := max(0, amount-i.Open())
		h.Money = append(h.Money, Transaction{Client: i.Client, Invoice: i.ID, On: d, Gateway: i.Gateway, Text: "Invoice Payment", In: amount - over})
		i.got += amount - over
		if over > 0 {
			h.Money = append(h.Money, Transaction{Client: i.Client, On: d, Gateway: i.Gateway, Text: "Overpayment", In: over})
			h.credit(h.clientOf(i.Client), d, fmt.Sprintf("Invoice #%d Overpayment", i.ID), over)
		}
		if i.Open() == 0 {
			h.paid(i, d)
		}
	}
}

// paid moves on what the bill was for.
func (h *Host) paid(i *Invoice, on time.Time) {
	i.Status, i.Paid = "Paid", on
	for _, l := range i.Lines {
		switch l.Kind {
		case "Hosting":
			s := &h.Services[l.For-1]
			was := s.Next
			s.Next = time.Time{}
			if n := cycles[s.Cycle]; n > 0 {
				s.Next = later(was, l.Due.AddDate(0, n, 0))
			}
			if s.Status == "Suspended" {
				s.Status = "Active"
			}
		case "Addon":
			x := &h.Extras[l.For-1]
			x.Next = later(x.Next, l.Due.AddDate(0, cycles[x.Cycle], 0))
		case "Domain", "DomainRegister":
			x := &h.Domains[l.For-1]
			x.Ends = later(x.Ends, l.Due.AddDate(x.Years, 0, 0))
		case "AddFunds":
			h.credit(h.clientOf(i.Client), on, "Add Funds", l.Amount)
		}
	}
}

// later is the later of two days: an old bill that is paid late moves nothing back.
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// suspend stops what is not paid, ends it later, and now and then the staff
// cancel or refund a bill.
func (h *Host) suspend(d time.Time) {
	for n := range h.Invoices {
		i := &h.Invoices[n]
		if i.Status == "Unpaid" && i.suspendOn.Equal(d) {
			for _, l := range i.Lines {
				if l.Kind == "Hosting" && h.Services[l.For-1].Status == "Active" {
					h.Services[l.For-1].Status = "Suspended"
				}
			}
		}
		if i.Status == "Unpaid" && i.Due.AddDate(0, 0, 60).Equal(d) {
			for _, l := range i.Lines {
				if l.Kind == "Hosting" {
					h.Services[l.For-1].Status = "Terminated"
				}
			}
			if i.got == 0 && i.Credit == 0 && !h.Rules.Settled && h.chance.Intn(2) == 0 {
				i.Status = "Cancelled"
			}
		}
		if i.Status == "Paid" && i.Paid.AddDate(0, 0, 9).Equal(d) && i.Credit == 0 && h.chance.Intn(80) == 0 {
			i.Status = "Refunded"
			h.Money = append(h.Money, Transaction{Client: i.Client, Invoice: i.ID, On: d, Gateway: i.Gateway, Text: "Refund of Transaction", Out: i.got})
			i.got = 0
		}
	}
}
