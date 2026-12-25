// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// DumpSuffix is that of a database's dump (ADR-0028, decision 8), in
// pg_dump's own archive format: pg_restore reads it, and never psql, which
// would run commands in it.
const DumpSuffix = ".dump"

// Dump writes a database to a file, as its owner role has it. The archive is
// not compressed, so that one that hardly changed takes hardly any room in the
// next backup. It names the owner role of what is in it, which a restore leaves
// out (pg_restore --no-owner).
func (s *Server) Dump(ctx context.Context, r dump.Request) error {
	if _, err := checkName(r.Database); err != nil {
		return err
	}
	fam, err := familyOf(s.OS)
	if err != nil {
		return err
	}
	return r.Run(ctx, DumpSuffix, []string{"PGPASSWORD=" + r.Password, "PGCONNECT_TIMEOUT=30"},
		filepath.Join(filepath.Dir(layouts[fam].binary), "pg_dump"),
		"--host="+SocketDir, "--port="+strconv.Itoa(Port), "--username="+r.User, "--no-password", "--role="+r.Database,
		"--format=custom", "--compress=0", "--no-privileges", "--lock-wait-timeout=60s", "--dbname="+r.Database)
}

// DropTemporaryUser ends a temporary role's sessions and drops it before it
// expires.
func (s *Server) DropTemporaryUser(ctx context.Context, name string) error {
	if _, ok := database.TemporaryExpiry(name); !ok {
		return fmt.Errorf("%q is not a temporary user", name)
	}
	if err := s.endSessions(ctx, name); err != nil {
		return err
	}
	return s.dropRole(ctx, name)
}
