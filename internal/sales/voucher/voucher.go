// SPDX-License-Identifier: AGPL-3.0-only

// Package voucher works out what somebody pays less with a voucher (ADR-0051, decisions 24 to
// 27). It knows no database and no clock.
package voucher

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/money"
)

// Kind is what a voucher takes off.
type Kind string

// The kinds of vouchers.
const (
	// Percent takes a part of the price off.
	Percent Kind = "percent"
	// Amount takes a fixed amount of it off.
	Amount Kind = "amount"
	// NoFee takes the fee at the beginning off.
	NoFee Kind = "no_fee"
)

// Whole is all of a price, in hundredths of a percent.
const Whole = 100_00

var codeLike = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{1,30}[A-Z0-9]$`)

// Code is how a code is kept: people write it in small letters and with blanks, too. It is
// empty for what cannot be one.
func Code(s string) string {
	s = strings.ToUpper(strings.Join(strings.Fields(s), ""))
	if !codeLike.MatchString(s) {
		return ""
	}
	return s
}

// Less is what somebody pays less, and for how long.
type Less struct {
	Kind Kind
	// Hundredths of a percent, up to Whole.
	Percent int
	Amount  money.Amount
	// Periods is for how many periods it still holds; 0 for no more, and negative for as long
	// as they have it.
	Periods int
}

// Off returns what is left of a price. It is never less than nothing.
func (l Less) Off(price money.Amount) (money.Amount, error) {
	if l.Periods == 0 {
		return price, nil
	}
	switch l.Kind {
	case Percent:
		if l.Percent < 0 || l.Percent > Whole {
			return price, errors.New("a voucher takes more off than there is")
		}
		parts, err := price.Share(int64(Whole-l.Percent), int64(l.Percent))
		if err != nil {
			return price, err
		}
		return parts[0], nil
	case Amount:
		if l.Amount.Currency() != price.Currency() {
			return price, errors.New("a voucher is in another currency than the price")
		}
		if l.Amount.Units() >= price.Units() {
			return money.New(0, price.Currency())
		}
		less, err := l.Amount.Neg()
		if err != nil {
			return price, err
		}
		return price.Add(less)
	}
	return price, nil
}

// PercentText writes hundredths of a percent, such as "12.5", with a point or a comma.
func PercentText(hundredths int, point string) string {
	whole, rest := strconv.Itoa(hundredths/100), hundredths%100
	if rest == 0 {
		return whole
	}
	return whole + point + strings.TrimRight(fmt.Sprintf("%02d", rest), "0")
}

// Next is what is left of it after a period.
func (l Less) Next() Less {
	if l.Periods > 0 {
		l.Periods--
	}
	return l
}

// Terms are what a voucher may be used for.
type Terms struct {
	// Products and Periods are empty for all.
	Products, Periods []string
	// Uses is how often it was used, and Most how often it can be; 0 for no limit.
	Uses, Most int
	// From and To are the first and the last day; nil for no such day.
	From, To *time.Time
	// NewOnly is for whoever has never had anything here.
	NewOnly bool
	Stopped bool
	Kind    Kind
	// Currency is that of a fixed amount.
	Currency string
}

// Use is what somebody wants to use it for.
type Use struct {
	Product, Period, Currency string
	Fee                       bool
	Today                     time.Time
	// Known is whoever had something here before.
	Known bool
}

// Why is why a voucher cannot be used.
type Why int

// The reasons. The words are for those who show them.
const (
	Fine Why = iota
	Over
	NotYet
	UsedUp
	OtherProduct
	OtherPeriod
	OtherCurrency
	ForNew
	NoFeeThere
	// Unknown is about a code that no voucher has. Holds never says it.
	Unknown
)

// Holds returns why it cannot be used for something, or Fine.
func (t Terms) Holds(u Use) Why {
	switch {
	case t.Stopped, t.To != nil && u.Today.After(*t.To):
		return Over
	case t.From != nil && u.Today.Before(*t.From):
		return NotYet
	case t.Most > 0 && t.Uses >= t.Most:
		return UsedUp
	case len(t.Products) > 0 && !slices.Contains(t.Products, u.Product):
		return OtherProduct
	case len(t.Periods) > 0 && !slices.Contains(t.Periods, u.Period):
		return OtherPeriod
	case t.Kind == Amount && t.Currency != u.Currency:
		return OtherCurrency
	case t.NewOnly && u.Known:
		return ForNew
	case t.Kind == NoFee && !u.Fee:
		return NoFeeThere
	}
	return Fine
}
