// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/lately/latelytest"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// server is a server's agent: it takes one backup at a time, and ends it when
// the test says.
type server struct {
	offline bool
	// refuse and refuseTry answer the next requests with an error.
	refuse, refuseTry *agentv1.AgentError
	tried             []*agentv1.BackupPlace
	versions          *bool
	sameDisk          bool
	started           []*agentv1.StartBackupRequest
	results           map[string]*agentv1.BackupResult
	// own are those of Innkeeper itself.
	own []*agentv1.StartOwnBackupRequest
	// silent has a start not answer, though it goes through.
	silent bool
	// lost has the server forget its backups.
	lost      bool
	restoring restoring
	deleting  deleting
}

func (s *server) answer(req *agentv1.AgentRequest) (*agentv1.AgentResponse, error) {
	fail := func(e *agentv1.AgentError) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: e}}, nil
	}
	switch {
	case s.offline:
		return nil, nodes.ErrOffline
	case req.GetTryBackupPlace() != nil:
		s.tried = append(s.tried, req.GetTryBackupPlace().GetPlace())
		if s.refuseTry != nil {
			return fail(s.refuseTry)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_TryBackupPlace{TryBackupPlace: &agentv1.TryBackupPlaceResponse{SameDisk: s.sameDisk, KeepsOldVersions: s.versions}}}, nil
	case req.GetStartBackup() != nil:
		if s.refuse != nil {
			return fail(s.refuse)
		}
		s.started = append(s.started, req.GetStartBackup())
		if s.silent {
			return nil, context.DeadlineExceeded
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartBackup{StartBackup: &agentv1.StartBackupResponse{}}}, nil
	case req.GetStartOwnBackup() != nil:
		if s.refuse != nil {
			return fail(s.refuse)
		}
		s.own = append(s.own, req.GetStartOwnBackup())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartBackup{StartBackup: &agentv1.StartBackupResponse{}}}, nil
	case req.GetReadBackup() != nil && req.GetReadBackup().GetAccount() == "":
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadBackup{ReadBackup: &agentv1.ReadBackupResponse{Result: s.results[req.GetReadBackup().GetId()]}}}, nil
	case req.GetReadBackup() != nil:
		id := req.GetReadBackup().GetId()
		if s.lost || !slices.ContainsFunc(s.started, func(r *agentv1.StartBackupRequest) bool { return r.GetId() == id }) {
			return fail(&agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND})
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadBackup{ReadBackup: &agentv1.ReadBackupResponse{Result: s.results[id]}}}, nil
	}
	if req.GetDeleteRepository() != nil {
		return s.deleting.answer(req.GetDeleteRepository())
	}
	return s.answerRestore(req)
}

// last is the last backup that the server was asked for.
func (s *server) last() *agentv1.StartBackupRequest {
	if len(s.started) == 0 {
		return &agentv1.StartBackupRequest{}
	}
	return s.started[len(s.started)-1]
}

// end ends it.
func (s *server) end(r *agentv1.BackupResult) { s.results[s.last().GetId()] = r }

type harness struct {
	t       *testing.T
	st      *store.Store
	svc     *Service
	keyring *secrets.Keyring
	now     time.Time
	owner   context.Context
	servers map[uuid.UUID]*server
	node    uuid.UUID
	setup   *setup.Service
	hosting *hosting.Service
	nodes   *nodes.Service
	// events are what the hosting service has jobs do.
	events []jobs.Event
}

// Publish makes the harness take the hosting service's events.
func (h *harness) Publish(_ context.Context, _ pgx.Tx, e jobs.Event) error {
	h.events = append(h.events, e)
	return nil
}

