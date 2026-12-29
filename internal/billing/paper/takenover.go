// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"fmt"
	"strings"
)

// TakenOver is what customers read whose contracts with a reseller have ended, as somebody else looks after
// them now (ADR-0069, decision 20).
type TakenOver struct {
	Language string
	// Was is who sold to them until today, and Host who looks after them from now on.
	Was, Host string
	// What they had. Nothing if the reseller sold it in another program, and Innkeeper does not know what it was.
	What []string
}

type takenOverWords struct{ subject, who, ended, stays, owed, next string }

var takenOver = map[string]takenOverWords{
	"en": {
		subject: "%s looks after your websites from now on",
		who:     "Until today, %[1]s looked after what you have here. From now on, %[2]s does.",
		ended:   "What you had from %[1]s has ended today: %[2]s. ",
		stays:   "Your websites and mailboxes go on as they are.",
		owed:    "What you still have to pay to %[1]s, or have paid them for a time that is still to come, is between you and them.",
		next:    "%[1]s will tell you what it costs from now on. If you have questions, answer this email.",
	},
	"de": {
		subject: "Ab jetzt kümmert sich %s um Ihre Websites",
		who:     "Bis heute hat sich %[1]s um das gekümmert, was Sie hier haben. Ab jetzt macht das %[2]s.",
		ended:   "Was Sie von %[1]s hatten, ist heute zu Ende gegangen: %[2]s. ",
		stays:   "Ihre Websites und Postfächer laufen weiter wie bisher.",
		owed:    "Was Sie an %[1]s noch bezahlen müssen, oder dort für die kommende Zeit schon bezahlt haben, ist eine Sache zwischen Ihnen und %[1]s.",
		next:    "%[1]s sagt Ihnen, was es ab jetzt kostet. Wenn Sie Fragen haben, antworten Sie auf diese E-Mail.",
	},
}

// Letter is that email.
func (t TakenOver) Letter() (subject, text string) {
	l, ok := takenOver[t.Language]
	if !ok {
		l = takenOver[Usual]
	}
	goesOn := l.stays
	if len(t.What) > 0 {
		goesOn = fmt.Sprintf(l.ended, t.Was, strings.Join(t.What, ", ")) + l.stays
	}
	return fmt.Sprintf(l.subject, t.Host), write(wordsIn(t.Language), t.Host,
		fmt.Sprintf(l.who, t.Was, t.Host), goesOn, fmt.Sprintf(l.owed, t.Was), fmt.Sprintf(l.next, t.Host))
}
