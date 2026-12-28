// SPDX-License-Identifier: AGPL-3.0-only

package cpmove

import (
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The archive's mysql.sql holds the account's MySQL users and grants as SQL
// statements. They are never run: a small tokenizer reads GRANT, CREATE USER
// and ALTER USER statements, and an import recreates the users and grants
// through Innkeeper's own database calls. Anything else is ignored.

type tokenKind int

const (
	tokWord   tokenKind = iota // a keyword or unquoted name
	tokString                  // 'text' or "text"
	tokIdent                   // `name`
	tokPunct                   // one character: , . @ * ( ) =
)

type token struct {
	kind tokenKind
	text string
}

func (t token) is(word string) bool { return t.kind == tokWord && strings.EqualFold(t.text, word) }

func (t token) punct(c string) bool { return t.kind == tokPunct && t.text == c }

// name reports whether t can be a name: a word, a string or an identifier.
func (t token) name() bool { return t.kind != tokPunct }

var errUnterminated = errors.New("a quoted string is not closed")

// sqlStatements splits SQL text into statements of tokens. It reads MySQL's
// quoting and comments; it does not interpret the statements.
func sqlStatements(src string) ([][]token, error) {
	var stmts [][]token
	var cur []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#' || strings.HasPrefix(src[i:], "-- ") || strings.HasPrefix(src[i:], "--\n"):
			j := strings.IndexByte(src[i:], '\n')
			if j < 0 {
				i = len(src)
			} else {
				i += j + 1
			}
		case strings.HasPrefix(src[i:], "/*"):
			j := strings.Index(src[i+2:], "*/")
			if j < 0 {
				return nil, errors.New("a comment is not closed")
			}
			i += j + 4
		case c == ';':
			if len(cur) > 0 {
				stmts = append(stmts, cur)
				cur = nil
			}
			i++
		case c == '\'' || c == '"' || c == '`':
			text, n, err := quoted(src[i:])
			if err != nil {
				return nil, err
			}
			kind := tokString
			if c == '`' {
				kind = tokIdent
			}
			cur = append(cur, token{kind, text})
			i += n
		case isWordByte(c):
			j := i
			for j < len(src) && isWordByte(src[j]) {
				j++
			}
			cur = append(cur, token{tokWord, src[i:j]})
			i = j
		default:
			cur = append(cur, token{tokPunct, src[i : i+1]})
			i++
		}
	}
	if len(cur) > 0 {
		stmts = append(stmts, cur)
	}
	return stmts, nil
}

func isWordByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '$' || c >= 0x80
}

// quoted reads a quoted string or identifier at the start of s and returns
// its text and length. A doubled quote stands for the quote. In strings a
// backslash escapes the next character; in identifiers it is literal, and
// in a database name it is kept, because it escapes a wildcard there.
func quoted(s string) (string, int, error) {
	q := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && q != '`' && i+1 < len(s):
			i++
			switch c := s[i]; c {
			case '_', '%':
				b.WriteByte('\\') // MySQL keeps \_ and \% as they are
				b.WriteByte(c)
			case '0', 'b', 'n', 'r', 't', 'Z': // as hashes of MySQL 8 have them
				b.WriteByte(map[byte]byte{'0': 0, 'b': '\b', 'n': '\n', 'r': '\r', 't': '\t', 'Z': 26}[c])
			default:
				b.WriteByte(c)
			}
		case c == q && i+1 < len(s) && s[i+1] == q:
			b.WriteByte(q)
			i++
		case c == q:
			return b.String(), i + 1, nil
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, errUnterminated
}

// grantParser gathers users and grants from the statements of mysql.sql.
type grantParser struct {
	s     *scanner
	users map[string]*DatabaseUser
	dumps map[string]bool
	other int
}

