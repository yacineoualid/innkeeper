// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// frozen is a pauser with a made-up slice, whose kernel says events.
func frozen(t *testing.T, events string) (p *pauser, slice string, calls *[]string) {
	t.Helper()
	root := t.TempDir()
	slice = root + "/sys/fs/cgroup/user.slice/user-100001.slice"
	write(t, slice+"/cgroup.freeze", "0\n", 0o600)
	write(t, slice+"/cgroup.events", events, 0o600)
	write(t, root+Dir+"/alice/task", "{}", 0o600)
	calls = &[]string{}
	return &pauser{root: root, log: io.Discard, uid: func(string) (string, error) { return "100001", nil }, run: func(_ context.Context, name string, args ...string) error {
		*calls = append(*calls, name+" "+strings.Join(args, " "))
		return nil
	}}, slice, calls
}

func (p *pauser) state(t *testing.T, slice string) string {
	t.Helper()
	b, err := os.ReadFile(slice + "/cgroup.freeze")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestPause(t *testing.T) {
	p, slice, calls := frozen(t, "populated 1\nfrozen 1\n")
	if p.atRest("alice") {
		t.Error("at rest before anything happened")
	}
	if err := p.pause(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if got := p.state(t, slice); got != "1" || !p.atRest("alice") {
		t.Errorf("paused: %s, %v", got, p.atRest("alice"))
	}
	// systemd was told to end the pause before it began.
	if len(*calls) != 2 || !strings.Contains((*calls)[1], "--unit=innkeeper-backup-release-alice ") || !strings.Contains((*calls)[1], " --on-active=10 ") ||
		!strings.HasSuffix((*calls)[1], "/usr/bin/innkeeperd backup release alice") {
		t.Errorf("calls %q", *calls)
	}
	*calls = nil
	if err := p.resume(t.Context(), "alice", false); err != nil {
		t.Fatal(err)
	}
	if got := p.state(t, slice); got != "0" || !p.atRest("alice") || !slices.Equal(*calls, []string{"/usr/bin/systemctl stop innkeeper-backup-release-alice.timer"}) {
		t.Errorf("after it: %s, %v, %q", got, p.atRest("alice"), *calls)
	}
	// The timer comes after the end: nothing is late.
	if err := p.resume(t.Context(), "alice", true); err != nil || !p.atRest("alice") {
		t.Errorf("a timer that is not needed: %v", err)
	}
	// It ends a pause that is too long, and the backup says so.
	if err := errors.Join(p.pause(t.Context(), "alice"), p.resume(t.Context(), "alice", true), p.resume(t.Context(), "alice", false)); err != nil {
		t.Fatal(err)
	}
	if got := p.state(t, slice); got != "0" || p.atRest("alice") {
		t.Errorf("too long: %s, %v", got, p.atRest("alice"))
	}
	// The next backup starts afresh.
	if err := p.pause(t.Context(), "alice"); err != nil || !p.atRest("alice") {
		t.Errorf("the next pause: %v", err)
	}
}

func TestPauseThatCannotBe(t *testing.T) {
	// The kernel does not get the programs to stand still.
	p, slice, _ := frozen(t, "populated 1\nfrozen 0\n")
	if err := p.pause(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if got := p.state(t, slice); got != "0" || p.atRest("alice") {
		t.Errorf("not in time: %s, %v", got, p.atRest("alice"))
	}
	// Without a timer that would end it, there is no pause.
	p, slice, _ = frozen(t, "frozen 1\n")
	p.run = func(_ context.Context, name string, _ ...string) error {
		if strings.HasSuffix(name, "systemd-run") {
			return errors.New("no")
		}
		return nil
	}
	if err := p.pause(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if got := p.state(t, slice); got != "0" || p.atRest("alice") {
		t.Errorf("no timer: %s, %v", got, p.atRest("alice"))
	}
	// A project with no programs is at rest.
	if err := os.RemoveAll(slice); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(p.pause(t.Context(), "alice"), p.resume(t.Context(), "alice", false)); err != nil || !p.atRest("alice") {
		t.Errorf("no programs: %v, %v", err, p.atRest("alice"))
	}
	for _, name := range []string{"../alice", "", "Alice"} {
		if p.pause(t.Context(), name) == nil || p.resume(t.Context(), name, false) == nil {
			t.Errorf("%q was paused", name)
		}
	}
}

// TestPauseNeverStopsTheSystem: only accounts of projects have such a slice.
func TestPauseNeverStopsTheSystem(t *testing.T) {
	if _, err := uidOf("root"); err == nil {
		t.Error("root's slice would be paused")
	}
	if account.CheckUID(1000) == nil {
		t.Error("an ordinary user's slice would be paused")
	}
}

func TestDumpFiles(t *testing.T) {
	h := host(t)
	free := uint64(minFree + 100)
	h.Free = func(string) (uint64, error) { return free, nil }
	f, err := h.CreateDump("alice", "mariadb", "alice_shop.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, lookAfter)); err != nil {
		t.Fatal(err)
	}
	free = minFree - 1 // the disk fills up
	if _, err := f.Write([]byte("x")); err == nil || !strings.Contains(err.Error(), "not enough room") {
		t.Errorf("a full disk: %v", err)
	}
	_ = f.Close()
	if _, err := h.CreateDump("alice", "mariadb", "alice_shop.sql"); err == nil {
		t.Error("a dump was written over")
	}
	write(t, h.dir("alice", DatabasesDir, "mariadb", "alice_shop2.sql"), "x", 0o600)
	h.RemoveDump("alice", "mariadb", "alice_shop")
	if left, _ := os.ReadDir(h.dir("alice", DatabasesDir, "mariadb")); len(left) != 1 || left[0].Name() != "alice_shop2.sql" {
		t.Errorf("left %v", left)
	}
	if err := h.RemoveDumps("alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(h.dir("alice", DatabasesDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the dumps stayed: %v", err)
	}
}
