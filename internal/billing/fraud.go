// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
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
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/pay"
	resell "github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Banks warn when they hear that a card was stolen, and money that went back by then is not
// taken back through them, with a fee (ADR-0052, decision 13). Whoever is new is suspended at
// once; of all others, the staff only hear.

const (
	warningLetGo    = "let_go"
	warningGaveBack = "gave_back"
	// warningsFor is how long the list has those about which somebody has decided.
	warningsFor = 90 * 24 * time.Hour
)

var (
	errNotWarned = connect.NewError(connect.CodeFailedPrecondition, "nothing of this customer's waits for a decision: somebody may have been faster")
	errWarned    = connect.NewError(connect.CodeFailedPrecondition, "a project is suspended because of what a bank says of a payment: that has to be decided first")
)

// lookAtWarning sees that a bank says that somebody else paid. errElsewhere if it is not about
// our bills.
func (s *Service) lookAtWarning(ctx context.Context, service pay.Service, p db.PaymentService, id string) error {
	w, err := service.LookWarning(ctx, id)
	if errors.Is(err, pay.ErrRight) {
		s.log.WarnContext(ctx, "a bank warns of a payment, and the key may not read it", "warning", id)
		return errElsewhere
	}
	if err != nil {
		return err
	}
	if w.Payment == "" {
		return errElsewhere
	}
	q := s.store.Queries()
	a, err := q.AttemptOfPayment(ctx, db.AttemptOfPaymentParams{ServiceID: p.ID, PaymentID: w.Payment})
	if store.IsNotFound(err) && s.cfg.OrderWarned != nil {
		// It may be for an order that waits for the staff.
		payment, err := service.Look(ctx, w.Payment)
		if err != nil {
			return err
		}
		if ours, err := s.cfg.OrderWarned(ctx, payment); err != nil || ours {
			return err
		}
		return errElsewhere
	}
	if store.IsNotFound(err) || err == nil && (!a.Real || a.CustomerID == nil) {
		return errElsewhere
	}
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, *a.CustomerID)
		if err != nil {
			return err
		}
		stopped, news, err := s.warned(ctx, tx, q, org, a, w.Reason, false)
		if err != nil || !news {
			return err
		}
		i, err := q.GetInvoice(ctx, a.InvoiceID)
		if err != nil {
			return err
		}
		subject, text := warnedLetter(org, *i.Number, amount(a.Amount, a.Currency).String(), w.Reason, stopped, s.cfg.PublicURL)
		return s.tell(ctx, tx, q, i.SellerID, subject, text)
	})
}

// warned writes down that a bank says that somebody else made a payment, and suspends all that
// its customer has if they are new. The caller holds the customer. It reports whether they are
// suspended for it now, and whether any of it is news.
func (s *Service) warned(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, a db.PaymentAttempt, reason string, taken bool) (stopped, news bool, err error) {
	was, err := q.GetFraudWarning(ctx, a.ID)
	if err != nil && !store.IsNotFound(err) {
		return false, false, err
	}
	first := err != nil
	if !first && (was.State == warningGaveBack || was.Taken || !taken) {
		return was.Stopped && was.State == "open", false, nil // it is known
	}
	now := s.now()
	i, err := q.GetInvoice(ctx, a.InvoiceID)
	if err != nil {
		return false, false, err
	}
	// After a restore, old warnings come again about which somebody had decided. So the staff
	// hear of them, and nothing happens by itself.
	held, err := q.HeldAfterRestore(ctx, i.SellerID)
	if err != nil {
		return false, false, err
	}
	// What another firm sells them by now has nothing to do with it.
	buys, err := sellers.IDOf(ctx, q, org.ID)
	if err != nil {
		return false, false, err
	}
	if org.NewUntil != nil && !held && buys == i.SellerID && s.cfg.Suspend != nil {
		stopped = true
		if err := s.stopWarned(ctx, tx, q, org, i, a.Amount, taken, now); err != nil {
			return false, false, err
		}
	}
	if err := q.SaveFraudWarning(ctx, db.SaveFraudWarningParams{AttemptID: a.ID, Reason: cut(reason, 80), Taken: taken, Stopped: stopped, Now: now}); err != nil {
		return false, false, err
	}
	_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionFraudWarned, TargetType: "customer", TargetID: org.ID.String(), Details: map[string]string{
		"customer": org.Name, "number": *i.Number, "payment": *a.PaymentID, "amount": amount(a.Amount, a.Currency).String(), "reason": reason, "suspended": fmt.Sprint(stopped),
	}})
	return stopped, true, err
}

