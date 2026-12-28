// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
)

// LoadForeign fills an empty database from what another server's pg_dump wrote
// in the form of a tar archive (ADR-0060, decision 10), as a temporary user in
// the database's owner role. What is in it is hostile: pg_restore runs its SQL
// with the rights of the project and no others. A statement that fails, such as
// one about an extension that is there already, does not stop the rest.
func (s *Server) LoadForeign(ctx context.Context, name string, from io.Reader, as *syscall.Credential) (dump.Foreign, error) {
	var out dump.Foreign
	if _, err := checkName(name); err != nil {
		return out, err
	}
	user, password, err := s.CreateTemporaryUser(ctx, []string{name}, time.Now().Add(loadLimit))
	if err != nil {
		return out, err
	}
	defer func() { _ = s.DropTemporaryUser(context.WithoutCancel(ctx), user) }()
	cmd, err := s.restoreCommand(ctx, name, user, password, as)
	if err != nil {
		return out, err
	}
	said, listed := "", 0
	cmd.Stdin = from
	cmd.Stderr = &dump.Lines{Tell: func(l string) {
		if why, ok := strings.CutPrefix(l, "pg_restore: error: "); ok {
			said = withoutData(why)
			if strings.Contains(why, "ERROR:") {
				listed++
				out.Fail(said)
			}
		}
	}}
	// It ends with 1 if some statements failed.
	if err := cmd.Run(); ctx.Err() != nil {
		return out, ctx.Err()
	} else if err != nil && listed == 0 {
		if said != "" {
			return out, errors.New(said)
		}
		return out, fmt.Errorf("pg_restore: %w", err)
	}
	sess, err := s.open(ctx, name)
	if err != nil {
		return out, err
	}
	defer func() { _ = sess.Close(ctx) }()
	rows, err := sess.Query(ctx, "SELECT pg_catalog.count(*)::pg_catalog.text FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n "+
		"ON n.oid OPERATOR(pg_catalog.=) c.relnamespace WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema')")
	if err != nil || len(rows) != 1 {
		return out, errors.Join(err, errors.New("the tables cannot be counted"))
	}
	out.Tables, err = strconv.Atoi(rows[0][0])
	return out, err
}

var (
	quotedRE = regexp.MustCompile(`".*"`)
	// dataRE are errors that have a value in quotes, and not a name.
	dataRE = regexp.MustCompile(`invalid input|out of range|invalid byte|date/time|malformed|Key \(|syntax error at or near`)
)

// withoutData returns what pg_restore said of an error, without what may be a
// customer's data.
func withoutData(said string) string {
	said = strings.TrimPrefix(said, "could not execute query: ")
	if dataRE.MatchString(said) {
		return quotedRE.ReplaceAllString(said, `"…"`)
	}
	return said
}
