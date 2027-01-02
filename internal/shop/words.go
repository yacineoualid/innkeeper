// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/sales/voucher"
)

// All that has to stand next to the button of an order, and in the email that confirms it, is
// written here, once for both (ADR-0051, decisions 10, 11 and 17). What somebody saw is kept
// with their order.

type words struct {
	button string

	// Prices: %s is one with how often it is paid, such as "€6.50 a month".
	price, forGood, firstOne, firstOnes string
	once                                string
	taxIn, taxOut, noTax                string
	byMonth, fee, now, nowFor           string
	renews, monthly, longer, period     string

	terms, begin, renewal string

	each, first, some, name map[string]string

	lapsed string
	mail   letters
	domain domainWords

	manyCodes string
	// vouchers says why one cannot be used.
	vouchers map[voucher.Why]string
}

// letters are the emails about an order.
type letters struct {
	subject, thanks, ticked, transfer, site, look, account, again, withdraw, files string
	paidSubject, paid, lapsedSubject, lapsed                                       string
	bouncedSubject, bounced                                                        string
	// Somebody looks at it first, and did not accept it, or they changed their mind before.
	reviewSubject, review, reviewThen                                           string
	refusedSubject, refused, refusedAsk, moneyBack, cancelledSubject, cancelled string
	// The site is there: at which address, and what a domain still needs.
	bringSubject, bring, bringDomain                                                                   string
	readySubject, ready, readyWordPress, domain, domainWait, domainMove, domainProof, domainNot, panel string
	// What the buttons say.
	toOrder, toSite, toBring string
}

// problem is an error for whoever orders, in the language in which they do.
type problem struct {
	code   connect.Code
	en, de string
}

func (p problem) in(language string) error { return connect.NewError(p.code, p.words(language)) }

func (p problem) words(language string) string {
	if language == "de" {
		return p.de
	}
	return p.en
}

