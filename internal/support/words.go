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
	// answer is for those whose emails arrive here, and both for those with a panel as well.
	answer, both        string
	received, noSubject string
	// large says that the files are too large for an email.
	large string
}

var languages = map[string]words{
	"en": {
		host: "your host", from: "%s, %s",
		closed:    "We think that this is done, and have closed your ticket. If it is not, answer within 30 days, and it goes on.",
		panel:     "Your ticket %s, with all that was written, is here. Answer there:",
		answer:    "Answer to this email. Your ticket has the number %s.",
		both:      "Answer to this email, or in your panel, where all that was written is:",
		received:  "We have your question. It has the number %s, and you get our answer by email. If you have something to add, answer to this email.",
		noSubject: "Without a subject",
		large:     "There are files with this answer that are too large for an email. You find them in your panel.",
	},
	"de": {
		host: "Ihr Anbieter", from: "%s, %s",
		closed:    "Wir denken, dass das erledigt ist, und haben Ihr Ticket geschlossen. Wenn nicht, antworten Sie innerhalb von 30 Tagen, dann geht es weiter.",
		panel:     "Ihr Ticket %s mit allem, was geschrieben wurde, finden Sie hier. Antworten Sie dort:",
		answer:    "Antworten Sie auf diese E-Mail. Ihr Ticket hat die Nummer %s.",
		both:      "Antworten Sie auf diese E-Mail oder in Ihrem Panel, wo alles steht, was geschrieben wurde:",
		received:  "Ihre Frage ist bei uns. Sie hat die Nummer %s, und unsere Antwort bekommen Sie per E-Mail. Wenn Sie etwas ergänzen möchten, antworten Sie auf diese E-Mail.",
		noSubject: "Ohne Betreff",
		large:     "Zu dieser Antwort gehören Dateien, die für eine E-Mail zu groß sind. Sie finden sie in Ihrem Panel.",
	},
}

func wordsOf(language string) words {
	if w, ok := languages[language]; ok {
		return w
	}
	return languages["en"]
}

// title is the subject of an email about a ticket, with its number.
func title(t db.Ticket) string { return fmt.Sprintf("%s [%s]", t.Subject, t.Number) }

// received tells somebody that their email is here.
func received(t db.Ticket, host string) (subject, text string) {
	w := wordsOf(t.Language)
	return title(t), fmt.Sprintf(w.received+"\n\n%s\n", t.Number, cmp.Or(host, w.host))
}

// answered is an answer of the staff's, as an email. panel says that whoever gets it has a panel, and
// back that what they answer to it arrives here. more says that its files are too large to go along.
func answered(t db.Ticket, m db.TicketMessage, host, url string, panel, back, more bool) (subject, text string) {
	w := wordsOf(t.Language)
	host = cmp.Or(host, w.host)
	var b strings.Builder
	b.WriteString(m.Body + "\n\n")
	if m.Name != "" {
		fmt.Fprintf(&b, w.from+"\n\n", m.Name, host)
	} else {
		b.WriteString(host + "\n\n")
	}
	if more {
		b.WriteString(w.large + "\n\n")
	}
	b.WriteString("-- \n")
	if t.State == stateClosed {
		b.WriteString(w.closed + "\n\n")
	}
	switch {
	case panel && back:
		fmt.Fprintf(&b, w.both+"\n%s/panel/help/%s\n", url, t.ID)
	case panel:
		fmt.Fprintf(&b, w.panel+"\n%s/panel/help/%s\n", t.Number, url, t.ID)
	default:
		fmt.Fprintf(&b, w.answer+"\n", t.Number)
	}
	return title(t), b.String()
}

// quoted is how much of a text is in an email to the staff.
const quoted = 2000

var topicWords = map[string]string{"trouble": "Something does not work", "billing": "Bills and contracts", "other": "Something else"}

// news is something new in a ticket, for the staff.
type news struct {
	ticket               db.Ticket
	isNew                bool
	customer, name, body string
	// sender is the address that it says it is from, if it came by email, and unsure says that nobody
	// knows whether it is.
	sender string
	unsure bool
}

// staffNotice tells the staff of a new ticket, or of something new in one.
func staffNotice(n news, url string) (subject, text string) {
	t, body, who := n.ticket, n.body, n.name
	if n.customer != "" && n.customer != n.name {
		who = fmt.Sprintf("%s of %s", n.name, n.customer)
	}
	from := "Innkeeper: "
	if t.ResellerID != nil {
		from = "" // they know their host by another name
	}
	subject = fmt.Sprintf("%s%s asks: %s", from, who, t.Subject)
	first := fmt.Sprintf("%s has asked for help. The ticket has the number %s.", who, t.Number)
	if !n.isNew {
		subject = fmt.Sprintf("%s%s has answered: %s", from, who, t.Subject)
		first = fmt.Sprintf("%s has written something in the ticket %s.", who, t.Number)
	}
	if t.PassedFrom != nil {
		first += " It is about something that a customer of theirs has asked."
	}
	if n.sender != "" {
		first += fmt.Sprintf(" It came by email from %s.", n.sender)
	}
	if n.unsure {
		first += " Nobody knows whether it is from them: the address is easy to make up."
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

// unreadNotice tells the staff that a mailbox cannot be read.
func unreadNotice(address, problem, url string) (subject, text string) {
	return fmt.Sprintf("Innkeeper: emails to %s are not fetched", address), fmt.Sprintf("Innkeeper has not been able to look into the mailbox of %s for an hour. What people write there is in no ticket until it can.\n\n%s\n\nInnkeeper goes on trying. The mailbox is here:\n%s/console/support\n", address, problem, url)
}
