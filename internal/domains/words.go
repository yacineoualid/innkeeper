// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// words are what customers read of their domains by email and on credit notes.
type words struct {
	ready, until, theirs                 string
	site, moves, leftOut, project        string
	servers                              string
	proof, proofBy                       string
	panel                                string
	lost, sorry, ended, moneyBack, other string
	noMoney                              string
	why                                  map[lostWhy]string
	reason                               string

	// What is written to all owners once somebody changed something. by says who and when, and lookAt
	// where they see it.
	by, lookAt                       string
	toLeadSubject, toLeadText        string
	leadSigned, leadSoon             string
	leadsSubject, leadsText          string
	staysSubject, staysText          string
	backSubject, backText            string
	inProject                        string
	holderSubject, holderText        string
	unlockedSubject, unlockedText    string
	codeSubject, codeText, codeAfter string
	goneSubject, goneText, goneDNS   string
	goneReason                       string

	// What is written to all owners of one that ends, that ran out, and that is back.
	endsSubject, endsContract, endsUnpaid, endsAfter string
	endsKeep, endsPay, endsMove                      string
	outSubject, outText, outBack                     string
	outEarly, outEarlyBy, outLater, outLateBy        string
	outPay, outNow, outOver, outCosts, outPaid       string
	outEnded, notBackSubject, notBack, yours         string
	isBackSubject, isBackText, isBackWorks           string
	isBackNowhere                                    string
	overSubject, overText, overLost                  string
	outReason                                        string
	wentBackSubject, wentBackText                    string
	stayEndSubject, stayEndText                      string
}

