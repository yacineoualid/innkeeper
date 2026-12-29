// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Desired state per node (ADR-0013). Each object placed on a node has a row
// in node_objects holding a snapshot of its spec. Every change to a node's
// rows takes the next value of the node's revision while holding the node's
// row lock, so one node's revisions follow commit order and the stream can
// send "every row after revision N" without missing one.

// KindAccount is the kind of hosting accounts.
const KindAccount = account.Kind

// batchSize is how many objects go in one DesiredState message.
const batchSize = 100

// Limits on what a node may report about an object.
const (
	maxReason  = 64
	maxMessage = 1000
	// maxReport is the largest report kept, encoded; a larger one is
	// dropped rather than stored.
	maxReport = 256 << 10
)

// ErrNodeRemoved is returned when an object is placed on a removed node.
var ErrNodeRemoved = errors.New("the server was removed")

// Object is the desired state of one object on a node.
type Object struct {
	Kind string
	ID   uuid.UUID
	// Generation goes up on every change to the spec, removal included.
	Generation int64
	// Deleted takes the object off the node; Spec is then its last spec.
	Deleted bool
	// Spec holds the kind's spec in its oneof; its other fields are not
	// used.
	Spec *agentv1.DesiredObject
}

// DeletedFunc runs when a node reports that it removed an object that was
// taken off it, in the same transaction that clears the tombstone.
type DeletedFunc func(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error

// LockNode locks a node's row until q's transaction ends. Every change to a
// node's desired state takes this lock before any other, so two changes to
// one node never deadlock. removed reports whether the node was removed.
func LockNode(ctx context.Context, q *db.Queries, id uuid.UUID) (removed bool, err error) {
	at, err := q.LockNode(ctx, id)
	if err != nil {
		return false, fmt.Errorf("lock node %s: %w", id, err)
	}
	return at != nil, nil
}

// Placed reports whether the node has a row for the object, a tombstone
// included.
func Placed(ctx context.Context, q *db.Queries, nodeID uuid.UUID, kind string, id uuid.UUID) (bool, error) {
	_, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: nodeID, Kind: kind, ObjectID: id})
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// Put records obj as the node's desired state for it, in q's transaction,
// which must hold the node's lock (LockNode). It writes only when obj is
// newer than what the node has, so a repeated or late call changes nothing;
// changed reports whether it wrote. Call Notify after the commit.
func Put(ctx context.Context, q *db.Queries, nodeID uuid.UUID, obj Object) (changed bool, err error) {
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: nodeID, Kind: obj.Kind, ObjectID: obj.ID})
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return false, err
	case row.Generation >= obj.Generation:
		return false, nil
	}
	spec, err := proto.Marshal(&agentv1.DesiredObject{Spec: obj.Spec.GetSpec()})
	if err != nil {
		return false, fmt.Errorf("encode the %s spec: %w", obj.Kind, err)
	}
	rev, err := q.NextNodeRevision(ctx, nodeID)
	if store.IsNotFound(err) {
		return false, ErrNodeRemoved
	}
	if err != nil {
		return false, err
	}
	err = q.PutNodeObject(ctx, db.PutNodeObjectParams{
		NodeID:     nodeID,
		Kind:       obj.Kind,
		ObjectID:   obj.ID,
		Generation: obj.Generation,
		Spec:       spec,
		Revision:   rev,
		Deleted:    obj.Deleted,
	})
	return err == nil, err
}

// Notify wakes the node's stream, if this process holds it, to send what
// changed. A node whose stream is elsewhere finds out at its next
// heartbeat.
func (s *Service) Notify(nodeID uuid.UUID) { s.conns.wake(nodeID) }

// OnDeleted registers what to do when a node confirms that it removed an
// object of a kind. Call it before the agent listener starts.
func (s *Service) OnDeleted(kind string, fn DeletedFunc) {
	if s.deleted == nil {
		s.deleted = map[string]DeletedFunc{}
	}
	s.deleted[kind] = fn
}

