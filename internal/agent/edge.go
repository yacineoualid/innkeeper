// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// EdgeClient is the part of the edge's control API the agent uses;
// *edgeapi.Client is one.
type EdgeClient interface {
	PutSettings(ctx context.Context, s edgeapi.Settings) error
}

// edge gives innkeeper-edge its settings (ADR-0006), through its control
// socket. The edge saves them and reloads in place, so applying the same
// settings again changes nothing.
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
	case s.ACMEEmail == "":
		return degraded("NoContactEmail", "the edge gets no certificates until setup has a contact email for certificates")
	}
	return ready()
}

// Delete leaves the edge as it is: the node no longer has the edge role,
// and removing the package is the administrator's choice.
func (*edge) Delete(context.Context, *agentv1.DesiredObject) Result { return deleted() }
