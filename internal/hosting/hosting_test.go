// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/lately/latelytest"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// recorder records published events instead of adding jobs.
type recorder struct {
	mu     sync.Mutex
	events []jobs.Event
}

func (r *recorder) Publish(_ context.Context, _ pgx.Tx, e jobs.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

// take returns the events published since the last call.
func (r *recorder) take() []jobs.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.events
	r.events = nil
	return out
}

type harness struct {
	t       *testing.T
	st      *store.Store
	svc     *Service
	h       handler
	events  *recorder
	keyring *secrets.Keyring
	now     time.Time
	joined  int
	owner   context.Context
	ownerID uuid.UUID
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st := storetest.New(t)
	latelytest.Watch(t, st)
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, st: st, events: &recorder{}, keyring: keyring, now: time.Now().UTC().Truncate(time.Microsecond)}
	log := slog.New(slog.DiscardHandler)
	nodeSvc, err := nodes.New(bg, st, keyring, nodes.Config{AgentAddress: "localhost:8444", Now: h.clock}, log)
	if err != nil {
		t.Fatal(err)
	}
	// Nobody asks the real DNS: nothing is in this one until a test says so.
	h.svc = New(st, nodeSvc, h.events, Config{Now: h.clock, Keyring: keyring, Resolver: mailRecords{}, MX: mailRecords{}, Domains: registry{}}, log)
	h.h = handler{h.svc}
	h.owner, h.ownerID = addOwner(t, st)
	return h
}

// addOwner adds an owner and returns a context signed in as them.
func addOwner(t *testing.T, st *store.Store) (context.Context, uuid.UUID) {
	t.Helper()
	var id uuid.UUID
	if err := st.Pool().QueryRow(bg,
		`INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('owner@example.com', 'Olive Owner', 'h', now()) RETURNING id`,
	).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return auth.WithPrincipal(bg, &auth.Principal{UserID: id, Name: "Olive Owner", Role: auth.RoleOwner}), id
}

func (h *harness) clock() time.Time { return h.now }

// addNode adds an enrolled node; seen says how long ago its agent was
// heard from (zero: never).
func (h *harness) addNode(name string, seen time.Duration, roles ...string) uuid.UUID {
	h.t.Helper()
	id := uuid.New()
	q := h.st.Queries()
	h.joined++
	if _, err := q.InsertNode(bg, db.InsertNodeParams{
		ID: id, Name: name, Roles: roles, Now: h.now.Add(-time.Hour + time.Duration(h.joined)*time.Second), CertSerial: id.String(),
		CertExpiresAt: h.now.Add(24 * time.Hour), Facts: []byte("{}"),
	}); err != nil {
		h.t.Fatal(err)
	}
	if seen > 0 {
		if _, err := q.NodeSeen(bg, db.NodeSeenParams{ID: id, Now: h.now.Add(-seen)}); err != nil {
			h.t.Fatal(err)
		}
	}
	return id
}

func (h *harness) removeNode(id uuid.UUID) {
	h.t.Helper()
	if _, err := h.st.Queries().RemoveNode(bg, db.RemoveNodeParams{ID: id, Now: h.now}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) create(name, node string, l *hostingv1.Limits) (*hostingv1.Account, error) {
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, NodeId: node, Limits: l})
	return res.GetAccount(), err
}

func (h *harness) mustCreate(name, node string) *hostingv1.Account {
	h.t.Helper()
	a, err := h.create(name, node, nil)
	if err != nil {
		h.t.Fatalf("CreateAccount(%s): %v", name, err)
	}
	return a
}

