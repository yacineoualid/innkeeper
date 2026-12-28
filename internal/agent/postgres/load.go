// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
)

// Reset empties a database. Nobody but its owner role may connect to it
// afterwards, until ApplyUser lets its users in again.
func (s *Server) Reset(ctx context.Context, name string) error {
	if err := s.DropDatabase(ctx, name); err != nil {
		return err
	}
	return s.ApplyDatabase(ctx, name)
}

// EndSessions ends the sessions that use a database.
func (s *Server) EndSessions(ctx context.Context, name string) error {
	if _, err := checkName(name); err != nil {
		return err
	}
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close(ctx) }()
	_, err = sess.Query(ctx, "SELECT pg_terminate_backend(pid)::text FROM pg_stat_activity WHERE datname = $1", name)
	return err
}

// loadLimit is how long the temporary user that loads a database lives. One
// that connected before stays connected.
const loadLimit = 12 * time.Hour

// Load fills an empty database from a Dump, as a temporary user in the
// database's owner role: all of it, or nothing. The file may come from the
// project. pg_restore runs the SQL in it with the project's rights only, and
// no command of psql's.
func (s *Server) Load(ctx context.Context, r dump.LoadRequest) error {
	if _, err := checkName(r.Database); err != nil {
		return err
	}
	f, err := r.Open(DumpSuffix)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	user, password, err := s.CreateTemporaryUser(ctx, []string{r.Database}, time.Now().Add(loadLimit))
	if err != nil {
		return err
	}
	defer func() { _ = s.DropTemporaryUser(context.WithoutCancel(ctx), user) }()
	cmd, err := s.restoreCommand(ctx, r.Database, user, password, r.As, "--single-transaction", "--exit-on-error")
	if err != nil {
		return err
	}
	stderr := &dump.Tail{}
	cmd.Stdin, cmd.Stderr = f, stderr
	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case stderr.String() != "":
			return errors.New(strings.TrimPrefix(stderr.String(), "pg_restore: error: "))
		}
		return fmt.Errorf("pg_restore: %w", err)
	}
	return nil
}

// restoreCommand is pg_restore, which reads an archive and loads it into a
// database as a user, in the database's owner role.
func (s *Server) restoreCommand(ctx context.Context, db, user, password string, as *syscall.Credential, more ...string) (*exec.Cmd, error) {
	fam, err := familyOf(s.OS)
	if err != nil {
		return nil, err
	}
	//nolint:gosec // no shell, and the names were checked
	cmd := exec.CommandContext(ctx, filepath.Join(filepath.Dir(layouts[fam].binary), "pg_restore"), append([]string{
		"--host=" + SocketDir, "--port=" + strconv.Itoa(Port), "--username=" + user, "--no-password", "--role=" + db,
		"--no-owner", "--no-privileges", "--dbname=" + db,
	}, more...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "PGPASSWORD=" + password, "PGCONNECT_TIMEOUT=30"}
	if as != nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: as}
	}
	cmd.WaitDelay = 10 * time.Second
	return cmd, nil
}

// Script writes a dump as SQL, for psql. pg_restore only reads the archive for
// that, and connects to nothing.
func (s *Server) Script(ctx context.Context, r dump.ScriptRequest, w io.Writer) error {
	if _, err := checkName(r.Database); err != nil {
		return err
	}
	fam, err := familyOf(s.OS)
	if err != nil {
		return err
	}
	program := filepath.Join(filepath.Dir(layouts[fam].binary), "pg_restore")
	if !s.exists(program) {
		return errors.New("PostgreSQL is not on this server any longer, and only its programs read the copy")
	}
	return dump.Pipe(func(w io.Writer) error { return r.Copy(ctx, DumpSuffix, w) }, func(archive io.Reader) error {
		cmd := exec.CommandContext(ctx, program, "--file=-", "--no-owner", "--no-privileges") //nolint:gosec // no shell
		cmd.Dir, cmd.Env = "/", []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
		if r.As != nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: r.As}
		}
		cmd.WaitDelay = 10 * time.Second
		stderr := &dump.Tail{}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = archive, w, stderr
		err := cmd.Run()
		if err != nil && ctx.Err() == nil && stderr.String() != "" {
			return errors.New(strings.TrimPrefix(stderr.String(), "pg_restore: error: "))
		}
		return err
	})
}
