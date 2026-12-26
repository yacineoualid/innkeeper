// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// virusScannerKind is the kind of ClamAV's object, whose ID is the server's. It is there
	// where somebody turned it on (ADR-0041, decision 6).
	virusScannerKind = "virus_scanner"
	// scannerMemory is what a server needs for it: 4 GB, of which its system takes a part.
	scannerMemory = 3500 << 20
)

func (h fileCheckHandler) server(ctx context.Context, rawID string) (db.Node, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return db.Node{}, connect.NewError(connect.CodeInvalidArgument, "a server ID is required")
	}
	n, err := h.s.store.Queries().GetNode(ctx, id)
	if store.IsNotFound(err) || err == nil && n.RemovedAt != nil {
		return db.Node{}, connect.NewError(connect.CodeNotFound, "no server has this ID, or it was removed")
	}
	if err != nil {
		return db.Node{}, h.s.fail(ctx, "read the server", err)
	}
	return n, nil
}

func canScan(n db.Node) bool {
	facts := &nodev1.NodeFacts{}
	return (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(n.Facts, facts) == nil && facts.GetMemoryBytes() >= scannerMemory
}

// GetVirusScanner says whether ClamAV looks at the files of a server's projects.
func (h fileCheckHandler) GetVirusScanner(ctx context.Context, req *hostingv1.GetVirusScannerRequest) (*hostingv1.GetVirusScannerResponse, error) {
	n, err := h.server(ctx, req.GetNodeId())
	if err != nil {
		return nil, err
	}
	out := &hostingv1.GetVirusScannerResponse{Possible: canScan(n)}
	row, err := h.s.store.Queries().GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: n.ID, Kind: virusScannerKind, ObjectID: n.ID})
	if store.IsNotFound(err) || err == nil && row.Deleted {
		return out, nil
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read whether a server looks for viruses", err)
	}
	r := &agentv1.VirusScannerReport{}
	if err := proto.Unmarshal(row.Report, r); err != nil {
		return nil, h.s.fail(ctx, "read what a server says about viruses", err)
	}
	out.On, out.SignaturesAt = true, r.GetSignaturesAt()
	switch {
	case row.ObservedGeneration < row.Generation || row.State == "":
		out.Applying = true
	case row.Reason == "UnknownKind":
		out.Problem = "The server's agent is older than the control plane: update innkeeper-agent there."
	case row.State != "ready":
		out.Problem = row.Message
	}
	return out, nil
}

// SetVirusScanner turns ClamAV on or off for a server.
func (h fileCheckHandler) SetVirusScanner(ctx context.Context, req *hostingv1.SetVirusScannerRequest) (*hostingv1.SetVirusScannerResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	n, err := h.server(ctx, req.GetNodeId())
	if err != nil {
		return nil, err
	}
	if req.GetOn() && !canScan(n) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "ClamAV needs a gigabyte of memory for its signatures, and is there for servers with 4 GB and more")
	}
	ip, changed := auth.PeerAddr(ctx), false
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, n.ID)
		if err != nil {
			return err
		}
		if removed {
			return connect.NewError(connect.CodeNotFound, "this server was removed")
		}
		var want *agentv1.DesiredObject
		if req.GetOn() {
			want = &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_VirusScanner{VirusScanner: &agentv1.VirusScannerSpec{On: true}}}
		}
		if changed, err = h.s.putObject(ctx, q, n.ID, virusScannerKind, n.ID, 1, want); err != nil || !changed {
			return err
		}
		_, err = audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: audit.ActionVirusScannerChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "node", TargetID: n.ID.String(),
			Details: map[string]string{"name": n.Name, "on": strconv.FormatBool(req.GetOn())},
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "change whether a server looks for viruses", err)
	}
	if changed {
		h.s.nodes.Notify(n.ID)
	}
	return &hostingv1.SetVirusScannerResponse{}, nil
}
