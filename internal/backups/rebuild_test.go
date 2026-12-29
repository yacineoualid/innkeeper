// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// backedUp has a project backed up, and returns the backup's ID.
func (h *harness) backedUp(project string, sv *server, snapshot string) uuid.UUID {
	h.t.Helper()
	h.now = h.now.Add(time.Minute)
	if err := h.manual(project); err != nil {
		h.t.Fatal(err)
	}
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: strings.Repeat(snapshot, 64), Files: 3})
	h.step()
	return uuid.MustParse(h.list(project).GetBackups()[0].GetId())
}

func (h *harness) rebuild(r Rebuild) (Rebuilt, error) {
	h.t.Helper()
	h.now = h.now.Add(time.Hour)
	set := setup.New(h.st, h.keyring, setup.Config{Now: func() time.Time { return h.now }, Events: h}, h.svc.log)
	return h.svc.Rebuild(bg, h.nodes, set, r)
}

// spec is what a server hears of a project.
func (h *harness) spec(project string) (*agentv1.AccountSpec, db.NodeObject) {
	h.t.Helper()
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: h.account(project).NodeID, Kind: nodes.KindAccount, ObjectID: uuid.MustParse(project)})
	if err != nil {
		h.t.Fatal(err)
	}
	spec := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(o.Spec, spec); err != nil {
		h.t.Fatal(err)
	}
	return spec.GetAccount(), o
}

func returning(list []ReturningProject) string {
	var out []string
	for _, p := range list {
		at := "never"
		if p.BackupAt != nil {
			at = p.BackupAt.UTC().Format("02 15:04")
		}
		out = append(out, p.Name+" "+at)
	}
	return strings.Join(out, ", ")
}

