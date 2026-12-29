// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// How an order goes on, as the database has it (migration 00095).
const (
	orderOpen     = "open"
	orderMoving   = "moving"
	orderReview   = "review"
	orderWaiting  = "waiting"
	orderAccepted = "accepted"
	orderLapsed   = "lapsed"
	orderDropped  = "dropped"
	orderOdd      = "odd"
	orderRefused  = "refused"
)

var (
	tokenLike = regexp.MustCompile(`^[0-9a-f]{32}$`)

	states = map[string]shopv1.OrderState{
		orderOpen: shopv1.OrderState_ORDER_STATE_OPEN, orderMoving: shopv1.OrderState_ORDER_STATE_MOVING, orderWaiting: shopv1.OrderState_ORDER_STATE_WAITING,
		orderAccepted: shopv1.OrderState_ORDER_STATE_ACCEPTED, orderLapsed: shopv1.OrderState_ORDER_STATE_LAPSED, orderDropped: shopv1.OrderState_ORDER_STATE_DROPPED,
		orderOdd: shopv1.OrderState_ORDER_STATE_ODD, orderReview: shopv1.OrderState_ORDER_STATE_REVIEW, orderRefused: shopv1.OrderState_ORDER_STATE_REFUSED,
	}
)

// ticked is what somebody agreed to, as it is kept with the order.
type ticked struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// newNumber makes up the number of an order, such as "B7K2-9QXM": without the characters that
// people take for one another.
func newNumber() string {
	const from = "23456789ABCDEFGHJKMNPQRSTVWXYZ" // 30 of them
	b, out := make([]byte, 1), []byte{}
	for len(out) < 9 {
		if len(out) == 4 {
			out = append(out, '-')
		}
		if _, _ = rand.Read(b); int(b[0]) < 256/len(from)*len(from) {
			out = append(out, from[int(b[0])%len(from)])
		}
	}
	return string(out)
}

// PlaceOrder implements the ShopService.
func (s *Service) PlaceOrder(ctx context.Context, req *shopv1.PlaceOrderRequest) (*shopv1.PlaceOrderResponse, error) {
	q, language := s.store.Queries(), req.GetWhat().GetLanguage()
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, language, err)
	}
	if ok, _ := s.orders.Allow(auth.PeerAddr(ctx)); !ok {
		return nil, manyOrders.in(language)
	}
	buyer, err := s.cfg.Sales.OrderedBuyer(ctx, req.GetWhat().GetBuyer())
	if err != nil {
		return nil, s.fail(ctx, "read who orders", err)
	}
	if buyer.Email == "" {
		return nil, noEmail.in(language)
	}
	if err := s.mayOrder(ctx, q, at.seller, language, buyer.Email, auth.PeerAddr(ctx)); err != nil {
		return nil, s.fail(ctx, "look whether somebody may order", err)
	}
	now, err := s.quote(ctx, q, at, req.GetWhat(), buyer, nil, nil)
	if err != nil {
		return nil, s.fail(ctx, "work out what an order costs", err)
	}
	if err := now.fits(req); err != nil {
		return nil, err
	}
	if err := s.checkAlong(&now, req.GetWhat().GetWish()); err != nil {
		return nil, s.fail(ctx, "look at whose a domain is to be", err)
	}
	begins, domain, err := s.wish(ctx, q, req, now)
	if err != nil {
		return nil, s.fail(ctx, "read how a site is to begin", err)
	}
	if req.GetToken() != "" {
		out, err := s.again(ctx, q, req, now, begins, domain)
		if err != nil {
			return nil, s.fail(ctx, "go on with an order", err)
		}
		if out != nil {
			return out, nil
		}
	}
	o, err := s.write(ctx, req, now, begins, domain)
	if err != nil {
		return nil, s.fail(ctx, "write an order down", err)
	}
	if req.GetTransfer() {
		if err := s.accept(ctx, o.ID, nil, nil); err != nil {
			return nil, s.fail(ctx, "accept an order", domains.Say(language, req.GetWhat().GetWish().GetName(), err))
		}
		return &shopv1.PlaceOrderResponse{Token: o.Token}, nil
	}
	payer, payment, err := s.cfg.Billing.BeginOrder(ctx, *now.service, pay.Order{
		Ref: pay.Ref{Attempt: o.AttemptID, Invoice: o.InvoiceID, Customer: o.CustomerID}, Amount: now.offer.First.Gross, Number: o.Number, Keep: o.KeepText != "",
	}, buyer.Email)
	if err != nil {
		// The service may have made it all the same. Nobody can pay it: nobody has seen it.
		return nil, s.fail(ctx, "begin to pay an order", err)
	}
	if err := q.NameOrderPayment(ctx, db.NameOrderPaymentParams{ID: o.ID, PaymentID: payment.ID, PayerID: some(payer)}); err != nil {
		return nil, s.fail(ctx, "write down the payment of an order", err)
	}
	return &shopv1.PlaceOrderResponse{Token: o.Token, ForBrowser: payment.ForBrowser}, nil
}

