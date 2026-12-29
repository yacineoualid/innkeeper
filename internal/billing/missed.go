// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// marginOfCopy is how long before the time of a copy the questions begin: the copy takes a
// while, and clocks differ.
const marginOfCopy = 24 * time.Hour

var (
	errMissed = connect.NewError(connect.CodeUnavailable, "Innkeeper was put back from a backup, and has to ask Stripe first which bills were paid since. Stripe does not answer now: try again in a few minutes")
	errHeld   = connect.NewError(connect.CodeFailedPrecondition, "this takes a bill or a credit note, and those wait: this server was put back from a backup, and somebody has to look at the numbers first. Write to us, or try again tomorrow")
	errNoLost = connect.NewError(connect.CodeNotFound, "there is no such payment, or somebody was faster")
)

// Hold turns automatic billing off, and closes the shop, in a database that was put back from a
// copy that somebody made at a time. It does not know the bills since: the same time would be
// billed again, and new bills would get numbers that customers have on others. It reports whether
// anything of this was on.
func Hold(ctx context.Context, q *db.Queries, copied time.Time) (bool, error) {
	bills, err := q.HoldAutomaticBilling(ctx, copied)
	if err != nil {
		return false, err
	}
	shops, err := q.CloseShopAfterRestore(ctx)
	if store.IsUnknownToSchema(err) {
		return bills > 0, nil // it is from before there was a shop
	}
	if err == nil && shops > 0 && bills == 0 {
		err = q.HoldNumbers(ctx, copied)
	}
	return bills+shops > 0, err
}

// Missed writes down that Innkeeper was put back from a copy that somebody made at a time, so
// that nobody pays twice what was paid since, or is written to about it.
func Missed(ctx context.Context, q *db.Queries, copied time.Time) error {
	if err := q.MissedPayments(ctx, copied); err != nil {
		return err
	}
	if err := q.NoteCopy(ctx, db.NoteCopyParams{DueDays: usualDueDays, CopiedAt: copied}); err != nil {
		return err
	}
	return q.HoldLetters(ctx)
}

// catchUp asks the service for all that was paid since the copy from which Innkeeper was put
// back. Before that, nobody pays through it, and nothing is taken: they may have paid already.
func (s *Service) catchUp(ctx context.Context, service pay.Service, p db.PaymentService) error {
	if p.MissedSince == nil {
		return nil
	}
	found := 0
	err := service.Since(ctx, p.MissedSince.Add(-marginOfCopy), func(payment pay.Payment) error {
		found++
		return s.orderOrAdopt(ctx, p, payment)
	})
	if err != nil {
		return s.asked(ctx, p, err)
	}
	if err := s.store.Queries().CaughtUp(ctx, p.ID); err != nil {
		return err
	}
	s.log.InfoContext(ctx, "asked the payment service what was paid since the backup", "since", p.MissedSince, "payments", found)
	return nil
}

// orderOrAdopt has the shop see to a payment for an order that is no bill yet. All others are
// adopted.
func (s *Service) orderOrAdopt(ctx context.Context, p db.PaymentService, payment pay.Payment) error {
	if s.cfg.Ordered != nil && payment.Ref.Attempt != uuid.Nil {
		if known, err := s.cfg.Ordered(ctx, payment); known || err != nil {
			return err
		}
	}
	return s.adopt(ctx, p, payment)
}

