// SPDX-License-Identifier: AGPL-3.0-only

package tax

import "strings"

// Place is where somebody is, for the tax office.
type Place struct {
	// Country is ISO 3166-1 alpha-2, such as "FR".
	Country string
	// Region is a state or province, where addresses have one.
	Region   string
	Postcode string
}

// area is a place as the tax on services sees it.
type area struct {
	// country whose tax it is: FR for Monaco.
	country string
	// rate names the rate in the tables: the country, or a region with one of its own.
	rate string
	// eu is false for places that belong to a country of the EU, and not to the area where
	// its rules on VAT hold.
	eu bool
	// free is a place where the country's tax does not hold. It may have one of its own, as
	// the Canary Islands do.
	free bool
}

// countriesOf are places with a code of their own whose tax is another country's.
var countriesOf = map[string]string{"MC": "FR", "IM": "GB", "LI": "CH"}

// overseas are the parts of France overseas with codes of their own. The first three have
// a rate of their own, in two there is no tax on sales, and the others have taxes of their
// own.
var overseas = map[string]string{
	"GP": "FR-DOM", "MQ": "FR-DOM", "RE": "FR-DOM",
	"GF": "", "YT": "",
}

// areaOf finds out where a place is. Postcodes tell the regions apart that countries do
// not: only those of the countries below are looked at.
func areaOf(p Place) area {
	c := p.Country
	if c == "AX" { // Finland's tax office treats Åland as a country outside the EU
		return area{country: "FI", free: true}
	}
	if of, ok := countriesOf[c]; ok {
		c = of
	}
	if rate, ok := overseas[c]; ok {
		return area{country: "FR", rate: rate, free: rate == ""}
	}
	post := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(p.Postcode))
	post = strings.TrimPrefix(post, c)
	begins := func(with ...string) bool {
		for _, w := range with {
			if strings.HasPrefix(post, w) {
				return true
			}
		}
		return false
	}
	out := area{country: c, rate: c, eu: InEU(c)}
	switch c {
	case "FR":
		switch {
		case begins("971", "972", "974") && !begins("97133", "97150"): // Saint-Barthélemy, Saint-Martin
			return area{country: c, rate: "FR-DOM"}
		case begins("973", "976"):
			return area{country: c, free: true}
		case begins("97", "98") && !begins("980"): // 980 is Monaco
			return area{country: "FR", free: true}
		}
	case "ES":
		if begins("35", "38", "51", "52") { // the Canary Islands, Ceuta and Melilla
			return area{country: c, free: true}
		}
	case "DE":
		if begins("27498", "78266") { // Heligoland and Büsingen
			return area{country: c, free: true}
		}
	case "IT":
		if begins("23041", "22061") { // Livigno and Campione d'Italia
			return area{country: c, free: true}
		}
	case "GR":
		if begins("63086") { // Mount Athos
			return area{country: c, free: true}
		}
	case "FI":
		if begins("22") { // Åland
			return area{country: c, free: true}
		}
	case "PT":
		switch {
		case begins("90", "91", "92", "93", "94"):
			out.rate = "PT-30"
		case begins("95", "96", "97", "98", "99"):
			out.rate = "PT-20"
		}
	case "AT":
		if begins("6691", "6991", "6992", "6993") {
			out.rate = "AT-19"
		}
	}
	return out
}

// Distance reports whether a sale to a consumer in another country counts for the limit
// that the EU has for a year: both are in the area of its rules on VAT, and not in the same
// country. Of the buyer, only the country is known.
func Distance(seller Place, buyer string) bool {
	from, to := areaOf(seller), areaOf(Place{Country: buyer})
	return from.eu && to.eu && from.country != to.country
}

// AreaOfEU reports whether the EU's rules on VAT hold where somebody is.
func AreaOfEU(p Place) bool { return areaOf(p).eu }
