// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Reset empties a database. Nobody but its owner has any rights on it
// afterwards, and sessions that used it are over: until ApplyUser gives its
// users theirs back, no program sees it half loaded.
func (s *Server) Reset(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	users, err := s.query(ctx, "SELECT DISTINCT User FROM mysql.db WHERE Db = "+literal(pattern(name))+" AND User <> "+literal(database.OwnerName(name))+";\n")
	if err != nil {
		return err
	}
	if err := s.DropDatabase(ctx, name); err != nil {
		return err
	}
	// A session keeps its rights on the database it is in, also on a new one
	// of that name.
	for _, u := range users {
		if _, err := s.sql(ctx, "KILL USER "+literal(u["User"])+";\n"); err != nil {
			return fmt.Errorf("end the sessions of %s: %w", u["User"], err)
		}
	}
	return s.ApplyDatabase(ctx, name)
}

// EndSessions ends the sessions that use a database. They would keep their
// rights on it when their users lose theirs.
func (s *Server) EndSessions(ctx context.Context, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	rows, err := s.query(ctx, "SELECT ID FROM information_schema.PROCESSLIST WHERE DB = "+literal(name)+";\n")
	if err != nil {
		return err
	}
	for _, r := range rows {
		id, err := strconv.ParseUint(r["ID"], 10, 64)
		if err != nil {
			return err
		}
		_, _ = s.sql(ctx, "KILL "+strconv.FormatUint(id, 10)+";\n") // it may be over by now
	}
	return nil
}

// maxDefinitions bounds a file of definitions, which is read as a whole.
const maxDefinitions = 256 << 20

var charsetName = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// Load fills an empty database from a Dump, as the database's owner. The files
// may come from the project: nothing in them runs with more rights than the
// project has. Definitions that cannot be made are in a *dump.PartialError.
func (s *Server) Load(ctx context.Context, r dump.LoadRequest) error {
	if err := checkName(r.Database); err != nil {
		return err
	}
	f, err := r.Open(DefinitionsSuffix)
	if err != nil {
		return err
	}
	var defs Definitions
	err = json.NewDecoder(io.LimitReader(f, maxDefinitions)).Decode(&defs)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("the backup's list of views and routines cannot be read: %w", err)
	}
	if defs.Format != definitionsFormat {
		return fmt.Errorf("the backup's list of views and routines has the form %d, which this agent does not know; update it", defs.Format)
	}
	data, err := r.Open(DataSuffix)
	if err != nil {
		return err
	}
	defer func() { _ = data.Close() }()

	unlock, err := s.owners.lock(ctx, r.Database)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.ensureOwner(ctx, r.Database); err != nil {
		return err
	}
	head := ""
	if charsetName.MatchString(defs.Charset) && charsetName.MatchString(defs.Collation) {
		head = "ALTER DATABASE " + ident(r.Database) + " CHARACTER SET = " + defs.Charset + " COLLATE = " + defs.Collation + ";\n"
	}
	if err := s.asOwnerFrom(ctx, r.Database, io.MultiReader(strings.NewReader(head), data), r.As); err != nil {
		return errors.New(firstLine(err))
	}
	// A view may need another one, so those that fail are tried again as long
	// as others succeed.
	todo := defs.Definitions
	for {
		var failed []Definition
		var errs []error
		for _, def := range todo {
			if err := s.asOwnerFrom(ctx, r.Database, strings.NewReader(def.script()), r.As); err != nil {
				failed, errs = append(failed, def), append(errs, fmt.Errorf("%s %s: %s", strings.ToLower(def.Kind), def.Name, firstLine(err)))
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		switch {
		case len(failed) == 0:
			return nil
		case len(failed) == len(todo):
			return &dump.PartialError{Missing: strings.ReplaceAll(errors.Join(errs...).Error(), "\n", "; ")}
		}
		todo = failed
	}
}
