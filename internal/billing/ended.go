// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/billing/unpaid"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What is not paid for ends after some time, and projects whose product has ended are removed
// (ADR-0050, decisions 18 to 20).

const (
	mostEnd    = 365
	leastEnd   = 14
	mostRemove = 365
	mostEnded  = 200
	// mostKeep is how many days ahead the staff can keep a project at most.
	mostKeep = 3 * 366
)

// sayEnd has the letter sent that says when the products on a bill end.
func (s *Service) sayEnd(ctx context.Context, customer, invoice uuid.UUID) error {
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
		if !ok || set.lateFrom == nil || l.step != unpaid.EndsLetter || l.quiet() || l.on.After(today) {
			return errNotLate
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: invoice, CustomerID: customer})
		if err != nil {
			return err
		}
		if err := s.send(ctx, tx, q, i, letterEnds, now); err != nil {
			return err
		}
		return q.ToldAbout(ctx, db.ToldAboutParams{InvoiceID: invoice, Today: today})
	})
}

// endLate ends the products on a bill that nobody paid, if it is time for that. What was
// billed for the time after comes back, and the rest stays owed.
func (s *Service) endLate(ctx context.Context, customer, invoice uuid.UUID) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		now := s.now()
		l, seller, set, ok, err := s.oneLate(ctx, q, customer, invoice, now)
		if err != nil {
			return err
		}
		today := dayOf(set, seller, now)
		if !ok || set.lateFrom == nil || l.step != unpaid.End || l.wait != billingv1.LateWait_LATE_WAIT_UNSPECIFIED || l.on.After(today) {
			return errNotLate
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		ids, err := q.ProductsOfBill(ctx, invoice)
		if err != nil {
			return err
		}
		var rows []db.LivingSubscriptionsRow
		for _, r := range h.all { // hosting first
			if slices.Contains(ids, r.Subscription.ID) {
				rows = append(rows, r)
			}
		}
		// Before anything ends: what is suspended for the bill is then suspended as it ended, and
		// goes on if only an extra did.
		if err := q.EndedForBill(ctx, db.EndedForBillParams{InvoiceID: invoice, Today: today}); err != nil {
			return err
		}
		if len(rows) > 0 {
			if err := s.endNow(ctx, tx, q, h, rows, &end{on: &today, unpaid: l.Number}); err != nil {
				return err
			}
		}
		owed, err := owedFor(ctx, q, invoice)
		if err != nil {
			return err
		}
		names := make([]string, len(rows))
		for i, r := range rows {
			names[i] = describe(r)
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionLateEnded, TargetType: "invoice", TargetID: invoice.String(),
			Details: map[string]string{"customer": org.Name, "number": l.Number, "ended": strings.Join(names, ", "), "still_owed": amount(owed, l.Currency).String()},
		}); err != nil {
			return err
		}
		text := "Nobody paid " + l.Number + " of " + org.Name + ", so this has ended: " + strings.Join(names, ", ") + ".\n\n"
		if owed > 0 {
			text += amount(owed, l.Currency).String() + " are still owed for the time until today. If you do not expect them any more, give the bill up on its page:\n\n"
		}
		return s.tell(ctx, tx, q, h.deal.Seller.ID, "Innkeeper: a contract of "+org.Name+" has ended, as nobody paid", text+s.cfg.PublicURL+"/console/bills/"+customer.String()+"/"+invoice.String()+"\n")
	})
}

// ended is a project whose product has ended, and what becomes of it.
type ended struct {
	db.EndedProjectsRow
	removal unpaid.Removal
	// remove says that it is removed on a day, and otherwise that its owners are written to
	// then. Neither if wait is set, or if nothing is removed.
	remove bool
	on     time.Time
	wait   billingv1.EndedWait
}

