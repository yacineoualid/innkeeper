// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A reseller who does not pay loses at first only what they do as a reseller (ADR-0068, decision 14): they
// see all, and change nothing. The projects of their customers go on, as these have paid somebody. Whether
// they do not any more, somebody of the staff decides, for all of them with one click.

// Stop is a reason for which a reseller may change nothing.
type Stop string

// These are the reasons. Each is taken away by whoever gave it.
const (
	StopStaff  Stop = "staff"
	StopUnpaid Stop = "unpaid"
	StopEnded  Stop = "ended"
	// StopFraud is for a bank that says that the owner of the card did not pay.
	StopFraud Stop = "fraud"
)

var stopKinds = map[Stop]resellerv1.ResellerStopKind{
	StopStaff: resellerv1.ResellerStopKind_RESELLER_STOP_KIND_STAFF, StopUnpaid: resellerv1.ResellerStopKind_RESELLER_STOP_KIND_UNPAID,
	StopEnded: resellerv1.ResellerStopKind_RESELLER_STOP_KIND_ENDED, StopFraud: resellerv1.ResellerStopKind_RESELLER_STOP_KIND_FRAUD,
}

var (
	errNotStopped = connect.NewError(connect.CodeFailedPrecondition, "you have not stopped this reseller")
	errNoSuspend  = errors.New("nobody can suspend projects here")
)

// Because is why somebody is stopped, and who says so. By and IP are nil for Innkeeper itself.
type Because struct {
	Stop   Stop
	Reason string
	By     *uuid.UUID
	IP     *netip.Addr
}

// SetStopped has a reseller change nothing any more, or without a reason takes the one of this kind away,
// in a transaction. It reports whether they may change things again.
func (s *Service) SetStopped(ctx context.Context, q *db.Queries, reseller uuid.UUID, b Because, now time.Time) (free bool, err error) {
	r, err := q.LockResellerToEnd(ctx, reseller)
	if store.IsNotFound(err) {
		return false, errNoReseller
	}
	if err != nil {
		return false, err
	}
	action, details := audit.ActionResellerStopped, map[string]string{"name": r.Name, "kind": string(b.Stop)}
	if b.Reason != "" {
		details["reason"] = b.Reason
		err = q.StopReseller(ctx, db.StopResellerParams{ResellerID: reseller, Kind: string(b.Stop), Now: now, By: b.By, Reason: b.Reason})
	} else {
		var n int64
		if n, err = q.LetResellerGoOn(ctx, db.LetResellerGoOnParams{ResellerID: reseller, Kind: string(b.Stop)}); err == nil && n == 0 {
			return false, nil
		}
		action = audit.ActionResellerGoesOn
	}
	if err != nil {
		return false, err
	}
	still, err := q.ResellerIsStopped(ctx, reseller)
	if err != nil {
		return false, err
	}
	if b.Reason == "" && still {
		details["stays_stopped"] = "yes"
	}
	_, err = audit.Append(ctx, q, now, audit.Event{Action: action, ActorUserID: b.By, ActorIP: b.IP, TargetType: "customer", TargetID: reseller.String(), Details: details})
	return !still, err
}

func (s *Service) stopsOf(ctx context.Context, q *db.Queries, reseller uuid.UUID) ([]*resellerv1.ResellerStop, error) {
	rows, err := q.ListResellerStops(ctx, reseller)
	out := make([]*resellerv1.ResellerStop, len(rows))
	for i, r := range rows {
		out[i] = &resellerv1.ResellerStop{Kind: stopKinds[Stop(r.Kind)], At: timestamppb.New(r.At), Reason: r.Reason, By: r.ByName}
	}
	return out, err
}

// setStopped is SetStopped for the staff's own reason.
func (s *Service) setStopped(ctx context.Context, id, reason string) (*resellerv1.Reseller, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	reseller, err := uuid.Parse(id)
	if err != nil {
		return nil, errNoReseller
	}
	var out *resellerv1.Reseller
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		stops, err := q.ListResellerStops(ctx, reseller)
		if err != nil {
			return err
		}
		if reason == "" && (len(stops) == 0 || Stop(stops[0].Kind) != StopStaff) {
			if _, err := q.GetReseller(ctx, reseller); store.IsNotFound(err) {
				return errNoReseller
			}
			return errNotStopped
		}
		if _, err := s.SetStopped(ctx, q, reseller, Because{Stop: StopStaff, Reason: reason, By: &by.UserID, IP: &by.ip}, s.cfg.Now()); err != nil {
			return err
		}
		out, err = s.read(ctx, q, reseller)
		return err
	})
	return out, err
}

