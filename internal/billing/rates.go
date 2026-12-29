// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"math/big"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

const (
	euro = "EUR"
	// lookAgainAfter is how long rates are good before the bank is asked again. It publishes
	// once on each working day, in the afternoon.
	lookAgainAfter = 4 * time.Hour
	// oldestRate is how old the last rate can be: over Easter and Christmas, there are none
	// for some days.
	oldestRate = 10 * 24 * time.Hour
)

// homeTax is the tax of a bill in the currency of the seller's country.
type homeTax struct {
	currency string
	tax      int64
	// rate is what one of the bill's currency is in the seller's, in millionths, and on is
	// the day that it is from.
	rate int64
	on   *time.Time
}

// freshRates asks the European Central Bank for its rates if a customer's bill in a currency needs one
// and none were asked for lately. If the bank does not answer, those that are there may do.
func (s *Service) freshRates(ctx context.Context, customer uuid.UUID, currency string) error {
	seller, err := sellers.Of(ctx, s.store.Queries(), customer)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Within the EU, sales are counted in euros, too, whatever the currency of the country.
	if home := tax.CurrencyOf(seller.Country); home == "" || home == currency && (currency == euro || !tax.InEU(seller.Country)) {
		return nil
	}
	return s.lookAtRates(ctx)
}

func (s *Service) lookAtRates(ctx context.Context) error {
	s.rates.Lock()
	defer s.rates.Unlock()
	if now := s.now(); !s.rates.at.IsZero() && now.Sub(s.rates.at) < lookAgainAfter {
		return nil
	}
	got, err := s.cfg.Rates.Rates(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.log.WarnContext(ctx, "the rates of exchange could not be read", "error", err)
		return nil
	}
	p := db.SaveExchangeRatesParams{}
	for _, r := range got {
		p.Days, p.Currencies, p.Millionths = append(p.Days, r.Day), append(p.Currencies, r.Currency), append(p.Millionths, r.Millionths)
	}
	if err := s.store.Queries().SaveExchangeRates(ctx, p); err != nil {
		return err
	}
	s.rates.at = s.now()
	return nil
}

// perEuro is what one euro is in a currency on a day, in millionths, as it was published
// last.
func perEuro(ctx context.Context, q *db.Queries, currency string, on time.Time) (int64, time.Time, error) {
	if currency == euro {
		return 1_000_000, on, nil
	}
	r, err := q.LatestExchangeRate(ctx, db.LatestExchangeRateParams{Currency: currency, Day: on})
	if store.IsNotFound(err) || err == nil && on.Sub(r.Day) > oldestRate {
		return 0, on, connect.NewError(connect.CodeFailedPrecondition,
			"no rate of the European Central Bank for "+currency+" is known now, and the tax has to be said in the currency of your country, too. Try again later. If it stays so, the bank has none for this currency: bill in another one")
	}
	return r.Millionths, r.Day, err
}

// atHome works out what the bill's tax is in the currency of the seller's country.
func atHome(ctx context.Context, q *db.Queries, country string, t money.Amount, on time.Time) (homeTax, error) {
	home := tax.CurrencyOf(country)
	if home == "" || home == t.Currency() {
		return homeTax{}, nil
	}
	theirs, a, err := perEuro(ctx, q, t.Currency(), on)
	if err != nil && t.IsZero() && connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return homeTax{}, nil // nothing on the paper needs it
	}
	if err != nil {
		return homeTax{}, err
	}
	ours, b, err := perEuro(ctx, q, home, on)
	if err != nil {
		return homeTax{}, err
	}
	// Both were published on the same days. One that is older says how old the result is.
	day := a
	if b.Before(day) {
		day = b
	}
	// The rate is written with six digits, so it is the one to count with.
	rate := round(new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(ours), big.NewInt(1_000_000)), big.NewInt(theirs)))
	return homeTax{currency: home, tax: exchange(t.Units(), rate, t.Currency(), home), rate: rate, on: &day}, nil
}

// InCurrency says what an amount is in another currency today, for people to compare: nothing is
// booked with it. The error is FailedPrecondition if there is no rate.
func (s *Service) InCurrency(ctx context.Context, a money.Amount, currency string) (money.Amount, error) {
	if a.Currency() == currency {
		return a, nil
	}
	if err := s.lookAtRates(ctx); err != nil {
		return money.Amount{}, err
	}
	q, on := s.store.Queries(), s.now()
	theirs, _, err := perEuro(ctx, q, a.Currency(), on)
	if err != nil {
		return money.Amount{}, err
	}
	ours, _, err := perEuro(ctx, q, currency, on)
	if err != nil {
		return money.Amount{}, err
	}
	rate := round(new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(ours), big.NewInt(1_000_000)), big.NewInt(theirs)))
	return money.New(exchange(a.Units(), rate, a.Currency(), currency), currency)
}

// exchange is an amount of one currency in another one, at a rate in millionths.
func exchange(units, rate int64, from, to string) int64 {
	up := new(big.Int).Mul(new(big.Int).Mul(big.NewInt(units), big.NewInt(rate)), tenTo(to))
	return round(new(big.Rat).SetFrac(up, new(big.Int).Mul(big.NewInt(1_000_000), tenTo(from))))
}

// tenTo is how many of the smallest unit one of a currency has, such as 100 cents.
func tenTo(currency string) *big.Int {
	c, _ := money.CurrencyOf(currency)
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(c.Decimals)), nil)
}

// round rounds a number that is not below zero: a half goes up.
func round(r *big.Rat) int64 {
	n := new(big.Int).Add(new(big.Int).Lsh(r.Num(), 1), r.Denom())
	return n.Div(n, new(big.Int).Lsh(r.Denom(), 1)).Int64()
}

// rateText writes millionths as people read a rate: "0.854482".
func rateText(millionths int64) string {
	return big.NewRat(millionths, 1_000_000).FloatString(6)
}