// sync delivers the published events to the sync job.
func (h *harness) sync() {
	h.t.Helper()
	for _, e := range h.events.take() {
		sync := h.svc.syncAccount
		switch e.Type {
		case EventSiteChanged:
			sync = h.svc.syncSite
		case EventDatabaseChanged:
			sync = h.svc.syncDatabase
		case EventDatabaseUserChanged:
			sync = h.svc.syncDatabaseUser
		case EventProcessChanged:
			sync = h.svc.syncProcess
		case EventZoneChanged:
			sync = h.svc.syncZone
		case EventMailChanged:
			sync = h.svc.syncMail
		case EventContainerAppChanged:
			sync = h.svc.syncContainerApp
		case EventInstallationChanged:
			sync = h.svc.syncInstallation
			if err := h.svc.makeLaravelProcesses(bg, e); err != nil {
				h.t.Fatalf("make the processes of %v: %v", e, err)
			}
		}
		if err := sync(bg, e); err != nil {
			h.t.Fatalf("sync(%v): %v", e, err)
		}
		if e.Type == EventAccountChanged {
			if err := h.svc.syncMailServers(bg, e); err != nil {
				h.t.Fatalf("the mail servers of %v: %v", e, err)
			}
		}
		if e.Type == EventSiteChanged || e.Type == EventAccountChanged {
			if err := h.svc.syncZoneSites(bg, e); err != nil {
				h.t.Fatalf("the zones of %v: %v", e, err)
			}
		}
	}
}

func (h *harness) list() *hostingv1.ListAccountsResponse {
	h.t.Helper()
	res, err := h.h.ListAccounts(h.owner, &hostingv1.ListAccountsRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *harness) account(id string) *hostingv1.Account {
	h.t.Helper()
	for _, a := range h.list().GetAccounts() {
		if a.GetId() == id {
			return a
		}
	}
	return nil
}

func (h *harness) object(node, id string) (db.NodeObject, *agentv1.AccountSpec) {
	h.t.Helper()
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{
		NodeID: uuid.MustParse(node), Kind: nodes.KindAccount, ObjectID: uuid.MustParse(id),
	})
	if store.IsNotFound(err) {
		return o, nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	var spec agentv1.DesiredObject
	if err := proto.Unmarshal(o.Spec, &spec); err != nil {
		h.t.Fatal(err)
	}
	return o, spec.GetAccount()
}

// report records a status from the account's node, as its stream would.
func (h *harness) report(a *hostingv1.Account, generation int64, state, reason, message string) {
	h.t.Helper()
	if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
		ObservedGeneration: generation, State: state, Reason: reason, Message: message, Now: h.now,
		NodeID: uuid.MustParse(a.GetNodeId()), Kind: nodes.KindAccount, ObjectID: uuid.MustParse(a.GetId()),
	}); err != nil {
		h.t.Fatal(err)
	}
}

// A limit on disk space is kept until it is changed or taken away, and what is
// used is shown where the server counts it.
func TestDiskSpace(t *testing.T) {
	h := newHarness(t)
	web := h.addNode("web-1", time.Second, "web")
	a := h.mustCreate("shop", "")
	if l := a.GetLimits(); l.DiskBytes == nil || l.GetDiskBytes() != 0 || a.GetDiskLimited() || a.GetDisk() != nil {
		t.Errorf("a new account %v", a)
	}
	update := func(l *hostingv1.Limits, want uint64) {
		t.Helper()
		res, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: a.GetId(), Limits: l})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.GetAccount().GetLimits().GetDiskBytes(); got != want {
			t.Errorf("a limit of %d, not %d", got, want)
		}
		h.sync()
		if _, spec := h.object(web.String(), a.GetId()); spec.GetLimits().GetDiskMaxBytes() != want {
			t.Errorf("its server has %d, not %d", spec.GetLimits().GetDiskMaxBytes(), want)
		}
	}
	update(&hostingv1.Limits{DiskBytes: new(uint64(10 << 30))}, 10<<30)
	if d := h.auditEvent(audit.ActionAccountUpdated); d["disk_bytes"] != "10737418240" || d["old_disk_bytes"] != "none" {
		t.Errorf("audit details %v", d)
	}
	update(&hostingv1.Limits{CpuPercent: 200}, 10<<30)

	// The server has its quotas on, and counts.
	report, err := proto.Marshal(&agentv1.QuotasReport{On: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, `INSERT INTO node_objects (node_id, kind, object_id, generation, observed_generation, spec, revision, report)
		VALUES ($1, 'quotas', $1, 1, 1, '', 1000, $2)`, web, report); err != nil {
		t.Fatal(err)
	}
	measured := func(at time.Time, used any) {
		t.Helper()
		if _, err := h.st.Pool().Exec(bg, `INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written, disk_used, disk_limit, files, files_limit)
			VALUES ($1, 1, $2, 60, 0, 0, 0, 0, 0, $3, 9000, 7, 70)`, a.GetId(), at, used); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.account(a.GetId()); !got.GetDiskLimited() || got.GetDisk() != nil {
		t.Errorf("before it was measured: %v", got)
	}
	at := h.now.Truncate(time.Minute)
	measured(at.Add(-time.Minute), 1000)
	measured(at, 4000)
	d := h.account(a.GetId()).GetDisk()
	if d.GetUsedBytes() != 4000 || d.GetFiles() != 7 || d.GetFilesLimit() != 70 || !d.GetAt().AsTime().Equal(at) {
		t.Errorf("what it uses: %v", d)
	}
	update(&hostingv1.Limits{DiskBytes: new(uint64)}, 0)
	if d := h.account(a.GetId()).GetDisk(); d.GetFilesLimit() != 0 {
		t.Errorf("without a limit: %v", d)
	}
	measured(at.Add(time.Minute), nil)
	if got := h.account(a.GetId()); got.GetDisk() != nil {
		t.Errorf("no longer measured: %v", got)
	}
	res, err := h.h.ListAccounts(h.owner, &hostingv1.ListAccountsRequest{})
	if err != nil || !res.GetServers()[0].GetDiskLimited() {
		t.Errorf("servers %v, %v", res.GetServers(), err)
	}
}

func (h *harness) auditEvent(action string) map[string]string {
	h.t.Helper()
	rows, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 50})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, r := range rows {
		if r.Action == action {
			details := map[string]string{}
			if err := json.Unmarshal(r.Details, &details); err != nil {
				h.t.Fatal(err)
			}
			if r.ActorUserID == nil || *r.ActorUserID != h.ownerID || r.TargetType != "hosting_account" {
				h.t.Errorf("%s: event %+v", action, r)
			}
			return details
		}
	}
	h.t.Fatalf("no %s audit event", action)
	return nil
}

