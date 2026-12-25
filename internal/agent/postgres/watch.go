// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Watcher looks at the connections again and again over one session (ADR-0035,
// decision 13).
type Watcher struct{ sess Session }

// Watch starts a session for looks. Close ends it.
func (s *Server) Watch(ctx context.Context) (database.Watcher, error) {
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return nil, err
	}
	return &Watcher{sess}, nil
}

// Close ends the session.
func (w *Watcher) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = w.sess.Close(ctx)
}

// Look returns the connections of the projects' users, and the processes that
// help with their questions. PostgreSQL has a process for each.
func (w *Watcher) Look(ctx context.Context) ([]database.Connection, error) {
	rows, err := w.sess.Query(ctx, `SELECT pid::text, usename::text, datname::text, (backend_type = 'parallel worker')::text,
	(CASE WHEN state = 'active' THEN GREATEST(0, EXTRACT(epoch FROM clock_timestamp() - query_start) * 1000) ELSE 0 END)::bigint::text,
	(EXTRACT(epoch FROM backend_start) * 1000000)::bigint::text
FROM pg_stat_activity
WHERE datname IS NOT NULL AND usename <> 'postgres' AND backend_type IN ('client backend', 'parallel worker')`)
	if err != nil {
		return nil, err
	}
	out := make([]database.Connection, 0, len(rows))
	for _, r := range rows {
		if len(r) != 6 {
			return nil, errors.New("PostgreSQL's list of connections has other columns than it should")
		}
		pid, err1 := strconv.Atoi(r[0])
		ms, err2 := strconv.ParseInt(r[4], 10, 64)
		began, err3 := strconv.ParseUint(r[5], 10, 64)
		if err := errors.Join(err1, err2, err3); err != nil {
			return nil, fmt.Errorf("PostgreSQL's list of connections: %w", err)
		}
		out = append(out, database.Connection{
			ID: began, Task: pid, User: r[1], Database: r[2], Helper: r[3] == "true", Running: time.Duration(ms) * time.Millisecond,
		})
	}
	return out, nil
}

// Refused is what PostgreSQL does not count.
func (w *Watcher) Refused(context.Context) (uint64, bool, error) { return 0, false, nil }

// End closes connections, those that are still there: they are known by when
// they began, as another process can have the same number by now.
func (w *Watcher) End(ctx context.Context, ids []uint64) error {
	began := make([]string, len(ids))
	for i, id := range ids {
		began[i] = strconv.FormatUint(id, 10)
	}
	if len(began) == 0 {
		return nil
	}
	_, err := w.sess.Query(ctx, `SELECT pg_terminate_backend(pid)::text FROM pg_stat_activity
WHERE backend_type = 'client backend' AND usename <> 'postgres'
	AND (EXTRACT(epoch FROM backend_start) * 1000000)::bigint IN (`+strings.Join(began, ", ")+`)`)
	return err
}