var (
	isClosed   = problem{connect.CodeFailedPrecondition, "this shop is closed", "dieser Shop ist geschlossen"}
	notSold    = problem{connect.CodeFailedPrecondition, "this is not on sale any more. Choose again", "das wird nicht mehr verkauft. Bitte wählen Sie neu"}
	soldOut    = problem{connect.CodeFailedPrecondition, "this is sold out at the moment. Write to us, or choose something else", "das ist gerade ausverkauft. Schreiben Sie uns, oder wählen Sie etwas anderes"}
	noText     = problem{connect.CodeNotFound, "there is no such text", "diesen Text gibt es nicht"}
	freeFirst  = problem{connect.CodeFailedPrecondition, "what costs nothing at the beginning cannot be ordered here yet. Write to us", "was am Anfang nichts kostet, kann hier noch nicht bestellt werden. Bitte schreiben Sie uns"}
	nobodyPays = problem{connect.CodeFailedPrecondition, "nobody can pay here now. Try again later, or write to us", "hier kann gerade niemand bezahlen. Versuchen Sie es später noch einmal, oder schreiben Sie uns"}
	otherSum   = problem{connect.CodeAborted, "something has changed since this page was opened. Look at it again, please", "seit diese Seite geöffnet wurde, hat sich etwas geändert. Bitte sehen Sie es sich noch einmal an"}
	notTicked  = problem{connect.CodeInvalidArgument, "tick all that is needed for the order", "setzen Sie bitte alle Häkchen, die für die Bestellung nötig sind"}
	noEmail    = problem{connect.CodeInvalidArgument, "enter your email address", "geben Sie Ihre E-Mail-Adresse ein"}
	noWay      = problem{connect.CodeFailedPrecondition, "this way to pay is not there now. Choose another one", "diese Zahlungsart gibt es gerade nicht. Bitte wählen Sie eine andere"}
	manyOrders = problem{connect.CodeResourceExhausted, "there were many orders from your address. Try again in some minutes", "es kamen viele Bestellungen von Ihrer Adresse. Versuchen Sie es in ein paar Minuten noch einmal"}
	noDomain   = problem{connect.CodeInvalidArgument, "enter a domain that you have, such as example.com, or leave it empty", "geben Sie eine Domain ein, die Ihnen gehört, zum Beispiel example.com, oder lassen Sie das Feld leer"}
	noAccount  = problem{connect.CodeFailedPrecondition, "the link to your panel is in our email", "der Link zu Ihrem Kundenbereich steht in unserer E-Mail"}
	// These are for customers who order something more.
	noDetails       = problem{connect.CodeFailedPrecondition, "enter your billing details first, with an email address: they are under What you have", "geben Sie zuerst Ihre Rechnungsdaten ein, mit einer E-Mail-Adresse: Sie finden sie unter What you have"}
	numbersWait     = problem{connect.CodeFailedPrecondition, "bills wait at the moment, as this was put back from a backup. Try again tomorrow, or write to us", "Rechnungen warten gerade, weil hier eine Sicherung zurückgespielt wurde. Versuchen Sie es morgen noch einmal, oder schreiben Sie uns"}
	firstOrderWaits = problem{connect.CodeFailedPrecondition, "your first order waits for its transfer. You can order more once the money is here", "Ihre erste Bestellung wartet noch auf die Überweisung. Sobald das Geld da ist, können Sie mehr bestellen"}
	payFirst        = problem{connect.CodeFailedPrecondition, "a bill of yours is late, and what it is for is suspended. Pay it first", "eine Ihrer Rechnungen ist überfällig, und das, wofür sie ist, ist gesperrt. Bitte bezahlen Sie sie zuerst"}
	resellsAlready  = problem{connect.CodeFailedPrecondition, "you are a reseller already. Under Products, you can change to another plan", "Sie sind schon Reseller. Unter Produkte können Sie in einen anderen Tarif wechseln"}
	askFirst        = problem{connect.CodeFailedPrecondition, "a project of yours is suspended because of what your bank says of a payment. Write to us first", "eines Ihrer Projekte ist gesperrt, weil Ihre Bank etwas zu einer Zahlung gemeldet hat. Bitte schreiben Sie uns zuerst"}
	notFromUs       = problem{connect.CodeFailedPrecondition, "somebody else looks after what you have here, and sells it to you. Write to them if you need more", "jemand anderes kümmert sich um das, was Sie hier haben, und verkauft es Ihnen. Bitte schreiben Sie dorthin, wenn Sie mehr brauchen"}

	notTaken   = problem{connect.CodeFailedPrecondition, "we cannot take an order from you here. If you think that this is a mistake, write to %s", "wir können hier keine Bestellung von Ihnen annehmen. Falls das ein Irrtum ist, schreiben Sie an %s"}
	noCancel   = problem{connect.CodeFailedPrecondition, "this order is not waiting any more, so it cannot be cancelled here", "diese Bestellung wartet nicht mehr und kann hier nicht mehr storniert werden"}
	manyNames  = problem{connect.CodeResourceExhausted, "you looked for many names in a short time. Try again in a minute", "Sie haben in kurzer Zeit nach vielen Namen gesucht. Versuchen Sie es in einer Minute noch einmal"}
	noIdeas    = problem{connect.CodeUnavailable, "we have no ideas right now. Think of a name yourself, and look whether it is free", "uns fällt gerade nichts ein. Denken Sie sich selbst einen Namen aus, und sehen Sie nach, ob er frei ist"}
	longAbout  = problem{connect.CodeInvalidArgument, "say in a few words what your site is about: at most 100 characters", "sagen Sie in ein paar Worten, worum es auf Ihrer Website geht: höchstens 100 Zeichen"}
	noneWith   = problem{connect.CodeFailedPrecondition, "no domain can be ordered with this", "dazu kann keine Domain bestellt werden"}
	manyPrices = problem{connect.CodeResourceExhausted, "too many prices were asked for. Try again in some minutes", "es wurden zu viele Preise abgefragt. Versuchen Sie es in ein paar Minuten noch einmal"}

	noOrder = problem{connect.CodeNotFound, "there is no order at this address", "unter dieser Adresse gibt es keine Bestellung"}
)

