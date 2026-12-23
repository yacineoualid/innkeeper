// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		if strings.Contains(l, "%i") || strings.Contains(l, "CAP_DAC_READ_SEARCH") || strings.HasPrefix(l, "Description=") || strings.HasPrefix(l, "TimeoutStartSec=") || strings.Contains(l, ".mount") {
			continue
		}
		if !slices.Contains(own, l) {
			t.Errorf("it lacks %s", l)
		}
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
}
