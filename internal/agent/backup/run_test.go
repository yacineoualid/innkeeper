// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	testID         = "0f7a1a50-5b32-4b8e-9d5e-0a4c9f6d1b11"
	testRepository = "4bd2a8de-3a4f-4a55-8c0e-9f1e7a4e2c22"
	testPassword   = "abcdefghijklmnopqrstuvwxyz0123456789ABCD"
)

// inSandbox is a service whose folders are in a temporary one. restic is a
// program's path, or a shell script.
func inSandbox(t *testing.T, restic string) (*service, string) {
	t.Helper()
	root := t.TempDir()
	s := &service{restic: restic, files: root + "/files", databases: root + "/databases", containers: root + "/containers", mail: root + "/mail", config: root + "/config", out: root + "/out", credentials: root + "/cred", cache: root + "/cache", tmp: root + "/tmp", log: io.Discard}
	for _, d := range []string{s.files, s.config, s.out, s.credentials, s.cache, s.tmp} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if strings.HasPrefix(restic, "#!") {
		s.restic = root + "/restic"
		write(t, s.restic, strings.ReplaceAll(restic, "ROOT", root), 0o700)
	}
	write(t, s.credentials+"/"+PasswordFile, testPassword, 0o600)
	write(t, s.credentials+"/"+S3File, "", 0o600)
	return s, root
}

