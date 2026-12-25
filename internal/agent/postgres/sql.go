// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Session runs statements in one database, as postgres.
type Session interface {
	// Exec runs statements, separated by semicolons.
	Exec(ctx context.Context, sql string) error
	// Query runs one query and returns its rows as text.
	Query(ctx context.Context, sql string, args ...any) ([][]string, error)
	Close(ctx context.Context) error
}

type pgxSession struct{ c *pgx.Conn }

// connectPgx connects over the cluster's socket as postgres, which the
// innkeeper map lets root be.
func connectPgx(ctx context.Context, db string) (Session, error) {
	cfg, err := pgx.ParseConfig("")
	if err != nil {
		return nil, err
	}
	cfg.Host, cfg.Port, cfg.User, cfg.Database = SocketDir, Port, "postgres", db
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return pgxSession{c}, nil
}

func (p pgxSession) Exec(ctx context.Context, sql string) error {
	_, err := p.c.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol)
	return err
}

func (p pgxSession) Query(ctx context.Context, sql string, args ...any) ([][]string, error) {
	rows, err := p.c.Query(ctx, sql, append([]any{pgx.QueryExecModeSimpleProtocol}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][]string
	for rows.Next() {
		raw := rows.RawValues()
		r := make([]string, len(raw))
		for i, v := range raw {
			r[i] = string(v)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p pgxSession) Close(ctx context.Context) error { return p.c.Close(ctx) }

// open opens a session, and forgets that the cluster was ready if it
// cannot, so that the next Ensure checks the service again.
func (s *Server) open(ctx context.Context, db string) (Session, error) {
	connect := s.Connect
	if connect == nil {
		connect = connectPgx
	}
	sess, err := connect(ctx, db)
	if err != nil {
		s.ready.Store(false)
	}
	return sess, err
}

// exec runs statements in a database.
func (s *Server) exec(ctx context.Context, db, sql string) error {
	sess, err := s.open(ctx, db)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close(ctx) }()
	return sess.Exec(ctx, sql)
}

// ident quotes an identifier. Names are checked before they get here.
func ident(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// literal quotes a string (standard_conforming_strings is on).
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func checkName(name string) (account string, err error) {
	account, _, ok := strings.Cut(name, "_")
	if !ok {
		return "", fmt.Errorf("%q is not a project's name", name)
	}
	return account, database.CheckFullName(account, name)
}

// The table and sequence privileges of each preset that does not make the
// user a member of the database's owner.
var (
	tablePrivileges = map[string]string{
		database.PresetReadWrite: "SELECT, INSERT, UPDATE, DELETE",
		database.PresetReadOnly:  "SELECT",
	}
	sequencePrivileges = map[string]string{
		database.PresetReadWrite: "USAGE, SELECT, UPDATE",
		database.PresetReadOnly:  "SELECT",
	}
)

// ApplyDatabase makes a database owned by a role of its own that cannot
// log in, named like it, and that no one else may connect to.
func (s *Server) ApplyDatabase(ctx context.Context, name string) error {
	if _, err := checkName(name); err != nil {
		return err
	}
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close(ctx) }()
	role, err := sess.Query(ctx, "SELECT rolcanlogin::text FROM pg_roles WHERE rolname = $1", name)
	if err != nil {
		return err
	}
	switch {
	case len(role) == 0:
		err = sess.Exec(ctx, "CREATE ROLE "+ident(name)+" NOLOGIN")
	case role[0][0] != "false":
		err = sess.Exec(ctx, "ALTER ROLE "+ident(name)+" NOLOGIN")
	}
	if err != nil {
		return err
	}
	db, err := sess.Query(ctx, "SELECT pg_get_userbyid(datdba), "+
		"(datacl IS NULL OR EXISTS (SELECT 1 FROM aclexplode(datacl) a WHERE a.grantee = 0))::text "+
		"FROM pg_database WHERE datname = $1", name)
	if err != nil {
		return err
	}
	if len(db) == 0 {
		if err := sess.Exec(ctx, "CREATE DATABASE "+ident(name)+" OWNER "+ident(name)+" ENCODING 'UTF8'"); err != nil {
			return err
		}
		db = [][]string{{name, "true"}}
	}
	if db[0][0] != name {
		if err := sess.Exec(ctx, "ALTER DATABASE "+ident(name)+" OWNER TO "+ident(name)); err != nil {
			return err
		}
	}
	if db[0][1] == "true" {
		return sess.Exec(ctx, "REVOKE ALL ON DATABASE "+ident(name)+" FROM PUBLIC")
	}
	return nil
}

// DropDatabase drops a database with its data, ending its sessions, then
// its owner role.
func (s *Server) DropDatabase(ctx context.Context, name string) error {
	if _, err := checkName(name); err != nil {
		return err
	}
	if err := s.exec(ctx, "postgres", "DROP DATABASE IF EXISTS "+ident(name)+" WITH (FORCE)"); err != nil {
		return err
	}
	return s.dropRole(ctx, name)
}

// current is what a user has on the cluster: a database's preset is all
// when the user is a member of its owner and switched to it, read_write or
// read_only from the owner's default privileges, or none.
type current struct {
	members  map[string]bool // owner roles the user is a member of
	switched map[string]bool // databases where its sessions become the owner
	connect  map[string]bool // databases it may connect to
}

func (s *Server) currentOf(ctx context.Context, sess Session, user string) (current, error) {
	c := current{members: map[string]bool{}, switched: map[string]bool{}, connect: map[string]bool{}}
	rows, err := sess.Query(ctx, "SELECT r.rolname FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid "+
		"JOIN pg_roles u ON u.oid = m.member WHERE u.rolname = $1", user)
	if err != nil {
		return c, err
	}
	for _, r := range rows {
		c.members[r[0]] = true
	}
	rows, err = sess.Query(ctx, "SELECT d.datname FROM pg_db_role_setting rs JOIN pg_database d ON d.oid = rs.setdatabase "+
		"JOIN pg_roles u ON u.oid = rs.setrole WHERE u.rolname = $1 AND ('role=' || d.datname) = ANY (rs.setconfig)", user)
	if err != nil {
		return c, err
	}
	for _, r := range rows {
		c.switched[r[0]] = true
	}
	rows, err = sess.Query(ctx, "SELECT d.datname FROM pg_database d CROSS JOIN LATERAL aclexplode(d.datacl) a "+
		"JOIN pg_roles u ON u.oid = a.grantee WHERE u.rolname = $1 AND a.privilege_type = 'CONNECT'", user)
	if err != nil {
		return c, err
	}
	for _, r := range rows {
		c.connect[r[0]] = true
	}
	return c, nil
}

// tablePreset reads, in a database, which of the owner's default
// privileges the user has: read_write, read_only or "".
func tablePreset(ctx context.Context, sess Session, owner, user string) (string, error) {
	rows, err := sess.Query(ctx, "SELECT a.privilege_type FROM pg_default_acl da, aclexplode(da.defaclacl) a "+
		"WHERE da.defaclrole = (SELECT oid FROM pg_roles WHERE rolname = $1) AND da.defaclobjtype = 'r' "+
		"AND a.grantee = (SELECT oid FROM pg_roles WHERE rolname = $2)", owner, user)
	if err != nil {
		return "", err
	}
	var privs []string
	for _, r := range rows {
		privs = append(privs, r[0])
	}
	switch {
	case slices.Contains(privs, "INSERT"):
		return database.PresetReadWrite, nil
	case slices.Contains(privs, "SELECT"):
		return database.PresetReadOnly, nil
	}
	return "", nil
}

// ApplyUser makes a login role with its verifier and connection limit, and
// exactly the grants listed. It changes only what differs, and grants what
// a database needs before it takes anything away, so a site never loses a
// privilege it keeps.
func (s *Server) ApplyUser(ctx context.Context, u database.User) error {
	owner, err := checkName(u.Name)
	if err != nil {
		return err
	}
	if err := database.CheckVerifier(database.PostgreSQL, u.Verifier); err != nil {
		return err
	}
	for db, preset := range u.Grants {
		if err := database.CheckFullName(owner, db); err != nil {
			return err
		}
		if err := database.CheckPreset(preset); err != nil {
			return err
		}
	}
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close(ctx) }()
	// A database's owner role has the database's name.
	if rows, err := sess.Query(ctx, "SELECT 1 FROM pg_database WHERE datname = $1", u.Name); err != nil {
		return err
	} else if len(rows) > 0 {
		return fmt.Errorf("%s is a database's name; a user cannot have it", u.Name)
	}
	role, err := sess.Query(ctx, "SELECT rolcanlogin::text, rolconnlimit::text, COALESCE(rolpassword, ''), "+
		"(rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)::text FROM pg_authid WHERE rolname = $1", u.Name)
	if err != nil {
		return err
	}
	limit := strconv.FormatUint(uint64(u.ConnectionLimit), 10)
	attrs := " LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD " + literal(u.Verifier) + " CONNECTION LIMIT " + limit
	switch {
	case len(role) == 0:
		err = sess.Exec(ctx, "CREATE ROLE "+ident(u.Name)+attrs)
	case role[0][0] != "true" || role[0][1] != limit || role[0][2] != u.Verifier || role[0][3] != "false":
		err = sess.Exec(ctx, "ALTER ROLE "+ident(u.Name)+attrs)
	}
	if err != nil {
		return err
	}
	// What a question sorts or joins on the disk counts for nobody's disk space
	// (ADR-0035, decision 13). Only root's side can change this for a role.
	if rows, err := sess.Query(ctx, "SELECT 1 FROM pg_roles WHERE rolname = $1 AND 'temp_file_limit=1GB' = ANY (rolconfig)", u.Name); err != nil {
		return err
	} else if len(rows) == 0 {
		if err := sess.Exec(ctx, "ALTER ROLE "+ident(u.Name)+" SET temp_file_limit = '1GB'"); err != nil {
			return err
		}
	}
	cur, err := s.currentOf(ctx, sess, u.Name)
	if err != nil {
		return err
	}
	dbs := map[string]bool{}
	for db := range u.Grants {
		dbs[db] = true
	}
	for db := range cur.members {
		dbs[db] = true
	}
	for db := range cur.connect {
		dbs[db] = true
	}
	for _, db := range slices.Sorted(maps.Keys(dbs)) {
		if err := s.applyGrant(ctx, sess, u.Name, db, u.Grants[db], cur); err != nil {
			return fmt.Errorf("%s on %s: %w", u.Name, db, err)
		}
	}
	return nil
}

// applyGrant makes a user's access to one database what want says ("" for
// none).
func (s *Server) applyGrant(ctx context.Context, sess Session, user, db, want string, cur current) error {
	in, err := s.open(ctx, db)
	if err != nil {
		if want == "" && !cur.members[db] {
			// A database that is gone takes its grants with it.
			return nil
		}
		return err
	}
	defer func() { _ = in.Close(ctx) }()
	tables, err := tablePreset(ctx, in, db, user)
	if err != nil {
		return err
	}
	all := cur.members[db] && cur.switched[db]
	have := tables
	if all {
		have = database.PresetAll
	}
	if have == want && (want == "" || cur.connect[db]) && (want == database.PresetAll || !cur.members[db]) {
		return nil
	}
	u, d := ident(user), ident(db)
	// What the user needs, first.
	var grant []string
	if want != "" && !cur.connect[db] {
		grant = append(grant, "GRANT CONNECT ON DATABASE "+d+" TO "+u)
	}
	if want == database.PresetAll && !all {
		grant = append(grant, "GRANT "+d+" TO "+u, "ALTER ROLE "+u+" IN DATABASE "+d+" SET role = "+literal(db))
	}
	if len(grant) > 0 {
		if err := sess.Exec(ctx, strings.Join(grant, "; ")); err != nil {
			return err
		}
	}
	if p, ok := tablePrivileges[want]; ok && tables != want {
		sp := sequencePrivileges[want]
		if err := in.Exec(ctx, strings.Join([]string{
			"GRANT " + p + " ON ALL TABLES IN SCHEMA public TO " + u,
			"GRANT " + sp + " ON ALL SEQUENCES IN SCHEMA public TO " + u,
			"ALTER DEFAULT PRIVILEGES FOR ROLE " + d + " IN SCHEMA public GRANT " + p + " ON TABLES TO " + u,
			"ALTER DEFAULT PRIVILEGES FOR ROLE " + d + " IN SCHEMA public GRANT " + sp + " ON SEQUENCES TO " + u,
		}, "; ")); err != nil {
			return err
		}
	}
	// Then what it no longer has.
	var revokeIn []string
	switch {
	case tables == database.PresetReadWrite && want == database.PresetReadOnly:
		revokeIn = append(revokeIn,
			"REVOKE INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public FROM "+u,
			"REVOKE USAGE, UPDATE ON ALL SEQUENCES IN SCHEMA public FROM "+u,
			"ALTER DEFAULT PRIVILEGES FOR ROLE "+d+" IN SCHEMA public REVOKE INSERT, UPDATE, DELETE ON TABLES FROM "+u,
			"ALTER DEFAULT PRIVILEGES FOR ROLE "+d+" IN SCHEMA public REVOKE USAGE, UPDATE ON SEQUENCES FROM "+u)
	case tables != "" && (want == "" || want == database.PresetAll):
		revokeIn = append(revokeIn,
			"REVOKE ALL ON ALL TABLES IN SCHEMA public FROM "+u,
			"REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM "+u,
			"ALTER DEFAULT PRIVILEGES FOR ROLE "+d+" IN SCHEMA public REVOKE ALL ON TABLES FROM "+u,
			"ALTER DEFAULT PRIVILEGES FOR ROLE "+d+" IN SCHEMA public REVOKE ALL ON SEQUENCES FROM "+u)
	}
	if cur.members[db] && want != database.PresetAll {
		// What the user made as itself, after RESET ROLE, stays the
		// database's.
		revokeIn = append(revokeIn, "REASSIGN OWNED BY "+u+" TO "+d)
	}
	if len(revokeIn) > 0 {
		if err := in.Exec(ctx, strings.Join(revokeIn, "; ")); err != nil {
			return err
		}
	}
	var revoke []string
	if cur.members[db] && want != database.PresetAll {
		revoke = append(revoke, "REVOKE "+d+" FROM "+u)
	}
	if cur.switched[db] && want != database.PresetAll {
		revoke = append(revoke, "ALTER ROLE "+u+" IN DATABASE "+d+" RESET role")
	}
	if want == "" && cur.connect[db] {
		revoke = append(revoke, "REVOKE CONNECT ON DATABASE "+d+" FROM "+u)
	}
	if len(revoke) > 0 {
		return sess.Exec(ctx, strings.Join(revoke, "; "))
	}
	return nil
}

// DropUser drops a login role. What it made as itself stays with each
// database's owner; its privileges go.
func (s *Server) DropUser(ctx context.Context, name string) error {
	if _, err := checkName(name); err != nil {
		return err
	}
	return s.dropRole(ctx, name)
}

// dropRole drops a role after handing what it owns in each database to
// the database's owner and taking its privileges there.
func (s *Server) dropRole(ctx context.Context, name string) error {
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close(ctx) }()
	exists, err := sess.Query(ctx, "SELECT 1 FROM pg_roles WHERE rolname = $1", name)
	if err != nil || len(exists) == 0 {
		return err
	}
	dbs, err := sess.Query(ctx, "SELECT DISTINCT d.datname, pg_get_userbyid(d.datdba) FROM pg_shdepend sd "+
		"JOIN pg_database d ON d.oid = sd.dbid JOIN pg_roles r ON r.oid = sd.refobjid "+
		"WHERE sd.refclassid = 'pg_authid'::regclass AND r.rolname = $1 AND d.datname <> 'postgres'", name)
	if err != nil {
		return err
	}
	for _, r := range dbs {
		to := r[1]
		if to == name {
			to = "postgres"
		}
		if err := s.exec(ctx, r[0], "REASSIGN OWNED BY "+ident(name)+" TO "+ident(to)+"; DROP OWNED BY "+ident(name)); err != nil {
			return err
		}
	}
	// In postgres, DROP OWNED also takes the role's privileges on shared
	// objects, such as CONNECT on databases.
	return sess.Exec(ctx, "DROP OWNED BY "+ident(name)+"; DROP ROLE "+ident(name))
}

