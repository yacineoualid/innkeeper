// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// restoring is what a server was asked of restores, and what it answers.
type restoring struct {
	listed  []*agentv1.ListBackupFilesRequest
	files   []*agentv1.BackupFile
	started []*agentv1.StartRestoreRequest
	// refuse answers all of it with an error, if set.
	refuse  *agentv1.AgentError
	offline bool
	result  *agentv1.RestoreResult
}

func (s *server) answerRestore(req *agentv1.AgentRequest) (*agentv1.AgentResponse, error) {
	r := &s.restoring
	switch {
	case r.offline:
		return nil, nodes.ErrOffline
	case r.refuse != nil:
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: r.refuse}}, nil
	case req.GetListBackupFiles() != nil:
		r.listed = append(r.listed, req.GetListBackupFiles())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListBackupFiles{ListBackupFiles: &agentv1.ListBackupFilesResponse{Files: r.files}}}, nil
	case req.GetStartRestore() != nil:
		r.started = append(r.started, req.GetStartRestore())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartRestore{StartRestore: &agentv1.StartRestoreResponse{}}}, nil
	case req.GetReadRestore() != nil:
		if len(r.started) == 0 || req.GetReadRestore().GetId() != r.started[len(r.started)-1].GetId() {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND}}}, nil
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadRestore{ReadRestore: &agentv1.ReadRestoreResponse{Result: r.result}}}, nil
	}
	return nil, fmt.Errorf("unknown request %v", req)
}

var snapshotID = strings.Repeat("ab", 32)

// withBackup is a project, alice, with a backup and the database alice_shop.
func withBackup(t *testing.T) (h *harness, sv *server, project, backup string) {
	t.Helper()
	h, sv = newHarness(t)
	project = h.addProject("alice", h.node, 0)
	h.mustSave(directory("/var/backups/innkeeper"), "")
	if _, err := h.st.Queries().InsertDatabase(bg, db.InsertDatabaseParams{AccountID: uuid.MustParse(project), Engine: "mariadb", Name: "alice_shop", Now: h.now}); err != nil {
		t.Fatal(err)
	}
	if err := h.manual(project); err != nil {
		t.Fatal(err)
	}
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	return h, sv, project, h.list(project).GetBackups()[0].GetId()
}

func file(p string) *backupv1.RestoreItem {
	return &backupv1.RestoreItem{Item: &backupv1.RestoreItem_File{File: p}}
}

func dbItem(name string) *backupv1.RestoreItem {
	return &backupv1.RestoreItem{Item: &backupv1.RestoreItem_Database{Database: &backupv1.RestoreDatabase{Engine: "mariadb", Name: name}}}
}

func (h *harness) restore(backup string, inPlace bool, items ...*backupv1.RestoreItem) (*backupv1.Restore, error) {
	h.now = h.now.Add(time.Second) // the newest is listed first
	r, err := h.svc.RestoreBackup(h.owner, &backupv1.RestoreBackupRequest{BackupId: backup, InPlace: inPlace, Items: items})
	return r.GetRestore(), err
}

