// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

const (
	// distanceLimit is how much a seller in the EU can sell to consumers in its other
	// countries in a year at the tax of home, in cents of euros, without the tax (article 59c
	// of the VAT Directive).
	distanceLimit = 10_000_00
	// nearLimit is when the staff are told.
	nearLimit = distanceLimit / 10 * 8
)

func placeOf(s db.Seller) tax.Place {
	return tax.Place{Country: s.Country, Region: s.Region, Postcode: s.Postcode}
}

// converter makes euros of other currencies, at the rates that are there.
type converter struct {
	q       *db.Queries
	rates   map[string]*big.Rat
	missing []string
}

func newConverter(q *db.Queries) *converter { return &converter{q: q, rates: map[string]*big.Rat{}} }

// lack remembers a currency of which there is no rate.
func (c *converter) lack(currency string) {
	if !slices.Contains(c.missing, currency) {
		c.missing = append(c.missing, currency)
	}
}

// euros is an amount in cents of euros, at the rate that was published last on a day.
func (c *converter) euros(ctx context.Context, units int64, currency string, on time.Time) (int64, error) {
	if currency == euro || units == 0 {
		return units, nil
	}
	key := currency + on.Format(time.DateOnly)
	if c.rates[key] == nil {
		r, err := c.q.LatestExchangeRate(ctx, db.LatestExchangeRateParams{Currency: currency, Day: on})
		if store.IsNotFound(err) {
			// The first one that is there: rates are kept from the day on which one was needed.
			r.Millionths = 0
			first, err := c.q.RateFrom(ctx, db.RateFromParams{Currency: currency, Day: on})
			if store.IsNotFound(err) {
				c.lack(currency)
				return 0, nil
			}
			if err != nil {
				return 0, err
			}
			r.Millionths = first.Millionths
		} else if err != nil {
			return 0, err
		}
		c.rates[key] = big.NewRat(r.Millionths, 1_000_000)
	}
	return toEuros(units, currency, c.rates[key]), nil
}

// toEuros divides by what one euro is in a currency.
func toEuros(units int64, currency string, perEuro *big.Rat) int64 {
	sign := int64(1)
	if units < 0 {
		sign, units = -1, -units
	}
	// One of the currency has ten to its decimals; a euro has a hundred cents.
	all := new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(units), big.NewInt(100)), tenTo(currency))
	return sign * round(all.Quo(all, perEuro))
}

// distanceSales are the sales to consumers in other countries of the EU in this year and in
// the last one, in cents of euros.
func distanceSales(ctx context.Context, q *db.Queries, seller db.Seller, today time.Time) (this, last int64, missing []string, err error) {
	rows, err := q.DistanceSales(ctx, db.DistanceSalesParams{SellerID: seller.ID, Since: time.Date(today.Year()-1, 1, 1, 0, 0, 0, 0, time.UTC), Home: seller.Country})
	if err != nil {
		return 0, 0, nil, err
	}
	c := newConverter(q)
	for _, r := range rows {
		if !tax.Distance(placeOf(seller), r.BuyerCountry) {
			continue
		}
		n, err := c.euros(ctx, r.Net, r.Currency, r.IssuedOn)
		if err != nil {
			return 0, 0, nil, err
		}
		if r.IssuedOn.Year() == today.Year() {
			this += n
		} else {
			last += n
		}
	}
	return this, last, c.missing, nil
}

// passLimit looks whether a sale goes over the limit of the EU. From that sale on, consumers
// pay the tax of their own country: it is worked out anew, and stays so. The staff are told
// then, and once before, when the limit is near.
func (s *Service) passLimit(ctx context.Context, tx pgx.Tx, q *db.Queries, deal *sales.Deal, currency string, lines []Line, t Total, by *uuid.UUID, today, now time.Time) (Total, error) {
	if deal.OneStop || deal.Buyer == nil || !tax.Distance(placeOf(deal.Seller), deal.Buyer.Country) {
		return t, nil
	}
	var net int64
	for _, l := range t.Lines {
		if k := t.Taxes[l.Tax-1].Kind; !l.ByHand && (k == tax.Home || k == tax.Exempt) {
			net += l.Net.Units()
		}
	}
	if net == 0 {
		return t, nil
	}
	// Another bill at the same time waits here, so that both are counted.
	if _, err := q.LockSeller(ctx, deal.Seller.ID); err != nil {
		return t, err
	}
	this, last, _, err := distanceSales(ctx, q, deal.Seller, today)
	if err != nil {
		return t, err
	}
	sale, err := newConverter(q).euros(ctx, net, currency, today)
	if err != nil {
		return t, err
	}
	switch {
	case last > distanceLimit || this+sale > distanceLimit:
		if err := q.SetOneStop(ctx, db.SetOneStopParams{SellerID: deal.Seller.ID, Now: now}); err != nil {
			return t, err
		}
		deal.Tax, deal.OneStop = deal.Abroad, true
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionLimitPassed, ActorUserID: by, TargetType: "seller", TargetID: deal.Seller.ID.String(),
			Details: map[string]string{"year": strconv.Itoa(today.Year()), "sales": amount(this+sale, euro).String()},
		}); err != nil {
			return t, err
		}
		if err := s.tell(ctx, tx, q, deal.Seller.ID, "Innkeeper: consumers in the EU pay the tax of their own country now",
			"Your sales to consumers in other countries of the EU went over 10,000 euros in a year. From this sale on, Innkeeper charges them the VAT of their own country, as the law wants it. Prices with tax in them stay the same for them.\n\n"+
				"Register for the One-Stop-Shop of your tax office now, if you have not: until the tenth day of the next month. There you pay the VAT of all these countries at once, each quarter. Innkeeper has the figures for it:\n\n"+s.cfg.PublicURL+"/console/sales/books\n"); err != nil {
			return t, err
		}
		return Sum(currency, lines, taxesOf(ctx, *deal))
	case this+sale >= nearLimit:
		if n, err := q.SetLimitTold(ctx, db.SetLimitToldParams{SellerID: deal.Seller.ID, Year: int32(today.Year()), Now: now}); err != nil || n == 0 { //nolint:gosec // a year
			return t, err
		}
		return t, s.tell(ctx, tx, q, deal.Seller.ID, "Innkeeper: the limit for sales to other countries of the EU is near",
			"This year, you sold for "+amount(this+sale, euro).String()+" to consumers in other countries of the EU. With the sale that goes over 10,000 euros, they pay the VAT of their own country, and Innkeeper charges it from then on.\n\n"+
				"Register for the One-Stop-Shop of your tax office in time. There you pay the VAT of all these countries at once. If you are not sure, ask your tax adviser.\n\n"+s.cfg.PublicURL+"/console/sales/books\n")
	}
	return t, nil
}

// tell writes to those who look after the bills of a firm that sells here.
func (s *Service) tell(ctx context.Context, tx pgx.Tx, q *db.Queries, seller uuid.UUID, subject, text string) error {
	of, err := q.GetSellerByID(ctx, seller)
	if err != nil {
		return err
	}
	if of.ResellerID != nil {
		if s.cfg.TellReseller == nil {
			return nil
		}
		// Of what they sell, the host hears nothing.
		_, err := s.cfg.TellReseller(ctx, tx, q, *of.ResellerID, subject, sellers.Linked(seller, text))
		return err
	}
	if subject, text, err = sellers.ToStaff(ctx, q, seller, subject, text); err != nil {
		return err
	}
	_, err = s.cfg.Tell(ctx, tx, q, subject, text)
	return err
}
