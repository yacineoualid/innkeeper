// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"strings"
)

// To what the holder of a domain agrees besides the host's terms (ADR-0053, decision 15). The
// contract about a domain is between its holder and the registrar, and in many countries with the
// registry, too. Both registrars ask that each holder agrees to it, that whoever sells says who the
// registrar is, and that there is a link to ICANN's page on the rights of holders. An order keeps
// what was agreed to, with the domain, the holder and the day, for as long as there are books.

// RightsURL is ICANN's page on what the holder of a domain can ask, and has to do.
const RightsURL = "https://www.icann.org/resources/pages/benefits-2013-09-16-en"

// Agreement is what the holder of a domain agrees to.
type Agreement struct {
	// Registrar is who registers it, and URL where its agreement with holders is. These are the
	// pages that stay the same when there is another version.
	Registrar, URL string
	// Registry is where the terms of the country's registry are. Empty for endings of three letters
	// and more: their rules are part of the registrar's agreement.
	Registry string
	// Rights says that the holder has the rights and duties that ICANN gives them.
	Rights bool
}

var (
	registrarTerms = map[string]Agreement{
		kindOpenprovider: {Registrar: "Openprovider (Hosting Concepts B.V.)", URL: "https://www.openprovider.com/company/policies"},
		kindOpenSRS:      {Registrar: "OpenSRS (Tucows Domains Inc.)", URL: "https://opensrs.com/contract/"},
	}
	// registryTerms are in English, and registryTermsDE in German where there are some. Each of them
	// answered on 27 December 2026.
	registryTerms = map[string]string{
		"at": "https://www.nic.at/en/terms",
		"be": "https://www.dnsbelgium.be/en/registrars/documents",
		"ch": "https://www.nic.ch/terms/agb/",
		"co": "https://registry.co/co-registration-policies",
		"de": "https://www.denic.de/fileadmin/Downloads/Rechtliches/DENIC-Domain_Terms_and_Conditions_EN.pdf",
		"eu": "https://www.eurid.eu/en/document-repository/",
		"io": "https://www.nic.io/rules.htm",
		"me": "https://domain.me/policies/",
		"nl": "https://www.sidn.nl/en/nl-domain-name/general-terms-and-conditions-for-nl-registrants",
		"us": "https://www.about.us/policies",
	}
	registryTermsDE = map[string]string{
		"at": "https://www.nic.at/de/agb",
		"ch": "https://www.nic.ch/de/terms/agb/",
		"de": "https://www.denic.de/fileadmin/Downloads/Rechtliches/DENIC-Domainbedingungen_DE.pdf",
	}
)

// AgreementFor is what the holder of a domain of an ending agrees to, if a registrar of a kind
// registers it.
func AgreementFor(kind, ending, language string) Agreement {
	a := registrarTerms[kind]
	if a.Registry = registryTerms[ending]; a.Registry == "" {
		a.Rights = true
		return a
	}
	if de := registryTermsDE[ending]; de != "" && strings.EqualFold(language, "de") {
		a.Registry = de
	}
	return a
}
