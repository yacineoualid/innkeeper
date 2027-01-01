// SPDX-License-Identifier: AGPL-3.0-only

package mailer

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Look is how an email looks in programs that show more than plain text (ADR-0086, decision 5): the
// name of who writes, a door in their colour with its first letter, and a button. It says the same
// words as the plain text, which goes along. It loads nothing from anywhere: nobody learns from it
// whether somebody has read it.
type Look struct {
	Name        string
	Light, Dark Paint
}

// Paint is the colour of who writes, on one ground.
type Paint struct {
	// Ground is that of the door and the button, and On of the words on it.
	Ground, On string
	// Link is that of links.
	Link string
}

// Button is the one thing that an email asks for. In the plain text stands its address. Where it
// stands there, the button stands in the other form.
type Button struct{ Label, URL string }

// address is one in a text, without what ends the sentence.
var address = regexp.MustCompile(`https?://[^\s<>"']*[^\s<>"'.,;:!?)\]]`)

// Addresses are those in a text, in order.
func Addresses(text string) []string { return address.FindAllString(text, -1) }

// opens is what a button says if nobody has said it, in the languages of the emails.
var opens = map[string]string{"en": "Open it", "de": "Öffnen"}

// Asks finds what an email asks for that does not say it itself: the first address of ours with which a
// paragraph ends. Another one is never a button, as strangers can write into some emails. Without a
// language there is none.
func (m Email) Asks(ours string) Button {
	label := opens[m.Language]
	if label == "" || ours == "" {
		return Button{}
	}
	for _, p := range m.paragraphs() {
		found := Addresses(p)
		if len(found) == 0 {
			continue
		}
		last := found[len(found)-1]
		rest, mine := strings.CutPrefix(last, ours)
		if _, ends := before(p, last); ends && mine && (rest == "" || strings.ContainsRune("/?#", rune(rest[0]))) {
			return Button{Label: label, URL: last}
		}
	}
	return Button{}
}

// paragraphs are those of the text, without its foot.
func (m Email) paragraphs() []string {
	text := strings.TrimSpace(strings.ReplaceAll(strings.TrimSuffix(m.Text, m.Foot), "\r\n", "\n"))
	return slices.DeleteFunc(strings.Split(text, "\n\n"), func(p string) bool { return strings.TrimSpace(p) == "" })
}

const (
	canvas, canvasDark   = "#F6F5F4", "#151311"
	surface, surfaceDark = "#FFFFFF", "#221E1B"
	ink, inkDark         = "#211E1B", "#F5F1EC"
	line, lineDark       = "#E3DFDB", "#38322D"
	quiet, quietDark     = "#625B55", "#B5ACA4"

	fonts = "-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif"
)

// page is an email as HTML. Programs for email know tables and styles at each element, and little
// else. What is in the head is for those that can turn dark.
func (l Look) page(m Email) string {
	var b strings.Builder
	esc := html.EscapeString
	lang := ""
	if m.Language != "" {
		lang = ` lang="` + esc(m.Language) + `"`
	}
	fmt.Fprintf(&b, `<!doctype html><html%s><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light dark"><title>%s</title><style>:root{color-scheme:light dark}`+
		`@media (prefers-color-scheme:dark){.c{background:%s!important}.s{background:%s!important;border-color:%s!important;color:%s!important}.a{color:%s!important}.b{background:%s!important;color:%s!important}.f{border-color:%s!important;color:%s!important}}</style></head>`,
		lang, esc(m.Subject), canvasDark, surfaceDark, lineDark, inkDark, l.Dark.Link, l.Dark.Ground, l.Dark.On, lineDark, quietDark)
	const table = `<table role="presentation" cellpadding="0" cellspacing="0" border="0"`
	fmt.Fprintf(&b, `<body class="c" style="margin:0;padding:0;background:%s">`+table+` width="100%%"><tr><td align="center" style="padding:24px 12px">`+table+` width="100%%" style="max-width:560px"><tr>`+
		`<td class="s" style="background:%s;border:1px solid %s;border-radius:16px;padding:26px 28px;font-family:%s;font-size:16px;line-height:1.55;color:%s;overflow-wrap:anywhere">`,
		canvas, surface, line, fonts, ink)
	first, _ := utf8.DecodeRuneInString(l.Name)
	fmt.Fprintf(&b, table+`><tr><td class="b" aria-hidden="true" width="30" height="35" align="center" valign="middle" style="background:%s;color:%s;border-radius:15px 15px 5px 5px;font-size:15px;font-weight:600;line-height:1">%s</td><td style="padding-left:10px;font-weight:600">%s</td></tr></table>`,
		l.Light.Ground, l.Light.On, esc(string(unicode.ToUpper(first))), esc(l.Name))
	button := m.Button
	for _, p := range m.paragraphs() {
		p = strings.Trim(p, "\n")
		rest, here := "", false
		if button.URL != "" && button.Label != "" {
			rest, here = before(p, button.URL)
		}
		if !here {
			rest = p
		}
		if rest != "" {
			l.paragraph(&b, rest)
		}
		if here {
			fmt.Fprintf(&b, table+` style="margin:18px 0 0"><tr><td class="b" style="background:%s;border-radius:10px"><a class="b" href="%s" style="display:inline-block;padding:13px 22px;color:%s;background:%s;border-radius:10px;font-weight:600;text-decoration:none">%s</a></td></tr></table>`,
				l.Light.Ground, esc(button.URL), l.Light.On, l.Light.Ground, esc(button.Label))
			button = Button{} // once is enough
		}
	}
	if foot := strings.TrimSpace(m.Foot); foot != "" {
		fmt.Fprintf(&b, `<p class="f" style="margin:24px 0 0;padding:16px 0 0;border-top:1px solid %s;font-size:13px;line-height:1.5;color:%s">%s</p>`, line, quiet, strings.ReplaceAll(l.words(foot), "\n", "<br>"))
	}
	b.WriteString(`</td></tr></table></td></tr></table></body></html>`)
	return b.String()
}

