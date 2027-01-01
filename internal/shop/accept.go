// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// payWithin is how long an order can be paid. After that, its payment is ended.
	payWithin = 24 * time.Hour
	// forgetAfter is when an order that nobody paid is deleted, with all that was entered.
	forgetAfter = 7 * 24 * time.Hour
	// transferIn is how long somebody has for a transfer.
	transferIn = 14 * 24 * time.Hour
	// lookEvery is how often a debit is looked at for which the host waits.
	lookEvery = 6 * time.Hour
	// every is how often the shop looks after its orders.
	every = time.Minute
)

// now is as exact as the database.
func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

// follow does what follows from how the payment of an order stands. payment is what the service
// said when Innkeeper asked it, and nothing that somebody sent.
func (s *Service) follow(ctx context.Context, o db.Order, payment pay.Payment) error {
	switch payment.State {
	case pay.Paid:
		if why := s.cfg.Billing.OddOrder(o, payment); why != "" {
			return s.odd(ctx, o, payment, why)
		}
		return s.goOn(ctx, o, payment)
	case pay.Moving:
		q := s.store.Queries()
		set, err := q.GetShopSettings(ctx, o.SellerID)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if !set.WaitForDebits {
			return s.goOn(ctx, o, payment)
		}
		if o.State == orderReview {
			return nil // it was looked at before the host chose to wait
		}
		return s.note(ctx, o.ID, orderMoving, "")
	case pay.Cancelled:
		return s.end(ctx, o, false)
	}
	if o.State == orderMoving || o.State == orderReview {
		// The bank did not pay the debit for which the host waited.
		return s.end(ctx, o, true)
	}
	if ended, err := s.tryCount(ctx, o, payment); ended || err != nil {
		return err
	}
	refusal := ""
	if r := payment.Refusal; r != nil {
		refusal = oneLine(r.Text, 300)
	}
	return s.note(ctx, o.ID, orderOpen, refusal)
}

// note writes down how the payment of an order stands that nobody has accepted yet.
func (s *Service) note(ctx context.Context, id uuid.UUID, state, refusal string) error {
	return s.locked(ctx, id, func(_ pgx.Tx, q *db.Queries, _ db.Order) error {
		return q.LookedAtOrder(ctx, db.LookedAtOrderParams{ID: id, State: state, Refusal: refusal, Now: s.now()})
	})
}

// locked does something with an order that is neither accepted nor over. If it is, nothing
// happens: somebody was faster.
func (s *Service) locked(ctx context.Context, id uuid.UUID, do func(tx pgx.Tx, q *db.Queries, o db.Order) error) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		o, err := q.LockOrder(ctx, id)
		if err != nil || o.State != orderOpen && o.State != orderMoving && o.State != orderReview {
			return err
		}
		return do(tx, q, o)
	})
}

// drop ends an order of which the payment service knows nothing.
func (s *Service) drop(ctx context.Context, o db.Order) error { return s.end(ctx, o, false) }

// end is about an order that nobody paid. bounced says that a debit came back, about which
// whoever ordered hears.
func (s *Service) end(ctx context.Context, o db.Order, bounced bool) error {
	return s.locked(ctx, o.ID, func(tx pgx.Tx, q *db.Queries, o db.Order) error {
		if bounced {
			if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventBounced, Subject: o.ID.String()}); err != nil {
				return err
			}
		}
		return q.EndOrder(ctx, db.EndOrderParams{ID: o.ID, State: orderDropped, Keep: bounced, Now: s.now()})
	})
}

// odd is about a payment that does not fit its order. The staff look at it: the money is there.
func (s *Service) odd(ctx context.Context, o db.Order, payment pay.Payment, why string) error {
	return s.locked(ctx, o.ID, func(tx pgx.Tx, q *db.Queries, o db.Order) error {
		if err := q.EndOrder(ctx, db.EndOrderParams{ID: o.ID, State: orderOdd, Problem: why, Keep: true, Now: s.now()}); err != nil {
			return err
		}
		return s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "A payment that does not fit the order "+o.Number,
			fmt.Sprintf("Stripe says that the payment %s for the order %s was paid, but %s. So the order is not accepted, and nothing is in the books. Look at the payment at Stripe, and give the money back there, or write to whoever ordered: %s/console/sales/orders\n", payment.ID, o.Number, why, s.cfg.PublicURL))
	})
}

