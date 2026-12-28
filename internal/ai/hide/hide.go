// SPDX-License-Identifier: AGPL-3.0-only

// Package hide takes out of a text what a provider of language models should not get
// (ADR-0042, decisions 6 and 7): secrets, for good, and who people are, until the answer is
// back.
//
// It goes by how things look, so it takes out too much now and then, and can miss a secret
// that looks like an ordinary word. What is never to leave a server must not be asked for in
// the first place: the assistant has no way to files, mail or the contents of databases.
package hide

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Secret is what is there instead of a secret.
const Secret = "[secret]"

// Hider hides in one conversation, in which the same person has the same name throughout.
type Hider struct {
	people bool
	known  []string
	called []string // what people are called, the longest first

	mu     sync.Mutex
	names  map[string]string // by whom they are for
	behind map[string]string // the other way round
	count  map[string]int
}

// New returns a Hider. known are secrets that are known as such, and people says whether it
// hides email addresses and public IP addresses, too.
func New(people bool, known ...string) *Hider {
	known = slices.DeleteFunc(slices.Clone(known), func(s string) bool { return len(s) < 6 })
	return &Hider{people: people, known: known, names: map[string]string{}, behind: map[string]string{}, count: map[string]int{}}
}

// Names has h hide what these people are called, too, if it hides people: their whole names, and
// each word of them. It is to be called before anything is hidden.
func (h *Hider) Names(people ...string) {
	for _, p := range people {
		words := strings.Fields(p)
		for _, n := range append(words, strings.Join(words, " ")) {
			// Shorter ones are words of many languages.
			if utf8.RuneCountInString(n) >= 3 && !slices.Contains(h.called, n) {
				h.called = append(h.called, n)
			}
		}
	}
	slices.SortStableFunc(h.called, func(a, b string) int { return len(b) - len(a) })
}

// replaceWord replaces a word, where it is one of its own.
func replaceWord(s, word, with string) string {
	var b strings.Builder
	partOfWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	last := rune(' ')
	for {
		i := strings.Index(s, word)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		if i > 0 {
			last, _ = utf8.DecodeLastRuneInString(s[:i])
		}
		b.WriteString(s[:i])
		s = s[i+len(word):]
		if next, _ := utf8.DecodeRuneInString(s); partOfWord(last) || s != "" && partOfWord(next) {
			b.WriteString(word)
		} else {
			b.WriteString(with)
		}
		last, _ = utf8.DecodeLastRuneInString(word)
	}
}

const (
	// secretly is how things are called that are secret.
	//nolint:gosec // words like password, and none of them
	secretly = `[a-z0-9_.-]*(?:passw(?:or)?d|passphrase|pwd|secret|token|api_?key|apikey|access_?key|private_?key|auth_?key|encryption_?key|app_?key|logged_in_key|nonce|credential|signature|salt|session_?id|sess_?id|phpsessid|dsn)s?[a-z0-9_.-]*`
	// quoted is a value, with quotes or without.
	quoted = `(\\?"(?:[^"\\]|\\[^"])*\\?"|'[^']*'|[^\s"'&,;<>(){}\[\]]+)`
)