// StopReseller implements the ResellerService.
func (s *Service) StopReseller(ctx context.Context, req *resellerv1.StopResellerRequest) (*resellerv1.StopResellerResponse, error) {
	reason, err := suspend.ReasonFrom(req.GetReason())
	if err != nil {
		return nil, err
	}
	r, err := s.setStopped(ctx, req.GetId(), reason)
	if err != nil {
		return nil, s.fail(ctx, "stop a reseller", err)
	}
	return &resellerv1.StopResellerResponse{Reseller: r}, nil
}

// LetResellerGoOn implements the ResellerService.
func (s *Service) LetResellerGoOn(ctx context.Context, req *resellerv1.LetResellerGoOnRequest) (*resellerv1.LetResellerGoOnResponse, error) {
	r, err := s.setStopped(ctx, req.GetId(), "")
	if err != nil {
		return nil, s.fail(ctx, "let a reseller go on", err)
	}
	return &resellerv1.LetResellerGoOnResponse{Reseller: r}, nil
}

// SetBelow suspends the projects of a reseller's customers, or without a reason lets those go on that stand
// still because of the reseller. Each has a transaction of its own: there can be many, and none holds up
// the others. It returns how many there were.
func (s *Service) SetBelow(ctx context.Context, reseller uuid.UUID, reason string, by *uuid.UUID) (int, error) {
	if s.cfg.Suspend == nil {
		return 0, errNoSuspend
	}
	ids, err := s.store.Queries().ProjectsBelow(ctx, db.ProjectsBelowParams{ResellerID: reseller, Stopped: reason == ""})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		changed := false
		if err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			changed = false
			a, err := q.LockHostingAccount(ctx, id)
			if err != nil || a.RemovedAt != nil {
				return err
			}
			if reason != "" {
				// It may have got another customer since the list was read.
				if of, err := plans.Reseller(ctx, q, a.CustomerID); err != nil || of == nil || *of != reseller {
					return err
				}
			}
			changed = true
			_, err = s.cfg.Suspend(ctx, tx, q, id, suspend.Above, reason, by, s.cfg.Now())
			return err
		}); err != nil {
			return n, err
		}
		if changed {
			n++
		}
	}
	return n, nil
}

func (s *Service) below(ctx context.Context, id, reason string) (*resellerv1.Reseller, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	reseller, err := uuid.Parse(id)
	if err != nil {
		return nil, errNoReseller
	}
	r, err := s.store.Queries().GetReseller(ctx, reseller)
	if store.IsNotFound(err) {
		return nil, errNoReseller
	}
	if err != nil {
		return nil, err
	}
	n, err := s.SetBelow(ctx, reseller, reason, &by.UserID)
	action, details := audit.ActionResellerProjectsStopped, map[string]string{"name": r.Name, "projects": strconv.Itoa(n)}
	if reason == "" {
		action = audit.ActionResellerProjectsGoOn
	} else {
		details["reason"] = reason
	}
	if n > 0 { // also of those before one that failed
		err = errors.Join(err, s.store.Tx(ctx, func(q *db.Queries) error { return s.record(ctx, q, by, action, "customer", reseller, details) }))
	}
	if err != nil {
		return nil, err
	}
	var out *resellerv1.Reseller
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		out, err = s.read(ctx, q, reseller)
		return err
	})
	return out, err
}

// SuspendTheirProjects implements the ResellerService.
func (s *Service) SuspendTheirProjects(ctx context.Context, req *resellerv1.SuspendTheirProjectsRequest) (*resellerv1.SuspendTheirProjectsResponse, error) {
	reason, err := suspend.ReasonFrom(req.GetReason())
	if err != nil {
		return nil, err
	}
	r, err := s.below(ctx, req.GetId(), reason)
	if err != nil {
		return nil, s.fail(ctx, "suspend the projects of a reseller's customers", err)
	}
	return &resellerv1.SuspendTheirProjectsResponse{Reseller: r}, nil
}

// LetTheirProjectsGoOn implements the ResellerService.
func (s *Service) LetTheirProjectsGoOn(ctx context.Context, req *resellerv1.LetTheirProjectsGoOnRequest) (*resellerv1.LetTheirProjectsGoOnResponse, error) {
	r, err := s.below(ctx, req.GetId(), "")
	if err != nil {
		return nil, s.fail(ctx, "let the projects of a reseller's customers go on", err)
	}
	return &resellerv1.LetTheirProjectsGoOnResponse{Reseller: r}, nil
}
