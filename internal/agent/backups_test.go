// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

const (
	backupID     = "0f7a1a50-5b32-4b8e-9d5e-0a4c9f6d1b11"
	backupIDTwo  = "1f7a1a50-5b32-4b8e-9d5e-0a4c9f6d1b12"
	backupRepo   = "4bd2a8de-3a4f-4a55-8c0e-9f1e7a4e2c22"
	backupSecret = "abcdefghijklmnopqrstuvwxyz0123456789ABCD" //nolint:gosec // made up
)

func testBackups(t *testing.T, root string) (*backups, *fakeUnits) {
	t.Helper()
	units := &fakeUnits{running: true, states: map[string]unitState{}}
	return &backups{
		host: &backup.Host{
			Root: root, Now: time.Now, HTTP: http.DefaultClient, Tool: func(context.Context, string) error { return nil },
			Owner: func() (int, int, error) { return os.Getuid(), os.Getgid(), nil }, Chown: os.Chown,
		},
		units: units, isRoot: func() bool { return true }, log: slog.New(slog.DiscardHandler), wake: make(chan struct{}, 1), poll: time.Millisecond,
		objects: func(kind string) []*agentv1.DesiredObject {
			if kind != account.Kind {
				return nil
			}
			var out []*agentv1.DesiredObject
			for _, n := range []string{"alice", "bob", "gone"} {
				out = append(out, &agentv1.DesiredObject{Deleted: n == "gone", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: n}}})
			}
			return out
		},
	}, units
}

func startBackup(id, acct string) *agentv1.StartBackupRequest {
	return &agentv1.StartBackupRequest{
		Id: id, Account: acct, Repository: backupRepo, Password: backupSecret, Configuration: []byte(`{"format":1}`), Nightly: true,
		Place: &agentv1.BackupPlace{Place: &agentv1.BackupPlace_Directory{Directory: "/srv/backups"}}, Keep: &agentv1.BackupRetention{Days: 7, Weeks: 4, Months: 6},
	}
}