func code(err error) connect.Code { return connect.CodeOf(err) }

func TestConsoleRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_hosting_proto.Services().ByName("HostingService").Methods()
	tests := map[string]auth.Rule{
		"ListAccounts":  {Permission: auth.PermHostingRead, Own: true},
		"CreateAccount": {Permission: auth.PermProjectsManage, Resellers: true},
		"UpdateAccount": {Permission: auth.PermProjectsManage},
		"RemoveAccount": {Permission: auth.PermProjectsManage, StepUp: true, Resellers: true},
		"KeepAccount":   {Permission: auth.PermProjectsManage, Resellers: true},

		"SuspendAccount": {Permission: auth.PermProjectsManage, StepUp: true, Resellers: true},
		"ResumeAccount":  {Permission: auth.PermProjectsManage, StepUp: true, Resellers: true},
	}
	if methods.Len() != len(tests) {
		t.Errorf("HostingService has %d methods, the test knows %d", methods.Len(), len(tests))
	}
	for name, want := range tests {
		got := auth.RuleOf(methods.ByName(protoreflect.Name(name)))
		if got != want || got.Check() != nil {
			t.Errorf("%s: rule %+v, want %+v", name, got, want)
		}
	}
}

func TestCreateAccount(t *testing.T) {
	h := newHarness(t)
	if _, err := h.create("shop", "", nil); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("CreateAccount without a web server = %v, want FailedPrecondition", err)
	}
	web := h.addNode("web-1", time.Second, "web")
	db1 := h.addNode("db-1", time.Second, "database")
	gone := h.addNode("web-old", time.Second, "web")
	h.removeNode(gone)

	a := h.mustCreate("shop", "")
	if a.GetName() != "shop" || a.GetUid() != account.MinUID || a.GetHome() != "/home/shop" || a.GetNodeId() != web.String() ||
		a.GetNodeName() != "web-1" || a.GetState() != hostingv1.AccountState_ACCOUNT_STATE_WAITING {
		t.Errorf("account %v", a)
	}
	if l := a.GetLimits(); l.GetCpuPercent() != 100 || l.GetMemoryBytes() != 1<<30 || l.GetProcesses() != 100 {
		t.Errorf("default limits %v", l)
	}
	if ev := h.events.take(); len(ev) != 1 || ev[0].Type != EventAccountChanged || ev[0].Subject != a.GetId() {
		t.Errorf("events %v", ev)
	}
	if d := h.auditEvent(audit.ActionAccountCreated); d["name"] != "shop" || d["uid"] != "100000" || d["node"] != web.String() ||
		d["memory_bytes"] != "1073741824" {
		t.Errorf("audit details %v", d)
	}

	b, err := h.create("blog", web.String(), &hostingv1.Limits{CpuPercent: 250, Processes: 40})
	if err != nil {
		t.Fatal(err)
	}
	if l := b.GetLimits(); b.GetUid() != 100001 || l.GetCpuPercent() != 250 || l.GetMemoryBytes() != 1<<30 || l.GetProcesses() != 40 {
		t.Errorf("second account %v", b)
	}

	bad := map[string]*hostingv1.CreateAccountRequest{
		"short name":         {Name: "ab"},
		"capital":            {Name: "Shop2"},
		"reserved name":      {Name: "admin"},
		"low CPU":            {Name: "cpu", Limits: &hostingv1.Limits{CpuPercent: 5}},
		"high memory":        {Name: "mem", Limits: &hostingv1.Limits{MemoryBytes: 1 << 40}},
		"few processes":      {Name: "procs", Limits: &hostingv1.Limits{Processes: 9}},
		"little disk space":  {Name: "disk", Limits: &hostingv1.Limits{DiskBytes: new(uint64(1 << 20))}},
		"a huge disk":        {Name: "disk", Limits: &hostingv1.Limits{DiskBytes: new(uint64(1 << 60))}},
		"bad server ID":      {Name: "srv", NodeId: "web-1"},
		"not a web server":   {Name: "srv", NodeId: db1.String()},
		"removed server":     {Name: "srv", NodeId: gone.String()},
		"unknown server":     {Name: "srv", NodeId: uuid.NewString()},
		"name already taken": {Name: "shop"},
	}
	for name, req := range bad {
		_, err := h.h.CreateAccount(h.owner, req)
		want := connect.CodeInvalidArgument
		if name == "name already taken" {
			want = connect.CodeAlreadyExists
		}
		if code(err) != want {
			t.Errorf("%s: CreateAccount = %v, want %v", name, err, want)
		}
	}
	if ev := h.events.take(); len(ev) != 1 {
		t.Errorf("%d events after refused requests, want 1 (for blog)", len(ev))
	}
	if _, err := h.h.CreateAccount(bg, &hostingv1.CreateAccountRequest{Name: "anon"}); code(err) != connect.CodeUnauthenticated {
		t.Errorf("signed out: %v", err)
	}
}

