// SPDX-License-Identifier: AGPL-3.0-only

// Package sellers finds the firm that sells (ADR-0069). There can be several on one server, so nothing here
// returns "the" seller: whoever needs one says whose it is.
//
// All of these return an error for which store.IsNotFound holds, as long as nobody has said who that firm is.
package sellers

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Of returns the one whom a customer buys from; with uuid.Nil, for somebody who is none yet, the one at whose
// address they are.
func Of(ctx context.Context, q *db.Queries, customer uuid.UUID) (db.Seller, error) {
	if customer == uuid.Nil {
		return Here(ctx, q)
	}
	return said(q.SellerOfCustomer(ctx, customer))
}

// IDOf is Of for what needs no more than the ID, which is there also if nobody has said who sells.
func IDOf(ctx context.Context, q *db.Queries, customer uuid.UUID) (uuid.UUID, error) {
	if customer == uuid.Nil {
		s, err := q.SellerOfBrand(ctx, brands.Here(ctx).ID)
		return s.ID, err
	}
	s, err := q.SellerOfCustomer(ctx, customer)
	return s.ID, err
}

// At returns the one who sells at the address of a brand.
func At(ctx context.Context, q *db.Queries, brand uuid.UUID) (db.Seller, error) {
	return said(q.SellerOfBrand(ctx, brand))
}

// Here returns the one who sells at the address at which something happens.
func Here(ctx context.Context, q *db.Queries) (db.Seller, error) {
	return At(ctx, q, brands.Here(ctx).ID)
}

// First returns the first one of the host. Only that one sells domains.
func First(ctx context.Context, q *db.Queries) (db.Seller, error) {
	return At(ctx, q, brands.First)
}

// FirstID is the same, also if nobody has said who that is.
func FirstID(ctx context.Context, q *db.Queries) (uuid.UUID, error) {
	s, err := q.SellerOfBrand(ctx, brands.First)
	return s.ID, err
}

// ByID returns the one that something says it is of, such as a bill.
func ByID(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Seller, error) {
	return said(q.GetSellerByID(ctx, id))
}

// Ask returns a context in which somebody of the staff looks at a seller, as if their call named that one.
func Ask(ctx context.Context, seller uuid.UUID) context.Context { return auth.WithSeller(ctx, seller) }

// Asked returns the one whom a call of the staff is about: the one that it names, by itself or by something of
// theirs, and otherwise the first one.
func Asked(ctx context.Context, q *db.Queries) (db.Seller, error) {
	if id, ok := auth.SellerFrom(ctx); ok {
		return ByID(ctx, q, id)
	}
	return First(ctx, q)
}

// AskedID is the same, also if nobody has said who that is: what they sell can be there before.
func AskedID(ctx context.Context, q *db.Queries) (uuid.UUID, error) {
	if id, ok := auth.SellerFrom(ctx); ok {
		return id, nil
	}
	return FirstID(ctx, q)
}

func said(s db.Seller, err error) (db.Seller, error) {
	if err == nil && s.LegalName == "" {
		err = pgx.ErrNoRows
	}
	return s, err
}
