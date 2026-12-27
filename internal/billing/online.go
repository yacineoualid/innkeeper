// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// How a try to pay goes on, as the database has it. Those of internal/pay are the others.
const (
	tryNew = "new"
	tryOdd = "odd"
)

var (
	tokenLike = regexp.MustCompile(`^[0-9a-f]{32}$`)

	errNoLink      = connect.NewError(connect.CodeNotFound, "this address is for no bill")
	errOtherSum    = connect.NewError(connect.CodeFailedPrecondition, "another sum is owed by now. Open the page again")
	errMoving      = connect.NewError(connect.CodeFailedPrecondition, "this bill is being paid already, and the money is on its way")
	errNotOnline   = connect.NewError(connect.CodeFailedPrecondition, "this bill cannot be paid here now. It says how to pay it by bank transfer")
	errStripeLater = connect.NewError(connect.CodeUnavailable, "the payment service does not answer now. Try again in a minute")

	tryStates = map[string]billingv1.PayTryState{
		tryNew: billingv1.PayTryState_PAY_TRY_STATE_OPEN, string(pay.Open): billingv1.PayTryState_PAY_TRY_STATE_OPEN, string(pay.Asked): billingv1.PayTryState_PAY_TRY_STATE_ASKED,
		string(pay.Moving): billingv1.PayTryState_PAY_TRY_STATE_MOVING, string(pay.Paid): billingv1.PayTryState_PAY_TRY_STATE_PAID,
		string(pay.Cancelled): billingv1.PayTryState_PAY_TRY_STATE_CANCELLED, tryOdd: billingv1.PayTryState_PAY_TRY_STATE_ODD,
	}
)

// offered returns the service through which a customer can pay now, or errNoGateway. With a
// key for trying out, that is one customer.
func offered(ctx context.Context, q *db.Queries, customer uuid.UUID) (db.PaymentService, error) {
	r, err := gateway(ctx, q)
	if err != nil {
		return r.PaymentService, err
	}
	p := r.PaymentService
	if !usable(p) || !p.Real && (p.TrialCustomerID == nil || *p.TrialCustomerID != customer) {
		return p, errNoGateway
	}
	return p, nil
}

// payURL is where a bill of a customer's can be paid, or empty.
func (s *Service) payURL(ctx context.Context, q *db.Queries, r db.ListInvoicesRow) (string, error) {
	i, owed := r.Invoice, r.Owed
	if s.cfg.PublicURL == "" || r.MovingSince != nil || i.CustomerID == nil || i.Number == nil || i.Kind != kindInvoice || owed <= 0 {
		return "", nil
	}
	p, err := offered(ctx, q, *i.CustomerID)
	if errors.Is(err, errNoGateway) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if _, err := s.stripe(p.PublicKey, "").Checkout(amount(owed, i.Currency)); err != nil {
		return "", nil //nolint:nilerr // the service does not take this sum: then the bill is paid by transfer
	}
	token, err := q.GetPayLink(ctx, i.ID)
	if store.IsNotFound(err) {
		return "", nil
	}
	return s.cfg.PublicURL + "/pay/" + token, err
}

// linked is a bill that a link is for, with what is owed for it.
type linked struct {
	bill db.Invoice
	owed int64
}

func (s *Service) linked(ctx context.Context, q *db.Queries, token string) (linked, error) {
	if !tokenLike.MatchString(token) {
		return linked{}, errNoLink
	}
	if err := form.Open(ctx, q); err != nil {
		return linked{}, errNoLink
	}
	i, err := q.InvoiceOfPayLink(ctx, token)
	if store.IsNotFound(err) || err == nil && i.Number == nil {
		return linked{}, errNoLink
	}
	if err != nil {
		return linked{}, err
	}
	owed, err := owedFor(ctx, q, i.ID)
	return linked{i, owed}, err
}

// ReadPayPage implements the PayService.
func (s *Service) ReadPayPage(ctx context.Context, req *billingv1.ReadPayPageRequest) (*billingv1.ReadPayPageResponse, error) {
	q := s.store.Queries()
	l, err := s.linked(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "read what a link is for", err)
	}
	parties := &billingv1.Parties{}
	if err := protojson.Unmarshal(l.bill.Parties, parties); err != nil {
		return nil, s.fail(ctx, "read who is on a bill", err)
	}
	out := &billingv1.ReadPayPageResponse{Host: nameOf(parties.GetSeller()), Number: *l.bill.Number, Owed: units(max(l.owed, 0), l.bill.Currency), Language: l.bill.Language}
	if err := s.payState(ctx, q, l, out); err != nil {
		return nil, s.fail(ctx, "read whether a bill can be paid", err)
	}
	return out, nil
}