var in = map[string]words{
	"en": {
		ready: "%s is yours", until: "%s is registered for you, until %s for now.", theirs: "%s is registered for you.",
		site:    "Your site answers there as soon as the DNS has it and the certificate is there. That takes some minutes, and up to some hours for those who looked for it before.",
		moves:   "WordPress moves there by itself then. Until that, it is at the address that we gave it.",
		leftOut: "Your site could not be added to it: %s. You can do that in your panel, under Sites.",
		project: "Its DNS is in your panel, under Domains.", servers: "It leads to these name servers: %s.",
		proof: "Please look for an email of the registrar to %s, and confirm your address there. Otherwise the domain stops working.", proofBy: "Please look for an email of the registrar to %s, and confirm your address there by %s. Otherwise the domain stops working.",
		panel: "Your panel:\n%s",
		lost:  "%s could not be registered", sorry: "We are sorry: %s could not be registered. %s",
		ended:     "So this contract has ended, as if it had never been. A credit note takes the bill for it back.",
		moneyBack: "What you paid for it goes back to where it came from. Banks take up to ten days for that. If another bill of yours is open, it pays that one first.", noMoney: "You owe nothing for it.",
		other: "If you want another name, you find it in your panel:\n%s",
		why: map[lostWhy]string{
			lostTaken: "Somebody else was faster.", lostPremium: "The registry wants a price of its own for it.", lostCannot: "The registry does not give it out.", lostGivenUp: "The registry did not take the order.",
			lostNoPlace: "The hosting to which it was to lead is not there.",
		},
		reason: "The domain %s could not be registered.",

		by: "%s did that in your panel, on %s. If it should not be so, look there who has access, and put it right.", lookAt: "Your domains:\n%s",
		toLeadSubject: "%s is to lead elsewhere", toLeadText: "%s is to lead to %s.",
		leadSigned:   "Its DNS is signed, and everybody has to forget that first. So it takes about two days, and until then all stays as it is. You get an email once it is done.",
		leadSoon:     "That takes some minutes, and up to two days until everybody in the world has it.",
		leadsSubject: "%s leads there now", leadsText: "%s leads to %s now. It can take up to two days until everybody in the world has it.",
		inProject:   "the project %s",
		backSubject: "%s stays where it is", backText: "%s goes on leading to %s. What was to change is taken back.",
		staysSubject: "%s leads where it did", staysText: "%s could not be led elsewhere: %s. It goes on where it led before.",
		holderSubject: "%s has another holder", holderText: "The holder of %s was changed. It is %s now. If the registrar has to know the email address, it writes there: without an answer, the domain stops working.",
		unlockedSubject: "%s is not locked any more", unlockedText: "The lock of %s is off. Whoever has its code can move it to another provider.",
		codeSubject: "The code of %s", codeText: "Somebody got the code with which %s can be moved to another provider. It is not locked any more.",
		codeAfter:   "As soon as it is there, its contract with us ends, and you get no more bills for it.",
		goneSubject: "%s has moved away", goneText: "%s is with another provider now. Its contract with us has ended, and you get no more bills for it.",
		goneDNS:    "Its DNS is still here, and so your site and your mail go on, as long as the new provider leaves its name servers as they are.",
		goneReason: "The domain %s moved to another provider.",

		endsSubject: "%s runs out on %s", endsContract: "%s is registered until %s. Its contract with us ends, so it is not renewed.",
		endsUnpaid: "%s is registered until %s. Its next year is not paid, so it is not renewed yet.",
		endsAfter:  "After that day, your site and your mail stop working there, and later anybody can take the domain.",
		endsKeep:   "If you want to keep it, let its contract go on until then:\n%s",
		endsPay:    "If you want to keep it, please pay %s in time:\n%s", endsMove: "Or move it to another provider before that day. You get the code for that here:\n%s",
		outSubject: "%s has run out", outText: "%s was registered until %s, and was not renewed. Your site and your mail do not work there now.",
		outBack:  "You can still have it back.",
		outEarly: "For now, that costs what a year costs.", outEarlyBy: "Until %s, that costs what a year costs.", outLater: "Later, the registry wants more for that.", outLateBy: "It is possible until %s. After that, anybody can take it.",
		outPay: "If you want that, pay %s. Then it comes back by itself:\n%s", outNow: "We are getting it back now. You get an email once it is there.", outOver: "If you want that, you find it here:\n%s",
		outCosts: "The registry wants more for that than for a year.", outPaid: "Its next year is paid, so that should not have happened. We are looking into it, and write to you as soon as we know more.",
		outEnded:       "Its contract with us has ended, and you owe nothing for the time since.",
		notBackSubject: "The contract for %s has ended", notBack: "%s ran out on %s, and we did not get it back. So its contract with us has ended, and you owe nothing for the time since.",
		yours:         "What you paid for that time is yours again: it pays your next bill, or we send it back to you if there is none.",
		isBackSubject: "%s is yours again", isBackText: "%s is registered for you again, until %s.",
		isBackWorks: "Your site and your mail work there again as soon as everybody has it. That takes some minutes, and up to two days.", isBackNowhere: "The project to which it led is not there any more, so it leads nowhere now. Please choose on its page where it is to lead.",
		overSubject: "%s is gone", overText: "%s ran out on %s, and nobody had it back in time. The registry has it again, and anybody can register it. Its contract with us has ended, and you get no more bills for it.",
		overLost:  "We are sorry: we could not get %s back. The registry does not give it out to you any more.",
		outReason: "The domain %s was not renewed.",

		wentBackSubject: "%s is back with its registry", wentBackText: "You withdrew from %s, so it went back to its registry. Your site and your mail do not work there any more, and anybody can register it.",
		stayEndSubject: "%s stays registered until %s", stayEndText: "You withdrew from %s. Its registry does not take it back now, so it stays registered for you until %s, and then runs out. You owe nothing more for it. Until then, you can move it to another provider: you get the code for that on its page.",
	},
	"de": {
		ready: "%s gehört Ihnen", until: "%s ist für Sie registriert, vorerst bis zum %s.", theirs: "%s ist für Sie registriert.",
		site:    "Ihre Website ist dort zu sehen, sobald die DNS-Einträge verteilt sind und das Zertifikat da ist. Das dauert einige Minuten, und bis zu einigen Stunden für alle, die vorher schon danach gesucht haben.",
		moves:   "WordPress zieht dann von selbst dorthin um. Bis dahin finden Sie es unter der Adresse, die wir ihm gegeben haben.",
		leftOut: "Ihre Website konnte dort nicht eingetragen werden: %s. Das können Sie in Ihrem Kundenbereich nachholen, unter „Sites“.",
		project: "Ihre DNS-Einträge finden Sie im Kundenbereich, unter „Domains“.", servers: "Sie führt zu diesen Nameservern: %s.",
		proof: "Bitte sehen Sie nach einer E-Mail des Registrars an %s, und bestätigen Sie dort Ihre Adresse. Sonst funktioniert die Domain nicht mehr.", proofBy: "Bitte sehen Sie nach einer E-Mail des Registrars an %s, und bestätigen Sie dort bis zum %s Ihre Adresse. Sonst funktioniert die Domain nicht mehr.",
		panel: "Ihr Kundenbereich:\n%s",
		lost:  "%s konnte nicht registriert werden", sorry: "Es tut uns leid: %s konnte nicht registriert werden. %s",
		ended:     "Dieser Vertrag ist damit beendet, als hätte es ihn nie gegeben. Eine Gutschrift nimmt die Rechnung dafür zurück.",
		moneyBack: "Was Sie dafür bezahlt haben, geht dorthin zurück, woher es kam. Banken brauchen dafür bis zu zehn Tage. Falls eine andere Rechnung von Ihnen offen ist, wird zuerst diese damit bezahlt.", noMoney: "Sie schulden dafür nichts.",
		other: "Wenn Sie einen anderen Namen möchten, finden Sie ihn in Ihrem Kundenbereich:\n%s",
		why: map[lostWhy]string{
			lostTaken: "Jemand anderes war schneller.", lostPremium: "Die Vergabestelle verlangt dafür einen eigenen Preis.", lostCannot: "Die Vergabestelle vergibt sie nicht.", lostGivenUp: "Die Vergabestelle hat den Auftrag nicht angenommen.",
			lostNoPlace: "Das Hosting, zu dem sie führen sollte, gibt es nicht.",
		},
		reason: "Die Domain %s konnte nicht registriert werden.",

		by: "Das hat %s in Ihrem Kundenbereich veranlasst, am %s. Wenn das nicht sein soll, sehen Sie dort nach, wer Zugang hat, und machen Sie es rückgängig.", lookAt: "Ihre Domains:\n%s",
		toLeadSubject: "%s soll woandershin führen", toLeadText: "%s soll hierhin führen: %s.",
		leadSigned:   "Ihre DNS-Einträge sind signiert, und das müssen vorher alle vergessen. Deshalb dauert es etwa zwei Tage, und bis dahin bleibt alles, wie es ist. Sie bekommen eine E-Mail, sobald es so weit ist.",
		leadSoon:     "Das dauert einige Minuten, und bis zu zwei Tage, bis es alle auf der Welt wissen.",
		leadsSubject: "%s führt jetzt dorthin", leadsText: "%s führt jetzt hierhin: %s. Es kann bis zu zwei Tage dauern, bis es alle auf der Welt wissen.",
		inProject:   "zum Projekt %s",
		backSubject: "%s bleibt, wo sie ist", backText: "%s führt weiter hierhin: %s. Die geplante Änderung ist zurückgenommen.",
		staysSubject: "%s führt dorthin, wohin sie führte", staysText: "%s konnte nicht woandershin geführt werden: %s. Sie bleibt, wo sie war.",
		holderSubject: "%s hat einen anderen Inhaber", holderText: "Der Inhaber von %s wurde geändert. Das ist jetzt %s. Wenn der Registrar die E-Mail-Adresse prüfen muss, schreibt er dorthin: Ohne Antwort funktioniert die Domain nicht mehr.",
		unlockedSubject: "%s ist nicht mehr gesperrt", unlockedText: "Die Sperre von %s ist aufgehoben. Wer den Code der Domain hat, kann sie zu einem anderen Anbieter umziehen.",
		codeSubject: "Der Code von %s", codeText: "Jemand hat den Code abgerufen, mit dem %s zu einem anderen Anbieter umziehen kann. Die Domain ist nicht mehr gesperrt.",
		codeAfter:   "Sobald sie dort ist, endet ihr Vertrag mit uns, und Sie bekommen dafür keine Rechnungen mehr.",
		goneSubject: "%s ist umgezogen", goneText: "%s ist jetzt bei einem anderen Anbieter. Der Vertrag mit uns ist beendet, und Sie bekommen dafür keine Rechnungen mehr.",
		goneDNS:    "Ihre DNS-Einträge sind weiter hier. Ihre Website und Ihre E-Mail laufen also weiter, solange der neue Anbieter die Nameserver so lässt, wie sie sind.",
		goneReason: "Die Domain %s ist zu einem anderen Anbieter umgezogen.",

		endsSubject: "%s läuft am %s aus", endsContract: "%s ist bis zum %s registriert. Der Vertrag mit uns endet, deshalb wird sie nicht verlängert.",
		endsUnpaid: "%s ist bis zum %s registriert. Das nächste Jahr ist noch nicht bezahlt, deshalb ist sie noch nicht verlängert.",
		endsAfter:  "Nach diesem Tag funktionieren Ihre Website und Ihre E-Mail dort nicht mehr, und später kann jeder die Domain bekommen.",
		endsKeep:   "Wenn Sie sie behalten möchten, lassen Sie den Vertrag bis dahin weiterlaufen:\n%s",
		endsPay:    "Wenn Sie sie behalten möchten, bezahlen Sie bitte rechtzeitig %s:\n%s", endsMove: "Oder ziehen Sie sie vor diesem Tag zu einem anderen Anbieter um. Den Code dafür bekommen Sie hier:\n%s",
		outSubject: "%s ist ausgelaufen", outText: "%s war bis zum %s registriert und wurde nicht verlängert. Ihre Website und Ihre E-Mail funktionieren dort jetzt nicht.",
		outBack:  "Sie können sie noch zurückbekommen.",
		outEarly: "Zurzeit kostet das so viel wie ein Jahr.", outEarlyBy: "Bis zum %s kostet das so viel wie ein Jahr.", outLater: "Später verlangt die Vergabestelle dafür mehr.", outLateBy: "Möglich ist es bis zum %s. Danach kann jeder sie bekommen.",
		outPay: "Wenn Sie das möchten, bezahlen Sie %s. Dann kommt sie von selbst zurück:\n%s", outNow: "Wir holen sie gerade zurück. Sie bekommen eine E-Mail, sobald sie da ist.", outOver: "Wenn Sie das möchten, finden Sie es hier:\n%s",
		outCosts: "Die Vergabestelle verlangt dafür mehr als für ein Jahr.", outPaid: "Das nächste Jahr ist bezahlt, das hätte also nicht passieren dürfen. Wir gehen dem nach und schreiben Ihnen, sobald wir mehr wissen.",
		outEnded:       "Der Vertrag mit uns ist beendet, und Sie schulden nichts für die Zeit danach.",
		notBackSubject: "Der Vertrag für %s ist beendet", notBack: "%s ist am %s ausgelaufen, und wir haben sie nicht zurückgeholt. Der Vertrag mit uns ist damit beendet, und Sie schulden nichts für die Zeit danach.",
		yours:         "Was Sie für diese Zeit bezahlt haben, gehört wieder Ihnen: Damit wird Ihre nächste Rechnung bezahlt, oder wir schicken es Ihnen zurück, falls keine mehr kommt.",
		isBackSubject: "%s gehört wieder Ihnen", isBackText: "%s ist wieder für Sie registriert, bis zum %s.",
		isBackWorks: "Ihre Website und Ihre E-Mail funktionieren dort wieder, sobald es alle wissen. Das dauert einige Minuten, und bis zu zwei Tage.", isBackNowhere: "Das Projekt, zu dem sie führte, gibt es nicht mehr. Sie führt jetzt also nirgendwohin. Bitte wählen Sie auf ihrer Seite, wohin sie führen soll.",
		overSubject: "%s ist nicht mehr da", overText: "%s ist am %s ausgelaufen, und niemand hat sie rechtzeitig zurückgeholt. Die Vergabestelle hat sie wieder, und jeder kann sie registrieren. Der Vertrag mit uns ist beendet, und Sie bekommen dafür keine Rechnungen mehr.",
		overLost:  "Es tut uns leid: Wir konnten %s nicht zurückholen. Die Vergabestelle gibt sie nicht mehr an Sie heraus.",
		outReason: "Die Domain %s wurde nicht verlängert.",

		wentBackSubject: "%s ist wieder bei der Vergabestelle", wentBackText: "Sie haben %s widerrufen, deshalb ist sie zurück an die Vergabestelle gegangen. Ihre Website und Ihre E-Mail funktionieren dort nicht mehr, und jeder kann sie registrieren.",
		stayEndSubject: "%s bleibt bis zum %s registriert", stayEndText: "Sie haben %s widerrufen. Die Vergabestelle nimmt sie jetzt nicht zurück. Sie bleibt deshalb bis zum %s für Sie registriert und läuft dann aus. Sie schulden dafür nichts mehr. Bis dahin können Sie sie zu einem anderen Anbieter umziehen: Den Code dafür bekommen Sie auf ihrer Seite.",
	},
}

