// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"bytes"
	"strings"
)

// kind is what a token of a PHP file is.
type kind uint8

const (
	word     kind = iota // a name or number, in small letters
	variable             // with its $
	text                 // a string whose value is known
	mixed                // a string with something in it that PHP fills in
	mark                 // one character
	backtick             // a command for the shell
)

// token is a piece of a PHP file, without comments and spaces.
type token struct {
	kind kind
	s    string
	// parts is how many pieces a string was put together from, and escaped how many of its
	// characters were written as numbers.
	parts, escaped int
}

func (t token) is(c string) bool { return t.kind == mark && t.s == c }

// maxTokens is more than any file has that a person wrote.
const maxTokens = 2_000_000

// maxJoined is up to which length pieces are put together: names are what matters.
const maxJoined = 4 << 10

// read takes the PHP in a file apart, as PHP itself would, and puts strings together that
// were cut into pieces. What stands outside of PHP's tags is left out.
func read(src []byte) []token {
	r := reader{src: src}
	for r.at < len(src) && len(r.out) < maxTokens {
		if !r.open() {
			break
		}
		r.php()
	}
	return r.out
}

type reader struct {
	src []byte
	at  int
	out []token
}

// open goes on after the next opening tag.
func (r *reader) open() bool {
	for {
		i := bytes.Index(r.src[r.at:], []byte("<?"))
		if i < 0 {
			r.at = len(r.src)
			return false
		}
		r.at += i + 2
		rest := r.src[r.at:min(len(r.src), r.at+4)]
		switch {
		case len(rest) >= 3 && strings.EqualFold(string(rest[:3]), "php"):
			r.at += 3
			return true
		case len(rest) >= 1 && rest[0] == '=':
			r.at++
			return true
		case len(rest) >= 1 && (rest[0] <= ' '):
			return true
		}
	}
}

