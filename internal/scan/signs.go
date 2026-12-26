// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"path"
	"regexp"
	"slices"
	"strings"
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
	return IsPHP(name) || pictures[strings.ToLower(path.Ext(name))] || path.Base(name) == ".htaccess"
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
	case !IsPHP(name):
		return nil
	}
	return phpSigns(content)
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
	// from says which variables hold what a visitor sent, or something decoded.
	type origin struct{ request, decoded bool }
	from := map[string]origin{}
	for i, t := range ts {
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
