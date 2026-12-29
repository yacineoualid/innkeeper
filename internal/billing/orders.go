// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// What the shop needs of the books (ADR-0051). An order is worked out by the same code as a
// bill, and paid in the same steps. Only that it becomes a bill with the payment, and not
// before.

// Prospect is somebody who is about to order something. For the books, they are nobody yet.
type Prospect struct {
	// Buyer has the ID that was made up for them, and what they said of themselves so far.
	Buyer db.Buyer
	// Product has the name and the description that they read.
	Product db.Product
	Price   db.ProductPrice
	Voucher *db.Voucher
	// Language is what they read.
	Language string
	// Until is the first day after the first period, if that is not as long as others.
	Until *time.Time
	// Along is what they order together with it, such as a domain. Nil for nothing.
	Along *Along
}

// Along is something that somebody orders together with something else, in the same currency.
type Along struct {
	Product db.Product
	Price   db.ProductPrice
	Voucher *db.Voucher
}

// Offer is what a prospect pays.
type Offer struct {
	// First is the first bill. PlusTax says that a tax of the USA comes on top, about which
	// nobody was asked.
	First Total
	Costs
	// Along is what comes together with it costs. Nil for nothing.
	Along *Costs
	// Tax is how it is taxed.
	Tax tax.Decision
	// Early says that they can leave with a month's notice once the first period is over, or
	// after two years. Others leave at the end of a period.
	Early bool
	// Seller is who sells, and Note what a small enterprise says in place of a tax.
	Seller db.Seller
	Note   string
	// Day is today, where the seller is.
	Day time.Time
}

// Costs are what something costs, period after period.
type Costs struct {
	// Each is what each of the first Times periods costs, with the tax. Without a voucher, or
	// with one that holds for good, Times is zero, and it is all of them. Then comes Later.
	Each, Later money.Amount
	Times       int
	// Fee is what the beginning costs, with the tax; no money for nothing.
	Fee money.Amount
	// From and To are the first period. Zero for what is paid once.
	From, To time.Time
}

// Messages are the lines of the first bill and its taxes, as the contract has them.
func (o Offer) Messages() (lines []*billingv1.InvoiceLine, taxed []*billingv1.InvoiceTax) {
	for _, l := range o.First.Lines {
		m := &billingv1.InvoiceLine{
			Description: l.Description, Quantity: uint32(l.Quantity), Price: units(l.Price.Units(), l.Price.Currency()), TaxIncluded: l.TaxIncluded, ByHand: l.ByHand, //nolint:gosec // one of each
			Net: units(l.Net.Units(), l.Net.Currency()), Tax: uint32(l.Tax), //nolint:gosec // counted from 1
		}
		if l.From != nil && l.To != nil {
			m.From, m.To = timestamppb.New(*l.From), timestamppb.New(*l.To)
		}
		lines = append(lines, m)
	}
	for _, t := range o.First.Taxes {
		m := &billingv1.InvoiceTax{Tax: taxMessage(t.Kind, t.Country, t.Name, t.Rate), Net: units(t.Net.Units(), t.Net.Currency()), Amount: units(t.Tax.Units(), t.Tax.Currency())}
		for _, p := range t.Places {
			m.Places = append(m.Places, &billingv1.PlaceTax{Place: p.Place, Rate: p.Rate, On: units(p.On.Units(), p.On.Currency()), Amount: units(p.Tax.Units(), p.Tax.Currency())})
		}
		taxed = append(taxed, m)
	}
	return lines, taxed
}

func taxMessage(k tax.Kind, country, name string, rate tax.Rate) *salesv1.Tax {
	return &salesv1.Tax{Kind: saleKinds[string(k)], Country: country, Name: name, Rate: uint32(rate)} //nolint:gosec // 0 to 10,000
}

// TaxMessage is how the offer is taxed, as the contract has it.
func (o Offer) TaxMessage() *salesv1.Tax {
	return taxMessage(o.Tax.Kind, o.Tax.Country, o.Tax.Name, o.Tax.Rate)
}

