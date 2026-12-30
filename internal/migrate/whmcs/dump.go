// SPDX-License-Identifier: AGPL-3.0-only

// Package whmcs reads a dump of a WHMCS database without running it.
//
// A dump is untrusted: every client of the host could write into the
// database. ReadDump understands only CREATE TABLE and INSERT, and skips
// everything else, so nothing in a dump is ever executed (ADR-0059).
package whmcs

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrFormat means that the input is not a dump of a MySQL database, or is
// damaged.
var ErrFormat = errors.New("not a dump of a database")

// Column is a column of a table, as CREATE TABLE has it.
type Column struct {
	Name string
	Type string // such as int, varchar or decimal, in small letters
	Null bool
}

// Table is a table with its columns.
type Table struct {
	Name    string
	Columns []Column
}

// Value is one value of a row.
type Value struct {
	Text string
	Null bool
}

// Handler is told what a dump holds, in the order of the dump.
type Handler interface {
	Table(t *Table) error
	// Row is given the values in the order of the columns. It must not keep
	// the slice.
	Row(t *Table, values []Value) error
}

// Remarker is a Handler that also wants the remarks which take a whole line.
type Remarker interface {
	Remark(line string)
}

// maxValue is the longest single value that is read. A longer one means that
// something is wrong.
const maxValue = 64 << 20

// Open opens a dump: text, compressed with gzip, or the one .sql file in a
// .zip, as WHMCS sends its own backups. The name - is the standard input.
func Open(name string) (io.ReadCloser, error) {
	if name == "-" {
		return unpacked(os.Stdin, func() error { return nil })
	}
	f, err := os.Open(name) //nolint:gosec // the path is the caller's own
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	head := make([]byte, 4)
	n, _ := f.ReadAt(head, 0)
	if !bytes.Equal(head[:n], []byte("PK\x03\x04")) {
		return unpacked(f, f.Close)
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	var in *zip.File
	for _, e := range z.File {
		if strings.HasSuffix(strings.ToLower(e.Name), ".sql") {
			if in != nil {
				_ = f.Close()
				return nil, fmt.Errorf("%w: the .zip has more than one .sql file", ErrFormat)
			}
			in = e
		}
	}
	if in == nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: the .zip has no .sql file", ErrFormat)
	}
	r, err := in.Open()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	return &closer{r, func() error { return errors.Join(r.Close(), f.Close()) }}, nil
}

type closer struct {
	io.Reader
	close func() error
}

func (c *closer) Close() error { return c.close() }

