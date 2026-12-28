// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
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
// the database. The caller holds its lock in owners.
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

// asOwner runs a script as a database's owner. The caller holds the database's
// lock in owners.
func (s *Server) asOwner(ctx context.Context, db, script string) error {
	return s.asOwnerFrom(ctx, db, strings.NewReader(script), nil)
}

// asOwnerFrom runs a script as a database's owner, with a password that works
// for that time only. What the script holds may come from the project: it can
// do no more than the project itself. The client runs as a Linux user, if one
// is given.
func (s *Server) asOwnerFrom(ctx context.Context, db string, script io.Reader, as *syscall.Credential) error {
	return s.asOwnerWith(ctx, UserScript{Database: db, Script: script, As: as})
}

// asOwnerWith is asOwnerFrom for a script that has no user and password yet.
func (s *Server) asOwnerWith(ctx context.Context, u UserScript) error {
	db := u.Database
	password := database.GeneratePassword()
	if _, err := s.sql(ctx, "ALTER USER "+ownerOf(db)+" IDENTIFIED BY "+literal(password)+" ACCOUNT UNLOCK;\n"); err != nil {
		return err
	}
	run := s.UserSQL
	if run == nil {
		run = clientUserSQL
	}
	u.User, u.Password = database.OwnerName(db), password
	err := run(ctx, u)
	// Also when ctx has ended.
	_, lockErr := s.sql(context.WithoutCancel(ctx), "ALTER USER "+ownerOf(db)+lockedOwner)
	return errors.Join(err, lockErr)
}

// UserScript is a script that runs in a database as one of its users.
type UserScript struct {
	User, Password, Database string
	Script                   io.Reader
	// As is the Linux user that the client runs as; nil for the agent's own.
	As *syscall.Credential
	// Failed goes on after statements that fail, and is told of each: what the
	// client says of it, in one line. Without it, the first one ends the script.
	Failed func(said string)
}

// clientUserSQL runs a script with the mariadb client as a user. The script's
// text may come from a project: the client takes no command in it but
// DELIMITER, runs no program, and reads no file of the server for LOAD DATA
// LOCAL.
func clientUserSQL(ctx context.Context, u UserScript) error {
	//nolint:gosec // no shell, and the names were checked
	cmd := exec.CommandContext(ctx, "mariadb", "--no-defaults", "--batch", "--protocol=socket", "--default-character-set=utf8mb4",
		"--sandbox", "--local-infile=0", "--binary-mode", "--comments", "--max-allowed-packet=1G", "--user="+u.User, "--database="+u.Database)
	cmd.Dir = "/"
	cmd.Env = append(os.Environ(), "MYSQL_PWD="+u.Password)
	if u.As != nil {
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8", "MYSQL_PWD=" + u.Password}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: u.As}
	}
	cmd.Stdin = u.Script
	if u.Failed != nil {
		cmd.Args = append(cmd.Args, "--force")
		last := ""
		// It also prints each statement that failed.
		cmd.Stderr = &dump.Lines{Tell: func(l string) {
			if strings.HasPrefix(l, "ERROR ") {
				last = l
				u.Failed(l)
			}
		}}
		cmd.WaitDelay = 10 * time.Second
		if err := cmd.Run(); err != nil {
			return errors.New(cmp.Or(last, err.Error()))
		}
		return nil
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return errors.New(cmp.Or(strings.TrimSpace(errOut.String()), err.Error()))
	}
	return nil
}

// definition is a view, routine, trigger or event in a database. In lists, the
// triggers of one table that run at the same moment are in the order in which
// they run, which is that in which they were made.
type definition struct{ db, kind, name string }

func (d definition) String() string { return strings.ToLower(d.kind) + " " + d.db + "." + d.name }

// madeByTemporary is a condition on the definer.
const madeByTemporary = `DEFINER LIKE 'ik\\_tmp\\_%'`

// temporaryDefinitions lists what temporary users made: in some databases, or
// with none given, in all. If one of the triggers that run at the same moment
// is listed, all are, so that they can be made again in their order.
func (s *Server) temporaryDefinitions(ctx context.Context, dbs []string) ([]definition, error) {
	return s.definitions(ctx, dbs, true)
}