// restored is a project's restores in short, the newest first.
func (h *harness) restored(project string) string {
	h.t.Helper()
	var out []string
	for _, r := range h.list(project).GetRestores() {
		s := strings.ToLower(strings.TrimPrefix(r.GetState().String(), "RESTORE_STATE_"))
		if r.GetFolder() != "" {
			s += " in " + r.GetFolder()
		}
		if r.GetProblem() != "" {
			s += ": " + r.GetProblem()
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

func (h *harness) wantRestored(project, want string) {
	h.t.Helper()
	if got := h.restored(project); got != want {
		h.t.Errorf("the restores are\n%s\nwant\n%s", got, want)
	}
}

func TestRestoreInPlace(t *testing.T) {
	h, sv, p, b := withBackup(t)
	h.now = h.now.Add(time.Hour)
	r, err := h.restore(b, true, file("sites//press/"), dbItem("alice_shop"))
	if err != nil {
		t.Fatal(err)
	}
	if r.GetState() != backupv1.RestoreState_RESTORE_STATE_BACKING_UP || !r.GetInPlace() || r.GetItems()[0].GetFile() != "sites/press" || r.GetItems()[1].GetDatabase().GetTo() != "alice_shop" ||
		h.now.Sub(r.GetBackupAt().AsTime()) != time.Hour+time.Second {
		t.Errorf("made %v", r)
	}
	_, err = h.restore(b, false, file("notes"))
	wantCode(t, err, connect.CodeFailedPrecondition, "something is being put back")
	_, err = h.restore(b, true, file("notes"))
	wantCode(t, err, connect.CodeFailedPrecondition, "being backed up")

	// The present state is backed up first, without removing any backup.
	h.step()
	if q := sv.last(); !q.GetBeforeRestore() || q.GetNightly() || q.GetPrune() || q.GetCheckPart() != 0 || len(sv.restoring.started) != 0 {
		t.Errorf("asked %v", q)
	}
	h.wantRestored(p, "backing_up")
	sv.end(&agentv1.BackupResult{Snapshot: strings.Repeat("cd", 32), Missing: "a broken table"})
	if !h.step() {
		t.Error("nothing runs")
	}
	h.wantShown(p, "before_restore incomplete: A broken table.; manual succeeded")
	h.wantRestored(p, "running")
	if len(sv.restoring.started) != 1 {
		t.Fatalf("started %v", sv.restoring.started)
	}
	q := sv.restoring.started[0]
	src := q.GetSource()
	if q.GetId() != r.GetId() || q.GetFolder() != "" || q.GetItems()[0].GetFile() != "sites/press" || q.GetItems()[1].GetDatabase().GetTo() != "alice_shop" || q.GetItems()[1].GetDatabase().GetEngine() != "mariadb" ||
		src.GetSnapshot() != snapshotID || src.GetAccount() != "alice" || src.GetRepository() != p || src.GetPassword() != sv.last().GetPassword() || src.GetPlace().GetDirectory() != "/var/backups/innkeeper" {
		t.Errorf("asked %v", q)
	}
	h.step()
	h.wantRestored(p, "running")
	sv.restoring.result = &agentv1.RestoreResult{Missing: "Of the MariaDB database alice_shop, this could not be made again: view v"}
	if h.step() {
		t.Error("something runs still")
	}
	h.wantRestored(p, "incomplete: Of the MariaDB database alice_shop, this could not be made again: view v.")

	// It can be undone, as it was a backup like others, for seven days.
	var kept []string
	for range 9 {
		h.now = h.now.Add(24 * time.Hour)
		h.step()
		kept = append(kept, fmt.Sprint(len(sv.last().GetForget())))
		sv.end(&agentv1.BackupResult{Snapshot: strings.Repeat("ef", 32)})
		h.step()
	}
	if got := strings.Join(kept, ""); got != "000000111" {
		t.Errorf("the state before was to go on the days %s", got)
	}

	var details string
	if err := h.st.Pool().QueryRow(bg, "SELECT string_agg(details::text, ' ') FROM audit_events WHERE action = 'backup.restore_started'").Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"what": "~/sites/press, mariadb database alice_shop"`) || !strings.Contains(details, `"in_place": "true"`) {
		t.Errorf("audited %s", details)
	}
}

func TestRestoreBeside(t *testing.T) {
	h, sv, p, b := withBackup(t)
	r, err := h.restore(b, false, file(""), dbItem("alice_shop"), dbItem("alice_gone"))
	if err != nil {
		t.Fatal(err)
	}
	// The clock is at noon in Paris on 10 June.
	if r.GetState() != backupv1.RestoreState_RESTORE_STATE_WAITING || r.GetItems()[1].GetDatabase().GetTo() != "alice_shop_0610" {
		t.Errorf("made %v", r)
	}
	h.wantShown(p, "manual succeeded")
	// A server that is off, or busy, is asked again.
	sv.restoring.offline = true
	h.step()
	h.wantRestored(p, "waiting")
	sv.restoring.offline, sv.restoring.refuse = false, &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY, Message: "x"}
	h.step()
	h.wantRestored(p, "waiting")
	sv.restoring.refuse = nil
	h.step()
	if q := sv.restoring.started[0]; q.GetFolder() != "restored-2026-06-10-1200" || q.GetItems()[0].GetFile() != "" || q.GetItems()[2].GetDatabase().GetTo() != "alice_gone_0610" {
		t.Errorf("asked %v", q)
	}
	sv.restoring.result = &agentv1.RestoreResult{Folder: "restored-2026-06-10-1200-2", Problem: "The database alice_gone could not be loaded: x."}
	h.step()
	h.wantRestored(p, "failed in restored-2026-06-10-1200-2: The database alice_gone could not be loaded: x.")
}

func TestRestoreThatCannotBe(t *testing.T) {
	h, sv, p, b := withBackup(t)
	for name, tc := range map[string]struct {
		inPlace bool
		items   []*backupv1.RestoreItem
		want    string
	}{
		"nothing":            {false, nil, "choose 1 to 50"},
		"an empty part":      {false, []*backupv1.RestoreItem{{}}, "not named"},
		"out of the home":    {false, []*backupv1.RestoreItem{file("../bob")}, "not valid"},
		"the home in place":  {true, []*backupv1.RestoreItem{file("")}, "choose single sites"},
		"sites in place":     {true, []*backupv1.RestoreItem{file("sites/")}, "choose single sites"},
		"Innkeeper's own":    {true, []*backupv1.RestoreItem{file(".innkeeper/x")}, "Innkeeper's own"},
		"one in the other":   {false, []*backupv1.RestoreItem{file("a/b"), file("a")}, "one in the other"},
		"a database twice":   {false, []*backupv1.RestoreItem{dbItem("alice_shop"), dbItem("alice_shop")}, "cannot be put back"},
		"another's database": {false, []*backupv1.RestoreItem{dbItem("bob_shop")}, "cannot be put back"},
		"one that is gone":   {true, []*backupv1.RestoreItem{dbItem("alice_gone")}, "no longer has a database"},
	} {
		if _, err := h.restore(b, tc.inPlace, tc.items...); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := h.restore(p, false, file("a"))
	wantCode(t, err, connect.CodeNotFound, "no such backup")
	_, err = h.restore("x", false, file("a"))
	wantCode(t, err, connect.CodeInvalidArgument, "not valid")
	if _, err := h.svc.RestoreBackup(bg, &backupv1.RestoreBackupRequest{BackupId: b, Items: []*backupv1.RestoreItem{file("a")}}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a user: %v", err)
	}
	h.wantRestored(p, "")

	// Without a backup of the present state, nothing is changed.
	if _, err := h.restore(b, true, file("notes")); err != nil {
		t.Fatal(err)
	}
	h.step()
	sv.end(&agentv1.BackupResult{Problem: "the disk is full"})
	h.step()
	h.wantRestored(p, "failed: The present state could not be backed up first, so nothing was changed. The disk is full.")
	if len(sv.restoring.started) != 0 {
		t.Error("it started all the same")
	}
	// An agent that knows nothing of a restore.
	if _, err := h.restore(b, false, file("notes")); err != nil {
		t.Fatal(err)
	}
	sv.restoring.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_UNSUPPORTED}
	h.step()
	if got := h.restored(p); !strings.HasPrefix(got, "failed: The server's agent is too old") {
		t.Errorf("an old agent: %s", got)
	}
	sv.restoring.refuse = nil
	if _, err := h.restore(b, false, file("notes")); err != nil {
		t.Fatal(err)
	}
	h.step()
	sv.restoring.started = nil
	h.step()
	if got := h.restored(p); !strings.HasPrefix(got, "running") {
		t.Errorf("a server that has just forgotten it: %s", got)
	}
	h.now = h.now.Add(3 * time.Minute)
	h.step()
	if got := h.restored(p); !strings.HasPrefix(got, "failed: The server knows nothing of the restore") {
		t.Errorf("a server that forgot it: %s", got)
	}
}

func TestListBackupContents(t *testing.T) {
	h, sv, _, b := withBackup(t)
	at := timestamppb.New(h.now)
	sv.restoring.files = []*agentv1.BackupFile{
		{Path: "z", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, Size: 3, ModifiedAt: at},
		{Path: "a", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_LINK},
		{Path: "public", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER},
	}
	l, err := h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: b, Path: "sites/press/"})
	if err != nil {
		t.Fatal(err)
	}
	if f := l.GetFiles(); len(f) != 3 || f[0].GetName() != "public" || f[1].GetName() != "a" || f[1].GetType() != backupv1.BackupFileType_BACKUP_FILE_TYPE_LINK || f[2].GetSize() != 3 || !f[2].GetModifiedAt().AsTime().Equal(h.now) {
		t.Errorf("files %v", f)
	}
	if q := sv.restoring.listed[0]; q.GetPath() != "/files/sites/press" || q.GetBelow() || q.GetSource().GetSnapshot() != snapshotID {
		t.Errorf("asked %v", q)
	}
	sv.restoring.files = []*agentv1.BackupFile{
		{Path: "postgresql", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER},
		{Path: "postgresql/alice_api.dump", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, Size: 5},
		{Path: "mariadb/alice_shop.sql", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, Size: 7},
		{Path: "mariadb/alice_shop.definitions.json", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, Size: 1},
		{Path: "mariadb/bob_shop.sql", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE},
		{Path: "other/alice_x.sql", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE},
	}
	d, err := h.svc.ListBackupDatabases(h.owner, &backupv1.ListBackupDatabasesRequest{BackupId: b})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range d.GetDatabases() {
		got = append(got, fmt.Sprintf("%s %s %d %v", x.GetEngine(), x.GetName(), x.GetBytes(), x.GetExists()))
	}
	if s := strings.Join(got, "; "); s != "mariadb alice_shop 8 true; postgresql alice_api 5 false" {
		t.Errorf("databases %s", s)
	}

	for name, tc := range map[string]struct {
		refuse *agentv1.AgentError
		code   connect.Code
		text   string
	}{
		"no such folder": {&agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND}, connect.CodeNotFound, "no such folder"},
		"an old agent":   {&agentv1.AgentError{Code: agentv1.AgentError_CODE_UNSUPPORTED}, connect.CodeFailedPrecondition, "too old"},
		"a disk is away": {&agentv1.AgentError{Code: agentv1.AgentError_CODE_FAILED, Message: "not mounted"}, connect.CodeFailedPrecondition, "not mounted"},
	} {
		sv.restoring.refuse = tc.refuse
		_, err := h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: b})
		if connect.CodeOf(err) != tc.code || !strings.Contains(err.Error(), tc.text) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "no such folder" {
			if d, err := h.svc.ListBackupDatabases(h.owner, &backupv1.ListBackupDatabasesRequest{BackupId: b}); err != nil || len(d.GetDatabases()) != 0 {
				t.Errorf("a project without databases: %v, %v", d, err)
			}
		}
	}
	sv.restoring.refuse, sv.restoring.offline = nil, true
	_, err = h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: b})
	wantCode(t, err, connect.CodeUnavailable, "not connected")
	_, err = h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: b, Path: "../x"})
	wantCode(t, err, connect.CodeInvalidArgument, "not valid")
	_, err = h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: uuid.NewString()})
	wantCode(t, err, connect.CodeNotFound, "no such backup")
}
