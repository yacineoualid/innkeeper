// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// deleting is what a server was asked to delete, and what it answers.
type deleting struct {
	asked   []*agentv1.DeleteRepositoryRequest
	parts   int // how often there is more
	refuse  *agentv1.AgentError
	offline bool
}

func (d *deleting) answer(req *agentv1.DeleteRepositoryRequest) (*agentv1.AgentResponse, error) {
	if d.offline {
		return nil, nodes.ErrOffline
	}
	d.asked = append(d.asked, req)
	if d.refuse != nil {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: d.refuse}}, nil
	}
	d.parts--
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteRepository{DeleteRepository: &agentv1.DeleteRepositoryResponse{More: d.parts >= 0}}}, nil
}

// deliver does the jobs of the hosting service, and has the servers take what
// they are told: what is removed is gone, and the rest is ready.
func (h *harness) deliver() {
	h.t.Helper()
	events := h.events
	h.events = nil
	for _, e := range events {
		for _, s := range h.hosting.Subscribers() {
			for _, typ := range s.Types {
				if typ == e.Type && strings.HasSuffix(s.Name, "-sync") {
					if err := s.Handle(bg, jobs.Event{Type: e.Type, Subject: e.Subject}); err != nil {
						h.t.Fatal(err)
					}
				}
			}
		}
	}
	h.exec("UPDATE node_objects SET observed_generation = generation, state = 'ready' WHERE NOT deleted")
	for table, kind := range map[string]string{"hosting_accounts": "account", "databases": "database", "container_apps": "container_app"} {
		h.exec("UPDATE "+table+" SET deleted_at = $1 WHERE id IN (SELECT object_id FROM node_objects WHERE kind = $2 AND deleted)", h.now, kind)
	}
	h.exec("DELETE FROM node_objects WHERE deleted")
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(bg, sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) count(sql string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.st.Pool().QueryRow(bg, "SELECT count(*) FROM "+sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// place has the server get a project that was there from the start.
func (h *harness) place(project string) {
	h.t.Helper()
	h.events = append(h.events, jobs.Event{Type: "hosting.account_changed", Subject: project})
	var ids []uuid.UUID
	if err := h.st.Pool().QueryRow(bg, "SELECT array_agg(id) FROM databases WHERE account_id = $1", project).Scan(&ids); err != nil {
		h.t.Fatal(err)
	}
	for _, id := range ids {
		h.events = append(h.events, jobs.Event{Type: "hosting.database_changed", Subject: id.String()})
	}
	h.deliver()
}

func (h *harness) leave(project string) {
	h.t.Helper()
	h.now = h.now.Add(time.Second)
	if _, err := h.st.Queries().LeaveHostingAccount(bg, db.LeaveHostingAccountParams{ID: uuid.MustParse(project), Now: h.now}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) account(project string) db.HostingAccount {
	h.t.Helper()
	a, err := h.st.Queries().GetHostingAccount(bg, uuid.MustParse(project))
	if err != nil {
		h.t.Fatal(err)
	}
	return a
}

func (h *harness) removed() []*backupv1.RemovedProject {
	h.t.Helper()
	out, err := h.svc.ListRemovedProjects(h.owner, &backupv1.ListRemovedProjectsRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	return out.GetProjects()
}

func (h *harness) bringBack(project string) (string, error) {
	h.t.Helper()
	h.now = h.now.Add(time.Second)
	r, err := h.svc.RestoreProject(h.owner, &backupv1.RestoreProjectRequest{AccountId: project})
	return r.GetLeftOut(), err
}

// gone removes a project after its last backup.
func (h *harness) gone(project string, sv *server) {
	h.t.Helper()
	h.leave(project)
	h.step() // asks for the last backup
	h.step() // starts it
	sv.end(&agentv1.BackupResult{Snapshot: strings.Repeat("1a", 32)})
	h.step()
	h.deliver()
}

func TestLastBackup(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	h.place(p)
	h.now = h.now.Add(time.Hour)
	h.leave(p)
	h.step()
	h.wantShown(p, "last waiting; manual succeeded")
	h.step()
	h.wantShown(p, "last running; manual succeeded")
	if q := sv.last(); q.GetNightly() || q.GetBeforeRestore() || q.GetPrune() || q.GetAccount() != "alice" {
		t.Errorf("asked %v", q)
	}
	wantCode(t, h.manual(p), connect.CodeFailedPrecondition, "about to be removed")
	if len(h.removed()) != 0 {
		t.Error("it is removed before its last backup is done")
	}
	h.now = h.now.Add(time.Minute)
	sv.end(&agentv1.BackupResult{Snapshot: strings.Repeat("1a", 32)})
	h.step()
	r := h.removed()
	if len(r) != 1 || r[0].GetName() != "alice" || r[0].GetServer() != "web1" || r[0].GetObstacle() != "It is still being removed from its server. That takes a moment." ||
		r[0].GetKeptUntil().AsTime().Sub(r[0].GetRemovedAt().AsTime()) != 30*24*time.Hour || r[0].GetPlace() != "/var/backups/innkeeper" ||
		r[0].GetRemovedAt().AsTime().Sub(r[0].GetBackupAt().AsTime()) != time.Minute {
		t.Errorf("removed %v", r)
	}
	h.deliver()
	if r := h.removed(); r[0].GetObstacle() != "" {
		t.Errorf("once it is gone: %v", r)
	}
	if _, err := h.svc.ListBackups(h.owner, &backupv1.ListBackupsRequest{AccountId: p}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a removed project's backups: %v", err)
	}
}

// TestLastBackupThatIsNotGood keeps the project, and says why.
func TestLastBackupThatIsNotGood(t *testing.T) {
	for name, tc := range map[string]struct {
		end  func(h *harness, sv *server)
		want string
	}{
		"failed":     {func(_ *harness, sv *server) { sv.end(&agentv1.BackupResult{Problem: "no space"}) }, "No space."},
		"incomplete": {func(_ *harness, sv *server) { sv.end(&agentv1.BackupResult{Snapshot: snapshotID, Missing: "a table"}) }, "The last backup lacks something. A table."},
		"no place": {func(h *harness, _ *server) {
			h.exec("DELETE FROM backups WHERE kind = 'last'")
			h.mustSave(directory(""), "")
		}, "There is no place for backups any longer."},
	} {
		t.Run(name, func(t *testing.T) {
			h, sv, p, _ := withBackup(t)
			h.leave(p)
			h.step()
			h.step()
			tc.end(h, sv)
			h.step()
			if a := h.account(p); a.RemovedAt != nil || a.LeavingSince != nil || a.RemovalProblem != tc.want {
				t.Errorf("the project: %+v", a)
			}
			if h.count("audit_events WHERE action = 'hosting.account_kept' AND details->>'why' = $1", tc.want) != 1 {
				t.Error("that is not audited")
			}
			// Asked again, it is forgotten.
			h.leave(p)
			if a := h.account(p); a.RemovalProblem != "" {
				t.Errorf("still %q", a.RemovalProblem)
			}
		})
	}
}

// TestLeavingWaits: a backup that goes on already is not the last one, and a
// server that is gone makes none.
func TestLeavingWaits(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.leave(p)
	h.step()
	if h.count("backups WHERE kind = 'last'") != 0 {
		t.Error("two backups at once")
	}
	h.now = h.now.Add(time.Second)
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	h.wantShown(p, "last waiting; manual succeeded; manual succeeded")
	// Kept meanwhile, it stays, and the backup is one like others.
	h.step()
	h.exec("UPDATE hosting_accounts SET leaving_since = NULL")
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	if h.account(p).RemovedAt != nil {
		t.Error("it was removed all the same")
	}
	h.leave(p)
	h.exec("UPDATE nodes SET removed_at = now()")
	h.step()
	if h.account(p).RemovedAt == nil {
		t.Error("it waits for a server that is gone")
	}
	if r := h.removed(); len(r) != 1 || r[0].GetObstacle() != "Its server was removed from Innkeeper." {
		t.Errorf("removed %v", r)
	}
}

func TestRestoreProject(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	h.addApp(p, "shop")
	services, err := proto.Marshal(&agentv1.ContainerAppSpec{Volumes: []string{"data"}})
	if err != nil {
		t.Fatal(err)
	}
	h.exec("UPDATE container_apps SET services = $1", services)
	h.exec("UPDATE hosting_accounts SET container_ids = 0")
	h.addAppNumbered(p, "plain", 2)
	h.place(p)
	_, err = h.bringBack(p)
	wantCode(t, err, connect.CodeFailedPrecondition, "the project is there")
	_, err = h.bringBack(uuid.NewString())
	wantCode(t, err, connect.CodeNotFound, "no longer kept")
	h.gone(p, sv)

	h.now = h.now.Add(10 * 24 * time.Hour)
	if left, err := h.bringBack(p); err != nil || left != "" {
		t.Fatalf("left out %q, %v", left, err)
	}
	a := h.account(p)
	if a.RemovedAt != nil || !a.Held {
		t.Errorf("the project: %+v", a)
	}
	_, err = h.bringBack(p)
	wantCode(t, err, connect.CodeFailedPrecondition, "something is being put back")
	wantCode(t, h.manual(p), connect.CodeFailedPrecondition, "data is not back yet")
	_, err = h.restore(h.list(p).GetBackups()[0].GetId(), false, file("x"))
	wantCode(t, err, connect.CodeFailedPrecondition, "data is not back yet")

	// It waits until its server has it. Nothing is wrong with its backups
	// meanwhile, and none is made.
	h.step()
	if len(sv.restoring.started) != 0 {
		t.Fatalf("asked %v", sv.restoring.started)
	}
	if out, err := h.svc.ListBackupProblems(h.owner, &backupv1.ListBackupProblemsRequest{}); err != nil || len(out.GetProblems()) != 0 {
		t.Errorf("problems %v, %v", out, err)
	}
	h.deliver()
	h.exec("DELETE FROM node_objects WHERE kind = 'database'")
	h.step()
	if len(sv.restoring.started) != 0 {
		t.Error("it did not wait for the database")
	}
	h.place(p)
	h.step()
	if len(sv.restoring.started) != 1 {
		t.Fatalf("asked %v", sv.restoring.started)
	}
	q := sv.restoring.started[0]
	if !q.GetWhole() || q.GetFolder() != "" || len(q.GetItems()) != 2 || q.GetItems()[0].GetDatabase().GetName() != "alice_shop" || q.GetItems()[1].GetContainerApp() != "shop" ||
		q.GetSource().GetSnapshot() != strings.Repeat("1a", 32) {
		t.Errorf("asked %v", q)
	}
	r := h.list(p).GetRestores()[0]
	if !r.GetWhole() || !r.GetInPlace() || len(r.GetItems()) != 3 {
		t.Errorf("shown %v", r)
	}

	// Without its data it does not run; somebody may have it run all the same,
	// or try again.
	sv.restoring.result = &agentv1.RestoreResult{Problem: "The database alice_shop could not be loaded: x."}
	h.step()
	if a := h.account(p); !a.Held {
		t.Error("it runs without its data")
	}
	h.wantRestored(p, "failed: The database alice_shop could not be loaded: x.")
	if _, err := h.bringBack(p); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.ReleaseProject(h.owner, &backupv1.ReleaseProjectRequest{AccountId: p})
	wantCode(t, err, connect.CodeFailedPrecondition, "something is being put back")
	sv.restoring.result = &agentv1.RestoreResult{Missing: "The backup does not have the volume x"}
	h.step()
	h.step()
	h.wantRestored(p, "incomplete: The backup does not have the volume x.; failed: The database alice_shop could not be loaded: x.")
	if a := h.account(p); a.Held {
		t.Error("it is held still")
	}
	// And it is backed up as it is now.
	h.wantShown(p, "nightly waiting; last succeeded; manual succeeded")
	if h.count("audit_events WHERE action = 'backup.project_restore_started'") != 2 {
		t.Error("that is not audited")
	}
}

func TestReleaseProject(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	h.place(p)
	h.gone(p, sv)
	h.exec("UPDATE hosting_accounts SET nightly_backups = false")
	h.now = h.now.Add(time.Hour)
	if _, err := h.bringBack(p); err != nil {
		t.Fatal(err)
	}
	h.deliver()
	sv.restoring.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "no disk"}
	h.step()
	h.wantRestored(p, "failed: No disk. Nothing was changed.")
	for range 2 {
		if _, err := h.svc.ReleaseProject(h.owner, &backupv1.ReleaseProjectRequest{AccountId: p}); err != nil {
			t.Fatal(err)
		}
	}
	if a := h.account(p); a.Held {
		t.Error("it is held still")
	}
	h.wantShown(p, "last succeeded; manual succeeded")
	if h.count("audit_events WHERE action = 'backup.project_released'") != 1 {
		t.Error("that is not audited once")
	}
	storetest.Happened(t, h.st, "project.created project.removed project.restored project.changed")
}

// TestRestoreProjectDuringABackup: a backup that ran when the project was
// removed is still written down as running when it is back.
func TestRestoreProjectDuringABackup(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	h.place(p)
	h.gone(p, sv)
	if _, err := h.bringBack(p); err != nil {
		t.Fatal(err)
	}
	h.deliver()
	h.exec("INSERT INTO backups (account_id, repository_id, kind, state, created_at, started_at) SELECT $1::uuid, id, 'manual', 'running', $2, $2 FROM backup_repositories WHERE account_id = $1::uuid", p, h.now)
	h.step()
	sv.restoring.result = &agentv1.RestoreResult{}
	h.step()
	h.wantRestored(p, "succeeded")
	if h.account(p).Held || h.count("backups WHERE state = 'waiting'") != 0 {
		t.Errorf("held %v, the backups are %s", h.account(p).Held, h.shown(p))
	}
}

// TestRemovedProjectsAreForgotten has the backups of a removed project deleted
// after 30 days, and all that could have brought it back.
func TestRemovedProjectsAreForgotten(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	h.place(p)
	h.exec("INSERT INTO environment_variables (account_id, name, sealed, updated_at) VALUES ($1, 'X', 'secret', now())", p)
	h.gone(p, sv)
	h.now = h.now.Add(30*24*time.Hour - time.Minute)
	h.step()
	if len(sv.deleting.asked) != 0 {
		t.Fatal("deleted too early")
	}
	h.now = h.now.Add(2 * time.Minute)
	_, err := h.bringBack(p)
	wantCode(t, err, connect.CodeFailedPrecondition, "its backups are being deleted")

	// A server that is off is asked again soon, one that cannot is after an hour.
	sv.deleting.offline = true
	h.step()
	if r := h.removed(); r[0].GetProblem() != "The server that can delete them is not connected." {
		t.Errorf("removed %v", r)
	}
	sv.deleting.offline, sv.deleting.refuse = false, &agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "the access key may not do that in this bucket"}
	h.step()
	h.step()
	if r := h.removed(); r[0].GetProblem() != "The access key may not do that in this bucket." || len(sv.deleting.asked) != 1 {
		t.Errorf("removed %v, asked %d times", r, len(sv.deleting.asked))
	}
	h.now = h.now.Add(61 * time.Minute)
	sv.deleting.refuse, sv.deleting.parts = nil, 2
	for range 3 {
		if !h.step() {
			t.Error("it does not go on soon")
		}
	}
	if len(sv.deleting.asked) != 4 || h.count("backup_repositories") != 0 || h.count("backups WHERE account_id = $1", p) != 0 {
		t.Errorf("asked %d times", len(sv.deleting.asked))
	}
	if q := sv.deleting.asked[3]; q.GetRepository() != p || q.GetPlace().GetDirectory() != "/var/backups/innkeeper" {
		t.Errorf("asked %v", q)
	}
	h.step()
	if h.step() || len(h.removed()) != 0 || h.count("environment_variables") != 0 {
		t.Errorf("something is left: %v", h.removed())
	}
	if h.count("audit_events WHERE action = 'backup.project_deleted' AND details->>'name' = 'alice' AND details->>'place' = '/var/backups/innkeeper'") != 1 {
		t.Error("that is not audited")
	}
}

func TestDeleteRemovedProject(t *testing.T) {
	remove := func(h *harness, p string) error {
		_, err := h.svc.DeleteRemovedProject(h.owner, &backupv1.DeleteRemovedProjectRequest{AccountId: p})
		return err
	}
	h, sv, p, _ := withBackup(t)
	h.place(p)
	wantCode(t, remove(h, p), connect.CodeNotFound, "no longer kept")
	h.gone(p, sv)
	if err := remove(h, p); err != nil {
		t.Fatal(err)
	}
	// Its server is gone, and with it the directory. It never said that the
	// project is, though that was waited for.
	h.exec("UPDATE hosting_accounts SET deleted_at = NULL")
	if !h.step() || len(sv.deleting.asked) != 0 {
		t.Error("it does not wait for the server")
	}
	h.exec("UPDATE nodes SET removed_at = now()")
	h.step()
	h.step()
	if len(h.removed()) != 0 || len(sv.deleting.asked) != 0 || h.count("audit_events WHERE action = 'backup.project_deleted' AND details->>'left' = 'on the server that was removed'") != 1 {
		t.Errorf("asked %v, left %v", sv.deleting.asked, h.removed())
	}

	// A bucket is there still, and the control plane's server can reach it.
	h, sv = newHarness(t)
	second := h.addServer("web2")
	h.mustSave(bucket("backups", "KEY"), "secret")
	p = h.addProject("bob", second, 0)
	h.place(p)
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.servers[second].end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	h.gone(p, h.servers[second])
	h.exec("UPDATE nodes SET removed_at = now() WHERE id = $1", second)
	if err := remove(h, p); err != nil {
		t.Fatal(err)
	}
	h.step()
	if len(sv.deleting.asked) != 1 || sv.deleting.asked[0].GetPlace().GetS3().GetSecretAccessKey() != "secret" || len(h.servers[second].deleting.asked) != 0 {
		t.Errorf("asked %v", sv.deleting.asked)
	}
}

// TestEndedProject has a project suspended as its product has ended, backed up for its people,
// removed later by Innkeeper itself, and brought back by the staff (ADR-0050).
func TestEndedProject(t *testing.T) {
	h, sv, p, _ := withBackup(t)
	id := uuid.MustParse(p)
	h.hosting = hosting.New(h.st, h.nodes, h, hosting.Config{
		Keyring: h.keyring, Now: func() time.Time { return h.now }, BackedUp: HasPlace, WakeBackups: h.svc.Wake, BackUpStopped: h.svc.BackUpStopped,
	}, slog.New(slog.DiscardHandler))
	h.svc.cfg.Projects = h.hosting
	tx := func(fn func(tx pgx.Tx, q *db.Queries) error) {
		t.Helper()
		if err := h.st.TxPgx(bg, fn); err != nil {
			t.Fatal(err)
		}
	}
	set := func(kind suspend.Kind, reason string) {
		t.Helper()
		h.now = h.now.Add(time.Second)
		tx(func(tx pgx.Tx, q *db.Queries) error {
			_, err := h.hosting.Suspend(bg, tx, q, id, kind, reason, nil, h.now)
			return err
		})
	}
	set(suspend.Staff, "It sends spam")
	h.wantShown(p, "manual succeeded")
	set(suspend.Staff, "")
	set(suspend.Unpaid, "INV-1 is not paid")
	h.wantShown(p, "suspended waiting; manual succeeded")
	set(suspend.Ended, "It ended") // while it stands still already
	set(suspend.Unpaid, "")
	h.wantShown(p, "suspended waiting; manual succeeded")
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	h.wantShown(p, "suspended succeeded; manual succeeded")

	// Another one goes on: it is as good, and nothing is lost by it.
	if err := h.manual(p); err != nil {
		t.Fatal(err)
	}
	tx(func(_ pgx.Tx, q *db.Queries) error { return h.svc.BackUpStopped(bg, q, id) })
	h.wantShown(p, "manual waiting; suspended succeeded; manual succeeded")
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()

	h.now = h.now.Add(time.Second)
	h.exec("INSERT INTO ended_projects (account_id, said_on, asked_on) VALUES ($1, now(), now())", p)
	leave := func() { tx(func(tx pgx.Tx, q *db.Queries) error { return h.hosting.Leave(bg, tx, q, id, h.now) }) }
	leave()
	leave() // it waits already
	h.step()
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	if r := h.removed(); len(r) != 1 || r[0].GetName() != h.account(p).Name {
		t.Fatalf("removed %v", r)
	}
	h.deliver()
	h.now = h.now.Add(5 * 24 * time.Hour)
	if _, err := h.bringBack(p); err != nil {
		t.Fatal(err)
	}
	if h.account(p).SuspendedAt == nil || h.count("suspensions WHERE kind = 'ended' AND at = $1", h.now) != 1 || h.count("ended_projects") != 0 {
		t.Error("it is about to be removed again at once")
	}

	// Without a place for backups, nothing is removed by itself.
	h.exec("UPDATE installation SET answers = answers - 'backups'")
	err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.hosting.Leave(bg, tx, q, id, h.now) })
	if err == nil || !strings.Contains(err.Error(), "no place for a last backup") {
		t.Errorf("without a place: %v", err)
	}
}
