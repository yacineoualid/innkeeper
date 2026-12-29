// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// ReadDistanceSales implements the BooksService.
func (s *Service) ReadDistanceSales(ctx context.Context, _ *billingv1.ReadDistanceSalesRequest) (*billingv1.ReadDistanceSalesResponse, error) {
	q, now := s.store.Queries(), s.now()
	seller, set, err := asked(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	out := &billingv1.ReadDistanceSalesResponse{Applies: tax.AreaOfEU(placeOf(seller)), Limit: units(distanceLimit, euro)}
	if t, err := q.GetSellerTaxes(ctx, seller.ID); err == nil {
		out.OneStop = t.OneStop
	} else if !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read the taxes", err)
	}
	if !out.GetApplies() {
		return out, nil
	}
	this, last, missing, err := distanceSales(ctx, q, seller, dayOf(set, seller, now))
	if err != nil {
		return nil, s.fail(ctx, "add up the sales to other countries", err)
	}
	out.ThisYear, out.LastYear, out.Missing = units(this, euro), units(last, euro), missing
	return out, nil
}

// asked is the seller whom somebody of the staff looks at, with what holds for all of its bills.
func asked(ctx context.Context, q *db.Queries, now time.Time) (db.Seller, settings, error) {
	return withSettings(ctx, q, now, func() (db.Seller, error) { return sellers.Asked(ctx, q) })
}

// sellerOf is the same of whoever sells to a customer; with uuid.Nil, to somebody at the address of a brand.
func sellerOf(ctx context.Context, q *db.Queries, customer uuid.UUID, now time.Time) (db.Seller, settings, error) {
	return withSettings(ctx, q, now, func() (db.Seller, error) { return sellers.Of(ctx, q, customer) })
}

// sellerWith is the same of one by its ID, which a bill has, or a brand.
func sellerWith(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) (db.Seller, settings, error) {
	return withSettings(ctx, q, now, func() (db.Seller, error) { return sellers.ByID(ctx, q, id) })
}

// askedOf is the ID of whoever sells to a customer, or without one of the seller whom somebody of the
// staff looks at.
func askedOf(ctx context.Context, q *db.Queries, customer *uuid.UUID) (uuid.UUID, error) {
	if customer == nil {
		return sellers.AskedID(ctx, q)
	}
	return sellers.IDOf(ctx, q, *customer)
}

func withSettings(ctx context.Context, q *db.Queries, now time.Time, who func() (db.Seller, error)) (db.Seller, settings, error) {
	if err := form.Open(ctx, q); err != nil {
		return db.Seller{}, settings{}, err
	}
	seller, err := who()
	if store.IsNotFound(err) {
		return seller, settings{}, errNoSeller
	}
	if err != nil {
		return seller, settings{}, err
	}
	set, err := readSettings(ctx, q, seller, now)
	return seller, set, err
}

