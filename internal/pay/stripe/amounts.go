// SPDX-License-Identifier: AGPL-3.0-only

package stripe

import (
	"fmt"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
)

// hundredths are the currencies without cents for which Stripe counts in hundredths all the
// same, and wants whole ones: 5 kronur of Iceland are 500.
var hundredths = map[string]bool{"ISK": true, "UGX": true}

// noCents is the one currency that has cents, and none at Stripe.
const noCents = "MGA"

// least is the smallest sum of a currency that Stripe takes. If the account is paid out in
// another one, it is the same in that, and only Stripe knows.
var least = map[string]int64{
	"USD": 50, "AED": 200, "AUD": 50, "BRL": 50, "CAD": 50, "CHF": 50, "CZK": 1500, "DKK": 250, "EUR": 50, "GBP": 30, "HKD": 400, "HUF": 17500, "INR": 50,
	"JPY": 50, "MXN": 1000, "MYR": 200, "NOK": 300, "NZD": 50, "PLN": 200, "RON": 200, "SEK": 300, "SGD": 50, "THB": 1000,
}

// count returns an amount as Stripe has it: a number, and the currency in small letters.
// ErrAmount for what Stripe does not take.
func count(a money.Amount) (int64, string, error) {
	if a.Units() < least[a.Currency()] {
		return 0, "", fmt.Errorf("%w: %s", pay.ErrAmount, a)
	}
	return scaled(a)
}

// scaled is count without the least that a payment has to be.
func scaled(a money.Amount) (int64, string, error) {
	c, ok := money.CurrencyOf(a.Currency())
	n := a.Units()
	switch {
	case !ok || n <= 0:
		return 0, "", fmt.Errorf("%w: %s", pay.ErrAmount, a)
	case hundredths[c.Code]:
		if n > 1<<50 {
			return 0, "", fmt.Errorf("%w: %s", pay.ErrAmount, a)
		}
		n *= 100
	case c.Code == noCents:
		if n%100 != 0 {
			return 0, "", fmt.Errorf("%w: %s", pay.ErrAmount, a)
		}
		n /= 100
	case c.Decimals != 0 && c.Decimals != 2:
		return 0, "", fmt.Errorf("%w: %s", pay.ErrAmount, a)
	}
	return n, strings.ToLower(c.Code), nil
}

// amountOf is the way back. It is no money in no currency for what Innkeeper does not know,
// which then fits nothing that was asked for.
func amountOf(n int64, currency string) money.Amount {
	c, ok := money.CurrencyOf(strings.ToUpper(currency))
	switch {
	case !ok:
		return money.Amount{}
	case hundredths[c.Code]:
		if n%100 != 0 {
			return money.Amount{}
		}
		n /= 100
	case c.Code == noCents:
		n *= 100
	case c.Decimals != 0 && c.Decimals != 2:
		return money.Amount{}
	}
	a, err := money.New(n, c.Code)
	if err != nil {
		return money.Amount{}
	}
	return a
}
