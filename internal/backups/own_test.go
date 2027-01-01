// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// ownHarness is one whose control plane backs itself up.
func ownHarness(t *testing.T) (*harness, *server) {
	t.Helper()
	h, sv := newHarness(t)
	dir := t.TempDir()
	h.svc.cfg.HandoverDir, h.svc.cfg.KeyFile, h.svc.cfg.PublicURL = filepath.Join(dir, "backup"), filepath.Join(dir, "kek"), "https://panel.example.com"
	h.svc.cfg.DumpDatabase = func(_ context.Context, file string) error { return os.WriteFile(file, []byte("a dump"), 0o600) }
	if err := os.WriteFile(h.svc.cfg.KeyFile, []byte("the key"), 0o600); err != nil {
		t.Fatal(err)
	}
	return h, sv
}

func (s *server) endOwn(r *agentv1.BackupResult) { s.results[s.own[len(s.own)-1].GetId()] = r }

func (h *harness) own() *backupv1.GetOwnBackupResponse {
	h.t.Helper()
	r, err := h.svc.GetOwnBackup(h.owner, &backupv1.GetOwnBackupRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *harness) handedOver() []string {
	h.t.Helper()
	files, err := filepath.Glob(filepath.Join(h.svc.cfg.HandoverDir, "*", "*"))
	if err != nil {
		h.t.Fatal(err)
	}
	for i, f := range files {
		files[i] = filepath.Base(f)
	}
	return files
}

func TestOwnBackup(t *testing.T) {
	h, sv := ownHarness(t)
	h.step()
	if len(sv.own) != 0 || h.own().GetPlace() != nil || h.own().GetNextAt() != nil {
		t.Errorf("without a place: %v, %v", sv.own, h.own())
	}
	if _, err := h.svc.StartOwnBackup(h.owner, nil); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("by hand without a place: %v", err)
	}
	// Once there is one, it is made at once.
	h.mustSave(directory("/srv/b"), "")
	if !h.step() || len(sv.own) != 1 {
		t.Fatalf("started %v", sv.own)
	}
	r := sv.own[0]
	if !regexp.MustCompile(`^([0-9A-Z]{4}-){7}[0-9A-Z]{4}$`).MatchString(r.GetPassword()) || r.GetPlace().GetDirectory() != "/srv/b" || !r.GetNightly() || r.GetKeep().GetDays() != 7 || r.GetPrune() {
		t.Errorf("asked %v", r)
	}
	if got := h.handedOver(); !slices.Equal(got, []string{"README.txt", "database.dump", "installation.json", "kek", "repositories.json"}) {
		t.Errorf("handed over %q", got)
	}
	if fi, err := os.Stat(filepath.Join(h.svc.cfg.HandoverDir, r.GetId(), "kek")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the key: %v, %v", fi, err)
	}
	// What a restore must know before it changes anything.
	about := func(id string) (i ownbackup.Installation) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(h.svc.cfg.HandoverDir, id, "installation.json")) //nolint:gosec // a test's
		if err == nil {
			err = json.Unmarshal(b, &i)
		}
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	newest, err := store.Newest()
	if i := about(r.GetId()); err != nil || i.Format != ownbackup.Format || i.Database != newest || i.ServerID != h.node.String() || i.Server != "web1" || !i.MadeAt.Equal(h.now) ||
		i.PublicURL != "https://panel.example.com" || i.Repository != "/srv/b/control-plane/"+r.GetRepository() || len(i.Projects) != 0 {
		t.Errorf("it says %+v, %v", i, err)
	}
	if b := h.own().GetBackups(); len(b) != 1 || b[0].GetState() != backupv1.BackupState_BACKUP_STATE_RUNNING || b[0].GetPlace() != "/srv/b" {
		t.Errorf("listed %v", b)
	}
	if _, err := h.svc.StartOwnBackup(h.owner, nil); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "already") {
		t.Errorf("by hand meanwhile: %v", err)
	}
	h.step()
	sv.endOwn(&agentv1.BackupResult{Snapshot: "o1", Files: 9, Bytes: 500_000, StoredBytes: 123, Snapshots: &agentv1.SnapshotList{Ids: []string{"o1"}}})
	if h.step() {
		t.Error("it runs still")
	}
	if got := h.handedOver(); len(got) != 0 {
		t.Errorf("%q stay after the backup", got)
	}
	if own := h.own(); own.GetBackups()[0].GetState() != backupv1.BackupState_BACKUP_STATE_SUCCEEDED || own.GetStoredBytes() != 123 || own.GetNextAt().AsTime().In(h.svc.cfg.Location).Format("02 15:04") != "11 05:30" {
		t.Errorf("then %v", own)
	}
	h.step()
	if len(sv.own) != 1 {
		t.Error("it is made again and again")
	}

	// A project's first backup makes a password, which only a later backup of
	// Innkeeper itself has. It waits until projects are done.
	alice := h.addProject("alice", h.node, 100*time.Hour)
	h.now = h.now.Add(time.Minute)
	h.step()
	if len(sv.started) != 1 || len(sv.own) != 1 {
		t.Fatalf("%d and %d started", len(sv.started), len(sv.own))
	}
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: "a1"})
	h.step()
	h.step()
	if len(sv.own) != 2 || sv.own[1].GetPassword() != r.GetPassword() || sv.own[1].GetRepository() != r.GetRepository() {
		t.Fatalf("started %v", sv.own)
	}
	b, err := os.ReadFile(filepath.Join(h.svc.cfg.HandoverDir, sv.own[1].GetId(), ownbackup.RepositoriesFile))
	if err != nil {
		t.Fatal(err)
	}
	if i := about(sv.own[1].GetId()); len(i.Projects) != 1 || i.Projects[0] != (ownbackup.Project{ID: alice, Name: "alice", UID: 100000, ServerID: h.node.String()}) {
		t.Errorf("the projects are %+v", i.Projects)
	}
	var list ownbackup.Repositories
	if err := json.Unmarshal(b, &list); err != nil || len(list.Repositories) != 1 {
		t.Fatalf("the repositories are %s, %v", b, err)
	}
	if got := list.Repositories[0]; got.Project != "alice" || got.Repository != "/srv/b/projects/"+alice || got.Password != sv.last().GetPassword() {
		t.Errorf("alice's is %+v", got)
	}
	sv.endOwn(&agentv1.BackupResult{Snapshot: "o2", Snapshots: &agentv1.SnapshotList{Ids: []string{"o2"}}})
	h.step()
	if got := len(h.own().GetBackups()); got != 1 {
		t.Errorf("%d are listed, though one is left", got)
	}
	// They are none of the projects'.
	if got := h.list(alice).GetBackups(); len(got) != 1 {
		t.Errorf("alice has %v", got)
	}
	if _, err := h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: h.own().GetBackups()[0].GetId()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("the files of one can be listed: %v", err)
	}

	// The next night, at 5:30, and only once.
	h.now = time.Date(2026, 6, 11, 5, 29, 0, 0, h.svc.cfg.Location)
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: "a2"})
	h.step()
	if len(sv.own) != 2 {
		t.Error("it began early")
	}
	h.now = h.now.Add(2 * time.Minute)
	h.step()
	if len(sv.own) != 3 {
		t.Fatal("it did not begin in the night")
	}
	sv.endOwn(&agentv1.BackupResult{Snapshot: "o3"})
	h.step()
	h.now = h.now.Add(10 * time.Hour)
	h.step()
	if len(sv.own) != 3 {
		t.Error("it began by day")
	}

	// Another place has a repository of its own, with the same key.
	h.mustSave(directory("/srv/c"), "")
	h.step()
	if len(sv.own) != 4 || sv.own[3].GetPassword() != r.GetPassword() || sv.own[3].GetRepository() == r.GetRepository() || sv.own[3].GetPlace().GetDirectory() != "/srv/c" {
		t.Errorf("in another place %v", sv.own[len(sv.own)-1])
	}
}

