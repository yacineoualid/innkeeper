// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Endings of domains, such as .com, are products (ADR-0053, decision 5). Package domains makes
// and changes them, as the registrars have to be asked for that.

const (
	kindDomain = "domain"
	// KindReselling is the kind of the products by which somebody is a reseller (ADR-0068).
	KindReselling = "reselling"
	// ShelfOnSale and ShelfPreparing are where the product of an ending can stand.
	ShelfOnSale, ShelfPreparing = "on_sale", "preparing"

	periodOnce, periodYear = "once", "year"
)

var errEnding = connect.NewError(connect.CodeFailedPrecondition, "domains and their prices are under Products and plans → Domains, and not among the products")

// NewEnding makes the product of an ending for a seller. It is not on sale yet.
func NewEnding(ctx context.Context, q *db.Queries, seller uuid.UUID, ending string, now time.Time) (db.Product, error) {
	usual, err := UsualLanguage(ctx, q, seller)
	if err != nil {
		return db.Product{}, err
	}
	p, err := q.InsertProduct(ctx, db.InsertProductParams{SellerID: seller, Kind: kindDomain, Name: "." + ending, Language: usual, Shelf: ShelfPreparing, Now: now})
	if store.IsUniqueViolation(err) {
		return p, connect.NewError(connect.CodeAlreadyExists, "a product is called ."+ending+" already")
	}
	return p, err
}

// EndingPrice is what a domain with an ending costs in one currency.
type EndingPrice struct {
	// Year is for a year, and Back to get one back once it ran out. Nil is no such offer.
	Year, Back  *int64
	TaxIncluded bool
}

// PriceEnding says what an ending costs from now on in one currency, and returns what changed
// for the audit log. The prices in others stay.
func PriceEnding(ctx context.Context, q *db.Queries, product uuid.UUID, currency string, p EndingPrice, now time.Time) (map[string]string, error) {
	offered, err := q.ListOfferedPrices(ctx, []uuid.UUID{product})
	if err != nil {
		return nil, err
	}
	var want []offer
	for _, o := range offered {
		if o.Currency != currency {
			want = append(want, offerOf(o))
		}
	}
	for period, amount := range map[string]*int64{periodYear: p.Year, periodOnce: p.Back} {
		if amount == nil {
			continue
		}
		if *amount < 0 || *amount > maxUnits {
			return nil, invalid("a price is less than nothing, or too high")
		}
		want = append(want, offer{currency: currency, period: period, amount: *amount, taxIncluded: p.TaxIncluded})
	}
	return setPrices(ctx, q, product, want, now)
}

// DomainName is what bills and lists call a domain that somebody has. It is the same word in
// every language that there is, and the queries for bills write it, too.
func DomainName(name string) string { return "Domain " + name }
