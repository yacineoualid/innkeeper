// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/ownbackup"
)

// ownHost is a server with what goes into a backup of Innkeeper itself.
func ownHost(t *testing.T) *Host {
	t.Helper()
	h := host(t)
	for _, name := range ownbackup.Files {
		write(t, filepath.Join(h.Root, ownbackup.HandoverDir, testID, name), "the "+name, 0o600)
	}
	write(t, h.Root+"/etc/innkeeper/core.env", "INNKEEPER_PUBLIC_URL=https://x\n", 0o640)
	write(t, h.Root+"/etc/innkeeper/tls/panel.key", "key", 0o640)
	if err := os.Symlink("/etc/letsencrypt/live/x/fullchain.pem", h.Root+"/etc/innkeeper/tls/panel.crt"); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(h.Root+"/etc/innkeeper/fifo", 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, h.Root+"/var/lib/innkeeper/agent/node.pem", "identity", 0o600)
	write(t, h.Root+"/var/lib/innkeeper/agent/desired.json", "not this", 0o600)
	return h
}

var identity = []string{"/var/lib/innkeeper/agent/node.pem"}

func TestGatherOwn(t *testing.T) {
	h := ownHost(t)
	if err := h.GatherOwn(testID, identity); err != nil {
		t.Fatal(err)
	}
	top := h.dir(Own, OwnDir)
	var got []string
	if err := filepath.WalkDir(top, func(name string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.Mode().Perm()&0o077 != 0 && fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("others may use %s: %v", name, fi.Mode())
		}
		if !d.IsDir() {
			got = append(got, strings.TrimPrefix(name, top+"/"))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want := []string{"README.txt", "agent/node.pem", "database.dump", "etc/core.env", "etc/tls/panel.crt", "etc/tls/panel.key", "installation.json", "kek", "repositories.json"}
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Errorf("gathered %q, want %q", got, want)
	}
	if b, _ := os.ReadFile(top + "/kek"); string(b) != "the kek" {
		t.Errorf("the key is %q", b)
	}
	if to, _ := os.Readlink(top + "/etc/tls/panel.crt"); to != "/etc/letsencrypt/live/x/fullchain.pem" {
		t.Errorf("the link leads to %q", to)
	}
	// Again, and nothing is left once it is over.
	if err := h.GatherOwn(testID, identity); err != nil {
		t.Fatal(err)
	}
	if err := h.Forget(Own); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(top); err == nil {
		t.Error("the key stays after the backup")
	}

	// A link among what the control plane left leads nowhere.
	key := filepath.Join(h.Root, ownbackup.HandoverDir, testID, ownbackup.KeyFile)
	write(t, h.Root+"/etc/shadow", "secret", 0o600)
	for name, put := range map[string]func() error{
		"a link": func() error { return os.Symlink(h.Root+"/etc/shadow", key) },
		"a FIFO": func() error { return unix.Mkfifo(key, 0o600) },
		"gone":   func() error { return nil },
	} {
		if err := os.Remove(key); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := put(); err != nil {
			t.Fatal(err)
		}
		if err := h.GatherOwn(testID, identity); err == nil {
			t.Errorf("%s in place of the key was taken", name)
		}
	}
}

func TestPrepareOwn(t *testing.T) {
	h := ownHost(t)
	write(t, h.Root+"/mnt/disk/"+marker, "", 0o644)
	place := Place{Directory: "/mnt/disk"}
	task := Task{ID: testID, Keep: Keep{Days: 7}}
	if err := h.PrepareOwn(task, place, testRepository, testPassword); err != nil {
		t.Fatal(err)
	}
	to, err := os.Readlink(h.dir(Own, RepositoryLink))
	if want := h.Root + "/mnt/disk/control-plane/" + testRepository; err != nil || to != want {
		t.Errorf("the repository is %q, want %q (%v)", to, want, err)
	}
	b, _ := os.ReadFile(h.dir(Own, TaskFile))
	if !strings.Contains(string(b), `"account":".innkeeper"`) || strings.Contains(string(b), testPassword) {
		t.Errorf("the task is %s", b)
	}
	if err := h.PrepareOwn(Task{ID: testRepository}, place, testRepository, testPassword); err == nil || !strings.Contains(err.Error(), "left nothing") {
		t.Errorf("without the control plane: %v", err)
	}
	if err := h.PrepareOwn(Task{ID: "../x"}, place, testRepository, testPassword); err == nil {
		t.Error("a made up ID was taken")
	}
	bucket := Place{S3: &S3{Endpoint: "https://s3.example.com", Bucket: "b-1", KeyID: "k", Key: "s"}}
	if err := h.PrepareOwn(task, bucket, testRepository, testPassword); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(h.dir(Own, TaskFile)); !strings.Contains(string(b), `"s3:https://s3.example.com/b-1/innkeeper/control-plane/`+testRepository) {
		t.Errorf("the task is %s", b)
	}
	if err := CheckOwn(testID, testRepository, ownbackup.NewKey(), Keep{Days: 1}, 0); err != nil {
		t.Error(err)
	}
}

func TestRunOwn(t *testing.T) {
	s, root := inSandbox(t, fake)
	s.own = root + "/own"
	write(t, s.own+"/kek", "k", 0o600)
	task := Task{ID: testID, Account: Own, Repository: "s3:https://s3.example.com/b/innkeeper/control-plane/x", Nightly: true, Keep: Keep{Days: 7, Weeks: 4, Months: 6}}
	write(t, root+"/opens", "10", 0o600) // there is no repository yet
	got := s.test(t.Context(), t, task)
	if got.Problem != "" || got.Snapshot != "abc123" || got.Files != 7 || got.Added != 512 || !slices.Equal(got.Snapshots, []string{"abc123", "def456"}) {
		t.Errorf("result %+v", got)
	}
	calls, _ := os.ReadFile(root + "/calls")
	backup := "backup --json --quiet --host innkeeper --group-by host --tag innkeeper --tag backup-" + testID + " --tag nightly " + root + "/own\n"
	if want := backup + "init\n" + backup + "forget --json "; !strings.HasPrefix(string(calls), want) {
		t.Errorf("called\n%s\nwant\n%s", calls, want)
	}
}

// TestOwnUnit: the service is as confined as that of projects, and may do less.
func TestOwnUnit(t *testing.T) {
	settings := func(name string) []string {
		b, err := os.ReadFile("../../../packaging/systemd/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for l := range strings.Lines(string(b)) {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
				out = append(out, l)
			}
		}
		return out
	}
	own := settings(ownUnit)
	for _, l := range settings("innkeeper-backup-copy@.service") {
		if strings.HasPrefix(l, "CollectMode=") {
			continue // the agent looks at this one itself, and must find how it ended
		}
		if strings.Contains(l, "%i") || strings.Contains(l, "CAP_DAC_READ_SEARCH") || strings.HasPrefix(l, "Description=") || strings.HasPrefix(l, "TimeoutStartSec=") || strings.Contains(l, ".mount") {
			continue
		}
		if !slices.Contains(own, l) {
			t.Errorf("it lacks %s", l)
		}
	}
	if n := strings.Count(strings.Join(own, "\n"), "ExecStart="); n != 1 {
		t.Errorf("it has %d commands: systemd 252 gives credentials to the first only", n)
	}
	for _, l := range own {
		if strings.Contains(l, "CAP_") || strings.Contains(l, "/home") || strings.Contains(l, "%") {
			t.Errorf("it has %s", l)
		}
	}
	for _, d := range []string{OwnDir + ":" + insideOwn, OutDir + ":" + insideOut, RepositoryLink + ":" + insideRepository} {
		if !slices.ContainsFunc(own, func(l string) bool { return strings.Contains(l, filepath.Join(Dir, Own, d)+":norbind") }) {
			t.Errorf("it does not see %s", d)
		}
	}
}

