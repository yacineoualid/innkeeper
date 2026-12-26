// SPDX-License-Identifier: AGPL-3.0-only

package tax

// smallNotes are what small enterprises usually write on invoices without tax, by country.
// They are suggestions: each host decides, as the words of the law change.
//
// Germany asks for the exemption to be named (§ 34a UStDV, since 2025). In France, the
// article gets another number with the move of the VAT into a code of its own in 2027, and
// the words from before are allowed for a while.
var smallNotes = map[string]string{
	"AT": "Umsatzsteuerfrei aufgrund der Kleinunternehmerregelung",
	"DE": "Steuerbefreit als Kleinunternehmer (§ 19 UStG)",
	"FR": "TVA non applicable, art. 293 B du CGI",
}

// SmallNote returns what small enterprises in a country usually write on invoices, or
// nothing if this package does not know it.
func SmallNote(country string) string { return smallNotes[country] }
