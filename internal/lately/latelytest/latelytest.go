// SPDX-License-Identifier: AGPL-3.0-only

// Package latelytest helps the tests of all that writes entries about projects into the audit log.
package latelytest

import (
	"context"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/lately"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// Watch looks, when the test ends, whether each entry that a project's people are to read says which project it is.
// The database works that out from the target and the details (project_of_event): one that it cannot find is an entry
// that nobody reads. An account of another server that came to nothing here has none.
func Watch(t testing.TB, st *store.Store) {
	t.Helper()
	t.Cleanup(func() {
		rows, err := st.Pool().Query(context.Background(),
			`SELECT DISTINCT action, target_type, details::text FROM audit_events WHERE project_id IS NULL AND action = ANY ($1)
AND NOT (target_type = 'move' AND coalesce(details ->> 'project', '') = '')`, lately.Told(true))
		if err != nil {
			t.Error(err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var action, kind, details string
			if err := rows.Scan(&action, &kind, &details); err != nil {
				t.Error(err)
				return
			}
			t.Errorf("an entry says of no project that it is its own: %s about a %s, %s", action, kind, details)
		}
		if err := rows.Err(); err != nil {
			t.Error(err)
		}
	})
}