func some(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// fits compares what the page showed with what holds now.
func (n quote) fits(req *shopv1.PlaceOrderRequest) error {
	language := n.prospect.Language
	if n.noDomain != nil {
		return n.noDomain
	}
	if n.out.GetVoucherProblem() != "" || !same(req.GetGross(), n.out.GetGross()) || !slices.Equal(req.GetFacts(), n.out.GetFacts()) || n.out.GetPlusTax() {
		return otherSum.in(language)
	}
	for _, c := range n.out.GetConsents() {
		i := slices.IndexFunc(req.GetConsents(), func(o *shopv1.Consent) bool { return o.GetKind() == c.GetKind() })
		if i < 0 {
			return notTicked.in(language)
		}
		if req.GetConsents()[i].GetText() != c.GetText() {
			return otherSum.in(language)
		}
	}
	if n.own != nil {
		return nil // they pay the bill
	}
	if req.GetTransfer() {
		if !n.out.GetTransfer() {
			return noWay.in(language)
		}
		return nil
	}
	if n.out.GetCheckout() == nil {
		return noWay.in(language)
	}
	if req.GetKeepText() != n.out.GetKeepText() {
		return otherSum.in(language)
	}
	return nil
}

// write writes an order down. If it has a voucher, that is looked at once more, while nobody
// else can use it.
func (s *Service) write(ctx context.Context, req *shopv1.PlaceOrderRequest, n quote, begins, domain string) (db.Order, error) {
	buyer, err := protojson.Marshal(sales.BuyerMessage(n.prospect.Buyer))
	if err != nil {
		return db.Order{}, err
	}
	agreed := []ticked{}
	for _, c := range n.out.GetConsents() {
		agreed = append(agreed, ticked{Kind: c.GetKind().String(), Text: c.GetText()})
	}
	all, err := json.Marshal(agreed)
	if err != nil {
		return db.Order{}, err
	}
	p := db.InsertOrderParams{
		Number: newNumber(), ProductID: n.product.ID, PriceID: n.prospect.Price.ID, Buyer: buyer, Language: n.prospect.Language, Currency: n.offer.First.Gross.Currency(), Gross: n.offer.First.Gross.Units(),
		Facts: n.out.GetFacts(), Agreed: all, Begins: begins, Domain: domain, BrandID: brands.Here(ctx).ID, Now: s.now(), Real: true,
	}
	if ip := auth.PeerAddr(ctx); ip.IsValid() {
		p.Ip = &ip
	}
	if c := n.own; c != nil {
		p.ID, p.CustomerID, p.ByUser = &c.key, &c.org.ID, &c.user
	}
	if !req.GetTransfer() {
		p.ServiceID, p.Real, p.KeepText = &n.service.ID, n.service.Real, n.out.GetKeepText()
	}
	var out db.Order
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		given, on := n.prospect.Voucher, n.prospect.Price
		if a := n.prospect.Along; a != nil && a.Voucher != nil {
			given, on = a.Voucher, a.Price
		}
		if given != nil {
			v, problem, err := s.voucher(ctx, q, p.Language, given.Code, on, n.prospect.Buyer.Email, n.own != nil, true)
			if err != nil {
				return err
			}
			if problem != "" {
				return otherSum.in(p.Language)
			}
			p.VoucherID = &v.ID
		}
		if out, err = q.InsertOrder(ctx, p); err != nil {
			return err
		}
		if err := s.keepDomain(ctx, q, out.ID, n); err != nil {
			return err
		}
		for _, t := range n.texts {
			if err := q.InsertOrderText(ctx, db.InsertOrderTextParams{OrderID: out.ID, VersionID: t.Version, Agreed: t.Asks}); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// keepDomain writes down which domain an order registers, and for whom.
func (s *Service) keepDomain(ctx context.Context, q *db.Queries, order uuid.UUID, n quote) error {
	d := n.registers()
	if d == nil {
		return nil
	}
	price := n.prospect.Price.ID
	if n.prospect.Along != nil {
		price = n.prospect.Along.Price.ID
	}
	return s.cfg.Domains.Keep(ctx, q, order, price, *d)
}

// again goes on with an order that the same page placed before. If all is as it was, that is
// the one. If not, its payment is ended, and nil says to write another one. If somebody paid it
// meanwhile, it is accepted.
func (s *Service) again(ctx context.Context, q *db.Queries, req *shopv1.PlaceOrderRequest, n quote, begins, domain string) (*shopv1.PlaceOrderResponse, error) {
	o, err := s.byToken(ctx, q, req.GetToken())
	if err != nil {
		return nil, noOrder.in(n.prospect.Language)
	}
	here := &shopv1.PlaceOrderResponse{Token: o.Token}
	if o.State != orderOpen {
		if o.State == orderDropped {
			return nil, nil //nolint:nilnil // it is over: write another one
		}
		return here, nil
	}
	if o.PaymentID == nil {
		return nil, s.drop(ctx, o)
	}
	buyer, err := protojson.Marshal(sales.BuyerMessage(n.prospect.Buyer))
	if err != nil {
		return nil, err
	}
	var voucher uuid.UUID
	if n.prospect.Voucher != nil {
		voucher = n.prospect.Voucher.ID
	} else if a := n.prospect.Along; a != nil && a.Voucher != nil {
		voucher = a.Voucher.ID
	}
	had := uuid.Nil
	if o.VoucherID != nil {
		had = *o.VoucherID
	}
	if !req.GetTransfer() && o.PriceID == n.prospect.Price.ID && voucher == had && o.Gross == n.offer.First.Gross.Units() && slices.Equal(o.Facts, n.out.GetFacts()) && sameJSON(o.Buyer, buyer) &&
		o.KeepText == n.out.GetKeepText() && o.ServiceID != nil && *o.ServiceID == n.service.ID {
		payment, err := s.cfg.Billing.LookAtOrder(ctx, *o.ServiceID, *o.PaymentID)
		if err != nil {
			return nil, err
		}
		if payment.State == pay.Open || payment.State == pay.Asked {
			here.ForBrowser = payment.ForBrowser
			// Whose the domain is may be another one by now. The name is among the facts.
			if err := s.keepDomain(ctx, q, o.ID, n); err != nil {
				return nil, err
			}
			return here, q.SetOrderedSite(ctx, db.SetOrderedSiteParams{ID: o.ID, Begins: begins, Domain: domain})
		}
		return here, s.follow(ctx, o, payment)
	}
	payment, err := s.cfg.Billing.CancelOrder(ctx, *o.ServiceID, *o.PaymentID)
	if err != nil {
		return nil, err
	}
	if err := s.follow(ctx, o, payment); err != nil || payment.State == pay.Cancelled {
		return nil, err
	}
	return here, nil // somebody was faster
}

// sameJSON compares what the database has, in an order of its own, with what is about to be
// written.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	p, err := json.Marshal(x)
	if err != nil {
		return false
	}
	r, err := json.Marshal(y)
	return err == nil && bytes.Equal(p, r)
}

func (s *Service) byToken(ctx context.Context, q *db.Queries, token string) (db.Order, error) {
	if !tokenLike.MatchString(token) {
		return db.Order{}, noOrder.in("")
	}
	o, err := q.OrderOfToken(ctx, token)
	if store.IsNotFound(err) {
		return o, noOrder.in("")
	}
	return o, err
}

// buyerOf is who ordered.
func buyerOf(o db.Order) (*salesv1.Buyer, error) {
	b := &salesv1.Buyer{}
	return b, protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(o.Buyer, b)
}

// FinishOrder implements the ShopService.
func (s *Service) FinishOrder(ctx context.Context, req *shopv1.FinishOrderRequest) (*shopv1.FinishOrderResponse, error) {
	q := s.store.Queries()
	o, err := s.byToken(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "find an order", err)
	}
	if (o.State == orderOpen || o.State == orderMoving) && o.PaymentID != nil {
		payment, err := s.cfg.Billing.LookAtOrder(ctx, *o.ServiceID, *o.PaymentID)
		if err == nil {
			err = s.follow(ctx, o, payment)
		}
		if err != nil {
			return nil, s.fail(ctx, "ask what became of an order", err)
		}
		if o, err = q.GetOrder(ctx, o.ID); err != nil {
			return nil, s.fail(ctx, "read an order", err)
		}
	}
	m, err := s.placed(ctx, q, o)
	if err != nil {
		return nil, s.fail(ctx, "read an order", err)
	}
	return &shopv1.FinishOrderResponse{Order: m}, nil
}

// accountIn is how long an account can be made on the page of an order. After that, there is the
// link in the email: the address of the page may lie around for longer.
const accountIn = 24 * time.Hour

// accountOf says how it is with the account of whoever ordered. One is offered only for what is
// paid: otherwise anybody could make some with other people's addresses.
func (s *Service) accountOf(ctx context.Context, q *db.Queries, o db.Order) (shopv1.OrderAccount, error) {
	if o.State != orderAccepted || s.cfg.Customers == nil {
		return 0, nil
	}
	how, err := s.cfg.Customers.AccountOf(ctx, q, o.CustomerID)
	switch {
	case err != nil:
		return 0, err
	case how == customers.AccountThere:
		return shopv1.OrderAccount_ORDER_ACCOUNT_THERE, nil
	case how == customers.AccountOffered && o.PaidAt != nil && s.now().Sub(*o.PaidAt) < accountIn:
		return shopv1.OrderAccount_ORDER_ACCOUNT_OFFERED, nil
	}
	return 0, nil
}

// OpenAccount implements the ShopService.
func (s *Service) OpenAccount(ctx context.Context, req *shopv1.OpenAccountRequest) (*shopv1.OpenAccountResponse, error) {
	q := s.store.Queries()
	o, err := s.byToken(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "find an order", err)
	}
	how, err := s.accountOf(ctx, q, o)
	if err != nil {
		return nil, s.fail(ctx, "read the account of an order", err)
	}
	url := ""
	if how == shopv1.OrderAccount_ORDER_ACCOUNT_OFFERED {
		if url, err = s.cfg.Customers.PageLink(ctx, q, o.CustomerID); err != nil {
			return nil, s.fail(ctx, "make a link to an account", err)
		}
	}
	if url == "" {
		return nil, noAccount.in(o.Language)
	}
	return &shopv1.OpenAccountResponse{Url: url}, nil
}