// endedProjects returns the projects whose product of a seller has ended.
func (s *Service) endedProjects(ctx context.Context, q *db.Queries, seller db.Seller, set settings) ([]ended, error) {
	rows, err := q.EndedProjects(ctx, seller.ID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	place := false
	if s.cfg.HasPlace != nil {
		if place, err = s.cfg.HasPlace(ctx, q); err != nil {
			return nil, err
		}
	}
	out := make([]ended, len(rows))
	for i, r := range rows {
		e := ended{EndedProjectsRow: r, removal: unpaid.Removal{Ended: period.DayIn(set.place, r.EndedAt), After: set.removeAfter, Keep: r.KeepUntil, Said: r.SaidOn}}
		if set.removeFrom != nil {
			e.removal.From = *set.removeFrom
			// Written before it was turned off for a while: they hear of the new day.
			if r.SaidOn != nil && r.SaidOn.Before(*set.removeFrom) {
				e.SaidOn, e.removal.Said = nil, nil
			}
		}
		e.remove, e.on = e.removal.Next()
		switch {
		case r.ByStaff:
			e.wait = billingv1.EndedWait_ENDED_WAIT_STAFF
		case r.RemovalProblem != "":
			e.wait = billingv1.EndedWait_ENDED_WAIT_BACKUP_FAILED
		case !place:
			e.wait = billingv1.EndedWait_ENDED_WAIT_NO_BACKUPS
		case r.CustomerID == nil || !r.HasOwner:
			e.wait = billingv1.EndedWait_ENDED_WAIT_NOBODY
		}
		out[i] = e
	}
	return out, nil
}

// removeEnded writes to the owners of projects whose product has ended that they are removed,
// and has that done a week later.
func (s *Service) removeEnded(ctx context.Context, seller db.Seller, set settings) error {
	q, now := s.store.Queries(), s.now()
	if set.removeFrom == nil {
		return nil
	}
	if hour := now.In(set.place).Hour(); hour < lettersFrom || hour >= stopsUntil {
		return nil
	}
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return err
	}
	today := dayOf(set, seller, now)
	all, err := s.endedProjects(ctx, q, seller, set)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range all {
		var err error
		switch {
		case e.wait == billingv1.EndedWait_ENDED_WAIT_BACKUP_FAILED && e.AskedOn != nil:
			err = s.notRemoved(ctx, seller.ID, e)
		case e.wait != billingv1.EndedWait_ENDED_WAIT_UNSPECIFIED || e.on.After(today):
			continue
		case e.remove:
			err = s.removeOne(ctx, e, today)
		default:
			err = s.sayRemoval(ctx, e, today)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("the project %s, whose product has ended: %w", e.Name, err))
		}
	}
	return errors.Join(errs...)
}

// still reports whether a project is as it was seen, with its lock.
func (s *Service) still(ctx context.Context, q *db.Queries, e ended) (bool, error) {
	a, err := q.LockHostingAccount(ctx, e.ID)
	if err != nil {
		return false, err
	}
	why, err := q.ListSuspensions(ctx, []uuid.UUID{e.ID})
	return a.RemovedAt == nil && a.LeavingSince == nil && len(why) > 0 && why[len(why)-1].Suspension.Kind == "ended" && why[0].Suspension.Kind != "staff", err
}

func (s *Service) sayRemoval(ctx context.Context, e ended, today time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if ok, err := s.still(ctx, q, e); err != nil || !ok {
			return err
		}
		deal, set, _, err := readDeal(ctx, q, *e.CustomerID, s.now())
		if err != nil {
			return err
		}
		link, err := s.takeAlong(ctx, q, e.ID)
		if err != nil {
			return err
		}
		subject, text := paper.Removal{
			Language: languageOf(deal, set), Project: e.Name, Ended: e.removal.Ended, On: e.removal.On(today), Link: link, Host: hostName(deal.Seller),
		}.Letter()
		if told, err := s.write(ctx, tx, q, *e.CustomerID, subject, text); err != nil || !told {
			return err
		}
		return q.SaidRemoval(ctx, db.SaidRemovalParams{AccountID: e.ID, Today: today})
	})
}

// takeAlong is where a project's people find what is in its backups. Empty without a place for
// them.
func (s *Service) takeAlong(ctx context.Context, q *db.Queries, project uuid.UUID) (string, error) {
	if s.cfg.HasPlace == nil {
		return "", nil
	}
	if ok, err := s.cfg.HasPlace(ctx, q); err != nil || !ok {
		return "", err
	}
	return s.cfg.PublicURL + "/panel/projects/" + project.String() + "/backups", nil
}

func (s *Service) removeOne(ctx context.Context, e ended, today time.Time) error {
	if s.cfg.Remove == nil {
		return nil
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if ok, err := s.still(ctx, q, e); err != nil || !ok {
			return err
		}
		if err := q.AskedRemoval(ctx, db.AskedRemovalParams{AccountID: e.ID, Today: &today}); err != nil {
			return err
		}
		return s.cfg.Remove(ctx, tx, q, e.ID, s.now())
	})
}

// notRemoved writes to the staff that the last backup of a project did not work, once.
func (s *Service) notRemoved(ctx context.Context, seller uuid.UUID, e ended) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.AskedRemoval(ctx, db.AskedRemovalParams{AccountID: e.ID}); err != nil {
			return err
		}
		return s.tell(ctx, tx, q, seller, "Innkeeper: the project "+e.Name+" was not removed", "The product of the project "+e.Name+" of "+e.CustomerName+" has ended, and it was to be removed. Its last backup did not work, so it stays:\n\n  "+e.RemovalProblem+
			"\n\nInnkeeper does not try again. Look at its backups, and remove it yourself:\n\n"+s.cfg.PublicURL+"/console/hosting\n")
	})
}