// each does something for every seller, one after the other. What fails for one is not in the way of the
// next. Where nothing is sold, it does nothing.
func (s *Service) each(ctx context.Context, do func(context.Context, db.Seller, settings) error) error {
	q := s.store.Queries()
	if err := form.Open(ctx, q); errors.Is(err, form.ErrClosed) {
		return nil
	} else if err != nil {
		return err
	}
	all, err := q.ListSellers(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, seller := range all {
		set, err := readSettings(ctx, q, seller, s.now())
		if err == nil {
			err = do(ctx, seller, set)
		}
		if err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// parseTime reads the first and the last day of a time.
func parseTime(first, last *timestamppb.Timestamp) (from, to time.Time, err error) {
	if first == nil || last == nil {
		return from, to, form.Invalid("choose the first and the last day")
	}
	from, to = day(first.AsTime()), day(last.AsTime())
	if to.Before(from) || to.After(from.AddDate(1, 0, 0)) || from.Year() < 2000 || to.Year() > 2200 {
		return from, to, form.Invalid("choose a time of up to a year, whose last day is not before the first")
	}
	return from, to, nil
}

// quarter is the first and the last day of the quarter that a day is in.
func quarter(d time.Time) (first, last time.Time) {
	first = time.Date(d.Year(), (d.Month()-1)/3*3+1, 1, 0, 0, 0, 0, time.UTC)
	return first, first.AddDate(0, 3, -1)
}

// crossBorder reads the bills of a seller whose tax may belong to a time, ready to be worked out. The
// kinds are those of their taxes.
func crossBorder(ctx context.Context, q *db.Queries, seller uuid.UUID, first, last time.Time) ([]db.CrossBorderBillsRow, map[uuid.UUID]*billed, map[uuid.UUID]map[int32]db.TaxesOfBillsRow, error) {
	rows, err := q.CrossBorderBills(ctx, db.CrossBorderBillsParams{SellerID: seller, First: first, Last: last})
	if err != nil {
		return nil, nil, nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	bills, kinds := map[uuid.UUID]*billed{}, map[uuid.UUID]map[int32]db.TaxesOfBillsRow{}
	for i, r := range rows {
		ids[i] = r.ID
		bills[r.ID], kinds[r.ID] = &billed{taxes: map[int32]int64{}}, map[int32]db.TaxesOfBillsRow{}
	}
	lines, err := q.LinesOfBills(ctx, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, l := range lines {
		b := bills[l.Bill]
		if l.Kind == kindCreditNote {
			b.back = append(b.back, taken{on: l.IssuedOn, line: l.CreditsLine.Int32, amount: l.Net})
			continue
		}
		on := l.IssuedOn
		if l.PeriodTo != nil {
			on = *l.PeriodTo
		}
		b.parts = append(b.parts, part{position: l.Position, tax: l.TaxPosition, net: l.Net, on: on})
	}
	taxes, err := q.TaxesOfBills(ctx, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, t := range taxes {
		if t.Paper == kindCreditNote {
			bills[t.Bill].back = append(bills[t.Bill].back, taken{on: t.IssuedOn, tax: t.Position, amount: t.Tax})
			continue
		}
		bills[t.Bill].taxes[t.Position], kinds[t.Bill][t.Position] = t.Tax, t
	}
	paid, err := q.PaymentsOfBills(ctx, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range paid {
		bills[p.Bill].paid = append(bills[p.Bill].paid, payment{on: p.Day, amount: p.Paid})
	}
	return rows, bills, kinds, nil
}

// lastDayRate is what one euro is in a currency on the last day of a quarter: as it was
// published for that day, or for the next one (article 369h of the VAT Directive). As long
// as that is not there, it is the last one, and the figures are preliminary.
func lastDayRate(ctx context.Context, q *db.Queries, currency string, on time.Time) (*big.Rat, bool, error) {
	if currency == euro {
		return big.NewRat(1, 1), true, nil
	}
	r, err := q.RateFrom(ctx, db.RateFromParams{Currency: currency, Day: on})
	final := err == nil
	if store.IsNotFound(err) {
		r, err = q.LatestExchangeRate(ctx, db.LatestExchangeRateParams{Currency: currency, Day: on})
		if store.IsNotFound(err) {
			return nil, false, nil
		}
	}
	if err != nil {
		return nil, false, err
	}
	return big.NewRat(r.Millionths, 1_000_000), final, nil
}

// owedAbroad is what is due to a country at a rate, in a currency. Corrects is the last day
// of the quarter that it corrects, or zero.
type owedAbroad struct {
	country, currency string
	rate              int32
	corrects          time.Time
}

// ReadFigures implements the BooksService.
func (s *Service) ReadFigures(ctx context.Context, req *billingv1.ReadFiguresRequest) (*billingv1.ReadFiguresResponse, error) {
	first, last, err := parseTime(req.GetFirst(), req.GetLast())
	if err != nil {
		return nil, err
	}
	q, now := s.store.Queries(), s.now()
	seller, set, err := asked(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	out := &billingv1.ReadFiguresResponse{Preliminary: !last.Before(dayOf(set, seller, now))}
	rows, bills, kinds, err := crossBorder(ctx, q, seller.ID, first, last)
	if err != nil {
		return nil, s.fail(ctx, "read the bills to other countries", err)
	}
	if slices.ContainsFunc(rows, func(r db.CrossBorderBillsRow) bool { return r.Currency != euro }) {
		if err := s.lookAtRates(ctx); err != nil {
			return nil, s.fail(ctx, "read the rates of exchange", err)
		}
	}
	abroad, firms := map[owedAbroad]share{}, map[string]*billingv1.ForeignFirm{}
	missing := newConverter(q)
	for _, r := range rows {
		b := bills[r.ID]
		for position, sh := range b.between(first, last) {
			k := kinds[r.ID][position]
			if sh == (share{}) {
				continue
			}
			switch {
			case k.Kind == string(tax.Reverse):
				if r.Currency != r.HomeCurrency && r.HomeCurrency == "" && r.Currency != tax.CurrencyOf(seller.Country) {
					missing.lack(r.Currency)
					continue
				}
				net := sh.net
				if r.HomeCurrency != "" {
					net = signed(sh.net, func(n int64) int64 { return exchange(n, r.HomeRate, r.Currency, r.HomeCurrency) })
				}
				f := firms[r.BuyerNumber]
				if f == nil {
					f = &billingv1.ForeignFirm{TaxNumber: r.BuyerNumber, Name: r.BuyerName, Net: units(0, tax.CurrencyOf(seller.Country))}
					firms[r.BuyerNumber] = f
				}
				f.Net.Units += net
			case (k.Kind == string(tax.Abroad) || k.Kind == string(tax.Own)) && tax.InEU(k.Country) && k.Country != seller.Country:
				key := owedAbroad{country: k.Country, currency: r.Currency, rate: k.Rate}
				if sh.net < 0 || sh.tax < 0 {
					_, key.corrects = quarter(b.chargedOn(position, first))
				}
				sum := abroad[key]
				abroad[key] = share{net: sum.net + sh.net, tax: sum.tax + sh.tax}
			}
		}
	}
	if err := s.foreignFigures(ctx, q, seller, abroad, last, missing, out); err != nil {
		return nil, s.fail(ctx, "work out what is due to other countries", err)
	}
	for _, f := range firms {
		if f.GetNet().GetUnits() != 0 {
			out.Firms = append(out.Firms, f)
		}
	}
	slices.SortFunc(out.GetFirms(), func(a, b *billingv1.ForeignFirm) int { return cmp.Compare(a.GetTaxNumber(), b.GetTaxNumber()) })
	out.Missing = missing.missing

	all, err := q.SalesByTax(ctx, db.SalesByTaxParams{SellerID: seller.ID, First: first, Last: last})
	if err != nil {
		return nil, s.fail(ctx, "add up the bills", err)
	}
	for _, r := range all {
		out.Sales = append(out.Sales, &billingv1.TaxedSales{
			Tax: &salesv1.Tax{Kind: saleKinds[r.Kind], Country: r.Country, Name: r.Name, Rate: uint32(r.Rate)}, Net: units(r.Net, r.Currency), Amount: units(r.Tax, r.Currency), Papers: uint32(r.Papers), //nolint:gosec // counts and rates
		})
	}
	return out, nil
}

func signed(n int64, f func(int64) int64) int64 {
	if n < 0 {
		return -f(-n)
	}
	return f(n)
}

// foreignFigures makes euros of what is due to other countries, and puts it into the answer.
func (s *Service) foreignFigures(ctx context.Context, q *db.Queries, seller db.Seller, abroad map[owedAbroad]share, last time.Time, missing *converter, out *billingv1.ReadFiguresResponse) error {
	var elsewhere []string
	if t, err := q.GetSellerTaxes(ctx, seller.ID); err == nil {
		elsewhere = t.Elsewhere
	} else if !store.IsNotFound(err) {
		return err
	}
	// The same country and rate in two currencies are one row.
	sums := map[owedAbroad]*billingv1.ForeignTax{}
	for key, sh := range abroad {
		on := last
		if !key.corrects.IsZero() {
			on = key.corrects
		}
		rate, final, err := lastDayRate(ctx, q, key.currency, on)
		if err != nil {
			return err
		}
		if rate == nil {
			missing.lack(key.currency)
			continue
		}
		out.Preliminary = out.GetPreliminary() || !final
		currency := key.currency
		key.currency = euro
		row := sums[key]
		if row == nil {
			row = &billingv1.ForeignTax{Country: key.country, Rate: uint32(key.rate), Net: units(0, euro), Tax: units(0, euro), Registered: slices.Contains(elsewhere, key.country)} //nolint:gosec // up to 10,000
			if !key.corrects.IsZero() {
				from, _ := quarter(key.corrects)
				row.Corrects = timestamppb.New(from)
				out.Corrections = append(out.Corrections, row)
			} else {
				out.Foreign = append(out.Foreign, row)
			}
			sums[key] = row
		}
		row.Net.Units += toEuros(sh.net, currency, rate)
		row.Tax.Units += toEuros(sh.tax, currency, rate)
	}
	for _, all := range [][]*billingv1.ForeignTax{out.GetForeign(), out.GetCorrections()} {
		slices.SortFunc(all, func(a, b *billingv1.ForeignTax) int {
			return cmp.Or(cmp.Compare(a.GetCorrects().GetSeconds(), b.GetCorrects().GetSeconds()), cmp.Compare(a.GetCountry(), b.GetCountry()), cmp.Compare(b.GetRate(), a.GetRate()))
		})
	}
	return nil
}