// before is what stands in a paragraph before the address at its end, as a sentence of its own.
func before(paragraph, url string) (string, bool) {
	text, ok := strings.CutSuffix(strings.TrimSuffix(strings.TrimSpace(paragraph), "."), url)
	if !ok {
		return "", false
	}
	text = strings.TrimRight(text, " \n")
	// "It is here: https://…" is "It is here." with a button below it.
	if short, ok := strings.CutSuffix(text, ":"); ok {
		text = short + "."
	}
	return text, true
}

// pair is a line such as "  IBAN: DE12 …", of those that say where money goes.
var pair = regexp.MustCompile(`^  ([^ :][^:]*): (.+)$`)

// paragraph writes lines of text: those that begin with a dash as a list, those with a name and a value
// as a table, and commands as such.
func (l Look) paragraph(b *strings.Builder, text string) {
	if command, ok := strings.CutPrefix(text, "    "); ok {
		b.WriteString(`<p style="margin:16px 0 0;font-family:ui-monospace,Menlo,Consolas,monospace;font-size:14px">` + strings.ReplaceAll(html.EscapeString(command), "\n    ", "<br>") + `</p>`)
		return
	}
	var lines, points, pairs []string
	flush := func() {
		if len(pairs) > 0 {
			b.WriteString(`<table cellpadding="0" cellspacing="0" border="0" style="margin:14px 0 0">` + strings.Join(pairs, "") + `</table>`)
		}
		if len(lines) > 0 {
			b.WriteString(`<p style="margin:16px 0 0">` + strings.Join(lines, "<br>") + `</p>`)
		}
		if len(points) > 0 {
			b.WriteString(`<ul style="margin:12px 0 0;padding:0 0 0 20px"><li style="margin:4px 0 0">` + strings.Join(points, `</li><li style="margin:4px 0 0">`) + `</li></ul>`)
		}
		lines, points, pairs = nil, nil, nil
	}
	for _, t := range strings.Split(text, "\n") {
		if point, ok := strings.CutPrefix(t, "- "); ok {
			if len(lines)+len(pairs) > 0 {
				flush()
			}
			points = append(points, l.words(point))
			continue
		}
		if two := pair.FindStringSubmatch(t); two != nil {
			if len(lines)+len(points) > 0 {
				flush()
			}
			pairs = append(pairs, fmt.Sprintf(`<tr><th align="left" valign="top" style="padding:3px 18px 3px 0;font-weight:400">%s</th><td style="padding:3px 0;font-weight:600">%s</td></tr>`, html.EscapeString(two[1]), l.words(two[2])))
			continue
		}
		if len(points)+len(pairs) > 0 {
			flush()
		}
		lines = append(lines, l.words(t))
	}
	flush()
}

// words writes text, with its addresses as links.
func (l Look) words(text string) string {
	var b strings.Builder
	at := 0
	for _, i := range address.FindAllStringIndex(text, -1) {
		b.WriteString(html.EscapeString(text[at:i[0]]))
		url := html.EscapeString(text[i[0]:i[1]])
		fmt.Fprintf(&b, `<a class="a" href="%s" style="color:%s">%s</a>`, url, l.Light.Link, url)
		at = i[1]
	}
	b.WriteString(html.EscapeString(text[at:]))
	return b.String()
}
