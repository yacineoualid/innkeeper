// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// readEvery is how often the service's statement is read. The service rations questions.
	readEvery = time.Hour
	// patience is how long an entry waits for what it is about. After that, it is of something
	// that Innkeeper does not know.
	patience = 24 * time.Hour
	// partsFor is how long Innkeeper asks what a payout is made of. It is not known for those
	// that the host makes by hand.
	partsFor = 40 * 24 * time.Hour
)

// balances are what the service has and what the books say, by currency, at one moment.
type balances map[string]struct {
	Has   int64 `json:"has"`
	Books int64 `json:"books"`
}

var (
	// errWaits is about an entry that is about something of which nobody heard yet.
	errWaits = errors.New("it waits for what it is about")
	// errMoves is about one that can still come to nothing, such as a debit, however long it takes.
	errMoves = fmt.Errorf("%w, which is on its way", errWaits)
	// errElsewhere is about one that has nothing to do with Innkeeper's bills.
	errElsewhere = errors.New("it has nothing to do with our bills")
)

// readStatement brings all that moved on the host's account at the service into the books:
// fees, other currencies and payouts. The payments themselves are there already.
func (s *Service) readStatement(ctx context.Context, service pay.Service, p db.PaymentService, atOnce bool) error {
	if !p.Real || !atOnce && p.BalanceAt != nil && s.now().Sub(*p.BalanceAt) < readEvery {
		return nil
	}
	q := s.store.Queries()
	entries, next, err := service.Statement(ctx, p.StatementAfter, p.ConnectedAt)
	if errors.Is(err, pay.ErrGone) {
		// It does not know the last one any more: read all since the beginning. What is here
		// already is not written down twice.
		entries, next, err = service.Statement(ctx, "", p.ConnectedAt)
	}
	if err != nil {
		return s.asked(ctx, p, err)
	}
	has, err := service.Balance(ctx)
	if err != nil {
		return s.asked(ctx, p, err)
	}
	if more, _, err := service.Statement(ctx, cmp.Or(next, p.StatementAfter), p.ConnectedAt); err != nil || len(more) > 0 {
		return s.asked(ctx, p, err) // something moved just now: the next look has both
	}
	now := s.now()
	if err := s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		for _, e := range entries {
			if _, err := q.InsertGatewayEntry(ctx, db.InsertGatewayEntryParams{
				ServiceID: p.ID, EntryID: e.ID, Kind: string(e.Kind), Currency: e.Amount.Currency(), Amount: e.Amount.Units(), Fee: e.Fee.Units(), Source: e.Source, HappenedAt: e.At,
			}); err != nil {
				return err
			}
		}
		if !p.StatementBegun {
			if err := opening(ctx, q, p, entries, has, now); err != nil {
				return err
			}
		}
		return q.SetStatement(ctx, db.SetStatementParams{ID: p.ID, StatementAfter: cmp.Or(next, p.StatementAfter)})
	}); err != nil {
		return err
	}
	var failed []error
	waiting, err := q.WaitingEntries(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, e := range waiting {
		if err := s.settleEntry(ctx, service, p, e); err != nil && !errors.Is(err, errWaits) {
			failed = append(failed, fmt.Errorf("book the entry %s: %w", e.EntryID, err))
		}
	}
	if err := s.readParts(ctx, service, p); err != nil {
		failed = append(failed, err)
	}
	if err := s.compare(ctx, q, p, has, now); err != nil {
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// opening writes down what the service had of the host's before it was connected.
func opening(ctx context.Context, q *db.Queries, p db.PaymentService, since []pay.Entry, has []money.Amount, now time.Time) error {
	before := map[string]int64{}
	for _, h := range has {
		before[h.Currency()] += h.Units()
	}
	for _, e := range since {
		before[e.Amount.Currency()] -= e.Amount.Units() - e.Fee.Units()
	}
	var entries []ledger.Entry
	for _, c := range slices.Sorted(maps.Keys(before)) {
		entries = append(entries, nonzero(ledger.Gateway, amount(before[c], c))...)
		entries = append(entries, nonzero(ledger.Elsewhere, amount(-before[c], c))...)
	}
	if len(entries) == 0 {
		return nil
	}
	err := ledger.Post(ctx, q, ledger.Movement{Key: "opening:" + p.ID.String(), Kind: ledger.Settled, Seller: p.SellerID, At: p.ConnectedAt, Note: "What Stripe had before it was connected", Entries: entries}, now)
	if errors.Is(err, ledger.ErrDone) {
		return nil
	}
	return err
}

// compare keeps what the service has next to what the books say.
func (s *Service) compare(ctx context.Context, q *db.Queries, p db.PaymentService, has []money.Amount, now time.Time) error {
	rows, err := q.GatewayInBooks(ctx, p.SellerID)
	if err != nil {
		return err
	}
	all := balances{}
	for _, h := range has {
		b := all[h.Currency()]
		b.Has = h.Units()
		all[h.Currency()] = b
	}
	for _, r := range rows {
		b := all[r.Currency]
		b.Books = r.Amount
		all[r.Currency] = b
	}
	text, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return q.SetGatewayBalance(ctx, db.SetGatewayBalanceParams{ID: p.ID, Balance: text, Now: now})
}

// settleEntry brings an entry of the statement into the books. errWaits if nobody knows yet what
// it is about.
func (s *Service) settleEntry(ctx context.Context, service pay.Service, p db.PaymentService, seen db.GatewayEntry) error {
	now := s.now()
	kind := pay.EntryKind(seen.Kind)
	var out pay.Payout
	foreign := false
	switch kind {
	case pay.EntryPayout, pay.EntryPayoutFailed:
		var err error
		if out, err = service.LookPayout(ctx, seen.Source); err != nil {
			return s.asked(ctx, p, err)
		}
	case pay.EntryRefund, pay.EntryRefundFailed, pay.EntryDispute, pay.EntryDisputeWon:
		// Nobody may have heard of it: the service forgets its news after some weeks.
		if _, err := s.sourceOf(ctx, s.store.Queries(), p, kind, seen.Source); !errors.Is(err, errWaits) {
			break
		}
		look := s.lookAtRefund
		if kind == pay.EntryDispute || kind == pay.EntryDisputeWon {
			look = s.lookAtDispute
		}
		err := look(ctx, service, p, seen.Source)
		if foreign = errors.Is(err, errElsewhere); err != nil && !foreign {
			return s.asked(ctx, p, err)
		}
	}
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		e, err := q.LockGatewayEntry(ctx, db.LockGatewayEntryParams{ServiceID: p.ID, EntryID: seen.EntryID})
		if err != nil || e.BookedAt != nil {
			return err
		}
		came := amount(e.Amount, e.Currency)
		m := ledger.Movement{Key: "entry:" + p.ID.String() + ":" + e.EntryID, Kind: ledger.Settled, Seller: p.SellerID, At: e.HappenedAt, Note: cut(string(kind)+" "+e.Source, maxPaymentNote)}
		// The fee is kept from whatever it is.
		m.Entries = append(nonzero(ledger.Fees, amount(e.Fee, e.Currency)), nonzero(ledger.Gateway, amount(-e.Fee, e.Currency))...)
		elsewhere := false
		switch kind {
		case pay.EntryFee:
			m.Entries = append(m.Entries, moves(ledger.Fees, came)...)
		case pay.EntryPayout, pay.EntryPayoutFailed:
			m.At = out.Arrives
			if kind == pay.EntryPayoutFailed {
				m.At = e.HappenedAt
			}
			m.Entries = append(m.Entries, moves(ledger.Bank, came)...)
			if out.Amount.IsZero() {
				return fmt.Errorf("the payout %s is over nothing", e.Source)
			}
			if err := q.InsertPayout(ctx, db.InsertPayoutParams{
				ServiceID: p.ID, PayoutID: out.ID, Currency: out.Amount.Currency(), Amount: out.Amount.Units(), ArrivesOn: day(out.Arrives), Failed: out.Failed || kind == pay.EntryPayoutFailed, Now: now,
			}); err != nil {
				return err
			}
		default:
			ours, err := s.sourceOf(ctx, q, p, kind, e.Source)
			if errors.Is(err, errWaits) && !foreign && (errors.Is(err, errMoves) || now.Sub(e.HappenedAt) < patience) {
				return err
			}
			if err != nil && !errors.Is(err, errWaits) && !errors.Is(err, errElsewhere) {
				return err
			}
			if err != nil {
				elsewhere = true
				m.Entries = append(m.Entries, moves(ledger.Elsewhere, came)...)
				break
			}
			m.Entries = append(m.Entries, exchanged(came, ours)...)
		}
		done := db.BookedGatewayEntryParams{ServiceID: p.ID, EntryID: e.EntryID, Now: now, Elsewhere: elsewhere}
		if len(m.Entries) > 0 {
			if err := ledger.Post(ctx, q, m, now); err != nil && !errors.Is(err, ledger.ErrDone) {
				return err
			}
			id, err := q.MovementOfKey(ctx, db.MovementOfKeyParams{SellerID: m.Seller, Key: m.Key})
			if err != nil {
				return err
			}
			done.MovementID = &id
		}
		return q.BookedGatewayEntry(ctx, done)
	})
}

