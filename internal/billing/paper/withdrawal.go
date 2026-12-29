// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"fmt"
	"strings"
	"time"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

// Withdrawal is what consumers are written who withdraw from what they ordered (ADR-0051,
// decisions 28 to 32).
type Withdrawal struct {
	Language string
	Host     string
	// At is when it came in, in the seller's time zone, and the rest are the words of whoever
	// sent it.
	At                   time.Time
	Name, Contract, Mail string

	// What is what they had, and Project the one that is suspended. Empty for none.
	What, Project string
	// Reseller says that they were one by it.
	Reseller bool
	// Stops is when that is, for one that came in without a sign-in. Link is where they say that
	// it was not them.
	Stops time.Time
	Link  string
	// Back is what comes back, and To how it does: the card that they paid with. Empty for a
	// transfer, which is on its way by By. Moving says that their own payment is not here yet.
	Back   *salesv1.Money
	To     string
	By     time.Time
	Moving bool
	// Kept is what they pay for the Days until it came in. Nil for nothing.
	Kept *salesv1.Money
	Days int
	// HadBack says that some of that is for getting a domain back.
	HadBack bool
	// Renewal says that it is about a renewal, and not about the order.
	Renewal bool
	// Domain is one that they have by it, and Goes when it goes back to its registry: zero for now.
	// Taken says that they have the code to move it, which they get at Move. Empty for none.
	Domain, Move string
	Goes         time.Time
	Taken        bool
	// Stays says that it was theirs before, and does not go back. Registered is until when it is
	// registered then, or nil if it is still on its way here.
	Stays      bool
	Registered *time.Time
	// Take is where they find what is in the project's backups, and Until the day on which it is
	// removed.
	Take  string
	Until *time.Time
}

type withdrawalWords struct {
	subject, got, wrote, declares, name, contract, mail, follows, notYou, at string
	clock                                                                    string

	stopsSubject, stops, stopsProject, stopsWhat, stopsBack, wasNotUs string

	doneSubject, done, project, take, until, back, backTo, backBy, moving, kept, keptAgain, day, days, nothing string

	domainStays, domainComes, domain, domainNow, domainTaken, keptBack, keptBackDays string

	reason, credit string
}

