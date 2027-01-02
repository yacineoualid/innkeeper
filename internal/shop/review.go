// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Orders that wait for somebody of the staff (ADR-0052, decisions 1 to 6). They are paid, and
// nobody is a customer yet.

const (
	// remindAfter is when the staff are reminded of an order that waits, and refuseAfter when its
	// money goes back by itself.
	remindAfter = 24 * time.Hour
	refuseAfter = 7 * 24 * time.Hour
	// backAgain is how long to wait before the service is asked again to give money back.
	backAgain = 10 * time.Minute

	backDue    = "due"
	backDone   = "done"
	backFailed = "failed"
)

var (
	errDecided = connect.NewError(connect.CodeFailedPrecondition, "this order does not wait any more: look at the list again")
	errHeld    = connect.NewError(connect.CodeFailedPrecondition, "bills wait since Innkeeper was put back from a backup. Turn them on again first, under Bills → Renewals")
)

// goOn accepts an order that is paid, or has it wait for the staff if something about it is
// strange.
func (s *Service) goOn(ctx context.Context, o db.Order, payment pay.Payment) error {
	q := s.store.Queries()
	if o.State == orderReview {
		return q.LookedAtOrder(ctx, db.LookedAtOrderParams{ID: o.ID, State: orderReview, Now: s.now()})
	}
	if err := q.SeenOrderPayment(ctx, db.SeenOrderPaymentParams{ID: o.ID, ChargeID: some(payment.Money), CardID: payment.Seen.Card}); err != nil {
		return err
	}
	if payment.Seen.Card != "" {
		if n, err := s.cfg.Billing.OrderRefusals(ctx, *o.ServiceID, payment.ID); err != nil {
			s.log.WarnContext(ctx, "count the refused payments of an order", "order", o.Number, "error", err)
		} else {
			o.Refusals = int32(n) //nolint:gosec // up to a hundred
			if err := q.OrderRefusals(ctx, db.OrderRefusalsParams{ID: o.ID, Refusals: o.Refusals}); err != nil {
				return err
			}
		}
	}
	signs, err := s.strange(ctx, q, o, payment)
	if err != nil {
		return err
	}
	if len(signs) == 0 {
		return s.accept(ctx, o.ID, &payment, nil)
	}
	return s.locked(ctx, o.ID, func(tx pgx.Tx, q *db.Queries, o db.Order) error {
		if o.State == orderReview {
			return nil
		}
		if err := q.ReviewOrder(ctx, db.ReviewOrderParams{ID: o.ID, Signs: signs, Now: s.now()}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, s.now(), audit.Event{Action: audit.ActionOrderWaits, ActorIP: o.Ip, TargetType: "order", TargetID: o.ID.String(), Details: map[string]string{"order": o.Number, "signs": strings.Join(signs, " ")}}); err != nil {
			return err
		}
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventReview, Subject: o.ID.String()}); err != nil {
			return err
		}
		return s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "The order "+o.Number+" waits for you", s.aboutReview(o, signs, "Somebody ordered and paid, and something about it is strange. Nothing was made yet."))
	})
}

// warnedSign is what is strange about an order once a bank warned of its card.
const warnedSign = "A bank says that the owner of the card did not pay. Refuse it."

// Warned hears that a bank says that somebody else paid, and reports whether that is for an order
// that waits. For one that was accepted, it is about a bill.
func (s *Service) Warned(ctx context.Context, payment pay.Payment) (bool, error) {
	o, err := s.store.Queries().OrderOfAttempt(ctx, payment.Ref.Attempt)
	if store.IsNotFound(err) || err == nil && o.State != orderReview {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, s.locked(ctx, o.ID, func(tx pgx.Tx, q *db.Queries, o db.Order) error {
		if o.State != orderReview || slices.Contains(o.Signs, warnedSign) {
			return nil
		}
		signs := append([]string{warnedSign}, o.Signs...)
		if err := q.SignOrder(ctx, db.SignOrderParams{ID: o.ID, Signs: signs}); err != nil {
			return err
		}
		return s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "Refuse the order "+o.Number, s.aboutReview(o, signs, "A bank warns of the card with which an order was paid that waits for you."))
	})
}