// TestRebuildOnANewServer: the server is lost with its disk, and the backups
// are in a bucket.
func TestRebuildOnANewServer(t *testing.T) {
	h, sv := ownHarness(t)
	other := h.addServer("web2")
	alice, bob, carol, dave := h.addProject("alice", h.node, 0), h.addProject("bob", h.node, 0), h.addProject("carol", other, 0), h.addProject("dave", h.node, 0)
	if _, err := h.st.Queries().InsertDatabase(bg, db.InsertDatabaseParams{AccountID: uuid.MustParse(alice), Engine: "mariadb", Name: "alice_shop", Now: h.now}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{alice, bob, carol, dave} {
		h.place(p)
	}
	h.mustSave(bucket("b-1", "AKIA1"), "old-secret")
	known := h.backedUp(alice, sv, "a")
	gone := h.backedUp(alice, sv, "b")
	// Innkeeper itself is backed up. In the copy of the database, that waits.
	h.step()
	own := sv.own[len(sv.own)-1]
	h.exec("UPDATE backups SET state = 'waiting', repository_id = NULL, started_at = NULL, ended_at = NULL WHERE id = $1", own.GetId())
	// And one of bob's goes on, and he is about to be removed.
	if err := h.manual(bob); err != nil {
		t.Fatal(err)
	}
	h.leave(bob)
	h.exec("INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at) SELECT 'x', id, now(), now(), now(), now() + interval '1 day' FROM users")
	var ownRow uuid.UUID
	if err := h.st.Pool().QueryRow(bg, "SELECT id FROM backup_repositories WHERE account_id IS NULL").Scan(&ownRow); err != nil {
		t.Fatal(err)
	}
	if own.GetRepository() != ownRow.String() {
		t.Fatal("not its repository")
	}

	at := h.now.Add(10 * time.Minute).UTC().Truncate(time.Second)
	later := FoundBackup{ID: uuid.New(), Snapshot: strings.Repeat("c", 64), Nightly: true, At: at, EndedAt: at.Add(time.Minute), Files: 9, Bytes: 90, Added: 5}
	ownFound := FoundBackup{ID: uuid.MustParse(own.GetId()), Snapshot: strings.Repeat("d", 64), Nightly: true, At: at, EndedAt: at}
	key := h.keyring
	r := Rebuild{
		Server: h.node, New: true, Repository: ownRow, Place: ownbackup.Place{Endpoint: "https://s3.example.com", Bucket: "b-1"}, AccessKeyID: "AKIA2", Secret: "new-secret",
		Backup: ownFound.ID, Own: []FoundBackup{ownFound},
		Projects: map[uuid.UUID][]FoundBackup{uuid.MustParse(alice): {later, {ID: known, Snapshot: strings.Repeat("a", 64), At: at.Add(-time.Hour), EndedAt: at}}},
	}
	got, err := h.rebuild(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := "alice " + at.Format("02 15:04") + ", bob never, dave never"; returning(got.Projects) != want {
		t.Errorf("coming back %q, want %q", returning(got.Projects), want)
	}
	if !slices.Equal(got.Servers, []string{"web2"}) {
		t.Errorf("the other servers: %q", got.Servers)
	}

	// The projects of the lost server are held, and it hears so with the first
	// it hears; the other server's go on.
	for project, held := range map[string]bool{alice: true, bob: true, carol: false, dave: true} {
		spec, o := h.spec(project)
		a := h.account(project)
		if a.Held != held || spec.GetHeld() != held || o.Generation != a.Generation || held && (o.ObservedGeneration != 0 || o.State != "") {
			t.Errorf("%s: %+v, %v, %+v", a.Name, a.Held, spec, o)
		}
	}
	if a := h.account(bob); a.LeavingSince != nil {
		t.Error("bob is still to be removed")
	}
	// Its backups are those that are there.
	h.wantShown(alice, "nightly succeeded; manual succeeded")
	if b := h.list(alice).GetBackups()[0]; b.GetId() != later.ID.String() || b.GetFiles() != 9 || !b.GetCreatedAt().AsTime().Equal(at) {
		t.Errorf("the one that was found: %v", b)
	}
	if h.count("backups WHERE id = $1", gone) != 0 {
		t.Error("a backup that is gone is still listed")
	}
	h.wantShown(bob, "manual failed: "+cutShort)
	if b := h.own().GetBackups()[0]; b.GetId() != own.GetId() || b.GetState() != backupv1.BackupState_BACKUP_STATE_SUCCEEDED {
		t.Errorf("Innkeeper's own is %v", b)
	}
	// They go on in the same place, with the new key.
	answers, err := setup.BackupAnswers(bg, h.st.Queries())
	if err != nil || answers.GetS3().GetAccessKeyId() != "AKIA2" || answers.GetS3().GetRegion() != "eu-1" || answers.GetTarget() != setupv1.BackupTarget_BACKUP_TARGET_S3 {
		t.Errorf("the settings: %v, %v", answers, err)
	}
	if secret, err := setup.S3Secret(bg, h.st.Queries(), key); err != nil || secret != "new-secret" {
		t.Errorf("the secret is %q, %v", secret, err)
	}
	// Whoever was signed in signs in again.
	if h.count("sessions") != 0 {
		t.Error("somebody is still signed in")
	}
	// The server's certificate is the one that it got.
	if n, err := h.st.Queries().GetNode(bg, h.node); err != nil || n.CertSerial != pki.Serial(got.Certificate) || !got.Key.PublicKey.Equal(got.Certificate.PublicKey) || n.RestoredAt == nil {
		t.Errorf("the server %+v, %v", n, err)
	}
	if n := h.count("audit_events WHERE action = 'backup.innkeeper_restored' AND details->>'new_server' = 'true' AND details->>'projects' = '3' AND details::text NOT LIKE '%secret%' AND details->>'made_at' = $1", at.Format(time.RFC3339)); n != 1 {
		t.Errorf("%d events", n)
	}

	// Nothing starts before the server has the account and what it needs.
	h.step()
	if len(sv.restoring.started) != 0 {
		t.Error("a restore started on a server that has nothing yet")
	}
	h.exec("UPDATE node_objects SET observed_generation = generation, state = 'ready' WHERE kind = 'account'")
	h.step()
	if len(sv.restoring.started) != 0 {
		t.Error("a restore started before the server had the database")
	}
	h.exec("UPDATE node_objects SET observed_generation = generation, state = 'ready' WHERE kind = 'database'")
	h.step()
	if len(sv.restoring.started) != 1 {
		t.Fatal("no restore started")
	}
	last := sv.restoring.started[0]
	if !last.GetWhole() || last.GetSource().GetSnapshot() != later.Snapshot || last.GetSource().GetPlace().GetS3().GetSecretAccessKey() != "new-secret" {
		t.Errorf("asked for %v", last)
	}
	list, err := h.svc.Returning(bg)
	if err != nil || fmt.Sprint(list) != "[{alice false } {bob true It has no backup.} {dave true It has no backup.}]" {
		t.Errorf("returning: %v, %v", list, err)
	}
	sv.restoring.result = &agentv1.RestoreResult{}
	h.step()
	if h.account(alice).Held {
		t.Error("alice does not run")
	}
	// No backup of the night before is made up for by Innkeeper itself.
	if n := len(sv.own); n != 1 {
		t.Errorf("%d backups of Innkeeper itself", n)
	}
}

// TestRebuildOnTheSameServer: only the database was damaged.
func TestRebuildOnTheSameServer(t *testing.T) {
	h, sv := ownHarness(t)
	alice, bob := h.addProject("alice", h.node, 0), h.addProject("bob", h.node, 0)
	for _, p := range []string{alice, bob} {
		if _, err := h.st.Queries().InsertDatabase(bg, db.InsertDatabaseParams{AccountID: uuid.MustParse(p), Engine: "mariadb", Name: h.account(p).Name + "_shop", Now: h.now}); err != nil {
			t.Fatal(err)
		}
		h.place(p)
	}
	h.exec("UPDATE node_objects SET observed_generation = generation, state = 'ready' WHERE node_id = $1", h.node)
	h.mustSave(directory("/srv/b"), "")
	h.backedUp(alice, sv, "a")
	h.backedUp(bob, sv, "b")
	var own uuid.UUID
	h.step()
	if err := h.st.Pool().QueryRow(bg, "SELECT id FROM backup_repositories WHERE account_id IS NULL").Scan(&own); err != nil {
		t.Fatal(err)
	}
	before := h.account(alice)
	r := Rebuild{Server: h.node, Here: []uuid.UUID{uuid.MustParse(alice)}, Repository: own, Place: ownbackup.Place{Directory: "/mnt/b"}, Addresses: []netip.Addr{netip.MustParseAddr("8.8.8.8")}}
	bad := r
	bad.Server = uuid.New()
	if _, err := h.rebuild(bad); err == nil {
		t.Error("a server was taken that the database does not know")
	}
	bad = r
	bad.Repository = uuid.New()
	if _, err := h.rebuild(bad); err == nil {
		t.Error("a repository was taken that the database does not know")
	}
	got, err := h.rebuild(r)
	if err != nil {
		t.Fatal(err)
	}
	// Bob was removed after the backup: he comes back with his data.
	if p := returning(got.Projects); !strings.HasPrefix(p, "bob ") || strings.Contains(p, "never") || strings.Contains(p, "alice") {
		t.Errorf("coming back %q", p)
	}
	if a := h.account(alice); a.Held || a.Generation != before.Generation {
		t.Errorf("alice is %+v", a)
	}
	if _, o := h.spec(alice); o.State != "ready" {
		t.Errorf("what the server said is forgotten: %+v", o)
	}
	// Bob's database is no longer there, whatever was said of it.
	for project, want := range map[string]int{alice: 1, bob: 0} {
		if n := h.count("node_objects o JOIN databases d ON d.id = o.object_id WHERE o.kind = 'database' AND o.state = 'ready' AND d.account_id = '" + project + "'"); n != want {
			t.Errorf("%d databases of %s are ready, want %d", n, project, want)
		}
	}
	// The backups are listed as they were, as their repositories were not read,
	// and found under the directory's new name.
	h.wantShown(alice, "manual succeeded")
	if b, err := setup.BackupAnswers(bg, h.st.Queries()); err != nil || b.GetLocalPath() != "/mnt/b" {
		t.Errorf("the settings: %v, %v", b, err)
	}
	if n := h.count("backup_places WHERE directory = '/mnt/b' AND tried_at IS NULL"); n != 1 {
		t.Error("the place is not the new one")
	}
	if len(got.Addresses) != 0 {
		t.Errorf("the addresses %v", got.Addresses)
	}
	if h.wantRestored(bob, "waiting"); !h.account(bob).Held {
		t.Error("bob runs without his data")
	}

	// It said nothing of a certificate, so it got a new one. That one it keeps.
	if got.Certificate == nil || got.Key == nil {
		t.Fatal("the server has no certificate")
	}
	r.Certificate = got.Certificate.Raw
	// Bills came by themselves. The database does not know those since the backup.
	if got.BillingHeld {
		t.Error("bills were held where there are none")
	}
	h.exec(`WITH s AS (INSERT INTO sellers (legal_name, address_lines, city, country, currency, created_at, updated_at) VALUES ('Ada', '{A street}', 'Berlin', 'DE', 'EUR', now(), now()) RETURNING id)
		INSERT INTO billing_settings (seller_id, due_days, footer, automatic, late_from, updated_at) SELECT id, 14, '', true, '2026-01-01', now() FROM s`)
	h.exec(`INSERT INTO shop_settings (seller_id, open, updated_at) SELECT id, true, now() FROM sellers`)
	// A project was to get what changes on an old server each night. It may be live since.
	h.exec(`WITH o AS (INSERT INTO old_servers (node_id, host, port, nightly, created_at) VALUES ($1, 'old.example', 22, true, now()) RETURNING id)
		INSERT INTO moves (node_id, arrival, state, again, by_itself, old_server_id, old_user, account_id, created_at, started_at) SELECT $1, 'alice', 'waiting', true, true, o.id, 'alice', $2, now(), now() FROM o`, h.node, alice)
	h.exec(`UPDATE hosting_accounts SET arriving = true WHERE id = $1`, alice)
	again, err := h.rebuild(r)
	if n := h.count("billing_settings WHERE automatic OR late_from IS NOT NULL OR restored_from IS NULL OR copied_at IS NULL"); err == nil && (!again.BillingHeld || n != 0) {
		t.Error("bills or letters go on by themselves")
	}
	if n := h.count("old_servers o, moves m, hosting_accounts a WHERE a.id = m.account_id AND (o.nightly OR NOT o.paused OR m.again OR m.state <> 'moved' OR a.arriving)"); err == nil && n != 0 {
		t.Error("a project would be overwritten with what is on its old server")
	}
	if n := h.count("shop_settings WHERE open"); err == nil && n != 0 {
		t.Error("the shop is open, and would write bills with numbers that were used")
	}
	if n, nerr := h.st.Queries().GetNode(bg, h.node); err != nil || nerr != nil || again.Key != nil || again.Certificate != nil || n.CertSerial != pki.Serial(got.Certificate) {
		t.Errorf("its certificate was replaced: %+v, %v, %v", n, err, nerr)
	}
}

// TestRebuildFromAnotherPlace: a project's newest backup is where nobody gets at
// it any longer.
func TestRebuildFromAnotherPlace(t *testing.T) {
	h, sv := ownHarness(t)
	alice := h.addProject("alice", h.node, 0)
	h.place(alice)
	h.mustSave(bucket("b-1", "AKIA1"), "s")
	h.backedUp(alice, sv, "a")
	h.mustSave(directory("/srv/lost"), "")
	h.backedUp(alice, sv, "b")
	h.mustSave(bucket("b-1", "AKIA1"), "s")
	h.step()
	var own uuid.UUID
	if err := h.st.Pool().QueryRow(bg, "SELECT r.id FROM backup_repositories r JOIN backup_places p ON p.id = r.place_id WHERE r.account_id IS NULL AND p.kind = 's3'").Scan(&own); err != nil {
		t.Fatal(err)
	}
	r := Rebuild{Server: h.node, New: true, Repository: own, Place: ownbackup.Place{Endpoint: "https://s3.example.com", Bucket: "b-1"}, AccessKeyID: "AKIA1", Secret: "s"}
	snapshot := func() (s string) {
		t.Helper()
		if err := h.st.Pool().QueryRow(bg, "SELECT b.snapshot FROM restores r JOIN backups b ON b.id = r.backup_id WHERE r.state = 'waiting'").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s[:1]
	}
	if _, err := h.rebuild(r); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(); got != "a" {
		t.Errorf("it comes back from %s", got)
	}
	// If its disk is in this server, that is the one. And once more is no harm.
	r.Directories = []string{"/srv/lost"}
	if _, err := h.rebuild(r); err != nil {
		t.Fatal(err)
	}
	if got := snapshot(); got != "b" {
		t.Errorf("with the disk, it comes back from %s", got)
	}
}
