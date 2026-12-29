// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

// fetchBed is a project with mailboxes, on a server that fetches mail as the test has it.
type fetchBed struct {
	*harness
	mail    mailHandler
	node    uuid.UUID
	project string
	domain  string
	boxes   map[string]string // by the name
	// started are the fetches that the server was asked for and ended those of mailboxes,
	// state is what it says of each, by its ID, and refuse and off what it does instead.
	started []*agentv1.StartFetchRequest
	ended   []*agentv1.EndFetchRequest
	state   map[string]*agentv1.ReadFetchResponse
	refuse  *agentv1.AgentError
	off     bool
}

func newFetchBed(t *testing.T, names ...string) *fetchBed {
	t.Helper()
	b := &fetchBed{harness: newHarness(t), boxes: map[string]string{}, state: map[string]*agentv1.ReadFetchResponse{}}
	b.node = b.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	b.project, b.mail = b.mustCreate("shop", b.node.String()).GetId(), b.withMail()
	b.domain = must[*hostingv1.AddMailDomainResponse](b.harness)(b.mail.AddMailDomain(b.owner, &hostingv1.AddMailDomainRequest{ProjectId: b.project, Name: "example.com"})).GetDomain().GetId()
	for _, n := range names {
		b.boxes[n] = must[*hostingv1.CreateMailboxResponse](b.harness)(b.mail.CreateMailbox(b.owner, &hostingv1.CreateMailboxRequest{DomainId: b.domain, Name: n})).GetMailbox().GetId()
	}
	b.svc.ask = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if node != b.node {
			t.Errorf("server %s was asked", node)
		}
		if b.off {
			return nil, errors.New("off")
		}
		if b.refuse != nil {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: b.refuse}}, nil
		}
		switch {
		case req.GetStartFetch() != nil:
			b.started = append(b.started, req.GetStartFetch())
			b.state[req.GetStartFetch().GetId()] = &agentv1.ReadFetchResponse{At: "fetching"}
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartFetch{StartFetch: &agentv1.StartFetchResponse{}}}, nil
		case req.GetReadFetch() != nil:
			if s := b.state[req.GetReadFetch().GetId()]; s != nil {
				return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadFetch{ReadFetch: s}}, nil
			}
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND}}}, nil
		case req.GetEndFetch() != nil:
			b.ended = append(b.ended, req.GetEndFetch())
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EndFetch{EndFetch: &agentv1.EndFetchResponse{}}}, nil
		}
		t.Errorf("asked for %v", req)
		return nil, errors.New("what?")
	}
	return b
}

func (b *fetchBed) step(goesOn bool) {
	b.t.Helper()
	if on, err := b.svc.stepFetches(b.t.Context()); err != nil || on != goesOn {
		b.t.Fatalf("goes on: %t, %v", on, err)
	}
}

func (b *fetchBed) fetch(name string, change func(*hostingv1.FetchMailRequest)) (*hostingv1.MailFetch, error) {
	req := &hostingv1.FetchMailRequest{MailboxId: b.boxes[name], Host: "Mail.Old.example.", Password: "old secret"}
	if change != nil {
		change(req)
	}
	resp, err := b.mail.FetchMail(b.owner, req)
	return resp.GetFetch(), err
}

func (b *fetchBed) now(name string) *hostingv1.MailFetch {
	b.t.Helper()
	for _, m := range must[*hostingv1.ListMailResponse](b.harness)(b.mail.ListMail(b.owner, &hostingv1.ListMailRequest{ProjectId: b.project})).GetMailboxes() {
		if m.GetId() == b.boxes[name] {
			return m.GetFetch()
		}
	}
	b.t.Fatalf("no mailbox %s", name)
	return nil
}

// last answers for the fetch that began last.
func (b *fetchBed) last(r *agentv1.ReadFetchResponse) {
	b.state[b.started[len(b.started)-1].GetId()] = r
}

func (b *fetchBed) sealed() (n int) {
	b.t.Helper()
	if err := b.st.Pool().QueryRow(b.t.Context(), "SELECT count(*) FROM mail_fetches WHERE password_sealed IS NOT NULL").Scan(&n); err != nil {
		b.t.Fatal(err)
	}
	return n
}

