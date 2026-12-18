// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// EdgeClient is the part of the edge's control API the agent uses;
// *edgeapi.Client is one.
type EdgeClient interface {
	PutSettings(ctx context.Context, s edgeapi.Settings) error
	Status(ctx context.Context) (edgeapi.Status, error)
	Certificates(ctx context.Context) ([]edgeapi.Certificate, error)
}

// maxReportCertificates is how many certificates an edge report lists.
const maxReportCertificates = 100

// edge gives innkeeper-edge its settings (ADR-0006), through its control
// socket, and reports what it has. The edge saves the settings and reloads
// in place, so applying the same settings again changes nothing; each
// resync refreshes the report.
type edge struct {
	client EdgeClient
}

// newEdge returns the reconciler for a real server.
func newEdge() *edge { return &edge{client: edgeapi.NewClient(edgeapi.DefaultSocket)} }

// NewEdge returns the edge's reconciler with another client, for tests that
// run an agent without innkeeper-edge.
func NewEdge(client EdgeClient) Reconciler { return &edge{client: client} }

func (e *edge) Apply(ctx context.Context, obj *agentv1.DesiredObject) Result {
	spec := obj.GetEdge()
	if spec == nil {
		return failed("BadSpec", "the object has no edge spec")
	}
	s := edgeapi.Settings{ACMEEmail: spec.GetAcmeEmail()}
	if err := s.Check(); err != nil {
		return failed("BadSpec", err.Error())
	}
	err := e.client.PutSettings(ctx, s)
	switch {
	case errors.Is(err, edgeapi.ErrNotRunning):
		return failed("EdgeNotRunning", "innkeeper-edge does not answer on "+edgeapi.DefaultSocket+
			": install the innkeeper-edge package, or see systemctl status innkeeper-edge")
	case err != nil:
		return failed("EdgeRefused", err.Error())
	}
	res := ready()
	if s.ACMEEmail == "" {
		res = degraded("NoContactEmail", "the edge gets no certificates until setup has a contact email for certificates")
	}
	res.Edge = e.report(ctx)
	return res
}

// report asks the edge what it has; nil if it cannot say, which leaves the
// state as it is.
func (e *edge) report(ctx context.Context) *agentv1.EdgeReport {
	st, err := e.client.Status(ctx)
	if err != nil {
		return nil
	}
	certs, err := e.client.Certificates(ctx)
	if err != nil {
		return nil
	}
	r := &agentv1.EdgeReport{
		Hosts:             int32(min(st.Hosts, 1<<31-1)), //nolint:gosec // capped above
		Issuing:           st.Issuing,
		CertificatesTotal: int32(min(len(certs), 1<<31-1)), //nolint:gosec // capped above
	}
	for _, c := range certs[:min(len(certs), maxReportCertificates)] {
		r.Certificates = append(r.Certificates, &nodev1.EdgeCertificate{
			Host: c.Host, Issuer: c.Issuer, NotAfter: timestamppb.New(c.NotAfter),
		})
	}
	return r
}

// Delete leaves the edge as it is: the node no longer has the edge role,
// and removing the package is the administrator's choice.
func (*edge) Delete(context.Context, *agentv1.DesiredObject) Result { return deleted() }
