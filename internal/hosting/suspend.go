// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Suspending a project (ADR-0044): nothing of it runs and nobody signs in as it, and
// nothing of it is removed. What its people may do meanwhile, package access says.

var errOwed = connect.NewError(connect.CodeInvalidArgument, "whoever is suspended for the law or for the terms has to hear of it, with the reasons: that is the law in the EU")

func (h handler) SuspendAccount(ctx context.Context, req *hostingv1.SuspendAccountRequest) (*hostingv1.SuspendAccountResponse, error) {
	why, err := suspend.WhyFrom(req.GetReason(), req.GetGrounds())
	if err != nil {
		return nil, err
	}
	if req.GetSilent() && why.Owed() {
		return nil, errOwed
	}
	told, _, err := h.s.stopOrGoOn(ctx, req.GetId(), why, req.GetSilent())
	if err != nil {
		return nil, h.s.fail(ctx, "suspend account", err)
	}
	return &hostingv1.SuspendAccountResponse{Told: told}, nil
}

func (h handler) ResumeAccount(ctx context.Context, req *hostingv1.ResumeAccountRequest) (*hostingv1.ResumeAccountResponse, error) {
	told, unpaid, err := h.s.stopOrGoOn(ctx, req.GetId(), suspend.Why{}, req.GetSilent())
	if err != nil {
		return nil, h.s.fail(ctx, "resume account", err)
	}
	return &hostingv1.ResumeAccountResponse{Told: told, Unpaid: unpaid}, nil
}

var errStillUnpaid = connect.NewError(connect.CodeFailedPrecondition,
	"this project is suspended because a bill is not paid, and goes on by itself with the payment. To let it go on without that, give the customer more time under Bills → Not paid")

var errStillElsewhere = connect.NewError(connect.CodeFailedPrecondition,
	"the program in which this project was sold has suspended it: let it go on there. If that cannot be, take the project from the program first, under Programs")

var errStillReseller = connect.NewError(connect.CodeFailedPrecondition,
	"the reseller who looks after this customer has suspended the project: they let it go on. If that cannot be, take the customer from them first")

var errStillHost = connect.NewError(connect.CodeFailedPrecondition,
	"you have not suspended this project, but your host has: ask them to let it go on")

var errStillWarned = connect.NewError(connect.CodeFailedPrecondition,
	"this project is suspended because a bank warned that the card was stolen. Decide about that first, under Seller and taxes → Ways to pay")

// stopOrGoOn suspends a project for a reason that the staff give, or without one takes their
// reason and that of an ended product away. It reports whether its owners hear of it, and
// whether it stays suspended because a bill is not paid.
func (s *Service) stopOrGoOn(ctx context.Context, project string, why suspend.Why, silent bool) (told, unpaid bool, err error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return false, false, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(project)
	if err != nil {
		return false, false, errNoID
	}
	ip, now, stop := auth.PeerAddr(ctx), s.cfg.Now(), why.Text != ""
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		told, unpaid = false, false
		kind := suspend.Staff
		if plans.Held(ctx) {
			kind = suspend.Reseller
		}
		if stop {
			told, err = s.suspendFor(ctx, tx, q, id, kind, why, p.UserID, ip, silent, now)
			return err
		}
		told, unpaid, err = s.goOn(ctx, tx, q, id, kind, p.UserID, ip, silent, now)
		return err
	})
	if err != nil {
		return false, false, err
	}
	s.log.InfoContext(ctx, "a project was suspended, or goes on", "account", id, "suspended", stop)
	return told, unpaid, nil
}

// reasonsOf locks a project and returns why it is suspended.
func (s *Service) reasonsOf(ctx context.Context, q *db.Queries, id uuid.UUID) (a db.HostingAccount, reasons map[suspend.Kind]db.Suspension, err error) {
	a, err = q.LockHostingAccount(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return a, nil, errNotFound
	}
	if err != nil {
		return a, nil, err
	}
	rows, err := q.ListSuspensions(ctx, []uuid.UUID{id})
	reasons = map[suspend.Kind]db.Suspension{}
	for _, r := range rows {
		reasons[suspend.Kind(r.Suspension.Kind)] = r.Suspension
	}
	return a, reasons, err
}

