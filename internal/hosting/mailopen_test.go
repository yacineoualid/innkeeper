// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

func TestOpenMailbox(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	project := h.mustCreate("shop", main.String()).GetId()
	mail := h.withMail()
	d := must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "example.com"})).GetDomain()
	anna := must[*hostingv1.CreateMailboxResponse](h)(mail.CreateMailbox(h.owner, &hostingv1.CreateMailboxRequest{DomainId: d.GetId(), Name: "anna"})).GetMailbox()
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set by withMail
	access := &changing{}
	access.still.Store(true)
	h.svc.cfg.Access = access

	var asked []*agentv1.AgentRequest
	var problem error
	h.svc.ask = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if asked = append(asked, req); node != main {
			t.Errorf("server %s was asked", node)
		}
		if req.GetCloseMailbox() != nil {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CloseMailbox{CloseMailbox: &agentv1.CloseMailboxResponse{}}}, problem
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_OpenMailbox{OpenMailbox: &agentv1.OpenMailboxResponse{
			Id: "o1", Ticket: "T", TicketExpiresAt: timestamppb.New(h.now.Add(time.Minute)), SessionExpiresAt: timestamppb.New(h.now.Add(8 * time.Hour)),
		}}}, problem
	}
	open := func(ctx context.Context) (*hostingv1.OpenMailboxResponse, error) {
		return mail.OpenMailbox(ctx, &hostingv1.OpenMailboxRequest{MailboxId: anna.GetId()})
	}
	list := func(ctx context.Context) *hostingv1.ListMailResponse {
		return must[*hostingv1.ListMailResponse](h)(mail.ListMail(ctx, &hostingv1.ListMailRequest{ProjectId: project}))
	}
	if l := list(h.owner); !l.GetWebmail() || !l.GetMayOpen() {
		t.Errorf("the list says webmail %t, and may open %t", l.GetWebmail(), l.GetMayOpen())
	}
	// Its name has to lead here, and a server that is silent is no reason.
	if _, err := open(h.owner); code(err) != connect.CodeFailedPrecondition || len(asked) != 0 {
		t.Errorf("webmail that leads nowhere: %v", err)
	}
	dns["webmail.example.com"] = "192.0.2.10"
	got, err := open(h.owner)
	if err != nil || got.GetUrl() != "https://webmail.example.com/signon.php" || got.GetTicket() != "T" || !got.GetSessionExpiresAt().AsTime().Equal(h.now.Add(8*time.Hour)) {
		t.Fatalf("opened %v, %v", got, err)
	}
	if q := asked[0].GetOpenMailbox(); q.GetAccount() != "shop" || q.GetMailboxId() != anna.GetId() {
		t.Errorf("asked %v", q)
	}
	if a := h.auditDetails(audit.ActionMailboxOpened, "mailbox"); a["address"] != "anna@example.com" || a["project"] != "shop" {
		t.Errorf("audited %v", a)
	}
	for _, id := range []string{"x", uuid.NewString()} {
		if _, err := mail.OpenMailbox(h.owner, &hostingv1.OpenMailboxRequest{MailboxId: id}); code(err) != connect.CodeNotFound {
			t.Errorf("mailbox %s: %v", id, err)
		}
	}

	// It is closed once whoever opened it has no access, and tried again if the server
	// does not answer.
	closed := func(want int, left int) {
		t.Helper()
		asked = nil
		if err := h.svc.closeMailboxes(bg); err != nil {
			t.Fatal(err)
		}
		if rows, err := h.st.Queries().ListMailboxOpenings(bg); err != nil || len(rows) != left || len(asked) != want {
			t.Errorf("%d are open, after %d questions, %v; want %d and %d", len(rows), len(asked), err, left, want)
		}
	}
	closed(0, 1)
	access.still.Store(false)
	problem = errors.New("the server is off")
	closed(1, 1)
	problem = nil
	closed(1, 0)
	if asked[0].GetCloseMailbox().GetId() != "o1" {
		t.Errorf("asked %v", asked)
	}

	// A customer's mail is theirs.
	var annas uuid.UUID
	if err := h.st.Pool().QueryRow(bg, "INSERT INTO organizations (name, kind) VALUES ('Annas', 'customer') RETURNING id").Scan(&annas); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, annas, project)
	if _, err := open(h.owner); code(err) != connect.CodePermissionDenied {
		t.Errorf("the staff open a customer's mailbox: %v", err)
	}
	if list(h.owner).GetMayOpen() {
		t.Error("the staff are offered a customer's mailboxes")
	}
	customer := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Anna"})
	if _, err := open(customer); err != nil || !list(customer).GetMayOpen() {
		t.Errorf("a customer's own: %v", err)
	}

	// Without a web server, there is no webmail.
	h.exec(`UPDATE nodes SET roles = array_remove(roles, 'web')`)
	if _, err := open(customer); code(err) != connect.CodeFailedPrecondition || list(customer).GetWebmail() {
		t.Errorf("without a web server: %v", err)
	}
}
