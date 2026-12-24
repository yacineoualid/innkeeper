// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// launched is how long systemd gets to take the message that a container runs.
const launched = time.Minute

// launch is `innkeeperd container run NAME ARGUMENTS`, the command of the
// units that hold a container. It runs Podman, which starts the container in
// the background, and tells systemd that the unit runs and which process to
// watch: the container's conmon.
//
// Podman could tell that itself, and ends as soon as it has. But systemd reads
// such messages later, and by then has to find out which unit the sender was
// in. If it was busy, such as with a reload of its units, the sender is gone,
// the message counts for nothing, and the start has failed. The agent reloads
// units again and again while a server starts. So this process stays until
// systemd has read the message.
func launch(ctx context.Context, program, name string, args []string) error {
	run, socket := os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("NOTIFY_SOCKET")
	if name == "" || strings.ContainsAny(name, "/\x00") || run == "" {
		return errors.New("not the name of a container, or no folder for its state")
	}
	pidFile := filepath.Join(run, name+".conmon")
	if err := os.Remove(pidFile); err != nil && !errors.Is(err, fs.ErrNotExist) { //nolint:gosec // the account's own folder, as the account
		return err
	}
	if len(args) == 0 || args[0] != "run" {
		return errors.New("not podman run")
	}
	args = append([]string{"run", "--conmon-pidfile", pidFile}, args[1:]...)
	cmd := exec.CommandContext(ctx, program, args...) //nolint:gosec // from the unit, which root wrote
	// What it writes goes where the unit's output goes, without this process
	// in between: the container keeps it.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Told to stop, Podman gets to clean up.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 15 * time.Second
	if err := cmd.Run(); err != nil {
		return err
	}
	b, err := os.ReadFile(pidFile) //nolint:gosec // the account's own folder, as the account
	if err != nil {
		return fmt.Errorf("find the container's conmon: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return fmt.Errorf("find the container's conmon: %w", err)
	}
	return notifyReady(socket, pid)
}

// notifyReady tells systemd that the unit runs, with pid as its main process,
// and returns once systemd has read it.
func notifyReady(socket string, pid int) error {
	if socket == "" {
		return errors.New("systemd did not ask to be told")
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err := fmt.Fprintf(conn, "MAINPID=%d\nREADY=1", pid); err != nil {
		return err
	}
	// systemd closes the end of a pipe that comes with this message (since
	// version 246), and it reads one message after another.
	read, write, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = read.Close() }()
	err = sendFile(conn, "BARRIER=1", write)
	_ = write.Close()
	if err != nil {
		return err
	}
	if err := read.SetReadDeadline(time.Now().Add(launched)); err != nil {
		return err
	}
	if _, err := read.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		return fmt.Errorf("systemd did not take the message that the container runs: %w", err)
	}
	return nil
}

// sendFile sends a message with an open file. Go's WriteMsgUnix does not take
// a connection that has an address already.
func sendFile(conn *net.UnixConn, message string, f *os.File) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var sent error
	if err := raw.Write(func(fd uintptr) bool {
		sent = syscall.Sendmsg(int(fd), []byte(message), syscall.UnixRights(int(f.Fd())), nil, 0)
		return !errors.Is(sent, syscall.EAGAIN)
	}); err != nil {
		return err
	}
	return sent
}
