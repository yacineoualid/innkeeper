// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/mailreport"
)

const (
	// maxNamed is of how many addresses the names are looked up, and namesWithin for how
	// long.
	maxNamed    = 30
	namesWithin = 5 * time.Second
)

// readReports sums up what others reported about a domain. ik-mail keeps the reports.
func (m *mail) readReports(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	domain := req.GetReadMailReports().GetDomain()
	if !slices.ContainsFunc(m.desired(post.DomainKind), func(o *agentv1.DesiredObject) bool {
		return !o.GetDeleted() && domain != "" && o.GetMailDomain().GetName() == domain
	}) {
		return requestError(req, agentv1.AgentError_CODE_NOT_FOUND, "this domain has no mail here")
	}
	s, err := mailreport.Load(m.reportsDir, domain, m.now())
	if err != nil {
		return requestError(req, agentv1.AgentError_CODE_FAILED, "the reports cannot be read: "+err.Error())
	}
	out := &agentv1.ReadMailReportsResponse{Reporters: s.Reporters, Connections: s.Connections, ConnectionsFailed: s.Failed, Failures: s.Failures}
	if !s.Since.IsZero() {
		out.Since, out.Until = timestamppb.New(s.Since), timestamppb.New(s.Until)
	}
	host, _ := m.sendsAs()
	own := m.lists.sends(ctx, m.lists.dns(ctx), host)
	for _, r := range s.Rows {
		out.Sources = append(out.Sources, &agentv1.MailSource{Address: r.Address.String(), Own: slices.Contains(own, r.Address), Messages: r.Messages, Passed: r.Passed, Refused: r.Refused})
	}
	m.name(ctx, out.GetSources())
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadMailReports{ReadMailReports: out}}
}

// forgetReports deletes the reports about a domain that is no longer here.
func (m *mail) forgetReports(domain string, s mailserver.Settings) error {
	if m.reportsDir == "" || slices.ContainsFunc(s.Domains, func(o mailserver.Domain) bool { return o.Name == domain }) {
		return nil
	}
	if name, _ := zone.CheckDomain(domain); name == domain && name != "" { // any other never had one
		return mailreport.Forget(m.reportsDir, domain)
	}
	return nil
}

// name adds the names that addresses have in the DNS, as far as it answers soon.
func (m *mail) name(ctx context.Context, sources []*agentv1.MailSource) {
	ctx, cancel := context.WithTimeout(ctx, namesWithin)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range sources[:min(len(sources), maxNamed)] {
		wg.Go(func() {
			names, err := m.names(ctx, s.GetAddress())
			none := (*net.DNSError)(nil)
			if err != nil && !errors.As(err, &none) || len(names) == 0 {
				return
			}
			s.Name = shorten(strings.TrimSuffix(names[0], "."), 255)
		})
	}
	wg.Wait()
}
