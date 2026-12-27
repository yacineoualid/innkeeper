// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Suspending a project (ADR-0044): nothing of it runs and nobody signs in as it, and
// nothing of it is removed. What its people may do meanwhile, package access says.

const maxReason = 1000

// reasonFrom reads why a project is suspended, which its people read.
func reasonFrom(s string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	switch {
	case s == "":
		return "", connect.NewError(connect.CodeInvalidArgument, "say why the project is suspended: its people read it")
	case utf8.RuneCountInString(s) > maxReason:
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("the reason has more than %d characters", maxReason))
	case !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
		return "", connect.NewError(connect.CodeInvalidArgument, "the reason has characters that cannot be shown")
	}
	return s, nil
}

func (h handler) SuspendAccount(ctx context.Context, req *hostingv1.SuspendAccountRequest) (*hostingv1.SuspendAccountResponse, error) {
	reason, err := reasonFrom(req.GetReason())
	if err != nil {
		return nil, err
	}
	told, _, err := h.s.stopOrGoOn(ctx, req.GetId(), reason, req.GetSilent())
	if err != nil {
		return nil, h.s.fail(ctx, "suspend account", err)
	}
	return &hostingv1.SuspendAccountResponse{Told: told}, nil
}

func (h handler) ResumeAccount(ctx context.Context, req *hostingv1.ResumeAccountRequest) (*hostingv1.ResumeAccountResponse, error) {
	told, unpaid, err := h.s.stopOrGoOn(ctx, req.GetId(), "", req.GetSilent())
	if err != nil {
		return nil, h.s.fail(ctx, "resume account", err)
	}
	return &hostingv1.ResumeAccountResponse{Told: told, Unpaid: unpaid}, nil
}

var errStillUnpaid = connect.NewError(connect.CodeFailedPrecondition,
	"this project is suspended because a bill is not paid, and goes on by itself with the payment. To let it go on without that, give the customer more time under Sales, Not paid")

var errStillWarned = connect.NewError(connect.CodeFailedPrecondition,
	"this project is suspended because a bank warned that the card was stolen. Decide about that first, under Sales, Ways to pay")

// stopOrGoOn suspends a project for a reason that the staff give, or without one takes their
// reason and that of an ended product away. It reports whether its owners hear of it, and
// whether it stays suspended because a bill is not paid.
func (s *Service) stopOrGoOn(ctx context.Context, project, reason string, silent bool) (told, unpaid bool, err error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return false, false, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(project)
	if err != nil {
		return false, false, errNoID
	}
	ip, now, stop := auth.PeerAddr(ctx), s.cfg.Now(), reason != ""
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		told, unpaid = false, false
		a, err := q.LockHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
			return errNotFound
		}
		if err != nil {
			return err
		}
		was, err := q.ListSuspensions(ctx, []uuid.UUID{id})
		if err != nil {
			return err
		}
		reasons := map[suspend.Kind]string{}
		for _, r := range was {
			reasons[suspend.Kind(r.Suspension.Kind)] = r.Suspension.Reason
		}
		if stop && reasons[suspend.Staff] == reason || !stop && len(reasons) == 0 {
			return nil // it is so already
		}
		again := stop && reasons[suspend.Staff] != "" // for another reason
		if !stop {
			if reasons[suspend.Fraud] != "" && a.CustomerID != nil {
				if waits, err := q.WarningWaits(ctx, *a.CustomerID); err != nil {
					return err
				} else if waits {
					return errStillWarned
				}
			}
			unpaid = reasons[suspend.Unpaid] != ""
			if unpaid && len(reasons) == 1 {
				return errStillUnpaid
			}
			for _, k := range []suspend.Kind{suspend.Staff, suspend.Fraud, suspend.Ended} {
				if reasons[k] == "" {
					continue
				}
				if a, err = s.change(ctx, tx, q, id, k, "", &p.UserID, &ip, now); err != nil {
					return err
				}
			}
			if unpaid {
				return nil // nothing is new for them
			}
		} else if a, err = s.change(ctx, tx, q, id, suspend.Staff, reason, &p.UserID, &ip, now); err != nil {
			return err
		}
		if silent || a.CustomerID == nil || s.cfg.Tell == nil {
			return nil
		}
		subject, text := suspensionNotice(a, again)
		told, err = s.cfg.Tell(ctx, tx, q, *a.CustomerID, subject, text)
		return err
	})
	if err != nil {
		return false, false, err
	}
	s.log.InfoContext(ctx, "a project was suspended, or goes on", "account", id, "suspended", stop)
	return told, unpaid, nil
}

// change is suspend.Set, and lets the project's server know.
func (s *Service) change(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, ip *netip.Addr, now time.Time) (db.HostingAccount, error) {
	a, err := suspend.Set(ctx, q, id, kind, reason, by, ip, now)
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
	a, err := s.change(ctx, tx, q, id, kind, reason, by, nil, now)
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
		out.Reasons = append(out.Reasons, &hostingv1.SuspensionReason{Kind: suspensionKinds[suspend.Kind(r.Suspension.Kind)], At: timestamppb.New(r.Suspension.At), Reason: r.Suspension.Reason, By: r.ByName})
	}
	out.At = timestamppb.New(first)
	return out
}

var suspensionKinds = map[suspend.Kind]hostingv1.SuspensionKind{
	suspend.Staff: hostingv1.SuspensionKind_SUSPENSION_KIND_STAFF, suspend.Unpaid: hostingv1.SuspensionKind_SUSPENSION_KIND_UNPAID, suspend.Ended: hostingv1.SuspensionKind_SUSPENSION_KIND_ENDED,
	suspend.Fraud: hostingv1.SuspensionKind_SUSPENSION_KIND_FRAUD,
}

// suspensionNotice is what a project's owners are written.
func suspensionNotice(a db.HostingAccount, again bool) (subject, text string) {
	if a.SuspendedAt == nil {
		return "Your project " + a.Name + " goes on",
			"Your project " + a.Name + " is no longer suspended. Its sites and programs run again, as they did before, and you can sign in to it and to its mailboxes.\n"
	}
	subject = "Your project " + a.Name + " is suspended"
	if again {
		subject = "Your project " + a.Name + " is suspended: news"
	}
	return subject, "Your host has suspended your project " + a.Name + ". This is what they wrote:\n\n" + indent(a.SuspendedFor) +
		"\n\nUntil it goes on, its sites show that they are not available, nothing of it runs, and nobody can sign in to it or to its mailboxes. Nothing was removed, and mail that comes in is kept.\n\nAnswer your host about it: this address does not read emails.\n"
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }
