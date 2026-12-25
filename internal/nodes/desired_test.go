// SPDX-License-Identifier: AGPL-3.0-only

package nodes

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// agentConn is an open stream whose messages after the welcome are read
// into a channel.
type agentConn struct {
	t      *testing.T
	stream agentv1connect.AgentServiceConnectClientStream
	msgs   chan *agentv1.ConnectResponse
	errc   chan error
}

// connectAt opens n's stream, saying it has desired state up to revision.
func (h *harness) connectAt(n node, revision int64) *agentConn {
	h.t.Helper()
	stream, err := h.agent(n).Connect(bg)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = stream.Close() })
	m := hello("dev")
	m.GetHello().DesiredRevision = revision
	if err := stream.Send(m); err != nil {
		h.t.Fatal(err)
	}
	res, err := stream.Receive()
	if err != nil || res.GetWelcome() == nil {
		h.t.Fatalf("first message = %v, %v; want a welcome", res, err)
	}
	c := &agentConn{t: h.t, stream: stream, msgs: make(chan *agentv1.ConnectResponse, 100), errc: make(chan error, 1)}
	go func() {
		for {
			m, err := stream.Receive()
			if err != nil {
				c.errc <- err
				return
			}
			c.msgs <- m
		}
	}()
	return c
}

// desired returns the next desired-state message.
func (c *agentConn) desired() *agentv1.DesiredState {
	c.t.Helper()
	select {
	case m := <-c.msgs:
		if m.GetDesiredState() == nil {
			c.t.Fatalf("message %v, want desired state", m)
		}
		return m.GetDesiredState()
	case err := <-c.errc:
		c.t.Fatalf("the stream ended: %v", err)
	case <-time.After(10 * time.Second):
		c.t.Fatal("no desired state within 10 seconds")
	}
	return nil
}

// quiet checks that nothing more arrives for a moment.
func (c *agentConn) quiet() {
	c.t.Helper()
	select {
	case m := <-c.msgs:
		c.t.Errorf("unexpected message %v", m)
	case err := <-c.errc:
		c.t.Errorf("the stream ended: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

func (c *agentConn) send(m *agentv1.ConnectRequest) {
	c.t.Helper()
	if err := c.stream.Send(m); err != nil {
		c.t.Fatal(err)
	}
}

func (c *agentConn) status(kind string, id uuid.UUID, generation int64, state agentv1.ObjectState, reason, message string) {
	c.t.Helper()
	c.send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_ObjectStatus{ObjectStatus: &agentv1.ObjectStatus{
		Kind: kind, Id: id.String(), Generation: generation, State: state, Reason: reason, Message: message,
	}}})
}

func accountObject(id uuid.UUID, name string, generation int64, deleted bool) Object {
	return Object{
		Kind:       KindAccount,
		ID:         id,
		Generation: generation,
		Deleted:    deleted,
		Spec: &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{
			Name:   name,
			Uid:    100000,
			Limits: &agentv1.AccountLimits{CpuPercent: 100, MemoryMaxBytes: 1 << 30, TasksMax: 100},
		}}},
	}
}

// put places objects on a node, as the orchestrator does, and wakes its
// stream.
func (h *harness) put(nodeID uuid.UUID, objs ...Object) (changed []bool) {
	h.t.Helper()
	err := h.st.Tx(bg, func(q *db.Queries) error {
		if _, err := LockNode(bg, q, nodeID); err != nil {
			return err
		}
		for _, o := range objs {
			c, err := Put(bg, q, nodeID, o)
			if err != nil {
				return err
			}
			changed = append(changed, c)
		}
		return nil
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.svc.Notify(nodeID)
	return changed
}

func (h *harness) nodeObject(nodeID uuid.UUID, id uuid.UUID) (db.NodeObject, bool) {
	h.t.Helper()
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: nodeID, Kind: KindAccount, ObjectID: id})
	if err != nil {
		return o, false
	}
	return o, true
}

func ids(objs []*agentv1.DesiredObject) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = fmt.Sprintf("%s@%d", o.GetAccount().GetName(), o.GetGeneration())
		if o.GetDeleted() {
			out[i] += "-deleted"
		}
	}
	return out
}

// noted keeps what the service's side of a connection calls back with.
type noted struct {
	mu  sync.Mutex
	ids []uuid.UUID
}

func (n *noted) add(id uuid.UUID) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ids = append(n.ids, id)
}

func (n *noted) all() []uuid.UUID {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.ids)
}

func TestDesiredState(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	other := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-2")
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	// The services say so before any server connects.
	var readied, deleted noted
	h.svc.OnReady(KindAccount, func(_ context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, _ time.Time) error {
		if tx == nil || q == nil {
			t.Error("no transaction")
		}
		readied.add(id)
		return nil
	})
	h.svc.OnDeleted(KindAccount, func(_ context.Context, _ *db.Queries, id uuid.UUID, _ time.Time) error {
		deleted.add(id)
		return nil
	})
	h.put(n.id, accountObject(a, "alpha", 1, false), accountObject(b, "bravo", 1, false))
	h.put(other.id, accountObject(c, "charlie", 1, false))

	// A new agent gets the whole desired state of its own node, as a
	// replacement.
	conn := h.connectAt(n, 0)
	ds := conn.desired()
	if !ds.GetReplace() || !ds.GetSynced() || ds.GetRevision() != 2 || !slices.Equal(ids(ds.GetObjects()), []string{"alpha@1", "bravo@1"}) {
		t.Fatalf("first desired state %v", ds)
	}
	if o := ds.GetObjects()[0]; o.GetKind() != KindAccount || o.GetId() != a.String() || o.GetAccount().GetLimits().GetTasksMax() != 100 {
		t.Errorf("object %v", o)
	}
	conn.send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_DesiredAck{DesiredAck: &agentv1.DesiredAck{Revision: 2}}})
	waitFor(t, "the acknowledgement", func() bool { return h.getNode(n.id).AckedRevision == 2 })

	// A change is sent at once, and only the change.
	if changed := h.put(n.id, accountObject(a, "alpha", 2, false)); !changed[0] {
		t.Error("Put of a new generation changed nothing")
	}
	ds = conn.desired()
	if ds.GetReplace() || !ds.GetSynced() || ds.GetRevision() != 3 || !slices.Equal(ids(ds.GetObjects()), []string{"alpha@2"}) {
		t.Errorf("update %v", ds)
	}

	// The same or an older generation changes nothing.
	if changed := h.put(n.id, accountObject(a, "alpha", 2, false), accountObject(b, "bravo", 1, false)); changed[0] || changed[1] {
		t.Errorf("Put of known generations changed %v", changed)
	}
	if h.getNode(n.id).DesiredRevision != 3 {
		t.Errorf("revision %d, want 3", h.getNode(n.id).DesiredRevision)
	}
	conn.quiet()

	// Statuses are recorded on the node's own rows only.
	conn.status(KindAccount, a, 2, agentv1.ObjectState_OBJECT_STATE_FAILED, "NameTaken", "a user named alpha already exists")
	conn.status(KindAccount, c, 1, agentv1.ObjectState_OBJECT_STATE_READY, "", "")
	waitFor(t, "the status", func() bool {
		o, _ := h.nodeObject(n.id, a)
		return o.State == "failed"
	})
	if o, _ := h.nodeObject(n.id, a); o.ObservedGeneration != 2 || o.Reason != "NameTaken" || o.Message == "" || o.StatusAt == nil {
		t.Errorf("status %+v", o)
	}
	if o, _ := h.nodeObject(other.id, c); o.State != "" {
		t.Errorf("another node's object got status %q", o.State)
	}

	// What waits for an object to be ready runs with the report, and only
	// for the object as it is asked for now.
	conn.status(KindAccount, a, 1, agentv1.ObjectState_OBJECT_STATE_READY, "", "")
	conn.status(KindAccount, uuid.New(), 1, agentv1.ObjectState_OBJECT_STATE_READY, "", "")
	conn.status(KindAccount, a, 2, agentv1.ObjectState_OBJECT_STATE_DEGRADED, "", "")
	conn.status(KindAccount, a, 2, agentv1.ObjectState_OBJECT_STATE_READY, "", "")
	waitFor(t, "the object to be ready", func() bool {
		o, _ := h.nodeObject(n.id, a)
		return o.State == "ready" && o.ObservedGeneration == 2
	})
	if got := readied.all(); !slices.Equal(got, []uuid.UUID{a}) {
		t.Errorf("ready %v, want %s once", got, a)
	}

	// A tombstone goes out; the node's confirmation clears it.
	h.put(n.id, accountObject(b, "bravo", 2, true))
	ds = conn.desired()
	if !slices.Equal(ids(ds.GetObjects()), []string{"bravo@2-deleted"}) || ds.GetRevision() != 4 {
		t.Errorf("tombstone %v", ds)
	}
	conn.status(KindAccount, b, 1, agentv1.ObjectState_OBJECT_STATE_DELETED, "", "")
	conn.status(KindAccount, b, 2, agentv1.ObjectState_OBJECT_STATE_DELETED, "", "")
	waitFor(t, "the tombstone to clear", func() bool { _, ok := h.nodeObject(n.id, b); return !ok })
	if got := deleted.all(); !slices.Equal(got, []uuid.UUID{b}) || h.getNode(n.id).CompactedRevision != 4 {
		t.Errorf("deleted %v, compacted revision %d; want bravo and 4", got, h.getNode(n.id).CompactedRevision)
	}
	// A deleted report on a live object only records it.
	conn.status(KindAccount, a, 2, agentv1.ObjectState_OBJECT_STATE_DELETED, "", "")
	waitFor(t, "the status", func() bool { o, _ := h.nodeObject(n.id, a); return o.State == "deleted" })
	if _, ok := h.nodeObject(n.id, a); !ok || len(deleted.all()) != 1 {
		t.Error("a live object was cleared")
	}

	// A heartbeat also sends changes that came without a wake-up.
	err := h.st.Tx(bg, func(q *db.Queries) error {
		if _, err := LockNode(bg, q, n.id); err != nil {
			return err
		}
		_, err := Put(bg, q, n.id, accountObject(c, "delta", 1, false))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	conn.send(heartbeat)
	if ds := conn.desired(); !slices.Equal(ids(ds.GetObjects()), []string{"delta@1"}) {
		t.Errorf("after a heartbeat %v", ds)
	}
}

func TestDesiredStateCatchUp(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	h.put(n.id, accountObject(a, "alpha", 1, false), accountObject(b, "bravo", 1, false))  // revisions 1, 2
	h.put(n.id, accountObject(b, "bravo", 2, true), accountObject(c, "charlie", 1, false)) // 3, 4

	tests := []struct {
		name     string
		revision int64
		replace  bool
		want     []string
	}{
		{"up to date", 4, false, []string{}},
		{"behind", 2, false, []string{"bravo@2-deleted", "charlie@1"}},
		{"new", 0, true, []string{"alpha@1", "charlie@1"}},
		{"ahead of the control plane", 9, true, []string{"alpha@1", "charlie@1"}},
	}
	for _, tt := range tests {
		conn := h.connectAt(n, tt.revision)
		ds := conn.desired()
		if tt.revision == 4 {
			// The open tombstone comes again first, in case its
			// confirmation was lost.
			if ds.GetSynced() || ds.GetRevision() != 4 || !slices.Equal(ids(ds.GetObjects()), []string{"bravo@2-deleted"}) {
				t.Errorf("%s: tombstones %v", tt.name, ds)
			}
			ds = conn.desired()
		}
		// Only what a newer database does not name is to go.
		if ds.GetKeepOthers() != (tt.revision == 9) {
			t.Errorf("%s: keep others %v", tt.name, ds.GetKeepOthers())
		}
		if ds.GetReplace() != tt.replace || !ds.GetSynced() || ds.GetRevision() != 4 || !slices.Equal(ids(ds.GetObjects()), tt.want) {
			t.Errorf("%s: %v", tt.name, ds)
		}
		_ = conn.stream.CloseSend()
	}

	// The numbers of projects that only the server knows are not given out
	// again: it was 5 revisions ahead. Connecting so again skips no more.
	next := func() (uid int) {
		if err := h.st.Pool().QueryRow(bg, "SELECT nextval('hosting_account_uid')").Scan(&uid); err != nil {
			t.Fatal(err)
		}
		return uid
	}
	if got := next(); got != 100005 {
		t.Errorf("the next user ID is %d", got)
	}
	for range 3 {
		conn := h.connectAt(n, 1<<40)
		_ = conn.desired()
		_ = conn.stream.CloseSend()
	}
	if got := next(); got != 101000 {
		t.Errorf("then the next user ID is %d", got)
	}

	// Once a tombstone is cleared, an agent from before it must start over.
	if err := h.st.Tx(bg, func(q *db.Queries) error {
		if err := q.DeleteNodeObject(bg, db.DeleteNodeObjectParams{NodeID: n.id, Kind: KindAccount, ObjectID: b}); err != nil {
			return err
		}
		return q.CompactNode(bg, db.CompactNodeParams{ID: n.id, Revision: 3})
	}); err != nil {
		t.Fatal(err)
	}
	conn := h.connectAt(n, 2)
	if ds := conn.desired(); !ds.GetReplace() || ds.GetKeepOthers() || !slices.Equal(ids(ds.GetObjects()), []string{"alpha@1", "charlie@1"}) {
		t.Errorf("behind the compacted revision: %v", ds)
	}
}

func TestDesiredStateBatches(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	objs := make([]Object, 250)
	for i := range objs {
		objs[i] = accountObject(uuid.New(), fmt.Sprintf("site%d", i), 1, false)
	}
	h.put(n.id, objs...)
	conn := h.connectAt(n, 0)
	var got []string
	var revs []int64
	for i := range 3 {
		ds := conn.desired()
		if ds.GetReplace() != (i == 0) || ds.GetSynced() != (i == 2) {
			t.Errorf("message %d: replace %v, synced %v", i, ds.GetReplace(), ds.GetSynced())
		}
		got = append(got, ids(ds.GetObjects())...)
		revs = append(revs, ds.GetRevision())
	}
	if len(got) != 250 || got[0] != "site0@1" || got[249] != "site249@1" {
		t.Errorf("got %d objects: %v … %v", len(got), got[0], got[len(got)-1])
	}
	if !slices.Equal(revs, []int64{100, 200, 250}) {
		t.Errorf("revisions %v", revs)
	}
	conn.quiet()
}

func TestPutOnARemovedNode(t *testing.T) {
	h := newHarness(t, Config{})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	if _, err := h.console.RemoveNode(h.owner, &nodev1.RemoveNodeRequest{Id: n.id.String()}); err != nil {
		t.Fatal(err)
	}
	err := h.st.Tx(bg, func(q *db.Queries) error {
		removed, err := LockNode(bg, q, n.id)
		if err != nil || !removed {
			return fmt.Errorf("LockNode = %v, %w; want removed", removed, err)
		}
		_, err = Put(bg, q, n.id, accountObject(uuid.New(), "alpha", 1, false))
		return err
	})
	if !errors.Is(err, ErrNodeRemoved) {
		t.Errorf("Put = %v, want ErrNodeRemoved", err)
	}
}

func TestObjectStatusIsChecked(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	tests := map[string]*agentv1.ObjectStatus{
		"no state": {Kind: KindAccount, Id: uuid.NewString(), Generation: 1},
		"no ID":    {Kind: KindAccount, Generation: 1, State: agentv1.ObjectState_OBJECT_STATE_READY},
	}
	for name, st := range tests {
		conn := h.connectAt(n, 0)
		conn.desired()
		conn.send(&agentv1.ConnectRequest{Message: &agentv1.ConnectRequest_ObjectStatus{ObjectStatus: st}})
		select {
		case err := <-conn.errc:
			if code(err) != connect.CodeInvalidArgument {
				t.Errorf("%s: %v, want InvalidArgument", name, err)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s: the stream did not end", name)
		}
	}
	// A report on an object the node does not have is ignored.
	conn := h.connectAt(n, 0)
	conn.desired()
	conn.status(KindAccount, uuid.New(), 1, agentv1.ObjectState_OBJECT_STATE_READY, "", "")
	conn.send(heartbeat)
	conn.quiet()
}

// The stored desired state holds secrets sealed; the agent gets them open
// (ADR-0025, decision 6), but for a tombstone.
func TestDesiredStateOpensSecrets(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	id := uuid.New()
	aad := []byte("environment " + id.String() + " API_KEY")
	sealed, err := h.keyring.Seal([]byte("s3cret-value"), aad)
	if err != nil {
		t.Fatal(err)
	}
	proc := func(generation int64, deleted bool) Object {
		return Object{Kind: "process", ID: id, Generation: generation, Deleted: deleted, Spec: &agentv1.DesiredObject{
			Spec: &agentv1.DesiredObject_Process{Process: &agentv1.ProcessSpec{
				Account: "alpha", Uid: 100000, Name: "api", Kind: "web", Command: "node server.js",
				Environment: []*agentv1.EnvironmentEntry{
					{Name: "NODE_ENV", Value: &agentv1.SealedValue{Value: "production"}},
					{Name: "API_KEY", Value: &agentv1.SealedValue{Sealed: sealed, Aad: aad}},
				},
			}},
		}}
	}
	h.put(n.id, proc(1, false))
	row, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: n.id, Kind: "process", ObjectID: id})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(row.Spec, []byte("s3cret-value")) {
		t.Error("the stored desired state holds the secret in the clear")
	}

	conn := h.connectAt(n, 0)
	env := conn.desired().GetObjects()[0].GetProcess().GetEnvironment()
	if env[0].GetValue().GetValue() != "production" || env[1].GetValue().GetValue() != "s3cret-value" ||
		len(env[1].GetValue().GetSealed()) != 0 || len(env[1].GetValue().GetAad()) != 0 {
		t.Errorf("the agent got %v", env)
	}

	// The tombstone: nothing opened.
	h.put(n.id, proc(2, true))
	o := conn.desired().GetObjects()[0]
	if !o.GetDeleted() || o.GetProcess().GetEnvironment()[1].GetValue().GetValue() != "" {
		t.Errorf("tombstone %v", o)
	}
}