// accept makes a customer of an order, with all that belongs to it, in one transaction. Then
// the payment is booked. Without one, they pay by transfer. It happens once, however often and
// from wherever it is called. One that waits for the staff is accepted only by one of them.
func (s *Service) accept(ctx context.Context, id uuid.UUID, payment *pay.Payment, by *form.Caller) error {
	attempt := uuid.Nil
	err := s.cfg.Billing.Asking(ctx, func(ctx context.Context, tx pgx.Tx, q *db.Queries) error {
		attempt = uuid.Nil
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		if err := holdCustomer(ctx, tx, q, id); err != nil {
			return err
		}
		o, err := q.LockOrder(ctx, id)
		if err != nil {
			return err
		}
		switch {
		case by != nil && o.State != orderReview:
			return errDecided
		case by == nil && o.State != orderOpen && o.State != orderMoving:
			return nil // somebody was faster
		}
		if by != nil {
			// Of a reseller whom the host has stopped: they can refuse it, and the money goes back.
			seller, err := q.GetSellerByID(ctx, o.SellerID)
			if err == nil {
				err = sellers.New(ctx, q, seller)
			}
			if err != nil {
				return err
			}
		}
		if held, err := q.HeldAfterRestore(ctx, o.SellerID); err != nil {
			return err
		} else if held && by != nil {
			return errHeld
		} else if held && !o.Again {
			// It takes a bill, and nobody knows its number. As soon as somebody has looked at them,
			// this is looked at again.
			return q.LookedAtOrder(ctx, db.LookedAtOrderParams{ID: id, State: orderMoving, Now: s.now().Add(-lookEvery)})
		}
		if err := s.become(ctx, tx, q, o, payment); err != nil {
			return err
		}
		if by != nil {
			if err := q.DecidedOrder(ctx, db.DecidedOrderParams{ID: o.ID, By: by.User}); err != nil {
				return err
			}
			if err := by.Record(ctx, q, audit.ActionOrderLetIn, "order", o.ID, s.now(), map[string]string{"order": o.Number}); err != nil {
				return err
			}
		}
		if payment != nil {
			attempt = o.AttemptID
		}
		return nil
	})
	if err != nil || attempt == uuid.Nil {
		return err
	}
	s.wake()
	// If this is not reached, or fails, the books look at the payment themselves.
	return s.cfg.Billing.Settle(ctx, attempt, *payment)
}

func (s *Service) become(ctx context.Context, tx pgx.Tx, q *db.Queries, o db.Order, payment *pay.Payment) error {
	now := s.now()
	in, err := buyerOf(o)
	if err != nil {
		return err
	}
	org, err := s.whose(ctx, tx, q, o, in, now)
	if err != nil {
		return err
	}
	row, err := q.GetPriceOfProduct(ctx, o.PriceID)
	if err != nil {
		return err
	}
	ordered := sales.Ordered{Customer: org, Product: row.Product, Price: row.ProductPrice, Number: o.Number, Waits: payment == nil && !o.Again}
	forDomain, err := q.OrderVoucherForDomain(ctx, o.ID)
	if err != nil {
		return err
	}
	if o.VoucherID != nil && !forDomain {
		v, err := q.LockVoucher(ctx, *o.VoucherID)
		if err != nil {
			return err
		}
		ordered.Voucher = &v
	}
	if row.Product.Kind == kindDomain {
		if ordered.Until, err = s.cfg.Domains.BackUntil(ctx, q, o.ID); err != nil {
			return err
		}
	}
	sub, err := s.cfg.Sales.StartOrdered(ctx, tx, q, ordered, now)
	if err != nil {
		return err
	}
	if row.Product.Kind == kindDomain {
		// Before the bill, which has its name.
		if err := s.cfg.Domains.Start(ctx, q, o.ID, org.ID, sub, false, now); err != nil {
			return err
		}
	}
	subs := []uuid.UUID{sub}
	along, domain, err := s.startAlong(ctx, tx, q, o, ordered, payment != nil, now)
	if err != nil {
		return err
	}
	if along != nil {
		subs = append(subs, *along)
	}
	var paid *billing.OrderPayment
	state := orderWaiting
	if o.Again {
		state = orderAccepted
	}
	if payment != nil {
		state = orderAccepted
		sum, err := money.New(o.Gross, o.Currency)
		if err != nil {
			return err
		}
		if o.PaymentID == nil || o.ServiceID == nil {
			return errors.New("an order is paid that has no payment")
		}
		paid = &billing.OrderPayment{Attempt: o.AttemptID, Service: *o.ServiceID, Payment: *o.PaymentID, Real: o.Real, Sum: sum, KeepText: o.KeepText, At: o.CreatedAt, IP: o.Ip}
		if o.PayerID != nil {
			paid.Payer = *o.PayerID
		}
	}
	way := "transfer"
	switch {
	case o.Again:
		way = "panel"
	case payment != nil:
		way = "online"
	}
	number, err := s.cfg.Billing.BillOrder(ctx, tx, q, org, o.InvoiceID, subs, paid)
	if err != nil {
		return err
	}
	if o.Again {
		// They ordered it, so it is paid at once if they keep a way to pay.
		if err := s.cfg.Billing.TakeOrder(ctx, q, org.ID, o.InvoiceID); err != nil {
			return err
		}
	}
	if err := q.AcceptOrder(ctx, db.AcceptOrderParams{ID: o.ID, State: state, SubscriptionID: sub, Now: now}); err != nil {
		return err
	}
	details := map[string]string{"order": o.Number, "customer": org.Name, "product": row.Product.Name, "bill": number, "gross": fmt.Sprint(form.Message(o.Gross, o.Currency).GetUnits()) + " " + o.Currency, "way": way}
	if domain != "" {
		details["domain"] = domain
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionOrderAccepted, ActorUserID: o.ByUser, ActorIP: o.Ip, TargetType: "order", TargetID: o.ID.String(), Details: details,
	}); err != nil {
		return err
	}
	return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventAccepted, Subject: o.ID.String()})
}