// stopWarned suspends all projects of a customer, forgets how their bills are paid, and writes
// to them: some have a bank that is wrong.
func (s *Service) stopWarned(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, i db.Invoice, sum int64, taken bool, now time.Time) error {
	if _, err := q.RemoveWays(ctx, db.RemoveWaysParams{CustomerID: org.ID, Now: now}); err != nil {
		return err
	}
	projects, err := q.LiveProjectsOfCustomer(ctx, &org.ID)
	if err != nil {
		return err
	}
	for _, id := range projects {
		if _, err := q.LockHostingAccount(ctx, id); err != nil {
			return err
		}
		if _, err := s.cfg.Suspend(ctx, tx, q, id, suspend.Fraud, paper.WarnedReason(i.Language, *i.Number), nil, now); err != nil {
			return fmt.Errorf("suspend the projects of %s: %w", org.Name, err)
		}
	}
	if err := s.stopWarnedReseller(ctx, tx, q, org, paper.WarnedReason(i.Language, *i.Number), now); err != nil {
		return fmt.Errorf("stop %s as a reseller: %w", org.Name, err)
	}
	letter, err := s.warnedPaper(ctx, q, org.ID)
	if err != nil {
		return err
	}
	letter.Number, letter.Sum, letter.Taken = *i.Number, units(sum, i.Currency), taken
	subject, text := letter.Suspended()
	_, err = s.write(ctx, tx, q, org.ID, subject, text)
	return err
}

// stopWarnedReseller stops somebody new as a reseller, and suspends what their customers have: whoever pays
// with a stolen card made these up, too.
func (s *Service) stopWarnedReseller(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, reason string, now time.Time) error {
	if _, err := q.GetReseller(ctx, org.ID); store.IsNotFound(err) || err == nil && s.cfg.Resellers == nil {
		return nil
	} else if err != nil {
		return err
	}
	if err := s.cfg.Resellers.StopFor(ctx, tx, q, org.ID, resell.StopFraud, reason, now); err != nil {
		return err
	}
	return s.cfg.Resellers.SuspendBelow(ctx, tx, q, org.ID, reason, now)
}

func (s *Service) warnedPaper(ctx context.Context, q *db.Queries, customer uuid.UUID) (paper.Warned, error) {
	deal, set, _, err := readDeal(ctx, q, customer, s.now())
	if err != nil {
		return paper.Warned{}, err
	}
	return paper.Warned{Language: languageOf(deal, set), Email: deal.Seller.Email, Host: hostName(deal.Seller)}, nil
}

// warnedLetter is what the staff are written.
func warnedLetter(org db.Organization, number, sum, reason string, stopped bool, url string) (subject, text string) {
	link := url + "/console/sales/ways-to-pay"
	why := strings.ReplaceAll(reason, "_", " ")
	if stopped {
		return "A stolen card? " + org.Name + " is suspended", fmt.Sprintf("A bank warns that the owner of the card did not make the payment of %s for bill %s (%s). %s is new, so Innkeeper has suspended all of their projects, and has written to them.\n\n"+
			"If you give the money back now, the bank does not take it, with a fee on top. If you know that all is well, let them go on. Both are one click:\n\n%s\n", sum, number, why, org.Name, link)
	}
	return "A bank warns of a payment by " + org.Name, fmt.Sprintf("A bank warns that the owner of the card did not make the payment of %s for bill %s (%s). Nothing was suspended.\n\n"+
		"Ask %s: often, somebody of the family paid, or did not know the name on the statement. If you give the money back now, the bank does not take it, with a fee on top.\n\n%s\n", sum, number, why, org.Name, link)
}