var withdrawalsIn = map[string]withdrawalWords{
	"en": { //nolint:gosec // words, and no credentials
		subject: "Your withdrawal at %s", got: "Your withdrawal came in at %s on %s.", wrote: "This is what it says:",
		declares: "I withdraw from this contract", name: "Name", contract: "Contract", mail: "Receipt to",
		follows: "We see to it now. What follows from it comes with another email, to the address that we have for the contract.",
		notYou:  "If you did not send this, answer us.", at: "15:04:05", clock: "15:04",

		stopsSubject: "A withdrawal from your contract came in: %s",
		stops:        "On %s, somebody withdrew from your contract %s, on our page that needs no sign-in. The name that they gave is %s.",
		stopsProject: "On %s, the project %s is suspended: its sites and programs stop, and nobody can sign in to it or to its mailboxes. Save what you want to keep before that.",
		stopsWhat:    "It stops on %s.",
		stopsBack:    "You get %s back.",
		wasNotUs:     "Was it not you? Say so before that, or answer this email, and all goes on: %s",

		doneSubject: "Your withdrawal is done: %s",
		done:        "You withdrew from your contract %s on %s. It is over.",
		project:     "The project %s is suspended now. Its data is still there. If you need something of it, answer us soon.",
		take:        "The project %s is suspended now. Its data is still there, and you can take it along: %s",
		until:       "It will be removed around %s. We will write to you a week before.",
		back:        "You get %s back.",
		backTo:      "It goes to %s. Your bank may take some days with it.",
		backBy:      "We send it to you with a transfer, by %s at the latest. If we do not know your bank account yet, answer us with it.",
		moving:      "Your own payment is still on its way to us. We send it back once it is here.",
		kept:        "%s of what you paid is for the %s on which you had it, as you asked us to begin at once.",
		keptAgain:   "%s of what you paid is for the %s on which you had it since the renewal.",
		day:         "day", days: "%d days",
		nothing:      "You owe nothing more for it. The credit note comes with another email.",
		domain:       "On %s, the domain %s goes back to its registry. Then your site and your mail stop working there, and anybody can register it. If you want to keep it, get the code before that with which it moves to another provider: %s",
		domainStays:  "The domain %s stays yours, as you had it before. It is registered until %s, and we do not renew it. Until then, you can move it to another provider. You get the code for that here: %s",
		domainComes:  "The domain %s was on its way to us. If its present provider lets it go all the same, it comes here without a contract, and you can move it on to another provider: %s",
		domainNow:    "The domain %s goes back to its registry now. Your site and your mail do not work there any more, and anybody can register it.",
		domainTaken:  "You have the code with which the domain %s moves to another provider. So it stays registered until you have done that. It is not renewed.",
		keptBack:     "%s of what you paid is for getting the domain back, as you asked us to begin at once.",
		keptBackDays: "%s of what you paid is for getting the domain back, and for the %s on which you had it, as you asked us to begin at once.",

		reason: "The contract for this project was withdrawn from on %s.",
		credit: "Withdrawal from %s on %s.",
	},
	"de": { //nolint:gosec // words, and no credentials
		subject: "Ihr Widerruf bei %s", got: "Ihr Widerruf ist bei %s eingegangen, am %s.", wrote: "Das ist sein Inhalt:",
		declares: "Hiermit widerrufe ich diesen Vertrag", name: "Name", contract: "Vertrag", mail: "Eingangsbestätigung an",
		follows: "Wir kümmern uns jetzt darum. Was daraus folgt, kommt mit einer weiteren E-Mail an die Adresse, die wir zu dem Vertrag haben.",
		notYou:  "Wenn Sie das nicht abgeschickt haben, antworten Sie uns.", at: "15:04:05 Uhr", clock: "15:04 Uhr",

		stopsSubject: "Ein Widerruf Ihres Vertrags ist eingegangen: %s",
		stops:        "Am %s hat jemand Ihren Vertrag %s widerrufen, auf unserer Seite, die keine Anmeldung braucht. Der angegebene Name ist %s.",
		stopsProject: "Am %s wird das Projekt %s gesperrt: Seine Websites und Programme stehen still, und niemand kann sich dort oder in seinen Postfächern anmelden. Sichern Sie vorher, was Sie behalten möchten.",
		stopsWhat:    "Es endet am %s.",
		stopsBack:    "Sie bekommen %s zurück.",
		wasNotUs:     "Waren Sie das nicht? Sagen Sie es uns vorher, dann läuft alles weiter. Antworten Sie auf diese E-Mail, oder hier: %s",

		doneSubject: "Ihr Widerruf ist erledigt: %s",
		done:        "Sie haben Ihren Vertrag %s am %s widerrufen. Er ist beendet.",
		project:     "Das Projekt %s ist jetzt gesperrt. Seine Daten sind noch da. Wenn Sie etwas davon brauchen, antworten Sie uns bald.",
		take:        "Das Projekt %s ist jetzt gesperrt. Seine Daten sind noch da, und Sie können sie mitnehmen: %s",
		until:       "Um den %s wird es entfernt. Eine Woche vorher schreiben wir Ihnen noch einmal.",
		back:        "Sie bekommen %s zurück.",
		backTo:      "Das Geld geht an %s. Ihre Bank braucht dafür vielleicht einige Tage.",
		backBy:      "Wir überweisen es Ihnen bis spätestens %s. Falls wir Ihr Konto noch nicht kennen, antworten Sie uns damit.",
		moving:      "Ihre eigene Zahlung ist noch zu uns unterwegs. Wir schicken sie zurück, sobald sie da ist.",
		kept:        "%s von dem, was Sie bezahlt haben, sind für %s, an denen Sie es hatten, weil Sie uns gebeten haben, sofort zu beginnen.",
		keptAgain:   "%s von dem, was Sie bezahlt haben, sind für %s seit der Verlängerung, an denen Sie es hatten.",
		day:         "den einen Tag", days: "die %d Tage",
		nothing:      "Sie schulden dafür nichts mehr. Die Gutschrift kommt mit einer weiteren E-Mail.",
		domain:       "Am %s geht die Domain %s zurück an die Vergabestelle. Dann funktionieren Ihre Website und Ihre E-Mail dort nicht mehr, und jeder kann sie registrieren. Wenn Sie sie behalten möchten, holen Sie sich vorher den Code, mit dem sie zu einem anderen Anbieter umzieht: %s",
		domainStays:  "Die Domain %s bleibt Ihre, denn Sie hatten sie schon vorher. Sie ist bis zum %s registriert, und wir verlängern sie nicht. Bis dahin können Sie sie zu einem anderen Anbieter umziehen. Den Code dafür bekommen Sie hier: %s",
		domainComes:  "Die Domain %s war auf dem Weg zu uns. Gibt ihr bisheriger Anbieter sie trotzdem frei, kommt sie ohne Vertrag hier an, und Sie können sie zu einem anderen Anbieter weiterziehen: %s",
		domainNow:    "Die Domain %s geht jetzt zurück an die Vergabestelle. Ihre Website und Ihre E-Mail funktionieren dort nicht mehr, und jeder kann sie registrieren.",
		domainTaken:  "Sie haben den Code, mit dem die Domain %s zu einem anderen Anbieter umzieht. Sie bleibt deshalb registriert, bis Sie das getan haben. Verlängert wird sie nicht.",
		keptBack:     "%s von dem, was Sie bezahlt haben, sind für das Zurückholen der Domain, weil Sie uns gebeten haben, sofort zu beginnen.",
		keptBackDays: "%s von dem, was Sie bezahlt haben, sind für das Zurückholen der Domain und für %s, an denen Sie sie hatten, weil Sie uns gebeten haben, sofort zu beginnen.",

		reason: "Der Vertrag für dieses Projekt wurde am %s widerrufen.",
		credit: "Widerruf von %s am %s.",
	},
}

