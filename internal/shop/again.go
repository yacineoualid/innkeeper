// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whoever is a customer already orders in the panel (ADR-0051, decision 33). They have it at once,
// and the bill is paid like any other: by itself with what they keep, or with the link.

// own is a customer who orders something more.
type own struct {
	org   db.Organization
	buyer db.Buyer
	// language is what they read, and user who is at it.
	language string
	user     uuid.UUID
	// key is the ID that their page made up for the order.
	key uuid.UUID
}

// theirs has all that follows happen at the address of a customer's brand: they order from whoever sells
// to them, also if somebody of the staff looks as them from another address.
func (s *Service) theirs(ctx context.Context, q *db.Queries, c own) (context.Context, error) {
	if s.cfg.Brands == nil {
		return ctx, nil
	}
	b, err := s.cfg.Brands.OfCustomer(ctx, q, c.org.ID)
	return brands.With(ctx, b), err
}

// ofCustomer returns a customer with what their bills say. The problem says why they cannot order
// now; nil if they can.
func (s *Service) ofCustomer(ctx context.Context, q *db.Queries, id string) (own, *problem, error) {
	var out own
	customer, err := uuid.Parse(id)
	if err != nil {
		return out, nil, errNoCustomer
	}
	if out.org, err = q.GetCustomer(ctx, customer); store.IsNotFound(err) {
		return out, nil, errNoCustomer
	} else if err != nil {
		return out, nil, err
	}
	if out.language, err = sales.LanguageOf(ctx, q, customer); err != nil {
		return out, nil, err
	}
	if _, why, err := sellsTo(ctx, q, out.org); err != nil || why != nil {
		return out, why, err // before their details: they need none here
	}
	row, err := q.GetBuyer(ctx, customer)
	if store.IsNotFound(err) || err == nil && row.Buyer.Email == "" {
		return out, &noDetails, nil
	}
	if err != nil {
		return out, nil, err
	}
	out.buyer = row.Buyer
	why, err := s.waits(ctx, q, out.org)
	return out, why, err
}

// sellsTo returns who sells to a customer. The problem is for that of a reseller who does not sell here.
func sellsTo(ctx context.Context, q *db.Queries, org db.Organization) (db.Seller, *problem, error) {
	seller, err := sales.SellsTo(ctx, q, org)
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return seller, &notFromUs, nil
	}
	return seller, nil, err
}

// waits says why a customer cannot order something more now; nil if they can.
func (s *Service) waits(ctx context.Context, q *db.Queries, org db.Organization) (*problem, error) {
	customer := org.ID
	seller, why, err := sellsTo(ctx, q, org)
	if err != nil || why != nil {
		return why, err
	}
	if held, err := q.HeldAfterRestore(ctx, seller.ID); err != nil || held {
		return &numbersWait, err
	}
	if waits, err := q.WaitsForTransfer(ctx, customer); err != nil || waits {
		return &firstOrderWaits, err
	}
	if owes, err := q.CustomerOwes(ctx, customer); err != nil || owes {
		return &payFirst, err
	}
	if warned, err := q.CustomerWarned(ctx, customer); err != nil || warned {
		return &askFirst, err
	}
	return nil, nil
}

// ListGoods implements the AgainService.
func (s *Service) ListGoods(ctx context.Context, req *shopv1.ListGoodsRequest) (*shopv1.ListGoodsResponse, error) {
	q := s.store.Queries()
	c, why, err := s.ofCustomer(ctx, q, req.GetCustomerId())
	if err != nil {
		return nil, s.fail(ctx, "read who orders", err)
	}
	if ctx, err = s.theirs(ctx, q, c); err != nil {
		return nil, s.fail(ctx, "read who sells to them", err)
	}
	at, err := s.at(ctx, q)
	if errors.Is(err, errShut) {
		return &shopv1.ListGoodsResponse{Shop: &shopv1.ReadShopfrontResponse{Host: at.host(), Language: c.language}}, nil
	}
	if err != nil {
		return nil, s.fail(ctx, "open the shop", err)
	}
	var buyer *db.Buyer
	if c.buyer.CustomerID != uuid.Nil {
		buyer = &c.buyer
	}
	out := &shopv1.ListGoodsResponse{}
	if out.Shop, err = s.front(ctx, q, at, c.language, buyer); err != nil {
		return nil, s.fail(ctx, "read what is on sale", err)
	}
	if sold, err := q.ResellerHasProduct(ctx, c.org.ID); err != nil {
		return nil, s.fail(ctx, "see whether they are a reseller", err)
	} else if sold {
		// Another plan is a change of what they have, and nothing that they order besides.
		out.Shop.Goods = slices.DeleteFunc(out.Shop.Goods, func(g *shopv1.Goods) bool { return g.GetKind() == salesv1.ProductKind_PRODUCT_KIND_RESELLING })
	}
	if out.Holder, err = s.known(ctx, q, at, c); err != nil {
		return nil, s.fail(ctx, "read who has their domains", err)
	}
	if out.Domains = out.Holder != nil; out.Domains {
		if out.LeadsHere, err = s.cfg.Domains.LeadsHere(ctx, q); err != nil {
			return nil, s.fail(ctx, "read the name servers", err)
		}
	}
	if why != nil {
		out.Problem = why.words(c.language)
	}
	return out, nil
}