// SuspendFor suspends a project for what the staff say, in a transaction. For one that is
// suspended already, it changes the reason. It reports whether the owners hear of it.
func (s *Service) SuspendFor(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, why suspend.Why, by uuid.UUID, ip netip.Addr, silent bool, now time.Time) (told bool, err error) {
	return s.suspendFor(ctx, tx, q, id, suspend.Staff, why, by, ip, silent, now)
}

// suspendFor is SuspendFor, also for a reseller, whose reason stands beside that of the staff.
func (s *Service) suspendFor(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, why suspend.Why, by uuid.UUID, ip netip.Addr, silent bool, now time.Time) (told bool, err error) {
	_, reasons, err := s.reasonsOf(ctx, q, id)
	if err != nil {
		return false, err
	}
	was, again := reasons[kind] // for another reason
	if again && was.Reason == why.Text && was.Ground == string(why.Ground) && was.Basis == why.Basis && was.Because == why.Because && was.Found == string(why.Found) && was.ForGood == why.ForGood {
		return false, nil // it is so already
	}
	a, err := s.change(ctx, tx, q, id, kind, why, &by, &ip, now)
	if err != nil {
		return false, err
	}
	if silent {
		return false, nil
	}
	return s.tellOwners(ctx, tx, q, a, func(l suspend.Letter) (string, string) {
		l.Why, l.Again = why, again
		return l.Suspended()
	})
}

func (s *Service) goOn(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, by uuid.UUID, ip netip.Addr, silent bool, now time.Time) (told, unpaid bool, err error) {
	a, reasons, err := s.reasonsOf(ctx, q, id)
	if err != nil || len(reasons) == 0 {
		return false, false, err // it runs already
	}
	resellers := reasons[suspend.Reseller].Reason != ""
	if kind == suspend.Reseller {
		if !resellers {
			return false, false, errStillHost
		}
		if a, err = s.change(ctx, tx, q, id, kind, suspend.Why{}, &by, &ip, now); err != nil || len(reasons) > 1 || silent {
			return false, false, err
		}
		told, err = s.tellOwners(ctx, tx, q, a, suspend.Letter.GoesOn)
		return told, false, err
	}
	if resellers && len(reasons) == 1 {
		return false, false, errStillReseller
	}
	if reasons[suspend.Fraud].Reason != "" && a.CustomerID != nil {
		if waits, err := q.WarningWaits(ctx, *a.CustomerID); err != nil {
			return false, false, err
		} else if waits {
			return false, false, errStillWarned
		}
	}
	unpaid = reasons[suspend.Unpaid].Reason != ""
	elsewhere := reasons[suspend.Elsewhere].Reason != ""
	switch {
	case unpaid && len(reasons) == 1:
		return false, false, errStillUnpaid
	case elsewhere && (len(reasons) == 1 || unpaid && len(reasons) == 2):
		return false, false, errStillElsewhere
	}
	for _, k := range []suspend.Kind{suspend.Staff, suspend.Above, suspend.Fraud, suspend.Ended} {
		if reasons[k].Reason == "" {
			continue
		}
		if a, err = s.change(ctx, tx, q, id, k, suspend.Why{}, &by, &ip, now); err != nil {
			return false, false, err
		}
	}
	if unpaid || elsewhere || resellers || silent {
		return false, unpaid, nil // nothing is new for them, or they are not to hear of it
	}
	told, err = s.tellOwners(ctx, tx, q, a, suspend.Letter.GoesOn)
	return told, false, err
}

// tellOwners writes a letter to a project's owners, if it has any.
func (s *Service) tellOwners(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, write func(suspend.Letter) (subject, text string)) (bool, error) {
	if a.CustomerID == nil || s.cfg.Tell == nil {
		return false, nil
	}
	l := suspend.Letter{Project: a.Name}
	if s.cfg.Host != nil {
		var err error
		if l.Host, err = s.cfg.Host(ctx, q, *a.CustomerID); err != nil {
			return false, err
		}
	}
	subject, text := write(l)
	return s.cfg.Tell(ctx, tx, q, *a.CustomerID, subject, text)
}

