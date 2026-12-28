// SPDX-License-Identifier: AGPL-3.0-only

// Package sqldump changes the dump of a MySQL or MariaDB database on its way
// into ours (ADR-0060, decision 10). Dumps of other servers have lines that only
// an administrator may run, name users that are not here, and sort orders that
// MariaDB does not know. Such a line fails, and with a table all of its rows.
//
// The dump is hostile input. What comes out of here is still only text for a
// client that signs in as a user with rights on one database: nothing here is
// there to make a dump harmless.
package sqldump

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
)

// Report says what a dump was like, and what was changed.
type Report struct {
	// Tables is how many tables the dump makes.
	Tables int `json:"tables"`
	// Definers counts the views, triggers and routines that named the one who
	// made them, and Collations the names of sort orders that were replaced.
	Definers   int `json:"definers,omitempty"`
	Collations int `json:"collations,omitempty"`
	// Dropped counts the statements that were left out.
	Dropped int `json:"dropped,omitempty"`
	// Cut says that the dump has a first line of the program that wrote it, and
	// not the last one: its end is missing.
	Cut bool `json:"cut,omitempty"`
}

// maxWord is the longest word that is looked at. A name in MySQL has 64
// characters at most.
const maxWord = 256

// Change copies a dump from r to w, and changes what would fail here:
//
//   - statements for the whole server are left out: the numbers of transactions
//     and the log of a replica, and those that make or choose a database, as the
//     dump goes into the one that is there;
//   - views, triggers, routines and events belong to the one who loads them,
//     instead of a user who may not be here;
//   - sort orders of MySQL 8 become the nearest ones of MariaDB.
//
// Each line stays on its line, so that the client's messages name that of the
// dump. Nothing in a string is ever changed.
func Change(r io.Reader, w io.Writer) (Report, error) {
	c := &changer{in: bufio.NewReaderSize(r, 256<<10), out: bufio.NewWriterSize(w, 256<<10), delimiter: ";"}
	err := c.run()
	if err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
		err = c.out.Flush()
	}
	c.report.Cut = c.begun && !c.ended
	return c.report, err
}

type changer struct {
	in     *bufio.Reader
	out    *bufio.Writer
	report Report
	// drop leaves out what is read, but for the ends of lines.
	drop bool
	// begun and ended say that the first and last line of a dump were there.
	begun, ended bool
	delimiter    string
	// Of the statement: whether it is a CREATE that has not named its kind yet.
	creates bool
}

func (c *changer) put(b byte) error {
	if c.drop && b != '\n' {
		return nil
	}
	return c.out.WriteByte(b)
}

func (c *changer) puts(s string) error {
	for i := range len(s) {
		if err := c.put(s[i]); err != nil {
			return err
		}
	}
	return nil
}

// copy copies n bytes that were peeked at.
func (c *changer) copy(n int) error {
	for range n {
		b, err := c.in.ReadByte()
		if err != nil {
			return err
		}
		if err := c.put(b); err != nil {
			return err
		}
	}
	return nil
}

// has reports whether the text that comes next begins with s.
func (c *changer) has(s string) bool {
	b, _ := c.in.Peek(len(s))
	return string(b) == s
}