func (x Withdrawal) words() (withdrawalWords, *words) {
	w, ok := withdrawalsIn[x.Language]
	if !ok {
		w = withdrawalsIn[Usual]
	}
	return w, wordsIn(x.Language)
}

func (x Withdrawal) moment(t time.Time) string {
	w, in := x.words()
	return in.on(t) + ", " + t.Format(w.clock)
}

// Text is the declaration with its day and time, for people to keep. That is what the law asks
// the receipt to have (§ 356a BGB).
func (x Withdrawal) Text() string {
	w, in := x.words()
	return fmt.Sprintf(w.got+"\n\n"+w.wrote+"\n\n", x.Host, in.on(x.At)+", "+x.At.Format(w.at)) + x.Lines()
}

// Lines are what somebody declared.
func (x Withdrawal) Lines() string {
	w, _ := x.words()
	var b strings.Builder
	b.WriteString("  " + w.declares + ".\n")
	for _, l := range [][2]string{{w.name, x.Name}, {w.contract, x.Contract}, {w.mail, x.Mail}} {
		if l[1] != "" {
			b.WriteString("  " + l[0] + ": " + l[1] + "\n")
		}
	}
	return b.String()
}

// Receipt is the email that says that it came in. It goes to the address that somebody entered,
// so it says nothing about a contract.
func (x Withdrawal) Receipt() (subject, text string) {
	w, in := x.words()
	return fmt.Sprintf(w.subject, x.Host), write(in, x.Host, x.Text()+"\n"+w.follows, w.notYou)
}

