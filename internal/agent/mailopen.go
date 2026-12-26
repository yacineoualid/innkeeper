// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// openFor is for how long a mailbox that was opened from the panel is open (ADR-0039,
// decision 10).
const openFor = 8 * time.Hour

// mailOpener gives mailboxes passwords that work for some hours; *mailserver.Server is
// one.
type mailOpener interface {
	Open(ctx context.Context, address string, until time.Time) (id, password string, err error)
	// Close takes one back, and those whose time is over.
	Close(ctx context.Context, id string) error
}

// ticketer writes the tickets with which webmail signs somebody in; *webmail.Installer is
// one.
type ticketer interface {
	Ticket(account string, uid uint32, user, password string, now time.Time) (ticket string, expires time.Time, err error)
	Sweep(now time.Time)
}

// openMailbox opens a mailbox in its domain's webmail without its password.
func (m *mail) openMailbox(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	q := req.GetOpenMailbox()
	webmail := false
	for _, o := range m.desired(post.ServerKind) {
		webmail = webmail || !o.GetDeleted() && o.GetMailServer().GetWebmail()
	}
	if !webmail || m.opener == nil || m.tickets == nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "this server has no webmail")
	}
	for _, o := range m.desired(post.DomainKind) {
		d := o.GetMailDomain()
		if o.GetDeleted() || d.GetAccount() != q.GetAccount() {
			continue
		}
		for _, b := range d.GetMailboxes() {
			if b.GetId() != q.GetMailboxId() || b.GetId() == "" {
				continue
			}
			now := m.now()
			until := now.Add(openFor).Truncate(time.Second)
			address := b.GetName() + "@" + d.GetName()
			id, password, err := m.opener.Open(ctx, address, until)
			if err != nil {
				return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
			}
			ticket, expires, err := m.tickets.Ticket(d.GetAccount(), d.GetUid(), address, password, now)
			if err != nil {
				_ = m.opener.Close(ctx, id)
				return requestError(req, agentv1.AgentError_CODE_FAILED, "write the ticket: "+err.Error())
			}
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenMailbox{OpenMailbox: &agentv1.OpenMailboxResponse{
				Id: id, Ticket: ticket, TicketExpiresAt: timestamppb.New(expires), SessionExpiresAt: timestamppb.New(until),
			}}}
		}
	}
	return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "this mailbox is not on this server yet")
}

func (m *mail) closeMailbox(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	if m.opener != nil {
		if err := m.opener.Close(ctx, req.GetCloseMailbox().GetId()); err != nil {
			return requestError(req, agentv1.AgentError_CODE_FAILED, err.Error())
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CloseMailbox{CloseMailbox: &agentv1.CloseMailboxResponse{}}}
}

// sweepOpened ends what was opened long ago.
func (m *mail) sweepOpened(ctx context.Context) {
	if m.opener == nil || m.tickets == nil {
		return
	}
	if err := m.opener.Close(ctx, ""); err != nil {
		m.log.Warn("cannot take back the passwords of mailboxes that were opened from the panel", "error", err)
	}
	m.tickets.Sweep(m.now())
}