func (s *Service) aboutReview(o db.Order, signs []string, begins string) string {
	return fmt.Sprintf("%s\n\n- %s\n\nAccept it, or give the money back: %s/console/sales/orders\n\nWhoever ordered knows that somebody looks at it, and not why. If nobody does anything, the money goes back by itself on %s.\n",
		begins, strings.Join(signs, "\n- "), s.cfg.PublicURL, s.reviewUntil(o).Format("2 January 2006"))
}

func (s *Service) reviewUntil(o db.Order) time.Time {
	if o.ReviewSince != nil {
		return o.ReviewSince.Add(refuseAfter)
	}
	return s.now().Add(refuseAfter)
}

// tryCount notes how often somebody tried to pay an order, and ends one at which somebody tries
// out cards (decision 8). It reports whether it did.
func (s *Service) tryCount(ctx context.Context, o db.Order, payment pay.Payment) (bool, error) {
	if o.ServiceID == nil || payment.Refusal == nil || payment.Way == nil || payment.Way.Kind != "card" {
		return false, nil
	}
	n, err := s.cfg.Billing.OrderRefusals(ctx, *o.ServiceID, payment.ID)
	if err != nil {
		return false, err
	}
	if err := s.store.Queries().OrderRefusals(ctx, db.OrderRefusalsParams{ID: o.ID, Refusals: int32(n)}); err != nil || n < mostRefusals { //nolint:gosec // up to a hundred
		return false, err
	}
	ended, err := s.cfg.Billing.CancelOrder(ctx, *o.ServiceID, payment.ID)
	if err != nil {
		return false, err
	}
	s.log.InfoContext(ctx, "somebody tried out cards with an order, which is ended", "order", o.Number, "refused", n, "ip", o.Ip)
	return true, s.follow(ctx, o, ended)
}

func (s *Service) orderToDecide(ctx context.Context, text string) (db.Order, error) {
	id, err := uuid.Parse(text)
	if err != nil {
		return db.Order{}, errNoOrder
	}
	o, err := s.store.Queries().GetOrder(ctx, id)
	if store.IsNotFound(err) {
		return o, errNoOrder
	}
	if err == nil && o.State != orderReview {
		err = errDecided
	}
	return o, err
}

// AcceptOrder implements the OrderService.
func (s *Service) AcceptOrder(ctx context.Context, req *shopv1.AcceptOrderRequest) (*shopv1.AcceptOrderResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	o, err := s.orderToDecide(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find an order", err)
	}
	payment, err := s.cfg.Billing.LookAtOrder(ctx, *o.ServiceID, *o.PaymentID)
	if err != nil {
		return nil, s.fail(ctx, "look at the payment of an order", err)
	}
	switch {
	case payment.State != pay.Paid && payment.State != pay.Moving:
		if err := s.follow(ctx, o, payment); err != nil {
			return nil, s.fail(ctx, "end an order that was not paid", err)
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, "their bank did not pay it after all, so it is over. They hear of it")
	case payment.GivenBack:
		return nil, connect.NewError(connect.CodeFailedPrecondition, "somebody gave money of it back at Stripe already. Refuse it, and what is left goes back, too")
	}
	if why := s.cfg.Billing.OddOrder(o, payment); why != "" {
		return nil, s.fail(ctx, "accept an order", s.odd(ctx, o, payment, why))
	}
	if err := s.accept(ctx, o.ID, &payment, &by); err != nil {
		return nil, s.fail(ctx, "accept an order", err)
	}
	return &shopv1.AcceptOrderResponse{}, nil
}

// RefuseOrder implements the OrderService.
func (s *Service) RefuseOrder(ctx context.Context, req *shopv1.RefuseOrderRequest) (*shopv1.RefuseOrderResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	reason, err := form.Line("the reason", req.GetReason(), 0, maxReason)
	if err != nil {
		return nil, err
	}
	o, err := s.orderToDecide(ctx, req.GetId())
	if err != nil {
		return nil, s.fail(ctx, "find an order", err)
	}
	err = s.refuse(ctx, o.ID, eventRefused, func(tx pgx.Tx, q *db.Queries, o db.Order) (*uuid.UUID, error) {
		for _, kind := range req.GetUnwelcome() {
			value := knownBy(o)[kind]
			if value == "" {
				return nil, form.Invalid("this is not known of the order")
			}
			if _, err := s.saveUnwelcome(ctx, q, o.SellerID, by, kind, value, reason, o.Number, false); err != nil {
				return nil, err
			}
		}
		return &by.User, by.Record(ctx, q, audit.ActionOrderRefused, "order", o.ID, s.now(), map[string]string{"order": o.Number, "reason": reason, "by": "staff"})
	})
	if err != nil {
		return nil, s.fail(ctx, "refuse an order", err)
	}
	if err := s.giveBack(ctx, o.ID); err != nil {
		s.log.WarnContext(ctx, "give the money of a refused order back", "order", o.Number, "error", err)
	}
	now, err := s.store.Queries().GetOrder(ctx, o.ID)
	if err != nil {
		return nil, s.fail(ctx, "read an order", err)
	}
	return &shopv1.RefuseOrderResponse{Later: now.MoneyBack == backDue}, nil
}

