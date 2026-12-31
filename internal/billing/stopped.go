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

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/billing/unpaid"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	resell "github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Projects for which nobody paid are suspended, and go on with the payment (ADR-0050,
// decisions 8 to 17).

// tx runs fn in a transaction, and then lets go on what was paid for in it. All changes of
// this package go through here: so nothing that pays a bill can forget the project.
func (s *Service) tx(ctx context.Context, fn func(tx pgx.Tx, q *db.Queries) error) error {
	freed := false
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := fn(tx, q); err != nil {
			return err
		}
		var err error
		freed, err = s.free(ctx, tx, q)
		return err
	})
	if err == nil && freed {
		s.Wake() // bills for these projects rested
	}
	return err
}

// free lets projects go on that were suspended for a bill, once none keeps them so: it is
// paid, the money is on its way, there is more time, or the customer is left out. It reports
// whether there were any.
func (s *Service) free(ctx context.Context, tx pgx.Tx, q *db.Queries) (bool, error) {
	if s.cfg.Suspend == nil {
		return false, nil
	}
	if some, err := q.AnyUnpaid(ctx); err != nil || !some {
		return false, err
	}
	now := s.now()
	all, err := q.ListSellers(ctx)
	if err != nil {
		return false, err
	}
	var bills []uuid.UUID
	for _, seller := range all {
		set, err := readSettings(ctx, q, seller, now)
		if err != nil {
			return false, err
		}
		paid, err := q.PaidBills(ctx, db.PaidBillsParams{SellerID: seller.ID, Today: dayOf(set, seller, now), MostBounced: mostBounced})
		if err != nil {
			return false, err
		}
		bills = append(bills, paid...)
	}
	projects, err := q.PaidProjects(ctx)
	if err != nil {
		return false, err
	}
	for _, p := range projects {
		if _, err := q.LockHostingAccount(ctx, p.ID); err != nil {
			return false, err
		}
		if _, err := s.cfg.Suspend(ctx, tx, q, p.ID, suspend.Unpaid, "", nil, now); err != nil {
			return false, fmt.Errorf("let the project %s go on: %w", p.Name, err)
		}
	}
	resellers, err := q.PaidResellers(ctx)
	if err != nil {
		return false, err
	}
	for _, id := range resellers {
		if err := s.cfg.Resellers.StopFor(ctx, tx, q, id, resell.StopUnpaid, "", now); err != nil {
			return false, fmt.Errorf("let a reseller go on: %w", err)
		}
	}
	for _, id := range bills {
		i, err := q.GetInvoice(ctx, id)
		if err != nil {
			return false, err
		}
		if err := s.send(ctx, tx, q, i, letterGoesOn, now); err != nil && !errors.Is(err, errNobody) && !errors.Is(err, errNoRelay) {
			return false, err
		}
	}
	return len(projects)+len(resellers) > 0, nil
}

// stopLate suspends what a bill is for, if it is time for that.
func (s *Service) stopLate(ctx context.Context, customer, invoice uuid.UUID) error {
	if s.cfg.Suspend == nil {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := lock(ctx, q, customer); err != nil {
			return err
		}
		now := s.now()
		l, seller, set, ok, err := s.oneLate(ctx, q, customer, invoice, now)
		if err != nil {
			return err
		}
		today := dayOf(set, seller, now)
		if !ok || set.lateFrom == nil || l.step != unpaid.Suspend || l.SuspendedOn != nil || l.wait != billingv1.LateWait_LATE_WAIT_UNSPECIFIED || l.on.After(today) {
			return errNotLate
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: invoice, CustomerID: customer})
		if err != nil {
			return err
		}
		return s.stop(ctx, tx, q, i, l.bought, today, now)
	})
}

