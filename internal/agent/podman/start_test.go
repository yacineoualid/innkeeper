// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// project makes a home with an app's folder, and the start of a service.
func project(t *testing.T) (root, folder string, s Start) {
	t.Helper()
	root = t.TempDir()
	folder = filepath.Join(root, "home/alice/containers/shop")
	for _, d := range []string{folder + "/config", filepath.Join(root, "etc"), filepath.Join(root, appDir("alice", "shop"))} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // a test's
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		folder + "/config/a": "in the folder", folder + "/one": "one file", filepath.Join(root, "etc/shadow"): "the server's",
		filepath.Join(root, appDir("alice", "shop"), "web.env"): "A=1\n", filepath.Join(root, appDir("alice", "shop"), "web.env0"): "b\nc",
	} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, folder, Start{Account: "alice", UID: 100000, App: "shop", Service: "web", Hosts: "127.0.0.1\tlocalhost\n", Secrets: 1, Files: []File{{Content: "x", Mode: 0o440}}}
}

func canMount(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("only root mounts")
	}
	d := t.TempDir()
	if err := unix.Mount(d, d, "", unix.MS_BIND, ""); err != nil {
		t.Skipf("mounting is not allowed here: %v", err)
	}
	_ = unix.Unmount(d, unix.MNT_DETACH)
}