func nameOf(p *billingv1.Party) string {
	if p.GetTradeName() != "" {
		return p.GetTradeName()
	}
	return p.GetName()
}

func (s *Service) payState(ctx context.Context, q *db.Queries, l linked, out *billingv1.ReadPayPageResponse) error {
	if l.owed <= 0 {
		out.State = billingv1.PayState_PAY_STATE_SETTLED
		return nil
	}
	out.State = billingv1.PayState_PAY_STATE_CLOSED
	a, err := q.OpenAttempt(ctx, l.bill.ID)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	if err == nil && a.State == string(pay.Moving) {
		out.State, out.MovingSince, out.Trial = billingv1.PayState_PAY_STATE_MOVING, timestamppb.New(*a.MovingSince), !a.Real
		return nil
	}
	if l.bill.CustomerID == nil {
		return nil
	}
	p, err := offered(ctx, q, *l.bill.CustomerID)
	if errors.Is(err, errNoGateway) {
		return nil
	}
	if err != nil {
		return err
	}
	c, err := s.stripe(p.PublicKey, "").Checkout(amount(l.owed, l.bill.Currency))
	if err != nil {
		return nil //nolint:nilerr // the service does not take this sum
	}
	out.State, out.Trial = billingv1.PayState_PAY_STATE_OPEN, !p.Real
	out.Checkout = &billingv1.Checkout{Service: c.Service, Script: c.Script, Key: c.Key, Amount: c.Amount, Currency: c.Currency}
	return nil
}

// StartPaying implements the PayService.
func (s *Service) StartPaying(ctx context.Context, req *billingv1.StartPayingRequest) (*billingv1.StartPayingResponse, error) {
	q := s.store.Queries()
	l, err := s.linked(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "read what a link is for", err)
	}
	sum, err := form.Amount(req.GetOwed())
	if err != nil {
		return nil, err
	}
	// Whatever else stands in the way is ended first, so this happens twice at most.
	for range 3 {
		a, p, err := s.begin(ctx, l.bill, sum.Units(), sum.Currency())
		if errors.Is(err, errStale) {
			if err := s.finish(ctx, a); err != nil {
				return nil, s.fail(ctx, "end a payment that nobody made", payProblem(err))
			}
			continue
		}
		if err != nil {
			return nil, s.fail(ctx, "begin to pay a bill", payProblem(err))
		}
		if p.State == pay.Paid || p.State == pay.Moving || p.State == pay.Cancelled {
			if err := s.settle(ctx, a, p); err != nil {
				return nil, s.fail(ctx, "book a payment", err)
			}
			if p.State == pay.Cancelled {
				continue
			}
			return nil, errMoving
		}
		return &billingv1.StartPayingResponse{ForBrowser: p.ForBrowser}, nil
	}
	return nil, s.fail(ctx, "begin to pay a bill", errors.New("other payments for it come again and again"))
}

// errStale is about an open payment that does not fit any more.
var errStale = errors.New("there is an open payment for something else")

// payProblem says what went wrong at the service to whoever pays.
func payProblem(err error) error {
	switch {
	case errors.Is(err, pay.ErrLater):
		return errStripeLater
	case errors.Is(err, pay.ErrAmount):
		return errNotOnline
	}
	return err
}

