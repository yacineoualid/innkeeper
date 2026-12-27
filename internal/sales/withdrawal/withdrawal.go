// SPDX-License-Identifier: AGPL-3.0-only

// Package withdrawal has the model text with which consumers in the EU are told how to
// withdraw from a contract, and the form for it: annex I of Directive 2011/83/EU, as directives
// 2019/2161 and 2023/2673 changed it. Whoever uses it as it is, and fills it in right, has told
// them what the law wants (article 6(4)). So nothing in it is put in other words.
package withdrawal

import (
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/tax"
)

// About is what is filled in.
type About struct {
	// Name, Address, Phone and Email are those of the seller. The address is in one line.
	Name, Address, Phone, Email string
	// URL is where the function to withdraw is.
	URL string
}

// who is the seller as the text has it: name, address, telephone and email.
func (a About) who(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

// Text is the model text for a contract about services, with the form at its end.
type Text struct{ Name, Body string }

type model struct{ name, body string }

var models = map[string]model{
	"en": {
		name: "Withdrawal within 14 days",
		body: `# Model instructions on withdrawal

## Right of withdrawal

You have the right to withdraw from this contract within 14 days without giving any reason.

The withdrawal period will expire after 14 days from the day of the conclusion of the contract.

To exercise the right of withdrawal, you must inform us ([who]) of your decision to withdraw from this contract by an unequivocal statement (e.g. a letter sent by post or email). You may use the attached model withdrawal form, but it is not obligatory.

You can also exercise your right of withdrawal online at [url]. If you use this online feature, we will send you an acknowledgement of receipt of the withdrawal on a durable medium (e.g. by email), including its content and the date and time of its submission, without undue delay.

To meet the withdrawal deadline, it is sufficient for you to send your communication concerning your exercise of the right of withdrawal before the withdrawal period has expired.

## Effects of withdrawal

If you withdraw from this contract, we shall reimburse to you all payments received from you, including the costs of delivery (with the exception of the supplementary costs resulting from your choice of a type of delivery other than the least expensive type of standard delivery offered by us), without undue delay and in any event not later than 14 days from the day on which we are informed about your decision to withdraw from this contract. We will carry out such reimbursement using the same means of payment as you used for the initial transaction, unless you have expressly agreed otherwise; in any event, you will not incur any fees as a result of such reimbursement.

If you requested to begin the performance of services during the withdrawal period, you shall pay us an amount which is in proportion to what has been provided until you have communicated us your withdrawal from this contract, in comparison with the full coverage of the contract.

# Model withdrawal form

(complete and return this form only if you wish to withdraw from the contract)

- To [form]:
- I/We (*) hereby give notice that I/We (*) withdraw from my/our (*) contract for the provision of the following service:
- Ordered on:
- Name of consumer(s):
- Address of consumer(s):
- Signature of consumer(s) (only if this form is notified on paper):
- Date:

(*) Delete as appropriate.
`,
	},
	"de": {
		name: "Widerrufsbelehrung",
		body: `# Widerrufsbelehrung

## Widerrufsrecht

Sie haben das Recht, binnen vierzehn Tagen ohne Angabe von Gründen diesen Vertrag zu widerrufen.

Die Widerrufsfrist beträgt vierzehn Tage ab dem Tag des Vertragsabschlusses.

Um Ihr Widerrufsrecht auszuüben, müssen Sie uns ([who]) mittels einer eindeutigen Erklärung (z. B. mit der Post versandter Brief oder E-Mail) über Ihren Entschluss, diesen Vertrag zu widerrufen, informieren. Sie können dafür das beigefügte Muster-Widerrufsformular verwenden, das jedoch nicht vorgeschrieben ist.

Sie können Ihr Widerrufsrecht auch online unter [url] ausüben. Wenn Sie diese Online-Funktion nutzen, übermitteln wir Ihnen auf einem dauerhaften Datenträger (z. B. durch eine E-Mail) unverzüglich eine Eingangsbestätigung mit Informationen zum Inhalt der Widerrufserklärung sowie dem Datum und der Uhrzeit ihres Eingangs.

Zur Wahrung der Widerrufsfrist reicht es aus, dass Sie die Mitteilung über die Ausübung des Widerrufsrechts vor Ablauf der Widerrufsfrist absenden.

## Folgen des Widerrufs

Wenn Sie diesen Vertrag widerrufen, haben wir Ihnen alle Zahlungen, die wir von Ihnen erhalten haben, einschließlich der Lieferkosten (mit Ausnahme der zusätzlichen Kosten, die sich daraus ergeben, dass Sie eine andere Art der Lieferung als die von uns angebotene, günstigste Standardlieferung gewählt haben), unverzüglich und spätestens binnen vierzehn Tagen ab dem Tag zurückzuzahlen, an dem die Mitteilung über Ihren Widerruf dieses Vertrags bei uns eingegangen ist. Für diese Rückzahlung verwenden wir dasselbe Zahlungsmittel, das Sie bei der ursprünglichen Transaktion eingesetzt haben, es sei denn, mit Ihnen wurde ausdrücklich etwas anderes vereinbart; in keinem Fall werden Ihnen wegen dieser Rückzahlung Entgelte berechnet.

Haben Sie verlangt, dass die Dienstleistungen während der Widerrufsfrist beginnen soll, so haben Sie uns einen angemessenen Betrag zu zahlen, der dem Anteil der bis zu dem Zeitpunkt, zu dem Sie uns von der Ausübung des Widerrufsrechts hinsichtlich dieses Vertrags unterrichten, bereits erbrachten Dienstleistungen im Vergleich zum Gesamtumfang der im Vertrag vorgesehenen Dienstleistungen entspricht.

# Muster-Widerrufsformular

(Wenn Sie den Vertrag widerrufen wollen, dann füllen Sie bitte dieses Formular aus und senden Sie es zurück)

- An [form]:
- Hiermit widerrufe(n) ich/wir (*) den von mir/uns (*) abgeschlossenen Vertrag über die Erbringung der folgenden Dienstleistung:
- Bestellt am:
- Name des/der Verbraucher(s):
- Anschrift des/der Verbraucher(s):
- Unterschrift des/der Verbraucher(s) (nur bei Mitteilung auf Papier):
- Datum:

(*) Unzutreffendes streichen.
`,
	},
}

// For returns the text in a language, or false if there is none in it.
func For(language string, a About) (Text, bool) {
	m, ok := models[language]
	if !ok {
		return Text{}, false
	}
	fill := strings.NewReplacer("[who]", a.who(a.Name, a.Address, a.Phone, a.Email), "[form]", a.who(a.Name, a.Address, a.Email), "[url]", a.URL)
	return Text{Name: m.name, Body: fill.Replace(m.body)}, true
}

// Applies reports whether the law of a country has consumers told who sells, and lets them
// withdraw within 14 days: that of the EU and its neighbours, and of the United Kingdom.
func Applies(country string) bool {
	return tax.InEU(country) || slices.Contains([]string{"GB", "IS", "LI", "NO"}, country)
}

// days is how long they have, from the day after the contract.
const days = 14

// Last is the last day on which consumers can withdraw from a contract of a day. One that would
// be a Saturday or a Sunday is the Monday after it (Regulation 1182/71, article 3(4)). Public
// holidays are not known here: whoever is a day late because of one is for people to judge.
func Last(contract time.Time) time.Time {
	last := contract.AddDate(0, 0, days)
	switch last.Weekday() {
	case time.Saturday:
		return last.AddDate(0, 0, 2)
	case time.Sunday:
		return last.AddDate(0, 0, 1)
	}
	return last
}
