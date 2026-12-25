// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Watcher looks at the connections again and again over one session: starting a
// client each time would cost more than the looks (ADR-0035, decision 13).
type Watcher struct {
	in  io.WriteCloser
	out *bufio.Reader
	// kill ends the client at once, and wait returns once it is gone.
	kill func()
	wait func() error
}

// Watch starts a session for looks. Close ends it.
func (s *Server) Watch(ctx context.Context) (database.Watcher, error) {
	return watchWith(ctx, "mariadb", "--protocol=socket", "--user=root")
}

func watchWith(ctx context.Context, name string, args ...string) (*Watcher, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, name, append(args, "--batch", "--skip-column-names", "--unbuffered", "--default-character-set=utf8mb4")...) //nolint:gosec // the client, with fixed arguments
	in, err := cmd.StdinPipe()
	if err == nil {
		var out io.ReadCloser
		if out, err = cmd.StdoutPipe(); err == nil {
			if err = cmd.Start(); err == nil {
				return &Watcher{in: in, out: bufio.NewReader(out), kill: cancel, wait: cmd.Wait}, nil
			}
		}
	}
	cancel()
	return nil, fmt.Errorf("start the mariadb client: %w", err)
}

// Close ends the session.
func (w *Watcher) Close() {
	_ = w.in.Close()
	w.kill()
	_ = w.wait()
}

const (
	// lookEnd is the line after an answer. No name in it can be that.
	lookEnd = "-- end --"
	// lookTimeout is how long an answer may take. The client ends then.
	lookTimeout = 10 * time.Second
)

func (w *Watcher) ask(sql string) ([][]string, error) {
	late := time.AfterFunc(lookTimeout, w.kill)
	defer late.Stop()
	if _, err := io.WriteString(w.in, sql+";\nSELECT '"+lookEnd+"';\n"); err != nil {
		return nil, fmt.Errorf("ask MariaDB: %w", err)
	}
	var rows [][]string
	for {
		line, err := w.out.ReadString('\n')
		if err != nil {
			// In batch mode the client ends at the first error.
			return nil, fmt.Errorf("ask MariaDB: %w", err)
		}
		if line = strings.TrimSuffix(line, "\n"); line == lookEnd {
			return rows, nil
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
}

// Look returns the connections of all users but MariaDB's own. TID is the
// thread's ID in the kernel.
func (w *Watcher) Look(context.Context) ([]database.Connection, error) {
	rows, err := w.ask("SELECT ID, TID, USER, COALESCE(DB, ''), IF(COMMAND IN ('Sleep', 'Daemon', 'Connect'), 0, CAST(TIME_MS AS UNSIGNED)) " +
		"FROM information_schema.PROCESSLIST WHERE USER NOT IN ('root', 'system user', 'unauthenticated user')")
	if err != nil {
		return nil, err
	}
	out := make([]database.Connection, 0, len(rows))
	for _, r := range rows {
		if len(r) != 5 {
			return nil, errors.New("MariaDB's list of connections has other columns than it should")
		}
		id, err1 := strconv.ParseUint(r[0], 10, 64)
		task, err2 := strconv.Atoi(r[1])
		ms, err3 := strconv.ParseInt(r[4], 10, 64)
		if err := errors.Join(err1, err2, err3); err != nil {
			return nil, fmt.Errorf("MariaDB's list of connections: %w", err)
		}
		out = append(out, database.Connection{ID: id, Task: task, User: r[2], Database: r[3], Running: time.Duration(ms) * time.Millisecond})
	}
	return out, nil
}

// Refused returns how many connections MariaDB has refused. A user that has too
// many already is among them.
func (w *Watcher) Refused(context.Context) (uint64, bool, error) {
	rows, err := w.ask("SHOW GLOBAL STATUS LIKE 'Aborted_connects'")
	if err != nil {
		return 0, false, err
	}
	if len(rows) != 1 || len(rows[0]) != 2 {
		return 0, false, nil
	}
	n, err := strconv.ParseUint(rows[0][1], 10, 64)
	return n, err == nil, err
}

// End closes connections, those that are still there.
func (w *Watcher) End(ctx context.Context, ids []uint64) error {
	var script strings.Builder
	for _, id := range ids {
		script.WriteString("KILL CONNECTION " + strconv.FormatUint(id, 10) + ";\n")
	}
	// With a client of its own, which goes on after one that is gone already.
	cmd := exec.CommandContext(ctx, "mariadb", "--batch", "--force", "--protocol=socket", "--user=root")
	cmd.Stdin = strings.NewReader(script.String())
	if out, err := cmd.CombinedOutput(); err != nil && !strings.Contains(string(out), "ERROR 1094") {
		return fmt.Errorf("close connections to MariaDB: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
