// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"errors"
	"math/big"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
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
	// Places is what the tax is made of, if somebody else said it. It has no rate then.
	Places []pay.PlaceTax

	byHand bool
	// first is the net that the bill had, before some of it was taken back.
	first money.Amount
}

func (t Taxed) same(d tax.Decision, byHand bool) bool {
	return t.Kind == d.Kind && t.Country == d.Country && t.Name == d.Name && t.Rate == d.Rate &&
		(t.Kind != tax.Asked || t.byHand == byHand) // whoever is asked tells the two apart
}

// on is the tax on a part of the net, and in is the tax that is inside a part of the gross.
func (t Taxed) on(net money.Amount) (money.Amount, error) {
	if t.Kind == tax.Asked {
		return portion(net, t.Tax.Units(), t.Net.Units())
	}
	return t.Rate.On(net)
}

func (t Taxed) in(gross money.Amount) (money.Amount, error) {
	if t.Kind == tax.Asked {
		return portion(gross, t.Tax.Units(), t.Net.Units()+t.Tax.Units())
	}
	return t.Rate.In(gross)
}

// portion is of/whole of an amount, to the nearest unit.
func portion(a money.Amount, of, whole int64) (money.Amount, error) {
	if whole == 0 {
		return money.New(0, a.Currency())
	}
	return money.New(round(new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(a.Units()), big.NewInt(of)), big.NewInt(whole))), a.Currency())
}

// taxes says how lines are taxed.
type taxes struct {
	decide func(byHand bool) tax.Decision
	// ask returns what somebody else says of a tax. Without it, that tax is left out, which is
	// for showing what something will cost.
	ask func([]pay.SalePart) (pay.TaxAnswer, error)
}

// Total is a bill with all that is on it.
type Total struct {
	Lines []Line
	Taxes []Taxed

	Net, Tax, Gross money.Amount
	// Calculation is the name of what somebody else worked out. PlusTax says that they were not
	// asked, and that a tax comes on top.
	Calculation string
	PlusTax     bool
}

var errNoLines = errors.New("a bill needs a line")

// Sum works a bill out. The tax is counted once for each rate, and not for each line, so
// that rounding does not add up: three times 0.01 lost would be a cent that nobody can
// explain. What is left of prices with tax in them is shared by their lines, so that the
// lines are the net of the bill to the cent, as e-invoices ask for.
func Sum(currency string, lines []Line, how taxes) (Total, error) {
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
		d := how.decide(l.ByHand)
		at := -1
		for j, t := range out.Taxes {
			if t.same(d, l.ByHand) {
				at = j
			}
		}
		if at < 0 {
			at = len(out.Taxes)
			out.Taxes = append(out.Taxes, Taxed{Kind: d.Kind, Country: d.Country, Name: d.Name, Rate: d.Rate, Net: zero, Tax: zero, byHand: l.ByHand})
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
	if err := out.askFor(without, how.ask); err != nil {
		return Total{}, err
	}
	for j := range out.Taxes {
		t := &out.Taxes[j]
		if t.Kind != tax.Asked {
			if err := t.sum(inside[j], without[j]); err != nil {
				return Total{}, err
			}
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

// askFor fills in the taxes that somebody else says, on what comes without them.
func (t *Total) askFor(without []money.Amount, ask func([]pay.SalePart) (pay.TaxAnswer, error)) error {
	var parts []pay.SalePart
	for j := range t.Taxes {
		x := &t.Taxes[j]
		if x.Kind != tax.Asked {
			continue
		}
		if x.Net = without[j]; !x.Net.IsZero() {
			parts = append(parts, pay.SalePart{Name: strconv.Itoa(j + 1), Net: x.Net, ByHand: x.byHand})
		}
	}
	if len(parts) == 0 {
		return nil
	}
	if ask == nil {
		t.PlusTax = true
		return nil
	}
	said, err := ask(parts)
	if err != nil {
		return err
	}
	t.Calculation = said.Calculation
	for _, p := range parts {
		n, err := strconv.Atoi(p.Name)
		if err != nil {
			return err
		}
		x := said.Parts[p.Name]
		t.Taxes[n-1].Tax, t.Taxes[n-1].Places = x.Tax, x.Places
	}
	return nil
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