func wordsIn(language string) words {
	if w, ok := in[language]; ok {
		return w
	}
	return in[paper.Usual]
}

func paragraphs(all ...string) string { return strings.Join(all, "\n\n") + "\n" }

// readyLetter says that a domain is there, and what is left to do.
func readyLetter(language string, d db.Domain, panel string) (subject, text string) {
	w := wordsIn(language)
	all := []string{fmt.Sprintf(w.theirs, d.Name)}
	if d.EndsAt != nil {
		all[0] = fmt.Sprintf(w.until, d.Name, paper.Day(language, *d.EndsAt))
	}
	link := panel + "/panel/products"
	switch {
	case d.ProjectID == nil:
		all, link = append(all, fmt.Sprintf(w.servers, strings.Join(d.NameServers, ", "))), panel+"/panel/domains"
	case d.LeftOut != "":
		all = append(all, fmt.Sprintf(w.leftOut, d.LeftOut), w.project)
	case d.SiteID != nil && d.MoveAt != nil:
		all = append(all, w.site+" "+w.moves, w.project)
	case d.SiteID != nil:
		all = append(all, w.site, w.project)
	default:
		all = append(all, w.project)
	}
	if d.ProjectID != nil {
		link = panel + "/panel/projects/" + d.ProjectID.String() + "/domains"
	}
	if d.Proof == string(registrar.ProofOpen) && d.HolderEmail != "" {
		if d.ProofBy != nil {
			all = append(all, fmt.Sprintf(w.proofBy, d.HolderEmail, paper.Day(language, *d.ProofBy)))
		} else {
			all = append(all, fmt.Sprintf(w.proof, d.HolderEmail))
		}
	}
	return fmt.Sprintf(w.ready, d.Name), paragraphs(append(all, fmt.Sprintf(w.panel, link))...)
}

