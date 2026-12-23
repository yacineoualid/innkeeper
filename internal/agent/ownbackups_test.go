// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
)

func startOwnBackup(id string) *agentv1.StartOwnBackupRequest {
	return &agentv1.StartOwnBackupRequest{
		Id: id, Repository: backupRepo, Password: ownbackup.NewKey(), Nightly: true, Keep: &agentv1.BackupRetention{Days: 7},
		Place: &agentv1.BackupPlace{Place: &agentv1.BackupPlace_Directory{Directory: "/srv/backups"}},
	}
}

// TestOwnBackups: a backup of Innkeeper itself is made as those of projects
// are, one at a time with them, and leaves none of its secrets behind.
func TestOwnBackups(t *testing.T) {
	root := t.TempDir()
	b, units := testBackups(t, root)
	b.identity = []string{"/var/lib/innkeeper/agent/node.pem"}
	put := func(name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil { //nolint:gosec // as on a server
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("/home/alice/x")
	put("/srv/backups/.innkeeper-backups")
	put("/etc/innkeeper/core.env")
	put("/var/lib/innkeeper/agent/node.pem")
	start := func(r *agentv1.StartOwnBackupRequest) string {
		t.Helper()
		resp, ok := b.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOwnBackup{StartOwnBackup: r}})
		if !ok || resp.GetError() == nil && resp.GetStartBackup() == nil {
			t.Fatalf("answer %v", resp)
		}
		return strings.TrimSpace(resp.GetError().GetCode().String() + " " + resp.GetError().GetMessage())
	}
	read := func(id string) *agentv1.AgentResponse {
		resp, _ := b.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadBackup{ReadBackup: &agentv1.ReadBackupRequest{Id: id}}})
		return resp
	}
	if got := start(startOwnBackup(backupID)); !strings.HasPrefix(got, "CODE_FAILED the control plane has left nothing") {
		t.Errorf("without the control plane's part: %s", got)
	}
	bad := startOwnBackup(backupID)
	bad.Password = "x"
	if got := start(bad); !strings.HasPrefix(got, "CODE_INVALID") {
		t.Errorf("a made up key: %s", got)
	}
	for _, f := range ownbackup.Files {
		put(filepath.Join(ownbackup.HandoverDir, backupID, f))
	}
	if got := start(startOwnBackup(backupID)); got != "CODE_UNSPECIFIED" {
		t.Fatal(got)
	}
	if resp, _ := b.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartBackup{StartBackup: startBackup(backupIDTwo, "alice")}}); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a project's at the same time: %v", resp)
	}
	if r := read(backupID); r.GetReadBackup() == nil || r.GetReadBackup().GetResult() != nil {
		t.Errorf("while it runs: %v", r)
	}
	b.step(t.Context())
	own := filepath.Join(root, backup.Dir, backup.Own)
	if _, err := os.Stat(own + "/own/kek"); err != nil {
		t.Errorf("the key was not gathered: %v", err)
	}
	if !slices.Contains(units.calls, "start --no-block innkeeper-backup-own.service") {
		t.Errorf("systemctl was called with %q", units.calls)
	}
	// Its service leaves a result.
	units.states["innkeeper-backup-own.service"] = unitState{Active: "inactive", Sub: "dead"}
	if err := os.WriteFile(own+"/out/result.json", []byte(`{"id":"`+backupID+`","snapshot":"abc","files":9,"snapshots":["abc"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	b.step(t.Context())
	if r := read(backupID).GetReadBackup().GetResult(); r.GetSnapshot() != "abc" || r.GetFiles() != 9 || r.GetProblem() != "" || r.GetWhileRunning() {
		t.Errorf("result %v", r)
	}
	for _, f := range []string{"own", "task", "password", "s3", "repository"} {
		if _, err := os.Lstat(filepath.Join(own, f)); err == nil {
			t.Errorf("%s stays after the backup", f)
		}
	}
	if r := read(backupIDTwo); r.GetError().GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("another one: %v", r)
	}
	// What cannot be gathered is a backup that failed.
	if err := os.MkdirAll(filepath.Join(root, ownbackup.HandoverDir, backupIDTwo), 0o755); err != nil { //nolint:gosec // as on a server
		t.Fatal(err)
	}
	if got := start(startOwnBackup(backupIDTwo)); got != "CODE_UNSPECIFIED" {
		t.Fatal(got)
	}
	b.step(t.Context())
	if r := read(backupIDTwo).GetReadBackup().GetResult(); !strings.HasPrefix(r.GetProblem(), "what belongs to Innkeeper could not be gathered: ") {
		t.Errorf("result %v", r)
	}
}
