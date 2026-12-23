// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// A view, routine, trigger or event names the user who made it, its definer,
// and runs with that user's privileges. Made in phpMyAdmin, it names a
// temporary user, and stops working once that one is dropped. So each database
// has an owner that stays (ADR-0028, decision 8): a user with all privileges
// on that database alone, whom nobody can sign in as. What temporary users
// made becomes its own.

// ownerOf is a database's owner. It signs in over the socket only, and that
// only while the agent works as it.
func ownerOf(db string) string { return account(database.OwnerName(db), ownerHost) }

const ownerHost = "localhost"

// lockedOwner is how an owner is kept: locked, and with a plugin that would
// ask for a Linux user of its name, which cannot exist.
const lockedOwner = " IDENTIFIED VIA unix_socket ACCOUNT LOCK;\n"

// ensureOwner makes a database's owner, locks it if it is not, and gives it
// the database. The caller holds owners.
func (s *Server) ensureOwner(ctx context.Context, db string) error {
	name := database.OwnerName(db)
	rows, err := s.query(ctx, "SELECT Host, JSON_VALUE(Priv, '$.plugin') AS plugin, "+
		"COALESCE(JSON_VALUE(Priv, '$.account_locked'), 0) AS locked FROM mysql.global_priv WHERE User = "+literal(name)+";\n")
	if err != nil {
		return err
	}
	var script strings.Builder
	i := slices.IndexFunc(rows, func(r map[string]string) bool { return r["Host"] == ownerHost })
	switch {
	case i < 0:
		script.WriteString("CREATE USER " + ownerOf(db) + lockedOwner)
	case rows[i]["locked"] != "1" && rows[i]["locked"] != "true" || rows[i]["plugin"] != "unix_socket":
		script.WriteString("ALTER USER " + ownerOf(db) + lockedOwner)
	}
	grants, err := s.query(ctx, "SELECT * FROM mysql.db WHERE User = "+literal(name)+";\n")
	if err != nil {
		return err
	}
	grantChanges(&script, database.User{Name: name, Grants: map[string]string{db: database.PresetAll}}, ownerHost, grants)
	if script.Len() == 0 {
		return nil
	}
	_, err = s.sql(ctx, script.String())
	return err
}

// asOwner runs a script as a database's owner, with a password that works for
// that time only. What the script holds may come from the project: it can do
// no more than the project itself.
func (s *Server) asOwner(ctx context.Context, db, script string) error {
	password := database.GeneratePassword()
	if _, err := s.sql(ctx, "ALTER USER "+ownerOf(db)+" IDENTIFIED BY "+literal(password)+" ACCOUNT UNLOCK;\n"); err != nil {
		return err
	}
	run := s.UserSQL
	if run == nil {
		run = clientUserSQL
	}
	err := run(ctx, database.OwnerName(db), password, db, script)
	// Also when ctx has ended.
	_, lockErr := s.sql(context.WithoutCancel(ctx), "ALTER USER "+ownerOf(db)+lockedOwner)
	return errors.Join(err, lockErr)
}

// clientUserSQL runs a script with the mariadb client as a user. The script's
// text may come from a project: the client takes no command in it but
// DELIMITER, and runs no program.
func clientUserSQL(ctx context.Context, user, password, db, script string) error {
	//nolint:gosec // no shell, and the names were checked
	cmd := exec.CommandContext(ctx, "mariadb", "--no-defaults", "--batch", "--protocol=socket", "--default-character-set=utf8mb4",
		"--sandbox", "--binary-mode", "--comments", "--user="+user, "--database="+db)
	cmd.Env = append(os.Environ(), "MYSQL_PWD="+password)
	cmd.Stdin = strings.NewReader(script)
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return errors.New(cmp.Or(strings.TrimSpace(errOut.String()), err.Error()))
	}
	return nil
}

// definition is a view, routine, trigger or event in a database.
type definition struct{ db, kind, name string }

func (d definition) String() string { return strings.ToLower(d.kind) + " " + d.db + "." + d.name }

// madeByTemporary is a condition on the definer.
const madeByTemporary = `DEFINER LIKE 'ik\\_tmp\\_%'`