// A container app holds secrets deeper: parts of a value, and passwords.
func TestDesiredStateOpensContainerAppSecrets(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	seal := func(value, aad string) *agentv1.SealedValue {
		sealed, err := h.keyring.Seal([]byte(value), []byte(aad))
		if err != nil {
			t.Fatal(err)
		}
		return &agentv1.SealedValue{Sealed: sealed, Aad: []byte(aad)}
	}
	h.put(n.id, Object{Kind: "container_app", ID: uuid.New(), Generation: 1, Spec: &agentv1.DesiredObject{
		Spec: &agentv1.DesiredObject_ContainerApp{ContainerApp: &agentv1.ContainerAppSpec{
			Services: []*agentv1.ContainerServiceSpec{{Name: "db"}, {Name: "web", Environment: []*agentv1.ContainerVariable{
				{Name: "URL", Parts: []*agentv1.SealedValue{{Value: "postgres://u:"}, seal("s3cret-value", "x/PASSWORD"), {Value: "@db"}}},
			}}},
			RegistryLogins: []*agentv1.RegistryLoginSpec{{Server: "ghcr.io", Username: "me", Password: seal("s3cret-token", "x/ghcr.io")}},
		}},
	}})
	app := h.connectAt(n, 0).desired().GetObjects()[0].GetContainerApp()
	var url string
	for _, p := range app.GetServices()[1].GetEnvironment()[0].GetParts() {
		url += p.GetValue()
	}
	if url != "postgres://u:s3cret-value@db" || app.GetRegistryLogins()[0].GetPassword().GetValue() != "s3cret-token" {
		t.Errorf("the agent got %v", app)
	}
}

