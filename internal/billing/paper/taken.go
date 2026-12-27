// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// takenWords are about ways to pay that are kept, and what is taken from them (ADR-0049).
type takenWords struct {
	card, account, other, wallet                 string
	agree                                        string
	keptSubject, kept, keptEnd                   string
	paidSubject, paid                            string
	refusedSubject, refused, see, another, again string
	retry, will, nothing                         string
}

var takenIn = map[string]takenWords{
	"en": { //nolint:gosec // words, and no credentials
		card: "%s card ending in %s", account: "bank account ending in %s", other: "%s", wallet: "%s account",
		agree:       "I allow %s to take the sum of each of my invoices from this on the day on which it is due. I get each invoice by email before that. I can stop this at any time in the panel.",
		keptSubject: "Your invoices are now paid by themselves", kept: "From now on, %s takes the sum of each of your invoices from your %s, on the day on which it is due. You get each invoice before that.",
		keptEnd:     "You can change or stop this at any time: %s",
		paidSubject: "Paid: invoice %s", paid: "%s for invoice %s were paid with your %s. Thank you.",
		refusedSubject: "Invoice %s could not be paid", refused: "We wanted to take %s for invoice %s from your %s, and your bank refused.",
		see:     "It wants to see you before it pays. That takes a minute, here: %s",
		another: "It does not pay with it any more. Please pay in another way, and choose there that it is kept for the next invoices: %s",
		again:   "One reason can be that there was not enough money. You can pay the invoice here, also in another way: %s",
		retry:   "If it is not paid by then, we will try once more on %s.",
		will:    "%s will be taken from your %s on %s.", nothing: "You need not do anything.",
	},
	"de": { //nolint:gosec // words, and no credentials
		card: "%s-Karte mit den Endziffern %s", account: "Bankkonto mit den Endziffern %s", other: "%s", wallet: "%s-Konto",
		agree:       "Ich erlaube %s, den Betrag jeder meiner Rechnungen an dem Tag, an dem sie fällig ist, hiervon einzuziehen. Ich erhalte jede Rechnung vorher per E-Mail. Ich kann das jederzeit im Panel beenden.",
		keptSubject: "Ihre Rechnungen werden jetzt automatisch bezahlt", kept: "Ab jetzt zieht %s den Betrag jeder Ihrer Rechnungen an dem Tag, an dem sie fällig ist, von Ihnen ein: %s. Sie erhalten jede Rechnung vorher.",
		keptEnd:     "Sie können das jederzeit ändern oder beenden: %s",
		paidSubject: "Bezahlt: Rechnung %s", paid: "%s für die Rechnung %s wurden bezahlt: %s. Vielen Dank.",
		refusedSubject: "Die Rechnung %s konnte nicht bezahlt werden", refused: "Wir wollten %s für die Rechnung %s einziehen: %s. Ihre Bank hat das abgelehnt.",
		see:     "Sie möchte vorher eine Bestätigung von Ihnen. Das dauert eine Minute, hier: %s",
		another: "Sie zahlt damit nicht mehr. Bitte bezahlen Sie auf einem anderen Weg, und wählen Sie dort, dass er für die nächsten Rechnungen gespeichert wird: %s",
		again:   "Ein Grund kann sein, dass nicht genug Geld da war. Sie können die Rechnung hier bezahlen, auch auf einem anderen Weg: %s",
		retry:   "Wenn sie bis dahin nicht bezahlt ist, versuchen wir es am %s noch einmal.",
		will:    "%s werden am %s eingezogen: %s.", nothing: "Sie müssen nichts tun.",
	},
}

func takenFor(language string) takenWords {
	if w, ok := takenIn[language]; ok {
		return w
	}
	return takenIn[Usual]
}

// brands are names that are not written as their first letter in capitals.
var brands = map[string]string{
	"amex": "American Express", "jcb": "JCB", "unionpay": "UnionPay", "cartes_bancaires": "Cartes Bancaires", "diners": "Diners Club", "eftpos_au": "eftpos", "mastercard": "Mastercard",
	"paypal": "PayPal", "revolut_pay": "Revolut Pay", "amazon_pay": "Amazon Pay", "us_bank_account": "bank account", "twint": "TWINT",
}