// temporaryDefinitions lists what temporary users made: in some databases, or
// with none given, in all. Triggers of one table that run at the same moment
// run in the order in which they were made, so if one of them is listed, all
// are, in that order.
func (s *Server) temporaryDefinitions(ctx context.Context, dbs []string) ([]definition, error) {
	in := func(column string) string {
		if len(dbs) == 0 {
			return ""
		}
		quoted := make([]string, len(dbs))
		for i, db := range dbs {
			quoted[i] = literal(db)
		}
		return " AND " + column + " IN (" + strings.Join(quoted, ", ") + ")"
	}
	rows, err := s.query(ctx, `SELECT 'VIEW' AS kind, HEX(TABLE_SCHEMA) AS db, HEX(TABLE_NAME) AS name, 0 AS ord
FROM information_schema.VIEWS WHERE `+madeByTemporary+in("TABLE_SCHEMA")+`
UNION ALL SELECT ROUTINE_TYPE, HEX(ROUTINE_SCHEMA), HEX(ROUTINE_NAME), 0
FROM information_schema.ROUTINES WHERE ROUTINE_TYPE IN ('FUNCTION', 'PROCEDURE') AND `+madeByTemporary+in("ROUTINE_SCHEMA")+`
UNION ALL SELECT 'EVENT', HEX(EVENT_SCHEMA), HEX(EVENT_NAME), 0
FROM information_schema.EVENTS WHERE `+madeByTemporary+in("EVENT_SCHEMA")+`
UNION ALL SELECT 'TRIGGER', HEX(t.TRIGGER_SCHEMA), HEX(t.TRIGGER_NAME), t.ACTION_ORDER
FROM information_schema.TRIGGERS t WHERE EXISTS (SELECT 1 FROM information_schema.TRIGGERS o
WHERE o.`+madeByTemporary+` AND o.TRIGGER_SCHEMA = t.TRIGGER_SCHEMA AND o.EVENT_OBJECT_TABLE = t.EVENT_OBJECT_TABLE
AND o.EVENT_MANIPULATION = t.EVENT_MANIPULATION AND o.ACTION_TIMING = t.ACTION_TIMING)`+in("t.TRIGGER_SCHEMA")+";\n")
	if err != nil {
		return nil, err
	}
	type ordered struct {
		definition
		at int
	}
	list := make([]ordered, 0, len(rows))
	for _, r := range rows {
		db, err1 := hex.DecodeString(r["db"])
		name, err2 := hex.DecodeString(r["name"])
		at, err3 := strconv.Atoi(r["ord"])
		if err := errors.Join(err1, err2, err3); err != nil {
			return nil, fmt.Errorf("read what temporary users made: %w", err)
		}
		if checkName(string(db)) == nil {
			list = append(list, ordered{definition{string(db), r["kind"], string(name)}, at})
		}
	}
	slices.SortStableFunc(list, func(a, b ordered) int { return cmp.Compare(a.at, b.at) })
	out := make([]definition, len(list))
	for i, d := range list {
		out[i] = d.definition
	}
	return out, nil
}

// adopt has the owners take over what temporary users made in some databases,
// or in all. One that cannot be is left as it is, and in the error.
func (s *Server) adopt(ctx context.Context, dbs []string) error {
	s.owners.Lock()
	defer s.owners.Unlock()
	list, err := s.temporaryDefinitions(ctx, dbs)
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range list {
		if err := s.adoptOne(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", d, err))
		}
	}
	return errors.Join(errs...)
}

// statementColumn is where SHOW CREATE has the statement.
var statementColumn = map[string]string{
	"VIEW": "Create View", "FUNCTION": "Create Function", "PROCEDURE": "Create Procedure",
	"TRIGGER": "SQL Original Statement", "EVENT": "Create Event",
}

func (s *Server) adoptOne(ctx context.Context, d definition) error {
	rows, err := s.query(ctx, "SHOW CREATE "+d.kind+" "+ident(d.db)+"."+ident(d.name)+";\n")
	if err != nil {
		return err
	}
	if len(rows) != 1 {
		return errors.New("MariaDB does not show it")
	}
	create, err := withoutDefiner(rows[0][statementColumn[d.kind]])
	if err != nil {
		return err
	}
	if err := s.ensureOwner(ctx, d.db); err != nil {
		return err
	}
	// Text that ended the statement early would run as the owner, who can do
	// no more than the project. The client takes 15 characters at most.
	end := "ik" + database.GeneratePassword()[:13]
	var script strings.Builder
	for _, v := range []string{"sql_mode", "collation_connection", "time_zone"} {
		if value, ok := rows[0][v]; ok {
			script.WriteString("SET SESSION " + v + " = " + literal(value) + ";\n")
		}
	}
	script.WriteString("DELIMITER " + end + "\n" + create + "\n" + end + "\n")
	return s.asOwner(ctx, d.db, script.String())
}

// createHead is how a statement of SHOW CREATE starts, up to and with its
// definer. What people wrote comes after it. Names are in double quotes in
// what was made with sql_mode's ANSI_QUOTES.
var createHead = regexp.MustCompile("^CREATE (?:OR REPLACE )?(ALGORITHM=[A-Z]+ )?DEFINER=" + quotedName + "@" + quotedName + " ")

const quotedName = "(?:`(?:[^`]|``)*`|\"(?:[^\"]|\"\")*\")"

// withoutDefiner turns a statement of SHOW CREATE into one that replaces what
// it shows, and makes whoever runs it the definer.
func withoutDefiner(create string) (string, error) {
	m := createHead.FindStringSubmatchIndex(create)
	if m == nil {
		return "", errors.New("MariaDB shows it in a form that this agent does not know")
	}
	algorithm := ""
	if m[2] >= 0 {
		algorithm = create[m[2]:m[3]]
	}
	return "CREATE OR REPLACE " + algorithm + create[m[1]:], nil
}