// Sizes returns each database's size, in bytes.
func (s *Server) Sizes(ctx context.Context, names []string) (map[string]uint64, error) {
	out := make(map[string]uint64, len(names))
	if len(names) == 0 {
		return out, nil
	}
	for _, n := range names {
		if _, err := checkName(n); err != nil {
			return nil, err
		}
		out[n] = 0
	}
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return nil, err
	}
	defer func() { _ = sess.Close(ctx) }()
	rows, err := sess.Query(ctx, "SELECT datname, pg_database_size(oid)::text FROM pg_database WHERE datname = ANY ($1)", names)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		n, err := strconv.ParseUint(r[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("the size of %s: %w", r[0], err)
		}
		out[r[0]] = n
	}
	return out, nil
}

// CreateTemporaryUser makes a role that a database tool signs in as
// (ADR-0023, decision 7): a member of each database's owner, switched to
// it, valid until it expires. It returns the role's name and password,
// which only the tool's ticket holds.
func (s *Server) CreateTemporaryUser(ctx context.Context, databases []string, expires time.Time) (name, password string, err error) {
	if len(databases) == 0 {
		return "", "", errors.New("a temporary user needs a database")
	}
	for _, db := range databases {
		if _, err := checkName(db); err != nil {
			return "", "", err
		}
	}
	name, password = database.TemporaryName(expires), database.GeneratePassword()
	n := ident(name)
	stmts := []string{"CREATE ROLE " + n + " LOGIN PASSWORD " + literal(password) +
		" VALID UNTIL " + literal(expires.UTC().Format(time.RFC3339)) +
		" CONNECTION LIMIT " + strconv.Itoa(database.TemporaryConnectionLimit)}
	for _, db := range databases {
		d := ident(db)
		stmts = append(stmts, "GRANT CONNECT ON DATABASE "+d+" TO "+n, "GRANT "+d+" TO "+n,
			"ALTER ROLE "+n+" IN DATABASE "+d+" SET role = "+literal(db))
	}
	if err := s.exec(ctx, "postgres", strings.Join(stmts, "; ")); err != nil {
		return "", "", err
	}
	return name, password, nil
}

// DropExpiredTemporaryUsers ends the sessions of the temporary roles that
// expired by now, then drops them. What they made stays the databases'.
func (s *Server) DropExpiredTemporaryUsers(ctx context.Context, now time.Time) (int, error) {
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return 0, err
	}
	rows, err := sess.Query(ctx, `SELECT rolname FROM pg_roles WHERE rolname LIKE 'ik\_tmp\_%'`)
	_ = sess.Close(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		exp, ok := database.TemporaryExpiry(r[0])
		if !ok || now.Before(exp) {
			continue
		}
		if err := s.endSessions(ctx, r[0]); err != nil {
			return n, err
		}
		if err := s.dropRole(ctx, r[0]); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func (s *Server) endSessions(ctx context.Context, role string) error {
	sess, err := s.open(ctx, "postgres")
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close(ctx) }()
	_, err = sess.Query(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1", role)
	return err
}
