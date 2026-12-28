// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"syscall"

	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/migrate/sqldump"
)

// LoadForeign fills an empty database from a dump that another server's program
// wrote (ADR-0060, decision 10), as the database's owner. What is in the dump is
// hostile: it runs with the rights of the project and no others. A statement that
// fails does not stop the rest.
func (s *Server) LoadForeign(ctx context.Context, name string, from io.Reader, as *syscall.Credential) (dump.Foreign, error) {
	var out dump.Foreign
	if err := checkName(name); err != nil {
		return out, err
	}
	unlock, err := s.owners.lock(ctx, name)
	if err != nil {
		return out, err
	}
	defer unlock()
	if err := s.ensureOwner(ctx, name); err != nil {
		return out, err
	}
	small, err := s.takeLarge(ctx)
	if err != nil {
		return out, err
	}
	defer small()
	gone := false
	err = dump.Pipe(func(w io.Writer) error {
		report, err := sqldump.Change(from, w)
		out.Expected, out.Cut = report.Tables, report.Cut
		return err
	}, func(r io.Reader) error {
		return s.asOwnerWith(ctx, UserScript{Database: name, Script: r, As: as, Failed: func(said string) {
			why, code := withoutData(said)
			gone = gone || code == 2006 || code == 2013 || code == 1053
			out.Fail(why)
		}})
	})
	switch {
	case ctx.Err() != nil:
		return out, ctx.Err()
	case err != nil:
		why, _ := withoutData(firstLine(err))
		return out, errors.New(why)
	case gone:
		return out, errors.New("MariaDB went away while it was loaded")
	}
	rows, err := s.query(ctx, "SELECT COUNT(*) AS n FROM information_schema.TABLES WHERE TABLE_SCHEMA = "+literal(name)+" AND TABLE_TYPE = 'BASE TABLE';\n")
	if err != nil {
		return out, err
	}
	if len(rows) == 1 {
		out.Tables, err = strconv.Atoi(rows[0]["n"])
	}
	return out, err
}

// largest is the largest row that MariaDB can take.
const largest = 1 << 30

// takeLarge has MariaDB take rows of any size from programs that connect from
// here on, and returns what sets that back. Another server may have allowed
// larger ones than MariaDB's 16 MB.
func (s *Server) takeLarge(ctx context.Context) (func(), error) {
	rows, err := s.query(ctx, "SELECT @@GLOBAL.max_allowed_packet AS n;\n")
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, errors.New("MariaDB does not say how large a row may be")
	}
	before, err := strconv.ParseUint(rows[0]["n"], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("how large a row may be: %w", err)
	}
	set := func(ctx context.Context, n uint64) error {
		_, err := s.sql(ctx, "SET GLOBAL max_allowed_packet = "+strconv.FormatUint(n, 10)+";\n")
		return err
	}
	if before >= largest {
		return func() {}, nil
	}
	return func() { _ = set(context.WithoutCancel(ctx), before) }, set(ctx, largest)
}

var (
	// The client has commands of its own, such as \!, which it refuses here.
	ownRE    = regexp.MustCompile(`^ERROR at line (\d+): Unknown command '\\.'\.$`)
	saidRE   = regexp.MustCompile(`^ERROR (\d+) \(\w+\)( at line \d+)?: `)
	quotedRE = regexp.MustCompile(`(?s)'.*'`)
	nearRE   = regexp.MustCompile(`(?s) near '.*`)
)

// namesOnly are errors whose text has only names of tables, columns and the like
// in quotes: unknown and duplicate ones, sizes, and what is not allowed.
var namesOnly = []int{
	1005, 1007, 1008, 1044, 1046, 1049, 1050, 1051, 1054, 1060, 1061, 1067, 1068, 1071, 1072, 1074, 1091, 1101, 1115, 1118, 1142, 1143, 1146,
	1153, 1193, 1205, 1215, 1227, 1231, 1235, 1238, 1267, 1273, 1286, 1304, 1305, 1319, 1347, 1356, 1359, 1360, 1370, 1419, 1449, 1901,
}

// withoutData returns what the client said of an error, without what may be a
// customer's data, and the error's number.
func withoutData(said string) (string, int) {
	if m := ownRE.FindStringSubmatch(said); m != nil {
		return "Error at line " + m[1] + ": a command for the client, and not for the database", 0
	}
	m := saidRE.FindStringSubmatch(said)
	if m == nil {
		return "MariaDB's client did not take something, and said no number of an error", 0
	}
	code, _ := strconv.Atoi(m[1])
	text := said[len(m[0]):]
	switch {
	case code == 1064:
		text = nearRE.ReplaceAllString(text, "")
	case !slices.Contains(namesOnly, code):
		text = quotedRE.ReplaceAllString(text, "'…'")
	}
	return fmt.Sprintf("Error %d%s: %s", code, m[2], text), code
}