var in = map[string]words{
	"en": {
		button:    "Order with obligation to pay",
		price:     "Price: %s",
		forGood:   "Price: %s as long as you have it, with the voucher %s. Without it: %s",
		firstOne:  "Price: %[1]s for the first %[2]s, with the voucher %[3]s, and then %[4]s",
		firstOnes: "Price: %[1]s for the first %[5]d %[2]s, with the voucher %[3]s, and then %[4]s",
		once:      "%s, paid once",
		taxIn:     ", with %s.", taxOut: ", without tax: %s.", noTax: ".",
		byMonth: "That is %s a month.",
		fee:     "Once at the beginning: %s.",
		now:     "To pay now: %s.",
		nowFor:  "To pay now: %s, for %s to %s.",
		renews:  "It renews by itself %s, until you end it.",
		monthly: "You can end it whenever you like, to the end of the month that is paid for.",
		longer:  "You take it for %s at least. After that, you can end it whenever you like, with a month's notice.",
		period:  "You can end it whenever you like, to the end of the time that is paid for.",
		terms:   "I agree to: %s.",
		begin:   "I ask you to begin at once, and not only after the 14 days in which I can withdraw. If I withdraw, I pay for the time until then.",
		renewal: "I agree that it renews by itself at %s, until I end it.",
		each:    map[string]string{"month": "each month", "quarter": "every 3 months", "half_year": "every 6 months", "year": "each year", "two_years": "every 2 years", "three_years": "every 3 years"},
		first:   map[string]string{"month": "month", "quarter": "quarter", "half_year": "half year", "year": "year", "two_years": "two years", "three_years": "three years"},
		some:    map[string]string{"month": "months", "quarter": "quarters", "half_year": "half years", "year": "years", "two_years": "times two years", "three_years": "times three years"},
		name:    map[string]string{"quarter": "3 months", "half_year": "6 months", "year": "a year", "two_years": "2 years", "three_years": "2 years"},
		lapsed:  "No transfer came for this order, so it is over.",
		mail: letters{
			subject: "Your order %s at %s", thanks: "Thank you for your order. This is what you ordered:", ticked: "You agreed to this:",
			transfer: "Your site is made as soon as your transfer is here. The bill, which comes in another email, says where it goes. Please send it by %s. If it does not come, the order is over, and you owe nothing.",
			site:     "Your site is being made now.", look: "Here you see how it goes on:\n%s",
			account:     "You also get an email with a link to your panel. There you find your site, your bills, and how to end what you have.",
			again:       "You find it in your panel, too, together with its bill.",
			withdraw:    "If you change your mind: until %s, you can withdraw from the order, without a reason:\n%s",
			files:       "The texts that hold for it are attached.",
			paidSubject: "Your transfer for the order %s is here", paid: "Thank you: your transfer is here. Your site is being made now.",
			lapsedSubject: "Your order %s is over", lapsed: "No transfer came for your order %s of %s, so it is over. You owe nothing, and a credit note takes the bill back. If you sent the money in the last days, write to us, please.",
			bouncedSubject: "Your order %s was not paid", bounced: "Your bank did not pay the direct debit for your order %s. So nothing was ordered, and you owe nothing. If you still want it, please order again, and choose another way to pay.",
			reviewSubject: "Your order %s at %s has arrived", review: "Thank you for your order. It has arrived, and your payment, too. This is what you ordered:",
			reviewThen:     "Before we accept it, somebody here looks at it. That usually takes less than a working day. Then your site is made, and you get another email. If we cannot accept it, you get all of your money back.",
			refusedSubject: "Your order %s", refused: "We are sorry: we could not accept your order %s. So there is no contract, and nothing was made.",
			moneyBack:        "All of your money goes back to the card or account with which you paid. Banks take up to ten days for that.",
			refusedAsk:       "If you think that this is a mistake, write to %s.",
			cancelledSubject: "Your order %s is cancelled", cancelled: "You cancelled your order %s before we accepted it. So there is no contract, and nothing was made.",
			bringSubject: "Now bring your site here", bring: "The place for your site is ready. Now bring your site here:\n%s",
			bringDomain:  "Leave your domain as it is for now: your old site goes on, and nobody notices. Once your site is here, that page says what to change.",
			readySubject: "Your site is there", ready: "Your site is online:\n%s",
			readyWordPress: "WordPress is in it already. You sign in to it from your panel, without a password.",
			domain:         "To have it at %s, enter this where the DNS of the domain is:\n%s\n\n%s",
			domainWait:     "That takes up to some hours. Then it answers there, too.",
			domainMove:     "That takes up to some hours. Then open the site in your panel, and move WordPress to the domain.",
			domainProof:    "The first one shows us that the domain is yours: it led to our server already, before you ordered.",
			domainNot:      "%s could not be added to it. We look into that.",
			panel:          "Your panel:\n%s",
			toOrder:        "See how it goes on", toSite: "Open your site", toBring: "Bring your site here",
		},
		manyCodes: "too many vouchers were tried from your address: try again in an hour",
		vouchers: map[voucher.Why]string{
			voucher.Unknown: "there is no such voucher", voucher.Over: "this voucher does not hold any more", voucher.NotYet: "this voucher does not hold yet",
			voucher.UsedUp: "this voucher was used as often as it can be", voucher.OtherProduct: "this voucher is for something else", voucher.OtherPeriod: "this voucher is for another period",
			voucher.OtherCurrency: "this voucher is for prices in another currency", voucher.ForNew: "this voucher is for new customers", voucher.NoFeeThere: "this voucher takes the fee at the beginning off, and there is none",
		},
	},
	"de": {
		button:    "Zahlungspflichtig bestellen",
		price:     "Preis: %s",
		forGood:   "Preis: %s, solange Sie es haben, mit dem Gutschein %s. Ohne ihn: %s",
		firstOne:  "Preis: %[1]s für %[2]s, mit dem Gutschein %[3]s, danach %[4]s",
		firstOnes: "Preis: %[1]s für die ersten %[5]d %[2]s, mit dem Gutschein %[3]s, danach %[4]s",
		once:      "%s, einmalig",
		taxIn:     ", inklusive %s.", taxOut: ", ohne Steuer: %s.", noTax: ".",
		byMonth: "Das sind %s im Monat.",
		fee:     "Einmalig zu Beginn: %s.",
		now:     "Jetzt zu bezahlen: %s.",
		nowFor:  "Jetzt zu bezahlen: %s, für die Zeit vom %s bis zum %s.",
		renews:  "Der Vertrag verlängert sich von selbst %s, bis Sie ihn kündigen.",
		monthly: "Sie können jederzeit kündigen, zum Ende des bezahlten Monats.",
		longer:  "Die Mindestlaufzeit beträgt %s. Danach können Sie jederzeit mit einer Frist von einem Monat kündigen.",
		period:  "Sie können jederzeit kündigen, zum Ende des bezahlten Zeitraums.",
		terms:   "Ich stimme zu: %s.",
		begin:   "Ich verlange ausdrücklich, dass Sie sofort beginnen und nicht erst nach den 14 Tagen, in denen ich widerrufen kann. Wenn ich widerrufe, bezahle ich die Zeit bis dahin.",
		renewal: "Ich stimme zu, dass sich der Vertrag von selbst zum Preis von %s verlängert, bis ich ihn kündige.",
		each:    map[string]string{"month": "jeden Monat", "quarter": "alle 3 Monate", "half_year": "alle 6 Monate", "year": "jedes Jahr", "two_years": "alle 2 Jahre", "three_years": "alle 3 Jahre"},
		first:   map[string]string{"month": "den ersten Monat", "quarter": "das erste Quartal", "half_year": "das erste halbe Jahr", "year": "das erste Jahr", "two_years": "die ersten zwei Jahre", "three_years": "die ersten drei Jahre"},
		some:    map[string]string{"month": "Monate", "quarter": "Quartale", "half_year": "halben Jahre", "year": "Jahre", "two_years": "mal zwei Jahre", "three_years": "mal drei Jahre"},
		name:    map[string]string{"quarter": "3 Monate", "half_year": "6 Monate", "year": "ein Jahr", "two_years": "2 Jahre", "three_years": "2 Jahre"},
		lapsed:  "Für diese Bestellung kam keine Überweisung, deshalb ist sie erloschen.",
		mail: letters{
			subject: "Ihre Bestellung %s bei %s", thanks: "Vielen Dank für Ihre Bestellung. Das haben Sie bestellt:", ticked: "Dem haben Sie zugestimmt:",
			transfer: "Ihre Website wird eingerichtet, sobald Ihre Überweisung da ist. Die Rechnung kommt in einer eigenen E-Mail, darin steht, wohin das Geld geht. Bitte überweisen Sie bis zum %s. Kommt nichts an, erlischt die Bestellung, und Sie schulden nichts.",
			site:     "Ihre Website wird jetzt eingerichtet.", look: "Hier sehen Sie, wie es weitergeht:\n%s",
			account:     "Sie bekommen außerdem eine E-Mail mit einem Link zu Ihrem Kundenbereich. Dort finden Sie Ihre Website, Ihre Rechnungen und die Kündigung.",
			again:       "Das finden Sie auch in Ihrem Kundenbereich, zusammen mit der Rechnung.",
			withdraw:    "Falls Sie es sich anders überlegen: Bis zum %s können Sie die Bestellung widerrufen, ohne Angabe von Gründen:\n%s",
			files:       "Die Texte, die dafür gelten, sind angehängt.",
			paidSubject: "Ihre Überweisung zur Bestellung %s ist da", paid: "Vielen Dank, Ihre Überweisung ist da. Ihre Website wird jetzt eingerichtet.",
			lapsedSubject: "Ihre Bestellung %s ist erloschen", lapsed: "Für Ihre Bestellung %s vom %s kam keine Überweisung, deshalb ist sie erloschen. Sie schulden nichts, und eine Gutschrift nimmt die Rechnung zurück. Falls Sie das Geld in den letzten Tagen überwiesen haben, schreiben Sie uns bitte.",
			bouncedSubject: "Ihre Bestellung %s wurde nicht bezahlt", bounced: "Ihre Bank hat die Lastschrift für Ihre Bestellung %s nicht bezahlt. Deshalb wurde nichts bestellt, und Sie schulden nichts. Wenn Sie es noch möchten, bestellen Sie bitte noch einmal, und wählen Sie eine andere Zahlungsart.",
			reviewSubject: "Ihre Bestellung %s bei %s ist eingegangen", review: "Vielen Dank für Ihre Bestellung. Sie ist bei uns eingegangen, und Ihre Zahlung auch. Das haben Sie bestellt:",
			reviewThen:     "Bevor wir sie annehmen, sieht sie sich jemand von uns an. Das dauert meist weniger als einen Werktag. Dann wird Ihre Website eingerichtet, und Sie bekommen noch eine E-Mail. Falls wir die Bestellung nicht annehmen können, bekommen Sie Ihr ganzes Geld zurück.",
			refusedSubject: "Ihre Bestellung %s", refused: "Es tut uns leid: Wir konnten Ihre Bestellung %s nicht annehmen. Es gibt also keinen Vertrag, und es wurde nichts eingerichtet.",
			moneyBack:        "Ihr ganzes Geld geht zurück auf die Karte oder das Konto, mit dem Sie bezahlt haben. Banken brauchen dafür bis zu zehn Tage.",
			refusedAsk:       "Falls Sie das für einen Irrtum halten, schreiben Sie an %s.",
			cancelledSubject: "Ihre Bestellung %s ist storniert", cancelled: "Sie haben Ihre Bestellung %s storniert, bevor wir sie angenommen haben. Es gibt also keinen Vertrag, und es wurde nichts eingerichtet.",
			bringSubject: "Jetzt können Sie Ihre Website herbringen", bring: "Der Platz für Ihre Website ist bereit. Bringen Sie sie jetzt her:\n%s",
			bringDomain:  "Lassen Sie Ihre Domain vorerst, wie sie ist: Ihre bisherige Website läuft weiter, und niemand merkt etwas. Sobald Ihre Website hier ist, steht auf dieser Seite, was zu ändern ist.",
			readySubject: "Ihre Website ist da", ready: "Ihre Website ist online:\n%s",
			readyWordPress: "WordPress ist schon darin. Sie melden sich dort von Ihrem Kundenbereich aus an, ohne Passwort.",
			domain:         "Damit sie unter %s erreichbar ist, tragen Sie das dort ein, wo die DNS-Einträge der Domain sind:\n%s\n\n%s",
			domainWait:     "Das dauert bis zu einigen Stunden. Danach ist sie auch dort zu sehen.",
			domainMove:     "Das dauert bis zu einigen Stunden. Öffnen Sie dann die Website in Ihrem Kundenbereich, und ziehen Sie WordPress auf die Domain um.",
			domainProof:    "Der erste zeigt uns, dass die Domain Ihnen gehört: Sie führte schon vor Ihrer Bestellung zu unserem Server.",
			domainNot:      "%s konnte nicht eingetragen werden. Wir kümmern uns darum.",
			panel:          "Ihr Kundenbereich:\n%s",
			toOrder:        "Ansehen, wie es weitergeht", toSite: "Website öffnen", toBring: "Website herbringen",
		},
		manyCodes: "von Ihrer Adresse wurden zu viele Gutscheine probiert: Versuchen Sie es in einer Stunde noch einmal",
		vouchers: map[voucher.Why]string{
			voucher.Unknown: "diesen Gutschein gibt es nicht", voucher.Over: "dieser Gutschein gilt nicht mehr", voucher.NotYet: "dieser Gutschein gilt noch nicht",
			voucher.UsedUp: "dieser Gutschein wurde schon so oft benutzt, wie es geht", voucher.OtherProduct: "dieser Gutschein ist für etwas anderes", voucher.OtherPeriod: "dieser Gutschein ist für einen anderen Zeitraum",
			voucher.OtherCurrency: "dieser Gutschein ist für Preise in einer anderen Währung", voucher.ForNew: "dieser Gutschein ist für neue Kunden", voucher.NoFeeThere: "dieser Gutschein erlässt die Einrichtungsgebühr, und es gibt keine",
		},
	},
}

