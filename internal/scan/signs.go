// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"bytes"
	"html"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/imitated"
)

// Sign is why a file looks harmful.
type Sign string

// The signs.
const (
	// RunsRequest: it runs what a visitor sends.
	RunsRequest Sign = "runs_request"
	// RunsHidden: it runs code that it first has to decode.
	RunsHidden Sign = "runs_hidden"
	// HidesNames: it hides which functions it calls.
	HidesNames Sign = "hides_names"
	// KnownShell: it calls itself by the name of a well-known back door.
	KnownShell Sign = "known_shell"
	// CodeInPicture: a picture or a font with PHP in it.
	CodeInPicture Sign = "code_in_picture"
	// RunsPictures: settings that let the web server run pictures or other files as PHP.
	RunsPictures Sign = "runs_pictures"
	// FalsePage: it asks for a password or a card under the name of a bank or a well-known firm
	// (ADR-0052, decision 12).
	FalsePage Sign = "false_page"
)

var (
	// runs are the functions that run a text as PHP, or as a command.
	runs = set("eval", "assert", "create_function", "system", "exec", "shell_exec", "passthru", "popen", "proc_open", "pcntl_exec")
	// runsPHP are those of them that run PHP.
	runsPHP  = set("eval", "assert", "create_function")
	includes = set("include", "include_once", "require", "require_once")
	decodes  = set("base64_decode", "gzinflate", "gzuncompress", "gzdecode", "str_rot13", "strrev", "hex2bin", "convert_uudecode", "rawurldecode", "urldecode", "openssl_decrypt", "bzdecompress")
	// cleans make harmless what a visitor sent.
	cleans  = set("escapeshellarg", "escapeshellcmd", "intval", "absint", "in_array", "sanitize_key", "sanitize_file_name")
	request = set("$_GET", "$_POST", "$_REQUEST", "$_COOKIE", "$_FILES")
	// hidden are the names that nobody has a reason to hide.
	hidden = set("eval", "assert", "system", "shell_exec", "passthru", "proc_open", "base64_decode", "gzinflate", "gzuncompress",
		"str_rot13", "create_function", "call_user_func", "file_put_contents", "_get", "_post", "_request", "_cookie", "_files", "_server")
	// shells are names of well-known back doors, as they stand in their files.
	shells   = regexp.MustCompile(`(?i)\b(?:c99shell|r57shell|b374k|IndoXploit|FilesMan|WSO_VERSION|weevely|p0wny@shell|AnonymousFox|ALFA_?TEaM Shell|Mini ?Shell By|Leaf ?PHPMailer)\b`)
	handlers = regexp.MustCompile(`(?im)^\s*(?:(?:AddHandler|AddType)\s+\S*php\S*\s+(.+)|(?:SetHandler|ForceType)\s+\S*php\S*)$`)
	scripts  = regexp.MustCompile(`(?i)^\.?(?:php\d?|phtml|phar|phps)$`)
	openTag  = regexp.MustCompile(`(?i)<\?php`)
	filesFor = regexp.MustCompile(`(?im)^\s*<\s*Files(?:Match)?\s+(.+)>\s*$`)
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

var pictures = set(".jpg", ".jpeg", ".png", ".gif", ".ico", ".webp", ".avif", ".bmp", ".woff", ".woff2", ".ttf", ".eot")

// IsPHP says whether a web server may run a file as PHP, by its name.
func IsPHP(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".php", ".php3", ".php4", ".php5", ".php7", ".php8", ".phtml", ".phar", ".pht", ".inc":
		return true
	}
	return false
}

// runnable says whether a web server runs a file by its name alone.
func runnable(name string) bool { return IsPHP(name) && !strings.EqualFold(path.Ext(name), ".inc") }

// Looked says whether Signs has something to say about files with this name.
func Looked(name string) bool {
	return IsPHP(name) || isPage(name) || pictures[strings.ToLower(path.Ext(name))] || path.Base(name) == ".htaccess"
}

// isPage says whether browsers show a file as a page, by its name.
func isPage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".shtml":
		return true
	}
	return false
}

// asksFor is a field for a password, or for what is on a card or in a letter from the bank.
var asksFor = regexp.MustCompile(`\b(?:type\s*=\s*["']?password\b|autocomplete\s*=\s*["']?(?:cc-number|cc-csc|one-time-code|current-password)\b|name\s*=\s*["']?(?:pin|tan|cvv|cvc|card_?number|kartennummer|kreditkarte)\b)`)

const (
	// maxTitle and maxTag are how much of a title and of a field is read, and maxTitles how many
	// titles: a file must not be slow on purpose.
	maxTitle, maxTag = 300, 2000
	maxTitles        = 20
)

// falsePage says whether a page asks for a secret under a name that false pages like to use. A
// title is what visitors see first, and what a page about something else has another one in.
func falsePage(content []byte) bool {
	low := bytes.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, content)
	return titledFalsely(low) && asks(low)
}