// ReadyFunc runs when a node reports that an object is ready as it is asked
// for now, in the same transaction that records the report. It may run again
// for the same object, so it must be idempotent. The node's lock is held.
type ReadyFunc func(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error

// OnReady registers what to do when a node reports an object of a kind
// ready. Call it before the agent listener starts.
func (s *Service) OnReady(kind string, fn ReadyFunc) {
	if s.ready == nil {
		s.ready = map[string]ReadyFunc{}
	}
	s.ready[kind] = fn
}

// ConnectFunc brings objects that derive from a node's settings up to date
// in its desired state, such as its edge's settings. It must be idempotent.
type ConnectFunc func(ctx context.Context, nodeID uuid.UUID) error

// OnConnect registers fn to run each time a node's stream opens, before the
// node's desired state is sent: so a new node, or one that missed a change,
// gets what derives from its roles and the installation's settings. Call it
// before the agent listener starts.
func (s *Service) OnConnect(fn ConnectFunc) { s.onConnect = append(s.onConnect, fn) }

// MetricsFunc keeps what a node measured (ADR-0029).
type MetricsFunc func(ctx context.Context, node uuid.UUID, r *agentv1.MetricsReport) error

// OnMetrics registers what to do with what nodes measure. Call it before the
// agent listener starts.
func (s *Service) OnMetrics(fn MetricsFunc) { s.metrics = fn }

// SignInsFunc is told what came of attempts to sign in to a node over SSH
// (ADR-0029).
type SignInsFunc func(ctx context.Context, node uuid.UUID, r *agentv1.SignInReport) error

// OnSignIns registers who is told. Call it before the service serves.
func (s *Service) OnSignIns(fn SignInsFunc) { s.signIns = fn }

// OnWrongToken registers who is told of the address of a caller whose join token
// is wrong. Call it before the service serves.
func (s *Service) OnWrongToken(fn func(ctx context.Context, addr netip.Addr)) { s.wrongToken = fn }

// syncer sends a node's desired state on its stream.
type syncer struct {
	s    *Service
	node uuid.UUID
	// sent is the revision the agent has once it applies what was sent.
	sent int64
}

// catchUp sends what the agent lacks after its revision: a reset if it
// cannot catch up from there (ADR-0013). The last message says synced.
func (y *syncer) catchUp(ctx context.Context, stream sender, agentRevision int64) error {
	revs, err := y.s.store.Queries().GetNodeRevisions(ctx, y.node)
	if err != nil {
		return fmt.Errorf("read node revisions: %w", err)
	}
	// Our database was put back from a backup. What the agent has beyond it may
	// be newer, such as a project: that must not go. If that was done with
	// `innkeeper-core restore`, all revisions from before are lower than ours.
	older := agentRevision > 0 && agentRevision < revs.RestoredRevision
	if older {
		y.s.log.InfoContext(ctx, "a server starts over, as the database was put back from a backup; "+
			"what the database does not know stays on the server, but is no longer managed", "node", y.node, "server_revision", agentRevision)
	} else if agentRevision > revs.DesiredRevision {
		older = true
		y.s.log.WarnContext(ctx, "a server has a newer state than the database, which was probably put back from a backup; "+
			"what the database does not know stays on the server, but is no longer managed", "node", y.node, "server_revision", agentRevision, "revision", revs.DesiredRevision)
		// New projects must not get the numbers of those that stay. There are
		// no more of them than revisions that we do not know.
		if err := y.s.store.Queries().SkipAccountUIDs(ctx, min(agentRevision-revs.DesiredRevision, maxSkipped)); err != nil {
			return fmt.Errorf("skip user IDs: %w", err)
		}
	}
	reset := agentRevision == 0 || older || agentRevision < revs.CompactedRevision
	if reset {
		y.sent = 0
	} else {
		y.sent = agentRevision
		if err := y.resendTombstones(ctx, stream); err != nil {
			return err
		}
	}
	return y.send(ctx, stream, revs.DesiredRevision, sending{reset: reset, keepOthers: older, always: true})
}

// resendTombstones sends again the tombstones up to the agent's revision
// that it has not confirmed. If a confirmation was lost, the agent removes
// the object again (nothing is left to do) and confirms (ADR-0013).
func (y *syncer) resendTombstones(ctx context.Context, stream sender) error {
	q := y.s.store.Queries()
	after := int64(0)
	for {
		rows, err := q.OpenTombstones(ctx, db.OpenTombstonesParams{NodeID: y.node, After: after, Upto: y.sent, MaxRows: batchSize})
		if err != nil {
			return fmt.Errorf("read tombstones: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		msg := &agentv1.DesiredState{Revision: y.sent}
		for _, r := range rows {
			o, err := y.s.desiredObject(r)
			if err != nil {
				return err
			}
			msg.Objects = append(msg.Objects, o)
			after = r.Revision
		}
		if err := stream.Send(&agentv1.ConnectResponse{Message: &agentv1.ConnectResponse_DesiredState{DesiredState: msg}}); err != nil {
			return err
		}
		if len(rows) < batchSize {
			return nil
		}
	}
}

// update sends what changed since the last message, if anything did.
func (y *syncer) update(ctx context.Context, stream sender) error {
	revs, err := y.s.store.Queries().GetNodeRevisions(ctx, y.node)
	if err != nil {
		return fmt.Errorf("read node revisions: %w", err)
	}
	return y.send(ctx, stream, revs.DesiredRevision, sending{})
}

type sender interface {
	Send(*agentv1.ConnectResponse) error
}

// maxSkipped is how many user IDs are skipped at most, of a hundred thousand.
const maxSkipped = 1000

// sending says how to send rows.
type sending struct {
	// reset has the agent replace what it has. With keepOthers, what we do not
	// name stays on the server.
	reset, keepOthers bool
	// always sends an empty last batch too, to say synced.
	always bool
}

// send sends the rows after y.sent in batches. Every row up to current is
// committed (the revision is raised in the same transaction as the row is
// written), so after the last batch the agent is at current or later.
func (y *syncer) send(ctx context.Context, stream sender, current int64, how sending) error {
	q := y.s.store.Queries()
	first := true
	for {
		rows, err := q.NodeObjectsAfter(ctx, db.NodeObjectsAfterParams{
			NodeID:   y.node,
			After:    y.sent,
			LiveOnly: how.reset,
			MaxRows:  batchSize,
		})
		if err != nil {
			return fmt.Errorf("read desired state: %w", err)
		}
		last := len(rows) < batchSize
		msg := &agentv1.DesiredState{Replace: how.reset && first, KeepOthers: how.keepOthers && first, Revision: y.sent, Synced: last}
		for _, r := range rows {
			o, err := y.s.desiredObject(r)
			if err != nil {
				return err
			}
			msg.Objects = append(msg.Objects, o)
			msg.Revision = max(msg.Revision, r.Revision)
		}
		if last {
			msg.Revision = max(msg.Revision, current)
		}
		if len(msg.Objects) == 0 && msg.Revision == y.sent && !how.always && (!how.reset || !first) {
			return nil
		}
		if err := stream.Send(&agentv1.ConnectResponse{Message: &agentv1.ConnectResponse_DesiredState{DesiredState: msg}}); err != nil {
			return err
		}
		y.sent = msg.Revision
		first = false
		if last {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// desiredObject turns a row into the message the agent gets. The secrets
// of a live object are opened on the way: the stored desired state holds
// them sealed (ADR-0025, decision 6). A tombstone's stay sealed, as the
// agent needs none of them to remove the object.
func (s *Service) desiredObject(r db.NodeObject) (*agentv1.DesiredObject, error) {
	o := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(r.Spec, o); err != nil {
		return nil, fmt.Errorf("decode the spec of %s %s: %w", r.Kind, r.ObjectID, err)
	}
	o.Kind = r.Kind
	o.Id = r.ObjectID.String()
	o.Generation = r.Generation
	o.Deleted = r.Deleted
	if !r.Deleted {
		if err := s.unseal(o.ProtoReflect()); err != nil {
			return nil, fmt.Errorf("the secrets of %s %s: %w", r.Kind, r.ObjectID, err)
		}
	}
	return o, nil
}

// sealedValueName is the message that holds a value the control plane may
// keep sealed.
var sealedValueName = (&agentv1.SealedValue{}).ProtoReflect().Descriptor().FullName()

// unseal opens, in place, every sealed value within m.
func (s *Service) unseal(m protoreflect.Message) error {
	if m.Descriptor().FullName() == sealedValueName {
		v, ok := m.Interface().(*agentv1.SealedValue)
		if !ok || len(v.GetSealed()) == 0 {
			return nil
		}
		if s.keyring == nil {
			return errors.New("no key-encryption key to open secrets with")
		}
		plain, err := s.keyring.Open(v.GetSealed(), v.GetAad())
		if err != nil {
			return err
		}
		v.Value, v.Sealed, v.Aad = string(plain), nil, nil
		return nil
	}
	var err error
	m.Range(func(fd protoreflect.FieldDescriptor, val protoreflect.Value) bool {
		switch {
		case fd.Message() == nil || fd.IsMap():
		case fd.IsList():
			l := val.List()
			for i := 0; i < l.Len() && err == nil; i++ {
				err = s.unseal(l.Get(i).Message())
			}
		default:
			err = s.unseal(val.Message())
		}
		return err == nil
	})
	return err
}

// ack records the revision the agent saved.
func (y *syncer) ack(ctx context.Context, revision int64) (int64, error) {
	return y.s.store.Queries().AckNodeRevision(ctx, db.AckNodeRevisionParams{ID: y.node, Revision: revision})
}

var objectStates = map[agentv1.ObjectState]string{
	agentv1.ObjectState_OBJECT_STATE_PROGRESSING: "progressing",
	agentv1.ObjectState_OBJECT_STATE_READY:       "ready",
	agentv1.ObjectState_OBJECT_STATE_DEGRADED:    "degraded",
	agentv1.ObjectState_OBJECT_STATE_FAILED:      "failed",
	agentv1.ObjectState_OBJECT_STATE_DELETED:     "deleted",
}

// reportBytes encodes a status's report for the database: nil if there is
// none, or if it is too large to keep.
func reportBytes(st *agentv1.ObjectStatus) []byte {
	var m proto.Message
	switch r := st.GetReport().(type) {
	case *agentv1.ObjectStatus_Edge:
		m = r.Edge
	case *agentv1.ObjectStatus_ContainerApp:
		m = r.ContainerApp
	case *agentv1.ObjectStatus_Firewall:
		m = r.Firewall
	case *agentv1.ObjectStatus_Quotas:
		m = r.Quotas
	case *agentv1.ObjectStatus_MailDomain:
		m = r.MailDomain
	case *agentv1.ObjectStatus_MailServer:
		m = r.MailServer
	case *agentv1.ObjectStatus_FileCheck:
		m = r.FileCheck
	case *agentv1.ObjectStatus_VirusScanner:
		m = r.VirusScanner
	case *agentv1.ObjectStatus_FtpServer:
		m = r.FtpServer
	default:
		return nil
	}
	b, err := proto.Marshal(m)
	if err != nil || len(b) > maxReport {
		return nil
	}
	return b
}

// status records what the node reported about an object. A report on an
// object the node does not have is ignored. When the node confirms that it
// removed an object taken off it, the tombstone is cleared.
func (y *syncer) status(ctx context.Context, st *agentv1.ObjectStatus) error {
	s := y.s
	state, ok := objectStates[st.GetState()]
	if !ok {
		return connect.NewError(connect.CodeInvalidArgument, "an object status needs a state")
	}
	id, err := uuid.Parse(st.GetId())
	if err != nil {
		return connect.NewError(connect.CodeInvalidArgument, "an object status needs the object's ID")
	}
	kind := truncate(st.GetKind(), maxReason)
	now := s.cfg.Now()
	params := db.SetNodeObjectStatusParams{
		ObservedGeneration: st.GetGeneration(),
		State:              state,
		Reason:             truncate(st.GetReason(), maxReason),
		Message:            truncate(st.GetMessage(), maxMessage),
		Report:             reportBytes(st),
		Now:                now,
		NodeID:             y.node,
		Kind:               kind,
		ObjectID:           id,
	}
	if fn := s.ready[kind]; fn != nil && st.GetState() == agentv1.ObjectState_OBJECT_STATE_READY {
		return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			if _, err := LockNode(ctx, q, y.node); err != nil {
				return err
			}
			row, err := q.SetNodeObjectStatus(ctx, params)
			if store.IsNotFound(err) {
				return nil
			}
			if err != nil || row.Deleted || st.GetGeneration() < row.Generation {
				return err
			}
			return fn(ctx, tx, q, id, now)
		})
	}
	if st.GetState() != agentv1.ObjectState_OBJECT_STATE_DELETED {
		_, err := s.store.Queries().SetNodeObjectStatus(ctx, params)
		if store.IsNotFound(err) {
			return nil
		}
		return err
	}
	return s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := LockNode(ctx, q, y.node); err != nil {
			return err
		}
		row, err := q.SetNodeObjectStatus(ctx, params)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if !row.Deleted || st.GetGeneration() < row.Generation {
			return nil
		}
		if err := q.DeleteNodeObject(ctx, db.DeleteNodeObjectParams{NodeID: y.node, Kind: kind, ObjectID: id}); err != nil {
			return err
		}
		if err := q.CompactNode(ctx, db.CompactNodeParams{ID: y.node, Revision: row.Revision}); err != nil {
			return err
		}
		if fn := s.deleted[kind]; fn != nil {
			return fn(ctx, q, id, now)
		}
		return nil
	})
}