// ask works out what something costs for a customer.
func (s *Service) ask(ctx context.Context, q *db.Queries, c own, price, code string, wish *shopv1.DomainWish) (quote, error) {
	at, err := s.at(ctx, q)
	if err != nil {
		return quote{}, s.shut(ctx, c.language, err)
	}
	return s.quote(ctx, q, at, &shopv1.QuoteRequest{PriceId: price, Voucher: code, Language: c.language}, c.buyer, &c, wish)
}

// QuoteAgain implements the AgainService.
func (s *Service) QuoteAgain(ctx context.Context, req *shopv1.QuoteAgainRequest) (*shopv1.QuoteAgainResponse, error) {
	q := s.store.Queries()
	c, why, err := s.ofCustomer(ctx, q, req.GetCustomerId())
	if err != nil {
		return nil, s.fail(ctx, "read who orders", err)
	}
	if why != nil {
		return nil, why.in(c.language)
	}
	if ctx, err = s.theirs(ctx, q, c); err != nil {
		return nil, s.fail(ctx, "read who sells to them", err)
	}
	n, err := s.ask(ctx, q, c, req.GetPriceId(), req.GetVoucher(), req.GetWish())
	if err != nil {
		return nil, s.fail(ctx, "work out what an order costs", err)
	}
	out := &shopv1.QuoteAgainResponse{Quote: n.out}
	if out.Way, err = s.cfg.Billing.KeptWay(ctx, q, c.org.ID); err != nil {
		return nil, s.fail(ctx, "read with what a customer pays", err)
	}
	return out, nil
}

// OrderAgain implements the AgainService.
func (s *Service) OrderAgain(ctx context.Context, req *shopv1.OrderAgainRequest) (*shopv1.OrderAgainResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	key, err := uuid.Parse(req.GetKey())
	if err != nil {
		return nil, form.Invalid("the order has no key: load the page again")
	}
	q := s.store.Queries()
	c, why, err := s.ofCustomer(ctx, q, req.GetCustomerId())
	if err != nil {
		return nil, s.fail(ctx, "read who orders", err)
	}
	o, err := q.GetOrder(ctx, key)
	switch {
	case err == nil && (o.CustomerID != c.org.ID || !o.Again):
		return nil, noOrder.in(c.language)
	case err == nil && o.State == orderAccepted:
		return s.orderedAgain(ctx, q, o) // a second click, or an answer that was lost
	case err != nil && !store.IsNotFound(err):
		return nil, s.fail(ctx, "find an order", err)
	}
	if why != nil {
		return nil, why.in(c.language)
	}
	if ctx, err = s.theirs(ctx, q, c); err != nil {
		return nil, s.fail(ctx, "read who sells to them", err)
	}
	if ok, _ := s.orders.Allow(auth.PeerAddr(ctx)); !ok {
		return nil, manyOrders.in(c.language)
	}
	c.user, c.key = by.User, key
	if o, err = s.writeAgain(ctx, q, c, req); err != nil {
		return nil, s.fail(ctx, "write an order down", err)
	}
	if err := s.accept(ctx, o.ID, nil, nil); err != nil {
		return nil, s.fail(ctx, "accept an order", domains.Say(c.language, req.GetWish().GetName(), err))
	}
	if o, err = q.GetOrder(ctx, key); err != nil {
		return nil, s.fail(ctx, "read an order", err)
	}
	s.wake()
	s.cfg.Billing.Wake()
	if s.cfg.Domains != nil {
		s.cfg.Domains.Wake()
	}
	return s.orderedAgain(ctx, q, o)
}

