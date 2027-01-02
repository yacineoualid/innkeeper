// SPDX-License-Identifier: AGPL-3.0-only

package statuspage

import (
	"bytes"
	"crypto/sha256"
	_ "embed" // for the page
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/brands/look"
)

var (
	//go:embed page.html
	pageHTML string
	//go:embed page.css
	pageCSS string
	//go:embed page.js
	pageJS string
)

// The names of the files, beside each other wherever they lie.
const (
	IndexFile = "index.html"
	StateFile = "state.json"
	FeedFile  = "feed.xml"
)

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// Policy is what the browser may do on the page: run its own script, and ask for the files beside it. It
// stands in the page, too, as not every place sends rules.
func (p Page) Policy() string {
	return "default-src 'none'; script-src " + hashOf(pageJS) + "; style-src " + hashOf(p.css()) + "; connect-src 'self'; base-uri 'none'; form-action 'none'"
}

// The colours of our own look in page.css, by day and by night.
const ownLight, ownDark = "--host: #76232F; --on-host: #FFFFFF;", "--host: #BE4051; --on-host: #FFFFFF;"

// css has the door at the top in the host's colour.
func (p Page) css() string {
	l, err := look.Of(p.Colour)
	if p.Colour == "" || err != nil {
		return pageCSS
	}
	as := func(c look.Colours) string { return "--host: " + c.Primary + "; --on-host: " + c.OnPrimary + ";" }
	return strings.NewReplacer(ownLight, as(l.Light), ownDark, as(l.Dark)).Replace(pageCSS)
}

var page = template.Must(template.New("page").Funcs(template.FuncMap{
	"say":   func(key string) both { return texts[key] },
	"clock": func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	"plain": utc,
}).Parse(pageHTML))

