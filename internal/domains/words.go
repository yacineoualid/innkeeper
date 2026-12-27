// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"fmt"
	"strings"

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
		all = append(all, fmt.Sprintf(w.servers, strings.Join(d.NameServers, ", ")))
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
