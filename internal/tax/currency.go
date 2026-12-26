// SPDX-License-Identifier: AGPL-3.0-only

package tax

// currencies are those of the countries in which an invoice has to say the tax in the
// country's own currency, too, if it is in another one (article 230 of the VAT Directive,
// and the same in the UK, Switzerland and Norway).
var currencies = map[string]string{
	"CZ": "CZK", "DK": "DKK", "HU": "HUF", "PL": "PLN", "RO": "RON", "SE": "SEK",
	"GB": "GBP", "CH": "CHF", "NO": "NOK", "IS": "ISK",
}

// CurrencyOf returns the currency in which a seller in a country has to say the tax, or
// nothing where this package does not know of such a rule.
func CurrencyOf(country string) string {
	if of, ok := countriesOf[country]; ok {
		country = of
	}
	if c, ok := currencies[country]; ok {
		return c
	}
	if InEU(country) {
		return "EUR"
	}
	return ""
}