// adopt writes down a payment that Innkeeper made, and that this database does not know: it was
// put back from an older copy. If the bill is not there either, somebody has to say whose the
// money is.
func (s *Service) adopt(ctx context.Context, p db.PaymentService, payment pay.Payment) error {
	q, ref := s.store.Queries(), payment.Ref
	if ref.Attempt == uuid.Nil || payment.Real != p.Real {
		return nil
	}
	if a, err := q.GetAttempt(ctx, ref.Attempt); err == nil {
		// It is there, and perhaps nobody heard how it went on.
		if a.PaymentID != nil && *a.PaymentID == payment.ID && a.FinishedAt == nil {
			return s.settle(ctx, a, payment)
		}
		return nil
	} else if !store.IsNotFound(err) {
		return err
	}
	i, err := q.GetInvoice(ctx, ref.Invoice)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	if err != nil || i.Number == nil || i.CustomerID == nil || *i.CustomerID != ref.Customer {
		return s.lose(ctx, p, payment)
	}
	for range 2 {
		n, err := q.AdoptAttempt(ctx, db.AdoptAttemptParams{
			ID: ref.Attempt, ServiceID: p.ID, CustomerID: ref.Customer, InvoiceID: i.ID, Currency: payment.Amount.Currency(), Amount: payment.Amount.Units(), Real: payment.Real, PaymentID: payment.ID,
			CreatedAt: payment.Began, Now: s.now(),
		})
		if err != nil {
			return err
		}
		if n > 0 {
			a, err := q.GetAttempt(ctx, ref.Attempt)
			if err != nil {
				return err
			}
			return s.settle(ctx, a, payment)
		}
		// The copy has another one for the same bill as open, which ended before this one began.
		open, err := q.OpenAttempt(ctx, i.ID)
		if store.IsNotFound(err) {
			return nil // somebody else was here
		}
		if err != nil {
			return err
		}
		if err := s.finish(ctx, open); err != nil {
			return err
		}
	}
	return s.lose(ctx, p, payment) // the other one is on its way
}

// lose puts a payment on the list for the staff, if it is paid.
func (s *Service) lose(ctx context.Context, p db.PaymentService, payment pay.Payment) error {
	if payment.State != pay.Paid || !payment.Real || payment.Received.Units() <= 0 {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.InsertLostPayment(ctx, db.InsertLostPaymentParams{
			ServiceID: p.ID, PaymentID: payment.ID, ChargeID: payment.Money, Currency: payment.Received.Currency(), Amount: payment.Received.Units(), Number: cut(payment.Number, 60), CustomerID: payment.Ref.Customer,
			PaidAt: payment.At, Now: s.now(),
		})
		if err != nil || n == 0 {
			return err
		}
		page := s.cfg.PublicURL + "/console/sales/ways-to-pay\n"
		if _, err := q.GetCustomer(ctx, payment.Ref.Customer); store.IsNotFound(err) {
			return s.tell(ctx, tx, q, p.SellerID, "A payment of a customer who is gone", fmt.Sprintf("Stripe has a payment of %s for %s, of somebody who became a customer after the backup from which Innkeeper was put back. That can be an order in the shop: then this is its number, and what was made for it is gone, too. Their name and address are with the payment at Stripe. Make them a customer again, with the product and the bill, and then say whose payment it is. Or give the money back at Stripe, and write to them: %s", payment.Received, payment.Number, page))
		} else if err != nil {
			return err
		}
		return s.tell(ctx, tx, q, p.SellerID, "A payment for a bill that is gone", fmt.Sprintf("Stripe has a payment of %s for the bill %s, which was written after the backup from which Innkeeper was put back. Write the bill again, and then say whose payment it is: %s", payment.Received, payment.Number, page))
	})
}

// lostMessages are the payments for bills that are gone.
func lostMessages(rows []db.ListLostPaymentsRow) []*billingv1.LostPayment {
	var out []*billingv1.LostPayment
	for _, r := range rows {
		l := r.LostPayment
		m := &billingv1.LostPayment{PaymentId: l.PaymentID, InvoiceNumber: l.Number, Amount: units(l.Amount, l.Currency), PaidAt: timestamppb.New(l.PaidAt), CustomerName: r.CustomerName}
		if l.CustomerID != nil {
			m.CustomerId = l.CustomerID.String()
		}
		out = append(out, m)
	}
	return out
}