// moves is money that comes to the service from an account, or goes there, below zero.
func moves(from ledger.Account, a money.Amount) []ledger.Entry {
	if a.IsZero() {
		return nil
	}
	return []ledger.Entry{ledger.Debit(ledger.Gateway, a), {Account: from, Amount: neg(a)}}
}

// exchanged is what is between what the service has of something, in the currency of the
// account, and what the books have, in that in which the customer paid.
func exchanged(came, ours money.Amount) []ledger.Entry {
	if ours == came {
		return nil
	}
	return append(moves(ledger.Exchange, came), moves(ledger.Exchange, neg(ours))...)
}

// sourceOf returns what the books have for what an entry is about, in the customer's currency.
func (s *Service) sourceOf(ctx context.Context, q *db.Queries, p db.PaymentService, kind pay.EntryKind, source string) (money.Amount, error) {
	var none money.Amount
	switch kind {
	case pay.EntryPayment, pay.EntryPaymentFailed:
		a, err := q.AttemptOfCharge(ctx, db.AttemptOfChargeParams{ServiceID: p.ID, ChargeID: source})
		switch {
		case store.IsNotFound(err):
			// Or somebody said whose it is, as its bill is gone.
			l, err := q.LostPaymentOfCharge(ctx, db.LostPaymentOfChargeParams{ServiceID: p.ID, ChargeID: source})
			if err == nil && l.MovementID != nil {
				return amount(l.Amount, l.Currency), nil
			}
			if err != nil && !store.IsNotFound(err) {
				return none, err
			}
			return none, orderMoney(ctx, q, p, source)
		case err != nil:
			return none, err
		case a.State == string(pay.Moving):
			return none, errMoves // it can still fail
		case a.MovementID == nil || kind == pay.EntryPaymentFailed:
			return none, errElsewhere // it failed, or was odd: the books have nothing of it
		}
		return amount(a.Amount, a.Currency), nil
	case pay.EntryRefund, pay.EntryRefundFailed:
		r, err := q.RefundOfService(ctx, db.RefundOfServiceParams{ServiceID: p.ID, RefundID: source})
		if store.IsNotFound(err) || err == nil && kind == pay.EntryRefundFailed && r.State != refundFailed {
			return none, errWaits
		}
		if err != nil {
			return none, err
		}
		if kind == pay.EntryRefund {
			return amount(-r.Amount, r.Currency), nil
		}
		return amount(r.Amount, r.Currency), nil
	case pay.EntryDispute, pay.EntryDisputeWon:
		d, err := q.GetDispute(ctx, db.GetDisputeParams{ServiceID: p.ID, DisputeID: source})
		if store.IsNotFound(err) || err == nil && (kind == pay.EntryDispute && d.TakenID == nil || kind == pay.EntryDisputeWon && d.ReturnedID == nil) {
			return none, errWaits
		}
		if err != nil {
			return none, err
		}
		if kind == pay.EntryDispute {
			return amount(-d.Amount, d.Currency), nil
		}
		return amount(d.Amount, d.Currency), nil
	}
	return none, errElsewhere
}

