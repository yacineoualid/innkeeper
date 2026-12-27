// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"fmt"
	"strings"
	"time"
)

// Receipt is what people get for a cancellation without a sign-in: their own words, with the
// time (§ 312k BGB).
type Receipt struct {
	Language string
	Host     string
	// At is when it came in, in the seller's time zone.
	At                                     time.Time
	Extraordinary                          bool
	Reason, Name, Identity, Contract, Mail string
	// On is the day that they want. Nil for as soon as possible.
	On *time.Time
	// What ends, and on which day. Empty as long as somebody has to look for the contract.
	What string
	Last time.Time
}

type receiptWords struct {
	subject, got, wrote                            string
	kind, ordinary, extraordinary, reason          string
	name, identity, contract, when, soon, mail, to string
	ends, looks, notYou                            string
	at                                             string
}

var receiptsIn = map[string]receiptWords{
	"en": {
		subject: "Your cancellation at %s", got: "Your cancellation came in at %s on %s.", wrote: "This is what it says:",
		kind: "Kind", ordinary: "ordinary", extraordinary: "extraordinary, without notice", reason: "Reason",
		name: "Name", identity: "Address or customer number", contract: "Contract", when: "To end", soon: "as soon as possible", mail: "Confirmation to", to: "To",
		ends:   "%s ends on %s. Until then you can use it as before.",
		looks:  "We look for the contract now, and write to you with the day on which it ends.",
		notYou: "If you did not send this, answer us.",
		at:     "15:04",
	},
	"de": {
		subject: "Ihre Kündigung bei %s", got: "Ihre Kündigung ist bei %s eingegangen, am %s.", wrote: "Das ist ihr Inhalt:",
		kind: "Art", ordinary: "ordentliche Kündigung", extraordinary: "außerordentliche Kündigung", reason: "Kündigungsgrund",
		name: "Name", identity: "Anschrift oder Kundennummer", contract: "Vertrag", when: "Zum", soon: "frühestmöglichen Zeitpunkt", mail: "Bestätigung an", to: "An",
		ends:   "%s endet am %s. Bis dahin können Sie alles nutzen wie bisher.",
		looks:  "Wir suchen jetzt den Vertrag und schreiben Ihnen, an welchem Tag er endet.",
		notYou: "Wenn Sie das nicht abgeschickt haben, antworten Sie uns.",
		at:     "15:04:05 Uhr",
	},
}

func receiptWordsIn(language string) receiptWords {
	if w, ok := receiptsIn[language]; ok {
		return w
	}
	return receiptsIn[Usual]
}

func (r Receipt) moment() string {
	return wordsIn(r.Language).on(r.At) + ", " + r.At.Format(receiptWordsIn(r.Language).at)
}

// Text is the declaration with its time, for people to keep.
func (r Receipt) Text() string {
	w := receiptWordsIn(r.Language)
	return fmt.Sprintf(w.got+"\n\n"+w.wrote+"\n\n", r.Host, r.moment()) + r.Lines()
}

// Lines are what somebody declared, one below the other.
func (r Receipt) Lines() string {
	w := receiptWordsIn(r.Language)
	kind, when := w.ordinary, w.soon
	if r.Extraordinary {
		kind = w.extraordinary
	}
	if r.On != nil {
		when = wordsIn(r.Language).on(*r.On)
	}
	var b strings.Builder
	for _, l := range [][2]string{{w.kind, kind}, {w.reason, r.Reason}, {w.name, r.Name}, {w.identity, r.Identity}, {w.contract, r.Contract}, {w.when, when}, {w.mail, r.Mail}} {
		if l[1] != "" {
			b.WriteString("  " + l[0] + ": " + strings.ReplaceAll(l[1], "\n", "\n    ") + "\n")
		}
	}
	return b.String()
}

// Email is the confirmation.
func (r Receipt) Email() (subject, text string) {
	w := receiptWordsIn(r.Language)
	after := w.looks
	if r.What != "" {
		after = fmt.Sprintf(w.ends, r.What, wordsIn(r.Language).on(r.Last))
	}
	return fmt.Sprintf(w.subject, r.Host), wordsIn(r.Language).mailGreeting + "\n\n" + r.Text() + "\n" + after + "\n\n" + w.notYou + "\n\n" + r.Host + "\n"
}
