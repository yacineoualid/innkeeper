// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/descriptorpb"

	aiv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/ai/v1"
	"github.com/yacineoualid/innkeeper/internal/ai/llm"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// TestSteps holds the steps to a short list. Whoever adds one has to change it here, too, and to ask: does it
// lose nothing, and can it be done again?
func TestSteps(t *testing.T) {
	allowed := []string{
		"innkeeper.hosting.v1.ProcessService.RestartProcess", "innkeeper.hosting.v1.ContainerAppService.RestartContainerApp",
		"innkeeper.hosting.v1.SiteService.EmptySiteCache", "innkeeper.backup.v1.BackupService.StartBackup", "innkeeper.guard.v1.GuardService.LiftBan",
	}
	var got []string
	for _, x := range steps {
		m, err := x.descriptor()
		if err != nil {
			t.Fatal(err)
		}
		if o, ok := m.Options().(*descriptorpb.MethodOptions); ok && o.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS || auth.RuleOf(m).Permission == "" || x.about == "" || x.when == "" {
			t.Errorf("%s: %+v", x.name, auth.RuleOf(m))
		}
		got = append(got, x.method)
	}
	if !slices.Equal(got, allowed) {
		t.Errorf("the steps are %q", got)
	}
	if _, err := (step{method: "innkeeper.hosting.v1.SiteService.RemoveSite", field: "nothing"}).descriptor(); err == nil {
		t.Error("a field that is not there")
	}
	for role, want := range map[string][2]int{auth.RoleOwner: {5, 4}, auth.RoleSysadmin: {5, 4}, auth.RoleSupport: {0, 0}, auth.RoleBilling: {0, 0}, auth.RoleAuditor: {0, 0}} {
		p := &auth.Principal{Role: role}
		if a, b := len(stepsFor(p, false)), len(stepsFor(p, true)); a != want[0] || b != want[1] {
			t.Errorf("%s has %d steps, and %d at the desk", role, a, b)
		}
	}
}

// worker adds one to a project.
func (h *deskHarness) worker(project uuid.UUID, name string) uuid.UUID {
	h.Helper()
	return h.id(`INSERT INTO processes (account_id, node_id, name, kind, command, runtime_kind, created_at, updated_at)
		SELECT id, node_id, $2, 'worker', 'true', 'none', now(), now() FROM hosting_accounts WHERE id = $1 RETURNING id`, project, name)
}

func (h *deskHarness) asOwner() {
	h.ctx = auth.WithPrincipal(h.Context(), &auth.Principal{UserID: h.user, Role: auth.RoleOwner, Name: "Ada"})
}

// proposes has the model make these calls, and then say something.
func (h *deskHarness) proposes(saw *[]llm.Result, made ...string) {
	h.reply = func(_ context.Context, r llm.Request, text func(string)) (*llm.Reply, error) {
		if last := r.Messages[len(r.Messages)-1]; last.Results != nil {
			*saw = last.Results
			if r.Answer != nil {
				return answers("Hello.", "Start it."), nil
			}
			text("Start it.")
			return &llm.Reply{Text: "Start it.", Stop: llm.Done}, nil
		}
		return calls(made...), nil
	}
}

func proposalsIn(parts []*aiv1.AskResponse) (out []*aiv1.AskProposal) {
	for _, p := range parts {
		if x := p.GetProposal(); x != nil {
			out = append(out, x)
		}
	}
	return out
}