// newHarness has one server, and a clock at noon on a day in Paris.
func newHarness(t *testing.T) (*harness, *server) {
	t.Helper()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, st: storetest.New(t), keyring: keyring, now: time.Date(2026, 6, 10, 12, 0, 0, 0, paris), servers: map[uuid.UUID]*server{}}
	latelytest.Watch(t, h.st)
	log := slog.New(slog.DiscardHandler)
	nodeSvc, err := nodes.New(bg, h.st, keyring, nodes.Config{AgentAddress: "localhost:8444"}, log)
	if err != nil {
		t.Fatal(err)
	}
	h.nodes = nodeSvc
	h.hosting = hosting.New(h.st, nodeSvc, h, hosting.Config{Keyring: keyring, Now: func() time.Time { return h.now }}, log)
	h.svc = New(h.st, Config{
		Projects: h.hosting,
		Keyring:  keyring, Location: paris, Now: func() time.Time { return h.now },
		Ask: func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
			return h.servers[node].answer(req)
		},
		AddDatabase: func(ctx context.Context, _ pgx.Tx, q *db.Queries, a db.HostingAccount, engine, name string, day time.Time, _ *uuid.UUID, _ *netip.Addr) (string, error) {
			to := name + day.Format("_0102")
			_, err := q.InsertDatabase(ctx, db.InsertDatabaseParams{AccountID: a.ID, Engine: engine, Name: to, Now: h.now})
			return to, err
		},
	}, log)
	h.setup = setup.New(h.st, keyring, setup.Config{Now: func() time.Time { return h.now }, TryBackups: h.svc.TryPlace}, log)
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(bg, `INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('owner@example.com', 'Olive Owner', 'h', now()) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	h.owner = auth.WithPrincipal(bg, &auth.Principal{UserID: id, Name: "Olive Owner", Role: auth.RoleOwner})
	h.node = h.addServer("web1")
	return h, h.servers[h.node]
}

func (h *harness) addServer(name string) uuid.UUID {
	h.t.Helper()
	id := uuid.New()
	// One after the other: Innkeeper's own backup is the first one's.
	joined := h.now.Add(-100*time.Hour + time.Duration(len(h.servers))*time.Minute)
	if _, err := h.st.Queries().InsertNode(bg, db.InsertNodeParams{
		ID: id, Name: name, Roles: []string{"control", "web"}, Now: joined, CertSerial: id.String(), CertExpiresAt: h.now.Add(time.Hour), Facts: []byte("{}"),
	}); err != nil {
		h.t.Fatal(err)
	}
	h.servers[id] = &server{results: map[string]*agentv1.BackupResult{}}
	return id
}

func (h *harness) addProject(name string, node uuid.UUID, age time.Duration) string {
	h.t.Helper()
	a, err := h.st.Queries().InsertHostingAccount(bg, db.InsertHostingAccountParams{Name: name, NodeID: node, CpuPercent: 100, MemoryBytes: 1 << 30, Processes: 100, Now: h.now.Add(-age)})
	if err != nil {
		h.t.Fatal(err)
	}
	return a.ID.String()
}

func (h *harness) save(b *setupv1.Backups, secret string) error {
	h.t.Helper()
	in := setup.Input{Answers: &setupv1.SetupAnswers{Backups: b}}
	if secret != "" {
		in.Secrets = &setupv1.SetupSecrets{S3SecretKey: &secret}
	}
	return h.setup.Save(bg, setup.Actor{Source: "console"}, in)
}

func (h *harness) mustSave(b *setupv1.Backups, secret string) {
	h.t.Helper()
	if err := h.save(b, secret); err != nil {
		h.t.Fatal(err)
	}
}

func directory(path string) *setupv1.Backups {
	return &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL, LocalPath: path}
}

func bucket(name, key string) *setupv1.Backups {
	return &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_S3, S3: &setupv1.S3Target{Endpoint: "https://s3.example.com", Region: "eu-1", Bucket: name, AccessKeyId: key}}
}

func (h *harness) step() bool {
	h.t.Helper()
	running, err := h.svc.step(bg)
	if err != nil {
		h.t.Fatal(err)
	}
	return running
}

func (h *harness) list(project string) *backupv1.ListBackupsResponse {
	h.t.Helper()
	out, err := h.svc.ListBackups(h.owner, &backupv1.ListBackupsRequest{AccountId: project})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// shown is a project's backups in short, the newest first.
func (h *harness) shown(project string) string {
	h.t.Helper()
	var out []string
	for _, b := range h.list(project).GetBackups() {
		s := strings.ToLower(strings.TrimPrefix(b.GetKind().String(), "BACKUP_KIND_") + " " + strings.TrimPrefix(b.GetState().String(), "BACKUP_STATE_"))
		if b.GetProblem() != "" {
			s += ": " + b.GetProblem()
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func (h *harness) wantShown(project, want string) {
	h.t.Helper()
	if got := h.shown(project); got != want {
		h.t.Errorf("the backups are\n%s\nwant\n%s", got, want)
	}
}

func (h *harness) manual(project string) error {
	_, err := h.svc.StartBackup(h.owner, &backupv1.StartBackupRequest{AccountId: project})
	return err
}

func wantCode(t *testing.T, err error, code connect.Code, text string) {
	t.Helper()
	if connect.CodeOf(err) != code || !strings.Contains(err.Error(), text) {
		t.Errorf("error %v, want %v with %q", err, code, text)
	}
}

func TestManualBackup(t *testing.T) {
	h, sv := newHarness(t)
	p := h.addProject("alice", h.node, 0)
	if err := h.manual(p); err == nil {
		t.Fatal("a backup without a place")
	} else {
		wantCode(t, err, connect.CodeFailedPrecondition, "choose one in Settings")
	}
	if l := h.list(p); l.GetPlace() != nil || l.GetKeep() != nil || l.GetNextAt() != nil || !l.GetNightly() {
		t.Errorf("without a place: %v", l)
	}
	sv.sameDisk = true
	h.mustSave(directory("/var/backups/innkeeper"), "")
	if len(sv.tried) != 1 || sv.tried[0].GetDirectory() != "/var/backups/innkeeper" {
		t.Errorf("tried %v", sv.tried)
	}
	if k := h.list(p).GetKeep(); k.GetDays() != 7 || k.GetWeeks() != 4 || k.GetMonths() != 6 {
		t.Errorf("they are kept for %v", k)
	}
	if l := h.list(p).GetPlace(); l.GetName() != "/var/backups/innkeeper" || !l.GetSameDisk() || l.GetOldVersions() != 0 {
		t.Errorf("the place %v", l)
	}

	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	wantCode(t, h.manual(p), connect.CodeFailedPrecondition, "already")
	h.wantShown(p, "manual waiting")
	if !h.step() {
		t.Error("nothing runs")
	}
	h.wantShown(p, "manual running")
	r := sv.last()
	if r.GetAccount() != "alice" || r.GetRepository() != p || r.GetNightly() || len(r.GetPassword()) != 64 || r.GetPrune() || r.GetCheckPart() != 0 ||
		r.GetPlace().GetDirectory() != "/var/backups/innkeeper" || r.GetKeep().GetDays() != 7 || r.GetKeep().GetWeeks() != 4 || r.GetKeep().GetMonths() != 6 {
		t.Errorf("asked %v", r)
	}
	if len(sv.tried) != 1 {
		t.Errorf("tried %d times", len(sv.tried))
	}
	h.step() // still runs
	h.now = h.now.Add(time.Minute)
	sv.end(&agentv1.BackupResult{Snapshot: "s1", Files: 3, Bytes: 100, AddedBytes: 50, StoredBytes: 70, Snapshots: &agentv1.SnapshotList{Ids: []string{"s1"}}})
	if h.step() {
		t.Error("something runs still")
	}
	l := h.list(p)
	b := l.GetBackups()[0]
	if b.GetState() != backupv1.BackupState_BACKUP_STATE_SUCCEEDED || b.GetFiles() != 3 || b.GetBytes() != 100 || b.GetAddedBytes() != 50 || l.GetStoredBytes() != 70 ||
		b.GetPlace() != "/var/backups/innkeeper" || b.GetEndedAt().AsTime().Sub(b.GetStartedAt().AsTime()) != time.Minute {
		t.Errorf("ended %v", l)
	}
	if took, err := Beside(t.Context(), h.st.Queries(), h.node); err != nil || took != 70 {
		t.Errorf("beside the projects are %d bytes, %v", took, err)
	}

	// The second one uses the same password. It is incomplete, and the first
	// is no longer in the repository.
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	if again := sv.last(); again.GetPassword() != r.GetPassword() || again.GetId() == r.GetId() {
		t.Errorf("asked %v", again)
	}
	sv.end(&agentv1.BackupResult{Snapshot: "s2", Missing: `Could not read "x"`, WhileRunning: true, Snapshots: &agentv1.SnapshotList{Ids: []string{"s2"}}})
	h.step()
	h.wantShown(p, `manual incomplete: Could not read "x".`)
	h.now = h.now.Add(time.Minute)
	// One that fails is shown, and the good ones stay.
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	sv.end(&agentv1.BackupResult{Problem: "no space"})
	h.step()
	h.wantShown(p, `manual failed: No space.; manual incomplete: Could not read "x".`)
	if l := h.list(p).GetBackups(); l[0].GetWhileRunning() || !l[1].GetWhileRunning() {
		t.Errorf("taken while the project ran: %v", l)
	}

	var n int
	var details string
	if err := h.st.Pool().QueryRow(bg, "SELECT count(*), string_agg(details::text, ' ') FROM audit_events WHERE action = 'backup.started'").Scan(&n, &details); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(details, r.GetPassword()) {
		t.Error("a password is in the audit log")
	}
	if n != 3 {
		t.Errorf("%d audit events", n)
	}
	storetest.Happened(t, h.st, "project.created backup.incomplete backup.failed")
}

func TestNightlyBackups(t *testing.T) {
	h, sv := newHarness(t)
	old := h.addProject("alice", h.node, 100*time.Hour)
	off := h.addProject("bob", h.node, 100*time.Hour)
	if _, err := h.svc.SetNightlyBackups(h.owner, &backupv1.SetNightlyBackupsRequest{AccountId: off}); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.wantShown(old, "") // there is no place
	h.mustSave(directory("/srv/b"), "")
	young := h.addProject("carol", h.node, time.Hour)

	next := h.list(old).GetNextAt().AsTime().In(h.svc.cfg.Location)
	if next.Day() != 11 || next.Hour() < 1 || next.Hour() > 4 {
		t.Errorf("the next is due %v", next)
	}
	if h.list(off).GetNextAt() != nil {
		t.Error("nightly backups that are off are due")
	}

	// Now that there is a place, what missed its last night is backed up at
	// once; what was made since waits for its first.
	done := func(id string) {
		t.Helper()
		h.step()
		sv.end(&agentv1.BackupResult{Snapshot: id})
		h.step()
	}
	done("a1")
	if r := sv.last(); !r.GetNightly() || r.GetPrune() || r.GetCheckPart() != 0 {
		t.Errorf("asked %v", r)
	}
	h.step()
	h.wantShown(old, "nightly succeeded")
	h.wantShown(young, "")
	h.wantShown(off, "")
	if len(sv.started) != 1 {
		t.Errorf("%d started", len(sv.started))
	}

	// The night: each at its minute, one at a time.
	at := map[string]time.Time{old: h.svc.nextNight(uuid.MustParse(old)), young: h.svc.nextNight(uuid.MustParse(young))}
	h.now = at[old].Add(-time.Second)
	if at[young].Before(at[old]) {
		h.now = at[young].Add(-time.Second)
	}
	h.step()
	if len(sv.started) != 1 {
		t.Error("one started early")
	}
	h.now = time.Date(2026, 6, 11, 5, 0, 0, 0, h.svc.cfg.Location)
	h.step()
	if len(sv.started) != 2 {
		t.Errorf("%d started, want one at a time", len(sv.started)-1)
	}
	sv.end(&agentv1.BackupResult{Snapshot: "x1"})
	done("x2")
	h.step()
	if len(sv.started) != 3 {
		t.Errorf("%d started in the night", len(sv.started)-1)
	}
	h.wantShown(young, "nightly succeeded")

	// A failure is tried again an hour later, three times in all.
	h.now = h.now.AddDate(0, 0, 1)
	before := len(sv.started)
	for range 300 {
		if h.step() {
			sv.end(&agentv1.BackupResult{Problem: "no space"})
		}
		h.now = h.now.Add(time.Minute)
	}
	if n := len(sv.started) - before; n != 2*nightTries {
		t.Errorf("tried %d times for two projects", n)
	}
	if got := strings.Count(h.shown(old), "failed"); got != nightTries {
		t.Errorf("%d failures are shown", got)
	}
	// A month later they are not listed any longer.
	h.now = h.now.Add(failedKept)
	for range 4 {
		done("late" + h.now.String())
		h.now = h.now.Add(time.Minute)
	}
	if got := strings.Count(h.shown(old), "failed"); got != 0 {
		t.Errorf("%d old failures are shown", got)
	}
}

func TestWeeklyTidying(t *testing.T) {
	h, sv := newHarness(t)
	p := h.addProject("alice", h.node, 100*time.Hour)
	h.mustSave(&setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL, LocalPath: "/srv/b", Keep: &setupv1.BackupRetention{Days: 3}}, "")
	if k := h.list(p).GetKeep(); k.GetDays() != 3 || k.GetWeeks() != 0 || k.GetMonths() != 0 {
		t.Errorf("they are kept for %v", k)
	}
	var parts []uint32
	prunes := 0
	for day := range 90 {
		h.step()
		r := sv.last()
		if k := r.GetKeep(); k.GetDays() != 3 || k.GetWeeks() != 0 || k.GetMonths() != 0 {
			t.Fatalf("keep %v", k)
		}
		if r.GetPrune() {
			prunes++
		}
		damage := ""
		if n := r.GetCheckPart(); n > 0 {
			parts = append(parts, n)
			if len(parts) == 2 {
				damage = "Could not read the backups back: x."
			}
		}
		sv.end(&agentv1.BackupResult{Snapshot: fmt.Sprint("s", day), Pruned: r.GetPrune(), Checked: r.GetCheckPart() > 0, Damage: damage})
		h.step()
		if got := h.list(p).GetDamage(); got != damage && len(parts) != 2 {
			t.Fatalf("day %d: damage %q", day, got)
		}
		h.now = h.now.AddDate(0, 0, 1)
	}
	if !slices.Equal(parts, []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 1, 2}) || prunes != 12 {
		t.Errorf("checked %v, pruned %d times", parts, prunes)
	}
	// By day, a backup does nothing besides.
	h.now = h.now.AddDate(0, 0, 20)
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	if r := sv.last(); r.GetNightly() || r.GetPrune() || r.GetCheckPart() != 0 {
		t.Errorf("by day %v", r)
	}
}

// TestSlowBackup: one that takes for hours gives way once another waits.
func TestSlowBackup(t *testing.T) {
	h, sv := newHarness(t)
	h.mustSave(directory("/srv/b"), "")
	slow, next, third := h.addProject("alice", h.node, 0), h.addProject("bob", h.node, 0), h.addProject("carol", h.node, 0)
	for _, id := range []string{slow, next, third} {
		if _, err := h.svc.SetNightlyBackups(h.owner, &backupv1.SetNightlyBackupsRequest{AccountId: id}); err != nil {
			t.Fatal(err)
		}
		if err := h.manual(id); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(time.Second)
	}
	h.step()
	h.now = h.now.Add(turn - time.Minute)
	h.step()
	if len(sv.started) != 1 {
		t.Fatalf("%d were started", len(sv.started))
	}
	// Now the server is asked for one of the others, and ends the slow one.
	h.now = h.now.Add(2 * time.Minute)
	sv.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY}
	h.step()
	h.wantShown(slow, "manual running")
	h.wantShown(next, "manual waiting")
	sv.refuse = nil
	sv.end(&agentv1.BackupResult{Problem: "It took more than 2 hours"})
	h.step()
	h.wantShown(slow, "manual failed: It took more than 2 hours.")
	h.wantShown(next, "manual running")
	h.wantShown(third, "manual waiting")
	if len(sv.started) != 2 {
		t.Errorf("%d were started", len(sv.started))
	}
}

func TestServersAreAskedAgain(t *testing.T) {
	h, sv := newHarness(t)
	h.mustSave(directory("/srv/b"), "")
	p := h.addProject("alice", h.node, 0)
	two := h.addServer("web2")
	q := h.addProject("bob", two, 0)
	other := h.addProject("carol", h.node, 0)
	for _, id := range []string{p, q, other} {
		if _, err := h.svc.SetNightlyBackups(h.owner, &backupv1.SetNightlyBackupsRequest{AccountId: id}); err != nil {
			t.Fatal(err)
		}
		if err := h.manual(id); err != nil {
			t.Fatal(err)
		}
		h.now = h.now.Add(time.Second)
	}
	// A server that is away holds up nobody on another.
	sv.offline = true
	h.step()
	h.wantShown(p, "manual waiting")
	h.wantShown(q, "manual running")
	sv.offline = false
	sv.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY}
	h.step()
	h.wantShown(p, "manual waiting")
	sv.refuse = nil
	// Its answer is lost, but it started: that is found out.
	sv.silent = true
	h.step()
	sv.silent = false
	h.wantShown(p, "manual running")
	h.wantShown(other, "manual waiting")
	sv.end(&agentv1.BackupResult{Snapshot: "s"})
	h.step()
	h.wantShown(p, "manual succeeded")
	h.wantShown(other, "manual running") // the next one
	// A server that forgot is believed after a while.
	sv.lost = true
	h.step()
	h.wantShown(other, "manual running")
	h.now = h.now.Add(unknownFor + time.Second)
	h.step()
	h.wantShown(other, "manual failed: The server knows nothing of the backup: it was probably interrupted.")
	// One that says nothing is given a day.
	h.servers[two].offline = true
	h.now = h.now.Add(lostAfter - time.Hour)
	h.step()
	h.wantShown(q, "manual running")
	h.now = h.now.Add(2 * time.Hour)
	h.step()
	h.wantShown(q, "manual failed: The server has not said for a day what became of the backup.")

	sv.lost = false
	for code, want := range map[agentv1.AgentError_Code]string{
		agentv1.AgentError_CODE_UNSUPPORTED: "manual failed: The server's agent is too old to make backups; update the innkeeper-agent package on it.",
		agentv1.AgentError_CODE_FAILED:      "manual failed: The disk is full.",
	} {
		h.now = h.now.Add(time.Minute)
		if err := h.manual(other); err != nil {
			t.Fatal(err)
		}
		sv.refuse = &agentv1.AgentError{Code: code, Message: "the disk is full"}
		h.step()
		if got := h.shown(other); !strings.HasPrefix(got, want) {
			t.Errorf("%v: %s", code, got)
		}
	}
	sv.refuse = nil

	// A project that goes takes its backup along.
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Queries().RemoveHostingAccount(bg, db.RemoveHostingAccountParams{ID: uuid.MustParse(p), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	n := len(sv.started)
	h.step()
	if open, err := h.st.Queries().OpenBackups(bg); err != nil || len(open) != 0 || len(sv.started) != n {
		t.Errorf("open %v, %v", open, err)
	}
	_, err := h.svc.ListBackups(h.owner, &backupv1.ListBackupsRequest{AccountId: p})
	wantCode(t, err, connect.CodeNotFound, "")
	wantCode(t, h.manual(p), connect.CodeNotFound, "")
}

func TestPlaces(t *testing.T) {
	h, sv := newHarness(t)
	p := h.addProject("alice", h.node, 0)
	run := func(snapshot string) *agentv1.StartBackupRequest {
		t.Helper()
		h.now = h.now.Add(time.Minute)
		if err := h.manual(p); err != nil {
			t.Fatal(err)
		}
		h.step()
		sv.end(&agentv1.BackupResult{Snapshot: snapshot, StoredBytes: 10, Snapshots: &agentv1.SnapshotList{Ids: []string{snapshot}}})
		h.step()
		return sv.last()
	}
	kept, notKept := true, false
	sv.versions = &notKept
	h.mustSave(bucket("first", "AK1"), "secret-1")
	if s3 := sv.tried[0].GetS3(); s3.GetEndpoint() != "https://s3.example.com" || s3.GetRegion() != "eu-1" || s3.GetBucket() != "first" || s3.GetAccessKeyId() != "AK1" || s3.GetSecretAccessKey() != "secret-1" {
		t.Errorf("tried %v", s3)
	}
	if l := h.list(p).GetPlace(); l.GetName() != "first at s3.example.com" || l.GetOldVersions() != backupv1.OldVersions_OLD_VERSIONS_NOT_KEPT {
		t.Errorf("the place %v", l)
	}
	one := run("s1")
	if s3 := one.GetPlace().GetS3(); s3.GetSecretAccessKey() != "secret-1" || s3.GetBucket() != "first" {
		t.Errorf("asked %v", s3)
	}

	// Another key for the same bucket: tried again, and the repository stays.
	sv.versions = &kept
	h.mustSave(bucket("first", "AK2"), "secret-2")
	if l := h.list(p).GetPlace(); l.GetOldVersions() != backupv1.OldVersions_OLD_VERSIONS_KEPT || len(sv.tried) != 2 {
		t.Errorf("the place %v, tried %d times", l, len(sv.tried))
	}
	two := run("s2")
	if two.GetPlace().GetS3().GetSecretAccessKey() != "secret-2" || two.GetPassword() != one.GetPassword() {
		t.Errorf("asked %v", two)
	}
	h.wantShown(p, "manual succeeded") // s1 is gone from the repository

	// How long to keep them is no reason to try the place again.
	b := bucket("first", "AK2")
	b.Keep = &setupv1.BackupRetention{Days: 30, Weeks: 8, Months: 12}
	h.mustSave(b, "")
	if len(sv.tried) != 2 {
		t.Errorf("tried %d times", len(sv.tried))
	}

	// Another place has a repository of its own. The first one's backups are
	// listed still, and are not taken for gone.
	h.mustSave(directory("/srv/b"), "")
	three := run("d1")
	if three.GetPassword() == one.GetPassword() || three.GetPlace().GetDirectory() != "/srv/b" {
		t.Errorf("asked %v", three)
	}
	l := h.list(p)
	if len(l.GetBackups()) != 2 || l.GetBackups()[0].GetPlace() != "/srv/b" || l.GetBackups()[1].GetPlace() != "first at s3.example.com" {
		t.Errorf("backups %v", l)
	}
	// And back.
	h.mustSave(bucket("first", "AK2"), "")
	if four := run("s4"); four.GetPassword() != one.GetPassword() {
		t.Error("the first repository has another password")
	}

	// A place that does not work is not saved.
	sv.refuseTry = &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "there is no such bucket"}
	if err := h.save(bucket("missing", "AK2"), ""); err == nil || !strings.Contains(err.Error(), "this place cannot be used: there is no such bucket") {
		t.Errorf("a missing bucket: %v", err)
	}
	if l := h.list(p).GetPlace(); l.GetName() != "first at s3.example.com" {
		t.Errorf("the place %v", l)
	}
	sv.refuseTry = nil
	sv.offline = true
	if err := h.save(directory("/srv/c"), ""); err != nil { // setup is not finished
		t.Errorf("in the wizard, with the server away: %v", err)
	}
	if _, err := h.st.Pool().Exec(bg, "UPDATE installation SET setup_finished_at = now()"); err != nil {
		t.Fatal(err)
	}
	if err := h.save(directory("/srv/d"), ""); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("in Settings, with the server away: %v", err)
	}
	sv.offline = false

	// A place that was saved without being tried is tried before its first
	// backup.
	n := len(sv.tried)
	h.now = h.now.Add(time.Minute)
	sv.refuseTry = &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "/srv is a link: name the directory itself"}
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	if got := h.shown(p); !strings.HasPrefix(got, "manual failed: /srv is a link: name the directory itself.;") || len(sv.tried) != n+1 {
		t.Errorf("an untried place: %s", got)
	}

	// Nor does a wrong key for an earlier bucket take the good one's place.
	sv.refuseTry = &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "the secret key is not the access key's"}
	if err := h.save(bucket("first", "AK3"), "wrong"); err == nil {
		t.Error("a wrong key was saved")
	}
	row, err := h.st.Queries().FindBackupPlace(bg, location(bucket("first", "")))
	if secret, openErr := h.svc.secretOf(row); err != nil || openErr != nil || row.AccessKeyID != "AK2" || secret != "secret-2" {
		t.Errorf("the earlier bucket's key is %s %q, %v, %v", row.AccessKeyID, secret, err, openErr)
	}
	sv.refuseTry = nil

	// What opens them without Innkeeper, the newest repository first.
	access, err := h.svc.Access(bg, "alice")
	if err != nil || len(access) != 3 {
		t.Fatalf("access %v, %v", access, err)
	}
	if a := access[2]; a.Repository != "s3:https://s3.example.com/first/innkeeper/projects/"+p || a.Password != one.GetPassword() || a.AccessKeyID != "AK2" || a.Place != "first at s3.example.com" || a.Removed {
		t.Errorf("a bucket's %+v", a)
	}
	if a := access[1]; a.Repository != "/srv/b/projects/"+p || a.Password != three.GetPassword() || a.AccessKeyID != "" {
		t.Errorf("a directory's %+v", a)
	}
	if _, err := h.svc.Access(bg, "nobody"); err == nil {
		t.Error("access to a project that never was")
	}

	// Nowhere, or a place that is for later: nothing is backed up.
	for _, b := range []*setupv1.Backups{
		{Target: setupv1.BackupTarget_BACKUP_TARGET_NONE},
		{Target: setupv1.BackupTarget_BACKUP_TARGET_REMOTE, Remote: &setupv1.RemoteTarget{Host: "h.example.com", User: "u", Path: "/x"}},
	} {
		h.mustSave(b, "")
		if got, err := h.svc.GetBackupPlace(h.owner, &backupv1.GetBackupPlaceRequest{}); err != nil || got.GetPlace() != nil {
			t.Errorf("%v: %v, %v", b.GetTarget(), got, err)
		}
		wantCode(t, h.manual(p), connect.CodeFailedPrecondition, "no place")
	}
	// The secrets are sealed.
	var dump string
	if err := h.st.Pool().QueryRow(bg, "SELECT (SELECT string_agg(p::text, ' ') FROM backup_places p) || (SELECT string_agg(r::text, ' ') FROM backup_repositories r)").Scan(&dump); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-1", "secret-2", one.GetPassword(), fmt.Sprintf("%x", "secret-1"), fmt.Sprintf("%x", one.GetPassword())} {
		if strings.Contains(dump, secret) {
			t.Error("a secret is in the database")
		}
	}
}

func TestNightsInSummerTime(t *testing.T) {
	h, _ := newHarness(t)
	id := uuid.MustParse("00000000-0000-4000-8000-00000000005a") // 1:90, which is 2:30
	for _, tc := range []struct{ now, last, next string }{
		{"2026-06-10 12:00", "2026-06-10 02:30 +0200", "2026-06-11 02:30 +0200"},
		{"2026-06-10 02:29", "2026-06-09 02:30 +0200", "2026-06-10 02:30 +0200"},
		{"2026-06-10 02:30", "2026-06-10 02:30 +0200", "2026-06-11 02:30 +0200"},
		// The night when 2:30 does not exist, and the one when it does twice.
		{"2026-03-28 12:00", "2026-03-28 02:30 +0100", "2026-03-29 03:30 +0200"},
		{"2026-10-24 12:00", "2026-10-24 02:30 +0200", "2026-10-25 02:30 +0100"},
	} {
		var err error
		if h.now, err = time.ParseInLocation("2006-01-02 15:04", tc.now, h.svc.cfg.Location); err != nil {
			t.Fatal(err)
		}
		const f = "2006-01-02 15:04 -0700"
		if last, next := h.svc.lastNight(id).Format(f), h.svc.nextNight(id).Format(f); last != tc.last || next != tc.next {
			t.Errorf("at %s: %s and %s, want %s and %s", tc.now, last, next, tc.last, tc.next)
		}
	}
}

func TestProjectConfiguration(t *testing.T) {
	h, sv := newHarness(t)
	p, other := h.addProject("alice", h.node, 0), h.addProject("bob", h.node, 0)
	for _, sql := range []string{
		"INSERT INTO sites (id, account_id, name, kind, https, created_at, updated_at) VALUES (gen_random_uuid(), '%s', '%s-shop', 'static', true, now(), now())",
		"INSERT INTO databases (account_id, engine, name, created_at, updated_at) VALUES ('%s', 'mariadb', '%s_shop', now(), now())",
	} {
		for id, name := range map[string]string{p: "alice", other: "bob"} {
			if _, err := h.st.Pool().Exec(bg, fmt.Sprintf(sql, id, name)); err != nil {
				t.Skipf("the tables changed: %v", err)
			}
		}
	}
	h.mustSave(directory("/srv/b"), "")
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	var got struct {
		Format int                         `json:"format"`
		Tables map[string][]map[string]any `json:"tables"`
	}
	body := sv.last().GetConfiguration()
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Format != 1 || len(got.Tables["hosting_accounts"]) != 1 || got.Tables["hosting_accounts"][0]["name"] != "alice" ||
		len(got.Tables["sites"]) != 1 || got.Tables["sites"][0]["name"] != "alice-shop" || len(got.Tables["databases"]) != 1 || strings.Contains(string(body), "bob") {
		t.Errorf("configuration %s", body)
	}
}

// TestProjectConfigurationHasEveryTable follows the foreign keys from a
// project: a table that belongs to projects must be in their configuration.
func TestProjectConfigurationHasEveryTable(t *testing.T) {
	st := storetest.New(t)
	// Somebody is a reseller by a product, as somebody else has a project by one: this leads away from the project.
	rows, err := st.Pool().Query(bg, `WITH RECURSIVE t AS (
  SELECT 'hosting_accounts'::regclass::oid AS oid
  UNION SELECT c.conrelid FROM pg_constraint c JOIN t ON c.confrelid = t.oid WHERE c.contype = 'f' AND c.conrelid <> 'resellers'::regclass)
SELECT oid::regclass::text FROM t ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	sql, err := os.ReadFile("../store/queries/backups.sql")
	if err != nil {
		t.Fatal(err)
	}
	query := string(sql)[strings.Index(string(sql), "-- name: ProjectConfiguration"):]
	n := 0
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(table, "backup") || table == "restores" || table == "recovery_key" || table == "removed_site_domains" || table == "zone_sites" || table == "zone_mail" || table == "zone_challenges" {
			continue // of the backups themselves, of removed projects, or made from the rest
		}
		if strings.HasSuffix(table, "_samples") || table == "page_views" || table == "site_faces" || table == "site_checks" || table == "alerts" || strings.HasPrefix(table, "wordpress_") {
			continue // what the project did, and not what it is
		}
		if strings.HasPrefix(table, "update_run") {
			continue // of Innkeeper itself, whose own backup comes first
		}
		if table == "invitations" || table == "database_tool_sessions" || table == "mail_let_go" || table == "mailbox_openings" {
			continue // over within days, or an hour
		}
		if table == "subscriptions" || table == "cancellations" || table == "price_offers" || table == "orders" || table == "order_texts" || strings.HasPrefix(table, "invoice") || table == "late_projects" || table == "ended_projects" || table == "withdrawals" || table == "renewal_notices" || table == "domains" || table == "order_domains" {
			continue // the customer's: whoever may read the project's backup may not know prices, or who the holder of a domain is
		}
		if strings.HasPrefix(table, "ticket") || table == "support_email_texts" || strings.HasPrefix(table, "ai_") {
			continue // between whoever asked and the host, and what a model was asked about it: others who may read the backup do not read that
		}
		if strings.HasPrefix(table, "status_") {
			continue // about servers, by way of their alerts
		}
		if strings.HasPrefix(table, "program") {
			continue // the customer's, or the host's: a key that was ended does not come back with a backup
		}
		if strings.HasPrefix(table, "elsewhere_") || table == "sign_in_links" || table == "sessions" {
			continue // of a program, by way of which its people came in: in a backup of the project, they would read that
		}
		if table == "reported_projects" {
			continue // the staff's: the customer does not read what was reported, and when
		}
		if table == "mail_fetches" {
			continue // with somebody's password for another server, and over within weeks: nothing is fetched by itself after a restore
		}
		if table == "brought_archives" {
			continue // an archive on its way into the project, which stays for some weeks at most
		}
		if table == "moves" || table == "move_comparisons" || table == "switches" || table == "old_moved" {
			continue // the staff's: how the project came here. What it has is in its own tables
		}
		n++
		if !regexp.MustCompile(`SELECT '` + table + `'(::text AS table_name)?, to_jsonb\(t\)( AS content)? FROM ` + table + ` t\b`).MatchString(query) {
			t.Errorf("the table %s is not in the query ProjectConfiguration", table)
		}
	}
	if n < 14 {
		t.Errorf("only %d tables", n)
	}
}

func TestRunStops(t *testing.T) {
	h, sv := newHarness(t)
	h.mustSave(directory("/srv/b"), "")
	p := h.addProject("alice", h.node, 0)
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { h.svc.Run(ctx); close(done) }()
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if strings.Contains(h.shown(p), "running") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if sv.last().GetAccount() != "alice" {
		t.Error("the backup did not start at once")
	}
}