func TestBackups(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(root+"/home/alice", 0o755); err != nil { //nolint:gosec // as on a server
		t.Fatal(err)
	}
	b, units := testBackups(t, root)
	ask := func(req *agentv1.AgentRequest) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := b.answer(t.Context(), req)
		if !ok {
			t.Fatal("the request is not known")
		}
		return resp
	}
	start := func(r *agentv1.StartBackupRequest) string {
		resp := ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartBackup{StartBackup: r}})
		if e := resp.GetError(); e != nil {
			return e.GetCode().String() + " " + e.GetMessage()
		}
		if resp.GetStartBackup() == nil {
			t.Fatalf("answer %v", resp)
		}
		return ""
	}
	read := func(id, acct string) (*agentv1.BackupResult, string) {
		resp := ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadBackup{ReadBackup: &agentv1.ReadBackupRequest{Id: id, Account: acct}}})
		return resp.GetReadBackup().GetResult(), resp.GetError().GetCode().String()
	}

	// The place must have been tried.
	if got := start(startBackup(backupID, "alice")); !strings.HasPrefix(got, "CODE_FAILED /srv/backups is not as it was") {
		t.Errorf("a place that was not tried: %s", got)
	}
	resp := ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_TryBackupPlace{TryBackupPlace: &agentv1.TryBackupPlaceRequest{Place: startBackup("", "").GetPlace()}}})
	if tried := resp.GetTryBackupPlace(); tried == nil || !tried.GetSameDisk() || tried.KeepsOldVersions != nil {
		t.Fatalf("trying the place: %v", resp)
	}
	for name, change := range map[string]func(*agentv1.StartBackupRequest){
		"CODE_INVALID a":                func(r *agentv1.StartBackupRequest) { r.Account = "../alice" },
		"CODE_NOT_FOUND the account":    func(r *agentv1.StartBackupRequest) { r.Account = "gone" },
		"CODE_NOT_FOUND the account is": func(r *agentv1.StartBackupRequest) { r.Account = "carol" },
		"CODE_INVALID this agent":       func(r *agentv1.StartBackupRequest) { r.Place = nil },
		"CODE_INVALID the project's":    func(r *agentv1.StartBackupRequest) { r.Configuration = []byte("{") },
		"CODE_INVALID the":              func(r *agentv1.StartBackupRequest) { r.Id = "x" },
		"CODE_INVALID the time":         func(r *agentv1.StartBackupRequest) { r.Keep = nil },
		"CODE_FAILED backups cannot go in /h": func(r *agentv1.StartBackupRequest) {
			r.Place.Place = &agentv1.BackupPlace_Directory{Directory: "/home/alice"}
		},
	} {
		r := startBackup(backupID, "alice")
		change(r)
		if got := start(r); !strings.HasPrefix(got, strings.TrimSuffix(name, " a")) {
			t.Errorf("%s: %s", name, got)
		}
	}

	if got := start(startBackup(backupID, "bob")); !strings.HasPrefix(got, "CODE_FAILED the project's home is not on the server yet") {
		t.Errorf("without a home: %s", got)
	}
	if err := os.Mkdir(root+"/home/bob", 0o755); err != nil { //nolint:gosec // as on a server
		t.Fatal(err)
	}
	if got := start(startBackup(backupID, "alice")); got != "" {
		t.Fatal(got)
	}
	if got := start(startBackup(backupID, "alice")); got != "" {
		t.Errorf("asked again: %s", got)
	}
	if got := start(startBackup(backupIDTwo, "bob")); !strings.HasPrefix(got, "CODE_BUSY ") {
		t.Errorf("a second at once: %s", got)
	}
	if r, code := read(backupID, "alice"); r != nil || code != "CODE_UNSPECIFIED" {
		t.Errorf("while it runs: %v, %s", r, code)
	}
	for _, x := range [][2]string{{backupIDTwo, "alice"}, {backupID, "bob"}, {backupID, "../alice"}} {
		if _, code := read(x[0], x[1]); code != "CODE_NOT_FOUND" {
			t.Errorf("reading %v: %s", x, code)
		}
	}

	const unit = "innkeeper-backup@alice.service"
	if !b.step(t.Context()) || !slices.Contains(units.take(), "start --no-block "+unit) {
		t.Error("the service was not started")
	}
	// The agent starts again meanwhile, and goes on.
	b, _ = testBackups(t, root)
	b.units = units
	if !b.step(t.Context()) || slices.Contains(units.take(), "start --no-block "+unit) {
		t.Error("the service was started twice")
	}
	dir := filepath.Join(root, backup.Dir, "alice")
	if _, err := os.Stat(dir + "/password"); err != nil {
		t.Errorf("the password while it runs: %v", err)
	}
	units.states[unit] = unitState{Active: "inactive", Result: "success"}
	result := `{"id":"` + backupID + `","snapshot":"abc","files":3,"bytes":100,"added":50,"snapshots":["abc","def"],"stored":70,"pruned":true,"checked":true,"damage":"d","missing":"m"}`
	if err := os.WriteFile(dir+"/out/result.json", []byte(result), 0o600); err != nil {
		t.Fatal(err)
	}
	b.step(t.Context())
	got, _ := read(backupID, "alice")
	if got.GetSnapshot() != "abc" || got.GetFiles() != 3 || got.GetBytes() != 100 || got.GetAddedBytes() != 50 || got.GetStoredBytes() != 70 || !got.GetPruned() ||
		!got.GetChecked() || got.GetDamage() != "d" || got.GetMissing() != "m" || !slices.Equal(got.GetSnapshots().GetIds(), []string{"abc", "def"}) || got.GetProblem() != "" {
		t.Errorf("result %v", got)
	}
	for _, name := range []string{"password", "s3", "task", "config"} {
		if _, err := os.Stat(dir + "/" + name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s stayed: %v", name, err)
		}
	}
	if b.step(t.Context()) {
		t.Error("something goes on still")
	}

	// One that is killed leaves no result.
	if got := start(startBackup(backupIDTwo, "alice")); got != "" {
		t.Fatal(got)
	}
	b.step(t.Context())
	units.states[unit] = unitState{Active: "failed", Result: "signal"}
	b.step(t.Context())
	if got, _ := read(backupIDTwo, "alice"); got.GetProblem() != "The backup did not end as it should: it was cut short (signal)" {
		t.Errorf("killed: %v", got)
	}
	// Neither does one whose program cannot be had.
	b.host.Tool = func(context.Context, string) error { return errors.New("no network") }
	if got := start(startBackup(backupID, "bob")); got != "" {
		t.Fatal(got)
	}
	b.step(t.Context())
	if got, _ := read(backupID, "bob"); got.GetProblem() != "restic, which makes the backups, could not be downloaded: no network" {
		t.Errorf("no restic: %v", got)
	}

	// With the account, all but the backups themselves goes.
	b.host.Tool = func(context.Context, string) error { return nil }
	if got := start(startBackup(backupID, "alice")); got != "" {
		t.Fatal(got)
	}
	units.take()
	if err := b.removeAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if calls := units.take(); !slices.Equal(calls, []string{"stop " + unit}) {
		t.Errorf("calls %q", calls)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s stayed: %v", dir, err)
	}
	if _, err := os.Stat(root + "/srv/backups/projects/" + backupRepo); err != nil {
		t.Errorf("the backups went: %v", err)
	}
	if _, code := read(backupID, "alice"); code != "CODE_NOT_FOUND" {
		t.Errorf("after the account: %s", code)
	}
	if b.step(t.Context()) {
		t.Error("a backup goes on without its account")
	}
}

func TestBackupsInTheBackground(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(root+"/home/alice", 0o755); err != nil { //nolint:gosec // as on a server
		t.Fatal(err)
	}
	b, units := testBackups(t, root)
	if _, err := b.host.Try(t.Context(), backup.Place{Directory: "/srv/backups"}); err != nil {
		t.Fatal(err)
	}
	units.started = func(unit string) {
		units.states[unit] = unitState{Active: "failed", Result: "exit-code"}
		_ = os.WriteFile(filepath.Join(root, backup.Dir, "alice/out/result.json"), []byte(fmt.Sprintf(`{"id":%q,"problem":"no space"}`, backupID)), 0o600)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { b.background(ctx); close(done) }()
	if resp := b.start(startBackup(backupID, "alice")); resp.GetError() != nil {
		t.Fatal(resp)
	}
	for range 2000 {
		if r := b.read(&agentv1.ReadBackupRequest{Id: backupID, Account: "alice"}).GetReadBackup().GetResult(); r != nil {
			if r.GetProblem() != "no space" {
				t.Errorf("result %v", r)
			}
			cancel()
			<-done
			return
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	t.Fatal("the backup did not end")
}