// lostReason is what the credit note for a domain says that could not be registered.
func lostReason(language, name string, _ lostWhy) string {
	return fmt.Sprintf(wordsIn(language).reason, name)
}

// lostLetter says that a domain could not be registered. money says that some was paid.
func lostLetter(language, name string, why lostWhy, money bool, panel string) (subject, text string) {
	w := wordsIn(language)
	back := w.noMoney
	if money {
		back = w.moneyBack
	}
	return fmt.Sprintf(w.lost, name), paragraphs(fmt.Sprintf(w.sorry, name, w.why[why]), w.ended, back, fmt.Sprintf(w.other, panel+"/panel/products"))
}

// asked says who did something, and when.
func (w words) asked(name string, at time.Time) string {
	return fmt.Sprintf(w.by, name, at.UTC().Format("2006-01-02, 15:04 UTC"))
}

func (w words) look(panel string) string { return fmt.Sprintf(w.lookAt, panel+"/panel/domains") }

// place is where a domain leads, in words. name is that of the project, or of the name servers.
func (w words) place(t target, name string) string {
	if t.project == nil {
		return name
	}
	return fmt.Sprintf(w.inProject, name)
}

func (w words) back(name, to string) (string, []string) {
	return fmt.Sprintf(w.backSubject, name), []string{fmt.Sprintf(w.backText, name, to)}
}