const (
	fetchWaits  = hostingv1.MailFetchState_MAIL_FETCH_STATE_WAITING
	fetchOn     = hostingv1.MailFetchState_MAIL_FETCH_STATE_FETCHING
	fetchDone   = hostingv1.MailFetchState_MAIL_FETCH_STATE_DONE
	fetchFailed = hostingv1.MailFetchState_MAIL_FETCH_STATE_FAILED
	fetchOver   = hostingv1.MailFetchState_MAIL_FETCH_STATE_ENDED
)

func TestFetchMail(t *testing.T) {
	b := newFetchBed(t, "anna")
	for says, change := range map[string]func(*hostingv1.FetchMailRequest){
		"the server's name": func(q *hostingv1.FetchMailRequest) { q.Host = "http://x" }, "the password": func(q *hostingv1.FetchMailRequest) { q.Password = "" },
		"the port has to be 993": func(q *hostingv1.FetchMailRequest) { q.Port = 110 }, "Microsoft": func(q *hostingv1.FetchMailRequest) { q.Host = "outlook.office365.com" },
	} {
		if _, err := b.fetch("anna", change); code(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", says, err)
		}
	}
	if b.now("anna") != nil {
		t.Error("something is there")
	}
	b.step(false)
	f, err := b.fetch("anna", func(q *hostingv1.FetchMailRequest) { q.Hourly = true })
	if err != nil {
		t.Fatal(err)
	}
	if f.GetState() != fetchWaits || f.GetHost() != "mail.old.example" || f.GetPort() != 993 || f.GetUsername() != "anna@example.com" || !f.GetForgetAt().AsTime().Equal(b.clock().Add(14*24*time.Hour)) {
		t.Errorf("%v", f)
	}
	if d := b.auditDetails(audit.ActionMailFetchStarted, "mailbox"); d["address"] != "anna@example.com" || d["from"] != "anna@example.com at mail.old.example" || d["project"] != "shop" || strings.Contains(fmt.Sprint(d), "secret") {
		t.Errorf("%v", d)
	}

	// The server is busy, off, and then begins.
	b.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY}
	b.step(true)
	b.refuse, b.off = nil, true
	b.step(true)
	if b.off = false; b.now("anna").GetState() != fetchWaits {
		t.Errorf("%v", b.now("anna"))
	}
	b.step(true)
	if len(b.started) != 1 || b.started[0].GetPassword() != "old secret" || b.started[0].GetUser() != "anna@example.com" || b.started[0].GetHost() != "mail.old.example" || b.started[0].GetPort() != 993 ||
		b.started[0].GetMailbox() != b.boxes["anna"] || b.started[0].GetAccount() != "shop" {
		t.Errorf("%v", b.started)
	}
	b.last(&agentv1.ReadFetchResponse{At: "fetching", Bytes: 4711})
	b.step(true)
	if f := b.now("anna"); f.GetState() != fetchOn || f.GetBytes() != 4711 || f.GetPlacing() {
		t.Errorf("%v", f)
	}
	// Its agent begins anew, and is asked again.
	delete(b.state, b.started[0].GetId())
	b.step(true)
	b.step(true)
	if len(b.started) != 2 || b.started[0].GetId() == b.started[1].GetId() {
		t.Errorf("%v", b.started)
	}
	b.last(&agentv1.ReadFetchResponse{At: "placing"})
	b.step(true)
	if !b.now("anna").GetPlacing() {
		t.Error("it is not said that all is here")
	}
	b.last(&agentv1.ReadFetchResponse{Result: &agentv1.FetchResult{Messages: 7, There: 7, Same: true}})
	b.step(true)
	f = b.now("anna")
	if f.GetState() != fetchDone || f.GetMessages() != 7 || f.GetThere() != 7 || !f.GetSame() || f.GetBrought() != 7 || !f.GetNextAt().AsTime().Equal(b.clock().Add(time.Hour)) || !f.GetFetchedAt().AsTime().Equal(b.clock()) {
		t.Errorf("%v", f)
	}

	// An hour later comes what is new.
	b.step(false)
	b.passes(time.Hour)
	b.step(true)
	if len(b.started) != 3 || b.now("anna").GetState() != fetchOn {
		t.Fatalf("%v, %v", b.started, b.now("anna"))
	}
	b.last(&agentv1.ReadFetchResponse{Result: &agentv1.FetchResult{Messages: 2, There: 9}})
	b.step(true)
	if f = b.now("anna"); f.GetMessages() != 2 || f.GetBrought() != 9 || f.GetSame() {
		t.Errorf("%v", f)
	}
	// It fails once, and goes on after that.
	b.passes(time.Hour)
	b.step(true)
	b.last(&agentv1.ReadFetchResponse{Result: &agentv1.FetchResult{Problem: "the mailbox has room for 1 MB"}})
	b.step(true)
	if f = b.now("anna"); f.GetState() != fetchFailed || f.GetProblem() != "The mailbox has room for 1 MB." || f.GetNextAt() == nil || f.GetBrought() != 9 {
		t.Errorf("%v", f)
	}
	// Now, not in an hour.
	if _, err := b.mail.FetchMailAgain(b.owner, &hostingv1.FetchMailAgainRequest{MailboxId: b.boxes["anna"]}); err != nil {
		t.Fatal(err)
	}
	b.step(true)
	b.last(&agentv1.ReadFetchResponse{Result: &agentv1.FetchResult{There: 9}})
	b.step(true)

	// The password goes after 14 days, and with it all that repeats.
	b.passes(14 * 24 * time.Hour)
	n := len(b.started)
	b.step(false)
	if f = b.now("anna"); f.GetState() != fetchOver || f.GetForgetAt() != nil || f.GetNextAt() != nil || f.GetBrought() != 9 || b.sealed() != 0 || len(b.started) != n {
		t.Errorf("%v", f)
	}
	if _, err := b.mail.FetchMailAgain(b.owner, &hostingv1.FetchMailAgainRequest{MailboxId: b.boxes["anna"]}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("without a password: %v", err)
	}
	b.passes(30 * 24 * time.Hour)
	b.step(false)
	if f = b.now("anna"); f != nil {
		t.Errorf("it is still said: %v", f)
	}
}

