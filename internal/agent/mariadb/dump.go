// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// The files of a database's dump (ADR-0028, decision 8). What runs with
// somebody's privileges is apart from the data: only the administrator may
// make it in somebody else's name, and nothing of a project's is loaded as
// the administrator.
const (
	// DataSuffix is the tables and what is in them, as SQL.
	DataSuffix = ".sql"
	// DefinitionsSuffix is a Definitions, as JSON.
	DefinitionsSuffix = ".definitions.json"
)

// Definitions are a database's views, routines, triggers and events.
type Definitions struct {
	Format   int    `json:"format"`
	Database string `json:"database"`
	// Charset and Collation are the database's defaults.
	Charset     string       `json:"charset"`
	Collation   string       `json:"collation"`
	Definitions []Definition `json:"definitions"`
}

const definitionsFormat = 1

// lost matches what mariadb-dump says when it could not begin, or lost its
// connection: errors from 2000 to 2999 are the client's.
var lost = regexp.MustCompile(`Got error: |Error 2\d{3}: |\(2\d{3}\)`)

// Dump writes a database to two files. Tables and definitions that cannot be
// read are in a *dump.PartialError, and the rest is written all the same.
func (s *Server) Dump(ctx context.Context, r dump.Request) error {
	if err := checkName(r.Database); err != nil {
		return err
	}
	list, err := s.definitions(ctx, []string{r.Database}, false)
	if err != nil {
		return err
	}
	// One transaction shows the tables as they are at one moment, without
	// stopping anybody.
	args := []string{
		"--no-defaults", "--protocol=socket", "--user=" + r.User, "--default-character-set=utf8mb4",
		"--max-allowed-packet=1G",
		"--force", // goes on past a table that is damaged
		"--single-transaction", "--quick", "--skip-triggers", "--hex-blob", "--no-tablespaces", "--skip-dump-date",
	}
	for _, d := range list {
		if d.kind == "VIEW" {
			args = append(args, "--ignore-table="+r.Database+"."+d.name)
		}
	}
	var unread []error
	err = r.Run(ctx, DataSuffix, []string{"MYSQL_PWD=" + r.Password}, "mariadb-dump", append(args, "--", r.Database)...)
	var said *dump.ProgramError
	if errors.As(err, &said) && !lost.MatchString(said.Said) {
		unread = append(unread, said)
	} else if err != nil {
		return err
	}
	out := Definitions{Format: definitionsFormat, Database: r.Database, Definitions: []Definition{}}
	rows, err := s.query(ctx, "SELECT DEFAULT_CHARACTER_SET_NAME AS cs, DEFAULT_COLLATION_NAME AS co FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = "+literal(r.Database)+";\n")
	if err != nil {
		return err
	}
	if len(rows) == 1 {
		out.Charset, out.Collation = rows[0]["cs"], rows[0]["co"]
	}
	for _, d := range list {
		def, err := s.read(ctx, d)
		if err != nil {
			unread = append(unread, fmt.Errorf("%s: %s", d, firstLine(err)))
			continue
		}
		out.Definitions = append(out.Definitions, def)
	}
	err = r.Write(DefinitionsSuffix, func(w io.Writer) error {
		e := json.NewEncoder(w)
		e.SetIndent("", " ")
		return e.Encode(out)
	})
	if err == nil && len(unread) > 0 {
		return &dump.PartialError{Missing: errors.Join(unread...).Error()}
	}
	return err
}

// firstLine leaves out the statement that the client repeats after an error.
func firstLine(err error) string {
	for l := range strings.Lines(err.Error()) {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "ERROR ") {
			return l
		}
	}
	return strings.TrimSpace(err.Error())
}

// DropTemporaryUser drops a temporary user before it expires.
func (s *Server) DropTemporaryUser(ctx context.Context, name string) error {
	if _, ok := database.TemporaryExpiry(name); !ok {
		return fmt.Errorf("%q is not a temporary user", name)
	}
	_, err := s.sql(ctx, "DROP USER IF EXISTS "+account(name, "localhost")+";\n")
	return err
}
