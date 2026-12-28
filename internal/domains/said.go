// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"errors"
	"fmt"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/internal/billing/paper"
)

// sayings are what people read who order a domain or change one, in one language.
type sayings struct {
	// agree is for endings whose rules are ICANN's, and agreeCountry for those of countries.
	agree, agreeCountry string
	faults              map[Fault]string
	fields              map[string]string
}

var saidIn = map[string]sayings{
	"en": {
		agree:        "As the holder of %s, or in their name, I agree to the registration agreement with %s: %s. I have rights and duties as a holder: %s",
		agreeCountry: "As the holder of %s, or in their name, I agree to the registration agreement with %s: %s, and to the terms of the registry of .%s: %s",
		faults: map[Fault]string{
			NotAName: "a name has letters from a to z, digits, and hyphens between them", NotSold: "domains with this ending are not on sale here",
			Taken: "somebody has %s already. Choose another name", Premium: "%s costs more than others of its ending, and is not sold here. Choose another name",
			NobodyKnows: "the registry does not say now whether this name is free. Try again in a minute",
			Missing:     "enter the holder's %s", Wrong: "the holder's %s cannot be right", WrongPhone: "enter the holder's telephone number with the code of the country, such as +49 30 1234567",
			Refused: "the registrar does not take this: %s", NoTarget: "choose the project that gets the domain, or enter two name servers or more",
			WrongServer: "%s cannot be a name server for this domain", NoPlace: "the project cannot have it: %s",
			PayFirst: "the bills for your last domains are not paid yet. Pay them first",
			NotOut:   "%s did not run out, or only its bill has to be paid. Look at it under Domains", NoWayBack: "we do not have %s back by ourselves. Please ask us", TooLate: "the registry wants more for %s by now. Load the page again",
			NobodyHasIt: "nobody has %s, so there is nothing to move. You can register it", NotMovable: "%s cannot be moved here with a code. Please ask us", IsHere: "%s is with us already",
			NoCode: "enter the code with which the domain moves. Its present provider has it", Signed: "the DNS of %s is signed (DNSSEC). Have its present provider turn that off, and wait a day. Or let the domain lead where it leads now",
		},
		fields: map[string]string{
			FieldFirstName: "first name", FieldLastName: "last name", FieldFirm: "firm", FieldStreet: "street, with the number of the house", FieldPostcode: "postcode",
			FieldCity: "city", FieldRegion: "region", FieldCountry: "country", FieldEmail: "email address", FieldPhone: "telephone number",
		},
	},
	"de": {
		agree:        "Als Inhaber von %s oder in dessen Namen stimme ich dem Registrierungsvertrag mit %s zu: %s. Als Inhaber habe ich Rechte und Pflichten: %s",
		agreeCountry: "Als Inhaber von %s oder in dessen Namen stimme ich dem Registrierungsvertrag mit %s zu: %s, und den Bedingungen der Vergabestelle für .%s: %s",
		faults: map[Fault]string{
			NotAName: "ein Name besteht aus Buchstaben von a bis z, Ziffern und Bindestrichen dazwischen", NotSold: "Domains mit dieser Endung gibt es hier nicht",
			Taken: "%s hat schon jemand. Bitte wählen Sie einen anderen Namen", Premium: "%s kostet mehr als andere mit dieser Endung und wird hier nicht verkauft. Bitte wählen Sie einen anderen Namen",
			NobodyKnows: "die Vergabestelle sagt gerade nicht, ob dieser Name frei ist. Versuchen Sie es in einer Minute noch einmal",
			Missing:     "geben Sie zum Inhaber noch an: %s", Wrong: "das kann zum Inhaber nicht stimmen: %s", WrongPhone: "geben Sie die Telefonnummer des Inhabers mit der Vorwahl des Landes ein, zum Beispiel +49 30 1234567",
			Refused: "der Registrar nimmt das nicht an: %s", NoTarget: "wählen Sie das Projekt, das die Domain bekommt, oder geben Sie mindestens zwei Nameserver ein",
			WrongServer: "%s kann kein Nameserver für diese Domain sein", NoPlace: "das Projekt kann sie nicht bekommen: %s",
			PayFirst: "die Rechnungen für Ihre letzten Domains sind noch nicht bezahlt. Bitte bezahlen Sie sie zuerst",
			NotOut:   "%s ist nicht ausgelaufen, oder es ist nur noch die Rechnung zu bezahlen. Sehen Sie unter „Domains“ nach", NoWayBack: "%s holen wir nicht von selbst zurück. Bitte fragen Sie uns", TooLate: "die Vergabestelle verlangt für %s inzwischen mehr. Laden Sie die Seite neu",
			NobodyHasIt: "%s hat niemand, also gibt es nichts umzuziehen. Sie können sie registrieren", NotMovable: "%s kann nicht mit einem Code zu uns umziehen. Bitte fragen Sie uns", IsHere: "%s ist schon bei uns",
			NoCode: "geben Sie den Code ein, mit dem die Domain umzieht. Ihr bisheriger Anbieter hat ihn", Signed: "die DNS-Einträge von %s sind signiert (DNSSEC). Lassen Sie das bei Ihrem bisherigen Anbieter abschalten, und warten Sie einen Tag. Oder lassen Sie die Domain dorthin führen, wohin sie jetzt führt",
		},
		fields: map[string]string{
			FieldFirstName: "Vorname", FieldLastName: "Nachname", FieldFirm: "Firma", FieldStreet: "Straße mit Hausnummer", FieldPostcode: "Postleitzahl",
			FieldCity: "Ort", FieldRegion: "Region", FieldCountry: "Land", FieldEmail: "E-Mail-Adresse", FieldPhone: "Telefonnummer",
		},
	},
}

func sayingsIn(language string) sayings {
	if w, ok := saidIn[language]; ok {
		return w
	}
	return saidIn[paper.Usual]
}

// AgreementText is what the holder of a domain ticks: the agreement with the registrar, and what
// comes with it.
func AgreementText(language, name string, e Sold) string {
	words, a := sayingsIn(language), AgreementFor(e.Registrar.Kind, e.Ending.Name, language)
	if a.Rights {
		return fmt.Sprintf(words.agree, name, a.Registrar, a.URL, RightsURL)
	}
	return fmt.Sprintf(words.agreeCountry, name, a.Registrar, a.URL, e.Ending.Name, a.Registry)
}

// Say is why a domain cannot be ordered, in the language of whoever orders it. Any other error
// stays what it is.
func Say(language, name string, err error) error {
	var f *OrderError
	if !errors.As(err, &f) {
		return err
	}
	w := sayingsIn(language)
	code := connect.CodeFailedPrecondition
	text := w.faults[f.Kind]
	switch f.Kind {
	case Taken, Premium, NotOut, NoWayBack, TooLate, NobodyHasIt, NotMovable, IsHere, Signed:
		text = fmt.Sprintf(text, name)
	case Missing, Wrong:
		code, text = connect.CodeInvalidArgument, fmt.Sprintf(text, w.fields[f.Field])
	case WrongServer:
		code, text = connect.CodeInvalidArgument, fmt.Sprintf(text, f.Field)
	case Refused, NoPlace:
		text = fmt.Sprintf(text, f.Text)
	case NotAName, WrongPhone, NoTarget, NoCode:
		code = connect.CodeInvalidArgument
	case NobodyKnows:
		code = connect.CodeUnavailable
	}
	return connect.NewError(code, text)
}
