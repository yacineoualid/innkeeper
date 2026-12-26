// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

func TestLetSendAgain(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	project := h.mustCreate("shop", main.String()).GetId()
	h.mustCreate("blog", main.String())
	mail := h.withMail()
	d := must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "example.com"})).GetDomain()
	anna := must[*hostingv1.CreateMailboxResponse](h)(mail.CreateMailbox(h.owner, &hostingv1.CreateMailboxRequest{DomainId: d.GetId(), Name: "anna"})).GetMailbox()
	h.sync()
	customer := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Anna"})

	// As many recipients an hour as everybody has, or as the plan says.
	hourly := func() string {
		t.Helper()
		_, obj := h.mailObject(main, post.ServerKind, main)
		var out []string
		for _, p := range obj.GetMailServer().GetProjects() {
			out = append(out, p.GetAccount()+" "+fmt.Sprint(p.GetRecipientsAnHour()))
		}
		return strings.Join(out, ", ")
	}
	if got := hourly(); got != "shop 500, blog 500" {
		t.Errorf("recipients an hour: %s", got)
	}
	const kind = planv1.LimitKind_LIMIT_KIND_MAIL_RECIPIENTS
	small := h.plan("Small", most(kind, 100))
	for _, step := range []struct {
		own  []*planv1.Limit
		want string
	}{{nil, "shop 100, blog 500"}, {[]*planv1.Limit{most(kind, 300)}, "shop 300, blog 500"}, {[]*planv1.Limit{{Kind: kind}}, "shop 0, blog 500"}} {
		if _, err := h.svc.plans.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: project, PlanId: small.GetId(), Limits: step.own}); err != nil {
			t.Fatal(err)
		}
		h.sync()
		if got := hourly(); got != step.want {
			t.Errorf("recipients an hour: %s, want %s", got, step.want)
		}
	}

	report := func(stops ...*agentv1.MailStop) {
		t.Helper()
		b, err := proto.Marshal(&agentv1.MailServerReport{Stops: stops})
		if err != nil {
			t.Fatal(err)
		}
		h.exec(`UPDATE node_objects SET report = $1 WHERE kind = 'mail_server' AND node_id = $2`, b, main)
	}
	stop := func(box *hostingv1.Mailbox, why agentv1.MailStopReason) *agentv1.MailStop {
		s := &agentv1.MailStop{Id: uuid.NewString(), At: timestamppb.New(h.now), Account: "shop", Sender: "shop", Reason: why, Refused: 40, Recipients: 60, Held: 3, Examples: []string{"x"}}
		if box != nil {
			s.MailboxId, s.Sender = box.GetId(), box.GetAddress()
		}
		return s
	}
	list := func() []*hostingv1.StoppedSender {
		t.Helper()
		return must[*hostingv1.ListMailResponse](h)(mail.ListMail(customer, &hostingv1.ListMailRequest{ProjectId: project})).GetStopped()
	}
	letGo := func(id string, held bool) error {
		_, err := mail.LetSendAgain(customer, &hostingv1.LetSendAgainRequest{ProjectId: project, StopId: id, SendHeld: held})
		return err
	}
	refused := func(what string, err error, want connect.Code, says string) {
		t.Helper()
		if code(err) != want || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want %v with %q", what, err, want, says)
		}
	}

	const nobody, networks = agentv1.MailStopReason_MAIL_STOP_REASON_NOBODY_THERE, agentv1.MailStopReason_MAIL_STOP_REASON_NETWORKS
	site, others := stop(nil, nobody), stop(nil, nobody)
	others.Account, others.Sender = "blog", "blog"
	report(site, others)
	if l := list(); len(l) != 1 || l[0].GetSender() != "shop" || l[0].GetReason() != hostingv1.StopReason_STOP_REASON_NOBODY_THERE || l[0].GetRefused() != 40 || l[0].GetHeld() != 3 || l[0].GetNeedsPasswords() || l[0].GetLetGo() {
		t.Errorf("stopped: %v", l)
	}
	refused("another project's stop", letGo(others.GetId(), false), connect.CodeNotFound, "can send again already")
	refused("no stop", letGo("x", false), connect.CodeNotFound, "can send again already")
	h.now = h.now.Add(time.Minute)
	if err := letGo(site.GetId(), true); err != nil {
		t.Fatal(err)
	}
	if _, obj := h.mailObject(main, post.ServerKind, main); len(obj.GetMailServer().GetLetGo()) != 1 || obj.GetMailServer().GetLetGo()[0].GetStopId() != site.GetId() || !obj.GetMailServer().GetLetGo()[0].GetSendHeld() {
		t.Errorf("the server is told %v", obj.GetMailServer().GetLetGo())
	}
	if l := list(); len(l) != 1 || !l[0].GetLetGo() {
		t.Errorf("before the server knows: %v", l)
	}
	if a := h.auditDetails(audit.ActionSenderLetGo, "hosting_account"); a["sender"] != "shop" || a["held_sent"] != "true" {
		t.Errorf("the audit log says %v", a)
	}

	// The same sender again is for the host, until a day is over.
	again := stop(nil, nobody)
	report(again)
	refused("twice in a day", letGo(again.GetId(), false), connect.CodeFailedPrecondition, "ask your host")
	h.now = h.now.Add(25 * time.Hour)
	if err := letGo(again.GetId(), false); err != nil {
		t.Error(err)
	}
	third := stop(nil, nobody)
	report(third)
	if _, err := mail.LetSendAgain(h.owner, &hostingv1.LetSendAgainRequest{ProjectId: project, StopId: third.GetId()}); err != nil {
		t.Errorf("the staff: %v", err)
	}

	// A mailbox whose password others know needs a new one.
	h.now = h.now.Add(time.Minute)
	box := stop(anna, networks)
	report(box)
	h.now = h.now.Add(time.Minute)
	if l := list(); len(l) != 1 || !l[0].GetNeedsPasswords() || l[0].GetMailboxId() != anna.GetId() {
		t.Errorf("a stopped mailbox: %v", l)
	}
	refused("with its old password", letGo(box.GetId(), false), connect.CodeFailedPrecondition, "anna@example.com still has 1 of the passwords from before")
	if _, err := mail.AddMailPassword(h.owner, &hostingv1.AddMailPasswordRequest{MailboxId: anna.GetId(), Name: "new"}); err != nil {
		t.Fatal(err)
	}
	refused("with the old one, too", letGo(box.GetId(), false), connect.CodeFailedPrecondition, "take them back")
	if _, err := mail.RemoveMailPassword(h.owner, &hostingv1.RemoveMailPasswordRequest{MailboxId: anna.GetId(), PasswordId: anna.GetPasswords()[0].GetId()}); err != nil {
		t.Fatal(err)
	}
	if err := letGo(box.GetId(), false); err != nil {
		t.Errorf("with a new password: %v", err)
	}

	// The server is not told for ever.
	h.now = h.now.Add(8 * 24 * time.Hour)
	if err := h.svc.placeMail(bg, main); err != nil {
		t.Fatal(err)
	}
	if _, obj := h.mailObject(main, post.ServerKind, main); len(obj.GetMailServer().GetLetGo()) != 0 {
		t.Errorf("after a week, the server is told %v", obj.GetMailServer().GetLetGo())
	}
}