// TestLiveOwn: with restic itself, what was gathered comes back.
func TestLiveOwn(t *testing.T) {
	restic := os.Getenv("INNKEEPER_TEST_RESTIC")
	if restic == "" {
		t.Skip("set INNKEEPER_TEST_RESTIC to restic's path")
	}
	h := ownHost(t)
	if err := h.GatherOwn(testID, identity); err != nil {
		t.Fatal(err)
	}
	s, root := inSandbox(t, restic)
	s.own = h.dir(Own, OwnDir)
	key := ownbackup.NewKey()
	write(t, s.credentials+"/"+PasswordFile, key, 0o600)
	task := Task{ID: testID, Account: Own, Repository: root + "/repo", Keep: Keep{Days: 7}, Prune: true, CheckPart: 1}
	first := s.test(t.Context(), t, task)
	if first.Problem != "" || first.Missing != "" || first.Files != 8 || !first.Checked || first.Damage != "" || len(first.Snapshots) != 1 {
		t.Fatalf("result %+v", first)
	}
	if second := s.test(t.Context(), t, task); second.Problem != "" || len(second.Snapshots) != 2 {
		t.Errorf("the second %+v", second)
	}
	// As somebody types it from paper.
	typed, err := ownbackup.ParseKey(strings.ToLower(strings.ReplaceAll(key, "-", " ")))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), restic, "-r", root+"/repo", "--no-cache", "dump", "latest", s.own+"/etc/core.env") //nolint:gosec // a test's
	cmd.Env = append(os.Environ(), "RESTIC_PASSWORD="+typed)
	cmd.Stderr = io.Discard
	if b, err := cmd.Output(); err != nil || string(b) != "INNKEEPER_PUBLIC_URL=https://x\n" {
		t.Errorf("read back %q, %v", b, err)
	}

	// As a restore reads it, from a disk that is found again.
	repository := h.Root + "/mnt/disk/control-plane/" + testRepository
	if err := errors.Join(os.MkdirAll(filepath.Dir(repository), 0o755), os.Rename(root+"/repo", repository)); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	h.Run = func(ctx context.Context, dir, _ string, _ Source, w io.Writer) error {
		var task Task
		b, _ := os.ReadFile(dir + "/task") //nolint:gosec // a test's
		if err := json.Unmarshal(b, &task); err != nil {
			return err
		}
		if task.Read.Path != "" { // what a backup has at /innkeeper is in the test's folder here
			task.Read.Path = s.own
			b, _ = json.Marshal(task)
			write(t, dir+"/task", string(b), 0o600)
		}
		write(t, root+"/restic-here", "#!/bin/sh\nRESTIC_REPOSITORY="+dir+"/repository exec "+restic+" \"$@\"\n", 0o700)
		return (&service{restic: root + "/restic-here", credentials: dir, cache: s.cache, tmp: s.tmp, log: io.Discard}).read(ctx, w)
	}
	src := Source{Account: Own, Repository: testRepository, Password: key, Place: Place{Directory: "/mnt/disk"}}
	list, err := h.Snapshots(t.Context(), src)
	if err != nil || len(list) != 2 || list[1].ID != first.Snapshot || list[0].Backup != testID || list[0].At.Before(list[1].At) || list[0].Files != 8 || list[0].EndedAt.Before(list[0].At) {
		t.Fatalf("the backups %+v, %v", list, err)
	}
	src.Snapshot = list[0].ID
	r, err := h.Reader(src)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	pr, pw := io.Pipe()
	go func() { _ = pw.CloseWithError(r.CopyFolder(t.Context(), ownbackup.Inside, Tar, pw)) }()
	for a := tar.NewReader(pr); ; {
		e, err := a.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, e.Name)
	}
	if !slices.Contains(names, "kek") || !slices.Contains(names, "etc/tls/panel.crt") || !slices.Contains(names, "agent/node.pem") {
		t.Errorf("the archive has %q", names)
	}
	src.Password = ownbackup.NewKey()
	if _, err := h.Snapshots(t.Context(), src); err == nil || !strings.Contains(err.Error(), "another password") {
		t.Errorf("with another key: %v", err)
	}
}

