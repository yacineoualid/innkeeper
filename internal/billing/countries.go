// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
)

// rule is what a country asks of bills beyond what is on them (ADR-0047, decision 17).
type rule struct {
	// enough says that Innkeeper's bills can be used there, with what the text says in mind.
	enough bool
	text   string
	source string
}

const commission = "https://ec.europa.eu/digital-building-blocks/sites/display/DIGITAL/eInvoicing+in+"

// rules are those that were found on 2026-12-26. Somebody looks through them with each
// release: they change several times a year (docs/releases.md).
var rules = map[string]rule{
	"BE": {false, "In Belgium, bills to Belgian firms go over the network Peppol since January 2026. A PDF by email is not enough. For consumers and for customers abroad, these bills can be used.", commission + "Belgium"},
	"DE": {true, "In Germany, bills to German firms have to be e-invoices from 2027 on, and from 2028 on for hosts with up to 800,000 euros a year. These bills are such: the file has the data inside, and may go by email.", commission + "Germany"},
	"ES": {true, "In Spain, programs for bills have to chain them and put a code on each from 6 October 2028 on (Verifactu). Until then, these bills can be used. Ask your adviser whether you want to begin with a program that will change by then.", "https://www.boe.es/buscar/act.php?id=BOE-A-2023-24840"},
	"FR": {false, "In France, a program with which consumers are billed needs a certificate, or a statement by whoever makes it (CGI, article 286). Innkeeper has neither yet. Bills to French firms go through a platform, for small hosts from September 2027 on. Hosts that are let off the VAT, and those with firms as customers only, are not concerned by the first rule.", "https://bofip.impots.gouv.fr/bofip/10691-PGP.html"},
	"GR": {false, "In Greece, bills are reported to the platform myDATA, and those to firms go through an approved provider. Innkeeper does neither.", commission + "Greece"},
	"HR": {false, "In Croatia, bills to consumers are signed and reported to the tax office at once, however they are paid, and those to firms go through the state's network. Innkeeper does neither.", "https://narodne-novine.nn.hr/clanci/sluzbeni/2025_06_89_1233.html"},
	"HU": {false, "In Hungary, all bills are reported to the tax office at once. Innkeeper does not do that.", commission + "Hungary"},
	"IT": {false, "In Italy, bills go through the state's exchange SdI, those to consumers included. A bill that does not counts as not issued. Innkeeper does not send them there.", commission + "Italy"},
	"PL": {false, "In Poland, bills to firms go through the state's platform KSeF. Innkeeper does not send them there. For consumers, these bills can be used.", commission + "Poland"},
	"PT": {false, "In Portugal, bills may only be written with a certified program. Innkeeper is not certified.", commission + "Portugal"},
	"RO": {false, "In Romania, all bills go through RO e-Factura, those to consumers included. Innkeeper does not send them there.", commission + "Romania"},
	"SK": {false, "In Slovakia, bills to firms go over the network Peppol from January 2027 on. A PDF by email is not enough. For consumers, these bills can be used.", commission + "Slovakia"},
}

// ruleOf is what a host in a country should know before the first bill, or nil.
func ruleOf(country string) *billingv1.CountryRule {
	r, ok := rules[country]
	if !ok {
		return nil
	}
	return &billingv1.CountryRule{Country: country, Enough: r.enough, Text: r.text, Source: r.source}
}
