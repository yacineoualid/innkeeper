// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/pdf"
)

// Text is one of the host's texts as a file that people can keep, such as the terms to which
// they agreed (ADR-0051, decision 17).
type Text struct {
	Language string
	// Host is who wrote it, and Name what it is called.
	Host, Name string
	// Body is plain text with a few marks of Markdown: # before a heading, - before an item of
	// a list, and ** around words in bold.
	Body string
	Made time.Time
}

// Make returns the file, a PDF.
func (t Text) Make() []byte {
	doc := pdf.New(pdf.Info{Title: t.Name, Author: t.Host, Subject: t.Name + ", " + t.Host, Language: t.Language, Producer: "Innkeeper", Made: t.Made})
	s := &sheet{doc: doc, w: wordsIn(t.Language)}
	s.next()
	s.head = t.Host + " · " + t.Name
	s.Text(left, s.y, pdf.Regular, small, gray, t.Host)
	s.y += 2 * line
	s.Text(left, s.y, pdf.Bold, 15, black, t.Name)
	s.y += 2 * line
	var words []string // of the paragraph so far
	flush := func() {
		s.paragraph(pdf.Regular, black, strings.Join(words, " "))
		words = nil
	}
	for l := range strings.Lines(t.Body) {
		l = strings.TrimSpace(strings.ReplaceAll(l, "**", ""))
		heading := strings.TrimLeft(l, "#")
		switch {
		case l == "":
			flush()
		case heading != l && strings.HasPrefix(heading, " "):
			flush()
			s.y += line / 2
			s.room(3 * line) // a heading does not stand alone at the end of a page
			s.paragraph(pdf.Bold, black, strings.TrimSpace(heading))
		case strings.HasPrefix(l, "- "), strings.HasPrefix(l, "* "):
			flush()
			s.paragraph(pdf.Regular, black, "– "+strings.TrimSpace(l[2:]))
		default:
			words = append(words, l)
		}
	}
	flush()
	return doc.Bytes()
}