func TestPlacement(t *testing.T) {
	h := newHarness(t)
	first := h.addNode("web-1", time.Hour, "web") // offline
	second := h.addNode("web-2", time.Second, "web")
	third := h.addNode("web-3", time.Second, "web", "database")
	never := h.addNode("web-4", 0, "web")

	// Online servers come first, the fewest accounts first, then the
	// first to join.
	names := func() []string {
		var out []string
		for _, s := range h.list().GetServers() {
			out = append(out, s.GetName())
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"web-2", "web-3", "web-1", "web-4"}) {
		t.Errorf("servers %v", got)
	}
	if a := h.mustCreate("one", ""); a.GetNodeId() != second.String() {
		t.Errorf("first account on %s, want web-2", a.GetNodeName())
	}
	if a := h.mustCreate("two", ""); a.GetNodeId() != third.String() {
		t.Errorf("second account on %s, want web-3", a.GetNodeName())
	}
	if got := names(); !slices.Equal(got, []string{"web-2", "web-3", "web-1", "web-4"}) {
		t.Errorf("servers %v", got)
	}
	servers := h.list().GetServers()
	if !servers[0].GetOnline() || servers[2].GetOnline() || servers[0].GetAccounts() != 1 || servers[3].GetAccounts() != 0 {
		t.Errorf("servers %v", servers)
	}
	_, _ = first, never
}

