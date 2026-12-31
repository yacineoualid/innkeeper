// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Several firms that sell on one server (ADR-0069, decisions 10 and 11).

// maxSellers keeps the choice of the firm something that people can read.
const maxSellers = 50

var (
	errNoFirm       = connect.NewError(connect.CodeNotFound, "no firm that sells here has this ID")
	errNoSuchBrand  = connect.NewError(connect.CodeNotFound, "no brand has this ID")
	errFirstBrand   = connect.NewError(connect.CodeFailedPrecondition, "at the first brand, which is this installation itself, the first firm sells: add another brand for the other one")
	errTheirBrand   = connect.NewError(connect.CodeFailedPrecondition, "that is the brand of a reseller")
	errManyFirms    = connect.NewError(connect.CodeResourceExhausted, "50 firms sell here already")
	errFirstUnsaid  = connect.NewError(connect.CodeFailedPrecondition, "say first who sells here now, under Seller and taxes")
	errSameFirmName = connect.NewError(connect.CodeAlreadyExists, "another firm that sells here has this name")
	errNoReseller   = connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	errNoOwnBrand   = connect.NewError(connect.CodeFailedPrecondition, "you need a name of your own first, under Name and look: your customers buy from you, and not from your host")
	errOnlyThey     = connect.NewError(connect.CodePermissionDenied, "only the reseller can say so: it is their name on the bills")
)

// ListSellers implements the SellerService.
func (s *Service) ListSellers(ctx context.Context, _ *salesv1.ListSellersRequest) (*salesv1.ListSellersResponse, error) {
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list who sells", err)
	}
	all, err := q.HostSellerNames(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list who sells", err)
	}
	known, err := s.cfg.Brands.All(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list where they sell", err)
	}
	first, err := sellers.FirstID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "find the first one who sells", err)
	}
	out := &salesv1.ListSellersResponse{}
	for _, f := range all {
		one := &salesv1.SellingFirm{Id: f.ID.String(), Name: f.Name, First: f.ID == first}
		for _, b := range known {
			if b.Seller == f.ID && !b.OfReseller {
				one.Brands = append(one.Brands, &salesv1.SellingBrand{Id: b.ID.String(), Name: b.Name, Url: b.URL})
			}
		}
		out.Sellers = append(out.Sellers, one)
	}
	return out, nil
}

// AddSeller implements the SellerService.
func (s *Service) AddSeller(ctx context.Context, req *salesv1.AddSellerRequest) (*salesv1.AddSellerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	want, err := parseSeller(req.GetSeller())
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	var saved db.Seller
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		// It also keeps two from being added at once.
		i, err := q.LockInstallationSetup(ctx)
		if err != nil {
			return err
		}
		if err := opened(i.Profile); err != nil {
			return err
		}
		if _, err := sellers.First(ctx, q); store.IsNotFound(err) {
			return errFirstUnsaid
		} else if err != nil {
			return err
		}
		all, err := q.HostSellers(ctx)
		if err != nil {
			return err
		}
		if len(all) >= maxSellers {
			return errManyFirms
		}
		saved, err = q.InsertSeller(ctx, db.InsertSellerParams{
			LegalName: want.LegalName, TradeName: want.TradeName, AddressLines: want.AddressLines, Postcode: want.Postcode, City: want.City, Region: want.Region, Country: want.Country,
			Email: want.Email, Phone: want.Phone, TaxNumber: want.TaxNumber, Registration: want.Registration,
			BankHolder: want.BankHolder, BankNumber: want.BankNumber, BankCode: want.BankCode, BankName: want.BankName, Currency: want.Currency, Now: now,
		})
		if err != nil {
			return err
		}
		// Whoever chooses one of two has to tell them apart.
		for _, f := range all {
			if sellers.Name(f) == sellers.Name(saved) {
				return errSameFirmName
			}
		}
		b, err := giveBrand(ctx, q, req.GetBrandId(), saved.ID, s)
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionSellerAdded, "seller", saved.ID, now, map[string]string{"legal_name": saved.LegalName, "brand": b.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "add a firm that sells", err)
	}
	s.reloadBrands(ctx)
	return &salesv1.AddSellerResponse{Seller: sellerMessage(saved)}, nil
}