func (s *Server) definitions(ctx context.Context, dbs []string, temporary bool) ([]definition, error) {
	made := madeByTemporary
	if !temporary {
		made = "DEFINER IS NOT NULL" // all
	}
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
FROM information_schema.VIEWS WHERE `+made+in("TABLE_SCHEMA")+`
UNION ALL SELECT ROUTINE_TYPE, HEX(ROUTINE_SCHEMA), HEX(ROUTINE_NAME), 0
FROM information_schema.ROUTINES WHERE ROUTINE_TYPE IN ('FUNCTION', 'PROCEDURE') AND `+made+in("ROUTINE_SCHEMA")+`
UNION ALL SELECT 'EVENT', HEX(EVENT_SCHEMA), HEX(EVENT_NAME), 0
FROM information_schema.EVENTS WHERE `+made+in("EVENT_SCHEMA")+`
UNION ALL SELECT 'TRIGGER', HEX(t.TRIGGER_SCHEMA), HEX(t.TRIGGER_NAME), t.ACTION_ORDER
FROM information_schema.TRIGGERS t WHERE EXISTS (SELECT 1 FROM information_schema.TRIGGERS o
WHERE o.`+made+` AND o.TRIGGER_SCHEMA = t.TRIGGER_SCHEMA AND o.EVENT_OBJECT_TABLE = t.EVENT_OBJECT_TABLE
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
			return nil, fmt.Errorf("read the name of a view, routine, trigger or event: %w", err)
		}
		if checkName(string(db)) == nil {
			list = append(list, ordered{definition{string(db), r["kind"], string(name)}, at})
		}
	}
	slices.SortFunc(list, func(a, b ordered) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.db, b.db), cmp.Compare(a.kind, b.kind), cmp.Compare(a.name, b.name))
	})
	out := make([]definition, len(list))
	for i, d := range list {
		out[i] = d.definition
	}
	return out, nil
}

// adopt has the owners take over what temporary users made in some databases,
// or in all. One that cannot be is left as it is, and in the error.
func (s *Server) adopt(ctx context.Context, dbs []string) error {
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

// Definition is a view, routine, trigger or event, as a dump has it.
type Definition struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Statement makes it, or takes the place of one with its name. Whoever
	// runs it becomes its definer.
	Statement string `json:"statement"`
	// Settings are the session's variables with which it was made.
	Settings map[string]string `json:"settings,omitempty"`
}

// definitionSettings are the variables that decide what a statement means.
var definitionSettings = []string{"sql_mode", "collation_connection", "time_zone"}

// read has MariaDB show a definition. The database must be the current one:
// MariaDB writes its name into views otherwise, and they could not be put into
// another.
func (s *Server) read(ctx context.Context, d definition) (Definition, error) {
	out := Definition{Kind: d.kind, Name: d.name, Settings: map[string]string{}}
	rows, err := s.query(ctx, "USE "+ident(d.db)+"; SHOW CREATE "+d.kind+" "+ident(d.db)+"."+ident(d.name)+";\n")
	if err != nil {
		return out, err
	}
	if len(rows) != 1 {
		return out, errors.New("MariaDB does not show it")
	}
	for _, v := range definitionSettings {
		if value, ok := rows[0][v]; ok {
			out.Settings[v] = value
		}
	}
	out.Statement, err = withoutDefiner(rows[0][statementColumn[d.kind]])
	return out, err
}

func (s *Server) adoptOne(ctx context.Context, d definition) error {
	unlock, err := s.owners.lock(ctx, d.db)
	if err != nil {
		return err
	}
	defer unlock()
	def, err := s.read(ctx, d)
	if err != nil {
		return err
	}
	if err := s.ensureOwner(ctx, d.db); err != nil {
		return err
	}
	return s.asOwner(ctx, d.db, def.script())
}

// script makes the definition. Text that ended the statement early would run
// as whoever runs it, who is a database's owner and can do no more than the
// project.
func (def Definition) script() string {
	end := "ik" + database.GeneratePassword()[:13] // the client takes 15 characters at most
	var script strings.Builder
	for _, v := range definitionSettings {
		if value, ok := def.Settings[v]; ok {
			script.WriteString("SET SESSION " + v + " = " + literal(value) + ";\n")
		}
	}
	script.WriteString("DELIMITER " + end + "\n" + def.Statement + "\n" + end + "\n")
	return script.String()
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

// locks are locks by name.
type locks struct {
	mu   sync.Mutex
	held map[string]chan struct{}
}

// lock waits for a name's lock, and returns what lets go of it.
func (l *locks) lock(ctx context.Context, name string) (unlock func(), err error) {
	for {
		l.mu.Lock()
		held, busy := l.held[name]
		if !busy {
			if l.held == nil {
				l.held = map[string]chan struct{}{}
			}
			mine := make(chan struct{})
			l.held[name] = mine
			l.mu.Unlock()
			return func() {
				l.mu.Lock()
				delete(l.held, name)
				l.mu.Unlock()
				close(mine)
			}, nil
		}
		l.mu.Unlock()
		select {
		case <-held:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
