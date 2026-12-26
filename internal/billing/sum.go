// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// Line is something that is billed.
type Line struct {
	Description string
	Quantity    int
	// Price is what one costs, with the tax in it or not.
	Price       money.Amount
	TaxIncluded bool
	// ByHand says that people did it, and not a program.
	ByHand bool
	// From and To are the days that it is for; nil for what is done at once.
	From, To     *time.Time
	Subscription *uuid.UUID

	// Net and Tax are filled in by Sum: the line without its tax, and which of the bill's
	// taxes it has, counted from 1.
	Net money.Amount
	Tax int
}

// Taxed is how much of a bill is taxed in one way.
type Taxed struct {
	Kind    tax.Kind
	Country string
	Name    string
	Rate    tax.Rate
	Net     money.Amount
	Tax     money.Amount
}

func (t Taxed) same(d tax.Decision) bool {
	return t.Kind == d.Kind && t.Country == d.Country && t.Name == d.Name && t.Rate == d.Rate
}

// Total is a bill with all that is on it.
type Total struct {
	Lines []Line
	Taxes []Taxed

	Net, Tax, Gross money.Amount
}

var errNoLines = errors.New("a bill needs a line")

// Sum works a bill out. The tax is counted once for each rate, and not for each line, so
// that rounding does not add up: three times 0.01 lost would be a cent that nobody can
// explain. What is left of prices with tax in them is shared by their lines, so that the
// lines are the net of the bill to the cent, as e-invoices ask for.
func Sum(currency string, lines []Line, decide func(byHand bool) tax.Decision) (Total, error) {
	if len(lines) == 0 {
		return Total{}, errNoLines
	}
	zero, err := money.New(0, currency)
	if err != nil {
		return Total{}, err
	}
	out := Total{Lines: append([]Line(nil), lines...), Net: zero, Tax: zero}
	// For each tax: what comes with it inside, which lines these are, and what is without.
	var (
		inside, without []money.Amount
		within          [][]int
	)
	for i := range out.Lines {
		l := &out.Lines[i]
		whole, err := l.Price.Times(int64(l.Quantity))
		if err != nil {
			return Total{}, err
		}
		d := decide(l.ByHand)
		at := -1
		for j, t := range out.Taxes {
			if t.same(d) {
				at = j
			}
		}
		if at < 0 {
			at = len(out.Taxes)
			out.Taxes = append(out.Taxes, Taxed{Kind: d.Kind, Country: d.Country, Name: d.Name, Rate: d.Rate})
			inside, without, within = append(inside, zero), append(without, zero), append(within, nil)
		}
		l.Tax = at + 1
		if d.Inside(l.TaxIncluded) {
			within[at] = append(within[at], i)
			inside[at], err = inside[at].Add(whole)
			l.Net = whole // its weight, for now
		} else {
			var priced tax.Taxed
			if priced, err = d.Price(whole, l.TaxIncluded); err == nil {
				l.Net = priced.Net
				without[at], err = without[at].Add(priced.Net)
			}
		}
		if err != nil {
			return Total{}, err
		}
	}
	for j := range out.Taxes {
		t := &out.Taxes[j]
		if err := t.sum(inside[j], without[j]); err != nil {
			return Total{}, err
		}
		if err := out.share(within[j], inside[j], *t, without[j]); err != nil {
			return Total{}, err
		}
		if out.Net, err = out.Net.Add(t.Net); err != nil {
			return Total{}, err
		}
		if out.Tax, err = out.Tax.Add(t.Tax); err != nil {
			return Total{}, err
		}
	}
	out.Gross, err = out.Net.Add(out.Tax)
	return out, err
}

// sum works out how much tax there is in one amount and on another.
func (t *Taxed) sum(inside, without money.Amount) error {
	in, err := t.Rate.In(inside)
	if err != nil {
		return err
	}
	on, err := t.Rate.On(without)
	if err != nil {
		return err
	}
	if t.Tax, err = in.Add(on); err != nil {
		return err
	}
	less, err := in.Neg()
	if err != nil {
		return err
	}
	if t.Net, err = inside.Add(less); err != nil {
		return err
	}
	t.Net, err = t.Net.Add(without)
	return err
}

// share gives the lines whose prices have tax in them their parts of what is left without
// it.
func (t *Total) share(lines []int, inside money.Amount, of Taxed, without money.Amount) error {
	if len(lines) == 0 || inside.IsZero() {
		return nil // nothing, or all of it free: their net is zero already
	}
	less, err := without.Neg()
	if err != nil {
		return err
	}
	net, err := of.Net.Add(less)
	if err != nil {
		return err
	}
	weights := make([]int64, len(lines))
	for i, l := range lines {
		weights[i] = t.Lines[l].Net.Units()
	}
	parts, err := net.Share(weights...)
	if err != nil {
		return err
	}
	for i, l := range lines {
		t.Lines[l].Net = parts[i]
	}
	return nil
}