// CancelOrder implements the ShopService.
func (s *Service) CancelOrder(ctx context.Context, req *shopv1.CancelOrderRequest) (*shopv1.CancelOrderResponse, error) {
	q := s.store.Queries()
	o, err := s.byToken(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "find an order", err)
	}
	if o.State == orderReview {
		err = s.refuse(ctx, o.ID, eventCancelled, func(tx pgx.Tx, q *db.Queries, o db.Order) (*uuid.UUID, error) {
			e := audit.Event{Action: audit.ActionOrderRefused, TargetType: "order", TargetID: o.ID.String(), Details: map[string]string{"order": o.Number, "by": "whoever ordered"}}
			if ip := auth.PeerAddr(ctx); ip.IsValid() {
				e.ActorIP = &ip
			}
			_, err := audit.Append(ctx, q, s.now(), e)
			return nil, err
		})
		if err == nil {
			if back := s.giveBack(ctx, o.ID); back != nil {
				s.log.WarnContext(ctx, "give the money of a cancelled order back", "order", o.Number, "error", back)
			}
		}
	} else if o.State != orderRefused {
		err = noCancel.in(o.Language)
	}
	if errors.Is(err, errDecided) {
		err = noCancel.in(o.Language)
	}
	if err != nil {
		return nil, s.fail(ctx, "cancel an order", err)
	}
	if o, err = q.GetOrder(ctx, o.ID); err != nil {
		return nil, s.fail(ctx, "read an order", err)
	}
	m, err := s.placed(ctx, q, o)
	if err != nil {
		return nil, s.fail(ctx, "read an order", err)
	}
	return &shopv1.CancelOrderResponse{Order: m}, nil
}

// refuse ends an order that waits. record writes down who did it. Then the money has to go back.
func (s *Service) refuse(ctx context.Context, id uuid.UUID, event string, record func(tx pgx.Tx, q *db.Queries, o db.Order) (*uuid.UUID, error)) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		o, err := q.LockOrder(ctx, id)
		if err != nil {
			return err
		}
		if o.State != orderReview {
			return errDecided
		}
		by, err := record(tx, q, o)
		if err != nil {
			return err
		}
		if err := q.RefuseOrder(ctx, db.RefuseOrderParams{ID: id, By: by, Now: s.now()}); err != nil {
			return err
		}
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: event, Subject: id.String()})
	})
}

// giveBack has the money of a refused order go back to where it came from. It can be called
// again at any time.
func (s *Service) giveBack(ctx context.Context, id uuid.UUID) error {
	q := s.store.Queries()
	o, err := q.GetOrder(ctx, id)
	if err != nil || o.State != orderRefused || o.MoneyBack != backDue {
		return err
	}
	note := func(state, problem string) error {
		return q.MoneyOfOrder(ctx, db.MoneyOfOrderParams{ID: id, MoneyBack: state, Problem: problem, Now: s.now()})
	}
	if err := note(backDue, ""); err != nil {
		return err // the next look comes later, whatever happens now
	}
	payment, err := s.cfg.Billing.LookAtOrder(ctx, *o.ServiceID, *o.PaymentID)
	if err != nil {
		return err
	}
	switch payment.State {
	case pay.Paid:
	case pay.Moving:
		return nil // it goes back once it is here
	default:
		return note("", "") // it never came
	}
	sum, err := money.New(o.Gross, o.Currency)
	if err != nil {
		return err
	}
	problem, err := s.cfg.Billing.GiveBackOrder(ctx, *o.ServiceID, *o.PaymentID, o.ID, *o.EndedAt, sum)
	if err != nil {
		return err
	}
	if problem != "" {
		return s.notBack(ctx, o, problem)
	}
	return note(backDone, "")
}