func TestPropose(t *testing.T) {
	h := newDesk(t)
	h.asOwner()
	queue, stopped := h.worker(h.project, "queue"), h.worker(h.project, "stopped")
	h.exec("UPDATE processes SET stopped = true WHERE id = $1", stopped)
	ban := h.id(`INSERT INTO bans (network, service, failures, began_at, ends_at) VALUES ('203.0.113.9/32', 'ssh', 6, $1::timestamptz, $1::timestamptz + interval '1 hour') RETURNING id`, h.now)
	over := h.id(`INSERT INTO bans (network, service, failures, began_at, ends_at) VALUES ('203.0.113.8/32', 'ssh', 6, $1::timestamptz - interval '2 hours', $1::timestamptz - interval '1 hour') RETURNING id`, h.now)
	call := func(step string, id any) string {
		return fmt.Sprintf(`propose {"step":%q,"id":%q}`, step, fmt.Sprint(id))
	}
	var saw []llm.Result
	h.proposes(&saw, call("restart_app", queue), call("restart_app", stopped), call("restart_app", uuid.New()), call("remove_site", queue), call("restart_app", "queue"), call("restart_container_app", queue), call("lift_ban", over))
	parts, _, err := h.ask(h.ctx, "", "Mend it")
	if err != nil {
		t.Fatal(err)
	}
	got := proposalsIn(parts)
	if len(got) != 1 || got[0].GetTitle() != "Start the worker queue of the project shop anew" || got[0].GetAbout() == "" {
		t.Errorf("proposed %v", got)
	}
	if saw[0].Failed || !strings.Contains(saw[0].Text, "They have a button now") {
		t.Errorf("the model hears %+v", saw[0])
	}
	for _, r := range saw[1:] {
		if !r.Failed {
			t.Errorf("the model hears %+v", r)
		}
	}
	for _, p := range parts {
		if p.GetLooks() != nil || p.GetSaw() != nil {
			t.Errorf("somebody hears of %v", p)
		}
	}
	if len(h.called) != 0 {
		t.Errorf("something was done: %q", h.called)
	}
	if names := toolNames(h.harness.asked[0]); !slices.Contains(names, "propose") {
		t.Errorf("tools %q", names)
	}

	// The same twice is one, and there are five at most. A ban says who and why.
	var many []string
	for i := range 4 {
		many = append(many, call("restart_app", h.worker(h.project, fmt.Sprintf("w%d", i))))
	}
	h.proposes(&saw, append(append([]string{call("lift_ban", ban), call("lift_ban", ban)}, many...), call("back_up_now", h.project))...)
	if parts, _, err = h.ask(h.ctx, "", "Mend all"); err != nil {
		t.Fatal(err)
	}
	if got = proposalsIn(parts); len(got) != mostProposals {
		t.Errorf("proposed %d", len(got))
	}
	h.proposes(&saw, call("lift_ban", ban), call("lift_ban", ban))
	if parts, _, err = h.ask(h.ctx, "", "Let me in"); err != nil {
		t.Fatal(err)
	}
	if got = proposalsIn(parts); len(got) != 1 || got[0].GetTitle() != "Let 203.0.113.9 in again, which failed to sign in 6 times until 26 December 10:00 UTC" {
		t.Errorf("proposed %v", got)
	}

	// Whoever could not do any of them is not offered the tool.
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: h.user, Role: auth.RoleSupport})
	h.proposes(&saw, call("restart_app", queue))
	if parts, _, err = h.ask(h.ctx, "", "Mend it"); err != nil || len(proposalsIn(parts)) != 0 || !saw[0].Failed {
		t.Errorf("without the right: %v, %v", parts, err)
	}
	if names := toolNames(h.harness.asked[len(h.harness.asked)-1]); slices.Contains(names, "propose") {
		t.Errorf("without the right, tools %q", names)
	}
}

