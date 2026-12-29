// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	refundNew    = "new"
	refundDone   = "done"
	refundFailed = "failed"

	// sureFor is how long a service does the same thing once, however often it is asked. Stripe
	// says a day at least.
	sureFor = 23 * time.Hour
)

var errNoOnline = connect.NewError(connect.CodeNotFound, "this customer made no such payment, or nothing is left of it to give back")

// ListGiveBacks implements the PaymentService.
func (s *Service) ListGiveBacks(ctx context.Context, req *billingv1.ListGiveBacksRequest) (*billingv1.ListGiveBacksResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q := s.store.Queries()
	seller, err := sellers.IDOf(ctx, q, customer)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.PaymentsToGiveBack(ctx, db.PaymentsToGiveBackParams{SellerID: seller, CustomerID: customer})
	if err != nil {
		return nil, s.fail(ctx, "list what can be given back", err)
	}
	out := &billingv1.ListGiveBacksResponse{}
	for _, r := range rows {
		out.Payments = append(out.Payments, &billingv1.OnlinePayment{
			Id: r.ID.String(), PaidAt: timestamppb.New(r.PaidAt), InvoiceNumber: r.Number, Amount: units(r.Amount, r.Currency), Left: units(r.LeftOfIt, r.Currency),
			Way: &billingv1.Way{Kind: r.WayKind, Brand: r.WayBrand, Last4: r.WayLast4},
		})
	}
	return out, nil
}

// GiveBack implements the PaymentService.
func (s *Service) GiveBack(ctx context.Context, req *billingv1.GiveBackRequest) (*billingv1.GiveBackResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, payment, err := ids(req.GetCustomerId(), req.GetPaymentId(), errNoOnline)
	if err != nil {
		return nil, err
	}
	sum, err := form.Amount(req.GetAmount())
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetKey())
	if err != nil {
		return nil, form.Invalid("the request has no key")
	}
	if sum.Units() <= 0 {
		return nil, form.Invalid("enter an amount above zero")
	}
	now := s.now()
	var r db.GatewayRefund
	// First it leaves the customer's credit: nobody can use the same credit twice, whatever
	// becomes of the answer.
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		if r, err = q.GetRefund(ctx, id); err == nil || !store.IsNotFound(err) {
			return err // it was sent twice
		}
		seller, err := sellers.IDOf(ctx, q, customer)
		if err != nil {
			return err
		}
		rows, err := q.PaymentsToGiveBack(ctx, db.PaymentsToGiveBackParams{SellerID: seller, CustomerID: customer})
		if err != nil {
			return err
		}
		var from *db.PaymentsToGiveBackRow
		for _, x := range rows {
			if x.ID == payment {
				from = &x
			}
		}
		if from == nil {
			return errNoOnline
		}
		if from.Currency != sum.Currency() || sum.Units() > from.LeftOfIt {
			return connect.NewError(connect.CodeFailedPrecondition, "only "+amount(from.LeftOfIt, from.Currency).String()+" is left of this payment")
		}
		credit, err := creditOf(ctx, q, seller, customer, sum.Currency())
		if err != nil {
			return err
		}
		if credit < sum.Units() {
			return connect.NewError(connect.CodeFailedPrecondition, "they have "+amount(max(credit, 0), sum.Currency()).String()+" of credit. To give more back, take a bill back first")
		}
		a, err := q.GetAttempt(ctx, payment)
		if err != nil {
			return err
		}
		if r, err = s.leaves(ctx, q, seller, id, a, sum, nil, refundNew, &by.User, now); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionGivenBack, "customer", customer, now, map[string]string{"customer": org.Name, "amount": sum.String(), "number": from.Number, "payment": *a.PaymentID})
	})
	if err != nil {
		return nil, s.fail(ctx, "give money back", err)
	}
	if err := s.carryBack(ctx, r); errors.Is(err, pay.ErrLater) {
		return &billingv1.GiveBackResponse{Later: true}, nil
	} else if err != nil {
		return nil, s.fail(ctx, "give money back", err)
	}
	return &billingv1.GiveBackResponse{}, nil
}