// begin returns the open payment for a bill, and makes one if there is none. It is written
// down before the service hears of it: whatever happens to the answer, there is one attempt.
func (s *Service) begin(ctx context.Context, bill db.Invoice, sum int64, currency string) (db.PaymentAttempt, pay.Payment, error) {
	if bill.CustomerID == nil {
		return db.PaymentAttempt{}, pay.Payment{}, errNotOnline
	}
	now := s.now()
	var a db.PaymentAttempt
	var p db.PaymentService
	stale := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := lock(ctx, q, *bill.CustomerID); err != nil {
			return err
		}
		owed, err := owedFor(ctx, q, bill.ID)
		if err != nil {
			return err
		}
		if owed != sum || bill.Currency != currency {
			return errOtherSum
		}
		if p, err = offered(ctx, q, *bill.CustomerID); errors.Is(err, errNoGateway) {
			return errNotOnline
		} else if err != nil {
			return err
		}
		a, err = q.OpenAttempt(ctx, bill.ID)
		if store.IsNotFound(err) {
			a, err = q.InsertAttempt(ctx, db.InsertAttemptParams{ServiceID: p.ID, CustomerID: *bill.CustomerID, InvoiceID: bill.ID, Currency: currency, Amount: sum, Real: p.Real, Now: now})
			return err
		}
		if err != nil {
			return err
		}
		if a.State == string(pay.Moving) {
			return errMoving
		}
		stale = a.Amount != sum || a.ServiceID != p.ID
		return nil
	})
	if err != nil {
		return a, pay.Payment{}, err
	}
	if stale {
		return a, pay.Payment{}, errStale
	}
	service, err := s.service(p)
	if err != nil {
		return a, pay.Payment{}, err
	}
	if a.PaymentID != nil {
		payment, err := service.Look(ctx, *a.PaymentID)
		return a, payment, s.asked(ctx, p, err)
	}
	payment, err := service.Begin(ctx, pay.Order{
		Ref: pay.Ref{Attempt: a.ID, Invoice: a.InvoiceID, Customer: *bill.CustomerID}, Amount: amount(a.Amount, a.Currency), Number: *bill.Number,
	})
	if err != nil {
		return a, payment, s.asked(ctx, p, err)
	}
	// Nobody has seen it yet. If this fails, the next one makes the same one again, or
	// another, and this one stays as it is: a payment that nobody can pay.
	a.PaymentID = &payment.ID
	return a, payment, s.store.Queries().NameAttempt(ctx, db.NameAttemptParams{ID: a.ID, PaymentID: payment.ID})
}

// asked passes on what a service answered, and notes for the staff if it takes the key no
// more.
func (s *Service) asked(ctx context.Context, p db.PaymentService, err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(err, s.noteProblem(ctx, p, err, s.now()))
}

// finish ends an open payment that nobody should make any more. If somebody was faster, it is
// booked.
func (s *Service) finish(ctx context.Context, a db.PaymentAttempt) error {
	p, err := s.store.Queries().PaymentServiceOf(ctx, a.ServiceID)
	if err != nil {
		return err
	}
	if a.PaymentID == nil || p.KeySealed == nil {
		// The service has none, or none that we can ask for: nobody can have paid it, or
		// what they paid went to an account that is not connected any more.
		return s.settle(ctx, a, pay.Payment{State: pay.Cancelled})
	}
	service, err := s.service(p)
	if err != nil {
		return err
	}
	payment, err := service.Cancel(ctx, *a.PaymentID)
	if err != nil {
		return s.asked(ctx, p, err)
	}
	return s.settle(ctx, a, payment)
}

// look asks the service for a payment, and writes down what became of it.
func (s *Service) look(ctx context.Context, a db.PaymentAttempt) error {
	if a.PaymentID == nil || a.FinishedAt != nil {
		return nil
	}
	p, err := s.store.Queries().PaymentServiceOf(ctx, a.ServiceID)
	if err != nil || p.KeySealed == nil {
		return err
	}
	service, err := s.service(p)
	if err != nil {
		return err
	}
	payment, err := service.Look(ctx, *a.PaymentID)
	if err != nil {
		return s.asked(ctx, p, err)
	}
	return s.settle(ctx, a, payment)
}

// settle is the one place where money from a payment service gets into the books. payment is
// what the service said when Innkeeper asked it, and nothing that somebody sent.
func (s *Service) settle(ctx context.Context, seen db.PaymentAttempt, payment pay.Payment) error {
	now := s.now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var org db.Organization
		if seen.CustomerID != nil {
			var err error
			if org, err = lock(ctx, q, *seen.CustomerID); err != nil && !errors.Is(err, errNoCustomer) {
				return err
			}
		}
		a, err := q.LockAttempt(ctx, seen.ID)
		if err != nil || a.FinishedAt != nil {
			return err // somebody else was here
		}
		set := db.SetAttemptParams{ID: a.ID, State: string(payment.State), Now: now, WayKind: a.WayKind, WayBrand: a.WayBrand, WayLast4: a.WayLast4}
		if a.PaymentID == nil && payment.State != pay.Cancelled {
			set.State = tryNew
		}
		if w := payment.Way; w != nil {
			set.WayKind, set.WayBrand, set.WayLast4 = cut(w.Kind, 40), cut(w.Brand, 40), cut(w.Last4, 10)
		}
		if r := payment.Refusal; r != nil {
			set.RefusalCode, set.RefusalText, set.RefusalNext = cut(r.Code, 80), cut(r.Text, 300), string(r.Next)
		}
		if payment.State != pay.Paid {
			return q.SetAttempt(ctx, set)
		}
		if why := s.odd(a, payment); why != "" {
			set.State, set.Problem = tryOdd, why
			if err := q.SetAttempt(ctx, set); err != nil {
				return err
			}
			return s.tell(ctx, tx, q, "A payment that Innkeeper did not book", fmt.Sprintf("Stripe says that the payment %s was paid, but %s. So it is not in the books. Look at it at Stripe, and then write it down for the customer, or give the money back there: %s/console/sales/ways-to-pay\n", payment.ID, why, s.cfg.PublicURL))
		}
		if !a.Real {
			return q.SetAttempt(ctx, set)
		}
		id, err := s.receiveOnline(ctx, q, org, a, payment, set, now)
		if err != nil {
			return err
		}
		set.MovementID = &id
		return q.SetAttempt(ctx, set)
	})
}

