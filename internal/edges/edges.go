// SPDX-License-Identifier: AGPL-3.0-only

// Package edges places the settings of each server's edge in its desired
// state (ADR-0006, ADR-0013). Every server with the edge role has one
// object of kind "edge", whose ID is the server's, holding the contact
// email for certificate authorities from setup. Its agent hands it to
// innkeeper-edge and reports back.
//
// The object is brought up to date when setup's answers change (an event)
// and whenever the server's agent connects, so a new server, or one that
// missed a change, gets it too.
package edges

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/answers"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Kind is the kind of the edge's object.
const Kind = edgeapi.Kind

// role is the name of the edge role in the database.
const role = "edge"

// Notifier wakes a node's stream; *nodes.Service is one.
type Notifier interface {
	Notify(nodeID uuid.UUID)
}

// Service keeps the edges' settings in the servers' desired state.
type Service struct {
	store  *store.Store
	notify Notifier
	status func(ctx context.Context, q *db.Queries) (string, error)
	log    *slog.Logger
}

// New returns the service. notify may be nil where no stream runs, such as
// a command that only publishes events, and status, which says where the
// host's status page is, where there is none.
func New(st *store.Store, notify Notifier, status func(ctx context.Context, q *db.Queries) (string, error), log *slog.Logger) *Service {
	return &Service{store: st, notify: notify, status: status, log: log}
}

// Register makes nodeSvc bring a node's edge object up to date each time
// the node connects. Call it before the agent listener starts.
func (s *Service) Register(nodeSvc *nodes.Service) { nodeSvc.OnConnect(s.Sync) }

// Subscribers returns the job that updates every edge when setup's answers change,
// or when a site may have another name for all below a domain.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{
		Name: "edges-sync", Types: []string{setup.EventChanged, hosting.EventSiteChanged, hosting.EventZoneLeads, hosting.EventMailChanged, hosting.EventFTPChanged, hosting.EventNewSitesChanged, answers.EventStatusMoved, brands.EventChanged}, Handle: s.syncAll,
	}}
}

func (s *Service) syncAll(ctx context.Context, _ jobs.Event) error {
	return s.SyncAll(ctx)
}

// SyncAll brings the edge object of every server up to date.
func (s *Service) SyncAll(ctx context.Context) error {
	servers, err := s.store.Queries().ListNodes(ctx, false)
	if err != nil {
		return fmt.Errorf("list servers: %w", err)
	}
	for _, n := range servers {
		if err := s.Sync(ctx, n.ID); err != nil {
			return err
		}
	}
	return nil
}

// Sync brings a server's edge object up to date: placed with the current
// settings if the server has the edge role, taken off if it lost it. It
// changes nothing if the object is already right, and wakes the server's
// stream if it did change.
func (s *Service) Sync(ctx context.Context, nodeID uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, nodeID)
		if err != nil || removed {
			return err
		}
		n, err := q.GetNode(ctx, nodeID)
		if err != nil {
			return fmt.Errorf("read server %s: %w", nodeID, err)
		}
		email, err := setup.ACMEEmail(ctx, q)
		if err != nil {
			return err
		}
		spec := &agentv1.EdgeSpec{AcmeEmail: email}
		wildcards, err := q.WildcardsOnNode(ctx, nodeID)
		if err != nil {
			return err
		}
		for _, w := range wildcards {
			spec.Wildcards = append(spec.Wildcards, w.Name)
		}
		mail, err := hosting.MailHost(ctx, q, nodeID)
		if err != nil {
			return err
		}
		if mail == "" { // it is the same name
			if mail, err = hosting.FTPHost(ctx, q, nodeID); err != nil {
				return err
			}
		}
		if mail != "" {
			spec.Names = []string{mail}
		}
		if s.status != nil {
			if spec.StatusUrl, err = s.status(ctx, q); err != nil {
				return fmt.Errorf("see where the status page is: %w", err)
			}
		}
		if spec.Panels, err = q.BrandHosts(ctx); err != nil {
			return err
		}
		want := &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Edge{Edge: spec}}
		changed, err = put(ctx, q, nodeID, slices.Contains(n.Roles, role), want)
		return err
	})
	if err != nil {
		return fmt.Errorf("update the edge of server %s: %w", nodeID, err)
	}
	if changed {
		s.log.InfoContext(ctx, "edge settings placed", "node", nodeID)
		if s.notify != nil {
			s.notify.Notify(nodeID)
		}
	}
	return nil
}

// put writes the node's edge object, or its tombstone when the node has no
// edge, if that differs from what the node has. q's transaction holds the
// node's lock.
func put(ctx context.Context, q *db.Queries, nodeID uuid.UUID, hasEdge bool, want *agentv1.DesiredObject) (bool, error) {
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: nodeID, Kind: Kind, ObjectID: nodeID})
	placed := err == nil
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return false, err
	}
	obj := nodes.Object{Kind: Kind, ID: nodeID, Generation: 1, Spec: want}
	if placed {
		obj.Generation = row.Generation + 1
		have := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, have); err != nil {
			return false, fmt.Errorf("decode the edge spec of server %s: %w", nodeID, err)
		}
		switch {
		case hasEdge && !row.Deleted && proto.Equal(have, want):
			return false, nil
		case !hasEdge && row.Deleted:
			return false, nil
		case !hasEdge:
			obj.Deleted, obj.Spec = true, have
		}
	} else if !hasEdge {
		return false, nil
	}
	return nodes.Put(ctx, q, nodeID, obj)
}
