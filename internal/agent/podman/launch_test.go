// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeSystemd takes messages as systemd does, each after a delay, and closes
// the files that come with them. It returns the messages once told to stop.
func fakeSystemd(t *testing.T, delay time.Duration) (socket string, messages func() []string) {
	t.Helper()
	socket = filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	done := make(chan struct{})
	go func() {
		defer close(done)
		b, oob := make([]byte, 4096), make([]byte, 1024)
		for {
			n, oobn, _, _, err := conn.ReadMsgUnix(b, oob)
			if err != nil {
				return
			}
			time.Sleep(delay)
			got = append(got, string(b[:n]))
			msgs, _ := syscall.ParseSocketControlMessage(oob[:oobn])
			for _, m := range msgs {
				fds, _ := syscall.ParseUnixRights(&m)
				for _, fd := range fds {
					_ = syscall.Close(fd)
				}
			}
		}
	}()
	return socket, func() []string {
		_ = conn.Close()
		<-done
		return got
	}
}

// TestLaunch: the message that a container runs names its conmon, and whoever
// sends it stays until systemd, which may be busy, has read it.
func TestLaunch(t *testing.T) {
	dir := t.TempDir()
	podman := filepath.Join(dir, "podman")
	if err := os.WriteFile(podman, []byte(`#!/bin/sh
echo "$@" >"$XDG_RUNTIME_DIR/arguments"
[ "$5" != broken ] || exit 125
echo 4711 >"$3"
`), 0o700); err != nil { //nolint:gosec // a program
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)

	socket, messages := fakeSystemd(t, 200*time.Millisecond)
	t.Setenv("NOTIFY_SOCKET", socket)
	begin := time.Now()
	if err := launch(t.Context(), podman, "shop.web", []string{"run", "--detach", "image", "a b"}); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begin); took < 400*time.Millisecond {
		t.Errorf("it left after %v, before systemd had read both messages", took)
	}
	if got := messages(); len(got) != 2 || got[0] != "MAINPID=4711\nREADY=1" || got[1] != "BARRIER=1" {
		t.Errorf("systemd got %q", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "arguments")) //nolint:gosec // a test's
	if want := "run --conmon-pidfile " + dir + "/shop.web.conmon --detach image a b\n"; err != nil || string(b) != want {
		t.Errorf("podman got %q, %v, want %q", b, err, want)
	}

	// A container that does not start is not said to run. What an earlier start
	// wrote is no answer.
	socket, messages = fakeSystemd(t, 0)
	t.Setenv("NOTIFY_SOCKET", socket)
	err = launch(t.Context(), podman, "shop.web", []string{"run", "--detach", "broken"})
	if err == nil || !strings.Contains(err.Error(), "125") {
		t.Errorf("a container that does not start: %v", err)
	}
	if got := messages(); len(got) != 0 {
		t.Errorf("systemd got %q", got)
	}
	for _, args := range [][]string{{"rm", "--all"}, {}} {
		if err := launch(t.Context(), podman, "shop.web", args); err == nil {
			t.Errorf("podman %q was run", args)
		}
	}
}

// TestClearState: what Podman remembers of containers that were killed goes,
// and only if nothing of the account's containers runs.
func TestClearState(t *testing.T) {
	for _, tt := range []struct {
		name string
		// processes are names by ID and user, as "500 100000".
		processes map[string]string
		pause     string
		stays     bool
	}{
		{"nothing runs", nil, "", false},
		{"nothing runs, and the pause process is gone", nil, "500", false},
		{"a container runs", map[string]string{"500 100000": "conmon"}, "", true},
		{"podman runs", map[string]string{"500 100000": "podman"}, "", true},
		{"the pause process runs", map[string]string{"500 100000": "catatonit"}, "500", true},
		{"another account's containers run", map[string]string{"500 100001": "conmon", "501 100001": "podman"}, "", false},
		{"a program of the project's runs", map[string]string{"500 100000": "node"}, "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, text string) string {
				t.Helper()
				p := filepath.Join(root, name)
				if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o600)); err != nil { //nolint:gosec // a test's
					t.Fatal(err)
				}
				return p
			}
			write("proc/1/comm", "systemd\n")
			for id, name := range tt.processes {
				pid, uid, _ := strings.Cut(id, " ")
				write("proc/"+pid+"/comm", name+"\n")
				write("proc/"+pid+"/status", "Name:\t"+name+"\nUid:\t"+strings.Repeat(uid+"\t", 4)+"\n")
			}
			if err := clearState(root, alice); err != nil {
				t.Fatalf("without a folder: %v", err)
			}
			run := strings.TrimPrefix(alice.run(), "/")
			files := []string{write(run+"/libpod/tmp/alive", ""), write("dev/shm/libpod_rootless_lock_100000", "locks")}
			other := write("dev/shm/libpod_rootless_lock_100001", "locks")
			if tt.pause != "" {
				write(run+"/libpod/tmp/pause.pid", tt.pause)
			}
			if err := clearState(root, alice); err != nil {
				t.Fatal(err)
			}
			for _, f := range files {
				if _, err := os.Stat(f); (err == nil) != tt.stays {
					t.Errorf("%s stays: %v, want %v", filepath.Base(f), err == nil, tt.stays)
				}
			}
			if _, err := os.Stat(other); err != nil {
				t.Errorf("another account's file: %v", err)
			}
		})
	}
}