func TestAccountLifecycle(t *testing.T) {
	h := newHarness(t)
	web := h.addNode("web-1", time.Second, "web")
	a := h.mustCreate("shop", "")

	// The job places the spec on the server.
	h.sync()
	o, spec := h.object(web.String(), a.GetId())
	if spec == nil || o.Generation != 1 || o.Deleted || spec.GetName() != "shop" || spec.GetUid() != 100000 ||
		spec.GetLimits().GetMemoryMaxBytes() != 1<<30 || spec.GetLimits().GetCpuPercent() != 100 || spec.GetLimits().GetTasksMax() != 100 {
		t.Fatalf("node object %+v, spec %v", o, spec)
	}
	if got := h.account(a.GetId()).GetState(); got != hostingv1.AccountState_ACCOUNT_STATE_APPLYING {
		t.Errorf("state after placing %v", got)
	}
	h.report(a, 1, "ready", "", "")
	if got := h.account(a.GetId()).GetState(); got != hostingv1.AccountState_ACCOUNT_STATE_READY {
		t.Errorf("state after ready %v", got)
	}

	// A repeated event changes nothing.
	if err := h.svc.syncAccount(bg, jobs.Event{Type: EventAccountChanged, Subject: a.GetId()}); err != nil {
		t.Fatal(err)
	}
	if o2, _ := h.object(web.String(), a.GetId()); o2.Revision != o.Revision {
		t.Errorf("revision %d after a repeated event, want %d", o2.Revision, o.Revision)
	}

	// New limits make a new generation.
	res, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: a.GetId(), Limits: &hostingv1.Limits{MemoryBytes: 2 << 30}})
	if err != nil {
		t.Fatal(err)
	}
	if l := res.GetAccount().GetLimits(); l.GetMemoryBytes() != 2<<30 || l.GetCpuPercent() != 100 ||
		res.GetAccount().GetState() != hostingv1.AccountState_ACCOUNT_STATE_APPLYING {
		t.Errorf("after update %v", res.GetAccount())
	}
	if d := h.auditEvent(audit.ActionAccountUpdated); d["memory_bytes"] != "2147483648" || d["old_memory_bytes"] != "1073741824" {
		t.Errorf("audit details %v", d)
	}
	h.sync()
	if o, spec := h.object(web.String(), a.GetId()); o.Generation != 2 || spec.GetLimits().GetMemoryMaxBytes() != 2<<30 {
		t.Errorf("node object %+v", o)
	}
	h.report(a, 2, "failed", "NameTaken", "a user named shop already exists")
	if got := h.account(a.GetId()); got.GetState() != hostingv1.AccountState_ACCOUNT_STATE_FAILED ||
		got.GetReason() != "NameTaken" || got.GetMessage() == "" {
		t.Errorf("after failure %v", got)
	}
	h.report(a, 2, "degraded", "NoSystemd", "limits not applied")
	if got := h.account(a.GetId()); got.GetState() != hostingv1.AccountState_ACCOUNT_STATE_DEGRADED || got.GetReason() != "NoSystemd" {
		t.Errorf("after degraded %v", got)
	}

	// The same limits again change nothing.
	if _, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: a.GetId(), Limits: &hostingv1.Limits{MemoryBytes: 2 << 30}}); err != nil {
		t.Fatal(err)
	}
	if ev := h.events.take(); len(ev) != 0 {
		t.Errorf("events after an update that changed nothing: %v", ev)
	}
	for name, req := range map[string]*hostingv1.UpdateAccountRequest{
		"no ID":      {Limits: &hostingv1.Limits{CpuPercent: 200}},
		"no limits":  {Id: a.GetId()},
		"bad limits": {Id: a.GetId(), Limits: &hostingv1.Limits{CpuPercent: 7000}},
	} {
		if _, err := h.h.UpdateAccount(h.owner, req); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: UpdateAccount = %v, want InvalidArgument", name, err)
		}
	}
	if _, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: uuid.NewString(), Limits: &hostingv1.Limits{CpuPercent: 200}}); code(err) != connect.CodeNotFound {
		t.Errorf("unknown account: %v", err)
	}

	// Removal leaves a tombstone until the server confirms.
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: a.GetId()}); err != nil {
		t.Fatal(err)
	}
	if d := h.auditEvent(audit.ActionAccountRemoved); d["name"] != "shop" || d["uid"] != "100000" {
		t.Errorf("audit details %v", d)
	}
	if got := h.account(a.GetId()).GetState(); got != hostingv1.AccountState_ACCOUNT_STATE_REMOVING {
		t.Errorf("state after removal %v", got)
	}
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: a.GetId()}); code(err) != connect.CodeNotFound {
		t.Errorf("second removal: %v", err)
	}
	if _, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: a.GetId(), Limits: &hostingv1.Limits{CpuPercent: 200}}); code(err) != connect.CodeNotFound {
		t.Errorf("update while removing: %v", err)
	}
	if _, err := h.create("shop", "", nil); code(err) != connect.CodeAlreadyExists {
		t.Errorf("name of an account being removed: %v", err)
	}
	h.sync()
	if o, spec := h.object(web.String(), a.GetId()); !o.Deleted || o.Generation != 3 || spec.GetName() != "shop" {
		t.Errorf("tombstone %+v %v", o, spec)
	}
	if err := h.st.Tx(bg, func(q *db.Queries) error { return h.svc.accountDeleted(bg, q, uuid.MustParse(a.GetId()), h.now) }); err != nil {
		t.Fatal(err)
	}
	if h.account(a.GetId()) != nil {
		t.Error("a deleted account is still listed")
	}
	// UIDs are never reused; the refused attempt above used one up.
	if b := h.mustCreate("shop", ""); b.GetUid() != 100002 {
		t.Errorf("a new account with the old name got UID %d, want 100002", b.GetUid())
	}
}