// Offer works out what somebody would pay today. ask says to ask for a tax of the USA, which
// costs the host something; without it, that is left out.
func (s *Service) Offer(ctx context.Context, p Prospect, ask bool) (Offer, error) {
	if err := s.freshRates(ctx, p.Buyer.CustomerID, p.Price.Currency); err != nil {
		return Offer{}, err
	}
	var out Offer
	err := s.asking(ctx, func(ctx context.Context, _ pgx.Tx, q *db.Queries) error {
		var err error
		out, err = s.offer(ctx, q, p, ask)
		return err
	})
	return out, err
}

func (s *Service) offer(ctx context.Context, q *db.Queries, p Prospect, ask bool) (Offer, error) {
	seller, set, err := sellerWith(ctx, q, p.Product.SellerID, s.now())
	if err != nil {
		return Offer{}, err
	}
	today := dayOf(set, seller, s.now())
	deal, err := sales.DealOf(ctx, q, seller, p.Buyer.CustomerID, &p.Buyer, today)
	if err != nil {
		return Offer{}, err
	}
	how := taxes{decide: deal.Tax}
	if ask {
		how = taxesOf(ctx, deal)
	}
	rows := []db.LivingSubscriptionsRow{sales.Fresh(p.Buyer.CustomerID, p.Product, p.Price, p.Voucher, today)}
	if p.Until != nil {
		sub := &rows[0].Subscription
		sub.CotermTo, sub.Anchor.Int16 = p.Until, int16(p.Until.Day()) //nolint:gosec // a day of the month
	}
	if a := p.Along; a != nil {
		rows = append(rows, sales.Fresh(p.Buyer.CustomerID, a.Product, a.Price, a.Voucher, today))
	}
	items, _, err := comes(rows, today, today, 0, p.Language)
	if err != nil {
		return Offer{}, err
	}
	var lines []Line
	for _, i := range items {
		if !i.line.Price.IsZero() {
			lines = append(lines, i.line)
		}
	}
	out := Offer{Seller: deal.Seller, Note: deal.ExemptNote, Day: today, Tax: deal.Tax(p.Product.ByHand), Early: set.leaveEarly && !p.Buyer.Firm && period.Period(p.Price.Period).Months() > 0}
	if len(lines) > 0 {
		if out.First, err = Sum(p.Price.Currency, lines, how); err != nil {
			return Offer{}, err
		}
	}
	if out.Costs, err = costsOf(rows[0], out.Tax, today); err != nil || p.Along == nil {
		return out, err
	}
	along, err := costsOf(rows[1], deal.Tax(p.Along.Product.ByHand), today)
	out.Along = &along
	return out, err
}

// costsOf works out what the periods of something cost, one after the other.
func costsOf(row db.LivingSubscriptionsRow, how tax.Decision, today time.Time) (o Costs, err error) {
	taxed := func(a money.Amount) (money.Amount, error) {
		t, err := how.Price(a, row.ProductPrice.TaxIncluded)
		return t.Gross, err
	}
	every := period.Period(row.ProductPrice.Period)
	if every.Months() > 0 {
		o.From, o.To = today, every.Next(today, today.Day()).AddDate(0, 0, -1)
		if until := row.Subscription.CotermTo; until != nil {
			o.To = until.AddDate(0, 0, -1)
		}
	}
	normal := amount(row.ProductPrice.Amount, row.ProductPrice.Currency)
	less, err := lessOf(row)
	if err != nil {
		return o, err
	}
	first, err := less.Off(normal)
	if err != nil {
		return o, err
	}
	if o.Each, err = taxed(first); err != nil {
		return o, err
	}
	if o.Later, err = taxed(normal); err != nil {
		return o, err
	}
	if o.Each != o.Later && less.Periods > 0 && every.Months() > 0 {
		o.Times = less.Periods
	}
	if row.ProductPrice.Setup > 0 && row.VoucherKind != "no_fee" {
		o.Fee, err = taxed(amount(row.ProductPrice.Setup, row.ProductPrice.Currency))
	}
	return o, err
}

