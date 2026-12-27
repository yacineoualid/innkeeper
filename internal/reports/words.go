// SPDX-License-Identifier: AGPL-3.0-only

package reports

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store/db"
)

type words struct {
	kinds map[string]string
	host  string

	// What somebody keeps of their report.
	title, number, on, about, where, why, from, work, reached, believes, notAllowed, mayAct, signed string

	receivedSubject, received, look, police, notYou string
	decidedSubject, decided                         string
	outcomes                                        map[string]string
	note, person, wrong, writeTo, write, court      string
	day                                             string
}

var languages = map[string]words{
	"en": {
		kinds: map[string]string{
			"false_page": "A false page", "harmful_files": "Harmful files", "attack": "Unwanted emails or attacks", "copyright": "Somebody else’s work",
			"child_abuse": "Sexual abuse of children", "law": "Something else that is against the law", "other": "Something else",
		},
		host:  "the host",
		title: "Report to %s", number: "Number", on: "Received", about: "About", where: "Where", why: "What is wrong", from: "From", work: "The work", reached: "Reached at",
		believes: "I believe that all of this is right and complete.", notAllowed: "I believe in good faith that neither the owner, nor their agent, nor the law allows this use.",
		mayAct: "The information in this report is accurate, and under penalty of perjury, I am authorized to act for the owner of the right.", signed: "Signed",
		receivedSubject: "Your report %s", received: "Your report %s came in on %s. Thank you.",
		look:   "One of us looks at it. You hear by email what we decide.",
		police: "If you know of a child who is in danger now, please tell the police at once.",
		notYou: "You get this email because somebody entered this address at %s. If that was not you, there is nothing that you have to do.",

		decidedSubject: "Your report %s: our decision", decided: "We have looked at your report %s of %s.",
		outcomes: map[string]string{
			"suspended": "We have suspended what you reported: nobody can open it any more.", "dealt_with": "What you reported has been removed or put right.",
			"nothing": "We found nothing that we have to act on.",
		},
		note: "We would like to add:", person: "A person decided about it, and not a program.",
		wrong: "If you think that this is wrong,", writeTo: "write to us at %s and say why. A person reads it and looks at it again.", write: "write to us and say why. A person reads it and looks at it again.",
		court: "You can also have a court look at it.",
		day:   "2 January 2006",
	},
	"de": {
		kinds: map[string]string{
			"false_page": "Eine gefälschte Seite", "harmful_files": "Schädliche Dateien", "attack": "Unerwünschte E-Mails oder Angriffe", "copyright": "Das Werk eines anderen",
			"child_abuse": "Sexueller Missbrauch von Kindern", "law": "Etwas anderes, das gegen das Gesetz verstößt", "other": "Etwas anderes",
		},
		host:  "den Anbieter",
		title: "Meldung an %s", number: "Nummer", on: "Eingegangen", about: "Worum es geht", where: "Wo", why: "Was nicht stimmt", from: "Von", work: "Das Werk", reached: "Erreichbar unter",
		believes: "Ich glaube, dass alle diese Angaben richtig und vollständig sind.", notAllowed: "Ich glaube in gutem Glauben, dass weder der Inhaber der Rechte noch sein Vertreter noch das Gesetz diese Nutzung erlaubt.",
		mayAct: "Die Angaben in dieser Meldung sind richtig, und ich versichere unter Strafandrohung für Meineid, dass ich für den Inhaber des Rechts handeln darf.", signed: "Unterschrieben",
		receivedSubject: "Ihre Meldung %s", received: "Ihre Meldung %s ist am %s eingegangen. Vielen Dank.",
		look:   "Jemand von uns sieht sie sich an. Wie wir entscheiden, erfahren Sie per E-Mail.",
		police: "Wenn Sie von einem Kind wissen, das jetzt in Gefahr ist, sagen Sie es bitte sofort der Polizei.",
		notYou: "Sie erhalten diese E-Mail, weil jemand diese Adresse auf %s eingegeben hat. Wenn Sie das nicht waren, müssen Sie nichts tun.",

		decidedSubject: "Ihre Meldung %s: unsere Entscheidung", decided: "Wir haben uns Ihre Meldung %s vom %s angesehen.",
		outcomes: map[string]string{
			"suspended": "Wir haben gesperrt, was Sie gemeldet haben: Niemand kann es mehr öffnen.", "dealt_with": "Was Sie gemeldet haben, wurde entfernt oder in Ordnung gebracht.",
			"nothing": "Wir haben nichts gefunden, wogegen wir vorgehen müssen.",
		},
		note: "Dazu möchten wir sagen:", person: "Entschieden hat darüber ein Mensch und kein Programm.",
		wrong: "Wenn Sie das für falsch halten,", writeTo: "schreiben Sie uns an %s, und sagen Sie, warum. Ein Mensch liest es und sieht es sich noch einmal an.", write: "schreiben Sie uns, und sagen Sie, warum. Ein Mensch liest es und sieht es sich noch einmal an.",
		court: "Sie können es auch von einem Gericht prüfen lassen.",
		day:   "02.01.2006",
	},
}

