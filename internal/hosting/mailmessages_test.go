// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/nodes"
)

func TestMessagesAndQueue(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	project := h.mustCreate("shop", main.String()).GetId()
	mail, servers := mailHandler{s: h.svc}, mailServerHandler{s: h.svc}

	var asked *agentv1.AgentRequest
	var answer *agentv1.AgentResponse
	var problem error
	h.svc.ask = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if asked = req; node != main {
			t.Errorf("server %s was asked", node)
		}
		return answer, problem
	}

	score := int32(9)
	answer = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListMessages{ListMessages: &agentv1.ListMessagesResponse{More: true, Messages: []*agentv1.MailMessage{
		{Id: "A1", At: timestamppb.New(h.now), From: "x@far.example", To: "anna@example.com", By: "info@example.com", State: agentv1.MailMessageState_MAIL_MESSAGE_STATE_JUNK, Score: &score, Signs: "BAYES_SPAM"},
		{At: timestamppb.New(h.now), Out: true, From: "anna@example.com", To: "x@far.example", State: agentv1.MailMessageState_MAIL_MESSAGE_STATE_REFUSED, Said: "550 No"},
	}}}}
	list, err := mail.ListMessages(h.owner, &hostingv1.ListMessagesRequest{ProjectId: project, Days: 30, Search: " far.example "})
	if err != nil {
		t.Fatal(err)
	}
	if q := asked.GetListMessages(); q.GetAccount() != "shop" || q.GetSearch() != "far.example" || h.now.Sub(q.GetSince().AsTime()) != 7*24*time.Hour {
		t.Errorf("asked %v", q)
	}
	m := list.GetMessages()
	if len(m) != 2 || !list.GetMore() || m[0].GetState() != hostingv1.MessageState_MESSAGE_STATE_JUNK || m[0].GetBy() != "info@example.com" || m[0].GetScore() != 9 || m[0].GetSigns() != "BAYES_SPAM" ||
		m[1].Score != nil || !m[1].GetOut() || m[1].GetSaid() != "550 No" || m[1].GetState() != hostingv1.MessageState_MESSAGE_STATE_REFUSED {
		t.Errorf("listed %v", list)
	}
	// A day, if nobody says.
	if _, err := mail.ListMessages(h.owner, &hostingv1.ListMessagesRequest{ProjectId: project}); err != nil || h.now.Sub(asked.GetListMessages().GetSince().AsTime()) != 24*time.Hour {
		t.Errorf("since %v, %v", asked, err)
	}
	asked = nil
	for _, req := range []*hostingv1.ListMessagesRequest{{ProjectId: "x"}, {ProjectId: uuid.NewString()}, {ProjectId: project, Search: strings.Repeat("x", 301)}} {
		if _, err := mail.ListMessages(h.owner, req); err == nil || asked != nil {
			t.Errorf("%v: %v, asked %v", req, err, asked)
		}
	}
	problem = nodes.ErrOffline
	if _, err := mail.ListMessages(h.owner, &hostingv1.ListMessagesRequest{ProjectId: project}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without its server: %v", err)
	}
	problem = nil

	answer = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListMailQueue{ListMailQueue: &agentv1.ListMailQueueResponse{Count: 700, Messages: []*agentv1.QueuedMessage{
		{Id: "A1", At: timestamppb.New(h.now), SizeBytes: 5, From: "a@example.com", To: []string{"x@far.example"}, Why: "timed out", Held: true},
	}}}}
	queue, err := servers.ListMailQueue(h.owner, &hostingv1.ListMailQueueRequest{NodeId: main.String()})
	if err != nil {
		t.Fatal(err)
	}
	if q := queue.GetMessages(); queue.GetCount() != 700 || len(q) != 1 || q[0].GetId() != "A1" || q[0].GetSizeBytes() != 5 || q[0].GetWhy() != "timed out" || !q[0].GetHeld() || q[0].GetTo()[0] != "x@far.example" {
		t.Errorf("the queue: %v", queue)
	}

	answer = &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ChangeMailQueue{ChangeMailQueue: &agentv1.ChangeMailQueueResponse{}}}
	change := func(req *hostingv1.ChangeMailQueueRequest) error {
		req.NodeId = main.String()
		asked = nil
		_, err := servers.ChangeMailQueue(h.owner, req)
		return err
	}
	for _, req := range []*hostingv1.ChangeMailQueueRequest{{Ids: []string{"A1"}}, {Ids: []string{"A1"}, TryNow: true, Delete: true}, {Delete: true}, {Delete: true, Ids: make([]string, 501)}} {
		if err := change(req); connect.CodeOf(err) != connect.CodeInvalidArgument || asked != nil {
			t.Errorf("%d messages: %v, asked %v", len(req.GetIds()), err, asked)
		}
	}
	if err := change(&hostingv1.ChangeMailQueueRequest{Ids: []string{"A1"}, TryNow: true}); err != nil || !asked.GetChangeMailQueue().GetTryNow() || asked.GetChangeMailQueue().GetDelete() {
		t.Errorf("tried: %v, %v", asked, err)
	}
	if err := change(&hostingv1.ChangeMailQueueRequest{Ids: []string{"A1", "B2"}, Delete: true}); err != nil || !asked.GetChangeMailQueue().GetDelete() || len(asked.GetChangeMailQueue().GetIds()) != 2 {
		t.Errorf("deleted: %v, %v", asked, err)
	}
	if d := h.auditDetails(audit.ActionQueuedMailDeleted, "node"); d["messages"] != "2" || d["name"] != "main" {
		t.Errorf("audited %v", d)
	}
}