// ShopService is the payment service through which strangers can pay a seller, or errNoGateway. With
// a key for trying out, that is nobody but the staff.
func ShopService(ctx context.Context, q *db.Queries, seller uuid.UUID, staff bool) (db.PaymentService, error) {
	r, err := gateway(ctx, q, seller)
	if err != nil {
		return r.PaymentService, err
	}
	if p := r.PaymentService; !usable(p) || !p.Real && !staff {
		return p, errNoGateway
	}
	return r.PaymentService, nil
}

// NoGateway reports whether an error says that nobody can pay through a payment service.
func NoGateway(err error) bool { return errors.Is(err, errNoGateway) }

// ShopCheckout is what a browser needs to show the fields for paying a sum, or nil if the
// service does not take it.
func (s *Service) ShopCheckout(p db.PaymentService, sum money.Amount) *billingv1.Checkout {
	c, err := s.stripe(p.PublicKey, "").Checkout(sum)
	if err != nil {
		return nil // too little, or a currency that it does not have
	}
	return &billingv1.Checkout{Service: c.Service, Script: c.Script, Key: c.Key, Amount: c.Amount, Currency: c.Currency}
}

// BeginOrder gets a payment ready for an order that is written down. The way to pay is kept
// for the next bills, for which the service gets an entry for the customer: it returns its name.
func (s *Service) BeginOrder(ctx context.Context, p db.PaymentService, o pay.Order, email string) (payer string, payment pay.Payment, err error) {
	service, err := s.service(p)
	if err != nil {
		return "", payment, err
	}
	if o.Keep {
		if o.Payer, err = service.Payer(ctx, pay.Customer{ID: o.Customer, Email: email}); err != nil {
			return "", payment, payProblem(s.asked(ctx, p, err))
		}
	}
	payment, err = service.Begin(ctx, o)
	return o.Payer, payment, payProblem(s.asked(ctx, p, err))
}

// LookAtOrder asks what became of the payment of an order, and CancelOrder ends it unless
// somebody was faster.
func (s *Service) LookAtOrder(ctx context.Context, service uuid.UUID, payment string) (pay.Payment, error) {
	return s.withOrder(ctx, service, func(c pay.Service) (pay.Payment, error) { return c.Look(ctx, payment) })
}

// CancelOrder is described at LookAtOrder.
func (s *Service) CancelOrder(ctx context.Context, service uuid.UUID, payment string) (pay.Payment, error) {
	return s.withOrder(ctx, service, func(c pay.Service) (pay.Payment, error) { return c.Cancel(ctx, payment) })
}

func (s *Service) withOrder(ctx context.Context, id uuid.UUID, do func(pay.Service) (pay.Payment, error)) (pay.Payment, error) {
	p, err := s.store.Queries().PaymentServiceOf(ctx, id)
	if err != nil {
		return pay.Payment{}, err
	}
	if p.KeySealed == nil {
		// The account is not connected any more: nobody can ask, and nothing can be booked.
		return pay.Payment{State: pay.Cancelled}, nil
	}
	service, err := s.service(p)
	if err != nil {
		return pay.Payment{}, err
	}
	payment, err := do(service)
	return payment, payProblem(s.asked(ctx, p, err))
}

// OrderRefusals is how many tries to pay an order were refused.
func (s *Service) OrderRefusals(ctx context.Context, service uuid.UUID, payment string) (int, error) {
	n := 0
	_, err := s.withOrder(ctx, service, func(c pay.Service) (pay.Payment, error) {
		var err error
		n, err = c.Refusals(ctx, payment)
		return pay.Payment{}, err
	})
	return n, err
}