// whose is the customer that an order makes, with what their bills say and to what they agreed. If
// they ordered in the panel, it is the one that they are.
func (s *Service) whose(ctx context.Context, tx pgx.Tx, q *db.Queries, o db.Order, in *salesv1.Buyer, now time.Time) (db.Organization, error) {
	if o.Again {
		org, err := s.customerOf(ctx, q, o)
		if err != nil {
			return org, err
		}
		return org, agreeAgain(ctx, q, o, org)
	}
	org, err := s.cfg.Customers.Ordered(ctx, tx, q, o.CustomerID, o.BrandID, in.GetName(), in.GetAddress().GetCity(), in.GetEmail(), o.Number, now)
	if err != nil {
		return org, err
	}
	if err := s.cfg.Sales.SaveOrderedBuyer(ctx, tx, q, org.ID, sales.BuyerFrom(in), now); err != nil {
		return org, err
	}
	return org, agree(ctx, q, o, org, in)
}

// agree writes down to which texts they agreed, when they did, and from where.
func agree(ctx context.Context, q *db.Queries, o db.Order, org db.Organization, by *salesv1.Buyer) error {
	texts, err := q.OrderTexts(ctx, o.ID)
	if err != nil {
		return err
	}
	for _, t := range texts {
		if !t.Agreed {
			continue
		}
		if err := q.InsertOrderedAgreement(ctx, db.InsertOrderedAgreementParams{
			VersionID: t.TermVersion.ID, CustomerID: org.ID, CustomerName: org.Name, UserName: by.GetName(), UserEmail: by.GetEmail(), AgreedAt: o.CreatedAt, Ip: o.Ip,
		}); err != nil {
			return err
		}
	}
	return nil
}

// Ordered sees to a payment that the service says is Innkeeper's, and reports whether it is for
// an order that nobody has accepted yet. billing asks it before it looks for a lost bill.
func (s *Service) Ordered(ctx context.Context, payment pay.Payment) (bool, error) {
	o, err := s.store.Queries().OrderOfAttempt(ctx, payment.Ref.Attempt)
	if store.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch o.State {
	case orderOpen, orderMoving, orderReview:
		if o.PaymentID == nil {
			// Its name was not written down. Nobody has seen it.
			return true, nil
		}
		return true, s.follow(ctx, o, payment)
	case orderAccepted, orderWaiting, orderLapsed:
		return false, nil // it is a bill
	}
	return true, nil
}

// Run looks after the orders until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { s.makeSites(ctx) })
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		if err := s.Tend(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look after the orders of the shop", "error", err)
		}
	}
}

