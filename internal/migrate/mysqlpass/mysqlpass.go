// SPDX-License-Identifier: AGPL-3.0-only

// Package mysqlpass finds the password of a database user from another server
// (ADR-0060, decision 11). MySQL 8 keeps passwords as hashes that MariaDB does
// not know. But a site has its own password in its settings files, in the open.
// So the texts in the files that name the user are tested against the hash, on
// the server that they are on: none of them leaves it.
package mysqlpass

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// Hash is a password's hash as MySQL 8 has it.
type Hash struct {
	salt   []byte
	digest []byte
}

// saltLen is how many bytes MySQL takes; crypt(3) takes 16 at most.
const saltLen = 20

const digestLen = 43

// ParseHash reads the hash of the plugins caching_sha2_password, as in
// $A$005$SALTDIGEST, and sha256_password, as in $5$SALT$DIGEST. The salt has any
// bytes but NUL and $.
func ParseHash(s string) (*Hash, error) {
	bad := errors.New("not a hash of MySQL 8 with its usual 5000 rounds")
	if rest, ok := strings.CutPrefix(s, "$A$005$"); ok {
		if len(rest) != saltLen+digestLen {
			return nil, bad
		}
		return &Hash{salt: []byte(rest[:saltLen]), digest: []byte(rest[saltLen:])}, nil
	}
	if rest, ok := strings.CutPrefix(s, "$5$"); ok {
		if len(rest) != saltLen+1+digestLen || rest[saltLen] != '$' {
			return nil, bad
		}
		return &Hash{salt: []byte(rest[:saltLen]), digest: []byte(rest[saltLen+1:])}, nil
	}
	return nil, bad
}

// Make returns the hash of a password as caching_sha2_password keeps it, for
// tests. The salt has 20 bytes.
func Make(password, salt string) string {
	return "$A$005$" + salt + string(crypt([]byte(password), []byte(salt)))
}

// Is reports whether a password has the hash. It takes some milliseconds.
func (h *Hash) Is(password string) bool {
	return subtle.ConstantTimeCompare(crypt([]byte(password), h.salt), h.digest) == 1
}

const rounds = 5000

// crypt is Ulrich Drepper's SHA-crypt with SHA-256 and 5000 rounds, without the
// text before the digest.
func crypt(password, salt []byte) []byte {
	// repeat writes n bytes of a digest that is repeated.
	repeat := func(sum []byte, n int) []byte {
		return bytes.Repeat(sum, n/len(sum)+1)[:n]
	}
	b := sha256.Sum256(bytes.Join([][]byte{password, salt, password}, nil))
	a := sha256.New()
	a.Write(password)
	a.Write(salt)
	a.Write(repeat(b[:], len(password)))
	for n := len(password); n > 0; n >>= 1 {
		if n&1 == 1 {
			a.Write(b[:])
		} else {
			a.Write(password)
		}
	}
	sum := a.Sum(nil)
	dp, ds := sha256.New(), sha256.New()
	for range password {
		dp.Write(password)
	}
	for range 16 + int(sum[0]) {
		ds.Write(salt)
	}
	p, s := repeat(dp.Sum(nil), len(password)), repeat(ds.Sum(nil), len(salt))
	c := sha256.New()
	for i := range rounds {
		c.Reset()
		if i&1 == 1 {
			c.Write(p)
		} else {
			c.Write(sum)
		}
		if i%3 != 0 {
			c.Write(s)
		}
		if i%7 != 0 {
			c.Write(p)
		}
		if i&1 == 1 {
			c.Write(sum)
		} else {
			c.Write(p)
		}
		sum = c.Sum(sum[:0])
	}
	const alphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	out := make([]byte, 0, digestLen)
	put := func(x, y, z byte, n int) {
		for v := uint(x)<<16 | uint(y)<<8 | uint(z); n > 0; n-- {
			out = append(out, alphabet[v&0x3f])
			v >>= 6
		}
	}
	for i, j, k := 0, 10, 20; i < 30; i, j, k = k+1, i+1, j+1 {
		put(sum[i], sum[j], sum[k], 4)
		if len(out) == 40 {
			break
		}
	}
	put(0, sum[31], sum[30], 3)
	return out
}

// maxPassword is the longest password that a settings file has.
const maxPassword = 128

// maxCandidates bounds the texts of one file.
const maxCandidates = 300

// value finds texts in quotes, and what comes after = or : in a line, or between
// tags.
var (
	singleRE = regexp.MustCompile(`'((?:[^'\\\n]|\\.){1,200})'`)
	doubleRE = regexp.MustCompile(`"((?:[^"\\\n]|\\.){1,200})"`)
	valueRE  = regexp.MustCompile(`(?m)[=:>][ \t]*([^\s'"<][^\r\n<]{0,199})`)
	urlRE    = regexp.MustCompile(`[a-z0-9+]{2,20}://[^\s'"<>/@]{1,200}@`)
)

// Candidates returns the texts in a settings file that may be the password of a
// user, those next to the user's name first. It returns none if the file does
// not name the user.
func Candidates(file []byte, user string) []string {
	at := bytes.Index(file, []byte(user))
	if at < 0 || user == "" {
		return nil
	}
	type found struct {
		text string
		far  int
	}
	var all []found
	seen := map[string]bool{user: true, "": true}
	add := func(text string, pos int) {
		if len(text) > maxPassword || seen[text] {
			return
		}
		seen[text] = true
		all = append(all, found{text, max(pos-at, at-pos)})
	}
	for _, re := range []*regexp.Regexp{singleRE, doubleRE, valueRE} {
		for _, m := range re.FindAllSubmatchIndex(file, 20*maxCandidates) {
			raw := string(file[m[2]:m[3]])
			add(raw, m[2])
			if strings.Contains(raw, `\`) {
				add(unescape(raw), m[2])
			}
			if re == valueRE { // with a comma, a semicolon or a comment after it
				add(strings.TrimRight(raw, " \t,;"), m[2])
				if v, _, ok := strings.Cut(raw, " #"); ok {
					add(strings.TrimRight(v, " \t"), m[2])
					add(strings.TrimRight(v, " \t,;"), m[2])
				}
			}
			if strings.Contains(raw, "&") {
				add(entities.Replace(raw), m[2])
			}
		}
	}
	for _, m := range urlRE.FindAllIndex(file, maxCandidates) {
		if u, err := url.Parse(string(file[m[0]:m[1]]) + "host"); err == nil && u.User != nil {
			if p, ok := u.User.Password(); ok {
				add(p, m[0])
			}
		}
	}
	// The nearest first: a file may have many texts.
	out := make([]string, 0, min(len(all), maxCandidates))
	for i := 1; i < len(all); i++ {
		for k := i; k > 0 && all[k].far < all[k-1].far; k-- {
			all[k], all[k-1] = all[k-1], all[k]
		}
	}
	for _, f := range all[:min(len(all), maxCandidates)] {
		out = append(out, f.text)
	}
	return out
}

var entities = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&#039;", "'")

// unescape takes the backslashes away that escape the character after them.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Settings reports whether a file may be one with a site's settings, by its
// path.
func Settings(name string) bool {
	base := strings.ToLower(name[strings.LastIndexByte(name, '/')+1:])
	if strings.HasPrefix(base, ".env") || base == ".my.cnf" {
		return true
	}
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 {
		return false
	}
	switch base[dot+1:] {
	case "php", "inc", "ini", "json", "yml", "yaml", "xml", "conf", "config", "cnf", "cfg", "properties", "py", "rb", "js", "cjs", "mjs", "ts", "pl", "cgi", "toml", "phtml", "neon", "env", "sh":
		return true
	}
	return false
}