// notBack is about money that did not go back. Somebody has to look.
func (s *Service) notBack(ctx context.Context, o db.Order, problem string) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.MoneyOfOrder(ctx, db.MoneyOfOrderParams{ID: o.ID, MoneyBack: backFailed, Problem: oneLine(problem, 300), Now: s.now()}); err != nil {
			return err
		}
		payment := ""
		if o.PaymentID != nil {
			payment = *o.PaymentID
		}
		return s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "The money of the order "+o.Number+" did not go back", fmt.Sprintf(
			"You did not accept the order %s, and Stripe could not give the money back: %s. Look at the payment %s at Stripe, and ask whoever ordered how they want to have it: %s/console/sales/orders\n", o.Number, problem, payment, s.cfg.PublicURL))
	})
}

// RefundFailed is about money that a bank did not take, for an order that was refused. billing
// calls it for what is not in the books.
func (s *Service) RefundFailed(ctx context.Context, ref uuid.UUID, problem string) error {
	o, err := s.store.Queries().GetOrder(ctx, ref)
	if store.IsNotFound(err) || err == nil && (o.State != orderRefused || o.MoneyBack == backFailed) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.notBack(ctx, o, problem)
}

// tendReviews reminds the staff of orders that wait, and refuses those of which nobody took care.
func (s *Service) tendReviews(ctx context.Context, q *db.Queries, held []uuid.UUID) error {
	var failed []error
	waiting, err := q.OrdersInReview(ctx)
	if err != nil {
		return err
	}
	for _, o := range waiting {
		// After a restore, one of them may have been decided in the meantime: somebody has to look.
		if !slices.Contains(held, o.SellerID) {
			failed = append(failed, s.tendReview(ctx, o))
		}
	}
	due, err := q.OrdersToGiveBack(ctx, s.now().Add(-backAgain))
	if err != nil {
		return err
	}
	for _, id := range due {
		if err := s.giveBack(ctx, id); err != nil {
			failed = append(failed, fmt.Errorf("give the money of the order %s back: %w", id, err))
		}
	}
	old, err := q.RefusedToForget(ctx, s.now().Add(-forgetAfter))
	if err != nil {
		return err
	}
	for _, o := range old {
		if o.PayerID != nil && o.ServiceID != nil {
			if err := s.cfg.Billing.ForgetOrder(ctx, *o.ServiceID, *o.PayerID); err != nil {
				failed = append(failed, err)
				continue
			}
		}
		failed = append(failed, q.ForgetRefused(ctx, o.ID))
	}
	return errors.Join(append(failed, q.EndedUnwelcome(ctx, s.now()))...)
}

func (s *Service) tendReview(ctx context.Context, o db.Order) error {
	waits := s.now().Sub(*o.ReviewSince)
	switch {
	case waits >= refuseAfter:
		err := s.refuse(ctx, o.ID, eventRefused, func(tx pgx.Tx, q *db.Queries, o db.Order) (*uuid.UUID, error) {
			_, err := audit.Append(ctx, q, s.now(), audit.Event{Action: audit.ActionOrderRefused, TargetType: "order", TargetID: o.ID.String(), Details: map[string]string{"order": o.Number, "by": "nobody: it waited for a week"}})
			if err != nil {
				return nil, err
			}
			return nil, s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "The order "+o.Number+" is over", "Nobody looked at the order "+o.Number+" for a week. So its money goes back, and whoever ordered hears that you did not accept it.\n")
		})
		if err != nil && !errors.Is(err, errDecided) {
			return err
		}
		return s.giveBack(ctx, o.ID)
	case waits >= remindAfter && o.RemindedAt == nil:
		return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			if err := q.RemindedOfOrder(ctx, db.RemindedOfOrderParams{ID: o.ID, Now: s.now()}); err != nil {
				return err
			}
			return s.cfg.Billing.Tell(ctx, tx, q, o.SellerID, "The order "+o.Number+" still waits for you", s.aboutReview(o, o.Signs, "Somebody ordered and paid a day ago, and waits for your answer."))
		})
	}
	return nil
}