var (
	privateKey = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|\z)`)
	// credentials in headers, whatever writes them down.
	header = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization|(?:set-)?cookie|x-api-key|x-auth-token|x-csrf-token)(\\?["']?\s*(?:[:=]|=>)\s*)(\\?["']?)[^"'\r\n\\]+`)
	scheme = regexp.MustCompile(`(?i)\b(bearer|basic|digest)\s+[A-Za-z0-9._~+/=-]{8,}`)
	// https://user:password@host
	userinfo = regexp.MustCompile(`([a-z][a-z0-9+.-]*://[^\s/:@"']*):[^\s/@"']+@`)
	// password = x, "db_password": "x", ?token=x
	named = regexp.MustCompile(`(?i)(` + secretly + `)` + `(\\?["']?\s*(?:=>|[:=])\s*)` + quoted)
	// define('DB_PASSWORD', 'x'), and {"name": "DB_PASSWORD", "value": "x"}
	defined = regexp.MustCompile(`(?i)(define\(\s*["']` + secretly + `["']|\\?"(?:name|key)\\?"\s*:\s*\\?"` + secretly + `\\?")(\s*,\s*(?:\\?"value\\?"\s*:\s*)?)` + quoted)
	// -p'x' of a database's client, and --password x
	flag = regexp.MustCompile(`(?i)(--(?:password|pass|token|secret|api-key)[= ])(?:'[^']*'|"[^"]*"|\S+)`)
	// keys that say what they are.
	marked = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|[rs]k_(?:live|test)_[A-Za-z0-9]{10,}|whsec_[A-Za-z0-9+/=]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[abeprs]-[A-Za-z0-9-]{10,}|A(?:KIA|SIA)[A-Z0-9]{16}|AIza[A-Za-z0-9_-]{30,}|SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}|hf_[A-Za-z0-9]{20,}|ikp_[A-Za-z0-9]{20,}|npm_[A-Za-z0-9]{30,}|pypi-[A-Za-z0-9_-]{30,}|dop_v1_[a-f0-9]{40,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*)?)`)
	// hashes of passwords
	crypt = regexp.MustCompile(`\$(?:2[abxy]|1|5|6|7|y|gy|argon2(?:id?|d)|P|H|wp|scrypt|pbkdf2[a-z0-9-]*)\$[./A-Za-z0-9$=,+-]{12,}|\*[0-9A-F]{40}\b|SCRAM-SHA-256\$\S+`)
	long  = regexp.MustCompile(`[A-Za-z0-9+_=-]{20,}`)
	uuid  = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

	email = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._%+-]*(?:@|%40)[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)+`)
	ipv4  = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	ipv6  = regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,7}(?:\d{1,3}(?:\.\d{1,3}){3}|[0-9a-f]{0,4})`)

	name = regexp.MustCompile(`\[(?:email|address|person)-\d+\]`)
)

// Text returns s without what is to be hidden. The same text becomes the same each time.
func (h *Hider) Text(s string) string {
	for _, k := range h.known {
		s = strings.ReplaceAll(s, k, Secret)
	}
	s = privateKey.ReplaceAllString(s, Secret)
	s = header.ReplaceAllString(s, "${1}${2}${3}"+Secret)
	s = scheme.ReplaceAllString(s, "$1 "+Secret)
	s = userinfo.ReplaceAllString(s, "$1:"+Secret+"@")
	s = flag.ReplaceAllString(s, "${1}"+Secret)
	for _, r := range []*regexp.Regexp{named, defined} {
		s = r.ReplaceAllStringFunc(s, func(m string) string {
			p := r.FindStringSubmatch(m)
			return p[1] + p[2] + value(p[2], p[3])
		})
	}
	s = marked.ReplaceAllString(s, Secret)
	s = crypt.ReplaceAllString(s, Secret)
	s = long.ReplaceAllStringFunc(s, func(m string) string {
		if random(m) {
			return Secret
		}
		return m
	})
	if !h.people {
		return s
	}
	s = email.ReplaceAllStringFunc(s, func(m string) string {
		return h.name("email", strings.ToLower(strings.Replace(m, "%40", "@", 1)), m)
	})
	for _, n := range h.called {
		if strings.Contains(s, n) {
			s = replaceWord(s, n, h.name("person", "person "+n, n))
		}
	}
	address := func(m string) string {
		// One before or after it belongs to the text, as in "from 2001:db8::1: refused".
		cut := strings.TrimSuffix(m, ":")
		if strings.HasSuffix(m, "::") {
			cut = m
		}
		a, err := netip.ParseAddr(cut)
		if err != nil || !public(a) {
			return m
		}
		who := a.Unmap().String()
		return h.name("address", who, who) + m[len(cut):]
	}
	s = ipv6.ReplaceAllStringFunc(s, address)
	return ipv4.ReplaceAllStringFunc(s, address)
}

// value hides the value of something that is named like a secret, but for those that cannot
// be one: yes, no, small numbers, and nothing.
func value(between, v string) string {
	quote, inner := "", v
	for _, q := range []string{`\"`, `"`, `'`} {
		if strings.HasPrefix(v, q) {
			quote, inner = q, strings.TrimSuffix(strings.TrimPrefix(v, q), q)
			break
		}
	}
	switch strings.ToLower(inner) {
	case "", "true", "false", "null", "none", "yes", "no", "on", "off", "{", "[", "[]", "{}", Secret:
		return v
	}
	if len(inner) < 5 && strings.Trim(inner, "0123456789.") == "" {
		return v
	}
	if quote == "" && strings.TrimSpace(between) != "=" && !strings.ContainsAny(inner, "0123456789") && len(inner) < 12 {
		return v // "password: wrong" of a sentence
	}
	return quote + Secret + quote
}