func write(t *testing.T, name, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// test does the service's steps as systemd does: until one fails.
func (s *service) test(ctx context.Context, t *testing.T, task Task) Result {
	t.Helper()
	b, _ := json.Marshal(task)
	write(t, s.credentials+"/"+TaskFile, string(b), 0o600)
	for _, name := range []string{firstFile, ResultFile} { // the agent makes the folder anew
		_ = os.Remove(filepath.Join(s.out, name))
	}
	steps := []string{"first", "second", "tidy"}
	if task.Account == Own {
		steps = steps[1:2] // one command does the rest
	}
	for _, step := range steps {
		if got := s.next(task); got != step {
			t.Errorf("the step after %q would be %q", step, got)
		}
		if err := s.steps(ctx); err != nil {
			break
		}
	}
	b, err := os.ReadFile(s.out + "/" + ResultFile)
	if err != nil {
		t.Fatal(err)
	}
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// fake answers as restic does, and writes down how it was called.
const fake = `#!/bin/sh
echo "$@" >> ROOT/calls
env | grep -E "RESTIC|AWS|SECRET" | sort > ROOT/env
case "$1 $2" in
init*) rm -f ROOT/opens;;
unlock*) [ "$(cat ROOT/opens)" = 11 ] && rm -f ROOT/opens;;
"backup --json")
	[ -f ROOT/opens ] && exit $(cat ROOT/opens)
	cat ROOT/errors >&2 2>/dev/null
	[ -f ROOT/fails ] && { echo '{"message_type":"exit_error","code":1,"message":"Fatal: no space left on device"}' >&2; exit 1; }
	echo '{"message_type":"summary","snapshot_id":"abc123","total_files_processed":7,"total_bytes_processed":4096,"data_added_packed":512}'
	[ -s ROOT/errors ] && exit 3; exit 0;;
"forget --json") echo '[{"tags":null,"keep":[{"id":"abc123"},{"id":"def456"}],"remove":[{"id":"old789"}]}]'; echo '{"message_type":"prune"}';;
"stats --mode") echo '{"total_size":2048}';;
"check --quiet") cat ROOT/damage >&2 2>/dev/null && exit 1; exit 0;;
esac
exit 0
`

func TestRun(t *testing.T) {
	s, root := inSandbox(t, fake)
	task := Task{ID: testID, Account: "alice", Repository: "s3:https://s3.example.com/b/innkeeper/projects/x", Region: "eu-1", Nightly: true, Keep: Keep{Days: 7, Weeks: 4, Months: 6}, Prune: true, CheckPart: 3}
	got := s.test(t.Context(), t, task)
	// What both passes added counts.
	if got.ID != testID || got.Problem != "" || got.Snapshot != "abc123" || got.Files != 7 || got.Bytes != 4096 || got.Added != 1024 ||
		got.Missing != "" || !slices.Equal(got.Snapshots, []string{"abc123", "def456"}) || !slices.Equal(got.Removed, []string{"old789"}) || got.Stored != 2048 || !got.Pruned || !got.Checked || got.Damage != "" {
		t.Errorf("result %+v", got)
	}
	calls, _ := os.ReadFile(root + "/calls")
	for _, want := range []string{
		"backup --json --quiet --host alice --group-by host --tag innkeeper-first-pass --exclude ",
		"\nbackup --json --quiet --host alice --group-by host --tag innkeeper --tag backup-" + testID + " --tag nightly --exclude " + root + "/files/.cache ",
		" --exclude .innkeeper-restore-* " + root + "/files " + root + "/config\n",
		"\nforget --quiet --group-by  --tag innkeeper-first-pass --unsafe-allow-remove-all\nforget --json --quiet --group-by  --tag innkeeper --keep-tag before-restore --keep-within 7d --keep-within-weekly 28d --keep-within-monthly 6m --prune\nstats --mode raw-data --json\n",
		"\ncheck --quiet --read-data-subset=3/10\n",
	} {
		if !strings.Contains(string(calls), want) {
			t.Errorf("no %q in\n%s", want, calls)
		}
	}
	// Before a restore, no backup goes: the one to put back may be the oldest.
	// That backup goes when the control plane says so.
	_ = os.Remove(root + "/calls")
	before := task
	before.BeforeRestore, before.Nightly = true, false
	if got := s.test(t.Context(), t, before); got.Snapshot == "" || got.Snapshots != nil {
		t.Errorf("before a restore: %+v", got)
	}
	calls, _ = os.ReadFile(root + "/calls")
	if c := string(calls); !strings.Contains(c, " --tag before-restore ") || strings.Contains(c, "--keep") || strings.Contains(c, "check") {
		t.Errorf("before a restore:\n%s", c)
	}
	_ = os.Remove(root + "/calls")
	after := task
	after.Forget = []string{"aaaa", "bbbb"}
	if got := s.test(t.Context(), t, after); !slices.Equal(got.Removed, []string{"aaaa", "bbbb", "old789"}) {
		t.Errorf("removed %q", got.Removed)
	}
	calls, _ = os.ReadFile(root + "/calls")
	if !strings.Contains(string(calls), "\nforget --quiet aaaa bbbb\nforget --json ") {
		t.Errorf("to forget:\n%s", calls)
	}

	// No secret is in the environment, only where it is.
	env, _ := os.ReadFile(root + "/env")
	if want := "AWS_DEFAULT_REGION=eu-1\nAWS_SHARED_CREDENTIALS_FILE=" + root + "/cred/s3\nRESTIC_CACHE_DIR=" + root + "/cache\nRESTIC_PASSWORD_FILE=" + root + "/cred/password\nRESTIC_REPOSITORY=" + task.Repository + "\n"; string(env) != want {
		t.Errorf("environment\n%s", env)
	}

	// What went away is not missed; what cannot be read is.
	write(t, root+"/errors", `{"message_type":"error","error":{"message":"open `+root+`/files/tmp/x: no such file or directory"},"during":"archival","item":"`+root+`/files/tmp/x"}`+"\n", 0o600)
	if got := s.test(t.Context(), t, task); got.Missing != "" || got.Snapshot == "" {
		t.Errorf("a file that went away: %+v", got)
	}
	var lines strings.Builder
	for _, n := range []string{"a", "b\\nc", "d", "e", "f", "g", "h"} {
		lines.WriteString(`{"message_type":"error","error":{"message":"read ` + root + `/files/` + n + `: input/output error"},"during":"archival","item":"` + root + `/files/` + n + `"}` + "\n")
	}
	write(t, root+"/errors", lines.String(), 0o600)
	if got, want := s.test(t.Context(), t, task).Missing, `Could not read "a", "b\nc", "d", "e", "f" and 2 more: read a: input/output error`; got != want {
		t.Errorf("missing %q", got)
	}

	// A check that finds damage does not undo the backup.
	write(t, root+"/damage", "error for tree 1234: not found\nFatal: repository contains errors\n", 0o600)
	if got := s.test(t.Context(), t, task); got.Problem != "" || got.Damage != "Could not read the backups back: repository contains errors" || !got.Checked {
		t.Errorf("damage: %+v", got)
	}

	write(t, root+"/fails", "", 0o600)
	if got := s.test(t.Context(), t, task); got.Problem != "Could not back the project up: no space left on device" || got.Snapshot != "" {
		t.Errorf("a failure: %+v", got)
	}
	_ = os.Remove(root + "/fails")
	// Without memory, the kernel ends it.
	s.restic = root + "/killed"
	write(t, s.restic, "#!/bin/sh\nkill -KILL $$\n", 0o700)
	if got := s.test(t.Context(), t, task); got.Problem != "Could not back the project up: restic was killed, probably because the server had no memory left" {
		t.Errorf("killed: %+v", got)
	}
	s.restic = root + "/restic"
	for code, tc := range map[string]struct{ problem, calls string }{
		"12": {"Could not back the project up: it was made with another password", "backup "},
		"1":  {"Could not back the project up: restic ended with exit status 1", "backup "},
		"10": {"", "backup init backup backup forget forget stats check "},
		"11": {"", "backup unlock backup backup forget forget stats check "},
	} {
		write(t, root+"/opens", code, 0o600)
		_ = os.Remove(root + "/calls")
		got := s.test(t.Context(), t, task)
		b, _ := os.ReadFile(root + "/calls")
		var calls strings.Builder
		for l := range strings.Lines(string(b)) {
			calls.WriteString(strings.Fields(l)[0] + " ")
		}
		if got.Problem != tc.problem || calls.String() != tc.calls {
			t.Errorf("exit status %s: %+v, calls %s", code, got, calls.String())
		}
	}
}

func TestMainNeedsSystemd(t *testing.T) {
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	if err := Main(t.Context(), []string{"step"}, io.Discard); err == nil {
		t.Error("it ran without credentials")
	}
	if err := Main(t.Context(), nil, io.Discard); err == nil {
		t.Error("it ran without arguments")
	}
}

// TestLiveRestic runs the restic that INNKEEPER_TEST_RESTIC names.
func TestLiveRestic(t *testing.T) {
	restic := os.Getenv("INNKEEPER_TEST_RESTIC")
	if restic == "" {
		t.Skip("INNKEEPER_TEST_RESTIC is not set")
	}
	s, root := inSandbox(t, restic)
	repository := filepath.Join(root, "repository")
	write(t, s.config+"/"+ConfigFile, `{"format":1}`, 0o600)
	write(t, s.files+"/sites/shop/public/index.php", "<?php echo 1;", 0o644)
	write(t, s.files+"/.cache/big", strings.Repeat("x", 1<<20), 0o644)
	write(t, s.files+"/.innkeeper/wordpress/shop/copy/db.sql", "x", 0o644)
	write(t, s.files+"/sites/shop/public/wp-content/cache/page", "x", 0o644)
	write(t, s.files+"/tmp/CACHEDIR.TAG", "Signature: 8a477f597d28d172789f06886806bc55\n", 0o644)
	write(t, s.files+"/tmp/x", "x", 0o644)
	write(t, s.databases+"/mariadb/alice_shop.sql", "-- shop", 0o600)
	write(t, s.containers+"/"+storageDir+"/volumes/shop_data/_data/x", "x", 0o644)
	write(t, s.containers+"/"+storageDir+"/overlay/image", "x", 0o644)
	if err := os.Symlink("/etc/passwd", s.files+"/link"); err != nil {
		t.Fatal(err)
	}
	task := Task{ID: testID, Account: "alice", Repository: repository, Keep: Keep{Days: 7, Weeks: 4, Months: 6}, Prune: true, CheckPart: 1}
	first := s.test(t.Context(), t, task)
	if first.Problem != "" || first.Missing != "" || first.Damage != "" || len(first.Snapshot) != 64 || first.Files != 6 || first.Stored == 0 ||
		!slices.Equal(first.Snapshots, []string{first.Snapshot}) || !first.Pruned || !first.Checked {
		t.Fatalf("result %+v", first)
	}
	list := s.exec(t.Context(), task, "ls", "latest")
	if l := string(list.stdout); !strings.Contains(l, "/sites/shop/public/index.php\n") || !strings.Contains(l, "/config/project.json\n") || !strings.Contains(l, "/tmp/x\n") ||
		!strings.Contains(l, "/databases/mariadb/alice_shop.sql\n") || !strings.Contains(l, "\n/volumes/shop_data/_data/x\n") || strings.Contains(l, "/overlay") ||
		strings.Contains(l, ".cache/") || strings.Contains(l, "/copy") || strings.Contains(l, "wp-content/cache") {
		t.Errorf("the backup has\n%s", l)
	}
	if out := s.exec(t.Context(), task, "dump", "latest", s.files+"/link"); strings.Contains(string(out.stdout), "root:") {
		t.Error("a link was followed")
	}
	// Nothing changed: hardly anything is added, and both are kept. Without
	// a prune and a check, the result does not claim them.
	task.Prune, task.CheckPart = false, 0
	second := s.test(t.Context(), t, task)
	if second.Problem != "" || second.Snapshot == first.Snapshot || len(second.Snapshots) != 2 || second.Added > 4096 || second.Pruned || second.Checked {
		t.Errorf("the second %+v", second)
	}
	// Data that is damaged is found.
	packs, _ := filepath.Glob(repository + "/data/*/*")
	for _, p := range packs {
		b, _ := os.ReadFile(p)
		b[len(b)/3] ^= 0xff
		_ = os.Chmod(p, 0o600)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	damage := ""
	for part := uint32(1); part <= CheckParts && damage == ""; part++ {
		task.CheckPart = part
		damage = s.test(t.Context(), t, task).Damage
	}
	if !strings.HasPrefix(damage, "Could not read the backups back: ") {
		t.Errorf("damage %q", damage)
	}
	// Another password opens nothing.
	write(t, s.credentials+"/"+PasswordFile, strings.ToUpper(testPassword), 0o600)
	if got := s.test(t.Context(), t, task); got.Problem != "Could not back the project up: it was made with another password" {
		t.Errorf("another password: %+v", got)
	}
}

// TestFullDisk: a backup does not take the last room of the disk that it goes
// to, which may be everybody's, and leaves nothing behind.
func TestFullDisk(t *testing.T) {
	restic := os.Getenv("INNKEEPER_TEST_RESTIC")
	if restic == "" {
		t.Skip("INNKEEPER_TEST_RESTIC is not set")
	}
	s, root := inSandbox(t, restic)
	repository := filepath.Join(root, "repository")
	taken := func() (n int64) {
		_ = filepath.WalkDir(repository, func(_ string, d os.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				if fi, err := d.Info(); err == nil {
					n += fi.Size()
				}
			}
			return nil
		})
		return n
	}
	disk := int64(leastFree + 60<<20)
	s.room = func() (uint64, error) { return uint64(max(disk-taken(), 0)), nil } //nolint:gosec // positive
	noise := make([]byte, 40<<20)
	for i := range 10 {
		_, _ = rand.Read(noise)
		write(t, fmt.Sprintf("%s/video%d", s.files, i), string(noise), 0o644)
	}
	task := Task{ID: testID, Account: "alice", Repository: repository, Keep: Keep{Days: 7}, Prune: true}
	if got := s.test(t.Context(), t, task); got.Problem != errNoRoom.Error() || got.Snapshot != "" {
		t.Errorf("result %+v", got)
	}
	if n := taken(); n > 1<<20 {
		t.Errorf("%d bytes stay on the full disk", n)
	}
	// With less to copy, or more room, it goes on as ever.
	disk += 1 << 30
	if got := s.test(t.Context(), t, task); got.Problem != "" || got.Snapshot == "" || !got.Pruned {
		t.Errorf("with room: %+v", got)
	}
}

// TestTidyFullDisk: old data goes also if there is no room to put the rest of
// it together anew.
func TestTidyFullDisk(t *testing.T) {
	s, root := inSandbox(t, strings.Replace(fake, `"forget --json")`, `"forget --json") case "$*" in *max-repack-size*) ;; *) exec sleep 60;; esac;`, 1))
	full := false
	s.room = func() (uint64, error) {
		if full {
			return leastFree - 1, nil
		}
		return minFree, nil
	}
	write(t, s.out+"/"+ResultFile, `{"id":"`+testID+`","snapshot":"abc123"}`, 0o600)
	r := Result{ID: testID, Snapshot: "abc123"}
	full = true
	s.tidy(t.Context(), Task{ID: testID, Account: Own, Keep: Keep{Days: 7}, Prune: true}, &r)
	if !r.Pruned || len(r.Snapshots) != 2 {
		calls, _ := os.ReadFile(root + "/calls")
		t.Errorf("result %+v, calls\n%s", r, calls)
	}
}

// TestNoCacheForADirectory: only what restic reads of a bucket is kept.
func TestNoCacheForADirectory(t *testing.T) {
	s, root := inSandbox(t, fake)
	for repository, want := range map[string]string{insideRepository: "--no-cache stats ", "s3:https://s3.example.com/b": "stats "} {
		_ = os.Remove(root + "/calls")
		s.exec(t.Context(), Task{Repository: repository}, "stats")
		if calls, _ := os.ReadFile(root + "/calls"); !strings.HasPrefix(strings.TrimSpace(string(calls))+" ", want) {
			t.Errorf("%s: %s", repository, calls)
		}
	}
}

// TestVolumes: the project may put anything where its volumes are.
func TestMailInBackups(t *testing.T) {
	s, root := inSandbox(t, fake)
	if err := os.Mkdir(s.mail, 0o700); err != nil {
		t.Fatal(err)
	}
	if r := s.test(t.Context(), t, Task{ID: testID, Account: "alice", Repository: "/r", Keep: Keep{Days: 7}}); r.Problem != "" {
		t.Fatal(r.Problem)
	}
	b, _ := os.ReadFile(root + "/calls")
	first, _, _ := strings.Cut(string(b), "\n")
	for _, want := range []string{" --exclude " + s.mail + "/.*", " --exclude " + s.mail + "/*/Maildir/tmp", " --exclude " + s.mail + "/**/dovecot.index*"} {
		if !strings.Contains(first, want+" ") {
			t.Errorf("without %q: %s", want, first)
		}
	}
	if !strings.HasSuffix(first, " "+s.mail) {
		t.Errorf("without the mail: %s", first)
	}
}

func TestVolumes(t *testing.T) {
	s, root := inSandbox(t, strings.Replace(fake, "echo \"$@\" >> ROOT/calls\n", "echo \"$PWD $@\" >> ROOT/calls\n", 1))
	task := Task{ID: testID, Account: "alice", Repository: "/r", Keep: Keep{Days: 7}}
	backups := func() string {
		t.Helper()
		_ = os.Remove(root + "/calls")
		r := s.test(t.Context(), t, task)
		b, _ := os.ReadFile(root + "/calls")
		first, _, _ := strings.Cut(string(b), "\n")
		return r.Problem + r.Missing + first
	}
	if got := backups(); strings.Contains(got, "volumes") || strings.Contains(got, "databases") {
		t.Errorf("a project without either: %s", got)
	}
	storage := s.containers + "/" + storageDir
	if err := os.MkdirAll(storage+"/volumes", 0o700); err != nil {
		t.Fatal(err)
	}
	if got := backups(); !strings.HasPrefix(got, storage+" backup ") || !strings.HasSuffix(got, " volumes") {
		t.Errorf("a project with volumes: %s", got)
	}
	if err := errors.Join(os.Remove(storage+"/volumes"), os.Symlink("/etc", storage+"/volumes")); err != nil {
		t.Fatal(err)
	}
	if got := backups(); !strings.HasPrefix(got, "The data of the project's container apps could not be read: ") || strings.HasSuffix(got, "volumes") {
		t.Errorf("a link in their place: %s", got)
	}
	for name, want := range map[string]string{
		s.files + "/sites/a": "sites/a", storage + "/volumes/shop_data/_data/x": "volumes/shop_data/_data/x", s.databases + "/mariadb/a.sql": "databases/mariadb/a.sql", "/x": "/x",
	} {
		if got := s.shown(name); got != want {
			t.Errorf("%s is shown as %s", name, got)
		}
	}
}