// goes says what becomes of the domain at a time, or now.
func (x Withdrawal) goes(at time.Time) string {
	w, in := x.words()
	switch {
	case x.Domain == "":
		return ""
	case x.Stays && x.Registered == nil:
		return fmt.Sprintf(w.domainComes, x.Domain, x.Move)
	case x.Stays:
		return fmt.Sprintf(w.domainStays, x.Domain, in.on(*x.Registered), x.Move)
	case x.Taken:
		return fmt.Sprintf(w.domainTaken, x.Domain)
	case at.IsZero():
		return fmt.Sprintf(w.domainNow, x.Domain)
	}
	return fmt.Sprintf(w.domain, x.moment(at), x.Domain, x.Move)
}

// Coming says to those who have the contract that somebody withdrew from it without signing in.
func (x Withdrawal) Coming() (subject, text string) {
	w, in := x.words()
	stops := fmt.Sprintf(w.stopsWhat, x.moment(x.Stops))
	if x.Project != "" {
		stops = fmt.Sprintf(w.stopsProject, x.moment(x.Stops), x.Project)
	}
	parts := []string{fmt.Sprintf(w.stops, x.moment(x.At), x.What, x.Name), stops, x.goes(x.Stops)}
	if x.Back.GetUnits() > 0 {
		parts = append(parts, fmt.Sprintf(w.stopsBack, Money(x.Language, x.Back)))
	}
	return fmt.Sprintf(w.stopsSubject, x.What), write(in, x.Host, append(parts, fmt.Sprintf(w.wasNotUs, x.Link))...)
}

// Done says what followed.
func (x Withdrawal) Done() (subject, text string) {
	w, in := x.words()
	parts := []string{fmt.Sprintf(w.done, x.What, in.on(x.At))}
	if x.Project != "" {
		project := fmt.Sprintf(w.project, x.Project)
		if x.Take != "" {
			project = fmt.Sprintf(w.take, x.Project, x.Take)
		}
		if x.Until != nil {
			project += " " + fmt.Sprintf(w.until, in.on(*x.Until))
		}
		parts = append(parts, project)
	}
	if x.Reseller {
		parts = append(parts, lettersFor(x.Language).endedReseller)
	}
	parts = append(parts, x.goes(x.Goes))
	if x.Back.GetUnits() > 0 {
		back := fmt.Sprintf(w.back, Money(x.Language, x.Back)) + " "
		switch {
		case x.Moving:
			back += w.moving
		case x.To != "":
			back += fmt.Sprintf(w.backTo, x.To)
		default:
			back += fmt.Sprintf(w.backBy, in.on(x.By))
		}
		parts = append(parts, back)
	} else {
		parts = append(parts, w.nothing)
	}
	if x.Kept.GetUnits() > 0 {
		days := w.day
		if x.Days != 1 {
			days = fmt.Sprintf(w.days, x.Days)
		}
		kept := w.kept
		switch {
		case x.HadBack && x.Days == 0:
			return fmt.Sprintf(w.doneSubject, x.What), write(in, x.Host, append(parts, fmt.Sprintf(w.keptBack, Money(x.Language, x.Kept)))...)
		case x.HadBack:
			kept = w.keptBackDays
		case x.Renewal:
			kept = w.keptAgain
		}
		parts = append(parts, fmt.Sprintf(kept, Money(x.Language, x.Kept), days))
	}
	return fmt.Sprintf(w.doneSubject, x.What), write(in, x.Host, parts...)
}

// Reason is why a project is suspended, for its people.
func (x Withdrawal) Reason() string {
	w, in := x.words()
	return fmt.Sprintf(w.reason, in.on(x.At))
}

// CreditReason is why a bill is taken back, in the language of that bill.
func (x Withdrawal) CreditReason(language string) string {
	x.Language = language
	w, in := x.words()
	return fmt.Sprintf(w.credit, x.What, in.on(x.At))
}