// GiveBrand implements the SellerService.
func (s *Service) GiveBrand(ctx context.Context, req *salesv1.GiveBrandRequest) (*salesv1.GiveBrandResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetSellerId())
	if err != nil {
		return nil, errNoFirm
	}
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		to, err := q.LockSeller(ctx, id)
		if store.IsNotFound(err) {
			return errNoFirm
		}
		if err != nil {
			return err
		}
		b, err := giveBrand(ctx, q, req.GetBrandId(), to.ID, s)
		if err != nil || b.SellerID == to.ID {
			return err
		}
		return s.record(ctx, q, by, audit.ActionSellerBrand, "seller", to.ID, s.cfg.Now(), map[string]string{"seller": sellers.Name(to), "brand": b.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "have another firm sell at a brand", err)
	}
	s.reloadBrands(ctx)
	return &salesv1.GiveBrandResponse{}, nil
}

// BeginToSell implements the SellerService.
func (s *Service) BeginToSell(ctx context.Context, req *salesv1.BeginToSellRequest) (*salesv1.BeginToSellResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	reseller, err := uuid.Parse(req.GetResellerId())
	if err != nil {
		return nil, errNoReseller
	}
	if !plans.Held(ctx) {
		return nil, errOnlyThey
	}
	var id uuid.UUID
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		if have, err := q.SellerOfReseller(ctx, reseller); err == nil {
			id = have.ID
			return nil
		} else if !store.IsNotFound(err) {
			return err
		}
		if may, err := q.MayResellerSell(ctx, reseller); store.IsNotFound(err) {
			return errNoReseller
		} else if err != nil {
			return err
		} else if !may.InPlan {
			return sellers.ErrNotInPlan
		} else if !may.May {
			return auth.ErrResellerStopped
		}
		at, err := q.BrandOfReseller(ctx, reseller)
		if store.IsNotFound(err) {
			return errNoOwnBrand
		}
		if err != nil {
			return err
		}
		brand, err := q.LockBrand(ctx, at)
		if err != nil {
			return err
		}
		// Nobody gets customers meanwhile, and nobody else begins.
		r, err := q.LockResellerToEnd(ctx, reseller)
		if err != nil {
			return err
		}
		firm, err := q.InsertResellersSeller(ctx, db.InsertResellersSellerParams{ResellerID: reseller, Now: now})
		if err != nil {
			return err
		}
		id = firm.ID
		if err := sellers.GiveBrand(ctx, q, brand, id, now); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionSellerBegins, "seller", id, now, map[string]string{"reseller": r.Name, "brand": brand.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "have a reseller sell here", err)
	}
	s.reloadBrands(ctx)
	return &salesv1.BeginToSellResponse{SellerId: id.String()}, nil
}

// giveBrand has a firm sell at a brand from now on. It returns the brand as it was.
func giveBrand(ctx context.Context, q *db.Queries, brand string, to uuid.UUID, s *Service) (db.Brand, error) {
	id, err := uuid.Parse(brand)
	if err != nil {
		return db.Brand{}, errNoSuchBrand
	}
	b, err := q.LockBrand(ctx, id)
	switch {
	case store.IsNotFound(err):
		return b, errNoSuchBrand
	case err != nil:
		return b, err
	case b.ID == brands.First:
		return b, errFirstBrand
	case b.ResellerID != nil:
		return b, errTheirBrand
	}
	return b, sellers.GiveBrand(ctx, q, b, to, s.cfg.Now())
}

// reloadBrands has all requests know at once who sells where.
func (s *Service) reloadBrands(ctx context.Context) {
	if err := s.cfg.Brands.Reload(ctx); err != nil {
		s.log.ErrorContext(ctx, "could not read the brands anew", "error", err)
	}
}