// A secret that does not open stops the stream rather than going out
// wrong.
func TestDesiredStateRefusesABrokenSecret(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	h.put(n.id, Object{Kind: "process", ID: uuid.New(), Generation: 1, Spec: &agentv1.DesiredObject{
		Spec: &agentv1.DesiredObject_Process{Process: &agentv1.ProcessSpec{
			Environment: []*agentv1.EnvironmentEntry{{Name: "K", Value: &agentv1.SealedValue{Sealed: []byte("not sealed"), Aad: []byte("x")}}},
		}},
	}})
	stream, err := h.agent(n).Connect(bg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if err := stream.Send(hello("dev")); err != nil {
		t.Fatal(err)
	}
	for {
		m, err := stream.Receive()
		if err != nil {
			return // the stream ended
		}
		if ds := m.GetDesiredState(); ds != nil && len(ds.GetObjects()) > 0 {
			t.Fatalf("a broken secret went out: %v", ds)
		}
	}
}

// TestDesiredStateAfterARestore: the database was put back from a backup, and
// went on since. A server cannot tell by the revisions which changes it lacks.
func TestDesiredStateAfterARestore(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	a, b := uuid.New(), uuid.New()
	h.put(n.id, accountObject(a, "alpha", 1, false)) // revision 1
	h.put(n.id, accountObject(b, "bravo", 1, true))  // 2, still to be removed
	var deleted []uuid.UUID
	h.svc.OnDeleted(KindAccount, func(_ context.Context, _ *db.Queries, id uuid.UUID, _ time.Time) error {
		deleted = append(deleted, id)
		return nil
	})
	restore := func() {
		t.Helper()
		if err := h.st.Tx(bg, func(q *db.Queries) error { return h.svc.Restored(bg, q, now) }); err != nil {
			t.Fatal(err)
		}
	}
	at := func(revision int64) *agentv1.DesiredState {
		t.Helper()
		conn := h.connectAt(n, revision)
		defer func() { _ = conn.stream.CloseSend() }()
		return conn.desired()
	}
	restore()
	if _, ok := h.nodeObject(n.id, b); ok || !slices.Equal(deleted, []uuid.UUID{b}) {
		t.Errorf("something is still to be removed; gone are %v", deleted)
	}
	first := h.getNode(n.id).DesiredRevision
	if first != now.UnixMilli() || !h.getNode(n.id).RestoredAt.Equal(now) {
		t.Errorf("the node is %+v", h.getNode(n.id))
	}
	h.put(n.id, accountObject(a, "alpha", 2, false))
	for _, revision := range []int64{1, 2, 50} { // the last had changes that the database lost
		if ds := at(revision); !ds.GetReplace() || !ds.GetKeepOthers() || ds.GetRevision() != first+1 || !slices.Equal(ids(ds.GetObjects()), []string{"alpha@2"}) {
			t.Errorf("a server at %d gets %v", revision, ds)
		}
	}
	if ds := at(0); !ds.GetReplace() || ds.GetKeepOthers() {
		t.Errorf("a server that has nothing gets %v", ds)
	}
	if ds := at(first); ds.GetReplace() || !slices.Equal(ids(ds.GetObjects()), []string{"alpha@2"}) {
		t.Errorf("one that has started over gets %v", ds)
	}
	// The same backup once more, a minute later.
	now = now.Add(time.Minute)
	if _, err := h.st.Pool().Exec(bg, "UPDATE nodes SET desired_revision = 2, compacted_revision = 0, restored_revision = 0, restored_at = NULL"); err != nil {
		t.Fatal(err)
	}
	restore()
	if ds := at(first + 1); !ds.GetReplace() || !ds.GetKeepOthers() {
		t.Errorf("after another restore it gets %v", ds)
	}
}

// TestReplaced: a node is another server, which has said nothing yet.
func TestReplaced(t *testing.T) {
	h := newHarness(t, Config{HeartbeatInterval: time.Hour})
	n := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-1")
	other := h.enroll(h.token(nodev1.NodeRole_NODE_ROLE_WEB), "web-2")
	a, c := uuid.New(), uuid.New()
	h.put(n.id, accountObject(a, "alpha", 1, false))
	h.put(other.id, accountObject(c, "charlie", 1, false))
	if _, err := h.st.Pool().Exec(bg, "UPDATE node_objects SET observed_generation = 1, state = 'ready', message = 'x', status_at = now()"); err != nil {
		t.Fatal(err)
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error { return Replaced(bg, q, n.id) }); err != nil {
		t.Fatal(err)
	}
	if o, ok := h.nodeObject(n.id, a); !ok || o.State != "" || o.ObservedGeneration != 0 || o.Message != "" || o.StatusAt != nil {
		t.Errorf("what it has is %+v", o)
	}
	if o, ok := h.nodeObject(other.id, c); !ok || o.State != "ready" {
		t.Errorf("another server's is %+v", o)
	}
}
