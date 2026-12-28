// SPDX-License-Identifier: AGPL-3.0-only

package form

import (
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Shape says what kind of thing v is. It returns v itself only if that is on
// the list of words, one digit, or a name that cPanel gives to a version of
// PHP.
func (d *Data) Shape(v string) string {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return "empty"
	case words[v] || phpName.MatchString(v):
		return v
	case !utf8.ValidString(v):
		return "bytes that are no text"
	case digits.MatchString(v):
		if len(v) == 1 {
			return v
		}
		return fmt.Sprintf("number of %d digits", len(v))
	case d.user != "" && v == d.user:
		return "(user)"
	case path.IsAbs(v):
		return d.pathShape(v)
	case strings.Contains(v, "@") && address.MatchString(v):
		return "address"
	}
	if a, err := netip.ParseAddr(v); err == nil {
		if a.Is4() {
			return "IPv4 address"
		}
		return "IPv6 address"
	}
	if Domain(v) {
		return "domain"
	}
	if s := HashShape(v); s != "" {
		return s
	}
	switch {
	case uuid.MatchString(v):
		return "UUID"
	case number.MatchString(v):
		_, after, _ := strings.Cut(strings.TrimLeft(v, "+-"), ".")
		return fmt.Sprintf("number with %d decimals", len(after))
	case dateTime.MatchString(v):
		return "date and time"
	case date.MatchString(v):
		return "date"
	case strings.HasPrefix(v, "https://"), strings.HasPrefix(v, "http://"):
		return "URL"
	case strings.HasPrefix(v, "-----BEGIN "):
		return "PEM"
	case serialized.MatchString(v):
		return "written by serialize()"
	case v[0] == '{' && v[len(v)-1] == '}', v[0] == '[' && v[len(v)-1] == ']':
		return "JSON"
	case d.user != "" && strings.HasPrefix(v, d.user+"_"):
		return "(user)_..."
	}
	n := len(strings.Fields(v))
	if n > 1 && !slices.ContainsFunc(strings.Fields(v), func(w string) bool { return !Domain(w) }) {
		return "domains, " + strings.TrimSuffix(strings.TrimPrefix(Length(n), "word of "), " letters")
	}
	if n == 1 {
		if hexadecimal.MatchString(v) {
			return "code, hexadecimal, " + strings.Replace(Length(len(v)), "word of ", "", 1)
		}
		if base64.MatchString(v) {
			return "code, base64, " + strings.Replace(Length(len(v)), "word of ", "", 1)
		}
		return Length(utf8.RuneCountInString(v))
	}
	return "text, " + strings.Replace(strings.TrimPrefix(Length(n), "word of "), "letters", "words", 1)
}

