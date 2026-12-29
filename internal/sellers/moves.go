// SPDX-License-Identifier: AGPL-3.0-only

package sellers

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Goes has a customer, whom the transaction has locked, buy from whoever sells at another brand, to which they
// go. Contracts do not go from firm to firm, so nothing of theirs may run, and nothing may be owed on either
// side. What they had stays with the firm that sold it. What they entered for their bills is forgotten: it
// was for that firm, and the next one asks anew.
//
// Within one firm, there is nothing to do.
func Goes(ctx context.Context, q *db.Queries, customer db.Organization, to uuid.UUID, now time.Time) error {
	from, err := q.SellerOfBrand(ctx, customer.BrandID)
	if err != nil {
		return err
	}
	next, err := q.SellerOfBrand(ctx, to)
	if err != nil || next.ID == from.ID {
		return err
	}
	return leave(ctx, q, customer, now)
}

// leave has a customer, whom the transaction has locked, go from the firm that sells to them.
func leave(ctx context.Context, q *db.Queries, customer db.Organization, now time.Time) error {
	what, err := q.StillBuys(ctx, customer.ID)
	if err != nil {
		return err
	}
	if what != "" {
		return connect.NewError(connect.CodeFailedPrecondition, customer.Name+" "+map[string]string{
			"product": "still has a product. Contracts do not go from one firm to another: end it first",
			"order":   "has an order that is not done: see to it under Sales first",
			"money":   "still has open bills, or credit: settle that first",
		}[what])
	}
	if _, err := q.RemoveWays(ctx, db.RemoveWaysParams{CustomerID: customer.ID, Now: now}); err != nil {
		return err
	}
	return errors.Join(q.DeleteDraftsOfCustomer(ctx, customer.ID), q.ForgetBuyer(ctx, customer.ID))
}

// GiveBrand has a firm sell at a brand, which the transaction has locked, from now on. For all of its
// customers, it is as in Goes.
func GiveBrand(ctx context.Context, q *db.Queries, brand db.Brand, to uuid.UUID, now time.Time) error {
	if brand.SellerID == to {
		return nil
	}
	if ordering, err := q.OrderingAtBrand(ctx, brand.ID); err != nil {
		return err
	} else if ordering {
		return connect.NewError(connect.CodeFailedPrecondition, "somebody is ordering at its address: see to the orders that wait, and try it again tomorrow")
	}
	theirs, err := q.LockCustomersOfBrand(ctx, brand.ID)
	if err != nil {
		return err
	}
	for _, c := range theirs {
		if err := leave(ctx, q, c, now); err != nil {
			return err
		}
	}
	return q.SetBrandSeller(ctx, db.SetBrandSellerParams{ID: brand.ID, SellerID: to, Now: now})
}

// Theirs says no if a customer neither buys from a firm nor has bills of it: money of one firm is not for the
// account of somebody with another.
func Theirs(ctx context.Context, q *db.Queries, seller uuid.UUID, customer db.Organization) error {
	ok, err := q.BuysFrom(ctx, db.BuysFromParams{SellerID: seller, CustomerID: customer.ID})
	if err != nil || ok {
		return err
	}
	return connect.NewError(connect.CodeFailedPrecondition, customer.Name+" buys from another firm here, and has no bills of this one")
}

// salesPage is the address of a page about sales, in an email to the staff.
var salesPage = regexp.MustCompile(`/console/sales[/a-z-]*`)

// ToStaff returns an email to the staff as it is to be sent if it is about the sales of a firm. Where there are
// several, it says which, and its links lead to the pages of that one.
func ToStaff(ctx context.Context, q *db.Queries, seller uuid.UUID, subject, text string) (string, string, error) {
	all, err := q.ListSellers(ctx)
	if err != nil || len(all) < 2 {
		return subject, text, err
	}
	for _, s := range all {
		if s.ID == seller {
			subject = Name(s) + ": " + strings.TrimPrefix(subject, "Innkeeper: ")
			text = "This is about the sales of " + Name(s) + ".\n\n" + salesPage.ReplaceAllString(text, "$0?firm="+seller.String())
		}
	}
	return subject, text, nil
}

// Name is what people know a firm by.
func Name(s db.Seller) string {
	if s.TradeName != "" {
		return s.TradeName
	}
	return s.LegalName
}