// GiveBackOrder gives the money of an order back that nobody accepted, under a key of its own. It
// can be called again after a lost answer; since is when that began. problem is why the service
// does not do it. Nothing of this is in the books: there was no bill.
func (s *Service) GiveBackOrder(ctx context.Context, service uuid.UUID, payment string, key uuid.UUID, since time.Time, sum money.Amount) (problem string, err error) {
	_, err = s.withOrder(ctx, service, func(c pay.Service) (pay.Payment, error) {
		var made pay.Refund
		err := pay.ErrGone
		if s.now().Sub(since) > sureFor {
			made, err = c.FindRefund(ctx, key, payment)
		}
		if errors.Is(err, pay.ErrGone) {
			made, err = c.GiveBack(ctx, key, payment, sum)
		}
		switch {
		case errors.Is(err, pay.ErrLater), errors.Is(err, pay.ErrKey), errors.Is(err, pay.ErrRight), ctx.Err() != nil:
			return pay.Payment{}, err
		case err != nil:
			problem = err.Error()
		case made.Failed:
			problem = cmp.Or(made.Problem, "the bank did not take it")
		}
		return pay.Payment{}, nil
	})
	return problem, err
}

// ForgetOrder has the service forget somebody who did not become a customer.
func (s *Service) ForgetOrder(ctx context.Context, id uuid.UUID, payer string) error {
	_, err := s.withOrder(ctx, id, func(c pay.Service) (pay.Payment, error) { return pay.Payment{}, c.ForgetPayer(ctx, payer) })
	return err
}

// OrderPayment is how an order was paid.
type OrderPayment struct {
	Attempt, Service uuid.UUID
	Payer, Payment   string
	Real             bool
	// Sum is what was asked for.
	Sum money.Amount
	// KeepText is what they agreed to, when and from where; empty if nothing is kept.
	KeepText string
	At       time.Time
	IP       *netip.Addr
}

// Asking does something in a transaction that writes a bill, and begins anew if a tax of the USA
// has to be asked for first.
func (s *Service) Asking(ctx context.Context, do func(ctx context.Context, tx pgx.Tx, q *db.Queries) error) error {
	return s.asking(ctx, do)
}

// BillOrder writes one bill for all that a customer has just ordered, under the ID that was made up
// for it. With a payment, it writes that down, too: Settle books it once the transaction is
// done.
func (s *Service) BillOrder(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, invoice uuid.UUID, subscriptions []uuid.UUID, paid *OrderPayment) (number string, err error) {
	h, err := s.having(ctx, q, org)
	if err != nil {
		return "", err
	}
	h.billID = &invoice
	only := func(r db.LivingSubscriptionsRow) bool { return slices.Contains(subscriptions, r.Subscription.ID) }
	id, number, err := s.bill(ctx, tx, q, h, only, h.today, nil)
	if err != nil {
		return "", err
	}
	if number == "" || id != invoice {
		return "", errors.New("an order became no bill")
	}
	if paid == nil {
		return number, nil
	}
	if paid.Payer != "" {
		if err := q.InsertPayer(ctx, db.InsertPayerParams{ServiceID: paid.Service, CustomerID: org.ID, PayerID: paid.Payer}); err != nil {
			return "", err
		}
	}
	a := db.InsertOrderedAttemptParams{
		ID: paid.Attempt, ServiceID: paid.Service, CustomerID: org.ID, InvoiceID: invoice, Currency: paid.Sum.Currency(), Amount: paid.Sum.Units(), Real: paid.Real, PaymentID: paid.Payment,
		CreatedAt: paid.At, Now: h.now,
	}
	if paid.KeepText != "" {
		a.Keep, a.AgreedText, a.AgreedAt, a.AgreedIp = true, paid.KeepText, &paid.At, paid.IP
	}
	_, err = q.InsertOrderedAttempt(ctx, a)
	return number, err
}

// TakeOrder has the bill for what a customer ordered in the panel paid with what they keep, if they
// keep anything. The caller holds them.
func (s *Service) TakeOrder(ctx context.Context, q *db.Queries, customer, invoice uuid.UUID) error {
	_, err := s.takeWith(ctx, q, customer, invoice, true, s.now())
	var known *connect.Error
	if errors.As(err, &known) {
		return nil // they pay it themselves
	}
	return err
}

// KeptWay is with what a customer's bills are paid by themselves, or nil.
func (s *Service) KeptWay(ctx context.Context, q *db.Queries, customer uuid.UUID) (*billingv1.Way, error) {
	seller, err := sellers.IDOf(ctx, q, customer)
	if err != nil {
		return nil, err
	}
	_, w, err := wayOf(ctx, q, seller, customer)
	if errors.Is(err, errNoWay) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return wayMessage(w), nil
}

