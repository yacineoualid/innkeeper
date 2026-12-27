// SPDX-License-Identifier: AGPL-3.0-only

// Package money has amounts of money (ADR-0045, decisions 1 to 4). An amount is a whole
// number of the smallest unit of its currency: 1190 and EUR is 11.90 euros. There are no
// fractions and no floating point numbers, so nothing is ever lost by rounding.
package money

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
)

// Currency is one that people pay in.
type Currency struct {
	Code string
	Name string
	// Decimals is how many digits are after the point: 2 for euros, none for yen.
	Decimals int
}

// Currencies returns all, by their codes.
func Currencies() []Currency { return slices.Clone(currencies) }

// CurrencyOf returns the currency with a code, such as "EUR".
func CurrencyOf(code string) (Currency, bool) {
	i, ok := slices.BinarySearchFunc(currencies, code, func(c Currency, code string) int { return strings.Compare(c.Code, code) })
	if !ok {
		return Currency{}, false
	}
	return currencies[i], true
}

var (
	// ErrCurrency is about a code that is no currency's.
	ErrCurrency = errors.New("this is no currency")
	// ErrMixed is the answer to whoever adds euros to dollars.
	ErrMixed = errors.New("two currencies do not add up")
	// ErrTooLarge is about an amount that has no room.
	ErrTooLarge = errors.New("the amount is too large")
)

// Amount is money in one currency. The zero Amount is no money in no currency, and adds
// up with nothing.
type Amount struct {
	units    int64
	currency string
}

// New returns an amount of units, which are the smallest that the currency has.
func New(units int64, currency string) (Amount, error) {
	if _, ok := CurrencyOf(currency); !ok {
		return Amount{}, fmt.Errorf("%w: %.10q", ErrCurrency, currency)
	}
	return Amount{units, currency}, nil
}

// Parse reads a decimal number, as others write their prices: "9.77". What is less than the
// currency's smallest unit is rounded away from zero, so that a cost is never too low.
func Parse(text, currency string) (Amount, error) {
	c, ok := CurrencyOf(currency)
	if !ok {
		return Amount{}, fmt.Errorf("%w: %.10q", ErrCurrency, currency)
	}
	digits, minus := strings.CutPrefix(text, "-")
	whole, part, dot := strings.Cut(digits, ".")
	if whole == "" || dot && part == "" || len(digits) > 40 || strings.Trim(whole+part, "0123456789") != "" {
		return Amount{}, fmt.Errorf("%.20q is no amount", text)
	}
	more := false
	if len(part) > c.Decimals {
		part, more = part[:c.Decimals], strings.Trim(part[c.Decimals:], "0") != ""
	}
	units, err := strconv.ParseInt(whole+part+strings.Repeat("0", c.Decimals-len(part)), 10, 64)
	if err != nil || more && units == math.MaxInt64 {
		return Amount{}, ErrTooLarge
	}
	if more {
		units++
	}
	if minus {
		units = -units
	}
	return Amount{units, currency}, nil
}

// Units returns the amount in the currency's smallest unit.
func (a Amount) Units() int64 { return a.units }

// Currency returns the currency's code.
func (a Amount) Currency() string { return a.currency }

// IsZero reports whether it is no money, in whatever currency.
func (a Amount) IsZero() bool { return a.units == 0 }

// String writes it as "11.90 EUR", for logs. People read it in their own way.
func (a Amount) String() string {
	digits, sign := strconv.FormatInt(a.units, 10), ""
	if a.units < 0 {
		digits, sign = digits[1:], "-"
	}
	if c, _ := CurrencyOf(a.currency); c.Decimals > 0 {
		if short := c.Decimals + 1 - len(digits); short > 0 {
			digits = strings.Repeat("0", short) + digits
		}
		at := len(digits) - c.Decimals
		digits = digits[:at] + "." + digits[at:]
	}
	return strings.TrimSpace(sign + digits + " " + a.currency)
}

// Add returns the sum of two amounts in one currency.
func (a Amount) Add(b Amount) (Amount, error) {
	if a.currency != b.currency {
		return Amount{}, fmt.Errorf("%w: %s and %s", ErrMixed, a, b)
	}
	sum := a.units + b.units
	if (sum > a.units) != (b.units > 0) && b.units != 0 {
		return Amount{}, ErrTooLarge
	}
	return Amount{sum, a.currency}, nil
}

// Sum adds up amounts in one currency; none make a zero in it.
func Sum(currency string, amounts ...Amount) (Amount, error) {
	sum, err := New(0, currency)
	for _, a := range amounts {
		if err != nil {
			return Amount{}, err
		}
		sum, err = sum.Add(a)
	}
	return sum, err
}

// Neg returns the amount that makes it zero.
func (a Amount) Neg() (Amount, error) {
	if a.units == -a.units && a.units != 0 {
		return Amount{}, ErrTooLarge
	}
	return Amount{-a.units, a.currency}, nil
}

// Times returns it so many times over.
func (a Amount) Times(n int64) (Amount, error) {
	hi, lo := bits.Mul64(magnitude(a.units), magnitude(n))
	if hi != 0 || lo > 1<<63-1 {
		return Amount{}, ErrTooLarge
	}
	units := int64(lo)
	if (a.units < 0) != (n < 0) {
		units = -units
	}
	return Amount{units, a.currency}, nil
}

func magnitude(n int64) uint64 {
	if n < 0 {
		return -uint64(n) //nolint:gosec // two's complement: right for the smallest number, too
	}
	return uint64(n)
}

// ErrShares is about weights that say nothing.
var ErrShares = errors.New("at least one share must be more than zero, and none less")

// Share divides an amount by weights, such as the days of two months. The parts add up to
// the whole, and each is less than one unit from what would be exact. What is left over
// goes, a unit each, to those who lost the most by rounding, to the larger weight if two
// lost the same, and then to the first. So the order does not matter to who gets what.
func (a Amount) Share(weights ...int64) ([]Amount, error) {
	total := new(big.Int)
	for _, w := range weights {
		if w < 0 {
			return nil, ErrShares
		}
		total.Add(total, big.NewInt(w))
	}
	if total.Sign() == 0 {
		return nil, ErrShares
	}
	// A credit is shared as the bill was: so it is done without the sign.
	whole, left := new(big.Int).Abs(big.NewInt(a.units)), new(big.Int)
	left.Set(whole)
	parts, lost, order := make([]*big.Int, len(weights)), make([]*big.Int, len(weights)), make([]int, len(weights))
	for i, w := range weights {
		order[i] = i
		parts[i], lost[i] = new(big.Int).QuoRem(new(big.Int).Mul(whole, big.NewInt(w)), total, new(big.Int))
		left.Sub(left, parts[i])
	}
	slices.SortStableFunc(order, func(i, j int) int {
		if c := lost[j].Cmp(lost[i]); c != 0 {
			return c
		}
		return big.NewInt(weights[j]).Cmp(big.NewInt(weights[i]))
	})
	for _, i := range order[:left.Int64()] { // fewer than there are weights
		parts[i].Add(parts[i], big.NewInt(1))
	}
	out := make([]Amount, len(weights))
	for i, p := range parts {
		if a.units < 0 {
			p.Neg(p)
		}
		out[i] = Amount{p.Int64(), a.currency} // no part is larger than the whole
	}
	return out, nil
}

// Split shares an amount in n parts that differ by one unit at most: 10.00 euros in three
// are 3.34, 3.33 and 3.33.
func (a Amount) Split(n int) ([]Amount, error) {
	if n < 1 {
		return nil, ErrShares
	}
	return a.Share(slices.Repeat([]int64{1}, n)...)
}
