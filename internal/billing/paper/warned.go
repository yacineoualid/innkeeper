// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"cmp"
	"fmt"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// warnedWords are for a customer whose bank says that somebody else paid (ADR-0052). Some of them
// are thieves, and some have a bank that is wrong.
type warnedWords struct {
	reason                              string
	subject, bank, taken, stopped, back string
	goesOnSubject, goesOn               string
	endedSubject, ended, endedBack      string
	credit                              string
}

var warnedIn = map[string]warnedWords{
	"en": { //nolint:gosec // words, and no credentials
		reason:  "The bank reports that the owner of the card did not make the payment for invoice %s. So Innkeeper has suspended this automatically. Your host looks at it. Please write to them if you did pay.",
		subject: "We have suspended your hosting for now", bank: "The bank reports that the owner of the card did not make the payment of %s for invoice %s.", taken: "The bank has taken the money back from us.",
		stopped:       "So our system has suspended all that you have with us, automatically. Your websites show that they are not available, and nobody can sign in to them. Nothing was removed, and mail that comes in is kept. One of us looks at it.",
		back:          "If you made this payment, it is a mistake: please tell your bank so, and write to us%s. Then we let everything go on.",
		goesOnSubject: "Your hosting goes on", goesOn: "We have looked at what your bank reported about your payment, and all is well. Everything that you have with us runs again. We are sorry for the interruption.",
		endedSubject: "We have ended your contract", ended: "The bank reports that the owner of the card did not pay us. So we have ended your contract, and all that you had with us stays suspended.",
		endedBack: "We give %s back to the card or the account with which it was paid. That takes a few days.",
		credit:    "The bank reports that the owner of the card did not pay",
	},
	"de": { //nolint:gosec // words, and no credentials
		reason:  "Die Bank meldet, dass die Zahlung für die Rechnung %s nicht von der Person kam, der die Karte gehört. Deshalb hat Innkeeper dies automatisch gesperrt. Ihr Anbieter sieht es sich an. Bitte schreiben Sie ihm, wenn Sie selbst bezahlt haben.",
		subject: "Wir haben Ihr Hosting vorerst gesperrt", bank: "Die Bank meldet, dass die Zahlung von %s für die Rechnung %s nicht von der Person kam, der die Karte gehört.", taken: "Die Bank hat das Geld von uns zurückgeholt.",
		stopped:       "Deshalb hat unser System alles, was Sie bei uns haben, automatisch gesperrt. Ihre Websites zeigen, dass sie nicht erreichbar sind, und niemand kann sich dort anmelden. Es wurde nichts gelöscht, und eingehende E-Mails werden aufbewahrt. Jemand von uns sieht es sich an.",
		back:          "Wenn Sie selbst bezahlt haben, ist das ein Irrtum: Bitte sagen Sie das Ihrer Bank, und schreiben Sie uns%s. Dann geben wir alles wieder frei.",
		goesOnSubject: "Ihr Hosting läuft weiter", goesOn: "Wir haben uns angesehen, was Ihre Bank zu Ihrer Zahlung gemeldet hat, und es ist alles in Ordnung. Alles, was Sie bei uns haben, läuft wieder. Die Unterbrechung tut uns leid.",
		endedSubject: "Wir haben Ihren Vertrag beendet", ended: "Die Bank meldet, dass die Zahlung an uns nicht von der Person kam, der die Karte gehört. Deshalb haben wir Ihren Vertrag beendet. Alles, was Sie bei uns hatten, bleibt gesperrt.",
		endedBack: "Wir geben %s auf die Karte oder das Konto zurück, von dem bezahlt wurde. Das dauert ein paar Tage.",
		credit:    "Die Bank meldet, dass die Zahlung nicht von der Person kam, der die Karte gehört",
	},
}

func warnedFor(language string) warnedWords {
	if w, ok := warnedIn[language]; ok {
		return w
	}
	return warnedIn[Usual]
}

// Warned is what a customer is written whose bank says that somebody else paid.
type Warned struct {
	Language string
	// Number is that of the bill, and Sum what was paid for it.
	Number string
	Sum    *salesv1.Money
	// Taken says that the bank has taken the money back.
	Taken bool
	// Back is what the host gives back. Nil for nothing.
	Back *salesv1.Money
	// Email is where the host reads emails, and Host who writes.
	Email, Host string
}

// WarnedReason is what a project's people read of why it is suspended.
func WarnedReason(language, number string) string {
	return fmt.Sprintf(warnedFor(language).reason, number)
}

// WarnedCredit is why a bill comes back.
func WarnedCredit(language string) string { return warnedFor(language).credit }

// Suspended says that all of theirs stands still.
func (x Warned) Suspended() (subject, text string) {
	w := warnedFor(x.Language)
	taken, to := "", ""
	if x.Taken {
		taken = w.taken
	}
	if x.Email != "" {
		to = ": " + x.Email
	}
	return w.subject, write(wordsIn(x.Language), x.Host, fmt.Sprintf(w.bank, Money(x.Language, x.Sum), x.Number), taken, w.stopped, fmt.Sprintf(w.back, to))
}

// GoesOn says that all is well.
func (x Warned) GoesOn() (subject, text string) {
	w := warnedFor(x.Language)
	return w.goesOnSubject, write(wordsIn(x.Language), x.Host, w.goesOn)
}

// Ended says that the money goes back, and that all of theirs has ended.
func (x Warned) Ended() (subject, text string) {
	w := warnedFor(x.Language)
	back := ""
	if x.Back.GetUnits() > 0 {
		back = fmt.Sprintf(w.endedBack, Money(x.Language, x.Back))
	}
	return w.endedSubject, write(wordsIn(x.Language), x.Host, w.ended, back, cmp.Or(x.Email))
}