func titledFalsely(low []byte) bool {
	for range maxTitles {
		_, rest, ok := bytes.Cut(low, []byte("<title"))
		if !ok {
			return false
		}
		low = rest
		head := rest[:min(len(rest), maxTag)]
		if _, text, ok := bytes.Cut(head, []byte(">")); ok {
			text, _, _ = bytes.Cut(text, []byte("</title"))
			if imitated.InText(html.UnescapeString(string(text[:min(len(text), maxTitle)]))) != "" {
				return true
			}
		}
	}
	return false
}

func asks(low []byte) bool {
	for {
		_, rest, ok := bytes.Cut(low, []byte("<input"))
		if !ok {
			return false
		}
		tag, _, _ := bytes.Cut(rest[:min(len(rest), maxTag)], []byte(">"))
		if asksFor.Match(tag) {
			return true
		}
		// The next one begins after this one, so that nothing is read twice.
		low = rest[len(tag):]
	}
}

// Signs returns what in a file looks harmful.
func Signs(name string, content []byte) []Sign {
	switch {
	case path.Base(name) == ".htaccess":
		if runsPictures(content) {
			return []Sign{RunsPictures}
		}
		return nil
	case pictures[strings.ToLower(path.Ext(name))]:
		// Four letters after the tag are no accident of a picture's bytes.
		if at := openTag.FindIndex(content); at != nil && len(read(content[at[0]:])) > 3 {
			return []Sign{CodeInPicture}
		}
		return nil
	case isPage(name) || IsPHP(name):
		var out []Sign
		if IsPHP(name) {
			out = phpSigns(content)
		}
		if falsePage(content) {
			out = append(out, FalsePage)
		}
		return out
	}
	return nil
}

// runsPictures says whether an .htaccess file has files run as PHP that are none.
func runsPictures(content []byte) bool {
	var files [][]byte
	for _, m := range filesFor.FindAllSubmatch(content, -1) {
		files = append(files, m[1])
	}
	for _, m := range handlers.FindAllSubmatch(content, -1) {
		if len(m[1]) == 0 { // SetHandler, for what a section before it names
			for _, f := range files {
				if !strings.Contains(strings.ToLower(string(f)), "ph") {
					return true
				}
			}
			continue
		}
		for _, ext := range strings.Fields(string(m[1])) {
			if !scripts.MatchString(ext) {
				return true
			}
		}
	}
	return false
}

func phpSigns(content []byte) []Sign {
	var out []Sign
	add := func(s Sign) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if shells.Match(content) {
		add(KnownShell)
	}
	ts := read(content)
	var names scopes
	from := map[string]origin{}
	for i, t := range ts {
		from = names.at(ts, i, from)
		switch t.kind {
		case text:
			if (t.parts > 1 || t.escaped > 0) && hidden[strings.ToLower(t.s)] {
				add(HidesNames)
			}
		case variable:
			// $x = …;
			if i+2 < len(ts) && ts[i+1].is("=") && !ts[i+2].is("=") && !ts[i+2].is(">") && (i == 0 || !ts[i-1].is(">")) {
				req, dec, clean := look(ts[i+2:], ";")
				o := origin{request: req && !clean, decoded: dec}
				for _, a := range until(ts[i+2:], ";") {
					if a.kind == variable && !clean {
						o.request, o.decoded = o.request || from[a.s].request, o.decoded || from[a.s].decoded
					}
				}
				from[t.s] = o
			}
			if request[t.s] && callsIt(ts[i+1:]) {
				add(RunsRequest)
			}
			if o := from[t.s]; o.request && o.decoded && i+1 < len(ts) && ts[i+1].is("(") {
				add(RunsRequest)
			}
		case backtick:
			for name := range request {
				if strings.Contains(t.s, name) {
					add(RunsRequest)
				}
			}
		case word:
			called := i+1 < len(ts) && ts[i+1].is("(")
			method := i > 0 && (ts[i-1].is(">") || ts[i-1].is(":") || ts[i-1] == token{kind: word, s: "function"} || ts[i-1] == token{kind: word, s: "new"})
			switch {
			case runs[t.s] && called && !method:
				args := inside(ts[i+1:])
				if t.s == "assert" && yesOrNo(args) {
					continue
				}
				req, dec, clean := look(args, "")
				for _, a := range args {
					if a.kind == variable && runsPHP[t.s] {
						req, dec = req || from[a.s].request, dec || from[a.s].decoded
					}
				}
				if req && !clean {
					add(RunsRequest)
				}
				if dec && runsPHP[t.s] {
					add(RunsHidden)
				}
			case includes[t.s] && !method:
				args := until(ts[i+1:], ";")
				req, _, clean := look(args, "")
				for _, a := range args {
					if a.kind == text && a.escaped >= 4 {
						add(HidesNames)
					}
					if a.kind == text && pictures[strings.ToLower(path.Ext(a.s))] {
						add(RunsHidden)
					}
				}
				if req && !clean {
					add(RunsRequest)
				}
			}
		}
	}
	return out
}