// ListFraudWarnings implements the FraudService.
func (s *Service) ListFraudWarnings(ctx context.Context, req *billingv1.ListFraudWarningsRequest) (*billingv1.ListFraudWarningsResponse, error) {
	var customer *uuid.UUID
	if req.GetCustomerId() != "" {
		id, err := uuid.Parse(req.GetCustomerId())
		if err != nil {
			return nil, errNoCustomer
		}
		customer = &id
	}
	q := s.store.Queries()
	seller, err := askedOf(ctx, q, customer)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListFraudWarnings(ctx, db.ListFraudWarningsParams{SellerID: seller, CustomerID: customer, Since: s.now().Add(-warningsFor)})
	if err != nil {
		return nil, s.fail(ctx, "list the warnings of banks", err)
	}
	out := &billingv1.ListFraudWarningsResponse{}
	for _, r := range rows {
		w := &billingv1.FraudWarning{
			CustomerName: r.CustomerName, InvoiceId: r.InvoiceID.String(), Amount: units(r.Amount, r.Currency), Reason: r.FraudWarning.Reason, Taken: r.FraudWarning.Taken, Stopped: r.FraudWarning.Stopped,
			HeardAt: timestamppb.New(r.FraudWarning.HeardAt), DecidedBy: r.ByName,
			Decision: map[string]billingv1.FraudDecision{warningLetGo: billingv1.FraudDecision_FRAUD_DECISION_LET_GO, warningGaveBack: billingv1.FraudDecision_FRAUD_DECISION_GAVE_BACK}[r.FraudWarning.State],
		}
		if r.CustomerID != nil {
			w.CustomerId = r.CustomerID.String()
		}
		if r.PaymentID != nil {
			w.PaymentId = *r.PaymentID
		}
		if r.Number != nil {
			w.InvoiceNumber = *r.Number
		}
		if at := r.FraudWarning.DecidedAt; at != nil {
			w.DecidedAt = timestamppb.New(*at)
		}
		out.Warnings = append(out.Warnings, w)
	}
	return out, nil
}

// LetWarnedGoOn implements the FraudService.
func (s *Service) LetWarnedGoOn(ctx context.Context, req *billingv1.LetWarnedGoOnRequest) (*billingv1.LetWarnedGoOnResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		now := s.now()
		n, err := q.DecideFraudWarnings(ctx, db.DecideFraudWarningsParams{CustomerID: customer, State: warningLetGo, By: by.User, Now: now})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotWarned
		}
		stopped, err := q.CustomerWarned(ctx, customer)
		if err != nil {
			return err
		}
		var projects []uuid.UUID
		if stopped {
			if projects, err = q.LiveProjectsOfCustomer(ctx, &customer); err != nil {
				return err
			}
		}
		goOn := false
		for _, id := range projects {
			if _, err := q.LockHostingAccount(ctx, id); err != nil {
				return err
			}
			changed, err := s.cfg.Suspend(ctx, tx, q, id, suspend.Fraud, "", &by.User, now)
			if err != nil {
				return err
			}
			goOn = goOn || changed
		}
		if _, err := q.GetReseller(ctx, customer); err == nil && s.cfg.Resellers != nil {
			if err := s.cfg.Resellers.StopFor(ctx, tx, q, customer, resell.StopFraud, "", now); err != nil {
				return err
			}
			goOn = goOn || stopped
		} else if err != nil && !store.IsNotFound(err) {
			return err
		}
		if err := by.Record(ctx, q, audit.ActionFraudLetGo, "customer", customer, now, map[string]string{"customer": org.Name}); err != nil || !goOn {
			return err
		}
		letter, err := s.warnedPaper(ctx, q, customer)
		if err != nil {
			return err
		}
		subject, text := letter.GoesOn()
		_, err = s.write(ctx, tx, q, customer, subject, text)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "let a customer go on", err)
	}
	s.Wake() // bills of theirs rested
	return &billingv1.LetWarnedGoOnResponse{}, nil
}

// EndWarned implements the FraudService.
func (s *Service) EndWarned(ctx context.Context, req *billingv1.EndWarnedRequest) (*billingv1.EndWarnedResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	var leaving []db.GatewayRefund
	out := &billingv1.EndWarnedResponse{}
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		leaving = nil
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		if warned, err := q.CustomerWarned(ctx, customer); err != nil {
			return err
		} else if !warned {
			return errNotWarned
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		if held, err := q.HeldAfterRestore(ctx, h.deal.Seller.ID); err != nil {
			return err
		} else if held {
			return errHeld
		}
		n, err := q.DecideFraudWarnings(ctx, db.DecideFraudWarningsParams{CustomerID: customer, State: warningGaveBack, By: by.User, Now: h.now})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotWarned
		}
		if err := s.endFraud(ctx, tx, q, h, &by); err != nil {
			return err
		}
		if leaving, err = s.allBack(ctx, tx, q, h, &by); err != nil {
			return err
		}
		letter, err := s.warnedPaper(ctx, q, customer)
		if err != nil {
			return err
		}
		if len(leaving) > 0 {
			sum := int64(0)
			for _, r := range leaving {
				sum += r.Amount
			}
			letter.Back = units(sum, leaving[0].Currency)
			out.GivesBack = letter.Back
		}
		if err := by.Record(ctx, q, audit.ActionFraudEnded, "customer", customer, h.now, map[string]string{"customer": org.Name, "gives_back": paper.Money("en", letter.Back)}); err != nil {
			return err
		}
		subject, text := letter.Ended()
		_, err = s.write(ctx, tx, q, customer, subject, text)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "end what a customer has whose bank warned", err)
	}
	for _, r := range leaving {
		// What fails now is tried again by itself, or the staff hear of it.
		if err := s.carryBack(ctx, r); err != nil {
			s.log.WarnContext(ctx, "give the money of a warned customer back", "customer", customer, "error", err)
			out.Later = true
		}
	}
	return out, nil
}