// passes lets time pass.
func (b *fetchBed) passes(d time.Duration) { b.harness.now = b.harness.now.Add(d) }

func TestFetchMailTakesTurns(t *testing.T) {
	b := newFetchBed(t, "anna", "bert")
	for _, n := range []string{"anna", "bert"} {
		if _, err := b.fetch(n, nil); err != nil {
			t.Fatal(err)
		}
	}
	b.step(true)
	b.step(true)
	if len(b.started) != 1 {
		t.Fatalf("a project has %d at once", len(b.started))
	}
	b.last(&agentv1.ReadFetchResponse{Result: &agentv1.FetchResult{}})
	b.step(true)
	b.step(true)
	if len(b.started) != 2 {
		t.Fatalf("the second did not begin")
	}
	// Somebody ends it. What the server says of it afterwards counts for nothing.
	name := "bert"
	if b.started[1].GetMailbox() == b.boxes["anna"] {
		name = "anna"
	}
	got, err := b.mail.StopFetchingMail(b.owner, &hostingv1.StopFetchingMailRequest{MailboxId: b.boxes[name]})
	if err != nil || got.GetFetch().GetState() != fetchOver || len(b.ended) != 1 || !b.ended[0].GetForget() || b.ended[0].GetMailbox() != b.boxes[name] || b.sealed() != 1 {
		t.Errorf("%v, %v, %v", got, err, b.ended)
	}
	if b.auditDetails(audit.ActionMailFetchEnded, "mailbox")["address"] != name+"@example.com" {
		t.Error("the log does not have it")
	}
	b.step(false)
	// A project that rests has nothing fetched. The agent is too old, or refuses it.
	if _, err := b.fetch(name, nil); err != nil {
		t.Fatal(err)
	}
	b.exec("UPDATE hosting_accounts SET held = true")
	b.step(false)
	b.exec("UPDATE hosting_accounts SET held = false")
	b.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_UNSUPPORTED}
	b.step(true)
	if f := b.now(name); f.GetState() != fetchFailed || !strings.Contains(f.GetProblem(), "too old") || f.GetNextAt() != nil {
		t.Errorf("%v", f)
	}
	// A server that says nothing for long.
	b.refuse = nil
	if _, err := b.fetch(name, nil); err != nil {
		t.Fatal(err)
	}
	b.step(true)
	b.off = true
	b.passes(14 * time.Hour)
	b.step(true)
	if f := b.now(name); f.GetState() != fetchFailed || !strings.Contains(f.GetProblem(), "did not say") {
		t.Errorf("%v", f)
	}
}

