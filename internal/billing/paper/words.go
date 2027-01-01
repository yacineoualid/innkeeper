// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales/voucher"
)

//go:generate node countries.mjs en de

// Usual is the language of papers if nobody chose one.
const Usual = "en"

// words are what a paper and its email say in a language.
type words struct {
	// countries are the names of countries.
	countries map[string]string

	invoice, creditNote                     string
	number, date, due, theirNumber          string
	reference                               string
	what, quantity, one, tax, amount        string
	net, total, back, paid, toPay           string
	onNet                                   string // "%s on %s", a tax and its net
	vat                                     string
	takesBack                               string // number and date of the bill
	opening                                 string // before the number of a bill that another program wrote
	openingIs                               string // that number, and its date
	mailOpening                             string // that number, its date, and how much
	reverse, outside                        string
	sameDay                                 string
	homeTax                                 string // the tax, the rate, its day
	pay, covered, moving                    string // the amount and the day; nothing; nothing
	holder, account, iban, bankCode, bic    string
	bank, scan, fee, hadBack, less          string
	taxNumber, vatNumber, page              string
	period                                  string // two days
	mailInvoice, mailCredit, mailCreditRest string
	mailSubject, mailGreeting, mailAll      string
	mailPay, mailPayOnly                    string // with the transfer above it, and without
	payIt                                   string // the button, with the sum

	// decimal and group stand in numbers, and symbolAfter says where that of a currency is.
	decimal, group string
	symbolAfter    bool
	percent        string
	day            string // of the month, its name, the year
	months         [12]string
}