func TestOwnBackupFails(t *testing.T) {
	h, sv := ownHarness(t)
	o := h.listen()
	broken := errors.New("pg_dump failed: disk full")
	dump := h.svc.cfg.DumpDatabase
	h.svc.cfg.DumpDatabase = func(context.Context, string) error { return broken }
	h.mustSave(directory("/srv/b"), "")
	if running, err := h.svc.step(bg); running || !errors.Is(err, broken) {
		t.Errorf("step: %v, %v", running, err)
	}
	if b := h.own().GetBackups(); len(b) != 1 || b[0].GetProblem() != "The control plane could not prepare the backup: pg_dump failed: disk full." {
		t.Errorf("listed %v", b)
	}
	if got := h.handedOver(); len(got) != 0 {
		t.Errorf("%q stay after a failure", got)
	}
	h.wantProblems("Innkeeper itself failed The control plane could not prepare the backup: pg_dump failed: disk full.")
	h.now = h.now.Add(time.Minute)
	h.step()
	if len(o.emails) != 1 || o.emails[0][0] != "Backups: Innkeeper itself needs attention" || !strings.Contains(o.emails[0][1], "\nInnkeeper itself: https://panel.example.com/console/settings#backups\n- The backup of ") {
		t.Errorf("told %q", o.emails)
	}
	// It is tried again an hour later, on a server that is too old for it then.
	h.svc.cfg.DumpDatabase = dump
	h.now = h.now.Add(tryAgain)
	sv.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_UNSUPPORTED}
	h.step()
	if b := h.own().GetBackups(); len(b) != 2 || !strings.Contains(b[0].GetProblem(), "agent is too old") {
		t.Errorf("listed %v", b)
	}
	// One that is busy is asked again.
	sv.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY}
	h.now = h.now.Add(tryAgain)
	h.step()
	if b := h.own().GetBackups(); len(b) != 3 || b[0].GetState() != backupv1.BackupState_BACKUP_STATE_WAITING || len(h.handedOver()) != 0 {
		t.Errorf("listed %v, handed over %q", b, h.handedOver())
	}
	sv.refuse = nil
	if !h.step() {
		t.Error("it did not begin")
	}
	sv.endOwn(&agentv1.BackupResult{Snapshot: "o1"})
	h.now = h.now.Add(time.Minute)
	h.step()
	if h.wantProblems(""); len(o.emails) != 2 || o.emails[1][0] != "Backups: all is well again" {
		t.Errorf("told %q", o.emails)
	}
	// A server that is off is noticed here too.
	sv.offline = true
	h.nights(sv, 40*time.Hour, good)
	h.wantProblems("Innkeeper itself missing Its server, web1, is not connected.")
	// A project's own page says nothing of it.
	if l := h.list(h.addProject("alice", h.node, 0)).GetProblems(); len(l) != 0 {
		t.Errorf("alice's problems are %v", l)
	}
}