// change is suspend.SetFor, and lets the project's server know.
func (s *Service) change(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, why suspend.Why, by *uuid.UUID, ip *netip.Addr, now time.Time) (db.HostingAccount, error) {
	a, err := suspend.SetFor(ctx, q, id, kind, why, by, ip, now)
	if err != nil {
		return a, err
	}
	return a, s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
}

// Suspend gives a project a reason to be suspended, in a transaction that has its lock, or
// without a text takes the one of this kind away. It reports whether the project stands still,
// or goes on, since then. Nobody hears of it from here. By is nil for Innkeeper itself.
func (s *Service) Suspend(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error) {
	was, err := q.ListSuspensions(ctx, []uuid.UUID{id})
	if err != nil {
		return false, err
	}
	there := slices.ContainsFunc(was, func(r db.ListSuspensionsRow) bool { return r.Suspension.Kind == string(kind) })
	if (reason != "") == there {
		return false, nil
	}
	a, err := s.change(ctx, tx, q, id, kind, suspend.Why{Text: reason}, by, nil, now)
	if err != nil {
		return false, err
	}
	changed := (len(was) > 0) != (a.SuspendedAt != nil)
	if changed && a.SuspendedAt != nil && kind != suspend.Staff && s.cfg.BackUpStopped != nil {
		if err := s.cfg.BackUpStopped(ctx, q, id); err != nil {
			return false, fmt.Errorf("back up the project %s, which was suspended: %w", a.Name, err)
		}
	}
	return changed, nil
}

// suspensionsOf returns why each of the projects is suspended.
func suspensionsOf(ctx context.Context, q *db.Queries, rows []db.ListHostingAccountsRow) (map[uuid.UUID][]db.ListSuspensionsRow, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		if r.SuspendedAt != nil {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	all, err := q.ListSuspensions(ctx, ids)
	out := map[uuid.UUID][]db.ListSuspensionsRow{}
	for _, r := range all {
		out[r.Suspension.AccountID] = append(out[r.Suspension.AccountID], r)
	}
	return out, err
}

// suspensionOf is why a project is suspended, for people; nil if it is not.
func suspensionOf(rows []db.ListSuspensionsRow) *hostingv1.Suspension {
	if len(rows) == 0 {
		return nil
	}
	out := &hostingv1.Suspension{Reason: rows[0].Suspension.Reason, By: rows[0].ByName}
	first := rows[0].Suspension.At
	for _, r := range rows {
		if r.Suspension.At.Before(first) {
			first = r.Suspension.At
		}
		out.Reasons = append(out.Reasons, &hostingv1.SuspensionReason{
			Kind: suspensionKinds[suspend.Kind(r.Suspension.Kind)], At: timestamppb.New(r.Suspension.At), Reason: r.Suspension.Reason, By: r.ByName, Grounds: suspend.GroundsOf(r.Suspension),
		})
	}
	out.At = timestamppb.New(first)
	return out
}

var suspensionKinds = map[suspend.Kind]hostingv1.SuspensionKind{
	suspend.Staff: hostingv1.SuspensionKind_SUSPENSION_KIND_STAFF, suspend.Unpaid: hostingv1.SuspensionKind_SUSPENSION_KIND_UNPAID, suspend.Ended: hostingv1.SuspensionKind_SUSPENSION_KIND_ENDED,
	suspend.Fraud: hostingv1.SuspensionKind_SUSPENSION_KIND_FRAUD, suspend.Elsewhere: hostingv1.SuspensionKind_SUSPENSION_KIND_ELSEWHERE,
	suspend.Reseller: hostingv1.SuspensionKind_SUSPENSION_KIND_RESELLER, suspend.Above: hostingv1.SuspensionKind_SUSPENSION_KIND_ABOVE,
}
