// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/download"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// restoring is what a server was asked of restores, and what it answers.
type restoring struct {
	listed  []*agentv1.ListBackupFilesRequest
	files   []*agentv1.BackupFile
	mail    []*agentv1.BackupMailbox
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
	case req.GetListBackupMailboxes() != nil:
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListBackupMailboxes{ListBackupMailboxes: &agentv1.ListBackupMailboxesResponse{Mailboxes: r.mail}}}, nil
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

func appItem(name string) *backupv1.RestoreItem {
	return &backupv1.RestoreItem{Item: &backupv1.RestoreItem_ContainerApp{ContainerApp: name}}
}

// addApp gives a project a container app.
func (h *harness) addApp(project, name string) { h.t.Helper(); h.addAppNumbered(project, name, 1) }

func (h *harness) addAppNumbered(project, name string, network int32) {
	h.t.Helper()
	if err := h.st.Queries().InsertContainerApp(bg, db.InsertContainerAppParams{
		ID: uuid.New(), AccountID: uuid.MustParse(project), NodeID: h.node, Name: name, File: "services: {}", Services: []byte{}, Findings: []byte("[]"), Network: network, Now: h.now,
	}); err != nil {
		h.t.Fatal(err)
	}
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
		"what is ours":       {true, []*backupv1.RestoreItem{file(".innkeeper/x")}, "the server's own"},
		"one in the other":   {false, []*backupv1.RestoreItem{file("a/b"), file("a")}, "one in the other"},
		"a database twice":   {false, []*backupv1.RestoreItem{dbItem("alice_shop"), dbItem("alice_shop")}, "cannot be put back"},
		"another's database": {false, []*backupv1.RestoreItem{dbItem("bob_shop")}, "cannot be put back"},
		"one that is gone":   {true, []*backupv1.RestoreItem{dbItem("alice_gone")}, "no longer has a database"},
		"an app twice":       {false, []*backupv1.RestoreItem{appItem("shop"), appItem("shop")}, "cannot be put back"},
		"an app's path":      {false, []*backupv1.RestoreItem{appItem("../shop")}, "cannot be put back"},
		"an app that went":   {true, []*backupv1.RestoreItem{appItem("shop")}, "no longer has a container app shop"},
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

func TestRestoreContainerApp(t *testing.T) {
	h, sv, p, b := withBackup(t)
	h.addApp(p, "shop")
	if _, err := h.restore(b, true, appItem("shop")); err != nil {
		t.Fatal(err)
	}
	h.step()
	sv.end(&agentv1.BackupResult{Snapshot: snapshotID})
	h.step()
	if i := sv.restoring.started[0].GetItems(); len(i) != 1 || i[0].GetContainerApp() != "shop" {
		t.Errorf("the server was asked for %v", i)
	}
	sv.restoring.result = &agentv1.RestoreResult{Missing: "The container app shop no longer has the volume old, which was left out."}
	h.step()
	h.wantRestored(p, "incomplete: The container app shop no longer has the volume old, which was left out.")
	if r := h.list(p).GetRestores()[0]; r.GetItems()[0].GetContainerApp() != "shop" {
		t.Errorf("listed %v", r)
	}
	var what string
	if err := h.st.Pool().QueryRow(bg, "SELECT details->>'what' FROM audit_events WHERE action = 'backup.restore_started'").Scan(&what); err != nil || what != "data of the container app shop" {
		t.Errorf("audited %q, %v", what, err)
	}
	// Beside, one that is gone comes back too.
	if _, err := h.restore(b, false, appItem("gone"), file("")); err != nil {
		t.Error(err)
	}
}

func mailItem(address, folder string) *backupv1.RestoreItem {
	return &backupv1.RestoreItem{Item: &backupv1.RestoreItem_Mailbox{Mailbox: &backupv1.RestoreMailbox{Address: address, Folder: folder}}}
}

// addMailbox gives a project a mailbox, whose ID it returns.
func (h *harness) addMailbox(project, name, domain string) string {
	h.t.Helper()
	var id string
	if err := h.st.Pool().QueryRow(bg, `WITH d AS (INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at)
			VALUES ($1, $3, 'ik1', 'p', 'x', $4, $4) ON CONFLICT DO NOTHING RETURNING id)
		INSERT INTO mailboxes (domain_id, name, size_bytes, created_at) SELECT id, $2, 1073741824, $4 FROM d RETURNING id`, project, name, domain, h.now).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func TestRestoreMailbox(t *testing.T) {
	h, sv, p, b := withBackup(t)
	id := h.addMailbox(p, "anna", "example.com")
	h.addMailbox(h.addProject("bob", h.node, 1), "bob", "bob.example")
	for name, tc := range map[string]struct {
		items []*backupv1.RestoreItem
		want  string
	}{
		"one that is gone":    {[]*backupv1.RestoreItem{mailItem("bert@example.com", "")}, "the project has no mailbox bert@example.com: add it first"},
		"another project's":   {[]*backupv1.RestoreItem{mailItem("bob@bob.example", "")}, "has no mailbox bob@bob.example"},
		"twice":               {[]*backupv1.RestoreItem{mailItem("anna@example.com", ""), mailItem("anna@example.com", "")}, "as a whole, or some of its folders"},
		"all and a folder":    {[]*backupv1.RestoreItem{mailItem("anna@example.com", ""), mailItem("anna@example.com", "Sent")}, "as a whole, or some of its folders"},
		"a folder and all":    {[]*backupv1.RestoreItem{mailItem("anna@example.com", "Sent"), mailItem("anna@example.com", "")}, "as a whole, or some of its folders"},
		"a name of two lines": {[]*backupv1.RestoreItem{mailItem("anna@example.com", "a\nb")}, "folder is not valid"},
	} {
		if _, err := h.restore(b, false, tc.items...); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Nothing of it changes, so no backup has to be made first.
	r, err := h.restore(b, true, mailItem("anna@example.com", "INBOX"), mailItem("anna@example.com", "Old/Entwürfe"))
	if err != nil || r.GetInPlace() {
		t.Fatalf("%v, %v", r, err)
	}
	h.step()
	if len(sv.restoring.started) != 1 {
		t.Fatalf("started %v", sv.restoring.started)
	}
	if m := sv.restoring.started[0].GetItems()[1].GetMailbox(); m.GetTo() != id || m.GetFolder() != "Old/Entwürfe" || m.GetAddress() != "anna@example.com" {
		t.Errorf("the server was asked for %v", m)
	}
	sv.restoring.result = &agentv1.RestoreResult{Messages: 12}
	h.step()
	h.wantRestored(p, "succeeded")
	if r := h.list(p).GetRestores()[0]; r.GetMessages() != 12 || r.GetItems()[0].GetMailbox().GetFolder() != "INBOX" {
		t.Errorf("listed %v", r)
	}
	var what string
	if err := h.st.Pool().QueryRow(bg, "SELECT details->>'what' FROM audit_events WHERE action = 'backup.restore_started'").Scan(&what); err != nil || what != "mail of anna@example.com in INBOX, mail of anna@example.com in Old/Entwürfe" {
		t.Errorf("audited %q, %v", what, err)
	}
	// One that goes before the server begins.
	sv.restoring.offline = true
	if _, err := h.restore(b, false, mailItem("anna@example.com", "")); err != nil {
		t.Fatal(err)
	}
	h.step()
	h.exec("DELETE FROM mailboxes WHERE id = $1", id)
	sv.restoring.offline = false
	h.step()
	if got := h.restored(p); !strings.HasPrefix(got, "failed: The mailbox anna@example.com was removed meanwhile, so nothing was changed.") {
		t.Errorf("without its mailbox: %s", got)
	}
}

func TestListBackupMailboxes(t *testing.T) {
	h, sv, p, b := withBackup(t)
	h.addMailbox(p, "anna", "example.com")
	sv.restoring.mail = []*agentv1.BackupMailbox{
		{Address: "anna@example.com", Messages: 3, Bytes: 11, Folders: []*agentv1.BackupMailFolder{{Name: "INBOX", Messages: 2, Bytes: 6}, {Name: "Sent", Messages: 1, Bytes: 5}}},
		{Address: "gone@example.com", Folders: []*agentv1.BackupMailFolder{{Name: "INBOX"}}},
	}
	l, err := h.svc.ListBackupMailboxes(h.owner, &backupv1.ListBackupMailboxesRequest{BackupId: b})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range l.GetMailboxes() {
		got = append(got, fmt.Sprintf("%s %v %d %d %d", m.GetAddress(), m.GetExists(), m.GetMessages(), m.GetBytes(), len(m.GetFolders())))
	}
	if s := strings.Join(got, "; "); s != "anna@example.com true 3 11 2; gone@example.com false 0 0 1" {
		t.Errorf("listed %s", s)
	}
	sv.restoring.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_UNSUPPORTED}
	if _, err := h.svc.ListBackupMailboxes(h.owner, &backupv1.ListBackupMailboxesRequest{BackupId: b}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("an old agent: %v", err)
	}
}

func TestListBackupContainerApps(t *testing.T) {
	h, sv, p, b := withBackup(t)
	h.addApp(p, "shop")
	folder := agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER
	sv.restoring.files = []*agentv1.BackupFile{
		{Path: "shop_up_loads", Type: folder, Size: 5},
		{Path: "shop_data", Type: folder, Size: 7},
		{Path: "old_data", Type: folder, Size: 1},
		{Path: "0.net", Type: folder},
		{Path: "shop_", Type: folder},
		{Path: "_x", Type: folder},
		{Path: "shop_file", Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE},
	}
	l, err := h.svc.ListBackupContainerApps(h.owner, &backupv1.ListBackupContainerAppsRequest{BackupId: b})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range l.GetApps() {
		for _, v := range a.GetVolumes() {
			got = append(got, fmt.Sprintf("%s %v %s %d", a.GetName(), a.GetExists(), v.GetName(), v.GetBytes()))
		}
	}
	if s := strings.Join(got, "; "); s != "old false data 1; shop true data 7; shop true up_loads 5" {
		t.Errorf("listed %s", s)
	}
	if q := sv.restoring.listed[0]; q.GetPath() != "/volumes" || q.GetBelow() || !q.GetFolderSizes() {
		t.Errorf("asked %v", q)
	}
	sv.restoring.refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND}
	if l, err := h.svc.ListBackupContainerApps(h.owner, &backupv1.ListBackupContainerAppsRequest{BackupId: b}); err != nil || len(l.GetApps()) != 0 {
		t.Errorf("a project without container apps: %v, %v", l, err)
	}
}

// sending is a tunnel through which a server sends something.
type sending struct{ left []*agentv1.TunnelRequest }

func (s *sending) Receive() (*agentv1.TunnelRequest, error) {
	if len(s.left) == 0 {
		return nil, errors.New("closed")
	}
	m := s.left[0]
	s.left = s.left[1:]
	return m, nil
}
func (s *sending) Close() {}

func TestBackupDownload(t *testing.T) {
	h, _, p, b := withBackup(t)
	size := uint64(5)
	answer := &agentv1.DownloadBackupResponse{Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, Size: &size}
	var refuse *agentv1.AgentError
	var asked *agentv1.DownloadBackupRequest
	h.svc.cfg.OpenTunnel = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (download.Tunnel, *agentv1.AgentResponse, error) {
		if node != h.node {
			t.Errorf("asked %s", node)
		}
		asked = req.GetDownloadBackup()
		if refuse != nil {
			return nil, &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: refuse}}, nil
		}
		return &sending{left: []*agentv1.TunnelRequest{{Data: []byte("hello")}, {End: &agentv1.TunnelEnd{}}}},
			&agentv1.AgentResponse{Result: &agentv1.AgentResponse_DownloadBackup{DownloadBackup: answer}}, nil
	}
	h.svc.cfg.Along = func(_ context.Context, project uuid.UUID) ([]*agentv1.TextFile, error) {
		return []*agentv1.TextFile{{Name: "README.html", Text: "all of " + project.String()}}, nil
	}
	get := func(url string) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		for pattern, handler := range h.svc.Routes() {
			mux.Handle(pattern, handler)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequestWithContext(h.owner, http.MethodGet, url, nil))
		return w
	}
	fileOf := func(p string) *backupv1.CreateBackupDownloadRequest {
		return &backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_File{File: p}}
	}
	folder := &agentv1.DownloadBackupResponse{Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER}
	for _, tc := range []struct {
		req                *backupv1.CreateBackupDownloadRequest
		answer             *agentv1.DownloadBackupResponse
		asked, name, audit string
	}{
		{fileOf("notes/a.txt"), answer, `path:"/files/notes/a.txt"`, "a.txt", "~/notes/a.txt"},
		{fileOf("sites/blog/"), folder, `path:"/files/sites/blog"`, "blog.zip", "~/sites/blog"},
		{fileOf(""), folder, `path:"/files"`, "alice.zip", "~/"},
		{
			&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Database{Database: &backupv1.BackupDatabaseName{Engine: "mariadb", Name: "alice_shop"}}},
			&agentv1.DownloadBackupResponse{Type: agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE}, `database:{engine:"mariadb" name:"alice_shop"}`, "alice_shop.sql.gz", "mariadb database alice_shop",
		},
		{
			&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Volume{Volume: &backupv1.BackupVolumeName{ContainerApp: "shop", Name: "data"}}},
			folder, `path:"/volumes/shop_data/_data"`, "shop_data.zip", "volume data of the container app shop",
		},
		{
			&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Mailbox{Mailbox: "anna@example.com"}},
			folder, `mailbox:"anna@example.com"`, "anna@example.com.zip", "mailbox anna@example.com",
		},
		{
			&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_All{All: true}},
			folder, `all:{texts:{name:"README.html" text:"all of ` + p + `"}}`, "alice.zip", "everything",
		},
	} {
		answer = tc.answer
		d, err := h.svc.CreateBackupDownload(h.owner, tc.req)
		if err != nil || !strings.HasPrefix(d.GetUrl(), DownloadPath) || !d.GetExpiresAt().AsTime().Equal(h.now.Add(download.TTL)) {
			t.Fatalf("%s: %v, %v", tc.name, d, err)
		}
		w := get(d.GetUrl())
		if w.Code != http.StatusOK || w.Body.String() != "hello" || strings.ReplaceAll(w.Header().Get("Content-Disposition"), `"`, "") != "attachment; filename="+tc.name || (w.Header().Get("Content-Length") != "") != (tc.answer.Size != nil) {
			t.Errorf("%s: %d %q %v", tc.name, w.Code, w.Body, w.Header())
		}
		if got := strings.ReplaceAll(asked.String(), "  ", " "); !strings.Contains(got, tc.asked) || asked.GetSource().GetSnapshot() != snapshotID || asked.GetSource().GetAccount() != "alice" {
			t.Errorf("%s: asked %s", tc.name, got)
		}
		var what string
		if err := h.st.Pool().QueryRow(bg, "SELECT details->>'what' FROM audit_events WHERE action = 'backup.download_started' ORDER BY id DESC LIMIT 1").Scan(&what); err != nil || what != tc.audit {
			t.Errorf("%s: audited %q, %v", tc.name, what, err)
		}
	}
	for name, tc := range map[string]struct {
		req  *backupv1.CreateBackupDownloadRequest
		code connect.Code
	}{
		"nothing":            {&backupv1.CreateBackupDownloadRequest{BackupId: b}, connect.CodeInvalidArgument},
		"not everything":     {&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_All{}}, connect.CodeInvalidArgument},
		"out of the home":    {fileOf("../bob"), connect.CodeInvalidArgument},
		"no backup":          {&backupv1.CreateBackupDownloadRequest{BackupId: p, Part: fileOf("a").GetPart()}, connect.CodeNotFound},
		"another's database": {&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Database{Database: &backupv1.BackupDatabaseName{Engine: "mariadb", Name: "bob_shop"}}}, connect.CodeInvalidArgument},
		"a volume's path":    {&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Volume{Volume: &backupv1.BackupVolumeName{ContainerApp: "shop", Name: "../x"}}}, connect.CodeInvalidArgument},
		"no address":         {&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Mailbox{Mailbox: "../anna"}}, connect.CodeInvalidArgument},
		"an app's path":      {&backupv1.CreateBackupDownloadRequest{BackupId: b, Part: &backupv1.CreateBackupDownloadRequest_Volume{Volume: &backupv1.BackupVolumeName{ContainerApp: "..", Name: "x"}}}, connect.CodeInvalidArgument},
	} {
		if _, err := h.svc.CreateBackupDownload(h.owner, tc.req); connect.CodeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := h.svc.CreateBackupDownload(bg, fileOf("a")); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a user: %v", err)
	}
	refuse = &agentv1.AgentError{Code: agentv1.AgentError_CODE_BUSY, Message: "as many downloads go on as the server allows"}
	d, err := h.svc.CreateBackupDownload(h.owner, fileOf("a"))
	if err != nil {
		t.Fatal(err)
	}
	if w := get(d.GetUrl()); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "as many downloads") {
		t.Errorf("a busy server: %d %s", w.Code, w.Body)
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
		"no such folder": {&agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND}, connect.CodeNotFound, "not in the backup"},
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
	wantCode(t, err, connect.CodeFailedPrecondition, "not connected")
	_, err = h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: b, Path: "../x"})
	wantCode(t, err, connect.CodeInvalidArgument, "not valid")
	_, err = h.svc.ListBackupFiles(h.owner, &backupv1.ListBackupFilesRequest{BackupId: uuid.NewString()})
	wantCode(t, err, connect.CodeNotFound, "no such backup")
}