func (s *scanner) parseGrants() {
	stmts, err := sqlStatements(string(s.grants))
	if err != nil {
		s.warn("mysql.sql cannot be read: %v; the database users are not known", err)
		return
	}
	p := &grantParser{s: s, users: map[string]*DatabaseUser{}, dumps: map[string]bool{}}
	for _, d := range s.m.Databases.MySQL {
		p.dumps[d.Name] = true
	}
	for _, st := range stmts {
		switch {
		case st[0].is("GRANT"):
			p.grant(st)
		case len(st) > 1 && (st[0].is("CREATE") || st[0].is("ALTER")) && st[1].is("USER"):
			p.userStatement(st[2:])
		default:
			p.other++
		}
	}
	if p.other > 0 {
		s.warn("mysql.sql has %d statements that are not users or grants; they are ignored", p.other)
	}
	for _, k := range slices.Sorted(maps.Keys(p.users)) {
		u := p.users[k]
		slices.SortFunc(u.Grants, func(a, b Grant) int { return strings.Compare(a.Database, b.Database) })
		orEmpty(&u.Grants)
		s.m.Databases.Users = append(s.m.Databases.Users, *u)
	}
}

func (p *grantParser) user(name, host string) *DatabaseUser {
	k := name + "\x00" + host
	u := p.users[k]
	if u == nil {
		u = &DatabaseUser{Name: name, Host: host, PasswordScheme: "none"}
		p.users[k] = u
	}
	return u
}

// userSpec reads 'name'@'host' at st[i] and returns the user and the index
// after it.
func (p *grantParser) userSpec(st []token, i int) (*DatabaseUser, int, bool) {
	if i >= len(st) || !st[i].name() {
		return nil, i, false
	}
	name, host := st[i].text, "%"
	i++
	if i+1 < len(st) && st[i].punct("@") && st[i+1].name() {
		host = st[i+1].text
		i += 2
	}
	if !isToken(name, 80) || !isToken(host, 255) {
		p.s.warn("mysql.sql names a user that is not valid; it is ignored")
		return nil, i, false
	}
	return p.user(name, host), i, true
}

// auth reads an IDENTIFIED clause at st[i], if there is one, and returns
// the index after it.
func (p *grantParser) auth(u *DatabaseUser, st []token, i int) int {
	if i >= len(st) || !st[i].is("IDENTIFIED") {
		return i
	}
	i++
	switch {
	case i+2 < len(st) && st[i].is("BY") && st[i+1].is("PASSWORD") && st[i+2].kind == tokString:
		u.PasswordScheme = HashScheme(st[i+2].text)
		p.keep(u, st[i+2])
		return i + 3
	case i+1 < len(st) && st[i].is("BY") && st[i+1].kind == tokString:
		u.PasswordScheme = "plaintext"
		p.keep(u, st[i+1])
		return i + 2
	case i+1 < len(st) && (st[i].is("WITH") || st[i].is("VIA")) && st[i+1].name(): // VIA is MariaDB's
		u.PasswordScheme = pluginScheme(st[i+1].text)
		i += 2
		if i+1 < len(st) && (st[i].is("AS") || st[i].is("USING") || st[i].is("BY")) {
			if st[i].is("BY") {
				u.PasswordScheme = "plaintext"
			}
			p.keep(u, st[i+1])
			i += 2
		}
		return i
	}
	return i
}

// maxSecret is longer than any hash.
const maxSecret = 512

// keep notes a user's hash or password for an import (Contents), which may be
// written as a string or as a number such as 0x2441.
func (p *grantParser) keep(u *DatabaseUser, t token) {
	secret := []byte(t.text)
	if hexed, ok := strings.CutPrefix(t.text, "0x"); ok && t.kind == tokWord {
		b, err := hex.DecodeString(hexed)
		if err != nil {
			return
		}
		secret = b
	}
	if len(secret) <= maxSecret {
		p.s.secrets[u.Name+"\x00"+u.Host] = secret
	}
}

func pluginScheme(plugin string) string {
	switch strings.ToLower(plugin) {
	case "mysql_native_password":
		return "mysql-native"
	case "caching_sha2_password":
		return "caching-sha2"
	case "sha256_password":
		return "sha256-password"
	case "auth_socket", "unix_socket":
		return "socket"
	default:
		return "unknown"
	}
}