// odd says what does not fit between a payment and what Innkeeper asked for. Empty if all
// does.
func (s *Service) odd(a db.PaymentAttempt, p pay.Payment) string {
	asked := amount(a.Amount, a.Currency)
	switch {
	case a.PaymentID == nil || p.ID != *a.PaymentID:
		return "it is another payment than the one that Innkeeper made"
	case a.CustomerID == nil:
		return "the customer was removed in the meantime"
	case p.Ref != pay.Ref{Attempt: a.ID, Invoice: a.InvoiceID, Customer: *a.CustomerID}:
		return "it is for another bill"
	case p.Real != a.Real:
		return "it is not known whether it is real money"
	case p.Amount != asked || p.Received != asked:
		return fmt.Sprintf("it is not over %s", asked)
	}
	return ""
}

// receiveOnline writes down that a payment came, and pays the bill with it. If the bill was
// paid in another way meanwhile, it is the customer's credit.
func (s *Service) receiveOnline(ctx context.Context, q *db.Queries, org db.Organization, a db.PaymentAttempt, payment pay.Payment, set db.SetAttemptParams, now time.Time) (uuid.UUID, error) {
	at := now
	if !payment.At.IsZero() && payment.At.Before(now) && payment.At.After(a.CreatedAt.Add(-time.Hour)) {
		at = payment.At
	}
	came := came{amount: payment.Received, where: ledger.Gateway, at: at, key: a.ID.String(), note: cut(wayText(set)+payment.ID, maxPaymentNote)}
	if err := s.receive(ctx, q, *a.CustomerID, came, &a.InvoiceID, nil, now); err != nil && !errors.Is(err, ledger.ErrDone) {
		return uuid.Nil, err
	}
	id, err := q.MovementOfKey(ctx, paymentKey(*a.CustomerID, came.key))
	if err != nil {
		return id, err
	}
	_, err = audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionPaymentRecorded, TargetType: "customer", TargetID: a.CustomerID.String(),
		Details: map[string]string{"customer": org.Name, "amount": came.amount.String(), "method": string(came.where), "on": at.Format(time.DateOnly), "payment": payment.ID},
	})
	return id, err
}

// wayText is with what somebody paid, for the staff: "visa 4242, ".
func wayText(set db.SetAttemptParams) string {
	name := set.WayBrand
	if name == "" {
		name = set.WayKind
	}
	if name == "" {
		return ""
	}
	if set.WayLast4 != "" {
		name += " " + set.WayLast4
	}
	return name + ", "
}

// FinishPaying implements the PayService.
func (s *Service) FinishPaying(ctx context.Context, req *billingv1.FinishPayingRequest) (*billingv1.FinishPayingResponse, error) {
	q := s.store.Queries()
	l, err := s.linked(ctx, q, req.GetToken())
	if err != nil {
		return nil, s.fail(ctx, "read what a link is for", err)
	}
	all, err := q.ListAttempts(ctx, l.bill.ID)
	if err != nil {
		return nil, s.fail(ctx, "read what became of a payment", err)
	}
	var a db.PaymentAttempt // the last one
	if len(all) > 0 {
		if err := s.look(ctx, all[0]); err != nil {
			return nil, s.fail(ctx, "ask what became of a payment", payProblem(err))
		}
		if a, err = q.GetAttempt(ctx, all[0].ID); err != nil {
			return nil, s.fail(ctx, "read what became of a payment", err)
		}
	}
	if l.owed, err = owedFor(ctx, q, l.bill.ID); err != nil {
		return nil, s.fail(ctx, "read what is owed", err)
	}
	page := &billingv1.ReadPayPageResponse{}
	if err := s.payState(ctx, q, l, page); err != nil {
		return nil, s.fail(ctx, "read whether a bill can be paid", err)
	}
	return &billingv1.FinishPayingResponse{State: page.State, TrialPaid: !a.Real && a.State == string(pay.Paid)}, nil
}