// ListEnded implements the EndingService.
func (s *Service) ListEnded(ctx context.Context, _ *billingv1.ListEndedRequest) (*billingv1.ListEndedResponse, error) {
	q, now := s.store.Queries(), s.now()
	seller, set, err := asked(ctx, q, now)
	if err != nil {
		return nil, s.fail(ctx, "list projects whose product has ended", err)
	}
	all, err := s.endedProjects(ctx, q, seller, set)
	if err != nil {
		return nil, s.fail(ctx, "list projects whose product has ended", err)
	}
	today := dayOf(set, seller, now)
	out := &billingv1.ListEndedResponse{Remove: set.removeFrom != nil, RemoveDays: uint32(set.removeAfter)} //nolint:gosec // up to 365
	for _, e := range all[:min(len(all), mostEnded)] {
		m := &billingv1.EndedProject{
			ProjectId: e.ID.String(), Name: e.Name, CustomerName: e.CustomerName, EndedOn: timestamppb.New(e.removal.Ended), SaidOn: dayMessage(e.SaidOn), KeepUntil: dayMessage(e.KeepUntil),
			Problem: e.RemovalProblem,
		}
		if e.CustomerID != nil {
			m.CustomerId = e.CustomerID.String()
		}
		if set.removeFrom != nil {
			m.Wait = e.wait
			if e.wait == billingv1.EndedWait_ENDED_WAIT_UNSPECIFIED {
				m.RemoveOn = timestamppb.New(e.goes(today))
			}
		}
		out.Projects = append(out.Projects, m)
	}
	return out, nil
}

// goes is the day on which it is removed, as far as one can say today.
func (e ended) goes(today time.Time) time.Time {
	switch {
	case e.remove && e.on.Before(today):
		return unpaid.Open(today)
	case e.remove:
		return e.on
	case e.on.Before(today):
		return e.removal.On(today)
	}
	return e.removal.On(e.on)
}

// SaveRemoval implements the EndingService.
func (s *Service) SaveRemoval(ctx context.Context, req *billingv1.SaveRemovalRequest) (*billingv1.SaveRemovalResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if n := req.GetRemoveDays(); n < unpaid.Notice || n > mostRemove {
		return nil, form.Invalid("projects are removed %d to %d days after their product has ended", unpaid.Notice, mostRemove)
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
		save := db.SaveRemovalParams{SellerID: seller.ID, DueDays: usualDueDays, RemoveAfter: int32(req.GetRemoveDays()), Now: now} //nolint:gosec // looked at above
		if req.GetRemove() {
			if ok, err := s.cfg.Emails(ctx, q); err != nil {
				return err
			} else if !ok {
				return errNoLetters
			}
			today := dayOf(set, seller, now)
			save.RemoveFrom = &today
		}
		if err := q.SaveRemoval(ctx, save); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionRemovalRules, "seller", seller.ID, now, map[string]string{"remove": strconv.FormatBool(req.GetRemove()), "days": strconv.Itoa(int(req.GetRemoveDays()))})
	})
	if err != nil {
		return nil, s.fail(ctx, "save when projects are removed", err)
	}
	s.Wake()
	return &billingv1.SaveRemovalResponse{}, nil
}

// KeepEnded implements the EndingService.
func (s *Service) KeepEnded(ctx context.Context, req *billingv1.KeepEndedRequest) (*billingv1.KeepEndedResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	none := connect.NewError(connect.CodeNotFound, "there is no such project, or its product has not ended")
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, none
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && (a.RemovedAt != nil || a.LeavingSince != nil || a.EndedWith == nil) {
			return none
		}
		if err != nil {
			return err
		}
		seller, set, err := asked(ctx, q, now)
		if a.CustomerID != nil {
			seller, set, err = sellerOf(ctx, q, *a.CustomerID, now)
		}
		if err != nil {
			return err
		}
		save, details := db.KeepEndedParams{AccountID: id, By: by.User}, map[string]string{"name": a.Name, "until": ""}
		if req.GetUntil() != nil {
			today, until := dayOf(set, seller, now), period.DayIn(time.UTC, req.GetUntil().AsTime())
			if until.Before(today) || until.After(today.AddDate(0, 0, mostKeep)) {
				return form.Invalid("choose a day from today on, within three years")
			}
			save.Until, details["until"] = &until, until.Format(time.DateOnly)
		}
		if err := q.KeepEnded(ctx, save); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionEndedKept, "hosting_account", id, now, details)
	})
	if err != nil {
		return nil, s.fail(ctx, "keep a project whose product has ended", err)
	}
	return &billingv1.KeepEndedResponse{}, nil
}
