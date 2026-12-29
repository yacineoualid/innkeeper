// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// ident quotes an identifier. Names are checked before they get here; the
// quoting keeps any other value an identifier all the same.
func ident(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

// literal quotes a string.
func literal(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\x00", `\0`, "\n", `\n`, "\r", `\r`, "\x1a", `\Z`)
	return "'" + r.Replace(s) + "'"
}

// pattern is a database name as GRANT and REVOKE read it, where _ and % are
// wildcards: escaped, so that a grant on alice_a_b does not also cover
// alicexa_b, another account's database (ADR-0023's lab).
func pattern(name string) string {
	return strings.NewReplacer(`\`, `\\`, `_`, `\_`, `%`, `\%`).Replace(name)
}

func account(user, host string) string { return literal(user) + "@" + literal(host) }

// The privilege columns of mysql.db that each preset sets. All is every
// privilege column but Grant_priv, whatever the version's columns.
var presetColumns = map[string][]string{
	database.PresetReadWrite: {
		"Select_priv", "Insert_priv", "Update_priv", "Delete_priv", "Create_tmp_table_priv",
		"Lock_tables_priv", "Execute_priv", "Show_view_priv",
	},
	database.PresetReadOnly: {"Select_priv", "Show_view_priv"},
}

// privilege is the GRANT name of a privilege column of mysql.db, such as
// SELECT for Select_priv.
func privilege(column string) string {
	switch column {
	case "Create_tmp_table_priv":
		return "CREATE TEMPORARY TABLES"
	case "Grant_priv":
		return "GRANT OPTION"
	}
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSuffix(column, "_priv"), "_", " "))
}

func checkName(name string) error {
	if !strings.Contains(name, "_") {
		return fmt.Errorf("%q is not a project's database name", name)
	}
	account, _, _ := strings.Cut(name, "_")
	return database.CheckFullName(account, name)
}

// ApplyDatabase makes a database if it is missing, and its owner.
func (s *Server) ApplyDatabase(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if _, err := s.sql(ctx, "CREATE DATABASE IF NOT EXISTS "+ident(name)+" CHARACTER SET utf8mb4;\n"); err != nil {
		return err
	}
	unlock, err := s.owners.lock(ctx, name)
	if err != nil {
		return err
	}
	defer unlock()
	return s.ensureOwner(ctx, name)
}

// DropDatabase takes every user's grants on a database, then drops it with
// its data and its owner. A grant left behind would cover a new database of
// the name.
func (s *Server) DropDatabase(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	unlock, err := s.owners.lock(ctx, name)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.revokeAll(ctx, name); err != nil {
		return err
	}
	_, err = s.sql(ctx, "DROP DATABASE IF EXISTS "+ident(name)+";\nDROP USER IF EXISTS "+ownerOf(name)+";\n")
	return err
}

// revokeAll takes every user's grants on a database.
func (s *Server) revokeAll(ctx context.Context, name string) error {
	s.rights.Lock()
	defer s.rights.Unlock()
	rows, err := s.query(ctx, "SELECT User, Host, Grant_priv FROM mysql.db WHERE Db = "+literal(pattern(name))+";\n")
	if err != nil || len(rows) == 0 {
		return err
	}
	var script strings.Builder
	for _, r := range rows {
		on := " ON " + ident(pattern(name)) + ".* FROM " + account(r["User"], r["Host"]) + ";\n"
		script.WriteString("REVOKE ALL PRIVILEGES" + on)
		if r["Grant_priv"] == "Y" {
			script.WriteString("REVOKE GRANT OPTION" + on)
		}
	}
	_, err = s.sql(ctx, script.String())
	return err
}

// ApplyUser makes a user, for the socket and loopback, with its verifier,
// connection limit and exactly the grants listed. It changes only what
// differs, so a site never loses a privilege it keeps, even for a moment.
func (s *Server) ApplyUser(ctx context.Context, u database.User) error {
	if err := checkName(u.Name); err != nil {
		return err
	}
	if err := database.CheckVerifier(database.MariaDB, u.Verifier); err != nil {
		return err
	}
	owner, _, _ := strings.Cut(u.Name, "_")
	for db, preset := range u.Grants {
		// A user's grants are on its own account's databases only.
		if err := database.CheckFullName(owner, db); err != nil {
			return err
		}
		if err := database.CheckPreset(preset); err != nil {
			return err
		}
	}
	s.rights.Lock()
	defer s.rights.Unlock()
	current, err := s.query(ctx, "SELECT Host, JSON_VALUE(Priv, '$.plugin') AS plugin, "+
		"JSON_VALUE(Priv, '$.authentication_string') AS auth, "+
		"JSON_VALUE(Priv, '$.max_user_connections') AS conns FROM mysql.global_priv WHERE User = "+literal(u.Name)+";\n")
	if err != nil {
		return err
	}
	var script strings.Builder
	identified := " IDENTIFIED VIA mysql_native_password USING " + literal(u.Verifier) +
		" WITH MAX_USER_CONNECTIONS " + strconv.FormatUint(uint64(u.ConnectionLimit), 10) + ";\n"
	for _, h := range hosts {
		i := slices.IndexFunc(current, func(r map[string]string) bool { return r["Host"] == h })
		switch {
		case i < 0:
			script.WriteString("CREATE USER " + account(u.Name, h) + identified)
		case current[i]["plugin"] != "mysql_native_password" || current[i]["auth"] != u.Verifier ||
			current[i]["conns"] != strconv.FormatUint(uint64(u.ConnectionLimit), 10):
			script.WriteString("ALTER USER " + account(u.Name, h) + identified)
		}
	}
	// The user exists only for the socket and loopback.
	for _, r := range current {
		if !slices.Contains(hosts, r["Host"]) {
			script.WriteString("DROP USER " + account(u.Name, r["Host"]) + ";\n")
		}
	}
	grants, err := s.query(ctx, "SELECT * FROM mysql.db WHERE User = "+literal(u.Name)+";\n")
	if err != nil {
		return err
	}
	for _, h := range hosts {
		grantChanges(&script, u, h, grants)
	}
	if script.Len() == 0 {
		return nil
	}
	_, err = s.sql(ctx, script.String())
	return err
}

// grantChanges writes the GRANT and REVOKE statements that make a user's
// grants for one host what u lists. rows are the user's rows of mysql.db,
// with all their columns.
func grantChanges(script *strings.Builder, u database.User, host string, rows []map[string]string) {
	who := account(u.Name, host)
	have := map[string]map[string]string{}
	for _, r := range rows {
		if r["Host"] == host {
			have[r["Db"]] = r
		}
	}
	// Grants on databases that are no longer listed, sorted for a stable
	// script.
	for _, db := range slices.Sorted(maps.Keys(have)) {
		r := have[db]
		if _, ok := u.Grants[unpattern(db)]; ok && db == pattern(unpattern(db)) {
			continue
		}
		on := " ON " + ident(db) + ".* FROM " + who + ";\n"
		script.WriteString("REVOKE ALL PRIVILEGES" + on)
		if r["Grant_priv"] == "Y" {
			script.WriteString("REVOKE GRANT OPTION" + on)
		}
	}
	for _, db := range slices.Sorted(maps.Keys(u.Grants)) {
		preset, p := u.Grants[db], pattern(db)
		on := " ON " + ident(p) + ".*"
		r, ok := have[p]
		if !ok {
			if preset == database.PresetAll {
				script.WriteString("GRANT ALL PRIVILEGES" + on + " TO " + who + ";\n")
				continue
			}
			script.WriteString("GRANT " + privileges(presetColumns[preset]) + on + " TO " + who + ";\n")
			continue
		}
		want := presetColumns[preset]
		if preset == database.PresetAll {
			want = nil
			for col := range r {
				if strings.HasSuffix(col, "_priv") && col != "Grant_priv" {
					want = append(want, col)
				}
			}
		}
		var add, remove []string
		for col, v := range r {
			if !strings.HasSuffix(col, "_priv") {
				continue
			}
			wanted := slices.Contains(want, col)
			switch {
			case wanted && v != "Y":
				add = append(add, col)
			case !wanted && v == "Y":
				remove = append(remove, col)
			}
		}
		slices.Sort(add)
		slices.Sort(remove)
		if len(add) > 0 {
			script.WriteString("GRANT " + privileges(add) + on + " TO " + who + ";\n")
		}
		if len(remove) > 0 {
			script.WriteString("REVOKE " + privileges(remove) + on + " FROM " + who + ";\n")
		}
	}
}

func privileges(columns []string) string {
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = privilege(c)
	}
	return strings.Join(names, ", ")
}

// unpattern turns a grant's database pattern back into a name: alice\_shop
// into alice_shop.
func unpattern(p string) string {
	return strings.NewReplacer(`\\`, `\`, `\_`, `_`, `\%`, `%`).Replace(p)
}

// DropUser drops a user, for every host it has. Its grants go with it.
func (s *Server) DropUser(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	s.rights.Lock()
	defer s.rights.Unlock()
	rows, err := s.query(ctx, "SELECT Host FROM mysql.global_priv WHERE User = "+literal(name)+";\n")
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	var script strings.Builder
	for _, r := range rows {
		script.WriteString("DROP USER IF EXISTS " + account(name, r["Host"]) + ";\n")
	}
	_, err = s.sql(ctx, script.String())
	return err
}

// Sizes returns the size of each database, in bytes: its tables' data and
// indexes, as InnoDB estimates them. A database with no table has 0.
func (s *Server) Sizes(ctx context.Context, names []string) (map[string]uint64, error) {
	out := make(map[string]uint64, len(names))
	if len(names) == 0 {
		return out, nil
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		if err := checkName(n); err != nil {
			return nil, err
		}
		quoted[i] = literal(n)
		out[n] = 0
	}
	rows, err := s.query(ctx, "SELECT table_schema AS db, COALESCE(SUM(data_length + index_length), 0) AS size "+
		"FROM information_schema.tables WHERE table_schema IN ("+strings.Join(quoted, ", ")+") GROUP BY table_schema;\n")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		n, err := strconv.ParseUint(r["size"], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("the size of %s: %w", r["db"], err)
		}
		out[r["db"]] = n
	}
	return out, nil
}

// Written returns those databases that have a table that was written to since then, sorted. The
// server forgets that when it starts again.
func (s *Server) Written(ctx context.Context, names []string, since time.Time) ([]string, error) {
	quoted := make([]string, len(names))
	for i, n := range names {
		if err := checkName(n); err != nil {
			return nil, err
		}
		quoted[i] = literal(n)
	}
	if len(quoted) == 0 {
		return nil, nil
	}
	rows, err := s.query(ctx, "SELECT DISTINCT table_schema AS db FROM information_schema.tables WHERE table_schema IN ("+strings.Join(quoted, ", ")+
		") AND update_time > FROM_UNIXTIME("+strconv.FormatInt(since.Unix(), 10)+") ORDER BY table_schema;\n")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r["db"])
	}
	return out, nil
}

// query runs one statement and returns its rows by column name. The client
// prints nothing for one that returns no rows, and writes a tab or a line's
// end in a value as \t or \n.
func (s *Server) query(ctx context.Context, q string) ([]map[string]string, error) {
	out, err := s.sql(ctx, q)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) < 2 {
		return nil, nil
	}
	cols := strings.Split(lines[0], "\t")
	rows := make([]map[string]string, 0, len(lines)-1)
	for _, l := range lines[1:] {
		vals := strings.Split(l, "\t")
		if len(vals) != len(cols) {
			return nil, fmt.Errorf("MariaDB printed a row of %d values for %d columns", len(vals), len(cols))
		}
		r := make(map[string]string, len(cols))
		for i, c := range cols {
			r[c] = printed.Replace(vals[i])
		}
		rows = append(rows, r)
	}
	return rows, nil
}

// printed turns what the client prints for a value back into the value.
var printed = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\t`, "\t", `\0`, "\x00")

// CreateTemporaryUser makes a user that a database tool signs in as (ADR-0023,
// decision 7): all privileges on the given databases, over the socket only,
// until it expires. It returns the user's name and password, which only the
// tool's ticket holds.
func (s *Server) CreateTemporaryUser(ctx context.Context, databases []string, expires time.Time) (name, password string, err error) {
	if len(databases) == 0 {
		return "", "", errors.New("a temporary user needs a database")
	}
	for _, db := range databases {
		if err := checkName(db); err != nil {
			return "", "", err
		}
	}
	name, password = database.TemporaryName(expires), database.GeneratePassword()
	who := account(name, "localhost")
	var script strings.Builder
	script.WriteString("CREATE USER " + who + " IDENTIFIED BY " + literal(password) +
		" WITH MAX_USER_CONNECTIONS " + strconv.Itoa(database.TemporaryConnectionLimit) + ";\n")
	for _, db := range databases {
		script.WriteString("GRANT ALL PRIVILEGES ON " + ident(pattern(db)) + ".* TO " + who + ";\n")
	}
	if _, err := s.sql(ctx, script.String()); err != nil {
		return "", "", err
	}
	return name, password, nil
}

// DropExpiredTemporaryUsers drops the temporary users that expired by now.
// Their open sessions lose their privileges at once (ADR-0023's lab). What they
// made in the databases becomes those databases' owners'. The first call does
// that in every database, for what earlier agents left behind. The error may
// be about that alone.
func (s *Server) DropExpiredTemporaryUsers(ctx context.Context, now time.Time) (int, error) {
	rows, err := s.query(ctx, "SELECT User, Host FROM mysql.global_priv WHERE User LIKE 'ik\\\\_tmp\\\\_%';\n")
	if err != nil {
		return 0, err
	}
	var script strings.Builder
	var users []string
	for _, r := range rows {
		if exp, ok := database.TemporaryExpiry(r["User"]); ok && !now.Before(exp) {
			script.WriteString("DROP USER IF EXISTS " + account(r["User"], r["Host"]) + ";\n")
			users = append(users, literal(r["User"]))
		}
	}
	var dbs []string
	if len(users) > 0 {
		grants, err := s.query(ctx, "SELECT DISTINCT Db FROM mysql.db WHERE User IN ("+strings.Join(users, ", ")+");\n")
		if err != nil {
			return 0, err
		}
		for _, g := range grants {
			dbs = append(dbs, unpattern(g["Db"]))
		}
		// Once before they go, so that a site's view does not stop for a
		// moment, and once after, for what they made meanwhile.
		_ = s.adopt(ctx, dbs)
		s.rights.Lock()
		_, err = s.sql(ctx, script.String())
		s.rights.Unlock()
		if err != nil {
			return 0, err
		}
	}
	if !s.adopted {
		dbs = nil // all
	} else if len(dbs) == 0 {
		return 0, nil
	}
	// Looking through every database takes time: what cannot be taken over
	// now is tried again only when the agent starts.
	s.adopted = true
	if err := s.adopt(ctx, dbs); err != nil {
		return len(users), fmt.Errorf("keep what temporary users made: %w", err)
	}
	return len(users), nil
}