func wordsIn(language string) words { return languages[languageOr(language, usual)] }

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }

// textOf is what somebody keeps of their report. It is on the page, and never in an email: with
// that, anybody could have their own words sent to anybody.
func textOf(r db.InsertReportParams, host string) string {
	w := wordsIn(r.Language)
	var b strings.Builder
	line := func(what, text string) {
		if text != "" {
			fmt.Fprintf(&b, "%s: %s\n", what, text)
		}
	}
	fmt.Fprintf(&b, w.title+"\n\n", cmp.Or(host, w.host))
	line(w.number, r.Number)
	line(w.on, r.Now.UTC().Format(w.day+", 15:04 UTC"))
	line(w.about, w.kinds[r.Kind])
	fmt.Fprintf(&b, "\n%s:\n%s\n\n%s:\n%s\n", w.where, indent(strings.Join(r.Addresses, "\n")), w.why, indent(r.Why))
	if r.Work != "" {
		fmt.Fprintf(&b, "\n%s: %s\n", w.work, r.Work)
	}
	b.WriteByte('\n')
	line(w.from, strings.Join(strings.Fields(r.Name+" "+r.Email), " "))
	line(w.reached, strings.ReplaceAll(strings.TrimSpace(r.Postal+"\n"+r.Phone), "\n", ", "))
	b.WriteString(w.believes + "\n")
	if r.Signature != "" {
		fmt.Fprintf(&b, "%s\n%s\n%s: %s\n", w.notAllowed, w.mayAct, w.signed, r.Signature)
	}
	return b.String()
}

func received(r db.Report, page string) (subject, text string) {
	w := wordsIn(r.Language)
	parts := []string{fmt.Sprintf(w.received, r.Number, r.ReceivedAt.Format(w.day)), w.look}
	if r.Kind == "child_abuse" {
		parts = append(parts, w.police)
	}
	parts = append(parts, fmt.Sprintf(w.notYou, page))
	return fmt.Sprintf(w.receivedSubject, r.Number), strings.Join(parts, "\n\n") + "\n"
}

// decided is what article 16 of the Digital Services Act wants: the decision, and what one can do
// about it.
func decided(r db.Report, h host) (subject, text string) {
	w := wordsIn(r.Language)
	parts := []string{fmt.Sprintf(w.decided, r.Number, r.ReceivedAt.Format(w.day)) + " " + w.outcomes[r.Outcome] + " " + w.person}
	if r.Note != "" {
		parts = append(parts, w.note+"\n\n"+indent(r.Note))
	}
	again := w.write
	if to := h.shown().GetCustomersEmail(); to != "" {
		again = fmt.Sprintf(w.writeTo, to)
	}
	return fmt.Sprintf(w.decidedSubject, r.Number), strings.Join(append(parts, w.wrong+" "+again+" "+w.court), "\n\n") + "\n"
}

// staffNotice tells the staff what came in. It leaves out the addresses, as a filter for false
// pages would take the email for one, and a click for a visit.
func staffNotice(rows []db.Report, about []db.ReportedProjectsRow, url string) (subject, text string) {
	w := languages["en"]
	of := map[uuid.UUID][]string{}
	for _, p := range about {
		s := "the project " + p.Name
		if p.CustomerName != "" {
			s += " of " + p.CustomerName
		}
		if p.Suspended {
			s += ", which is suspended"
		}
		of[p.ReportID] = append(of[p.ReportID], s)
	}
	var b strings.Builder
	subject = fmt.Sprintf("Innkeeper: %d reports came in", len(rows))
	if len(rows) == 1 {
		subject = "Innkeeper: a report came in: " + strings.ToLower(w.kinds[rows[0].Kind][:1]) + w.kinds[rows[0].Kind][1:]
	}
	b.WriteString("Somebody reported what is hosted here:\n\n")
	abuse := false
	for _, r := range rows {
		abuse = abuse || r.Kind == "child_abuse"
		fmt.Fprintf(&b, "- %s: %s. %s.\n", r.Number, w.kinds[r.Kind], cmp.Or(upper(strings.Join(of[r.ID], "; ")), "No project here has that address"))
	}
	if abuse {
		b.WriteString("\nFor sexual abuse of children: do not copy or send around what is there, as that is a crime in many countries. Suspend the project, keep it as it is, and tell the police.\n")
	}
	b.WriteString("\nLook at it soon. The law in the EU wants a decision without delay, and whoever sent it hears of that. The addresses are on the page, and not here, so that no filter takes this email for a false one:\n\n" + url + "/console/reports\n")
	return subject, b.String()
}

func upper(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