// run copies the dump, a statement at a time. A dump may end anywhere.
func (c *changer) run() error {
	for {
		b, err := c.in.ReadByte()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if isSpace(b) {
			if err := c.put(b); err != nil {
				return err
			}
			continue
		}
		if err := c.in.UnreadByte(); err != nil {
			return err
		}
		switch {
		case c.has("#"), c.lineComment():
			err = c.line(true)
		case c.has("/*") && !c.has("/*!") && !c.has("/*M!"):
			err = c.comment()
		case c.delimiterLine():
			var l string
			if l, err = c.takeLine(); err == nil {
				if f := strings.Fields(l); len(f) > 1 {
					c.delimiter = f[1]
				}
				err = c.puts(l)
			}
		default:
			err = c.statement()
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// lineComment reports whether a comment to the end of the line comes next.
func (c *changer) lineComment() bool {
	b, _ := c.in.Peek(3)
	return len(b) >= 2 && b[0] == '-' && b[1] == '-' && (len(b) == 2 || b[2] <= ' ')
}

func (c *changer) delimiterLine() bool {
	b, _ := c.in.Peek(10)
	return len(b) == 10 && strings.EqualFold(string(b[:9]), "DELIMITER") && (b[9] == ' ' || b[9] == '\t')
}

// maxLine bounds a line that is kept: that of a DELIMITER.
const maxLine = 4096

func (c *changer) takeLine() (string, error) {
	var l []byte
	for {
		b, err := c.in.ReadByte()
		if err != nil {
			return string(l), err
		}
		l = append(l, b)
		if b == '\n' {
			return string(l), nil
		}
		if len(l) == maxLine {
			return "", errors.New("a line that sets the end of statements is too long")
		}
	}
}

// line copies a comment to the end of its line. Between statements, it may be
// the first or the last one of the program that wrote the dump.
func (c *changer) line(between bool) error {
	if between {
		head, _ := c.in.Peek(40)
		h := string(head)
		c.begun = c.begun || strings.HasPrefix(h, "-- MySQL dump ") || strings.HasPrefix(h, "-- MariaDB dump ")
		c.ended = c.ended || strings.HasPrefix(h, "-- Dump completed")
	}
	for {
		b, err := c.in.ReadByte()
		if err != nil {
			return err
		}
		if err := c.put(b); err != nil || b == '\n' {
			return err
		}
	}
}

// comment copies a comment that nothing runs.
func (c *changer) comment() error {
	if err := c.copy(2); err != nil {
		return err
	}
	last := byte(0)
	for {
		b, err := c.in.ReadByte()
		if err != nil {
			return err
		}
		if err := c.put(b); err != nil {
			return err
		}
		if last == '*' && b == '/' {
			return nil
		}
		last = b
	}
}

// quoted copies a string or a name in quotes, of which the first is q and still
// to be read.
func (c *changer) quoted(q byte) error {
	if err := c.copy(1); err != nil {
		return err
	}
	for {
		b, err := c.in.ReadByte()
		if err != nil {
			return err
		}
		if err := c.put(b); err != nil {
			return err
		}
		switch {
		case b == '\\' && q != '`':
			if err := c.copy(1); err != nil {
				return err
			}
		case b == q:
			// Two of them stand for one, which begins another string for this.
			return nil
		}
	}
}

var (
	// comments is what may stand before the first word of a statement that only
	// some versions run.
	versioned = regexp.MustCompile(`^/\*M?!\d*\s*`)
	// serverWide are statements that are not for one database, or choose one.
	serverWide = regexp.MustCompile(`(?i)^(SET\s+(@@(SESSION|GLOBAL)\.|SESSION\s+|GLOBAL\s+)?(SQL_LOG_BIN|GTID_PURGED)\b|SET\s+@MYSQLDUMP_TEMP_LOG_BIN\b|(CREATE|DROP|ALTER)\s+(DATABASE|SCHEMA)\b|USE\s)`)
	makesTable = regexp.MustCompile(`(?i)^CREATE\s+TABLE\b`)
	hasRows    = regexp.MustCompile(`(?i)^(INSERT|REPLACE)\b`)
)

// statement copies a statement to its end, with that.
func (c *changer) statement() error {
	head, _ := c.in.Peek(200)
	bare := versioned.ReplaceAll(head, nil)
	c.drop, c.creates = serverWide.Match(bare), false
	defer func() { c.drop = false }()
	switch {
	case c.drop:
		c.report.Dropped++
	case makesTable.Match(head):
		c.report.Tables++
	}
	rows, first := hasRows.Match(head), true
	for {
		next, err := c.in.Peek(1)
		if err != nil {
			return err
		}
		switch b := next[0]; {
		case b == c.delimiter[0] && c.has(c.delimiter):
			return c.copy(len(c.delimiter))
		case b == '\'' || b == '"' || b == '`':
			err = c.quoted(b)
		case rows:
			err = c.copy(1)
		case b == '#' || b == '-' && c.lineComment():
			err = c.line(false)
		case b == '/' && c.has("/*") && !c.has("/*!") && !c.has("/*M!"):
			err = c.comment()
		case b == '/' && c.has("/*"):
			err = c.version()
		case isWord(b):
			err = c.word(first)
			first = false
		default:
			err = c.copy(1)
		}
		if err != nil {
			return err
		}
	}
}

// version copies the beginning of a comment that some versions run, up to its
// number.
func (c *changer) version() error {
	for {
		if err := c.copy(1); err != nil {
			return err
		}
		b, err := c.in.Peek(1)
		if err != nil {
			return err
		}
		if b[0] != '*' && b[0] != 'M' && b[0] != '!' && (b[0] < '0' || b[0] > '9') {
			return nil
		}
	}
}

func isWord(b byte) bool {
	return b == '_' || b == '$' || b >= 0x80 || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}

// readWord reads a word. One that is longer than any name comes in pieces.
func (c *changer) readWord() (string, error) {
	var w []byte
	for len(w) < maxWord {
		b, err := c.in.Peek(1)
		if errors.Is(err, io.EOF) || err == nil && !isWord(b[0]) {
			break
		}
		if err != nil {
			return "", err
		}
		w = append(w, b[0])
		_, _ = c.in.Discard(1)
	}
	return string(w), nil
}

func (c *changer) word(first bool) error {
	w, err := c.readWord()
	if err != nil {
		return err
	}
	switch upper := strings.ToUpper(w); {
	case first:
		c.creates = upper == "CREATE"
	case c.creates && (upper == "VIEW" || upper == "TRIGGER" || upper == "PROCEDURE" || upper == "FUNCTION" || upper == "EVENT" || upper == "TABLE"):
		c.creates = false // what comes now is a name, and then what it does
	case c.creates && upper == "DEFINER":
		there, err := c.definer()
		if err != nil || there {
			return err
		}
	default:
		if to := collation(w); to != w {
			c.report.Collations++
			w = to
		}
	}
	return c.puts(w)
}

// definer leaves out the user in DEFINER = user, and reports whether there was
// one. In SQL SECURITY DEFINER there is none.
func (c *changer) definer() (bool, error) {
	ahead, _ := c.in.Peek(64)
	rest := bytes.TrimLeft(ahead, " \t\r\n")
	if len(rest) == 0 || rest[0] != '=' {
		return false, nil
	}
	c.report.Definers++
	was := c.drop
	c.drop = true
	defer func() { c.drop = was }()
	if err := c.copy(len(ahead) - len(rest) + 1); err != nil {
		return true, err
	}
	for part := 0; ; part++ { // the user, and the host after an @
		if err := c.spaces(); err != nil {
			return true, err
		}
		b, err := c.in.Peek(1)
		if err != nil {
			return true, err
		}
		switch {
		case b[0] == '\'' || b[0] == '"' || b[0] == '`':
			err = c.quoted(b[0])
		case isWord(b[0]):
			_, err = c.readWord() // as in CURRENT_USER
			if c.has("()") {
				err = errors.Join(err, c.copy(2))
			}
		}
		if err != nil || part == 1 || !c.has("@") {
			return true, err
		}
		if err := c.copy(1); err != nil {
			return true, err
		}
	}
}

func (c *changer) spaces() error {
	for {
		b, err := c.in.Peek(1)
		if err != nil {
			return err
		}
		if !isSpace(b[0]) {
			return nil
		}
		if err := c.copy(1); err != nil {
			return err
		}
	}
}

// collation returns the sort order of MariaDB that is nearest to one of MySQL 8,
// or the word itself. Both follow the Unicode Collation Algorithm, MySQL its
// version 9 and MariaDB its version 14, and both count spaces at the end. Those
// for one language, such as utf8mb4_sv_0900_ai_ci, lose its own rules.
func collation(w string) string {
	l := strings.ToLower(w)
	if !strings.HasPrefix(l, "utf8mb4_") {
		return w
	}
	_, how, ok := strings.Cut(l, "0900_")
	switch {
	case !ok:
		return w
	case how == "bin":
		return "utf8mb4_nopad_bin"
	case strings.HasPrefix(how, "as_cs"): // also as_cs_ks, of Japanese
		return "utf8mb4_uca1400_nopad_as_cs"
	case how == "as_ci":
		return "utf8mb4_uca1400_nopad_as_ci"
	case how == "ai_ci":
		return "utf8mb4_uca1400_nopad_ai_ci"
	}
	return w
}