func wordsIn(language string) words {
	w, ok := in[language]
	if !ok {
		language = paper.Usual
		w = in[language]
	}
	w.domain = domainIn[language]
	return w
}

// deal is what the facts are written from.
type deal struct {
	language, product, description string
	period                         string
	each, later, fee, gross        *salesv1.Money
	// times is for how many periods each holds, and then comes later. Zero for all.
	times   int
	voucher string
	// tax says how it is taxed, such as "19% VAT". Untaxed says why it is not.
	tax, untaxed string
	// plusTax says that a tax of the USA comes on top of each price, and nowPlus that it is not
	// known yet for the first bill.
	plusTax, nowPlus bool
	byMonth          *salesv1.Money
	from, to         time.Time
	early            bool
	months           int
	// back says that it is a domain that they had.
	back bool
	// together says that it is one of two things, so that what is to pay now stands once, below both.
	together bool
}

// sum is what is to pay now for all that is ordered together.
func (d deal) sum() string {
	sum := paper.Money(d.language, d.gross)
	if d.nowPlus {
		sum += paper.PlusTax(d.language)
	}
	return fmt.Sprintf(wordsIn(d.language).domain.both, sum)
}

// facts are the lines right above the button.
func (d deal) facts() []string {
	w := wordsIn(d.language)
	every := func(m *salesv1.Money) string {
		out := paper.Every(d.language, m, d.period)
		if d.months == 0 {
			out = fmt.Sprintf(w.once, paper.Money(d.language, m))
		}
		if d.plusTax {
			out += paper.PlusTax(d.language)
		}
		return out
	}
	what := d.product
	if d.description != "" {
		what += ": " + d.description
	}
	out := []string{what}
	price := fmt.Sprintf(w.price, every(d.each))
	switch {
	case d.voucher == "" || same(d.each, d.later):
	case d.times == 0 && d.months > 0:
		price = fmt.Sprintf(w.forGood, every(d.each), d.voucher, every(d.later))
	case d.times == 1:
		price = fmt.Sprintf(w.firstOne, every(d.each), w.first[d.period], d.voucher, every(d.later))
	case d.times > 1:
		price = fmt.Sprintf(w.firstOnes, every(d.each), w.some[d.period], d.voucher, every(d.later), d.times)
	}
	switch {
	case d.tax != "":
		price += fmt.Sprintf(w.taxIn, d.tax)
	case d.untaxed != "":
		price += fmt.Sprintf(w.taxOut, strings.TrimRight(d.untaxed, ". "))
	default:
		price += w.noTax
	}
	out = append(out, price)
	if d.byMonth != nil {
		out = append(out, fmt.Sprintf(w.byMonth, paper.Money(d.language, d.byMonth)))
	}
	if d.fee != nil {
		fee := w.fee
		if d.back {
			fee = w.domain.backFee
		}
		out = append(out, fmt.Sprintf(fee, paper.Money(d.language, d.fee)))
	}
	sum := paper.Money(d.language, d.gross)
	if d.nowPlus {
		sum += paper.PlusTax(d.language)
	}
	switch {
	case d.together && d.months == 0:
		return out
	case d.together:
		out = append(out, fmt.Sprintf(w.domain.first, paper.Day(d.language, d.from), paper.Day(d.language, d.to)))
	case d.months == 0:
		return append(out, fmt.Sprintf(w.now, sum))
	default:
		out = append(out, fmt.Sprintf(w.nowFor, sum, paper.Day(d.language, d.from), paper.Day(d.language, d.to)))
	}
	out = append(out, fmt.Sprintf(w.renews, w.each[d.period]))
	switch {
	case d.months == 1:
		out = append(out, w.monthly)
	case d.early && d.back: // its first year began when it ran out
		out = append(out, fmt.Sprintf(w.domain.backUntil, paper.Day(d.language, d.to)))
	case d.early:
		out = append(out, fmt.Sprintf(w.longer, w.name[d.period]))
	default:
		out = append(out, w.period)
	}
	return out
}

func same(a, b *salesv1.Money) bool {
	return a.GetUnits() == b.GetUnits() && a.GetCurrency() == b.GetCurrency()
}