// BeingPaid reports whether a payment for a bill is under way, or it is paid.
func (s *Service) BeingPaid(ctx context.Context, q *db.Queries, invoice uuid.UUID) (bool, error) {
	if _, err := q.OpenAttempt(ctx, invoice); err == nil || !store.IsNotFound(err) {
		return err == nil, err
	}
	owed, err := owedFor(ctx, q, invoice)
	return owed <= 0, err
}

// Settle books the payment of an order that has become a bill. payment is what the service
// answered. If it is not reached, the payment is looked at again within a day.
func (s *Service) Settle(ctx context.Context, attempt uuid.UUID, payment pay.Payment) error {
	a, err := s.store.Queries().GetAttempt(ctx, attempt)
	if err != nil {
		return err
	}
	return s.settle(ctx, a, payment)
}

// OddOrder says what does not fit between a payment and the order for which it was made. Empty
// if all does.
func (s *Service) OddOrder(o db.Order, payment pay.Payment) string {
	return s.odd(db.PaymentAttempt{
		ID: o.AttemptID, CustomerID: &o.CustomerID, InvoiceID: o.InvoiceID, PaymentID: o.PaymentID, Real: o.Real, Currency: o.Currency, Amount: o.Gross,
	}, payment)
}

// Tell writes to those who look after the bills of a firm that sells here.
func (s *Service) Tell(ctx context.Context, tx pgx.Tx, q *db.Queries, seller uuid.UUID, subject, text string) error {
	return s.tell(ctx, tx, q, seller, subject, text)
}

// KeepText is what somebody agrees to whose way to pay is kept for the next bills.
func KeepText(language, host string) string { return paper.Agreement(language, host) }

// OrderBill is the bill of an order, with how to pay it by transfer.
func (s *Service) OrderBill(ctx context.Context, q *db.Queries, id uuid.UUID) (*billingv1.InvoiceDetails, error) {
	return s.readDetails(ctx, q, nil, id, false, s.now())
}

// LapseOrder takes back the bill of an order that nobody paid by transfer, all of it, and ends
// what it was for: nothing was made yet, and no domain was asked for. reason says why in the language
// of the bill.
func (s *Service) LapseOrder(ctx context.Context, tx pgx.Tx, q *db.Queries, o db.Order, reason string) error {
	org, err := lock(ctx, q, o.CustomerID)
	if err != nil {
		return err
	}
	i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: o.InvoiceID, CustomerID: org.ID})
	if err != nil {
		return err
	}
	rest, err := readLeft(ctx, q, i)
	if err != nil {
		return err
	}
	t, from, err := rest.credit(nil)
	switch {
	case errors.Is(err, errNothingLeft): // the staff took it back already
	case err != nil:
		return err
	default:
		if _, err := s.giveBack(ctx, tx, q, org, []back{{invoice: i, total: t, from: from}}, func(string) string { return reason }, nil); err != nil {
			return err
		}
	}
	domain, err := q.LapseDomainOfOrder(ctx, db.LapseDomainOfOrderParams{OrderID: o.ID, Now: s.now()})
	if err == nil {
		err = s.lapse(ctx, tx, q, org, domain, o.Number, reason)
	}
	if err != nil && !store.IsNotFound(err) || o.SubscriptionID == nil {
		return err
	}
	return s.lapse(ctx, tx, q, org, *o.SubscriptionID, o.Number, reason)
}

func (s *Service) lapse(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, id uuid.UUID, number, reason string) error {
	sub, err := q.LockSubscription(ctx, id)
	if err != nil || sub.EndedAt != nil {
		return err
	}
	now := s.now()
	details, err := s.cfg.Sales.End(ctx, tx, q, sub, org, sales.End{Now: now, How: sales.EndUnpaid, Reason: reason})
	if err != nil {
		return err
	}
	details["order"] = number
	_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionSubscriptionEnded, TargetType: "customer", TargetID: org.ID.String(), Details: details})
	return err
}
