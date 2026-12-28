// SPDX-License-Identifier: AGPL-3.0-only

package mailbox

import (
	"io"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// textOf takes the words out of HTML. Behind each link stands where it leads: what it is called, its
// author chose.
func textOf(in io.Reader) string {
	z := html.NewTokenizer(in)
	z.SetMaxBuf(256 << 10)
	var b strings.Builder
	hidden, quotes := 0, 0
	var links []string
	var called strings.Builder
	write := func(s string) {
		if len(links) > 0 {
			called.WriteString(s)
		}
		b.WriteString(s)
	}
	line := func() {
		if s := b.String(); s != "" && !strings.HasSuffix(s, "\n") {
			b.WriteByte('\n')
		}
	}
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return quoted(b.String())
		}
		t := z.Token()
		switch kind {
		case html.TextToken:
			if hidden == 0 {
				// Without the ends of lines in the source, which say nothing.
				words := strings.Join(strings.Fields(t.Data), " ")
				if words == "" {
					if t.Data != "" && !strings.HasSuffix(b.String(), "\n") && !strings.HasSuffix(b.String(), " ") {
						write(" ")
					}
					continue
				}
				if first := t.Data[0]; first == ' ' || first == '\n' || first == '\t' {
					write(" ")
				}
				write(words)
				if last := t.Data[len(t.Data)-1]; last == ' ' || last == '\n' || last == '\t' {
					write(" ")
				}
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			switch t.DataAtom {
			case atom.Script, atom.Style, atom.Head, atom.Title, atom.Template, atom.Noscript, atom.Svg:
				if kind == html.StartTagToken {
					hidden++
				}
			case atom.Br:
				b.WriteByte('\n')
			case atom.Li:
				line()
				write("- ")
			case atom.Td, atom.Th:
				write(" ")
			case atom.Blockquote:
				line()
				if kind == html.StartTagToken && quotes < 20 {
					quotes++
					b.WriteString(openQuote)
				}
			case atom.A:
				if kind == html.StartTagToken && len(links) < 5 {
					links = append(links, attr(t, "href"))
					called.Reset()
				}
			case atom.P, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Table, atom.Ul, atom.Ol, atom.Pre, atom.Hr:
				line()
				b.WriteByte('\n')
			case atom.Div, atom.Tr, atom.Section, atom.Article, atom.Header, atom.Footer:
				line()
			}
		case html.EndTagToken:
			switch t.DataAtom {
			case atom.Script, atom.Style, atom.Head, atom.Title, atom.Template, atom.Noscript, atom.Svg:
				hidden = max(0, hidden-1)
			case atom.Blockquote:
				line()
				if quotes > 0 {
					quotes--
					b.WriteString(closeQuote)
				}
			case atom.A:
				if n := len(links); n > 0 {
					to := strings.TrimSpace(links[n-1])
					links = links[:n-1]
					if leads(to) && strings.TrimSpace(called.String()) != to && strings.TrimSpace(called.String()) != strings.TrimPrefix(to, "mailto:") {
						b.WriteString(" (" + to + ")")
					}
				}
			case atom.P, atom.Div, atom.Tr, atom.Li, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Table, atom.Ul, atom.Ol, atom.Pre:
				line()
			}
		}
	}
}

func attr(t html.Token, name string) string {
	for _, a := range t.Attr {
		if a.Key == name {
			return clean(a.Val)
		}
	}
	return ""
}

// leads reports whether a link leads somewhere that a person wants to know.
func leads(to string) bool {
	low := strings.ToLower(to)
	return len(to) < 2000 && (strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "mailto:"))
}

// These stand for the beginning and the end of a quote until its lines are marked. Nobody can write
// them: clean leaves them out.
const openQuote, closeQuote = "\x01\n", "\x02\n"

// quoted marks the lines of quotes as mail programs do.
func quoted(s string) string {
	var out []string
	deep, begins := 0, false
	for l := range strings.SplitSeq(s, "\n") {
		switch l {
		case "\x01":
			deep, begins = deep+1, true
		case "\x02":
			deep--
		default:
			if begins && strings.TrimSpace(l) == "" {
				continue
			}
			begins = false
			out = append(out, strings.TrimRight(strings.Repeat("> ", max(0, deep))+l, " "))
		}
	}
	return strings.Join(out, "\n")
}

var manyEnds = regexp.MustCompile(`\n{3,}`)

// tidy makes a text fit to be read: no blanks at the ends of lines, and no large gaps.
func tidy(s string) string {
	s = clean(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\u00a0")
	}
	return strings.TrimSpace(manyEnds.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

// before are lines with which mail programs begin what they repeat.
var before = []*regexp.Regexp{
	regexp.MustCompile(`^(On|Am|Le|El|Il|Op|Den|Em) .{5,200}(wrote|schrieb|écrit|escribió|scritto|schreef|skrev|escreveu)\b.{0,200}:$`),
	regexp.MustCompile(`^.{3,200}<[^<>\s]+@[^<>\s]+> ?(wrote|schrieb):$`),
	regexp.MustCompile(`(?i)^-{2,} ?(original message|ursprüngliche nachricht|forwarded message|weitergeleitete nachricht|message d'origine) ?-{2,}$`),
	regexp.MustCompile(`^_{20,}$`),
	regexp.MustCompile(`^-- ?$`),
}

// headerLine is a line of the header that Outlook repeats.
var headerLine = regexp.MustCompile(`(?i)^\*?(from|von|de|sent|gesendet|date|datum|envoyé|to|an|à|subject|betreff|objet)\*?:\*? .+`)

// split takes apart what somebody wrote and what they repeat below it. If there is nothing above,
// such as when they answer line by line, all of it is theirs.
func split(s string) (text, rest string) {
	lines := strings.Split(s, "\n")
	cut := len(lines)
find:
	for i, l := range lines {
		l = strings.TrimSpace(l)
		// The line that says who wrote can be broken in two.
		both := l
		if i+1 < len(lines) {
			both += " " + strings.TrimSpace(lines[i+1])
		}
		for _, r := range before {
			if r.MatchString(l) || strings.HasSuffix(both, ":") && r.MatchString(both) {
				cut = i
				break find
			}
		}
		if headerLine.MatchString(l) && i+2 < len(lines) && headerLine.MatchString(strings.TrimSpace(lines[i+1])) && headerLine.MatchString(strings.TrimSpace(lines[i+2])) {
			cut = i
			break
		}
	}
	// What is quoted at the end, without such a line.
	end := cut
	for end > 0 && (strings.HasPrefix(lines[end-1], ">") || strings.TrimSpace(lines[end-1]) == "") {
		end--
	}
	if end < cut && strings.HasPrefix(strings.TrimSpace(strings.Join(lines[end:cut], "\n")), ">") {
		cut = end
	}
	text = strings.TrimSpace(strings.Join(lines[:cut], "\n"))
	if text == "" {
		return s, ""
	}
	return text, strings.TrimSpace(strings.Join(lines[cut:], "\n"))
}