// tries returns what was tried for a bill, for the staff.
func tries(ctx context.Context, q *db.Queries, id uuid.UUID) ([]*billingv1.PayTry, error) {
	all, err := q.ListAttempts(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []*billingv1.PayTry
	for _, a := range all {
		m := &billingv1.PayTry{
			At: timestamppb.New(a.CreatedAt), Amount: units(a.Amount, a.Currency), State: tryStates[a.State], WayKind: a.WayKind, WayBrand: a.WayBrand, WayLast4: a.WayLast4,
			Refusal: a.RefusalText, Problem: a.Problem, Trial: !a.Real,
		}
		if a.PaymentID != nil {
			m.PaymentId = *a.PaymentID
		}
		if a.RefusedAt != nil {
			m.RefusedAt = timestamppb.New(*a.RefusedAt)
		}
		out = append(out, m)
	}
	return out, nil
}

const (
	// askEvery is how often Innkeeper asks what is new. The service rations questions.
	askEvery = 10 * time.Minute
	// unasked is after how long it looks at a payment that is not finished without a
	// reason: in rare cases, one is missing in what is new.
	unasked = 24 * time.Hour
)

// Watch asks the payment service what happened, until ctx ends.
func (s *Service) Watch(ctx context.Context) {
	for wait := calm; ; wait = askEvery {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := s.watch(ctx); err != nil && ctx.Err() == nil {
			if errors.Is(err, pay.ErrLater) {
				s.log.InfoContext(ctx, "the payment service does not answer; trying again later", "error", err)
				continue
			}
			s.log.ErrorContext(ctx, "ask the payment service what is new", "error", err)
		}
	}
}

func (s *Service) watch(ctx context.Context) error {
	q := s.store.Queries()
	if err := form.Open(ctx, q); errors.Is(err, form.ErrClosed) {
		return nil // nothing is sold here
	} else if err != nil {
		return err
	}
	r, err := gateway(ctx, q)
	if errors.Is(err, errNoGateway) {
		return nil
	}
	if err != nil {
		return err
	}
	p := r.PaymentService
	service, err := s.service(p)
	if err != nil {
		return err
	}
	before := s.now().Add(-unasked)
	news, next, err := service.News(ctx, p.NewsAfter)
	if errors.Is(err, pay.ErrGone) {
		// The list does not go back that far. So look at all that is not finished.
		before = s.now()
		news, next, err = service.News(ctx, "")
	}
	if err != nil {
		return s.asked(ctx, p, err)
	}
	// One that fails does not keep the others from being booked, and comes again tomorrow.
	var failed []error
	for _, id := range news {
		a, err := q.AttemptOfPayment(ctx, db.AttemptOfPaymentParams{ServiceID: p.ID, PaymentID: id})
		if store.IsNotFound(err) {
			continue // the host uses the account for something else, too
		}
		if err == nil {
			err = s.look(ctx, a)
		}
		if err != nil {
			failed = append(failed, err)
		}
	}
	if len(failed) == 0 {
		if err := q.SetPaymentServiceNews(ctx, db.SetPaymentServiceNewsParams{ID: p.ID, NewsAfter: next, Now: s.now()}); err != nil {
			return err
		}
	}
	ids, err := q.AttemptsToLookAt(ctx, db.AttemptsToLookAtParams{ServiceID: p.ID, Before: before})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.lookOrFinish(ctx, q, id); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// lookOrFinish looks at a payment, and ends it if its bill was paid in another way, or if
// something else is owed by now.
func (s *Service) lookOrFinish(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	a, err := q.GetAttempt(ctx, id)
	if err != nil || a.FinishedAt != nil {
		return err
	}
	owed, err := owedFor(ctx, q, a.InvoiceID)
	if err != nil {
		return err
	}
	if a.State != string(pay.Moving) && (owed != a.Amount || a.PaymentID == nil) {
		return s.finish(ctx, a)
	}
	return s.look(ctx, a)
}