func unpacked(r io.Reader, done func() error) (io.ReadCloser, error) {
	br := bufio.NewReaderSize(r, 256<<10)
	if head, _ := br.Peek(2); bytes.Equal(head, []byte{0x1f, 0x8b}) {
		gz, err := gzip.NewReader(br)
		if err != nil {
			_ = done()
			return nil, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		return &closer{gz, done}, nil
	}
	return &closer{br, done}, nil
}

// ReadDump reads the dump to its end and tells h what is in it.
func ReadDump(r io.Reader, h Handler) error {
	d := &dumpReader{r: bufio.NewReaderSize(r, 256<<10), h: h, tables: map[string]*Table{}}
	for {
		err := d.statement()
		if errors.Is(err, io.EOF) {
			if d.found == 0 {
				return fmt.Errorf("%w: it has no tables", ErrFormat)
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type dumpReader struct {
	r      *bufio.Reader
	h      Handler
	tables map[string]*Table
	found  int
	named  int    // bytes of the names of tables and columns
	end    string // what ends a statement, if DELIMITER has changed it
	buf    []byte
	row    []Value
}

// cut is returned where a dump ends in the middle of something.
func cut(err error) error {
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: it ends in the middle of a statement", ErrFormat)
	}
	return err
}

// space skips white space and remarks. What stands in /*! */ is a remark
// here, too: neither tables nor rows are in one.
func (d *dumpReader) space() error {
	for {
		b, err := d.r.Peek(1)
		if err != nil {
			return err
		}
		switch b[0] {
		case ' ', '\t', '\r', '\n':
			_, _ = d.r.Discard(1)
		case '#':
			if err := d.line(); err != nil {
				return err
			}
		case '-', '/':
			two, _ := d.r.Peek(2)
			switch string(two) {
			case "--":
				if err := d.line(); err != nil {
					return err
				}
			case "/*":
				if err := d.remark(); err != nil {
					return cut(err)
				}
			default:
				return nil
			}
		default:
			return nil
		}
	}
}

func (d *dumpReader) line() error {
	for first := true; ; first = false {
		b, err := d.r.ReadSlice('\n')
		if h, ok := d.h.(Remarker); ok && first && len(b) < 200 {
			h.Remark(string(bytes.TrimSpace(b)))
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return err
		}
	}
}

func (d *dumpReader) remark() error {
	last := byte(0)
	if _, err := d.r.Discard(2); err != nil {
		return err
	}
	for {
		c, err := d.r.ReadByte()
		if err != nil {
			return err
		}
		if last == '*' && c == '/' {
			return nil
		}
		last = c
	}
}

// word reads a word, a name in “ or "", or one other character.
func (d *dumpReader) word() (string, error) {
	if err := d.space(); err != nil {
		return "", err
	}
	c, err := d.r.ReadByte()
	if err != nil {
		return "", err
	}
	if c == '`' || c == '"' {
		s, err := d.quoted(c)
		return s, cut(err)
	}
	if !wordByte(c) {
		return string(c), nil
	}
	d.buf = append(d.buf[:0], c)
	for {
		c, err := d.r.ReadByte()
		if errors.Is(err, io.EOF) {
			return string(d.buf), nil
		}
		if err != nil {
			return "", err
		}
		if !wordByte(c) {
			return string(d.buf), d.r.UnreadByte()
		}
		if d.buf = append(d.buf, c); len(d.buf) > 1<<16 {
			return "", fmt.Errorf("%w: a word is too long", ErrFormat)
		}
	}
}

func wordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '$' || c == '@' || c == '.' || c >= 0x80
}

// quoted reads up to the closing q, after the opening one.
func (d *dumpReader) quoted(q byte) (string, error) {
	d.buf = d.buf[:0]
	for {
		// The fast way: all up to the next character that could end it.
		b, err := d.r.ReadSlice(q)
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return "", err
		}
		full := err != nil
		if len(d.buf)+len(b) > maxValue {
			return "", fmt.Errorf("%w: a value is longer than %d MiB", ErrFormat, maxValue>>20)
		}
		if q == '`' || bytes.IndexByte(b, '\\') < 0 {
			d.buf = append(d.buf, b...)
			if full {
				continue
			}
			d.buf = d.buf[:len(d.buf)-1]
		} else {
			open := false // the piece ends within an escape
			for i := 0; i < len(b); i++ {
				c := b[i]
				if c != '\\' {
					d.buf = append(d.buf, c)
					continue
				}
				if i++; i == len(b) {
					c, err := d.r.ReadByte()
					if err != nil {
						return "", err
					}
					d.buf = append(d.buf, escape(c))
					open = true
					break
				}
				d.buf = append(d.buf, escape(b[i]))
				open = i == len(b)-1
			}
			if full || open {
				continue // the quote at the end was escaped, or there is more
			}
			d.buf = d.buf[:len(d.buf)-1]
		}
		// A doubled quote stands for itself.
		if next, _ := d.r.Peek(1); len(next) == 1 && next[0] == q {
			_, _ = d.r.ReadByte()
			d.buf = append(d.buf, q)
			continue
		}
		return string(d.buf), nil
	}
}

func escape(c byte) byte {
	switch c {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case '0':
		return 0
	case 'Z':
		return 26
	default:
		return c
	}
}

// statement reads one statement.
func (d *dumpReader) statement() error {
	w, err := d.word()
	if err != nil {
		return err
	}
	switch strings.ToUpper(w) {
	case ";":
		return nil
	case "DELIMITER":
		b, err := d.r.ReadString('\n')
		if d.end = strings.TrimSpace(b); d.end == ";" {
			d.end = ""
		}
		return err
	case "CREATE":
		if d.end != "" {
			return d.skip()
		}
		return d.create()
	case "INSERT", "REPLACE":
		if d.end != "" {
			return d.skip()
		}
		return d.insert()
	default:
		return d.skip()
	}
}

// skip reads to the end of a statement, whatever is in it.
func (d *dumpReader) skip() error {
	for {
		c, err := d.r.ReadByte()
		if err != nil {
			return err
		}
		switch {
		case c == '\'' || c == '"' || c == '`':
			if _, err := d.quoted(c); err != nil {
				return cut(err)
			}
		case d.end == "" && c == ';':
			return nil
		case d.end != "" && c == d.end[0]:
			rest, _ := d.r.Peek(len(d.end) - 1)
			if string(rest) == d.end[1:] {
				_, _ = d.r.Discard(len(d.end) - 1)
				return nil
			}
		}
	}
}

func (d *dumpReader) create() error {
	w, err := d.word()
	if err != nil {
		return cut(err)
	}
	if !strings.EqualFold(w, "TABLE") {
		return d.skip()
	}
	name, err := d.word()
	if err != nil {
		return cut(err)
	}
	if strings.EqualFold(name, "IF") {
		for range 3 { // NOT EXISTS name
			if name, err = d.word(); err != nil {
				return cut(err)
			}
		}
	}
	t := &Table{Name: name}
	if w, err = d.word(); err != nil {
		return cut(err)
	}
	if w != "(" {
		return d.skip()
	}
	for {
		more, err := d.column(t)
		if err != nil {
			return cut(err)
		}
		if !more {
			break
		}
		if len(t.Columns) > 4096 {
			return fmt.Errorf("%w: a table has too many columns", ErrFormat)
		}
	}
	d.tables[name] = t
	d.named += len(name) + 256
	d.found++
	if err := d.h.Table(t); err != nil {
		return err
	}
	if err := d.skip(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// column reads one line between the brackets of CREATE TABLE: a column, or a
// key. It reports whether another one follows.
func (d *dumpReader) column(t *Table) (bool, error) {
	if err := d.space(); err != nil {
		return false, err
	}
	next, err := d.r.Peek(1)
	if err != nil {
		return false, err
	}
	first := next[0] // the slice does not outlive the next read
	name, err := d.word()
	if err != nil {
		return false, err
	}
	c := Column{Name: name, Null: true}
	isKey := false
	if first != '`' && first != '"' {
		switch strings.ToUpper(name) {
		case "PRIMARY", "KEY", "UNIQUE", "INDEX", "CONSTRAINT", "FULLTEXT", "SPATIAL", "FOREIGN", "CHECK":
			isKey = true
		}
	}
	depth, last := 0, ""
	for {
		if err := d.space(); err != nil {
			return false, err
		}
		q, err := d.r.Peek(1)
		if err != nil {
			return false, err
		}
		if q[0] == '\'' { // a default or a remark
			_, _ = d.r.ReadByte()
			if _, err := d.quoted('\''); err != nil {
				return false, err
			}
			last = ""
			continue
		}
		w, err := d.word()
		if err != nil {
			return false, err
		}
		switch {
		case w == "(":
			depth++
		case w == ")" && depth > 0:
			depth--
		case (w == "," || w == ")") && depth == 0:
			if !isKey {
				t.Columns = append(t.Columns, c)
			}
			if d.named += len(c.Name) + len(c.Type) + 64; d.named > maxValue {
				return false, fmt.Errorf("%w: its tables have too many columns", ErrFormat)
			}
			return w == ",", nil
		case depth == 0 && c.Type == "":
			c.Type = strings.ToLower(w)
		case depth == 0 && strings.EqualFold(w, "NULL") && strings.EqualFold(last, "NOT"):
			c.Null = false
		}
		last = w
	}
}

func (d *dumpReader) insert() error {
	// INSERT [IGNORE|DELAYED|...] INTO name [(columns)] VALUES (...), (...);
	name := ""
	for {
		w, err := d.word()
		if err != nil {
			return cut(err)
		}
		if strings.EqualFold(w, "INTO") {
			if name, err = d.word(); err != nil {
				return cut(err)
			}
			break
		}
		if !strings.EqualFold(w, "IGNORE") && !strings.EqualFold(w, "DELAYED") && !strings.EqualFold(w, "LOW_PRIORITY") && !strings.EqualFold(w, "HIGH_PRIORITY") {
			return d.skip()
		}
	}
	t := d.tables[name]
	w, err := d.word()
	if err != nil {
		return cut(err)
	}
	if w == "(" {
		var names []string
		for w != ")" {
			if w, err = d.word(); err != nil {
				return cut(err)
			}
			if w != "," && w != ")" {
				names = append(names, w)
			}
		}
		t = ordered(t, name, names)
		if w, err = d.word(); err != nil {
			return cut(err)
		}
	}
	if t == nil || !strings.EqualFold(w, "VALUES") && !strings.EqualFold(w, "VALUE") {
		return d.skip()
	}
	for {
		if w, err = d.word(); err != nil {
			return cut(err)
		}
		if w != "(" {
			return fmt.Errorf("%w: a row of %.64q does not begin with a bracket", ErrFormat, name)
		}
		if err := d.values(); err != nil {
			return cut(err)
		}
		if len(d.row) != len(t.Columns) {
			return fmt.Errorf("%w: a row of %.64q has %d values, and the table %d columns", ErrFormat, name, len(d.row), len(t.Columns))
		}
		if err := d.h.Row(t, d.row); err != nil {
			return err
		}
		w, err = d.word()
		if errors.Is(err, io.EOF) || err == nil && w == ";" {
			return nil
		}
		if err != nil {
			return err
		}
		if w != "," {
			return d.skip() // ON DUPLICATE KEY UPDATE and the like
		}
	}
}

// ordered returns the table with only the columns that INSERT names, in its
// order.
func ordered(t *Table, name string, names []string) *Table {
	out := &Table{Name: name}
	for _, n := range names {
		c := Column{Name: n, Null: true}
		if t != nil {
			for _, x := range t.Columns {
				if x.Name == n {
					c = x
				}
			}
		}
		out.Columns = append(out.Columns, c)
	}
	return out
}

func (d *dumpReader) values() error {
	d.row = d.row[:0]
	size := 0
	for {
		if err := d.space(); err != nil {
			return err
		}
		c, err := d.r.ReadByte()
		if err != nil {
			return err
		}
		var v Value
		switch c {
		case '\'', '"':
			if v.Text, err = d.quoted(c); err != nil {
				return err
			}
		default:
			if err := d.r.UnreadByte(); err != nil {
				return err
			}
			sign := ""
			if c == '-' || c == '+' {
				_, _ = d.r.ReadByte()
				sign = string(c)
			}
			w, err := d.word()
			if err != nil {
				return err
			}
			if v, err = d.bare(sign, w); err != nil {
				return err
			}
		}
		if d.row = append(d.row, v); len(d.row) > 4096 {
			return fmt.Errorf("%w: a row has too many values", ErrFormat)
		}
		if size += len(v.Text); size > maxValue {
			return fmt.Errorf("%w: a row is longer than %d MiB", ErrFormat, maxValue>>20)
		}
		w, err := d.word()
		if err != nil {
			return err
		}
		switch w {
		case ")":
			return nil
		case ",":
		default:
			return fmt.Errorf("%w: a row has something else than values", ErrFormat)
		}
	}
}

// bare reads a value without quotes: a number, NULL, 0xAB, x'AB' or
// _binary 'text'.
func (d *dumpReader) bare(sign, w string) (Value, error) {
	switch {
	case strings.EqualFold(w, "NULL"):
		return Value{Null: true}, nil
	case strings.HasPrefix(w, "0x") || strings.HasPrefix(w, "0X"):
		b, err := hex.DecodeString(w[2:])
		if err != nil {
			return Value{}, fmt.Errorf("%w: a value in hexadecimal is damaged", ErrFormat)
		}
		return Value{Text: string(b)}, nil
	case strings.EqualFold(w, "x") || strings.EqualFold(w, "b") || strings.HasPrefix(w, "_"):
		if err := d.space(); err != nil {
			return Value{}, err
		}
		if c, err := d.r.ReadByte(); err != nil || c != '\'' {
			return Value{}, errors.Join(err, fmt.Errorf("%w: a row has something else than values", ErrFormat))
		}
		s, err := d.quoted('\'')
		if err != nil {
			return Value{}, err
		}
		if strings.EqualFold(w, "x") {
			b, err := hex.DecodeString(s)
			if err != nil {
				return Value{}, fmt.Errorf("%w: a value in hexadecimal is damaged", ErrFormat)
			}
			s = string(b)
		}
		return Value{Text: s}, nil
	case w != "" && (w[0] >= '0' && w[0] <= '9' || w[0] == '.'):
		return Value{Text: sign + w}, nil
	default:
		return Value{}, fmt.Errorf("%w: a row has something else than values", ErrFormat)
	}
}
