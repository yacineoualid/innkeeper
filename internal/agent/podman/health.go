// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Health is a service's health check.
type Health struct {
	// Test is the command, run in the container.
	Test []string `json:"test"`
	// The times are in seconds.
	Interval    uint32 `json:"interval"`
	Timeout     uint32 `json:"timeout"`
	Retries     uint32 `json:"retries"`
	StartPeriod uint32 `json:"start_period"`
}

const (
	cgroupRoot = "/sys/fs/cgroup"
	// checkMark is an environment variable of a check's processes, by which
	// one that takes too long is found.
	checkMark = "INNKEEPER_CHECK"
	// maxCheckOutput is how much of a failing check's output is kept.
	maxCheckOutput = 300
)

// Check runs a health check once and returns why it failed. Podman's own
// checks need a timer in a systemd of the account's, which it does not have
// (ADR-0024). The command runs with podman exec, which must be in the
// control group of the service: Podman may not move a process there from
// another one.
func Check(ctx context.Context, acct string, uid uint32, cgroup, container string, h Health) error {
	if len(h.Test) == 0 {
		return errors.New("the health check has no command")
	}
	timeout := time.Duration(h.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	// Podman itself needs a moment.
	ctx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()
	mark, err := random()
	if err != nil {
		return err
	}
	mark = checkMark + "=" + mark
	group := filepath.Join(cgroupRoot, cgroup)
	dir, err := os.Open(filepath.Join(group, "runtime")) //nolint:gosec // systemd's own answer
	if err != nil {
		return errors.New("its container does not run")
	}
	defer func() { _ = dir.Close() }()

	a := Account{Name: acct, UID: uid}
	args := append([]string{"exec", "--env", mark, container}, h.Test...)
	cmd := exec.CommandContext(ctx, Program, args...) //nolint:gosec // the project's own command, in its container
	cmd.Dir, cmd.Env = "/", append([]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}, environment(a)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential:  &syscall.Credential{Uid: uid, Gid: uid},
		UseCgroupFD: true, CgroupFD: int(dir.Fd()), //nolint:gosec // a descriptor
		Setsid: true,
	}
	var out tail
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	start := time.Now()
	err = cmd.Run()
	if err == nil && time.Since(start) <= timeout+5*time.Second {
		return nil
	}
	if ctx.Err() != nil {
		// Ending podman leaves the command itself running in the container.
		killMarked(group, mark)
		return fmt.Errorf("it took longer than %s", timeout)
	}
	if text := out.String(); text != "" {
		return errors.New(text)
	}
	return err
}

// tail keeps the end of what is written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 8<<10 {
		t.b = append(t.b[:0], t.b[len(t.b)-4<<10:]...)
	}
	return len(p), nil
}

// String is the last lines that say something, on one line. Podman's own
// remarks about its processes are left out.
func (t *tail) String() string {
	var keep []string
	for line := range bytes.SplitSeq(t.b, []byte("\n")) {
		l := strings.TrimSpace(strings.ToValidUTF8(string(line), "?"))
		if l == "" || strings.HasPrefix(l, "time=\"") {
			continue
		}
		keep = append(keep, l)
	}
	s := strings.Join(keep[max(0, len(keep)-3):], " ")
	if len(s) > maxCheckOutput {
		s = strings.ToValidUTF8(s[:maxCheckOutput], "") + "…"
	}
	return s
}

// killMarked ends the processes of a control group that have the mark in
// their environment.
func killMarked(group, mark string) {
	_ = filepath.WalkDir(group, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "cgroup.procs" {
			return nil //nolint:nilerr // a group that ended
		}
		b, err := os.ReadFile(path) //nolint:gosec // the kernel's file
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		for p := range strings.FieldsSeq(string(b)) {
			pid, err := strconv.Atoi(p)
			if err != nil || pid <= 1 {
				continue
			}
			// Opened before its environment is read: the number may be
			// another process's by the time it is ended.
			fd, err := unix.PidfdOpen(pid, 0)
			if err != nil {
				continue
			}
			env, err := os.ReadFile(filepath.Join("/proc", p, "environ")) //nolint:gosec // a number from the kernel
			if err == nil && bytes.Contains(append([]byte{0}, env...), []byte("\x00"+mark+"\x00")) {
				_ = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
			}
			_ = unix.Close(fd)
		}
		return nil
	})
}
