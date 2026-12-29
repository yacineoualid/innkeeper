// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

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
	// Challenges are the DNS records that the certificate authority wants to see.
	Challenges(ctx context.Context) ([]edgeapi.Challenge, error)
}

// maxReportCertificates is how many certificates an edge report lists.
const maxReportCertificates = 100

// certificateLook is how often the agent looks whether the edge has another
// certificate: people wait for one after they add a domain.
const certificateLook = 5 * time.Second

// edge gives innkeeper-edge its settings (ADR-0006), through its control
// socket, and reports what it has. The edge saves the settings and reloads
// in place, so applying the same settings again changes nothing; each
// resync refreshes the report, and so does a new certificate.
type edge struct {
	client  EdgeClient
	requeue func(kind, id string)

	mu sync.Mutex
	// id is the object's, reported the certificates of the last report, and
	// wanted its challenges.
	id       string
	reported []edgeapi.Certificate
	wanted   []edgeapi.Challenge
}

func (e *edge) useRequeue(requeue func(kind, id string)) { e.requeue = requeue }

func (e *edge) background(ctx context.Context) {
	for {
		if sleep(ctx, certificateLook); ctx.Err() != nil {
			return
		}
		e.look(ctx)
	}
}

// look has the edge reported again if its certificates are not those of the
// last report, or if the certificate authority wants to see other records.
func (e *edge) look(ctx context.Context) {
	e.mu.Lock()
	id, reported, wanted := e.id, e.reported, e.wanted
	e.mu.Unlock()
	if id == "" || e.requeue == nil {
		return
	}
	certs, err := e.client.Certificates(ctx)
	if err != nil {
		return
	}
	challenges, err := e.client.Challenges(ctx)
	if err == nil && (!slices.EqualFunc(certs, reported, sameCertificate) || !slices.Equal(challenges, wanted)) {
		e.requeue(edgeapi.Kind, id)
	}
}

func sameCertificate(a, b edgeapi.Certificate) bool {
	return a.Host == b.Host && a.Issuer == b.Issuer && a.NotAfter.Equal(b.NotAfter)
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
	s := edgeapi.Settings{ACMEEmail: spec.GetAcmeEmail(), Wildcards: spec.GetWildcards(), Names: spec.GetNames(), StatusURL: spec.GetStatusUrl(), Panels: spec.GetPanels()}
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
	res.Edge = e.report(ctx, obj.GetId())
	return res
}

// report asks the edge what it has; nil if it cannot say, which leaves the
// state as it is.
func (e *edge) report(ctx context.Context, id string) *agentv1.EdgeReport {
	st, err := e.client.Status(ctx)
	if err != nil {
		return nil
	}
	certs, err := e.client.Certificates(ctx)
	if err != nil {
		return nil
	}
	challenges, err := e.client.Challenges(ctx)
	if err != nil {
		return nil
	}
	e.mu.Lock()
	e.id, e.reported, e.wanted = id, certs, challenges
	e.mu.Unlock()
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
	for _, c := range challenges {
		r.Challenges = append(r.Challenges, &agentv1.DnsChallenge{Name: c.Name, Value: c.Value})
	}
	return r
}

// Delete leaves the edge as it is: the node no longer has the edge role,
// and removing the package is the administrator's choice.
func (e *edge) Delete(context.Context, *agentv1.DesiredObject) Result {
	e.mu.Lock()
	e.id = ""
	e.mu.Unlock()
	return deleted()
}