func (s *Service) writeAgain(ctx context.Context, q *db.Queries, c own, req *shopv1.OrderAgainRequest) (db.Order, error) {
	n, err := s.ask(ctx, q, c, req.GetPriceId(), req.GetVoucher(), req.GetWish())
	if err != nil {
		return db.Order{}, err
	}
	p := &shopv1.PlaceOrderRequest{Gross: req.GetGross(), Facts: req.GetFacts(), Consents: req.GetConsents(), Transfer: true, Begins: req.GetBegins(), Domain: req.GetDomain()}
	if err := n.fits(p); err != nil {
		return db.Order{}, err
	}
	if err := s.checkWish(ctx, q, c, &n, req.GetWish()); err != nil {
		return db.Order{}, err
	}
	begins, domain, err := s.wish(ctx, q, p, n)
	if err != nil {
		return db.Order{}, err
	}
	o, err := s.write(ctx, p, n, begins, domain)
	if !store.IsNotFound(err) {
		return o, err
	}
	// It was written down before, and perhaps not accepted. It has to be the same.
	if o, err = q.GetOrder(ctx, c.key); err == nil && (o.CustomerID != c.org.ID || o.PriceID != n.prospect.Price.ID || o.Gross != n.offer.First.Gross.Units() || !slices.Equal(o.Facts, n.out.GetFacts())) {
		return o, otherSum.in(c.language)
	}
	if err != nil || n.domain == nil {
		return o, err
	}
	// They may have corrected whose the domain is to be.
	return o, s.locked(ctx, o.ID, func(_ pgx.Tx, q *db.Queries, o db.Order) error {
		return s.cfg.Domains.Keep(ctx, q, o.ID, o.PriceID, *n.domain)
	})
}

func (s *Service) orderedAgain(ctx context.Context, q *db.Queries, o db.Order) (*shopv1.OrderAgainResponse, error) {
	paying, err := s.cfg.Billing.BeingPaid(ctx, q, o.InvoiceID)
	if err != nil {
		return nil, s.fail(ctx, "read how a bill is paid", err)
	}
	return &shopv1.OrderAgainResponse{Token: o.Token, Number: o.Number, InvoiceId: o.InvoiceID.String(), Paying: paying}, nil
}

// customerOf is the customer of an order that they placed in the panel. The caller holds them, so that
// nothing changes about whether they may.
func (s *Service) customerOf(ctx context.Context, q *db.Queries, o db.Order) (db.Organization, error) {
	org, err := q.GetCustomer(ctx, o.CustomerID)
	if err != nil {
		return org, err
	}
	why, err := s.waits(ctx, q, org)
	if err != nil {
		return org, err
	}
	if why != nil {
		return org, why.in(o.Language)
	}
	return org, nil
}

// agreeAgain writes down to which texts a customer agreed with an order, and who did.
func agreeAgain(ctx context.Context, q *db.Queries, o db.Order, org db.Organization) error {
	texts, err := q.OrderTexts(ctx, o.ID)
	if err != nil || o.ByUser == nil {
		return err
	}
	who, err := q.GetUser(ctx, *o.ByUser)
	if err != nil {
		return err
	}
	for _, t := range texts {
		if !t.Agreed {
			continue
		}
		if _, err := q.InsertAgreement(ctx, db.InsertAgreementParams{
			VersionID: t.TermVersion.ID, CustomerID: org.ID, UserID: &who.ID, CustomerName: org.Name, UserName: who.Name, UserEmail: who.Email, Now: o.CreatedAt, Ip: o.Ip,
		}); err != nil {
			return err
		}
	}
	return nil
}

// notYet leaves out the texts to which a customer has agreed as they are now.
func notYet(ctx context.Context, q *db.Queries, customer uuid.UUID, all []sales.Text) (map[uuid.UUID]bool, error) {
	had, err := q.ListAgreements(ctx, customer)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	for _, t := range all {
		if t.Asks && !slices.ContainsFunc(had, func(a db.ListAgreementsRow) bool { return a.VersionID == t.Version }) {
			out[t.Version] = true
		}
	}
	return out, nil
}

// holdCustomer locks the customer of an order that is theirs already, before the order, as wherever
// something of a customer's changes.
func holdCustomer(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID) error {
	o, err := q.GetOrder(ctx, id)
	if err != nil || !o.Again {
		return err
	}
	if _, err := q.LockCustomer(ctx, o.CustomerID); store.IsNotFound(err) {
		return errNoCustomer
	} else if err != nil {
		return err
	}
	return nil
}

var errNoCustomer = connect.NewError(connect.CodeNotFound, "there is no such customer")
