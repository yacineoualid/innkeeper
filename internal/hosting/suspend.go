// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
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
	told, err := h.s.stopOrGoOn(ctx, req.GetId(), reason, req.GetSilent())
	if err != nil {
		return nil, h.s.fail(ctx, "suspend account", err)
	}
	return &hostingv1.SuspendAccountResponse{Told: told}, nil
}

func (h handler) ResumeAccount(ctx context.Context, req *hostingv1.ResumeAccountRequest) (*hostingv1.ResumeAccountResponse, error) {
	told, err := h.s.stopOrGoOn(ctx, req.GetId(), "", req.GetSilent())
	if err != nil {
		return nil, h.s.fail(ctx, "resume account", err)
	}
	return &hostingv1.ResumeAccountResponse{Told: told}, nil
}

// stopOrGoOn suspends a project for a reason, or without one lets it go on. It
// reports whether its owners hear of it.
func (s *Service) stopOrGoOn(ctx context.Context, project, reason string, silent bool) (told bool, err error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return false, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(project)
	if err != nil {
		return false, errNoID
	}
	ip, now, stop := auth.PeerAddr(ctx), s.cfg.Now(), reason != ""
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		told = false
		a, err := q.LockHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if stop == (a.SuspendedAt != nil) && reason == a.SuspendedFor {
			return nil // it is so already
		}
		again := stop && a.SuspendedAt != nil // for another reason
		if a, err = s.change(ctx, tx, q, id, reason, &p.UserID, &ip, now); err != nil {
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
		return false, err
	}
	s.log.InfoContext(ctx, "a project was suspended, or goes on", "account", id, "suspended", stop)
	return told, nil
}

// change suspends a project for a reason, or without one lets it go on. The caller holds
// its lock.
func (s *Service) change(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, reason string, by *uuid.UUID, ip *netip.Addr, now time.Time) (a db.HostingAccount, err error) {
	action := audit.ActionAccountResumed
	details := map[string]string{}
	if reason != "" {
		action, details["reason"] = audit.ActionAccountSuspended, reason
		a, err = q.SuspendHostingAccount(ctx, db.SuspendHostingAccountParams{ID: id, Now: now, By: by, Reason: reason})
	} else {
		a, err = q.ResumeHostingAccount(ctx, db.ResumeHostingAccountParams{ID: id, Now: now})
	}
	if err != nil {
		return a, err
	}
	details["name"] = a.Name
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: action, ActorUserID: by, ActorIP: ip, TargetType: "hosting_account", TargetID: id.String(), Details: details,
	}); err != nil {
		return a, err
	}
	return a, s.events.Publish(ctx, tx, jobs.Event{Type: EventAccountChanged, Subject: id.String()})
}

// Suspend stops a project in a transaction that has its lock, or without a reason lets it go
// on. Nobody hears of it from here. By is nil for Innkeeper itself.
func (s *Service) Suspend(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, reason string, by *uuid.UUID, now time.Time) error {
	if (reason != "") == (a.SuspendedAt != nil) {
		return nil // whoever suspended it before had a reason
	}
	_, err := s.change(ctx, tx, q, a.ID, reason, by, nil, now)
	return err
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