// leaves writes down that money of a payment goes back from a seller to its customer. The caller holds them.
func (s *Service) leaves(ctx context.Context, q *db.Queries, seller, id uuid.UUID, a db.PaymentAttempt, sum money.Amount, refund *string, state string, by *uuid.UUID, now time.Time) (db.GatewayRefund, error) {
	key := "giveback:" + id.String()
	if err := ledger.Post(ctx, q, ledger.Movement{
		Key: key, Kind: ledger.Refunded, Seller: seller, Customer: *a.CustomerID, At: now, By: by, Note: cut(wayText(db.SetAttemptParams{WayKind: a.WayKind, WayBrand: a.WayBrand, WayLast4: a.WayLast4})+*a.PaymentID, maxPaymentNote),
		Entries: []ledger.Entry{ledger.Debit(ledger.Credit, sum), {Account: ledger.Gateway, Amount: neg(sum)}},
	}, now); err != nil {
		return db.GatewayRefund{}, err
	}
	movement, err := q.MovementOfKey(ctx, db.MovementOfKeyParams{SellerID: seller, Key: key})
	if err != nil {
		return db.GatewayRefund{}, err
	}
	return q.InsertRefund(ctx, db.InsertRefundParams{ID: id, ServiceID: a.ServiceID, AttemptID: a.ID, Currency: sum.Currency(), Amount: sum.Units(), RefundID: refund, State: state, MovementID: movement, Now: now, By: by})
}

// carryBack has the service give money back. It can be called again after a lost answer.
func (s *Service) carryBack(ctx context.Context, r db.GatewayRefund) error {
	if r.State != refundNew {
		return nil
	}
	q := s.store.Queries()
	p, err := q.PaymentServiceOf(ctx, r.ServiceID)
	if err != nil || p.KeySealed == nil {
		return err
	}
	service, err := s.service(p)
	if err != nil {
		return err
	}
	a, err := q.GetAttempt(ctx, r.AttemptID)
	if err != nil {
		return err
	}
	var made pay.Refund
	err = pay.ErrGone
	if s.now().Sub(r.CreatedAt) > sureFor {
		made, err = service.FindRefund(ctx, r.ID, *a.PaymentID)
	}
	if errors.Is(err, pay.ErrGone) {
		made, err = service.GiveBack(ctx, r.ID, *a.PaymentID, amount(r.Amount, r.Currency))
	}
	if errors.Is(err, pay.ErrLater) || errors.Is(err, pay.ErrKey) || errors.Is(err, pay.ErrRight) || ctx.Err() != nil {
		return s.asked(ctx, p, err)
	}
	if err != nil {
		why := err.Error()
		if err := s.settleRefund(ctx, r, pay.Refund{Failed: true, Problem: why}); err != nil {
			return err
		}
		return connect.NewError(connect.CodeFailedPrecondition, "nothing was given back: "+why)
	}
	return s.settleRefund(ctx, r, made)
}

// settleRefund writes down what became of money that goes back. If it came back, it is the
// customer's credit again.
func (s *Service) settleRefund(ctx context.Context, seen db.GatewayRefund, made pay.Refund) error {
	now := s.now()
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.GetAttempt(ctx, seen.AttemptID)
		if err != nil {
			return err
		}
		var org db.Organization
		if a.CustomerID != nil {
			if org, err = lock(ctx, q, *a.CustomerID); err != nil {
				return err
			}
		}
		r, err := q.LockRefund(ctx, seen.ID)
		if err != nil {
			return err
		}
		set := db.SetRefundParams{ID: r.ID, State: refundDone}
		if made.ID != "" {
			set.RefundID = &made.ID
		}
		if !made.Failed {
			if r.State == refundFailed {
				return nil
			}
			return q.SetRefund(ctx, set)
		}
		if r.State == refundFailed {
			return nil
		}
		set.State, set.Problem = refundFailed, cut(made.Problem, 300)
		if err := q.SetRefund(ctx, set); err != nil {
			return err
		}
		sum := amount(r.Amount, r.Currency)
		left, err := q.GetMovement(ctx, r.MovementID)
		if err != nil {
			return err
		}
		if err := ledger.Post(ctx, q, ledger.Movement{
			Key: "undo:" + r.MovementID.String(), Kind: ledger.Refunded, Seller: left.SellerID, Customer: org.ID, At: now, Note: cut("It came back: "+made.Problem, maxPaymentNote), Undoes: &r.MovementID,
			Entries: []ledger.Entry{ledger.Debit(ledger.Gateway, sum), {Account: ledger.Credit, Amount: neg(sum)}},
		}, now); err != nil {
			return err
		}
		if made.ID == "" {
			return nil // whoever asked for it hears it at once
		}
		return s.tell(ctx, tx, q, "Money that was given back came back", fmt.Sprintf("You gave %s back to %s, and their bank did not take it: %s. It is their credit again. Ask them how they want to have it: %s/console/customers/%s\n", sum, org.Name, made.Problem, s.cfg.PublicURL, org.ID))
	})
}

// lookAtRefund sees what is new about money that goes back, also if somebody did it at the
// service. errElsewhere if it is not about our bills.
func (s *Service) lookAtRefund(ctx context.Context, service pay.Service, p db.PaymentService, id string) error {
	q := s.store.Queries()
	made, err := service.LookRefund(ctx, id)
	if err != nil {
		return err
	}
	r, err := q.RefundOfService(ctx, db.RefundOfServiceParams{ServiceID: p.ID, RefundID: id})
	if store.IsNotFound(err) && made.Ref != uuid.Nil {
		r, err = q.GetRefund(ctx, made.Ref)
	}
	if err == nil {
		return s.settleRefund(ctx, r, made)
	}
	if !store.IsNotFound(err) {
		return err
	}
	a, err := q.AttemptOfPayment(ctx, db.AttemptOfPaymentParams{ServiceID: p.ID, PaymentID: made.Payment})
	if store.IsNotFound(err) && made.Failed && made.Ref != uuid.Nil && s.cfg.RefundFailed != nil {
		// It may be of an order that nobody accepted.
		if err := s.cfg.RefundFailed(ctx, made.Ref, cmp.Or(made.Problem, "the bank did not take it")); err != nil {
			return err
		}
	}
	if store.IsNotFound(err) || err == nil && (!a.Real || a.CustomerID == nil || made.Failed) {
		return errElsewhere // nothing of it is in the books
	}
	if err != nil {
		return err
	}
	if a.MovementID == nil {
		return fmt.Errorf("the payment %s is given back, and is not in the books", made.Payment)
	}
	now := s.now()
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, *a.CustomerID)
		if err != nil {
			return err
		}
		if _, err := q.RefundOfService(ctx, db.RefundOfServiceParams{ServiceID: p.ID, RefundID: id}); err == nil || !store.IsNotFound(err) {
			return err
		}
		// It happened, whether they had credit or not.
		if _, err := s.leaves(ctx, q, p.SellerID, uuid.New(), a, made.Amount, &id, refundDone, nil, now); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionGivenBack, TargetType: "customer", TargetID: org.ID.String(), Details: map[string]string{"customer": org.Name, "amount": made.Amount.String(), "payment": made.Payment, "refund": id},
		}); err != nil {
			return err
		}
		credit, err := creditOf(ctx, q, p.SellerID, org.ID, made.Amount.Currency())
		if err != nil || credit >= 0 {
			return err
		}
		return s.tell(ctx, tx, q, "Money was given back without a credit note", fmt.Sprintf("Somebody gave %s back to %s at Stripe. They had no such credit, so they owe %s now. If they do not have to pay for something any more, take its bill back: %s/console/customers/%s\n", made.Amount, org.Name, amount(-credit, made.Amount.Currency()), s.cfg.PublicURL, org.ID))
	})
}