// ReadOrder implements the ShopService.
func (s *Service) ReadOrder(ctx context.Context, req *shopv1.ReadOrderRequest) (*shopv1.ReadOrderResponse, error) {
	q := s.store.Queries()
	o, err := s.byToken(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "find an order", err)
	}
	m, err := s.placed(ctx, q, o)
	if err != nil {
		return nil, s.fail(ctx, "read an order", err)
	}
	return &shopv1.ReadOrderResponse{Order: m}, nil
}

// placed is an order for whoever placed it. Whoever has its address sees nothing of who that
// is.
func (s *Service) placed(ctx context.Context, q *db.Queries, o db.Order) (*shopv1.PlacedOrder, error) {
	seller, err := sellers.ByID(ctx, q, o.SellerID)
	if err == nil {
		seller, err = brands.Seller(ctx, q, seller, o.BrandID)
	}
	if err != nil {
		return nil, err
	}
	row, err := q.GetPriceOfProduct(ctx, o.PriceID)
	if err != nil {
		return nil, err
	}
	in, err := sales.WordsIn(ctx, q, o.Language)
	if err != nil {
		return nil, err
	}
	out := &shopv1.PlacedOrder{
		Number: o.Number, State: states[o.State], Host: cmp.Or(seller.TradeName, seller.LegalName), Language: o.Language, ProductName: in.Name(o.ProductID, row.Product.Name),
		Gross: form.Message(o.Gross, o.Currency), CreatedAt: timestamppb.New(o.CreatedAt), Refusal: o.Refusal, Trial: !o.Real, Again: o.Again, HostEmail: seller.Email,
		Reselling: row.Product.Kind == sales.KindReselling,
	}
	if out.Site, err = s.orderedSite(ctx, q, o); err != nil {
		return nil, err
	}
	if out.Registers, err = s.registers(ctx, q, o); err != nil {
		return nil, err
	}
	if d := out.GetRegisters(); d != nil && row.Product.Kind == kindDomain {
		out.ProductName = sales.DomainName(d.GetName())
	}
	if out.Account, err = s.accountOf(ctx, q, o); err != nil {
		return nil, err
	}
	if o.State != orderWaiting {
		return out, nil
	}
	bill, err := s.cfg.Billing.OrderBill(ctx, q, o.InvoiceID)
	if err != nil {
		return nil, err
	}
	out.Bank, out.Reference, out.InvoiceNumber, out.Code = bill.GetParties().GetSeller().GetBank(), bill.GetInvoice().GetReference(), bill.GetInvoice().GetNumber(), bill.GetPayCode()
	out.PayBy = timestamppb.New(o.AcceptedAt.Add(transferIn))
	return out, nil
}