func isLetter(c byte) bool {
	return c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c >= 0x80
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func (r *reader) name() string {
	from := r.at
	for r.at < len(r.src) && (isLetter(r.src[r.at]) || isDigit(r.src[r.at])) {
		r.at++
	}
	return string(r.src[from:r.at])
}

// php reads until the closing tag.
func (r *reader) php() {
	src := r.src
	for r.at < len(src) && len(r.out) < maxTokens {
		c := src[r.at]
		next := byte(0)
		if r.at+1 < len(src) {
			next = src[r.at+1]
		}
		switch {
		case c <= ' ':
			r.at++
		case c == '?' && next == '>':
			r.at += 2
			r.add(token{kind: mark, s: ";"})
			return
		case c == '#' && next == '[': // an attribute
			r.at += 2
			r.add(token{kind: mark, s: "["})
		case c == '#', c == '/' && next == '/':
			for r.at < len(src) && src[r.at] != '\n' && src[r.at] != '\r' && !bytes.HasPrefix(src[r.at:], []byte("?>")) {
				r.at++
			}
		case c == '/' && next == '*':
			end := bytes.Index(src[r.at+2:], []byte("*/"))
			if end < 0 {
				r.at = len(src)
				return
			}
			r.at += end + 4
		case c == '$' && isLetter(next):
			r.at++
			r.add(token{kind: variable, s: "$" + r.name()})
		case isLetter(c), isDigit(c):
			r.add(token{kind: word, s: strings.ToLower(r.name())})
		case c == '\\' && isLetter(next): // \eval is eval
			r.at++
		case c == '\'':
			r.single()
		case c == '"':
			r.at++
			r.double('"', text, mixed)
		case c == '`':
			r.at++
			r.double('`', backtick, backtick)
		case c == '<' && bytes.HasPrefix(src[r.at:], []byte("<<<")):
			r.heredoc()
		default:
			r.at++
			r.add(token{kind: mark, s: string(c)})
		}
	}
}

func (r *reader) single() {
	r.at++
	var b strings.Builder
	for r.at < len(r.src) && r.src[r.at] != '\'' {
		if r.src[r.at] == '\\' && r.at+1 < len(r.src) && (r.src[r.at+1] == '\'' || r.src[r.at+1] == '\\') {
			r.at++
		}
		b.WriteByte(r.src[r.at])
		r.at++
	}
	r.at++
	r.add(token{kind: text, s: b.String(), parts: 1})
}

// double reads a string in which PHP fills things in, up to end. It is one of plain if there
// are none, else one of filled.
func (r *reader) double(end byte, plain, filled kind) {
	var b strings.Builder
	t := token{kind: plain, parts: 1}
	var in []token
	for r.at < len(r.src) && r.src[r.at] != end {
		c := r.src[r.at]
		switch {
		case c == '\\' && r.at+1 < len(r.src):
			r.at++
			t.escaped += r.escape(&b)
			continue
		case c == '$' && r.at+1 < len(r.src) && isLetter(r.src[r.at+1]):
			t.kind = filled
			r.at++
			name := "$" + r.name()
			in = append(in, token{kind: variable, s: name})
			b.WriteString(name)
			continue
		case c == '{' && r.at+1 < len(r.src) && r.src[r.at+1] == '$', c == '$' && r.at+1 < len(r.src) && r.src[r.at+1] == '{':
			t.kind = filled
		}
		b.WriteByte(c)
		r.at++
	}
	r.at++
	t.s = b.String()
	r.add(t)
	// What is filled in follows, so that a look at an argument finds it.
	r.out = append(r.out, in...)
}

// escape reads what follows a backslash, and says 1 if it was a character as a number.
func (r *reader) escape(b *strings.Builder) int {
	c := r.src[r.at]
	number := func(from, most int, base uint) int {
		v, n := uint(0), 0
		for n < most && from+n < len(r.src) {
			d := digit(r.src[from+n])
			if d >= base {
				break
			}
			v, n = v*base+d, n+1
		}
		if n > 0 {
			b.WriteByte(byte(v))
			r.at = from + n
		}
		return n
	}
	switch {
	case c == 'x' || c == 'X':
		if number(r.at+1, 2, 16) > 0 {
			return 1
		}
	case '0' <= c && c <= '7':
		number(r.at, 3, 8)
		return 1
	case c == 'n' || c == 'r' || c == 't':
		b.WriteByte(' ')
		r.at++
		return 0
	case c == '\\' || c == '$' || c == '"' || c == '`':
		b.WriteByte(c)
		r.at++
		return 0
	}
	b.WriteByte('\\')
	return 0
}

func digit(c byte) uint {
	switch {
	case '0' <= c && c <= '9':
		return uint(c - '0')
	case 'a' <= c && c <= 'f':
		return uint(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return uint(c-'A') + 10
	}
	return 99
}

func (r *reader) heredoc() {
	r.at += 3
	for r.at < len(r.src) && (r.src[r.at] == ' ' || r.src[r.at] == '\t') {
		r.at++
	}
	quoted := byte(0)
	if r.at < len(r.src) && (r.src[r.at] == '\'' || r.src[r.at] == '"') {
		quoted = r.src[r.at]
		r.at++
	}
	name := r.name()
	if name == "" {
		r.add(token{kind: mark, s: "<"})
		return
	}
	if quoted != 0 {
		r.at++
	}
	nl := bytes.IndexByte(r.src[min(r.at, len(r.src)):], '\n')
	if nl < 0 {
		r.at = len(r.src)
		return
	}
	r.at += nl
	from := r.at
	// The end is a line that begins with the name.
	for r.at < len(r.src) {
		r.at++ // the line's end
		line := r.src[r.at:]
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
		}
		if after, ok := bytes.CutPrefix(bytes.TrimLeft(line, " \t"), []byte(name)); ok && (len(after) == 0 || !isLetter(after[0]) && !isDigit(after[0])) {
			body := r.src[min(from+1, r.at):r.at]
			r.at += len(line) - len(after)
			if quoted == '\'' {
				r.add(token{kind: text, s: string(body), parts: 1})
				return
			}
			inner := reader{src: body}
			inner.double(0, text, mixed)
			r.out = append(r.out, inner.out...)
			return
		}
		r.at += len(line)
	}
}

// add appends a token, and joins strings: "ba" . "se64" is one, and so is chr(98).
func (r *reader) add(t token) {
	r.out = append(r.out, t)
	n := len(r.out)
	if t.is(")") && n >= 4 && r.out[n-3].is("(") && r.out[n-4] == (token{kind: word, s: "chr"}) && r.out[n-2].kind == word {
		v := 0
		for _, c := range []byte(r.out[n-2].s) {
			if !isDigit(c) || v > 1000 {
				return
			}
			v = v*10 + int(c-'0')
		}
		r.out = append(r.out[:n-4], token{kind: text, s: string([]byte{byte(v)}), parts: 1, escaped: 1})
		n = len(r.out)
	}
	if last := r.out[n-1]; last.kind == text && n >= 3 && r.out[n-2].is(".") && r.out[n-3].kind == text && len(r.out[n-3].s) < maxJoined {
		first := r.out[n-3]
		r.out = append(r.out[:n-3], token{kind: text, s: first.s + last.s, parts: first.parts + last.parts, escaped: first.escaped + last.escaped})
	}
}