// TestProposeAtDesk: a ticket gets nothing of others proposed, and the answer has nothing of it.
func TestProposeAtDesk(t *testing.T) {
	h := newDesk(t)
	h.asOwner()
	other := h.id(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) SELECT 'second', node_id, 100, 1073741824, 100, now(), now(), customer_id FROM hosting_accounts RETURNING id`)
	foreign := h.id(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) SELECT 'foreign', node_id, 100, 1073741824, 100, now(), now(), $1 FROM hosting_accounts LIMIT 1 RETURNING id`, h.customer("Others"))
	ban := h.id(`INSERT INTO bans (network, service, failures, began_at, ends_at) VALUES ('203.0.113.9/32', 'ssh', 6, $1::timestamptz, $1::timestamptz + interval '1 hour') RETURNING id`, h.now)
	call := func(step string, id uuid.UUID) string { return fmt.Sprintf(`propose {"step":%q,"id":%q}`, step, id) }
	var saw []llm.Result
	made := []string{call("back_up_now", h.project), call("back_up_now", other), call("back_up_now", foreign), call("lift_ban", ban)}
	proposed := func(id uuid.UUID) []string {
		t.Helper()
		var out []string
		h.proposes(&saw, made...)
		err := h.svc.draft(h.ctx, &aiv1.DraftAnswerRequest{TicketId: id.String()}, func(r *aiv1.DraftAnswerResponse) error {
			if p := r.GetProposal(); p != nil {
				out = append(out, p.GetTitle())
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(out)
		return out
	}
	owners := h.ticket("T-1", &h.bikes)
	h.exec("INSERT INTO ticket_people (ticket_id, user_id) VALUES ($1, $2)", owners, h.bert)
	h.says(owners, "customer", "Bert", "Back it up")
	if got := proposed(owners); !slices.Equal(got, []string{"Back the project second up now", "Back the project shop up now"}) {
		t.Errorf("for the owner: %q", got)
	}
	guest, _ := h.person("gus@example.com", "Gus")
	h.exec("INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', now())", h.project, guest)
	guests := h.ticket("T-2", &h.bikes)
	h.exec("UPDATE tickets SET project_id = $2, asked_by = $3 WHERE id = $1", guests, h.project, guest)
	h.exec("INSERT INTO ticket_people (ticket_id, user_id) VALUES ($1, $2)", guests, guest)
	h.says(guests, "customer", "Gus", "Back it up")
	if got := proposed(guests); !slices.Equal(got, []string{"Back the project shop up now"}) {
		t.Errorf("for a guest: %q", got)
	}
	stranger := h.ticket("T-3", nil)
	if got := proposed(stranger); len(got) != 0 || !saw[0].Failed {
		t.Errorf("for a stranger: %q", got)
	}
}

func TestDoProposed(t *testing.T) {
	h := newDesk(t)
	h.asOwner()
	queue := h.worker(h.project, "queue")
	var saw []llm.Result
	h.proposes(&saw, fmt.Sprintf(`propose {"step":"restart_app","id":%q}`, queue))
	propose := func() string {
		t.Helper()
		parts, _, err := h.ask(h.ctx, "", "Mend it")
		if err != nil || len(proposalsIn(parts)) != 1 {
			t.Fatalf("%v, %v", parts, err)
		}
		return proposalsIn(parts)[0].GetId()
	}
	var done []string
	var refuse error
	h.svc.cfg.Call = func(_ context.Context, look, method string, request []byte) ([]byte, error) {
		done = append(done, look+method+strings.ReplaceAll(string(request), " ", ""))
		return []byte("{}"), refuse
	}
	do := func(ctx context.Context, id string) error {
		_, err := h.svc.DoProposed(ctx, &aiv1.DoProposedRequest{Id: id})
		return err
	}
	id := propose()
	_, other := h.person("bo@example.com", "Bo")
	if err := do(other, id); !isCode(err, connect.CodeFailedPrecondition) || len(done) != 0 {
		t.Errorf("somebody else: %v, %q", err, done)
	}
	refuse = connect.NewError(connect.CodeFailedPrecondition, "the server is not connected")
	if err := do(h.ctx, id); !isCode(err, connect.CodeFailedPrecondition) || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("refused: %v", err)
	}
	refuse = nil
	if err := do(h.ctx, id); err != nil {
		t.Errorf("again: %v", err)
	}
	want := `innkeeper.hosting.v1.ProcessService/RestartProcess{"id":"` + queue.String() + `"}`
	if !slices.Equal(done, []string{want, want}) {
		t.Errorf("done: %q", done)
	}
	if err := do(h.ctx, id); !isCode(err, connect.CodeFailedPrecondition) || len(done) != 2 {
		t.Errorf("twice: %v, %q", err, done)
	}
	var entries string
	if err := h.st.Pool().QueryRow(t.Context(), "SELECT string_agg(details::text, '|') FROM audit_events WHERE action = 'ai.proposal_done'").Scan(&entries); err != nil || strings.Contains(entries, "|") || !strings.Contains(entries, "worker queue") {
		t.Errorf("the audit log: %q, %v", entries, err)
	}
	id = propose()
	h.now = h.now.Add(proposedFor + time.Second)
	if err := do(h.ctx, id); !isCode(err, connect.CodeFailedPrecondition) || len(done) != 2 {
		t.Errorf("after an hour: %v, %q", err, done)
	}
	if err := do(h.ctx, "x"); !isCode(err, connect.CodeInvalidArgument) {
		t.Errorf("no ID: %v", err)
	}
}
