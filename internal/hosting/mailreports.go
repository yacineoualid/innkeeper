// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// reportsBefore is for how long there have to be reports before a domain has others
	// refuse fakes: what sends once a week is seen then.
	reportsBefore = 14 * 24 * time.Hour
	// ownMayFail is how many of the own server's messages may fail to prove where they
	// are from, of a hundred. Some always do, as others change them on their way.
	ownMayFail = 2
)

// GetMailReports says what other providers reported about a domain. Its server has the
// reports.
func (h mailHandler) GetMailReports(ctx context.Context, req *hostingv1.GetMailReportsRequest) (*hostingv1.GetMailReportsResponse, error) {
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	q := h.s.store.Queries()
	d, err := q.GetMailDomain(ctx, id)
	if store.IsNotFound(err) || err == nil && d.RemovedAt != nil {
		return nil, errNoMailDomain
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain with mail", err)
	}
	node, err := q.NodeOfMailDomain(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain's server", err)
	}
	filter, err := q.LooksForSpam(ctx, node)
	if err != nil {
		return nil, h.s.fail(ctx, "read a mail server's settings", err)
	}
	relay, err := setup.RelayOfProjects(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the relay's settings", err)
	}
	resp, err := h.s.ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadMailReports{ReadMailReports: &agentv1.ReadMailReportsRequest{Domain: d.Name}}}, 20*time.Second)
	if err := h.s.askError(ctx, "ask a server for a domain's reports", resp, err); err != nil {
		return nil, err
	}
	r := resp.GetReadMailReports()
	out := &hostingv1.GetMailReportsResponse{
		Since: r.GetSince(), Until: r.GetUntil(), Reporters: r.GetReporters(), RefuseFakes: d.RefuseFakes,
		Connections: r.GetConnections(), ConnectionsFailed: r.GetConnectionsFailed(), Failures: r.GetFailures(),
	}
	for _, s := range r.GetSources() {
		out.Sources = append(out.Sources, &hostingv1.MailSource{Address: s.GetAddress(), Name: s.GetName(), Own: s.GetOwn(), Messages: s.GetMessages(), Passed: s.GetPassed(), Refused: s.GetRefused()})
	}
	lookup, cancel := context.WithTimeout(ctx, mailRecordsWithin)
	defer cancel()
	texts, _ := h.s.cfg.MX.LookupTXT(lookup, "_dmarc."+d.Name)
	if i := slices.IndexFunc(texts, post.IsDMARC); i >= 0 {
		out.Record, out.ReportsHere = texts[i], post.ReportsHere(texts[i], d.Name)
	}
	out.Advice = fakesAdvice(out, filter, relay != nil, h.s.cfg.Now())
	return out, nil
}

// fakesAdvice says whether a domain can have others refuse fakes. If its mail goes out by
// a relay, the relay's servers are taken for the own one: those that could prove where
// messages are from at all.
func fakesAdvice(r *hostingv1.GetMailReportsResponse, filter, relay bool, now time.Time) hostingv1.FakesAdvice {
	var own, failed uint64
	for _, s := range r.GetSources() {
		if s.GetOwn() || relay && s.GetPassed() > 0 {
			own += s.GetMessages()
			failed += s.GetMessages() - min(s.GetPassed(), s.GetMessages())
		}
	}
	switch {
	case r.GetRefuseFakes() && failed*100 > own*ownMayFail:
		return hostingv1.FakesAdvice_FAKES_ADVICE_OWN_FAIL
	case r.GetRefuseFakes():
		return hostingv1.FakesAdvice_FAKES_ADVICE_DONE
	case !filter:
		return hostingv1.FakesAdvice_FAKES_ADVICE_NO_FILTER
	case len(r.GetSources()) == 0:
		return hostingv1.FakesAdvice_FAKES_ADVICE_NO_REPORTS
	case failed*100 > own*ownMayFail:
		return hostingv1.FakesAdvice_FAKES_ADVICE_OWN_FAIL
	case own == 0 || now.Sub(r.GetSince().AsTime()) < reportsBefore:
		return hostingv1.FakesAdvice_FAKES_ADVICE_WAIT
	}
	return hostingv1.FakesAdvice_FAKES_ADVICE_READY
}

// SetMailFakes says what others are asked to do with messages that only claim to be
// from a domain. It is in the domain's DMARC record.
func (h mailHandler) SetMailFakes(ctx context.Context, req *hostingv1.SetMailFakesRequest) (*hostingv1.SetMailFakesResponse, error) {
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	err = h.change(ctx, "say what others do with fakes of a domain", id, func(c mailChange) (audit.Event, error) {
		if c.domain.RefuseFakes == req.GetRefuse() {
			return audit.Event{}, nil
		}
		return audit.Event{Action: audit.ActionMailDomainChanged, Details: map[string]string{"refuse_fakes": strconv.FormatBool(req.GetRefuse())}},
			c.q.SetMailFakes(ctx, db.SetMailFakesParams{ID: id, Refuse: req.GetRefuse(), Now: c.now})
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetMailFakesResponse{}, nil
}