// random says whether a long word looks as if it had been drawn, and not written.
func random(s string) bool {
	if uuid.MatchString(s) {
		return false // Innkeeper's own names for things
	}
	s = strings.Trim(s, "=-_")
	var lower, upper, digit, hex, changes int
	last := 0
	for _, r := range s {
		kind := 0
		switch {
		case r >= '0' && r <= '9':
			digit++
			kind = 1
		case r >= 'a' && r <= 'z':
			lower++
			kind = 2
		case r >= 'A' && r <= 'Z':
			upper++
			kind = 3
		}
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' {
			hex++
		}
		if kind != 0 && last != 0 && kind != last {
			changes++
		}
		if kind != 0 {
			last = kind
		}
	}
	letters := lower + upper
	if hex == len(s) {
		return len(s) >= 32 && digit > 0 && letters > 0
	}
	// Words change from letters to digits seldom, and drawn ones all the time.
	return digit > 0 && letters > 0 && changes >= len(s)/5
}

func public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate()
}

// name returns the name for somebody.
func (h *Hider) name(kind, who, as string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n, ok := h.names[who]; ok {
		return n
	}
	h.count[kind]++
	n := fmt.Sprintf("[%s-%d]", kind, h.count[kind])
	h.names[who], h.behind[n] = n, as
	return n
}

// Back puts back in who is behind the names in s.
func (h *Hider) Back(s string) string { return h.back(s, func(who string) string { return who }) }

// BackInJSON does so in JSON, where they stand in texts. People choose what they are called, and
// could end the text and begin another one.
func (h *Hider) BackInJSON(s string) string {
	return h.back(s, func(who string) string {
		b, err := json.Marshal(who)
		if err != nil {
			return ""
		}
		return string(b[1 : len(b)-1])
	})
}

func (h *Hider) back(s string, as func(string) string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return name.ReplaceAllStringFunc(s, func(n string) string {
		if who, ok := h.behind[n]; ok {
			return as(who)
		}
		return n
	})
}

// longestName is how much of a text may be the beginning of a name.
const longestName = len("[address-1000000]")

// Writer puts back in who is behind the names of a text that comes in pieces.
type Writer struct {
	hider *Hider
	to    func(string)
	held  string
}

// Writer returns one that writes to a function.
func (h *Hider) Writer(to func(string)) *Writer { return &Writer{hider: h, to: to} }

// Write takes a piece. The beginning of a name waits for the rest of it.
func (w *Writer) Write(s string) {
	s = w.held + s
	w.held = ""
	if i := strings.LastIndexByte(s, '['); i >= 0 && len(s)-i < longestName && !strings.Contains(s[i:], "]") {
		s, w.held = s[:i], s[i:]
	}
	if s != "" {
		w.to(w.hider.Back(s))
	}
}

// End writes what waits.
func (w *Writer) End() {
	if w.held != "" {
		w.to(w.held)
		w.held = ""
	}
}