// origin says of a variable whether it holds what a visitor sent, or something decoded.
type origin struct{ request, decoded bool }

// scopes knows in which function a token is: each has its own variables, and what one of
// them holds says nothing about another function's of the same name.
type scopes struct {
	depth int
	open  []scope
}

type scope struct {
	// depth is how many brackets were open where the function begins.
	depth int
	body  bool
	// outside is what was known of the variables around it.
	outside map[string]origin
}

// at returns what is known of the variables at the token i, where from was known before it.
func (s *scopes) at(ts []token, i int, from map[string]origin) map[string]origin {
	t := ts[i]
	last := len(s.open) - 1
	switch {
	case t == token{kind: word, s: "function"} && named(ts[i+1:]):
		s.open = append(s.open, scope{depth: s.depth, outside: from})
		return map[string]origin{}
	case t == token{kind: word, s: "global"} && last >= 0:
		for _, v := range until(ts[i+1:], ";") {
			if o, ok := s.open[0].outside[v.s]; ok && v.kind == variable {
				from[v.s] = o
			}
		}
	case t.is("{"):
		if last >= 0 && s.depth == s.open[last].depth {
			s.open[last].body = true
		}
		s.depth++
	case t.is("}"):
		s.depth--
		if last >= 0 && s.depth <= s.open[last].depth {
			from, s.open = s.open[last].outside, s.open[:last]
		}
	case t.is(";") && last >= 0 && !s.open[last].body: // one without a body
		from, s.open = s.open[last].outside, s.open[:last]
	}
	return from
}

// named says whether a function has a name. One without it can see what is around it.
func named(ts []token) bool {
	if len(ts) > 0 && ts[0].is("&") {
		ts = ts[1:]
	}
	return len(ts) > 1 && ts[0].kind == word && ts[1].is("(")
}

// yesOrNo says whether the first argument of a call is a comparison, or a question such as
// is_string($x). assert() runs a text, on old versions of PHP, and neither of them is one.
func yesOrNo(args []token) bool {
	depth, compares := 0, false
	for i, t := range args {
		switch {
		case t.is("("), t.is("["), t.is("{"):
			depth++
		case t.is(")"), t.is("]"), t.is("}"):
			depth--
		case depth > 0:
		case t.is(","):
			return compares || question(args[:i])
		case t.is("?"): // it may choose between texts
			return false
		case t.is("=") && i > 0 && (args[i-1].is("=") || args[i-1].is("!")):
			compares = true
		}
	}
	return compares || question(args)
}

// question says whether something is one call such as is_string($x), or "not" that.
func question(ts []token) bool {
	for len(ts) > 0 && ts[0].is("!") {
		ts = ts[1:]
	}
	return len(ts) > 2 && ts[0].kind == word && strings.HasPrefix(ts[0].s, "is_") && ts[1].is("(") && len(inside(ts[1:]))+3 == len(ts)
}

// callsIt says whether what follows a variable calls what one of its fields names.
func callsIt(ts []token) bool {
	fields := false
	for len(ts) > 0 && ts[0].is("[") {
		n := len(between(ts, "[", "]"))
		if n+2 > len(ts) {
			return false
		}
		ts, fields = ts[n+2:], true
	}
	return fields && len(ts) > 0 && ts[0].is("(")
}

// look says whether something of a visitor's is in ts, up to a mark, whether something is
// decoded there, and whether something makes it harmless.
func look(ts []token, end string) (req, decoded, clean bool) {
	if end != "" {
		ts = until(ts, end)
	}
	for i, t := range ts {
		switch {
		case t.kind == variable && request[t.s]:
			req = true
		case t.kind == text && t.s == "php://input":
			req = true
		case t.kind == word && decodes[t.s] && i+1 < len(ts) && ts[i+1].is("("):
			decoded = true
		case t.kind == word && cleans[t.s]:
			clean = true
		}
	}
	return req, decoded, clean
}

// maxLook is how many tokens of one call or statement are looked at.
const maxLook = 400

func until(ts []token, end string) []token {
	for i, t := range ts[:min(len(ts), maxLook)] {
		if t.is(end) {
			return ts[:i]
		}
	}
	return ts[:min(len(ts), maxLook)]
}

// inside returns what is between the bracket at the beginning and its end.
func inside(ts []token) []token { return between(ts, "(", ")") }

func between(ts []token, open, end string) []token {
	depth := 0
	for i, t := range ts[:min(len(ts), maxLook)] {
		switch {
		case t.is(open):
			depth++
		case t.is(end):
			if depth--; depth == 0 {
				return ts[1:i]
			}
		}
	}
	return ts[min(len(ts), 1):min(len(ts), maxLook)]
}

// Empty says whether a PHP file does nothing: many plugins put one into each folder, so that
// nobody can list its files.
func Empty(content []byte) bool {
	for _, t := range read(content) {
		if !t.is(";") && !t.is("(") && !t.is(")") && t != (token{kind: word, s: "exit"}) && t != (token{kind: word, s: "die"}) {
			return false
		}
	}
	return true
}