// orderMoney says what to do with the money of an order that is no bill yet. As long as somebody
// may still accept it, it waits, however long that takes.
func orderMoney(ctx context.Context, q *db.Queries, p db.PaymentService, charge string) error {
	o, err := q.OrderOfCharge(ctx, db.OrderOfChargeParams{ServiceID: &p.ID, ChargeID: charge})
	switch {
	case store.IsNotFound(err):
		return errWaits
	case err != nil:
		return err
	case o.State == "open" || o.State == "moving" || o.State == "review":
		return errMoves
	case o.State == "accepted":
		return errWaits
	}
	return errElsewhere // it goes back, or the staff see to it at the service
}

// readParts finds out what the payouts are made of, and whether that is the sum of each.
func (s *Service) readParts(ctx context.Context, service pay.Service, p db.PaymentService) error {
	q := s.store.Queries()
	todo, err := q.PayoutsToRead(ctx, db.PayoutsToReadParams{ServiceID: p.ID, Since: s.now().Add(-partsFor)})
	if err != nil {
		return err
	}
	for _, o := range todo {
		parts, err := service.PartsOf(ctx, o.PayoutID)
		if errors.Is(err, pay.ErrLater) {
			continue
		}
		if err != nil {
			return s.asked(ctx, p, err)
		}
		var ids []string
		sum := int64(0)
		for _, e := range parts {
			ids = append(ids, e.ID)
			if e.Amount.Currency() == o.Currency {
				sum += e.Amount.Units() - e.Fee.Units()
			}
		}
		if err := s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
			if err := q.SetEntriesPayout(ctx, db.SetEntriesPayoutParams{ServiceID: p.ID, PayoutID: o.PayoutID, EntryIds: ids}); err != nil {
				return err
			}
			return q.ReadPayoutParts(ctx, db.ReadPayoutPartsParams{ServiceID: p.ID, PayoutID: o.PayoutID, Fits: sum == o.Amount})
		}); err != nil {
			return err
		}
	}
	return nil
}

var disputeStates = map[string]billingv1.DisputeState{
	string(pay.DisputeAsked): billingv1.DisputeState_DISPUTE_STATE_ASKED, string(pay.DisputeOpen): billingv1.DisputeState_DISPUTE_STATE_OPEN,
	string(pay.DisputeWaiting): billingv1.DisputeState_DISPUTE_STATE_WAITING, string(pay.DisputeWon): billingv1.DisputeState_DISPUTE_STATE_WON, string(pay.DisputeLost): billingv1.DisputeState_DISPUTE_STATE_LOST,
}

// ReadGatewayMoney implements the GatewayService.
func (s *Service) ReadGatewayMoney(ctx context.Context, _ *billingv1.ReadGatewayMoneyRequest) (*billingv1.ReadGatewayMoneyResponse, error) {
	q, out := s.store.Queries(), &billingv1.ReadGatewayMoneyResponse{}
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	if r, err := gateway(ctx, q, seller); err == nil {
		p := r.PaymentService
		if p.BalanceAt != nil {
			out.AskedAt = timestamppb.New(*p.BalanceAt)
		}
		all := balances{}
		if err := json.Unmarshal(p.Balance, &all); err != nil {
			return nil, s.fail(ctx, "read what the payment service has", err)
		}
		for _, c := range slices.Sorted(maps.Keys(all)) {
			out.Balances = append(out.Balances, &billingv1.GatewayBalance{Has: units(all[c].Has, c), Books: units(all[c].Books, c)})
		}
		n, err := q.CountWaitingEntries(ctx, p.ID)
		if err != nil {
			return nil, s.fail(ctx, "count what waits", err)
		}
		out.Waiting = uint32(n) //nolint:gosec // a count
	} else if !errors.Is(err, errNoGateway) {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	payouts, err := q.ListPayouts(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list the payouts", err)
	}
	for _, r := range payouts {
		p := r.GatewayPayout
		out.Payouts = append(out.Payouts, &billingv1.GatewayPayout{
			PayoutId: p.PayoutID, Amount: units(p.Amount, p.Currency), ArrivesOn: timestamppb.New(p.ArrivesOn), Failed: p.Failed, PartsKnown: p.PartsRead, Fits: p.Fits, InBank: r.InBank,
			Payments: units(r.Payments, p.Currency), Refunds: units(r.Refunds, p.Currency), Disputes: units(r.Disputes, p.Currency), Fees: units(r.Fees, p.Currency), Elsewhere: units(r.Elsewhere, p.Currency),
		})
	}
	disputes, err := q.ListDisputes(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list what people took back", err)
	}
	for _, r := range disputes {
		d := r.GatewayDispute
		m := &billingv1.GatewayDispute{
			DisputeId: d.DisputeID, PaymentId: r.PaymentID, CustomerName: r.CustomerName, InvoiceId: r.InvoiceID.String(), InvoiceNumber: r.Number, Amount: units(d.Amount, d.Currency), Reason: d.Reason,
			State: disputeStates[d.State], OpenedAt: timestamppb.New(d.OpenedAt),
		}
		if r.CustomerID != nil {
			m.CustomerId = r.CustomerID.String()
		}
		if d.AnswerBy != nil {
			m.AnswerBy = timestamppb.New(*d.AnswerBy)
		}
		out.Disputes = append(out.Disputes, m)
	}
	return out, nil
}

// payoutFor returns the payout that an entry of the bank's file probably is, and whether that
// is sure: it is the same sum, came around the day on which it should, and names the service.
func payoutFor(all []db.GatewayPayout, e db.BankEntry) (p *db.GatewayPayout, sure bool) {
	const days = 10
	for _, o := range all {
		if o.Amount != e.Amount || o.Currency != e.Currency || e.BookedOn.Before(o.ArrivesOn.AddDate(0, 0, -3)) || e.BookedOn.After(o.ArrivesOn.AddDate(0, 0, days)) {
			continue
		}
		if p == nil {
			p = &o
			continue
		}
		return p, false // two could be it
	}
	return p, p != nil && strings.Contains(strings.ToLower(e.Payer+" "+e.Text+" "+e.Reference), serviceStripe)
}
