// SPDX-License-Identifier: AGPL-3.0-only

package whmcs

import (
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/migrate/form"
)

// Form describes in which form a WHMCS database is written, without saying
// whose it is (ADR-0059, decisions 15 to 17). It has no sums and no numbers
// but steps.
type Form struct {
	data   *form.Data // for the shapes: a database has no owner
	tables map[string]*tableForm
	others int // tables that are not WHMCS's own
	checks checks
}

type tableForm struct {
	rows, looked int64
	columns      []*columnForm
	at           map[string]int
	settings     map[string]map[string]bool // of tblconfiguration
}

type columnForm struct {
	Column
	shapes map[string]int64
}

// NewForm begins a description. It is a Handler for ReadDump.
func NewForm() *Form {
	return &Form{data: form.NewData(), tables: map[string]*tableForm{}, checks: newChecks()}
}

// own matches the names of WHMCS's own tables and of their columns. Those of
// modules could have the name of a firm.
var (
	own       = regexp.MustCompile(`^(tbl[a-z0-9_]{1,60}|mod_invoicedata)$`)
	ownColumn = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
)

// Table notes a table and its columns.
func (f *Form) Table(t *Table) error {
	if !own.MatchString(t.Name) {
		f.others++
		return nil
	}
	x := &tableForm{at: map[string]int{}, settings: map[string]map[string]bool{}}
	for i, c := range t.Columns {
		x.at[c.Name] = i
		x.columns = append(x.columns, &columnForm{Column: c, shapes: map[string]int64{}})
	}
	f.tables[t.Name] = x
	return nil
}

// Row looks at a row. Of a large table it looks at the first rows, and at one
// in twenty of the others.
func (f *Form) Row(t *Table, values []Value) error {
	x := f.tables[t.Name]
	if x == nil {
		return nil
	}
	x.rows++
	get := func(name string) string {
		for i, c := range t.Columns {
			if c.Name == name {
				return values[i].Text
			}
		}
		return ""
	}
	f.checks.row(t.Name, get)
	if t.Name == "tblconfiguration" {
		// Its values can be anything, from the name of the firm to a key.
		if s := get("setting"); form.Known(s) {
			v := f.data.Shape(get("value"))
			if s == "Version" {
				number, kind, _ := strings.Cut(get("value"), "-")
				v = f.data.Version(number)
				if kind != "" {
					v += ", and more"
				}
			}
			if x.settings[s] == nil {
				x.settings[s] = map[string]bool{}
			}
			x.settings[s][v] = true
		}
		return nil
	}
	if x.rows > 5_000 && x.rows%20 != 0 {
		return nil
	}
	x.looked++
	for i, v := range values {
		j, ok := x.at[t.Columns[i].Name]
		if !ok {
			continue
		}
		s := "NULL"
		if !v.Null {
			s = f.shape(t.Columns[i].Name, v.Text)
		}
		c := x.columns[j]
		if _, ok := c.shapes[s]; !ok && len(c.shapes) > 200 {
			s = "(another kind)"
		}
		c.shapes[s]++
	}
	return nil
}

// shape says what kind of value stands in a column. Where a password is to be
// expected, it says no more than the kind of its hash, or that it is hidden.
func (f *Form) shape(column, v string) string {
	if strings.Contains(column, "password") || strings.Contains(column, "secret") || strings.Contains(column, "token") || strings.Contains(column, "hash") {
		if s := form.HashShape(v); s != "" || v == "" {
			return map[bool]string{true: "empty", false: s}[v == ""]
		}
		if s := f.data.Shape(v); strings.HasPrefix(s, "code") || s == "JSON" || s == "written by serialize()" {
			return s
		}
		return "something secret"
	}
	s := f.data.Shape(v)
	if s == v && personal.MatchString(column) && len(v) > 1 {
		return form.Length(len(v)) // a word of our list can be a name, too
	}
	if len(v) == 1 && v >= "2" && v <= "9" {
		return "number of 1 digit"
	}
	return s
}

// personal are columns with what people write, or are called.
var personal = regexp.MustCompile(`name|address|city|state|email|phone|note|message|subject|description|title|company|answer|question|tax_id|code$|value$`)

// Write writes the report.
func (f *Form) Write(w io.Writer) error {
	p := &printer{w: w}
	p.line("Tables of WHMCS: %s, and %s of others.", form.Steps(int64(len(f.tables))), form.Steps(int64(f.others)))
	for _, name := range slices.Sorted(maps.Keys(f.tables)) {
		x := f.tables[name]
		p.line("")
		p.line("%s: %s rows", name, form.Steps(x.rows))
		if name == "tblconfiguration" {
			for _, s := range slices.Sorted(maps.Keys(x.settings)) {
				p.line("    %s: %s", s, strings.Join(slices.Sorted(maps.Keys(x.settings[s])), ", "))
			}
			continue
		}
		for _, c := range x.columns {
			n := c.Name
			if !ownColumn.MatchString(n) {
				n = "(another column)"
			}
			null := ""
			if c.Null {
				null = ", or NULL"
			}
			p.line("    %s, %s%s: %s", n, c.typeName(), null, c.say(x.looked))
		}
	}
	p.line("")
	p.line("Do the sums fit together?")
	for _, n := range f.checks.notes() {
		p.line("    %s", n)
	}
	return p.err
}

type printer struct {
	w   io.Writer
	err error
}

func (p *printer) line(format string, args ...any) {
	if p.err == nil {
		_, p.err = fmt.Fprintf(p.w, format+"\n", args...)
	}
}

var types = map[string]bool{}

func init() {
	for t := range strings.FieldsSeq("tinyint smallint mediumint int integer bigint decimal numeric float double bit char varchar tinytext text mediumtext longtext tinyblob blob mediumblob longblob binary varbinary date datetime timestamp time year enum set json") {
		types[t] = true
	}
}

func (c *columnForm) typeName() string {
	if types[c.Type] {
		return c.Type
	}
	return "another type"
}

// say lists the shapes, the most common first.
func (c *columnForm) say(rows int64) string {
	if rows == 0 {
		return "no rows"
	}
	names := slices.Sorted(maps.Keys(c.shapes))
	slices.SortStableFunc(names, func(a, b string) int { return int(c.shapes[b] - c.shapes[a]) })
	out := make([]string, 0, len(names))
	for i, n := range names {
		if i == 12 {
			out = append(out, "and more kinds")
			break
		}
		out = append(out, n+" ("+form.Share(c.shapes[n], rows)+")")
	}
	return strings.Join(out, ", ")
}
