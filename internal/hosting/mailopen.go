// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

var errOthersMail = connect.NewError(connect.CodePermissionDenied, "the mail of a customer is theirs: only the customer's own people can open it")

// mayOpen reports whether somebody who may manage a project may open its mailboxes
// without their passwords. The host has no business in a customer's mail.
func mayOpen(p *auth.Principal, a db.HostingAccount) bool {
	return p != nil && (a.CustomerID == nil || !p.Can(auth.PermHostingRead))
}

// OpenMailbox opens a mailbox in webmail without its password (ADR-0039, decision 10).
// The mailbox's server makes a password for that, which nobody else sees.
func (h mailHandler) OpenMailbox(ctx context.Context, req *hostingv1.OpenMailboxRequest) (*hostingv1.OpenMailboxResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetMailboxId())
	if err != nil {
		return nil, errNoMailbox
	}
	q := s.store.Queries()
	b, err := q.GetMailbox(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoMailbox
	}
	if err != nil {
		return nil, s.fail(ctx, "read a mailbox", err)
	}
	d, err := q.GetMailDomain(ctx, b.DomainID)
	if err != nil {
		return nil, s.fail(ctx, "read a domain with mail", err)
	}
	a, err := q.GetHostingAccount(ctx, d.AccountID)
	if err != nil {
		return nil, s.fail(ctx, "read a project", err)
	}
	if d.RemovedAt != nil || a.RemovedAt != nil {
		return nil, errNoMailbox
	}
	if !mayOpen(p, a) {
		return nil, errOthersMail
	}
	if there, err := hasWebmail(ctx, q, a.NodeID); err != nil {
		return nil, s.fail(ctx, "read a server's roles", err)
	} else if !there {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the project's server has no webmail: it lacks the role Web")
	}
	if err := s.webmailLeads(ctx, d.Name); err != nil {
		return nil, err
	}
	resp, err := s.ask(ctx, a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_OpenMailbox{
		OpenMailbox: &agentv1.OpenMailboxRequest{Account: a.Name, MailboxId: id.String()},
	}}, 0)
	if err := s.askError(ctx, "ask a server to open a mailbox", resp, err); err != nil {
		return nil, err
	}
	got := resp.GetOpenMailbox()
	if got.GetTicket() == "" {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer holds no ticket")
	}
	ip := auth.PeerAddr(ctx)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.InsertMailboxOpening(ctx, db.InsertMailboxOpeningParams{
			AccountID: a.ID, UserID: p.UserID, SessionID: p.SessionID, Opening: got.GetId(), EndsAt: got.GetSessionExpiresAt().AsTime(),
		}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionMailboxOpened, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "mailbox", TargetID: id.String(),
			Details: map[string]string{"project": a.Name, "address": b.Name + "@" + d.Name, "until": got.GetSessionExpiresAt().AsTime().UTC().Format(time.RFC3339)},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "record that a mailbox was opened", err)
	}
	return &hostingv1.OpenMailboxResponse{
		Url: "https://" + post.WebmailHost(d.Name) + "/signon.php", Ticket: got.GetTicket(),
		TicketExpiresAt: got.GetTicketExpiresAt(), SessionExpiresAt: got.GetSessionExpiresAt(),
	}, nil
}

// webmailLeads returns an error if the name of a domain's webmail leads elsewhere, or
// nowhere, so that nobody gets a page of their browser's that says nothing. A DNS that does
// not answer is no reason.
func (s *Service) webmailLeads(ctx context.Context, domain string) error {
	own, err := publicAddresses(ctx, s.store.Queries())
	if err != nil {
		return s.fail(ctx, "read the server's addresses", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	host := post.WebmailHost(domain)
	found, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", host)
	if err != nil && !post.NotThere(err) || len(own) == 0 || slices.ContainsFunc(found, func(a netip.Addr) bool { return slices.Contains(own, a.Unmap()) }) {
		return nil
	}
	return connect.NewError(connect.CodeFailedPrecondition, "the name "+host+" does not lead here yet: this page has the record that it needs")
}

// closeMailboxes ends the access to mailboxes that somebody opened from the panel who has
// no access to the project any longer, or who signed out.
func (s *Service) closeMailboxes(ctx context.Context) error {
	q := s.store.Queries()
	open, err := q.ListMailboxOpenings(ctx)
	if err != nil {
		return err
	}
	for _, o := range open {
		// The server ends it by itself once its time is over.
		if s.cfg.Now().Before(o.EndsAt) {
			p := &auth.Principal{UserID: o.UserID, SessionID: o.SessionID}
			ok, err := s.cfg.Access.Still(ctx, p, auth.InProject(o.AccountID), auth.PermHostingManage)
			if err != nil {
				return err
			}
			if ok {
				continue
			}
			resp, err := s.ask(ctx, o.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CloseMailbox{CloseMailbox: &agentv1.CloseMailboxRequest{Id: o.Opening}}}, 0)
			if err == nil && resp.GetError() != nil {
				err = errors.New(resp.GetError().GetMessage())
			}
			if err != nil {
				// It is tried again; at the latest, it is over within hours.
				s.log.WarnContext(ctx, "could not close a mailbox of somebody who has no access any longer", "project", o.AccountName, "error", err)
				continue
			}
			s.log.InfoContext(ctx, "closed a mailbox of somebody who has no access any longer", "project", o.AccountName)
		}
		if err := q.DeleteMailboxOpening(ctx, o.ID); err != nil {
			return err
		}
	}
	return nil
}