// stop suspends what a bill is for, and writes to the customer about it. A reseller changes nothing as one
// any more, and what their customers have goes on.
func (s *Service) stop(ctx context.Context, tx pgx.Tx, q *db.Queries, i db.Invoice, what bought, today, now time.Time) error {
	number := ""
	if i.Number != nil {
		number = *i.Number
	}
	for _, p := range what.projects {
		a, err := q.LockHostingAccount(ctx, p.AccountID)
		if err != nil {
			return err
		}
		if a.RemovedAt != nil {
			continue
		}
		if _, err := s.cfg.Suspend(ctx, tx, q, a.ID, suspend.Unpaid, paper.UnpaidReason(i.Language, number), nil, now); err != nil {
			return fmt.Errorf("suspend the project %s: %w", p.Name, err)
		}
		if err := q.AddLateProject(ctx, db.AddLateProjectParams{InvoiceID: i.ID, AccountID: a.ID}); err != nil {
			return err
		}
	}
	if r := what.reseller; r != nil {
		if err := s.cfg.Resellers.StopFor(ctx, tx, q, r.ResellerID, resell.StopUnpaid, paper.UnpaidReseller(i.Language, number), now); err != nil {
			return fmt.Errorf("stop a reseller: %w", err)
		}
		if err := q.AddLateReseller(ctx, db.AddLateResellerParams{InvoiceID: i.ID, ResellerID: r.ResellerID}); err != nil {
			return err
		}
	}
	if err := q.SuspendedForBill(ctx, db.SuspendedForBillParams{InvoiceID: i.ID, Today: today}); err != nil {
		return err
	}
	if err := s.send(ctx, tx, q, i, letterSuspended, now); err != nil && !errors.Is(err, errNobody) && !errors.Is(err, errNoRelay) {
		return err
	}
	return q.ToldAbout(ctx, db.ToldAboutParams{InvoiceID: i.ID, Today: today})
}

// stopOrdered suspends the project of a new customer at once, if the bank did not pay the debit
// with which they ordered it (ADR-0051, decision 16). Nobody knows them, and a week of hosting
// is what they had for nothing.
func (s *Service) stopOrdered(ctx context.Context, tx pgx.Tx, q *db.Queries, invoice uuid.UUID, now time.Time) error {
	if s.cfg.Suspend == nil {
		return nil
	}
	if ordered, err := q.BillOfOrder(ctx, invoice); err != nil || !ordered {
		return err
	}
	i, err := q.GetInvoice(ctx, invoice)
	if err != nil {
		return err
	}
	seller, set, err := sellerWith(ctx, q, i.SellerID, now)
	if err != nil {
		return err
	}
	what, err := boughtWith(ctx, q, []uuid.UUID{invoice})
	if err != nil || !what[invoice].any() {
		return err
	}
	return s.stop(ctx, tx, q, i, what[invoice], dayOf(set, seller, now), now)
}

// tellBlocked writes to the staff that projects are not suspended, though it is time for it,
// because the books may not know who has paid.
func (s *Service) tellBlocked(ctx context.Context, seller db.Seller, set settings, blocked map[billingv1.LateWait]int, today time.Time) error {
	if len(blocked) == 0 || set.toldOldBooks != nil && set.toldOldBooks.AddDate(0, 0, tellAgain).After(today) {
		return nil
	}
	var b strings.Builder
	b.WriteString("Bills are late, and it is time to suspend the projects that they are for. Innkeeper does not do it yet, as somebody may have paid already:\n\n")
	for _, w := range []struct {
		wait billingv1.LateWait
		why  string
	}{
		{billingv1.LateWait_LATE_WAIT_OLD_BOOKS, "The books do not know what came to your bank in the last days. Load a file from the bank under Bills → Payments, or say under Bills → Not paid that all transfers are booked."},
		{billingv1.LateWait_LATE_WAIT_NO_ANSWER, "Stripe has not answered for a day. Look at the connection under Seller and taxes → Ways to pay."},
		{billingv1.LateWait_LATE_WAIT_TRANSFER, "A transfer of exactly that sum came, and nobody has said yet whose it is. Do so under Bills → Payments."},
	} {
		if n := blocked[w.wait]; n == 1 {
			b.WriteString("- One bill: " + w.why + "\n")
		} else if n > 1 {
			fmt.Fprintf(&b, "- %d bills: %s\n", n, w.why)
		}
	}
	b.WriteString("\nAfter that, it goes on by itself.\n\n" + s.cfg.PublicURL + "/console/sales/not-paid\n")
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := s.tell(ctx, tx, q, seller.ID, "Innkeeper: nobody is suspended, as the books may be old", b.String()); err != nil {
			return err
		}
		return q.ToldOldBooks(ctx, db.ToldOldBooksParams{SellerID: seller.ID, Today: today})
	})
}