// userStatement reads the users of CREATE USER and ALTER USER.
func (p *grantParser) userStatement(st []token) {
	i := 0
	if i+2 < len(st) && st[i].is("IF") && (st[i+1].is("NOT") && st[i+2].is("EXISTS")) {
		i += 3
	} else if i+1 < len(st) && st[i].is("IF") && st[i+1].is("EXISTS") {
		i += 2
	}
	for {
		u, j, ok := p.userSpec(st, i)
		if !ok {
			return
		}
		i = p.auth(u, st, j)
		if i >= len(st) || !st[i].punct(",") {
			return
		}
		i++
	}
}

// grant reads GRANT privileges ON db.* TO user [IDENTIFIED ...], ...
func (p *grantParser) grant(st []token) {
	on := slices.IndexFunc(st, func(t token) bool { return t.is("ON") })
	to := slices.IndexFunc(st, func(t token) bool { return t.is("TO") })
	if on < 0 || to < on {
		p.s.warn("mysql.sql grants a role or a proxy; it is not imported")
		return
	}
	privs, columns := privileges(st[1:on])
	target := st[on+1 : to]
	if len(target) > 0 && (target[0].is("TABLE") || target[0].is("FUNCTION") || target[0].is("PROCEDURE")) {
		if !target[0].is("TABLE") {
			p.s.warn("mysql.sql grants on a routine; it is not imported")
			return
		}
		target = target[1:]
	}
	if len(target) != 3 || !target[1].punct(".") || !target[0].name() && !target[0].punct("*") {
		p.s.warn("mysql.sql has a grant whose target cannot be read; it is ignored")
		return
	}
	db, table := target[0], target[2]

	i := to + 1
	for {
		u, j, ok := p.userSpec(st, i)
		if !ok {
			return
		}
		i = p.auth(u, st, j)
		switch {
		case db.punct("*"):
			if !slices.Equal(privs, []string{"USAGE"}) {
				p.s.warn("mysql.sql gives %s global privileges; they are not imported", u.Name)
			}
		case !table.punct("*") || columns:
			p.s.warn("mysql.sql gives %s privileges on a table or column; they are not imported", u.Name)
		default:
			p.add(u, db.text, privs)
		}
		if i >= len(st) || !st[i].punct(",") {
			return
		}
		i++
	}
}

func (p *grantParser) add(u *DatabaseUser, raw string, privs []string) {
	name, pattern := grantDatabase(raw)
	if pattern || !isToken(name, 128) {
		p.s.warn("mysql.sql gives %s privileges on the pattern %q; they are not imported", u.Name, clip(raw, 128))
		return
	}
	if !p.dumps[name] {
		p.s.warn("mysql.sql gives %s privileges on %s, which has no dump in the archive", u.Name, name)
	}
	for k, g := range u.Grants {
		if g.Database == name {
			merged := append(slices.Clone(g.Privileges), privs...)
			slices.Sort(merged)
			u.Grants[k].Privileges = slices.Compact(merged)
			return
		}
	}
	u.Grants = append(u.Grants, Grant{Database: name, Privileges: privs})
}

// privileges reads the privilege list of a GRANT. It reports whether any
// privilege is limited to columns.
func privileges(toks []token) ([]string, bool) {
	var out []string
	var words []string
	columns, depth := false, 0
	flush := func() {
		if len(words) > 0 {
			p := strings.ToUpper(strings.Join(words, " "))
			if p == "ALL PRIVILEGES" {
				p = "ALL"
			}
			out = append(out, p)
			words = nil
		}
	}
	for _, t := range toks {
		switch {
		case t.punct("("):
			depth++
			columns = true
		case t.punct(")"):
			depth--
		case depth > 0:
		case t.punct(","):
			flush()
		case t.kind == tokWord:
			words = append(words, t.text)
		}
	}
	flush()
	slices.Sort(out)
	return slices.Compact(out), columns
}

// grantDatabase reads the database name of a grant. In a grant, _ and %
// are wildcards unless escaped with a backslash. cPanel escapes them, so an
// unescaped _ is taken as itself; an unescaped % makes a pattern, which is
// not imported.
func grantDatabase(raw string) (name string, pattern bool) {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c == '\\' && i+1 < len(raw):
			i++
			b.WriteByte(raw[i])
		case c == '%':
			pattern = true
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), pattern
}

// String describes a token, for tests.
func (t token) String() string { return fmt.Sprintf("%d:%s", t.kind, t.text) }