// Tend ends the orders that nobody paid, looks at debits, goes on with those whose transfer
// came, and takes back the others. One that fails does not keep the others from it.
func (s *Service) Tend(ctx context.Context) error {
	q, now := s.store.Queries(), s.now()
	if err := form.Open(ctx, q); errors.Is(err, form.ErrClosed) {
		return nil
	} else if err != nil {
		return err
	}
	// After a restore, nobody knows the numbers of a seller's bills, nor which transfers came since.
	held, err := q.SellersHeld(ctx)
	if err != nil {
		return err
	}
	due, err := q.OrdersToLookAt(ctx, db.OrdersToLookAtParams{Before: now.Add(-payWithin), MovingBefore: now.Add(-lookEvery), Held: held})
	if err != nil {
		return err
	}
	var failed []error
	for _, id := range due {
		if err := s.look(ctx, id); err != nil {
			failed = append(failed, err)
		}
	}
	waiting, err := q.WaitingOrders(ctx)
	if err != nil {
		return err
	}
	for _, w := range waiting {
		switch {
		case w.Credited:
			err = s.lapse(ctx, w.ID, false)
		case w.Owed <= 0:
			err = s.arrived(ctx, w.ID)
		case w.AcceptedAt.Before(now.Add(-transferIn)) && !slices.Contains(held, w.SellerID):
			err = s.lapse(ctx, w.ID, true)
		default:
			continue
		}
		if err != nil {
			failed = append(failed, err)
		}
	}
	failed = append(failed, s.tendReviews(ctx, q, held), s.getReady(ctx, q))
	old, err := q.OrdersToForget(ctx, now.Add(-forgetAfter))
	if err != nil {
		return err
	}
	for _, o := range old {
		if err := s.forget(ctx, q, o); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// look asks what became of an order that nobody has come back to. One that is not paid for too
// long is ended.
func (s *Service) look(ctx context.Context, id uuid.UUID) error {
	o, err := s.store.Queries().GetOrder(ctx, id)
	if err != nil {
		return err
	}
	if o.PaymentID == nil || o.ServiceID == nil {
		return s.drop(ctx, o)
	}
	ask := s.cfg.Billing.CancelOrder
	if o.State == orderMoving || o.State == orderReview {
		ask = s.cfg.Billing.LookAtOrder
	}
	payment, err := ask(ctx, *o.ServiceID, *o.PaymentID)
	if err != nil {
		return err
	}
	return s.follow(ctx, o, payment)
}

// arrived is about an order whose transfer came.
func (s *Service) arrived(ctx context.Context, id uuid.UUID) error {
	defer s.wake()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		o, err := q.GetOrder(ctx, id)
		if err != nil {
			return err
		}
		org, err := q.LockCustomer(ctx, o.CustomerID)
		if err != nil {
			return err
		}
		if o, err = q.LockOrder(ctx, id); err != nil || o.State != orderWaiting {
			return err
		}
		if err := q.OrderPaid(ctx, db.OrderPaidParams{ID: id, Now: s.now()}); err != nil {
			return err
		}
		if o.SubscriptionID != nil {
			if err := s.cfg.Sales.Came(ctx, tx, q, org, *o.SubscriptionID, s.now()); err != nil {
				return err
			}
		}
		if err := s.cfg.Customers.Paid(ctx, tx, q, o.CustomerID); err != nil {
			return err
		}
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventPaid, Subject: id.String()})
	})
}

// lapse ends an order for which no transfer came. told is false if the staff took the bill back
// themselves: then nobody is written to.
func (s *Service) lapse(ctx context.Context, id uuid.UUID, told bool) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The customer first, as whoever books a transfer does.
		o, err := q.GetOrder(ctx, id)
		if err != nil {
			return err
		}
		if _, err := q.LockCustomer(ctx, o.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		if o, err = q.LockOrder(ctx, id); err != nil || o.State != orderWaiting {
			return err
		}
		if err := s.cfg.Billing.LapseOrder(ctx, tx, q, o, wordsIn(o.Language).lapsed); err != nil {
			return err
		}
		if err := q.LapseOrder(ctx, db.LapseOrderParams{ID: id, Now: s.now()}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, s.now(), audit.Event{Action: audit.ActionOrderLapsed, TargetType: "order", TargetID: id.String(), Details: map[string]string{"order": o.Number}}); err != nil || !told {
			return err
		}
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventLapsed, Subject: id.String()})
	})
}

// forget deletes an order that nobody paid. The payment service forgets who it was, too.
func (s *Service) forget(ctx context.Context, q *db.Queries, o db.Order) error {
	if o.PayerID != nil && o.ServiceID != nil {
		if err := s.cfg.Billing.ForgetOrder(ctx, *o.ServiceID, *o.PayerID); err != nil {
			return err
		}
	}
	return q.DeleteOrder(ctx, o.ID)
}