// tellWeek writes to the staff once a week what will be suspended, ended and removed until
// Sunday, so that nobody hears of it first from the customer.
func (s *Service) tellWeek(ctx context.Context, seller db.Seller, set settings, all []late, today time.Time) error {
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	if set.toldWeek != nil && !set.toldWeek.Before(monday) {
		return nil
	}
	next := monday.AddDate(0, 0, 7)
	var stop, end, remove strings.Builder
	line := func(b *strings.Builder, day time.Time, what, whose, why string) {
		b.WriteString("- " + day.Format("Monday, 2 January") + ": " + what + " of " + whose + why + "\n")
	}
	for _, l := range all {
		what, why := l.text(), ", "+amount(l.Owed, l.Currency).String()+" for "+l.Number
		if day, ok := l.stops(today); ok && day.Before(next) {
			line(&stop, day, what, l.CustomerName, why)
		}
		if l.step == unpaid.End && !l.quiet() && l.on.Before(next) {
			line(&end, l.on, what, l.CustomerName, why)
		}
	}
	if set.removeFrom != nil {
		gone, err := s.endedProjects(ctx, s.store.Queries(), seller, set)
		if err != nil {
			return err
		}
		for _, e := range gone {
			if e.remove && e.wait == billingv1.EndedWait_ENDED_WAIT_UNSPECIFIED && e.on.Before(next) {
				line(&remove, e.goes(today), e.Name, e.CustomerName, "")
			}
		}
	}
	var b strings.Builder
	for _, part := range []struct {
		before string
		list   *strings.Builder
	}{
		{"This will be suspended this week, if their bills are not paid until then", &stop},
		{"The contracts for these end this week, as nobody has paid for a long time", &end},
		{"These will be removed this week, as their product has ended. A last backup is kept for 30 days", &remove},
	} {
		if part.list.Len() > 0 {
			b.WriteString(part.before + ":\n\n" + part.list.String() + "\n")
		}
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if b.Len() > 0 {
			text := b.String() + "Who needs more time, or should be left out, you say here:\n\n" + s.cfg.PublicURL + "/console/sales/not-paid\n" + s.cfg.PublicURL + "/console/sales/renewals\n"
			if err := s.tell(ctx, tx, q, seller.ID, "Innkeeper: what will be suspended, ended or removed this week", text); err != nil {
				return err
			}
		}
		return q.ToldWeek(ctx, db.ToldWeekParams{SellerID: seller.ID, Today: today})
	})
}

// stops is the day on which the projects of a bill are suspended, as far as the letters have
// said one. False for none.
func (l late) stops(today time.Time) (time.Time, bool) {
	switch {
	case l.quiet() || l.SuspendedOn != nil || l.EndedOn != nil:
		return time.Time{}, false
	case l.step == unpaid.Suspend:
		return l.on, true
	case l.bill.Said == nil:
		return time.Time{}, false
	}
	return l.rules.Says(l.bill, today)
}

// SayTransfersBooked implements the LateService.
func (s *Service) SayTransfersBooked(ctx context.Context, _ *billingv1.SayTransfersBookedRequest) (*billingv1.SayTransfersBookedResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, set, err := asked(ctx, q, now)
		if err != nil {
			return err
		}
		if n, err := q.CountOpenBankEntries(ctx, seller.ID); err != nil {
			return err
		} else if n > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "transfers wait under Payments of which nobody has said whose they are: do that first")
		}
		today := dayOf(set, seller, now)
		if err := q.TransfersKnown(ctx, db.TransfersKnownParams{SellerID: seller.ID, DueDays: usualDueDays, Until: today, Now: now}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionTransfersBooked, "seller", seller.ID, now, map[string]string{"until": today.Format(time.DateOnly)})
	})
	if err != nil {
		return nil, s.fail(ctx, "say that all transfers are booked", err)
	}
	s.Wake()
	return &billingv1.SayTransfersBookedResponse{}, nil
}
