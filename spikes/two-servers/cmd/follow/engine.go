// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/spikes/two-servers/line"
)

const (
	shop     = "shop"
	mover    = "mover"
	password = "only-for-this-spike"
)

// engine is one of the two databases, with what differs between them.
type engine interface {
	name() string
	tables() []string
	insert(table, columns string, n, rows int) string
	bind(q string) string
	insertPost(ctx context.Context, tx *sql.Tx, no string) (int64, error)

	// start makes a server of its own in dir. follow is with what others need to follow it.
	start(ctx context.Context, dir string, port, id int, follow bool) (*server, error)
	open(port int, db string) (*sql.DB, error)
	// copyAll copies the whole database, or only some of its tables.
	copyAll(ctx context.Context, w *way, only []string) error
	// marks say which tables have changed: those whose mark is another one.
	marks(ctx context.Context, d *sql.DB) (map[string]string, error)
	// follow has b hold a copy that follows a; it returns once b has caught up.
	follow(ctx context.Context, w *way) error
	// catchUp waits, while nobody writes, until b has all that a has.
	catchUp(ctx context.Context, w *way) error
	unfollow(ctx context.Context, w *way) error
	// dump writes the database down, as a backup does.
	dump(ctx context.Context, port int, to string) error
	sum(ctx context.Context, d *sql.DB, table string) (string, error)
}

// way is from the old server to the new one.
type way struct {
	dir   string
	aPort int // the old server, by way of the slow line
	bPort int
	a, b  *sql.DB // a is beside the old server
	aRoot *sql.DB
	bRoot *sql.DB
	line  *line.Line
	at    [2]string // up to where b has a's log
}

type server struct {
	cmd *exec.Cmd
	end syscall.Signal
}

func (s *server) stop() {
	_ = s.cmd.Process.Signal(s.end)
	_ = s.cmd.Wait()
}

func as(name string) (*syscall.Credential, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil //nolint:gosec // of this system
}

// run runs a program, and says what it had to say if it fails.
func run(ctx context.Context, c *syscall.Credential, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the spike's own
	cmd.Env = append(os.Environ(), env...)
	if c != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: c}
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, last(out))
	}
	return nil
}

func last(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.Join(lines[max(0, len(lines)-4):], " | ")
}

// pipe has what the first program writes read by the second one.
func pipe(ctx context.Context, env []string, from, to []string) error {
	a, b := exec.CommandContext(ctx, from[0], from[1:]...), exec.CommandContext(ctx, to[0], to[1:]...) //nolint:gosec // the spike's own
	a.Env, b.Env = append(os.Environ(), env...), append(os.Environ(), env...)
	var aErr, bErr bytes.Buffer
	a.Stderr, b.Stderr, b.Stdout = &aErr, &bErr, &bErr
	out, err := a.StdoutPipe()
	if err != nil {
		return err
	}
	b.Stdin = out
	if err := b.Start(); err != nil {
		return err
	}
	if err := a.Start(); err != nil {
		return err
	}
	errB := b.Wait()
	errA := a.Wait()
	if errB != nil {
		return fmt.Errorf("%s: %w: %s", to[0], errB, last(bErr.Bytes()))
	}
	if errA != nil {
		return fmt.Errorf("%s: %w: %s", from[0], errA, last(aErr.Bytes()))
	}
	return nil
}

func ready(ctx context.Context, d *sql.DB) error {
	var err error
	for range 120 {
		if err = d.PingContext(ctx); err == nil {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}