// TestSnapshots: what a repository says of its backups, and what else may be in
// it.
func TestSnapshots(t *testing.T) {
	h := host(t)
	h.Beside = true
	write(t, h.Root+readDir+"/0123/password", "the agent's", 0o600)
	if err := os.MkdirAll(h.Root+"/mnt/disk/projects/"+testRepository, 0o755); err != nil { //nolint:gosec // a test's
		t.Fatal(err)
	}
	other := strings.Repeat("b", 64)
	var task string
	answer := `[
{"time":"2026-12-22T02:00:00Z","tags":["innkeeper","backup-` + testID + `","nightly"],"id":"` + testSnapshot + `","summary":{"backup_end":"2026-12-22T02:01:00Z","total_files_processed":5,"total_bytes_processed":70,"data_added":9,"data_added_packed":8}},
{"time":"2026-12-23T02:00:00Z","tags":["innkeeper","backup-` + testRepository + `","before-restore"],"id":"` + other + `"},
{"time":"2026-12-24T02:00:00Z","tags":["innkeeper-first-pass"],"id":"` + strings.Repeat("c", 64) + `"},
{"time":"2026-12-24T02:00:00Z","tags":["innkeeper","backup-../x"],"id":"` + strings.Repeat("d", 64) + `"},
{"time":"2026-12-24T02:00:00Z","id":"` + strings.Repeat("e", 64) + `"},
{"time":"2026-12-24T02:00:00Z","tags":["innkeeper","backup-` + testID + `"],"id":"latest"}
]`
	h.Run = func(_ context.Context, dir, _ string, _ Source, w io.Writer) error {
		b, _ := os.ReadFile(dir + "/task") //nolint:gosec // a test's
		task = string(b)
		_, err := io.WriteString(w, answer)
		return err
	}
	src := Source{Account: "alice", Repository: testRepository, Password: testPassword, Place: Place{Directory: "/mnt/disk"}}
	got, err := h.Snapshots(t.Context(), src)
	at := time.Date(2026, 12, 22, 2, 0, 0, 0, time.UTC)
	want := []Snapshot{
		{ID: other, Backup: testRepository, BeforeRestore: true, At: at.Add(24 * time.Hour), EndedAt: at.Add(24 * time.Hour)},
		{ID: testSnapshot, Backup: testID, Nightly: true, At: at, EndedAt: at.Add(time.Minute), Files: 5, Bytes: 70, Added: 8},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the backups are %+v, %v", got, err)
	}
	if !strings.Contains(task, `"read":{"snapshots":true,`) {
		t.Errorf("the task is %s", task)
	}
	if _, err := os.Stat(h.Root + readDir + "/0123/password"); err != nil {
		t.Errorf("a reading of the agent's went: %v", err)
	}
	// The first reading after a restart of the server makes /run/innkeeper, which
	// others must be able to pass through.
	if err := os.RemoveAll(h.Root + "/run"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Snapshots(t.Context(), src); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]os.FileMode{"/run/innkeeper": 0o755, readDir: 0o700} {
		if fi, err := os.Stat(h.Root + dir); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s is %v, %v", dir, fi.Mode(), err)
		}
	}
	answer = "null"
	if got, err := h.Snapshots(t.Context(), src); err != nil || len(got) != 0 {
		t.Errorf("without backups: %v, %v", got, err)
	}
	answer = "no list"
	if _, err := h.Snapshots(t.Context(), src); err == nil {
		t.Error("something else was taken for a list")
	}
	src.Password = "short"
	if _, err := h.Snapshots(t.Context(), src); err == nil {
		t.Error("a password that is none was taken")
	}
}