// endFraud ends all that a customer has, today. Nothing comes back for the time after it: allBack
// gives it all.
func (s *Service) endFraud(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, by *form.Caller) error {
	done := map[uuid.UUID]bool{}
	for _, r := range h.all {
		all := []db.LivingSubscriptionsRow{r}
		if r.Kind == "hosting" {
			all = append(h.with(r), r)
		}
		for _, one := range all {
			if done[one.Subscription.ID] {
				continue
			}
			done[one.Subscription.ID] = true
			details, err := s.cfg.Sales.End(ctx, tx, q, one.Subscription, h.org, sales.End{Now: h.now, How: sales.EndStolen, By: &by.User, Reason: s.letter(h, one, h.today).Reason()})
			if err != nil {
				return err
			}
			if _, err := audit.Append(ctx, q, h.now, audit.Event{Action: audit.ActionSubscriptionEnded, ActorUserID: &by.User, ActorIP: &by.IP, TargetType: "customer", TargetID: h.org.ID.String(), Details: details}); err != nil {
				return err
			}
			if one.Kind == kindDomain {
				// Nobody goes on with a name that somebody else's money paid.
				if err := q.DomainGoesBack(ctx, db.DomainGoesBackParams{SubscriptionID: one.Subscription.ID, At: h.now, Why: "stolen", Now: h.now}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// allBack takes all bills of a customer back, and has the money leave that they paid online, to
// where it came from. It returns what leaves.
func (s *Service) allBack(ctx context.Context, tx pgx.Tx, q *db.Queries, h having, by *form.Caller) ([]db.GatewayRefund, error) {
	bills, err := q.BillsToTakeBack(ctx, h.org.ID)
	if err != nil {
		return nil, err
	}
	var all []back
	for _, i := range bills {
		if i, err = q.LockInvoice(ctx, db.LockInvoiceParams{ID: i.ID, CustomerID: h.org.ID}); err != nil {
			return nil, err
		}
		rest, err := readLeft(ctx, q, i)
		if err != nil {
			return nil, err
		}
		total, from, err := rest.credit(nil)
		if errors.Is(err, errNothingLeft) {
			continue
		}
		if err != nil {
			return nil, err
		}
		all = append(all, back{invoice: i, total: total, from: from})
	}
	if _, err := s.giveBack(ctx, tx, q, h.org, all, paper.WarnedCredit, &by.User); err != nil {
		return nil, err
	}
	payments, err := q.PaymentsToGiveBack(ctx, db.PaymentsToGiveBackParams{SellerID: h.deal.Seller.ID, CustomerID: h.org.ID})
	if err != nil {
		return nil, err
	}
	var out []db.GatewayRefund
	for _, p := range payments {
		credit, err := creditOf(ctx, q, h.deal.Seller.ID, h.org.ID, p.Currency)
		if err != nil {
			return nil, err
		}
		sum := min(p.LeftOfIt, credit)
		if sum <= 0 {
			continue
		}
		a, err := q.GetAttempt(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		r, err := s.leaves(ctx, q, h.deal.Seller.ID, uuid.New(), a, amount(sum, p.Currency), nil, refundNew, &by.User, h.now)
		if err != nil {
			return nil, err
		}
		if err := by.Record(ctx, q, audit.ActionGivenBack, "customer", h.org.ID, h.now, map[string]string{"customer": h.org.Name, "amount": amount(sum, p.Currency).String(), "number": p.Number, "payment": *a.PaymentID}); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	// What came in another way, such as by transfer, the staff send back.
	return out, s.tellMoneyBack(ctx, tx, q, h)
}