func (w words) toLead(name, to string, signed bool) (string, []string) {
	then := w.leadSoon
	if signed {
		then = w.leadSigned
	}
	return fmt.Sprintf(w.toLeadSubject, name), []string{fmt.Sprintf(w.toLeadText, name, to), then}
}

func (w words) leads(name, to string) (string, []string) {
	return fmt.Sprintf(w.leadsSubject, name), []string{fmt.Sprintf(w.leadsText, name, to)}
}

func (w words) stays(name, why string) (string, []string) {
	return fmt.Sprintf(w.staysSubject, name), []string{fmt.Sprintf(w.staysText, name, why)}
}

func (w words) holder(name, holder string) (string, []string) {
	return fmt.Sprintf(w.holderSubject, name), []string{fmt.Sprintf(w.holderText, name, holder)}
}

func (w words) unlocked(name string) (string, []string) {
	return fmt.Sprintf(w.unlockedSubject, name), []string{fmt.Sprintf(w.unlockedText, name)}
}

func (w words) code(name string) (string, []string) {
	return fmt.Sprintf(w.codeSubject, name), []string{fmt.Sprintf(w.codeText, name), w.codeAfter}
}

func (w words) gone(name string, here bool) (string, []string) {
	all := []string{fmt.Sprintf(w.goneText, name)}
	if here {
		all = append(all, w.goneDNS)
	}
	return fmt.Sprintf(w.goneSubject, name), all
}

