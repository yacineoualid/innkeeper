// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// Taxation is how a firm's sales are taxed on a day, for many who may buy. It is read once.
type Taxation struct {
	seller tax.Seller
	on     time.Time
}

// TaxationOf reads it. As long as nobody said how the firm stands with the tax office, it is as one that is registered at
// home.
func TaxationOf(ctx context.Context, q *db.Queries, seller db.Seller, on time.Time) (Taxation, error) {
	t, err := readTaxes(ctx, q, seller)
	if err != nil {
		return Taxation{}, err
	}
	return Taxation{t.on(on, uuid.Nil), on}, nil
}

// For says how something is taxed for a buyer.
func (t Taxation) For(b tax.Buyer) func(byHand bool) tax.Decision {
	return func(byHand bool) tax.Decision { return tax.Decide(t.seller, b, byHand, t.on) }
}
