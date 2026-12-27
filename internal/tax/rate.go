// SPDX-License-Identifier: AGPL-3.0-only

// Package tax knows how much tax there is on a sale, whose it is, and why (ADR-0046). The
// rates of Europe come with each release, with the days from which they hold. All of it
// is arithmetic with whole numbers: nothing here asks a server or the clock.
package tax

import (
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/money"
)

// Rate is a rate of tax in hundredths of a percent: 2550 is Finland's 25.5%.
type Rate int32

// Most is the highest rate that can be entered: 100%.
const Most Rate = 100_00

// ErrRate is about a rate that is none.
var ErrRate = errors.New("a rate is between 0% and 100%, with two digits after the point at most")

// String writes it as people do, such as "25.5%".
func (r Rate) String() string {
	digits := strconv.Itoa(int(r % 100))
	if len(digits) < 2 {
		digits = "0" + digits
	}
	return strings.TrimSuffix(strings.TrimRight(strconv.Itoa(int(r/100))+"."+digits, "0"), ".") + "%"
}

func (r Rate) valid() bool { return r >= 0 && r <= Most }

// On returns the tax that comes on top of net.
func (r Rate) On(net money.Amount) (money.Amount, error) {
	if !r.valid() {
		return money.Amount{}, ErrRate
	}
	return part(net, int64(r), int64(Most))
}

// In returns the tax that is inside gross.
func (r Rate) In(gross money.Amount) (money.Amount, error) {
	if !r.valid() {
		return money.Amount{}, ErrRate
	}
	return part(gross, int64(r), int64(Most)+int64(r))
}

// part is of/whole of an amount, to the nearest unit. Half a unit goes up, and down for
// an amount below zero: a credit has the tax of the bill that it takes back.
func part(a money.Amount, of, whole int64) (money.Amount, error) {
	n := new(big.Int).Mul(big.NewInt(a.Units()), big.NewInt(of))
	sign := n.Sign()
	// (2n + whole) / 2whole, rounded down, is n/whole to the nearest.
	n.Abs(n).Lsh(n, 1).Add(n, big.NewInt(whole)).Quo(n, big.NewInt(2*whole))
	if sign < 0 {
		n.Neg(n)
	}
	return money.New(n.Int64(), a.Currency()) // no larger than a, as of <= whole
}