func TestPrepare(t *testing.T) {
	canMount(t)
	root, folder, s := project(t)
	s.Folders = []string{"config", "one", "new/deep", ""}
	dir := filepath.Join(root, mountsOf("alice", "shop", "web"))
	t.Cleanup(func() { _ = Clean(root, "alice", "shop", "web") })
	for range 2 { // again, over what is there
		if err := Prepare(root, s); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{
		"hosts": s.Hosts, "env": "A=1\n", "env0": "b\nc", "file0": "x", "folder0/a": "in the folder", "folder1": "one file", "folder3/one": "one file",
	} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want { //nolint:gosec // a test's
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
	var st unix.Stat_t
	for name, want := range map[string]struct{ uid, mode uint32 }{
		filepath.Join(dir, "env"): {100000, 0o400}, filepath.Join(dir, "file0"): {100000, 0o440}, filepath.Join(dir, "hosts"): {0, 0o644},
		filepath.Join(root, MountsDir): {0, 0o711}, filepath.Join(root, MountsDir, "alice"): {0, 0o710},
		folder + "/new": {100000, 0o755}, folder + "/new/deep": {100000, 0o755}, // made as the account's
	} {
		if err := unix.Stat(name, &st); err != nil || st.Uid != want.uid || st.Mode&0o777 != want.mode {
			t.Errorf("%s: UID %d, mode %o, %v", name, st.Uid, st.Mode&0o777, err)
		}
	}

	// What was opened stays mounted, whatever the project puts in its place.
	if err := os.Rename(folder+"/config", folder+"/old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "etc"), folder+"/config"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "folder0/a")); err != nil || string(b) != "in the folder" { //nolint:gosec // a test's
		t.Errorf("after a swap: %q, %v", b, err)
	}

	// Names change in place; the environment goes once the container runs.
	if err := UpdateHosts(root, "alice", "shop", "web", "short\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "hosts")); string(b) != "short\n" { //nolint:gosec // a test's
		t.Errorf("hosts %q", b)
	}
	if err := forgetEnvironment(root, s); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"env", "env0"} {
		if _, err := os.Stat(filepath.Join(dir, n)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s stays: %v", n, err)
		}
	}

	if err := Clean(root, "alice", "shop", "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, MountsDir, "alice")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("what was prepared stays: %v", err)
	}
	// The project's own files are as they were.
	if b, err := os.ReadFile(folder + "/old/a"); err != nil || string(b) != "in the folder" { //nolint:gosec // a test's
		t.Errorf("the project's file: %q, %v", b, err)
	}
	if err := Clean(root, "alice", "shop", "web"); err != nil {
		t.Errorf("a second time: %v", err)
	}
	if err := UpdateHosts(root, "alice", "shop", "web", "x"); err != nil {
		t.Errorf("the names of a service that does not run: %v", err)
	}
}

// TestPrepareRefusesLinks tries what a project can put in its folder.
func TestPrepareRefusesLinks(t *testing.T) {
	canMount(t)
	for name, plant := range map[string]func(root, folder string) error{
		"a link to the server's files": func(root, folder string) error { return os.Symlink(filepath.Join(root, "etc"), folder+"/x") },
		"a link up":                    func(_, folder string) error { return os.Symlink("../../../../etc", folder+"/x") },
		"a link within the folder":     func(_, folder string) error { return os.Symlink("config", folder+"/x") },
		"a link to a file":             func(root, folder string) error { return os.Symlink(filepath.Join(root, "etc/shadow"), folder+"/x") },
		"a FIFO":                       func(_, folder string) error { return unix.Mkfifo(folder+"/x", 0o600) },
		"the app's folder as a link": func(root, folder string) error {
			return errors.Join(os.Rename(folder, folder+".old"), os.Symlink(filepath.Join(root, "etc"), folder))
		},
	} {
		root, folder, s := project(t)
		if err := plant(root, folder); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{"x", "x/shadow"} {
			s.Folders = []string{f}
			err := Prepare(root, s)
			if err == nil {
				t.Errorf("%s: %s was mounted", name, f)
			}
			if err := Clean(root, "alice", "shop", "web"); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

// states are units' states, one per look.
type states map[string][]State

func (s states) State(_ context.Context, unit string) (State, error) {
	l := s[unit]
	if len(l) == 0 {
		return State{}, errors.New("no such unit")
	}
	if len(l) > 1 {
		s[unit] = l[1:]
	}
	return l[0], nil
}

func TestWait(t *testing.T) {
	unit := ServiceUnit("alice", "shop", "db")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for name, tc := range map[string]struct {
		condition string
		states    []State
		says      string
	}{
		"started at once":      {"started", []State{{Active: "active"}}, ""},
		"started later":        {"started", []State{{Active: "activating"}, {Active: "active"}}, "it does not run yet"},
		"completed at once":    {"completed", []State{{Active: "inactive", Ended: true, Result: "success"}}, ""},
		"completed later":      {"completed", []State{{Active: "active"}, {Active: "inactive", Ended: true, Result: "success"}}, "it has not completed yet"},
		"completed after boot": {"completed", []State{{Active: "inactive", Result: "success"}, {Active: "inactive", Ended: true, Result: "success"}}, "it has not completed yet"},
		"failed, then well":    {"completed", []State{{Active: "failed", Ended: true, Result: "exit-code"}, {Active: "inactive", Ended: true, Result: "success"}}, "it failed"},
	} {
		var out bytes.Buffer
		s := Start{Account: "alice", App: "shop", Service: "web", WaitFor: []Wait{{"db", tc.condition}}}
		if err := wait(ctx, s, states{unit: tc.states}, &out); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := out.String(); (tc.says == "") != (got == "") || !strings.Contains(got, tc.says) {
			t.Errorf("%s: says %q", name, got)
		}
	}
	// It ends when the unit is stopped.
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	s := Start{Account: "alice", App: "shop", Service: "web", WaitFor: []Wait{{"db", "started"}}}
	if err := wait(ctx, s, states{unit: {{Active: "failed"}}}, &bytes.Buffer{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("stopped: %v", err)
	}
}

// lookingUnits runs a function as the unit that a service waits for is
// looked at.
type lookingUnits func() State

func (f lookingUnits) State(context.Context, string) (State, error) { return f(), nil }

// TestWaitThenPrepare: a service that waits has nothing handed over yet, and
// starts as it is once the wait is over.
func TestWaitThenPrepare(t *testing.T) {
	canMount(t)
	root, _, s := project(t)
	t.Cleanup(func() { _ = Clean(root, "alice", "shop", "web") })
	s.WaitFor = []Wait{{"db", "started"}}
	save := func(s Start) {
		t.Helper()
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, startFile("alice", "shop", "web")), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	save(s)
	env := filepath.Join(root, mountsOf("alice", "shop", "web"), "env")
	looks := 0
	units := lookingUnits(func() State {
		looks++
		if _, err := os.Stat(env); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the environment lies ready while it waits: %v", err)
		}
		if looks == 1 {
			return State{Active: "activating"}
		}
		changed := s
		changed.Hosts = "127.0.0.1\tchanged\n"
		save(changed)
		return State{Active: "active"}
	})
	if err := waitAndPrepare(context.Background(), root, s, units, io.Discard); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(env); err != nil || string(b) != "A=1\n" { //nolint:gosec // a test's
		t.Errorf("the environment: %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(env), "hosts")); err != nil || !strings.Contains(string(b), "changed") { //nolint:gosec // a test's
		t.Errorf("hosts: %q, %v", b, err)
	}
	if looks != 2 {
		t.Errorf("looked %d times", looks)
	}
}

func TestParseState(t *testing.T) {
	st := parseState("ActiveState=inactive\nResult=success\nExecMainExitTimestampMonotonic=12\nControlGroup=/user.slice/x\n")
	if st != (State{Active: "inactive", Result: "success", Ended: true, Cgroup: "/user.slice/x"}) {
		t.Errorf("%+v", st)
	}
	if parseState("ActiveState=active\nExecMainExitTimestampMonotonic=0\n").Ended {
		t.Error("a unit that never ended did")
	}
}

func TestTail(t *testing.T) {
	var out tail
	for i := range 3000 {
		_, _ = out.Write([]byte("line " + strings.Repeat("x", i%7) + "\n"))
	}
	_, _ = out.Write([]byte("time=\"x\" level=warning\n\nfirst\nsecond\n  last \xff\n"))
	if s := out.String(); s != "first second last ?" {
		t.Errorf("%q", s)
	}
	if len(out.b) > 9<<10 {
		t.Errorf("%d bytes kept", len(out.b))
	}
}

func TestClearPause(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, RunDir, "alice/libpod/tmp")
	record := filepath.Join(dir, "pause.pid")
	if err := clearPause(root, alice); err != nil {
		t.Errorf("without a folder: %v", err)
	}
	for _, d := range []string{dir, filepath.Join(root, "proc/500"), filepath.Join(root, "proc/501")} {
		if err := os.MkdirAll(d, 0o755); err != nil { //nolint:gosec // a test's
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{
		"proc/500/status": "Name:\tpodman\nUid:\t100000\t100000\t100000\t100000\n", "proc/501/status": "Name:\tphp\nUid:\t100001\t100001\t100001\t100001\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := clearPause(root, alice); err != nil {
		t.Errorf("without a record: %v", err)
	}
	for text, stays := range map[string]bool{"500": true, "500\n": true, "501": false, "502": false, "": false, "1": false, "x": false} {
		if err := os.WriteFile(record, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		err := clearPause(root, alice)
		if _, serr := os.Stat(record); err != nil || (serr == nil) != stays {
			t.Errorf("a record of %q: stays %v, %v", text, serr == nil, err)
		}
	}
	// A link in its place leads nowhere.
	other := filepath.Join(root, "pause.pid")
	if err := os.WriteFile(other, []byte("502"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(record)
	if err := errors.Join(os.Remove(dir), os.Symlink(root, dir)); err != nil {
		t.Fatal(err)
	}
	_ = clearPause(root, alice)
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a file outside the folder was removed: %v", err)
	}
}