// TestReadOwn: a reading of Innkeeper's own backup sees nothing of projects',
// and the other way round.
func TestReadOwn(t *testing.T) {
	h := host(t)
	src := Source{Account: Own, Repository: testRepository, Password: ownbackup.NewKey(), Snapshot: testSnapshot, Place: Place{Directory: "/mnt/disk"}}
	for _, tc := range []struct{ account, path string }{{Own, InFiles}, {Own, insideConfig}, {"alice", insideOwn}, {Own, "/innkeeperx"}} {
		src.Account = tc.account
		r, err := h.Reader(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Copy(t.Context(), tc.path, io.Discard); err == nil || !strings.Contains(err.Error(), "not in the backup") {
			t.Errorf("%s reads %s: %v", tc.account, tc.path, err)
		}
	}
}

// TestAdoptFolder: a disk of another server, where the service's user had
// another number.
func TestAdoptFolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root gives files away")
	}
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside")
	write(t, outside, "x", 0o600)
	at := filepath.Join(dir, "repository")
	write(t, at+"/data/00/a", "x", 0o400)
	if err := os.Symlink(outside, at+"/data/link"); err != nil {
		t.Fatal(err)
	}
	owner := func(name string) uint32 {
		t.Helper()
		fi, err := os.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		uid, _ := ownerOf(fi)
		return uid
	}
	all := []string{at, at + "/data", at + "/data/00", at + "/data/00/a", at + "/data/link"}
	for _, name := range all {
		if err := os.Lchown(name, 4001, 4001); err != nil {
			t.Fatal(err)
		}
	}
	if err := adoptFolder(at, 4002, 4003); err != nil {
		t.Fatal(err)
	}
	for _, name := range all {
		if got := owner(name); got != 4002 {
			t.Errorf("%s is %d's", name, got)
		}
	}
	if got := owner(outside); got != 0 {
		t.Errorf("a link's target is %d's", got)
	}
	// One that is the service's already is not walked through.
	if err := os.Lchown(at+"/data/00/a", 4001, 4001); err != nil {
		t.Fatal(err)
	}
	if err := adoptFolder(at, 4002, 4003); err != nil || owner(at+"/data/00/a") != 4001 {
		t.Errorf("walked again: %v", err)
	}
}