func TestSentenceOf(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "it was ended": "It was ended.", "mail.old.example does not answer": "mail.old.example does not answer.", "wrong.": "Wrong.",
	} {
		if got := sentenceOf(in); got != want {
			t.Errorf("%q becomes %q", in, got)
		}
	}
}

func TestCreateMailboxes(t *testing.T) {
	b := newFetchBed(t, "anna")
	must[*hostingv1.AddMailDomainResponse](b.harness)(b.mail.AddMailDomain(b.owner, &hostingv1.AddMailDomainRequest{ProjectId: b.project, Name: "example.org"}))
	create := func(check bool, list ...*hostingv1.NewMailbox) *hostingv1.CreateMailboxesResponse {
		t.Helper()
		return must[*hostingv1.CreateMailboxesResponse](b.harness)(b.mail.CreateMailboxes(b.owner, &hostingv1.CreateMailboxesRequest{ProjectId: b.project, Mailboxes: list, Check: check}))
	}
	good := []*hostingv1.NewMailbox{
		{Address: " Bert@Example.com ", SizeBytes: 20 << 20, Password: "a long pass phrase"},
		{Address: "carla@example.org", FetchHost: "mail.old.example", FetchPassword: "x", FetchHourly: true},
	}
	bad := []*hostingv1.NewMailbox{
		{Address: "anna@example.com"},
		{Address: "nobody"},
		{Address: "dora@example.net"},
		{Address: "emil@example.com", SizeBytes: 5},
		{Address: "frida@example.com", Password: "short"},
		{Address: "BERT@example.com"},
		{Address: "gerd@example.com", FetchHost: "outlook.office365.com", FetchPassword: "x"},
		{Address: "a b@example.com"},
	}
	for _, check := range []bool{true, false} {
		got := create(check, append(append([]*hostingv1.NewMailbox{}, good...), bad...)...)
		for i, says := range []string{"", "", "already", "not an address", "no mail for example.net", "from 10 MiB", "Password: ", "twice", "Microsoft", "."} {
			r := got.GetResults()[i]
			if (says == "") != (r.GetProblem() == "") || !strings.Contains(r.GetProblem(), says) || r.GetMailboxId() != "" || r.GetPassword() != "" {
				t.Errorf("line %d: %v", i+1, r)
			}
		}
	}
	list := func() *hostingv1.ListMailResponse {
		return must[*hostingv1.ListMailResponse](b.harness)(b.mail.ListMail(b.owner, &hostingv1.ListMailRequest{ProjectId: b.project}))
	}
	if got := create(true, good...); got.GetResults()[0].GetProblem() != "" || got.GetResults()[0].GetAddress() != "bert@example.com" || got.GetResults()[1].GetPassword() != "" || len(list().GetMailboxes()) != 1 {
		t.Errorf("a check: %v", got)
	}
	got := create(false, good...)
	if r := got.GetResults(); r[0].GetPassword() != "" || r[0].GetMailboxId() == "" || len(r[1].GetPassword()) < 16 {
		t.Fatalf("%v", got)
	}
	boxes := map[string]*hostingv1.Mailbox{}
	for _, m := range list().GetMailboxes() {
		boxes[m.GetAddress()] = m
	}
	if m := boxes["bert@example.com"]; m.GetSizeBytes() != 20<<20 || m.GetFetch() != nil || len(m.GetPasswords()) != 1 {
		t.Errorf("%v", m)
	}
	if m := boxes["carla@example.org"]; m.GetSizeBytes() != post.UsualSize || m.GetFetch().GetUsername() != "carla@example.org" || !m.GetFetch().GetHourly() || m.GetFetch().GetState() != fetchWaits {
		t.Errorf("%v", m)
	}
	if n := b.auditCount(audit.ActionMailboxCreated); n != 3 {
		t.Errorf("%d in the log", n)
	}
	if _, err := b.mail.CreateMailboxes(b.owner, &hostingv1.CreateMailboxesRequest{ProjectId: b.project}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("an empty list: %v", err)
	}
}