func title(word string) string {
	if b := brands[word]; b != "" {
		return b
	}
	word = strings.ReplaceAll(word, "_", " ")
	if word == "" {
		return ""
	}
	return strings.ToUpper(word[:1]) + word[1:]
}

// WayName is what people call a way to pay, such as "Visa card ending in 4242".
func WayName(language string, way *billingv1.Way) string {
	w := takenFor(language)
	switch {
	case way.GetKind() == "card":
		return fmt.Sprintf(w.card, title(cmp.Or(way.GetBrand(), "credit")), way.GetLast4())
	case way.GetLast4() != "":
		return fmt.Sprintf(w.account, way.GetLast4())
	case way.GetKind() == "paypal", way.GetKind() == "link":
		return fmt.Sprintf(w.wallet, title(way.GetKind()))
	}
	return fmt.Sprintf(w.other, title(way.GetKind()))
}

// Agreement is what somebody agrees to who has a way to pay kept.
func Agreement(language, host string) string { return fmt.Sprintf(takenFor(language).agree, host) }

// TakenLetter is what customers are written about the way to pay that they keep.
type TakenLetter struct {
	Language string
	Way      *billingv1.Way
	// Number is that of the bill, and Sum what was taken for it. Empty for a letter that says
	// that the way is kept now.
	Number string
	Sum    *salesv1.Money
	// Next is empty if it worked, and otherwise what helps: "see", "another" or "again".
	Next string
	// Again is the day on which it is tried once more. Nil for not at all.
	Again *time.Time
	// Link is where they pay, or change the way, and Host who writes.
	Link, Host string
}

// Letter writes it.
func (t TakenLetter) Letter() (subject, text string) {
	w, l, way := takenFor(t.Language), wordsIn(t.Language), WayName(t.Language, t.Way)
	var b strings.Builder
	b.WriteString(l.mailGreeting + "\n\n")
	switch t.Next {
	case "":
		if t.Number == "" {
			subject = w.keptSubject
			b.WriteString(fmt.Sprintf(w.kept, t.Host, way) + "\n\n" + fmt.Sprintf(w.keptEnd, t.Link) + "\n")
			break
		}
		subject = fmt.Sprintf(w.paidSubject, t.Number)
		b.WriteString(fmt.Sprintf(w.paid, l.money(t.Sum), t.Number, way) + "\n\n" + fmt.Sprintf(l.mailAll, t.Link) + "\n")
	default:
		subject = fmt.Sprintf(w.refusedSubject, t.Number)
		next := map[string]string{"see": w.see, "another": w.another}[t.Next]
		b.WriteString(fmt.Sprintf(w.refused, l.money(t.Sum), t.Number, way) + "\n\n" + fmt.Sprintf(cmp.Or(next, w.again), t.Link) + "\n")
		if t.Again != nil {
			b.WriteString("\n" + fmt.Sprintf(w.retry, l.on(*t.Again)) + "\n")
		}
	}
	b.WriteString("\n" + t.Host + "\n")
	return strings.ReplaceAll(subject, "\u00A0", " "), strings.ReplaceAll(b.String(), "\u00A0", " ")
}

// willTake says in a bill's email that nobody has to do anything, or that the card ends before
// that day. all is where they can enter another one.
func willTake(language string, sum *salesv1.Money, way *billingv1.Way, on time.Time, all string) string {
	w, l := takenFor(language), wordsIn(language)
	after := w.nothing
	if endsBefore(way, on) && all != "" {
		after = fmt.Sprintf(lateFor(language).cardEnds, all)
	}
	if language == "de" {
		return fmt.Sprintf(w.will, l.money(sum), l.on(on), WayName(language, way)) + " " + after
	}
	return fmt.Sprintf(w.will, l.money(sum), WayName(language, way), l.on(on)) + " " + after
}