func TestRecoveryKit(t *testing.T) {
	h, sv := ownHarness(t)
	if _, err := h.svc.GetRecoveryKit(h.owner, nil); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("without a place: %v", err)
	}
	h.mustSave(bucket("b-1", "AKIA1"), "s3-secret")
	h.step()
	key := sv.own[0].GetPassword()
	if own := h.own(); own.GetKitTakenAt() != nil || own.GetKitOutdated() {
		t.Errorf("nobody has it: %v", own)
	}
	kit, err := h.svc.GetRecoveryKit(h.owner, nil)
	if err != nil {
		t.Fatal(err)
	}
	if kit.GetFileName() != "innkeeper-recovery-kit-web1-2026-06-10.txt" {
		t.Errorf("the file is %q", kit.GetFileName())
	}
	repository := "s3:https://s3.example.com/b-1/innkeeper/control-plane/" + sv.own[0].GetRepository()
	if got, want := ownbackup.ParseKit(kit.GetContent()), (ownbackup.Kit{Key: key, Repository: repository, Region: "eu-1", AccessKeyID: "AKIA1"}); got != want {
		t.Errorf("a restore reads %+v, want %+v", got, want)
	}
	for _, want := range []string{
		"\n    " + key + "\n", "Made      10 June 2026, by Olive Owner\n", "    Endpoint     https://s3.example.com\n    Region       eu-1\n    Bucket       b-1\n    Access key   AKIA1\n",
		"\n    export AWS_DEFAULT_REGION=eu-1\n    restic -r " + repository + " restore latest --target innkeeper-backup\n", "For       https://panel.example.com\nServer    web1\n",
	} {
		if !strings.Contains(kit.GetContent(), want) {
			t.Errorf("no %q in\n%s", want, kit.GetContent())
		}
	}
	if strings.Contains(kit.GetContent(), "s3-secret") {
		t.Error("the bucket's secret is in the kit")
	}
	for l := range strings.Lines(kit.GetContent()) {
		if len(l) > 80 && !strings.Contains(l, "s3") && !strings.Contains(l, "https://") {
			t.Errorf("too long for paper: %q", l)
		}
	}
	if own := h.own(); !own.GetKitTakenAt().AsTime().Equal(h.now) || own.GetKitTakenBy() != "Olive Owner" || own.GetKitOutdated() {
		t.Errorf("afterwards %v", own)
	}
	if strings.Contains(kit.GetContent(), "YOUR CUSTOMERS") {
		t.Error("it speaks of a status page that is nowhere else")
	}
	if _, err := h.st.Pool().Exec(bg, `INSERT INTO status_place (id, endpoint, region, bucket, access_key_id, secret_sealed, address, connected_at, version, page_at, right_at)
		VALUES (gen_random_uuid(), 'https://s3.elsewhere.example', '', 'tulips-status', 'AK9', 'x', 'https://status.example.com/', now(), 'v', now(), now())`); err != nil {
		t.Fatal(err)
	}
	if kit, err = h.svc.GetRecoveryKit(h.owner, nil); err != nil {
		t.Fatal(err)
	}
	if want := "TO TELL YOUR CUSTOMERS\n\nYour status page is at another provider. While the server says nothing, it says\nso by itself:\n\n    Page         https://status.example.com/index.html\n    Endpoint     https://s3.elsewhere.example\n    Bucket       tulips-status\n"; !strings.Contains(kit.GetContent(), want) || !strings.Contains(kit.GetContent(), "note.txt") {
		t.Errorf("no word of the status page in\n%s", kit.GetContent())
	}
	if got := ownbackup.ParseKit(kit.GetContent()); got.Repository != repository || got.AccessKeyID != "AKIA1" {
		t.Errorf("with a status page a restore reads %+v", got)
	}
	// Backups do not go to where everybody can read them.
	public := bucket("tulips-status", "AKIA1")
	public.S3.Endpoint = "https://s3.elsewhere.example/"
	tried := len(sv.tried)
	if err := h.svc.TryPlace(bg, public, "s3-secret", false); err == nil || !strings.Contains(err.Error(), "everybody can read it") || len(sv.tried) != tried {
		t.Errorf("backups to the bucket of the status page: %v, and the server tried it %d times", err, len(sv.tried)-tried)
	}
	// Backups go elsewhere: the kit names the old place, until another is taken.
	h.mustSave(directory("/srv/b"), "")
	if !h.own().GetKitOutdated() {
		t.Error("the kit is not outdated")
	}
	name, text, err := h.svc.RecoveryKit(bg, KitFor{})
	if err != nil || !strings.HasPrefix(name, "innkeeper-recovery-kit-") || !strings.Contains(text, key) || !strings.Contains(text, "    /srv/b\n") || strings.Contains(text, "AWS_") || !strings.Contains(text, "Made      10 June 2026\n") {
		t.Errorf("on the command line: %q\n%s\n%v", name, text, err)
	}
	if own := h.own(); own.GetKitOutdated() || own.GetKitTakenBy() != "" || own.GetKitTakenAt() == nil {
		t.Errorf("afterwards %v", own)
	}
	var actions string
	if err := h.st.Pool().QueryRow(bg, "SELECT string_agg(action || ' ' || details::text, E'\n' ORDER BY id) FROM audit_events WHERE action LIKE 'backup.%'").Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if strings.Count(actions, "backup.recovery_kit_taken ") != 3 || strings.Contains(actions, key) || !strings.Contains(actions, `"source": "cli"`) {
		t.Errorf("audited\n%s", actions)
	}
	var sealed []byte
	if err := h.st.Pool().QueryRow(bg, "SELECT sealed FROM recovery_key").Scan(&sealed); err != nil || strings.Contains(string(sealed), key) {
		t.Errorf("the key is stored in the clear: %v", err)
	}
}

// TestRecoveryKitRules: only an owner gets it, with a passkey used just now.
func TestRecoveryKitRules(t *testing.T) {
	for _, r := range auth.Roles() {
		if got := slices.Contains(r.Permissions, auth.PermRecoveryKit); got != (r.ID == auth.RoleOwner) {
			t.Errorf("%s: %v", r.ID, got)
		}
	}
	rule := auth.RuleOf(backupv1.File_innkeeper_backup_v1_backup_proto.Services().ByName("BackupService").Methods().ByName("GetRecoveryKit"))
	if rule.Permission != auth.PermRecoveryKit || !rule.StepUp {
		t.Errorf("rule %+v", rule)
	}
}