// lookAtDispute sees what is new about a payment that somebody takes back through their bank.
// errElsewhere if it is not about our bills.
func (s *Service) lookAtDispute(ctx context.Context, service pay.Service, p db.PaymentService, id string) error {
	q := s.store.Queries()
	d, err := service.LookDispute(ctx, id)
	if err != nil {
		return err
	}
	a, err := q.AttemptOfPayment(ctx, db.AttemptOfPaymentParams{ServiceID: p.ID, PaymentID: d.Payment})
	if store.IsNotFound(err) || err == nil && (!a.Real || a.CustomerID == nil) {
		return errElsewhere
	}
	if err != nil {
		return err
	}
	if a.MovementID == nil {
		return fmt.Errorf("the payment %s is taken back, and is not in the books", d.Payment)
	}
	now := s.now()
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, *a.CustomerID)
		if err != nil {
			return err
		}
		i, err := q.GetInvoice(ctx, a.InvoiceID)
		if err != nil {
			return err
		}
		was, err := q.GetDispute(ctx, db.GetDisputeParams{ServiceID: p.ID, DisputeID: id})
		first := store.IsNotFound(err)
		if err != nil && !first {
			return err
		}
		set := db.SaveDisputeParams{
			ServiceID: p.ID, DisputeID: id, AttemptID: a.ID, Currency: d.Amount.Currency(), Amount: d.Amount.Units(), Reason: cut(d.Reason, 80), State: string(d.State), TakenID: was.TakenID, ReturnedID: was.ReturnedID,
			OpenedAt: d.At, Now: now,
		}
		if !d.AnswerBy.IsZero() {
			set.AnswerBy = &d.AnswerBy
		}
		stopped := false
		details := map[string]string{"customer": org.Name, "amount": d.Amount.String(), "number": *i.Number, "payment": d.Payment, "reason": d.Reason, "state": string(d.State)}
		if d.Taken && set.TakenID == nil {
			if set.TakenID, err = s.bankTakes(ctx, q, i.SellerID, a, d, now); err != nil {
				return err
			}
			// Nothing is taken by itself from somebody who takes payments back.
			gone, err := q.RemoveWays(ctx, db.RemoveWaysParams{CustomerID: org.ID, Now: now})
			if err != nil {
				return err
			}
			for _, w := range gone {
				details["way"] = wayName(w)
			}
			if d.Fraud {
				if stopped, _, err = s.warned(ctx, tx, q, org, a, d.Reason, true); err != nil {
					return err
				}
			}
		}
		if d.Returned && set.ReturnedID == nil && set.TakenID != nil {
			key := "won:" + id
			if err := ledger.Post(ctx, q, ledger.Movement{
				Key: key, Kind: ledger.Received, Seller: i.SellerID, Customer: org.ID, At: now, Note: cut("The bank gave it back: "+d.Payment, maxPaymentNote),
				Entries: []ledger.Entry{ledger.Debit(ledger.Gateway, d.Amount), {Account: ledger.Credit, Amount: neg(d.Amount)}},
			}, now); err != nil {
				return err
			}
			if err := s.useCredit(ctx, q, i.SellerID, org.ID, d.Amount.Currency(), &a.InvoiceID, key, nil, now, now); err != nil {
				return err
			}
			back, err := q.MovementOfKey(ctx, db.MovementOfKeyParams{SellerID: i.SellerID, Key: key})
			if err != nil {
				return err
			}
			set.ReturnedID = &back
		}
		if err := q.SaveDispute(ctx, set); err != nil {
			return err
		}
		if d.State == pay.DisputeLost {
			// The bill is late as of now. If it was late before, it goes on from there, unless
			// that was long ago.
			if err := q.ForgetOldLetters(ctx, db.ForgetOldLettersParams{InvoiceID: a.InvoiceID, Before: now.AddDate(0, 0, -lettersCount)}); err != nil {
				return err
			}
		}
		over := d.State == pay.DisputeWon || d.State == pay.DisputeLost
		wasOver := was.State == string(pay.DisputeWon) || was.State == string(pay.DisputeLost)
		var action string
		switch {
		case first:
			action = audit.ActionDisputeOpened
		case over && !wasOver:
			action = audit.ActionDisputeClosed
		case set.TakenID != nil && was.TakenID == nil:
			action = audit.ActionDisputeOpened // until now, the bank only asked
		default:
			return nil
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: action, TargetType: "customer", TargetID: org.ID.String(), Details: details}); err != nil {
			return err
		}
		subject, text := disputeLetter(org, *i.Number, d, stopped, s.cfg.PublicURL)
		return s.tell(ctx, tx, q, subject, text)
	})
}