func (w words) movedAway(name string) string { return fmt.Sprintf(w.goneReason, name) }

// ends says that a domain is not renewed, a month before and a week before: as its contract ends, or as
// nobody has paid its bill.
func (w words) ends(language string, c db.ContractsOfDomainsRow, panel string) (string, []string) {
	on, domain := paper.Day(language, c.EndsAt), panel+"/panel/domains/"+c.CustomerID.String()+"/"+c.ID.String()
	subject := fmt.Sprintf(w.endsSubject, c.Name, on)
	if c.GoesOn {
		return subject, []string{
			fmt.Sprintf(w.endsUnpaid, c.Name, on), w.endsAfter, fmt.Sprintf(w.endsPay, c.BillNumber, panel+"/panel/bills/"+c.CustomerID.String()+"/"+c.BillID.String()), fmt.Sprintf(w.endsMove, domain),
		}
	}
	all := []string{fmt.Sprintf(w.endsContract, c.Name, on), w.endsAfter}
	if c.ContractEndedAt == nil {
		all = append(all, fmt.Sprintf(w.endsKeep, panel+"/panel/products"))
	}
	return subject, append(all, fmt.Sprintf(w.endsMove, domain))
}

// costs says what it takes to have a domain back that ran out, and until when that is possible.
func (w words) costs(language string, b window) string {
	costs := []string{w.outBack}
	switch {
	case b.early && b.earlyUntil != nil:
		costs = append(costs, fmt.Sprintf(w.outEarlyBy, paper.Day(language, *b.earlyUntil)), w.outLater)
	case b.early:
		costs = append(costs, w.outEarly, w.outLater)
	default:
		costs = append(costs, w.outCosts)
	}
	if b.until != nil {
		costs = append(costs, fmt.Sprintf(w.outLateBy, paper.Day(language, *b.until)))
	}
	return strings.Join(costs, " ")
}

