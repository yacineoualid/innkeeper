// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"math/big"
	"slices"
	"time"
)

// billed is a bill for the tax office. Its tax belongs to the day on which it was paid, or to
// the end of what it is for, whichever comes first (ADR-0047, decision 21).
type billed struct {
	parts []part
	// taxes are the taxes of the bill, by their places on it.
	taxes map[int32]int64
	// back is what credit notes took back, and paid what was paid, or taken back again: both
	// by their days, the first one first.
	back []taken
	paid []payment
}

// part is a line: on is the last day of what it is for.
type part struct {
	position, tax int32
	net           int64
	on            time.Time
}

// taken is what a credit note took back of a line, or of a tax.
type taken struct {
	on time.Time
	// line is 0 for a tax.
	line, tax int32
	amount    int64
}

type payment struct {
	on     time.Time
	amount int64
}

// share is how much of a tax is charged.
type share struct{ net, tax int64 }

// upTo is what of each tax belongs to the time that ends with a day, that day included. The
// figures of a quarter are what it has more at the end of the quarter than before it, so
// nothing is lost by rounding, and nothing counts twice. If it is less, that corrects what
// was said before.
func (b billed) upTo(day time.Time) map[int32]share {
	in := func(t time.Time) bool { return !t.After(day) }
	nets, taxes := make([]int64, len(b.parts)), map[int32]int64{}
	var whole, paid int64
	for i, p := range b.parts {
		nets[i] = p.net
	}
	for t, amount := range b.taxes {
		taxes[t] = amount
	}
	for _, c := range b.back {
		if !in(c.on) {
			continue
		}
		if c.line == 0 {
			taxes[c.tax] -= c.amount
			continue
		}
		for i, p := range b.parts {
			if p.position == c.line {
				nets[i] -= c.amount
			}
		}
	}
	for _, n := range nets {
		whole += n
	}
	for _, t := range taxes {
		whole += t
	}
	for _, p := range b.paid {
		if in(p.on) {
			paid += p.amount
		}
	}
	early := new(big.Rat)
	if whole > 0 && paid > 0 {
		early.SetFrac64(min(paid, whole), whole)
	}
	sums, all := map[int32]*big.Rat{}, map[int32]int64{}
	for i, p := range b.parts {
		if sums[p.tax] == nil {
			sums[p.tax] = new(big.Rat)
		}
		n := new(big.Rat).SetInt64(nets[i])
		if !in(p.on) {
			n.Mul(n, early)
		}
		sums[p.tax].Add(sums[p.tax], n)
		all[p.tax] += nets[i]
	}
	out := map[int32]share{}
	for t, sum := range sums {
		if all[t] <= 0 {
			continue // all of it was taken back
		}
		of := new(big.Rat).Mul(sum, new(big.Rat).SetFrac64(taxes[t], all[t]))
		out[t] = share{net: round(sum), tax: round(of)}
	}
	return out
}

// between is what of each tax belongs to a time, whose first and last days are in it.
func (b billed) between(first, last time.Time) map[int32]share {
	out := b.upTo(last)
	for t, was := range b.upTo(first.AddDate(0, 0, -1)) {
		s := out[t]
		out[t] = share{net: s.net - was.net, tax: s.tax - was.tax}
	}
	return out
}

// chargedOn is the last day before another on which more of a tax was charged: what is taken
// back later corrects the figures of the time which that day is in.
func (b billed) chargedOn(tax int32, before time.Time) time.Time {
	var days []time.Time
	for _, p := range b.parts {
		days = append(days, p.on)
	}
	for _, p := range b.paid {
		days = append(days, p.on)
	}
	slices.SortFunc(days, func(a, b time.Time) int { return b.Compare(a) })
	for _, d := range days {
		if d.Before(before) && b.upTo(d)[tax].net > b.upTo(d.AddDate(0, 0, -1))[tax].net {
			return d
		}
	}
	return before.AddDate(0, 0, -1)
}