var (
	uuid        = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	digits      = regexp.MustCompile(`^[0-9]+$`)
	number      = regexp.MustCompile(`^[+-]?[0-9]+\.[0-9]{1,8}$`)
	date        = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	dateTime    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[ T][0-9]{2}:[0-9]{2}(:[0-9]{2})?`)
	address     = regexp.MustCompile(`^[^\s@"'<>(),:;\\]{1,64}@[A-Za-z0-9.-]{3,253}$`)
	serialized  = regexp.MustCompile(`^(a|O):[0-9]+:`)
	hexadecimal = regexp.MustCompile(`^[0-9a-fA-F]{16,}$`)
	base64      = regexp.MustCompile(`^[A-Za-z0-9+/_-]{24,}={0,2}$`)
	// cPanel and CloudLinux name their packages of PHP like this, in fields
	// and in the handlers of .htaccess.
	phpName = regexp.MustCompile(`^(application/x-httpd-)?(ea|alt)-php[0-9]{2}(___lsphp)?$`)
	label   = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)
	ending  = regexp.MustCompile(`^([a-z]{2,63}|xn--[a-z0-9-]{1,59})$`)
	version = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,5}){1,4}$`)
)

// extensions are the endings of files. They could be endings of domains, too,
// which is how quota.json would otherwise be read.
var extensions = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`bak cache cfg conf create crt csv data db err gz html inc ini json key lock log lst new
		old pem php pid sql sqlite storable tar tmp txt xml yaml yml zip`) {
		out[w] = true
	}
	return out
}()

// Extension returns the ending of a file's name, such as .json, or "" if it is
// none that we know: it could be the end of a domain, or of a name.
func Extension(file string) string {
	if e := strings.ToLower(path.Ext(file)); len(e) > 1 && extensions[e[1:]] {
		return e
	}
	return ""
}

// Domain reports whether v looks like a host name with an ending. An
// underscore may stand in it, as cPanel writes _wildcard_ for *.
func Domain(v string) bool {
	v = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(v), "*."), ".")
	labels := strings.Split(v, ".")
	if len(v) > 253 || len(labels) < 2 || !ending.MatchString(labels[len(labels)-1]) || extensions[labels[len(labels)-1]] {
		return false
	}
	for _, l := range labels {
		if !label.MatchString(l) {
			return false
		}
	}
	return true
}

// Version returns v if it is the number of a version, else its shape. An IP
// address can look the same, so this is only for places where a version
// stands.
func (d *Data) Version(v string) string {
	if v = strings.TrimSpace(v); version.MatchString(v) {
		return "version " + v
	}
	return d.Shape(v)
}

func (d *Data) pathShape(v string) string {
	if words[v] {
		return v
	}
	if d.home != "" && (v == d.home || strings.HasPrefix(v, d.home+"/")) {
		return "path in the home"
	}
	for _, p := range []string{"/usr/", "/etc/", "/var/", "/opt/", "/tmp/", "/bin/", "/sbin/", "/dev/", "/home/"} {
		if strings.HasPrefix(v, p) {
			return "path in " + strings.TrimSuffix(p, "/")
		}
	}
	return "path elsewhere"
}

// HashShape names the kind of a password's hash, or returns "" if v is none.
// Thirteen letters and digits could be the oldest kind, or a word: Hash
// says so where a hash is expected.
func HashShape(v string) string {
	locked := ""
	if t := strings.TrimLeft(v, "!"); t != v && t != "" {
		v, locked = t, ", locked"
	}
	for _, h := range []struct{ start, name string }{
		{"$6$", "sha512-crypt"},
		{"$5$", "sha256-crypt"},
		{"$1$", "md5-crypt"},
		{"$y$", "yescrypt"},
		{"$apr1$", "apr1"},
		{"$2a$", "bcrypt 2a"},
		{"$2b$", "bcrypt 2b"},
		{"$2y$", "bcrypt 2y"},
		{"$A$", "caching-sha2"},
		{"$argon2id$", "argon2id"},
		{"$argon2i$", "argon2i"},
		{"{SHA512-CRYPT}", "{SHA512-CRYPT}"},
		{"{BLF-CRYPT}", "{BLF-CRYPT}"},
	} {
		if strings.HasPrefix(v, h.start) {
			return "hash, " + h.name + locked
		}
	}
	if len(v) == 41 && v[0] == '*' && hexadecimal.MatchString(v[1:]) {
		return "hash, mysql-native" + locked
	}
	return ""
}

// Hash says what stands where a password's hash is expected. It never says
// how long something is that is no hash: that could be a password.
func Hash(v string) string {
	v = strings.TrimSpace(v)
	switch s := HashShape(v); {
	case v == "":
		return "empty"
	case s != "":
		return s
	case strings.Trim(v, "!*x") == "":
		return "no password"
	case oldHash.MatchString(v):
		return "hash, des-crypt"
	default:
		return "not a hash that we know"
	}
}

var oldHash = regexp.MustCompile(`^[./0-9A-Za-z]{13}$`)

// Key returns w as a part of a place: itself if it is on the list, its kind if
// it is a domain, a number or the like, and otherwise marked, so that the
// report can decide.
func (d *Data) Key(w string) string {
	w = strings.TrimSpace(w)
	switch {
	case w == "":
		return "(empty)"
	case words[w]:
		return w
	case d.user != "" && w == d.user:
		return "(user)"
	case !plain(w):
		return "(not a word)"
	case digits.MatchString(w):
		return "(number)"
	}
	// DNS1, DNS2 and so on.
	if t := strings.TrimRight(w, "0123456789"); t != w && words[t] {
		return t + "(number)"
	}
	for _, end := range []string{"_SSL", ".part"} {
		if t, ok := strings.CutSuffix(w, end); ok && t != "" {
			return d.Key(t) + end
		}
	}
	if i := strings.LastIndexByte(w, '.'); i > 0 && extensions[strings.ToLower(w[i+1:])] {
		return d.Key(w[:i]) + strings.ToLower(w[i:])
	}
	if d.user != "" && strings.HasPrefix(w, d.user+"_") {
		return "(user)_(name)"
	}
	switch s := d.Shape(w); {
	case s == "address", s == "domain", s == "IPv4 address", s == "IPv6 address":
		return "(" + s + ")"
	case strings.HasPrefix(s, "hash"), strings.HasPrefix(s, "code"), strings.HasPrefix(s, "date"), strings.HasPrefix(s, "path"),
		strings.HasPrefix(s, "number"), s == w:
		return "(" + s + ")"
	}
	if len(w) > 64 {
		return "(a long word)"
	}
	d.unknown[w] = true
	return unknownFrom + w + unknownTo
}

// plain reports whether w can be printed as it is.
func plain(w string) bool {
	return utf8.ValidString(w) && !strings.ContainsFunc(w, func(r rune) bool { return !unicode.IsPrint(r) || r == '"' })
}