func utc(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

// row is a part with how it is.
type row struct {
	Name  both
	State both
	Class string
	// Days are the classes of the last days, and Says what they show.
	Days []string
	Says both
}

type group struct {
	Name string
	// All is set for the parts that are one for all servers.
	All  bool
	Rows []row
}

type item struct {
	ID     string
	Work   bool
	Server string
	All    bool
	Parts  []both
	State  both
	Class  string
	Began  time.Time
	Ends   time.Time
	Over   bool
	Words  []said
}

type said struct {
	At     time.Time
	EN, DE string
}

var classes = map[State]string{Works: "works", WorkedOn: "work", Trouble: "trouble", Away: "away", unknown: "unknown"}

func (p Page) rowOf(server uuid.UUID, part Part, since, now time.Time) row {
	at := p.StateOf(server, part, now)
	r := row{Name: partNames[part], State: stateNames[at], Class: classes[at]}
	known, bad := 0, 0
	for _, s := range p.days(server, part, since, now) {
		r.Days = append(r.Days, classes[s])
		if s != unknown {
			known++
		}
		if s > Works {
			bad++
		}
	}
	r.Says = lately(known, bad)
	return r
}

func (p Page) items(from []Entry, now time.Time) []item {
	out := make([]item, 0, len(from))
	for _, e := range from {
		i := item{ID: e.ID.String(), Work: e.Work, Server: p.serverName(e), All: e.Server == uuid.Nil && len(p.Servers) > 1, State: stateNames[e.State], Class: classes[e.State], Began: e.Began, Ends: e.Ends, Over: e.over(now)}
		if e.Work {
			i.State, i.Class = texts["work"], classes[WorkedOn]
		}
		for _, part := range Parts {
			for _, of := range e.Parts {
				if of == part {
					i.Parts = append(i.Parts, partNames[part])
				}
			}
		}
		for _, w := range e.Words {
			i.Words = append(i.Words, said{w.At, w.Text["en"], w.Text["de"]})
		}
		out = append(out, i)
	}
	return out
}

// HTML is the page as it is now, and what this one is called, so that one that is open notices another. It
// is the same as long as nothing changes.
func (p Page) HTML(now time.Time) (html []byte, version string, err error) {
	state, parts := p.overall(now)
	first, _ := utf8.DecodeRuneInString(p.Host)
	data := struct {
		Page
		Policy, Version   string
		CSS               template.CSS
		JS                template.JS
		Letter            string
		Overall, Besides  both
		Class             string
		Groups            []group
		Now, Coming, Past []item
	}{
		Page: p, Letter: string(unicode.ToUpper(first)), Policy: p.Policy(), CSS: template.CSS(p.css()), JS: template.JS(pageJS), //nolint:gosec // they are ours
		Overall: overall[state], Class: classes[state],
		Now: p.items(p.now(now), now), Coming: p.items(p.coming(now), now), Past: p.items(p.past(now), now),
	}
	if len(parts) == 1 {
		data.Overall, data.Besides = onOne(parts[0], state), texts["else"]
	}
	for _, s := range p.Servers {
		g := group{Name: s.Name}
		for _, part := range s.Parts {
			g.Rows = append(g.Rows, p.rowOf(s.ID, part, s.Since, now))
		}
		if len(g.Rows) > 0 {
			data.Groups = append(data.Groups, g)
		}
	}
	common := group{All: len(p.Servers) > 1}
	for _, part := range p.Common {
		common.Rows = append(common.Rows, p.rowOf(uuid.Nil, part, p.since(), now))
	}
	switch {
	case len(common.Rows) == 0:
	case len(data.Groups) == 1 && !common.All:
		// With one server, there is one list.
		data.Groups[0].Rows = append(data.Groups[0].Rows, common.Rows...)
	default:
		data.Groups = append(data.Groups, common)
	}
	// It is called after what is in it, but for the name.
	for {
		var b bytes.Buffer
		if err := page.Execute(&b, data); err != nil {
			return nil, "", fmt.Errorf("make the status page: %w", err)
		}
		if data.Version != "" {
			return b.Bytes(), data.Version, nil
		}
		sum := sha256.Sum256(b.Bytes())
		data.Version = hex.EncodeToString(sum[:8])
	}
}

// StateJSON is the file that says when somebody last wrote, and which page was right then.
func StateJSON(version string, now time.Time) []byte {
	out, _ := json.Marshal(struct {
		At   string `json:"at"`
		Page string `json:"page"`
	}{now.UTC().Format(time.RFC3339), version}) // two texts
	return out
}

// The feed, as RFC 4287 has it.
type (
	atomFeed struct {
		XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
		ID      string      `xml:"id"`
		Title   string      `xml:"title"`
		Updated string      `xml:"updated"`
		Author  string      `xml:"author>name"`
		Link    atomLink    `xml:"link"`
		Entries []atomEntry `xml:"entry"`
	}
	atomLink struct {
		Rel  string `xml:"rel,attr"`
		Href string `xml:"href,attr"`
	}
	atomEntry struct {
		ID        string   `xml:"id"`
		Title     string   `xml:"title"`
		Published string   `xml:"published"`
		Updated   string   `xml:"updated"`
		Link      atomLink `xml:"link"`
		Content   string   `xml:"content"`
	}
)

// Feed is what stands on the page, for programs that look for it. The page is at an address.
func (p Page) Feed(at string, now time.Time) ([]byte, error) {
	say := func(key string) string { return texts[key].in(p.Language) }
	feed := atomFeed{ID: at, Title: strings.TrimSpace(p.Host + " " + say("title")), Author: p.Host, Link: atomLink{"alternate", at}, Updated: time.Unix(0, 0).UTC().Format(time.RFC3339)}
	newest := time.Time{}
	for _, e := range append(append(p.coming(now), p.now(now)...), p.past(now)...) {
		var parts, lines []string
		for _, part := range e.Parts {
			parts = append(parts, PartName(part, p.Language))
		}
		title := strings.Join(parts, ", ")
		if name := p.serverName(e); name != "" {
			title += " (" + name + ")"
		}
		if e.Work {
			title = say("work") + ": " + title
		} else {
			title += ": " + stateNames[e.State].in(p.Language)
		}
		published := e.Began
		if e.Work && len(e.Words) > 0 {
			published = e.Words[0].At // it is known before it begins
		}
		updated := published
		for _, w := range e.Words {
			text := w.Text[p.Language]
			if text == "" {
				text = w.Text["en"] + w.Text["de"]
			}
			lines = append(lines, utc(w.At)+"\n"+text)
			updated = w.At
		}
		if e.over(now) && !e.Work && e.Ends.After(updated) {
			updated = e.Ends
		}
		times := utc(e.Began)
		if !e.Ends.IsZero() {
			times += " – " + utc(e.Ends)
		}
		lines = append([]string{times}, lines...)
		if updated.After(newest) {
			newest = updated
		}
		feed.Entries = append(feed.Entries, atomEntry{
			ID: "urn:uuid:" + e.ID.String(), Title: title, Published: published.UTC().Format(time.RFC3339), Updated: updated.UTC().Format(time.RFC3339),
			Link: atomLink{"alternate", at}, Content: strings.Join(lines, "\n\n"),
		})
	}
	if !newest.IsZero() {
		feed.Updated = newest.UTC().Format(time.RFC3339)
	}
	out, err := xml.Marshal(feed)
	return append([]byte(xml.Header), out...), err
}