// bankTakes writes down that a bank took the money of a payment from a seller: its bill is open again.
func (s *Service) bankTakes(ctx context.Context, q *db.Queries, seller uuid.UUID, a db.PaymentAttempt, d pay.Dispute, now time.Time) (*uuid.UUID, error) {
	credit, err := creditOf(ctx, q, seller, *a.CustomerID, d.Amount.Currency())
	if err != nil {
		return nil, err
	}
	entries, err := reopens(ctx, q, seller, *a.CustomerID, a.InvoiceID, d.Amount, credit)
	if err != nil {
		return nil, err
	}
	key := "dispute:" + d.ID
	if err := ledger.Post(ctx, q, ledger.Movement{
		Key: key, Kind: ledger.TakenBack, Seller: seller, Customer: *a.CustomerID, At: now, Note: cut("Taken back through the bank: "+strings.ReplaceAll(d.Reason, "_", " ")+", "+d.Payment, maxPaymentNote),
		Entries: append(entries, ledger.Entry{Account: ledger.Gateway, Amount: neg(d.Amount)}),
	}, now); err != nil {
		return nil, err
	}
	id, err := q.MovementOfKey(ctx, db.MovementOfKeyParams{SellerID: seller, Key: key})
	return &id, err
}

// disputeLetter says to the staff what happened, and what they can do.
func disputeLetter(org db.Organization, number string, d pay.Dispute, stopped bool, url string) (subject, text string) {
	reason := strings.ReplaceAll(d.Reason, "_", " ")
	link := url + "/console/sales/ways-to-pay"
	answer := ""
	if !d.AnswerBy.IsZero() {
		answer = fmt.Sprintf(" You can answer once, until %s, at Stripe: https://dashboard.stripe.com/payments/%s", d.AnswerBy.Format("2 January 2006"), d.Payment)
	}
	switch {
	case d.State == pay.DisputeWon && !d.Taken:
		return "A bank asks no more about a payment", fmt.Sprintf("The bank of %s asked about %s for bill %s, and took nothing.\n\n%s\n", org.Name, d.Amount, number, link)
	case d.State == pay.DisputeWon:
		return "You won: a payment came back", fmt.Sprintf("The bank of %s gave %s for bill %s back to you. The bill is paid again.\n\n%s\n", org.Name, d.Amount, number, link)
	case d.State == pay.DisputeAsked:
		return "A bank asks about a payment", fmt.Sprintf("The bank of %s asks about %s for bill %s (%s). It has taken nothing yet.%s\n\nIf you give the money back now, it asks no more.\n\n%s\n", org.Name, d.Amount, number, reason, answer, link)
	case d.State == pay.DisputeLost && answer == "":
		return "A payment was taken back", fmt.Sprintf("%s took %s for bill %s back through their bank (%s). Nobody can answer to that any more. The bill is open again, and nothing is taken from them by itself. Their projects go on.\n\n%s\n", org.Name, d.Amount, number, reason, link)
	}
	if stopped {
		return "A payment was taken back, and " + org.Name + " is suspended", fmt.Sprintf("A bank took %s for bill %s back, as the owner of the card says that they did not pay it. %s is new, so Innkeeper has suspended all of their projects, and has written to them.%s\n\n"+
			"End all that they have, or let them go on if you know that all is well. Both are one click:\n\n%s\n", d.Amount, number, org.Name, answer, link)
	}
	return "A payment was taken back", fmt.Sprintf("%s took %s for bill %s back through their bank (%s). The bill is open again, and nothing is taken from them by itself. Their projects go on.%s\n\nSpeak with them first: often it is a mistake.\n\n%s\n", org.Name, d.Amount, number, reason, answer, link)
}