func TestRemovalWithoutAServer(t *testing.T) {
	h := newHarness(t)
	web := h.addNode("web-1", time.Second, "web")

	// Removed before it reached its server: deleted by the job at once.
	a := h.mustCreate("early", "")
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: a.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if h.account(a.GetId()) != nil {
		t.Error("an account removed before it was placed is still listed")
	}
	if o, spec := h.object(web.String(), a.GetId()); spec != nil {
		t.Errorf("node object %+v", o)
	}

	// On a removed server: shown as such, and deleted at once on removal.
	b := h.mustCreate("late", "")
	h.sync()
	h.removeNode(web)
	if got := h.account(b.GetId()).GetState(); got != hostingv1.AccountState_ACCOUNT_STATE_SERVER_REMOVED {
		t.Errorf("state %v, want server removed", got)
	}
	_, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: b.GetId(), Limits: &hostingv1.Limits{CpuPercent: 200}})
	if code(err) != connect.CodeFailedPrecondition {
		t.Errorf("UpdateAccount on a removed server = %v, want FailedPrecondition", err)
	}
	// A change that slipped past the check is not sent either.
	if _, err := h.st.Queries().UpdateHostingAccountLimits(bg, db.UpdateHostingAccountLimitsParams{
		ID: uuid.MustParse(b.GetId()), CpuPercent: 200, MemoryBytes: account.DefaultMemoryBytes, Processes: account.DefaultProcesses, Now: h.now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.syncAccount(bg, jobs.Event{Type: EventAccountChanged, Subject: b.GetId()}); err != nil {
		t.Fatal(err)
	}
	if o, _ := h.object(web.String(), b.GetId()); o.Generation != 1 {
		t.Errorf("a removed server got generation %d", o.Generation)
	}
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: b.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if h.account(b.GetId()) != nil {
		t.Error("an account on a removed server is still listed after removal")
	}

	// An event for an unknown account, or with a bad subject, is dropped.
	for _, subject := range []string{uuid.NewString(), "nonsense"} {
		if err := h.svc.syncAccount(bg, jobs.Event{Type: EventAccountChanged, Subject: subject}); err != nil {
			t.Errorf("syncAccount(%s) = %v", subject, err)
		}
	}
}

func TestAccountState(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name string
		row  db.ListHostingAccountsRow
		want hostingv1.AccountState
	}{
		{"removing", db.ListHostingAccountsRow{RemovedAt: &now, Placed: true}, hostingv1.AccountState_ACCOUNT_STATE_REMOVING},
		{"server removed", db.ListHostingAccountsRow{NodeRemovedAt: &now, Placed: true}, hostingv1.AccountState_ACCOUNT_STATE_SERVER_REMOVED},
		{"waiting", db.ListHostingAccountsRow{Generation: 1}, hostingv1.AccountState_ACCOUNT_STATE_WAITING},
		{"no status", db.ListHostingAccountsRow{Generation: 1, Placed: true}, hostingv1.AccountState_ACCOUNT_STATE_APPLYING},
		{"old failure", db.ListHostingAccountsRow{Generation: 2, Placed: true, ObservedGeneration: 1, State: "failed"}, hostingv1.AccountState_ACCOUNT_STATE_APPLYING},
		{"progressing", db.ListHostingAccountsRow{Generation: 2, Placed: true, ObservedGeneration: 2, State: "progressing"}, hostingv1.AccountState_ACCOUNT_STATE_APPLYING},
		{"ready", db.ListHostingAccountsRow{Generation: 2, Placed: true, ObservedGeneration: 2, State: "ready"}, hostingv1.AccountState_ACCOUNT_STATE_READY},
		{"failed", db.ListHostingAccountsRow{Generation: 2, Placed: true, ObservedGeneration: 2, State: "failed", Message: "x"}, hostingv1.AccountState_ACCOUNT_STATE_FAILED},
	}
	for _, tt := range tests {
		got, _, msg := accountState(tt.row)
		if got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
		if tt.want == hostingv1.AccountState_ACCOUNT_STATE_FAILED && msg != "x" {
			t.Errorf("%s: message %q", tt.name, msg)
		}
	}
}

