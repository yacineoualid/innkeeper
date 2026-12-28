// SPDX-License-Identifier: AGPL-3.0-only

package support

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/store/db"
)

type words struct {
	host, from, closed, panel string
}

var languages = map[string]words{
	"en": {
		host: "your host", from: "%s, %s",
		closed: "We think that this is done, and have closed your ticket. If it is not, answer within 30 days, and it goes on.",
		panel:  "Your ticket %s, with all that was written, is here. Answer there:",
	},
	"de": {
		host: "Ihr Anbieter", from: "%s, %s",
		closed: "Wir denken, dass das erledigt ist, und haben Ihr Ticket geschlossen. Wenn nicht, antworten Sie innerhalb von 30 Tagen, dann geht es weiter.",
		panel:  "Ihr Ticket %s mit allem, was geschrieben wurde, finden Sie hier. Antworten Sie dort:",
	},
}

// answered is an answer of the staff's, as an email.
func answered(t db.Ticket, m db.TicketMessage, host, url string) (subject, text string) {
	w, ok := languages[t.Language]
	if !ok {
		w = languages["en"]
	}
	host = cmp.Or(host, w.host)
	var b strings.Builder
	b.WriteString(m.Body + "\n\n")
	if m.Name != "" {
		fmt.Fprintf(&b, w.from+"\n\n", m.Name, host)
	} else {
		b.WriteString(host + "\n\n")
	}
	b.WriteString("-- \n")
	if t.State == stateClosed {
		b.WriteString(w.closed + "\n\n")
	}
	fmt.Fprintf(&b, w.panel+"\n%s/panel/help/%s\n", t.Number, url, t.ID)
	return fmt.Sprintf("%s [%s]", t.Subject, t.Number), b.String()
}

// quoted is how much of a text is in an email to the staff.
const quoted = 2000

var topicWords = map[string]string{"trouble": "Something does not work", "billing": "Bills and contracts", "other": "Something else"}

// staffNotice tells the staff of a new ticket, or of something new in one.
func staffNotice(t db.Ticket, isNew bool, customer, name, body, url string) (subject, text string) {
	who := name
	if customer != "" && customer != name {
		who = fmt.Sprintf("%s of %s", name, customer)
	}
	subject = fmt.Sprintf("Innkeeper: %s asks: %s", who, t.Subject)
	first := fmt.Sprintf("%s has asked for help. The ticket has the number %s.", who, t.Number)
	if !isNew {
		subject = fmt.Sprintf("Innkeeper: %s has answered: %s", who, t.Subject)
		first = fmt.Sprintf("%s has written something in the ticket %s.", who, t.Number)
	}
	about := topicWords[t.Topic]
	if t.About != "" {
		about += ": " + t.About
	}
	if r := []rune(body); len(r) > quoted {
		body = string(r[:quoted]) + "…"
	}
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight("> "+l, " ")
	}
	return subject, fmt.Sprintf("%s\n\n%s\n\n%s\n\nAnswer here:\n%s/console/support/%s\n", first, about, strings.Join(lines, "\n"), url, t.ID)
}
