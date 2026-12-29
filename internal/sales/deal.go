// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// Deal is who sells and who buys on a day, and how it is taxed: what a bill needs.
type Deal struct {
	Seller db.Seller
	// Buyer is nil as long as nobody entered the customer's billing details.
	Buyer *db.Buyer
	// ExemptNote is what a small enterprise writes in place of a tax.
	ExemptNote string
	// Tax says how something is taxed that people did by hand, or a program.
	Tax func(byHand bool) tax.Decision
	// Abroad is Tax for a seller who charges consumers in the EU the tax of their own
	// country, and OneStop says whether this one does so already.
	Abroad  func(byHand bool) tax.Decision
	OneStop bool
	// Elsewhere are countries where the seller is registered besides.
	Elsewhere []string
	// USA is the payment service that says the taxes for this buyer in the USA, or nil. Tax says
	// tax.Asked then.
	USA *uuid.UUID
}

// ReadDeal returns the deal with a customer on a day. The error says so if nobody entered
// who sells.
func ReadDeal(ctx context.Context, q *db.Queries, customer uuid.UUID, on time.Time) (Deal, error) {
	row, err := buyer(ctx, q, customer)
	if err != nil {
		return Deal{}, err
	}
	if row == nil {
		return DealWith(ctx, q, customer, nil, on)
	}
	return DealWith(ctx, q, customer, &row.Buyer, on)
}

// DealWith is ReadDeal for somebody who is no customer yet, or whose details are not known.
func DealWith(ctx context.Context, q *db.Queries, customer uuid.UUID, buys *db.Buyer, on time.Time) (Deal, error) {
	seller, err := sellers.Of(ctx, q, customer)
	if err != nil {
		return Deal{}, noSeller(err)
	}
	return DealOf(ctx, q, seller, customer, buys, on)
}

// DealOf is DealWith for what a seller sells, whoever asks.
func DealOf(ctx context.Context, q *db.Queries, seller db.Seller, customer uuid.UUID, buys *db.Buyer, on time.Time) (Deal, error) {
	t, err := readTaxes(ctx, q, seller)
	if err != nil {
		return Deal{}, err
	}
	// As they know who sells: whoever is no customer yet is at the address of a brand.
	t.seller, err = brands.SellerFor(ctx, q, t.seller, customer)
	if err != nil {
		return Deal{}, err
	}
	out := Deal{Seller: t.seller, Buyer: buys}
	if t.saved != nil {
		out.ExemptNote = t.saved.Note
	}
	taxed, by := t.on(on, customer), buyerOf(out.Buyer)
	if taxed.USA {
		out.USA = &t.usa.ID
	}
	out.Tax = func(byHand bool) tax.Decision { return tax.Decide(taxed, by, byHand, on) }
	over := taxed
	over.OneStop = true
	out.Abroad = func(byHand bool) tax.Decision { return tax.Decide(over, by, byHand, on) }
	out.OneStop, out.Elsewhere = taxed.OneStop, taxed.Elsewhere
	return out, nil
}
