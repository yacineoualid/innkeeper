// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
)

func TestMailReports(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	project := h.mustCreate("shop", main.String()).GetId()
	mail := h.withMail()
	d := must[*hostingv1.AddMailDomainResponse](h)(mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "example.com"})).GetDomain()
	dns := h.svc.cfg.MX.(mailRecords) //nolint:forcetypeassert // set by withMail

	report := &agentv1.ReadMailReportsResponse{}
	h.svc.ask = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if node != main || req.GetReadMailReports().GetDomain() != "example.com" {
			t.Errorf("%s was asked %v", node, req)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadMailReports{ReadMailReports: report}}, nil
	}
	get := func() *hostingv1.GetMailReportsResponse {
		t.Helper()
		return must[*hostingv1.GetMailReportsResponse](h)(mail.GetMailReports(h.owner, &hostingv1.GetMailReportsRequest{DomainId: d.GetId()}))
	}
	if r := get(); r.GetAdvice() != hostingv1.FakesAdvice_FAKES_ADVICE_NO_REPORTS || r.GetSince() != nil || r.GetRecord() != "" {
		t.Errorf("without any: %v", r)
	}
	dns["_dmarc.example.com TXT"] = "x | v=DMARC1; p=none; rua=mailto:mail-reports@example.com"
	report = &agentv1.ReadMailReportsResponse{
		Since: timestamppb.New(h.now.Add(-20 * 24 * time.Hour)), Until: timestamppb.New(h.now), Reporters: []string{"google.com"}, Connections: 5, ConnectionsFailed: 1, Failures: []string{"why"},
		Sources: []*agentv1.MailSource{{Address: "198.51.100.9", Name: "far.example", Messages: 30, Refused: 2}, {Address: "192.0.2.10", Own: true, Messages: 10, Passed: 10}},
	}
	r := get()
	if s := r.GetSources(); r.GetAdvice() != hostingv1.FakesAdvice_FAKES_ADVICE_READY || len(s) != 2 || s[0].GetName() != "far.example" || s[0].GetRefused() != 2 || !s[1].GetOwn() || s[1].GetPassed() != 10 ||
		r.GetReporters()[0] != "google.com" || r.GetConnections() != 5 || r.GetConnectionsFailed() != 1 || r.GetFailures()[0] != "why" || !r.GetReportsHere() || r.GetRecord() != "v=DMARC1; p=none; rua=mailto:mail-reports@example.com" {
		t.Errorf("reports: %v", r)
	}
	if _, err := mail.SetMailFakes(h.owner, &hostingv1.SetMailFakesRequest{DomainId: d.GetId(), Refuse: true}); err != nil {
		t.Fatal(err)
	}
	if r := get(); !r.GetRefuseFakes() || r.GetAdvice() != hostingv1.FakesAdvice_FAKES_ADVICE_DONE {
		t.Errorf("once fakes are refused: %v", r)
	}
	for _, id := range []string{"x", uuid.NewString()} {
		if _, err := mail.GetMailReports(h.owner, &hostingv1.GetMailReportsRequest{DomainId: id}); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("a domain that is not there: %v", err)
		}
	}
}

func TestFakesAdvice(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	own := func(messages, passed uint64) *hostingv1.MailSource {
		return &hostingv1.MailSource{Own: true, Messages: messages, Passed: passed}
	}
	far := &hostingv1.MailSource{Messages: 1000}
	for name, tc := range map[string]struct {
		days    int
		sources []*hostingv1.MailSource
		off     bool
		relay   bool
		done    bool
		want    hostingv1.FakesAdvice
	}{
		"no filter":                       {off: true, want: hostingv1.FakesAdvice_FAKES_ADVICE_NO_FILTER},
		"none":                            {want: hostingv1.FakesAdvice_FAKES_ADVICE_NO_REPORTS},
		"too soon":                        {days: 13, sources: []*hostingv1.MailSource{own(5, 5)}, want: hostingv1.FakesAdvice_FAKES_ADVICE_WAIT},
		"nothing of its own":              {days: 20, sources: []*hostingv1.MailSource{far}, want: hostingv1.FakesAdvice_FAKES_ADVICE_WAIT},
		"its own fail":                    {days: 3, sources: []*hostingv1.MailSource{own(50, 48)}, want: hostingv1.FakesAdvice_FAKES_ADVICE_OWN_FAIL},
		"ready, with a few that failed":   {days: 15, sources: []*hostingv1.MailSource{far, own(100, 98)}, want: hostingv1.FakesAdvice_FAKES_ADVICE_READY},
		"by a relay":                      {days: 15, relay: true, sources: []*hostingv1.MailSource{far, {Messages: 10, Passed: 10}}, want: hostingv1.FakesAdvice_FAKES_ADVICE_READY},
		"done":                            {done: true, want: hostingv1.FakesAdvice_FAKES_ADVICE_DONE},
		"done, and its own are refused":   {done: true, sources: []*hostingv1.MailSource{own(10, 5)}, want: hostingv1.FakesAdvice_FAKES_ADVICE_OWN_FAIL},
		"more passed than there were (?)": {days: 15, sources: []*hostingv1.MailSource{own(5, 9)}, want: hostingv1.FakesAdvice_FAKES_ADVICE_READY},
	} {
		r := &hostingv1.GetMailReportsResponse{Sources: tc.sources, RefuseFakes: tc.done, Since: timestamppb.New(now.Add(-time.Duration(tc.days) * 24 * time.Hour))}
		if got := fakesAdvice(r, !tc.off, tc.relay, now); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