// TestPersonalServerDefaults: on a personal server, a new account may use
// the whole server unless its limits are given (P1 plan, decision D1);
// elsewhere it gets the standard limits.
func TestPersonalServerDefaults(t *testing.T) {
	h := newHarness(t)
	q := h.st.Queries()
	setFacts := func(node uuid.UUID, facts string) {
		t.Helper()
		if _, err := q.SetNodeFacts(bg, db.SetNodeFactsParams{ID: node, Facts: []byte(facts), Now: h.now}); err != nil {
			t.Fatal(err)
		}
	}
	main := h.addNode("main", time.Second, "control", "web")
	setFacts(main, `{"cpus": 4, "memoryBytes": "8589934592"}`)
	want := func(a *hostingv1.Limits, cpu uint32, mem uint64, procs uint32) {
		t.Helper()
		if a.GetCpuPercent() != cpu || a.GetMemoryBytes() != mem || a.GetProcesses() != procs {
			t.Errorf("limits = %v, want %d%%, %d bytes, %d processes", a, cpu, mem, procs)
		}
	}

	// Before setup chose a profile: the standard limits.
	want(h.mustCreate("alpha", "").GetLimits(), account.DefaultCPUPercent, account.DefaultMemoryBytes, account.DefaultProcesses)

	if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte("{}"), Profile: "personal_server", Now: h.now}); err != nil {
		t.Fatal(err)
	}
	want(h.list().GetDefaultLimits(), 400, 8<<30, account.MaxProcesses)
	want(h.mustCreate("bravo", "").GetLimits(), 400, 8<<30, account.MaxProcesses)
	// Limits that are given win; the others are the whole server's.
	a, err := h.create("charlie", "", &hostingv1.Limits{CpuPercent: 150})
	if err != nil {
		t.Fatal(err)
	}
	want(a.GetLimits(), 150, 8<<30, account.MaxProcesses)

	// A server larger than the limits allow gets the largest limits; one that
	// has not reported its size, the standard ones.
	big := h.addNode("big", time.Second, "web")
	setFacts(big, `{"cpus": 128, "memoryBytes": "549755813888"}`)
	a, err = h.create("delta", big.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want(a.GetLimits(), account.MaxCPUPercent, account.MaxMemoryBytes, account.MaxProcesses)
	unknown := h.addNode("unknown", time.Second, "web")
	a, err = h.create("echo", unknown.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want(a.GetLimits(), account.DefaultCPUPercent, account.DefaultMemoryBytes, account.DefaultProcesses)

	// Another profile: the standard limits again.
	if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte("{}"), Profile: "commercial_single", Now: h.now}); err != nil {
		t.Fatal(err)
	}
	want(h.mustCreate("foxtrot", main.String()).GetLimits(), account.DefaultCPUPercent, account.DefaultMemoryBytes, account.DefaultProcesses)
}