var languages = map[string]*words{
	"en": {
		countries: countries["en"],
		invoice:   "Invoice", creditNote: "Credit note",
		number: "Number", date: "Date", due: "To be paid by", theirNumber: "Your VAT number", reference: "Reference",
		what: "Description", quantity: "Quantity", one: "Unit price", tax: "Tax", amount: "Amount",
		net: "Without tax", total: "Total", back: "Taken back", paid: "Paid from your credit", toPay: "To be paid",
		onNet: "%s on %s", vat: "VAT",
		takesBack: "It takes back invoice %s of %s, or a part of it. What was paid for that part is your credit.",
		opening:   "Open from invoice",
		openingIs: "This is what is still to be paid of invoice %s of %s, which you have already. It is no new invoice: what it is for, and the taxes, are on that one.",
		reverse:   "Reverse charge: the customer pays the VAT.",
		outside:   "Not subject to VAT here: the place of supply is where the customer is.",
		sameDay:   "Where no days are named, the day of supply is the day of this paper.",
		homeTax:   "The tax is %s, at the rate %s of the European Central Bank of %s.",
		scan:      "Or scan this with your banking app",
		fee:       "%s, fee at the beginning", hadBack: "%s, getting it back", less: "%s, less %s (%s)",
		pay: "Please transfer %s by %s:", covered: "Nothing is to be paid any more.",
		moving: "Your payment is on its way. You need not do anything.",
		holder: "To", account: "Account", iban: "IBAN", bankCode: "Bank code", bic: "BIC", bank: "Bank",
		taxNumber: "Tax number", vatNumber: "VAT number", page: "Page %d of %d", period: "%s to %s",
		mailSubject: "%s %s from %s", mailGreeting: "Hello,",
		mailInvoice:    "Here is invoice %s of %s for %s.",
		mailCredit:     "Here is credit note %s of %s for %s. It takes back invoice %s, or a part of it.",
		mailCreditRest: "What you paid for it is your credit. It pays your next invoice.",
		mailOpening:    "Of invoice %s of %s, %s are still to be paid. You have that invoice already.",
		mailAll:        "All your invoices are here: %s",
		mailPay:        "Or pay it by card and in other ways here: %s",
		mailPayOnly:    "You can pay it by card and in other ways here: %s",
		payIt:          "Pay %s",
		decimal:        ".", group: ",", percent: "%", day: "%d %s %d",
		months: [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	},
	// In Germany, a "Gutschrift" is an invoice that the buyer writes. What takes an invoice
	// back is a "Rechnungskorrektur".
	"de": { //nolint:gosec // words, and no credentials
		countries: countries["de"],
		invoice:   "Rechnung", creditNote: "Rechnungskorrektur",
		number: "Nummer", date: "Datum", due: "Zahlbar bis", theirNumber: "Ihre USt-IdNr.", reference: "Verwendungszweck",
		what: "Leistung", quantity: "Menge", one: "Einzelpreis", tax: "Steuer", amount: "Betrag",
		net: "Nettobetrag", total: "Gesamtbetrag", back: "Korrekturbetrag", paid: "Mit Guthaben bezahlt", toPay: "Zu zahlen",
		onNet: "%s auf %s", vat: "Umsatzsteuer",
		takesBack: "Korrektur der Rechnung %s vom %s, ganz oder zum Teil. Was dafür schon bezahlt wurde, ist Ihr Guthaben.",
		opening:   "Offen aus Rechnung",
		openingIs: "Das ist noch offen aus der Rechnung %s vom %s, die Sie bereits haben. Dies ist keine neue Rechnung: Leistungen und Steuern stehen auf der alten.",
		reverse:   "Steuerschuldnerschaft des Leistungsempfängers (reverse charge).",
		outside:   "Hier nicht steuerbar: Der Ort der Leistung liegt im Land des Kunden.",
		sameDay:   "Wo kein Zeitraum genannt ist, entspricht das Leistungsdatum dem Datum dieses Belegs.",
		homeTax:   "Die Steuer beträgt %s, zum Kurs %s der Europäischen Zentralbank vom %s.",
		scan:      "Oder mit der Banking-App scannen",
		fee:       "%s, einmalig zu Beginn", hadBack: "%s, Zurückholen", less: "%s, abzüglich %s (%s)",
		pay: "Bitte überweisen Sie %s bis zum %s:", covered: "Es ist nichts mehr zu zahlen.",
		moving: "Ihre Zahlung ist unterwegs. Sie müssen nichts tun.",
		holder: "Empfänger", account: "Konto", iban: "IBAN", bankCode: "Bankleitzahl", bic: "BIC", bank: "Bank",
		taxNumber: "Steuernummer", vatNumber: "USt-IdNr.", page: "Seite %d von %d", period: "%s bis %s",
		mailSubject: "%s %s von %s", mailGreeting: "Guten Tag,",
		mailInvoice:    "anbei erhalten Sie die Rechnung %s vom %s über %s.",
		mailCredit:     "anbei erhalten Sie die Rechnungskorrektur %s vom %s über %s. Sie korrigiert die Rechnung %s, ganz oder zum Teil.",
		mailCreditRest: "Was Sie dafür schon bezahlt haben, ist Ihr Guthaben. Es wird mit der nächsten Rechnung verrechnet.",
		mailOpening:    "aus der Rechnung %s vom %s sind noch %s offen. Die Rechnung selbst haben Sie bereits.",
		mailAll:        "Alle Ihre Rechnungen finden Sie hier: %s",
		mailPay:        "Oder bezahlen Sie hier mit Karte und auf anderen Wegen: %s",
		mailPayOnly:    "Hier können Sie mit Karte und auf anderen Wegen bezahlen: %s",
		payIt:          "%s bezahlen",
		decimal:        ",", group: ".", symbolAfter: true, percent: "\u00A0%", day: "%d. %s %d",
		months: [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
	},
}

// Languages returns the codes of the languages that papers come in.
func Languages() []string {
	out := make([]string, 0, len(languages))
	for l := range languages {
		out = append(out, l)
	}
	slices.Sort(out)
	return out
}

// Known reports whether papers come in a language.
func Known(code string) bool { return languages[code] != nil }

// Country is the name of a country in a language.
func Country(language, code string) string {
	w := languages[language]
	if w == nil {
		w = languages[Usual]
	}
	return w.country(code)
}

// Back is what a bill says of the fee for getting a domain back.
func Back(language, what string) string { return fmt.Sprintf(wordsIn(language).hadBack, what) }

// Fee is what a bill says of the fee with which something begins.
func Fee(language, what string) string { return fmt.Sprintf(wordsIn(language).fee, what) }

// Less is what a bill says of something for which somebody pays less with a voucher.
func Less(language, what string, l voucher.Less, code string) string {
	w := wordsIn(language)
	off := voucher.PercentText(l.Percent, w.decimal) + w.percent
	if l.Kind == voucher.Amount {
		off = w.money(&salesv1.Money{Units: l.Amount.Units(), Currency: l.Amount.Currency()})
	}
	return fmt.Sprintf(w.less, what, off, code)
}

func wordsIn(code string) *words {
	if w := languages[code]; w != nil {
		return w
	}
	return languages[Usual]
}

var symbols = map[string]string{"EUR": "€", "GBP": "£", "USD": "$"}

// money writes an amount as people read it: €1,234.50, or 1.234,50 €.
func (w *words) money(m *salesv1.Money) string {
	a, err := money.New(m.GetUnits(), m.GetCurrency())
	if err != nil {
		return ""
	}
	text, _, _ := strings.Cut(a.String(), " ")
	text = w.figure(text)
	s, ok := symbols[m.GetCurrency()]
	if !ok {
		s = m.GetCurrency()
	}
	switch {
	case w.symbolAfter:
		return text + "\u00A0" + s
	case !ok:
		return s + "\u00A0" + text
	}
	return s + text
}

// figure writes a number such as 1234.50 with the signs of the language.
func (w *words) figure(plain string) string {
	whole, rest, has := strings.Cut(plain, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 && whole[i-1] != '-' {
			b.WriteString(w.group)
		}
		b.WriteRune(c)
	}
	if has {
		b.WriteString(w.decimal + rest)
	}
	return b.String()
}

// rate writes hundredths of a percent.
func (w *words) rate(hundredths uint32) string {
	text := strconv.FormatFloat(float64(hundredths)/100, 'f', -1, 64)
	return strings.Replace(text, ".", w.decimal, 1) + w.percent
}

// exact writes a rate in percent that has as many digits as it needs, such as "6.875".
func (w *words) exact(percent string) string {
	return strings.Replace(percent, ".", w.decimal, 1) + w.percent
}

// rateOf is what a line is taxed with, by all places together.
func (w *words) rateOf(t *billingv1.InvoiceTax) string {
	if t.GetTax().GetKind() != salesv1.SaleKind_SALE_KIND_ASKED {
		return w.rate(t.GetTax().GetRate())
	}
	all, digits := new(big.Rat), 0
	for _, p := range t.GetPlaces() {
		one, ok := new(big.Rat).SetString(p.GetRate())
		if !ok {
			return "" // the places are named below
		}
		_, rest, _ := strings.Cut(p.GetRate(), ".")
		all, digits = all.Add(all, one), max(digits, len(rest))
	}
	text := all.FloatString(digits)
	if digits > 0 {
		text = strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
	}
	return w.exact(text)
}

// on writes a day.
func (w *words) on(t time.Time) string {
	return fmt.Sprintf(w.day, t.Day(), w.months[t.Month()-1], t.Year())
}

// country is the name of a country.
func (w *words) country(code string) string {
	return cmp.Or(w.countries[code], code)
}

// taxName is what a tax is called: people in Germany do not know it as VAT.
func (w *words) taxName(t *salesv1.Tax) string {
	name := t.GetName()
	if name == "VAT" {
		name = w.vat
	}
	return w.rate(t.GetRate()) + " " + name
}

// TaxText says how a price is taxed: what tax is in it, such as "19% VAT", or why there is none.
// Both are empty where nobody knows of a tax, and note is what a small enterprise says.
func TaxText(language string, t *salesv1.Tax, note string) (with, without string) {
	w := wordsIn(language)
	switch t.GetKind() {
	case salesv1.SaleKind_SALE_KIND_REVERSE:
		return "", spaced(w.reverse)
	case salesv1.SaleKind_SALE_KIND_OUTSIDE:
		return "", spaced(w.outside)
	case salesv1.SaleKind_SALE_KIND_EXEMPT:
		return "", note
	case salesv1.SaleKind_SALE_KIND_HOME, salesv1.SaleKind_SALE_KIND_ABROAD, salesv1.SaleKind_SALE_KIND_OWN:
		if t.GetRate() > 0 {
			return spaced(w.taxName(t)), ""
		}
	}
	return "", ""
}
