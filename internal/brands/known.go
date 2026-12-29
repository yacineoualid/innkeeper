// SPDX-License-Identifier: AGPL-3.0-only

package brands

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Of returns the ID of the brand that a customer belongs to; with uuid.Nil, or for one that is gone,
// that of the first.
func Of(ctx context.Context, q *db.Queries, customer uuid.UUID) (uuid.UUID, error) {
	if customer == uuid.Nil {
		return First, nil
	}
	id, err := q.BrandOfCustomer(ctx, customer)
	if store.IsNotFound(err) {
		return First, nil
	}
	if err != nil {
		return First, fmt.Errorf("read whose brand it is: %w", err)
	}
	return id, nil
}

// Entered is what somebody entered for how people of a brand know who hosts them: a name, and an
// address to write to. Each is empty if it is the seller's.
func Entered(ctx context.Context, q *db.Queries, brand uuid.UUID) (name, email string, err error) {
	row, err := q.BrandEntered(ctx, brand)
	if store.IsNotFound(err) {
		return "", "", nil // it was taken away: there is the first
	}
	if err != nil {
		return "", "", fmt.Errorf("read how people know a brand: %w", err)
	}
	return row.Name, row.Email, nil
}

// Seller returns who sells as the people of a brand know them. The trade name is that of the brand,
// and so is the address for questions. The legal name stays what it is: the law wants that on a bill.
func Seller(ctx context.Context, q *db.Queries, seller db.Seller, brand uuid.UUID) (db.Seller, error) {
	name, email, err := Entered(ctx, q, brand)
	seller.TradeName, seller.Email = cmp.Or(name, seller.TradeName), cmp.Or(email, seller.Email)
	return seller, err
}

// SellsAt reports whether somebody sells at the address of a brand, or ends contracts there: at that of a
// reseller who does not sell here, whoever asks has none with anybody of here (ADR-0068).
func SellsAt(ctx context.Context, q *db.Queries, brand uuid.UUID) (bool, error) {
	if brand == uuid.Nil || brand == First {
		return true, nil
	}
	sells, err := q.BrandSells(ctx, brand)
	if store.IsNotFound(err) {
		return true, nil
	}
	return sells, err
}

// SellerFor is Seller for a customer; with uuid.Nil, for whoever is at the address of a brand.
func SellerFor(ctx context.Context, q *db.Queries, seller db.Seller, customer uuid.UUID) (db.Seller, error) {
	brand := Here(ctx).ID
	if customer != uuid.Nil {
		var err error
		if brand, err = Of(ctx, q, customer); err != nil {
			return seller, err
		}
	}
	return Seller(ctx, q, seller, brand)
}

// Address is that of the panel for whoever asks for something: that of the brand at which they are,
// or that of the installation, which comes from the installer.
func Address(ctx context.Context, first string) string {
	if at := Here(ctx); !at.IsFirst() && at.URL != "" {
		return at.URL
	}
	return strings.TrimRight(first, "/")
}

// Chosen reads for which brands something is that the staff write: none is for all. One that was taken
// away meanwhile may stay in it.
func Chosen(ctx context.Context, q *db.Queries, ids []string) ([]uuid.UUID, error) {
	out := []uuid.UUID{}
	if len(ids) == 0 {
		return out, nil
	}
	known, err := q.AllBrandIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the brands: %w", err)
	}
	for _, text := range ids {
		id, err := uuid.Parse(text)
		if err != nil || !slices.Contains(known, id) {
			return nil, errNoBrand
		}
		out = append(out, id)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
	return slices.Compact(out), nil
}

// Texts are the IDs of brands as the contract has them.
func Texts(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}