// out says that a domain ran out, and how its owners have it back. due says that its next year is to be
// had: then it comes back by itself, unless that costs more than a year.
func (w words) out(language string, c db.ContractsOfDomainsRow, b window, due bool, panel string) (string, []string) {
	subject, all := fmt.Sprintf(w.outSubject, c.Name), []string{fmt.Sprintf(w.outText, c.Name, paper.Day(language, c.EndsAt))}
	switch {
	case due && b.early:
		return subject, append(all, w.outNow)
	case due:
		return subject, append(all, w.outPaid)
	case c.GoesOn && !b.early:
		all = append(all, w.outEnded)
	}
	all = append(all, w.costs(language, b))
	if c.GoesOn && b.early && c.BillID != uuid.Nil {
		return subject, append(all, fmt.Sprintf(w.outPay, c.BillNumber, panel+"/panel/bills/"+c.CustomerID.String()+"/"+c.BillID.String()))
	}
	return subject, append(all, fmt.Sprintf(w.outOver, panel+"/panel/domains/"+c.CustomerID.String()+"/"+c.ID.String()))
}

// notHadBack says that a domain does not come back for what its owners were to pay, and that its contract has
// ended with that. sent says that they had ordered it back, so that their money goes where it came from.
func (w words) notHadBack(language string, c db.ContractsOfDomainsRow, b window, sent bool, panel string) (string, []string) {
	all := []string{fmt.Sprintf(w.notBack, c.Name, paper.Day(language, c.EndsAt))}
	switch {
	case c.Paid && sent:
		all = append(all, w.moneyBack)
	case c.Paid:
		all = append(all, w.yours)
	}
	return fmt.Sprintf(w.notBackSubject, c.Name), append(all, w.costs(language, b), fmt.Sprintf(w.outOver, panel+"/panel/domains/"+c.CustomerID.String()+"/"+c.ID.String()))
}

// isBack says that a domain is there again. nowhere is for one whose project is gone.
func (w words) isBack(language, name string, ends time.Time, nowhere bool) (string, []string) {
	leads := w.isBackWorks
	if nowhere {
		leads = w.isBackNowhere
	}
	return fmt.Sprintf(w.isBackSubject, name), []string{fmt.Sprintf(w.isBackText, name, paper.Day(language, ends)), leads}
}

// over says that nobody can have a domain back any more. ordered says that they had paid for that.
func (w words) over(language, name string, ranOut time.Time, ordered bool) (string, []string) {
	subject := fmt.Sprintf(w.overSubject, name)
	if ordered {
		return subject, []string{fmt.Sprintf(w.overLost, name), w.ended, w.moneyBack}
	}
	return subject, []string{fmt.Sprintf(w.overText, name, paper.Day(language, ranOut))}
}

func (w words) notRenewed(name string) string { return fmt.Sprintf(w.outReason, name) }

func (w words) wentBack(name string) (string, []string) {
	return fmt.Sprintf(w.wentBackSubject, name), []string{fmt.Sprintf(w.wentBackText, name)}
}

// staysToTheEnd says that a registry does not take a domain back.
func (w words) staysToTheEnd(language, name string, ends *time.Time) (string, []string) {
	until := "?"
	if ends != nil {
		until = paper.Day(language, *ends)
	}
	return fmt.Sprintf(w.stayEndSubject, name, until), []string{fmt.Sprintf(w.stayEndText, name, until)}
}