// PlaceLostPayment implements the GatewayService.
func (s *Service) PlaceLostPayment(ctx context.Context, req *billingv1.PlaceLostPaymentRequest) (*billingv1.PlaceLostPaymentResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	r, err := askedGateway(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	service, now := r.PaymentService.ID, s.now()
	if req.GetCustomerId() == "" {
		err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
			l, err := lostPayment(ctx, q, service, req.GetPaymentId())
			if err != nil {
				return err
			}
			if err := q.DoneLostPayment(ctx, db.DoneLostPaymentParams{ServiceID: service, PaymentID: l.PaymentID, Now: now}); err != nil {
				return err
			}
			return by.Record(ctx, q, audit.ActionLostPaymentPlaced, "payment_service", service, now, map[string]string{"payment": l.PaymentID, "amount": amount(l.Amount, l.Currency).String(), "customer": "nobody"})
		})
		if err != nil {
			return nil, s.fail(ctx, "take a payment off the list", err)
		}
		return &billingv1.PlaceLostPaymentResponse{}, nil
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	var first *uuid.UUID
	if req.GetInvoiceId() != "" {
		i, err := uuid.Parse(req.GetInvoiceId())
		if err != nil {
			return nil, errNoInvoice
		}
		first = &i
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		l, err := lostPayment(ctx, q, service, req.GetPaymentId())
		if err != nil {
			return err
		}
		p, err := q.PaymentServiceOf(ctx, service)
		if err != nil {
			return err
		}
		if err := sellers.Theirs(ctx, q, p.SellerID, org); err != nil {
			return err
		}
		if first != nil {
			if _, err := payable(ctx, q, p.SellerID, customer, *first, l.Currency); err != nil {
				return err
			}
		}
		sum := amount(l.Amount, l.Currency)
		money := came{amount: sum, where: ledger.Gateway, at: l.PaidAt, note: cut(l.PaymentID+", "+l.Number, maxPaymentNote), key: "lost:" + l.PaymentID}
		if err := s.receive(ctx, q, p.SellerID, customer, money, first, &by.User, now); err != nil {
			return err
		}
		moved, err := q.MovementOfKey(ctx, db.MovementOfKeyParams{SellerID: p.SellerID, Key: paymentKey(customer, money.key)})
		if err != nil {
			return err
		}
		if err := s.nowOurs(ctx, q, p.SellerID, l, now); err != nil {
			return err
		}
		if err := q.DoneLostPayment(ctx, db.DoneLostPaymentParams{ServiceID: service, PaymentID: l.PaymentID, MovementID: &moved, Now: now}); err != nil {
			return err
		}
		details := map[string]string{"customer": org.Name, "amount": sum.String(), "payment": l.PaymentID, "number": l.Number}
		return by.Record(ctx, q, audit.ActionLostPaymentPlaced, "customer", customer, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "say whose a payment is", err)
	}
	return &billingv1.PlaceLostPaymentResponse{}, nil
}

func lostPayment(ctx context.Context, q *db.Queries, service uuid.UUID, id string) (db.LostPayment, error) {
	l, err := q.LockLostPayment(ctx, db.LockLostPaymentParams{ServiceID: service, PaymentID: id})
	if store.IsNotFound(err) || err == nil && l.DoneAt != nil {
		return l, errNoLost
	}
	return l, err
}

// nowOurs takes back that a payment on a seller's statement was not from Innkeeper, if
// that is in the books already.
func (s *Service) nowOurs(ctx context.Context, q *db.Queries, seller uuid.UUID, l db.LostPayment, now time.Time) error {
	e, err := q.EntryOfCharge(ctx, db.EntryOfChargeParams{ServiceID: l.ServiceID, ChargeID: l.ChargeID})
	if store.IsNotFound(err) || err == nil && !e.Elsewhere {
		return nil // the next look at the statement finds whose it is
	}
	if err != nil {
		return err
	}
	came := amount(e.Amount, e.Currency)
	entries := moves(ledger.Elsewhere, neg(came))
	entries = append(entries, exchanged(came, amount(l.Amount, l.Currency))...)
	if err := ledger.Post(ctx, q, ledger.Movement{Key: "ours:" + l.ServiceID.String() + ":" + e.EntryID, Kind: ledger.Settled, Seller: seller, At: e.HappenedAt, Note: cut("From Innkeeper after all: "+l.PaymentID, maxPaymentNote), Entries: entries}, now); err != nil && !errors.Is(err, ledger.ErrDone) {
		return err
	}
	return q.EntryIsOurs(ctx, db.EntryIsOursParams{ServiceID: l.ServiceID, EntryID: e.EntryID})
}
