// SPDX-License-Identifier: AGPL-3.0-only

package paper

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// level is how much of an invoice the data has: all of the European standard.
const level = "EN 16931"

// node is an element of XML, written out by hand: the order of the elements matters, and is
// the best seen where they are.
type node struct {
	name  string
	attrs string
	text  string
	nodes []node
	// always says that it is there also if nothing is in it.
	always bool
}

func el(name string, nodes ...node) node { return node{name: name, nodes: nodes} }
func leaf(name, text string) node        { return node{name: name, text: text} }

// with adds an attribute, whose value is of ours.
func (n node) with(name, value string) node {
	n.attrs += fmt.Sprintf(" %s=%q", name, value)
	return n
}

// write leaves out what has nothing in it.
func (n node) write(b *bytes.Buffer) {
	if n.text == "" {
		var inner bytes.Buffer
		for _, c := range n.nodes {
			c.write(&inner)
		}
		if inner.Len() > 0 || n.always {
			fmt.Fprintf(b, "<%s%s>%s</%s>", n.name, n.attrs, inner.Bytes(), n.name)
		}
		return
	}
	fmt.Fprintf(b, "<%s%s>", n.name, n.attrs)
	_ = xml.EscapeText(b, []byte(n.text)) // a buffer takes all
	fmt.Fprintf(b, "</%s>", n.name)
}

func day(name string, t time.Time) node {
	return el(name, leaf("udt:DateTimeString", t.UTC().Format("20060102")).with("format", "102"))
}

func plain(m *salesv1.Money) string {
	a, err := money.New(m.GetUnits(), m.GetCurrency())
	if err != nil {
		return "0"
	}
	text, _, _ := strings.Cut(a.String(), " ")
	return text
}

// category is how the standard names a way in which something is taxed, and why there is no
// tax. Alone says that nothing on the paper is taxed in another way.
func (w *words) category(t *salesv1.Tax, p *billingv1.Parties, alone bool) (code, reason, reasonCode string) {
	switch t.GetKind() {
	case salesv1.SaleKind_SALE_KIND_REVERSE:
		return "AE", w.reverse, "VATEX-EU-AE"
	case salesv1.SaleKind_SALE_KIND_EXEMPT:
		return "E", cmp.Or(p.GetExemptNote(), w.vat+": 0"), ""
	case salesv1.SaleKind_SALE_KIND_OUTSIDE, salesv1.SaleKind_SALE_KIND_NONE:
		if !alone {
			// The standard does not let "not subject to VAT" stand beside anything else.
			return "E", w.outside, ""
		}
		return "O", w.outside, "VATEX-EU-O"
	}
	if t.GetRate() == 0 {
		return "Z", "", ""
	}
	return "S", "", ""
}

// vatNumber returns a number as the standard wants it, with the country before it, or
// nothing if it is another kind of number.
func vatNumber(p *billingv1.Party) string {
	country, number := p.GetAddress().GetCountry(), strings.ToUpper(p.GetTaxNumber())
	if n, err := tax.ParseNumber(country, number); err == nil {
		return n.String()
	}
	number = strings.NewReplacer(" ", "", ".", "", "-", "").Replace(number)
	if !tax.InEU(country) && len(number) > 4 && strings.HasPrefix(number, country) {
		return number
	}
	return ""
}

// party writes a side. Bare says that its VAT number must not be named as one.
func party(name string, p *billingv1.Party, seller, bare bool) node {
	a := p.GetAddress()
	vat, other := vatNumber(p), ""
	if vat == "" && seller {
		other = p.GetTaxNumber()
	}
	id := ""
	if bare && vat != "" {
		vat = ""
		if seller {
			id, other = p.GetTaxNumber(), p.GetTaxNumber()
		}
	}
	lines := append(a.GetLines(), "", "", "")
	n := el(name, leaf("ram:ID", id), leaf("ram:Name", p.GetName()))
	if seller {
		n.nodes = append(n.nodes,
			el("ram:SpecifiedLegalOrganization", leaf("ram:ID", p.GetRegistration()), leaf("ram:TradingBusinessName", p.GetTradeName())),
			el("ram:DefinedTradeContact",
				leaf("ram:PersonName", ifAny(cmp.Or(p.GetTradeName(), p.GetName()), p.GetPhone(), p.GetEmail())),
				el("ram:TelephoneUniversalCommunication", leaf("ram:CompleteNumber", p.GetPhone())),
				el("ram:EmailURIUniversalCommunication", leaf("ram:URIID", p.GetEmail()))))
	}
	n.nodes = append(n.nodes,
		el("ram:PostalTradeAddress", leaf("ram:PostcodeCode", a.GetPostcode()), leaf("ram:LineOne", lines[0]), leaf("ram:LineTwo", lines[1]), leaf("ram:LineThree", lines[2]),
			leaf("ram:CityName", a.GetCity()), leaf("ram:CountryID", a.GetCountry()), leaf("ram:CountrySubDivisionName", a.GetRegion())),
		el("ram:URIUniversalCommunication", leaf("ram:URIID", p.GetEmail()).with("schemeID", "EM")),
		el("ram:SpecifiedTaxRegistration", leaf("ram:ID", vat).with("schemeID", "VA")),
		el("ram:SpecifiedTaxRegistration", leaf("ram:ID", other).with("schemeID", "FC")))
	return n
}

// ifAny is a text if one of the others is there.
func ifAny(text string, others ...string) string {
	for _, o := range others {
		if o != "" {
			return text
		}
	}
	return ""
}

// price is what one costs without tax. If that is no number with up to four digits after
// the point, it is said for all of them: the line would not be their product.
func price(l *billingv1.InvoiceLine) (amount, of string) {
	c, _ := money.CurrencyOf(l.GetNet().GetCurrency())
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(c.Decimals)), nil)
	one := new(big.Rat).SetFrac(big.NewInt(l.GetNet().GetUnits()), new(big.Int).Mul(scale, big.NewInt(int64(l.GetQuantity()))))
	for digits := c.Decimals; digits <= 4; digits++ {
		text := one.FloatString(digits)
		if back, ok := new(big.Rat).SetString(text); ok && back.Cmp(one) == 0 {
			return text, "1"
		}
	}
	return plain(l.GetNet()), strconv.FormatUint(uint64(l.GetQuantity()), 10)
}

// usesData reports whether a paper has the data of the standard: it is for sellers in
// Europe, for currencies with cents, and for taxes of Europe.
func usesData(d *billingv1.InvoiceDetails) bool {
	// Taxes of the USA are none that the standard knows.
	if slices.ContainsFunc(d.GetTaxes(), func(t *billingv1.InvoiceTax) bool {
		return t.GetTax().GetKind() == salesv1.SaleKind_SALE_KIND_ASKED
	}) {
		return false
	}
	c, _ := money.CurrencyOf(d.GetInvoice().GetGross().GetCurrency())
	return c.Decimals <= 2 && tax.CurrencyOf(d.GetParties().GetSeller().GetAddress().GetCountry()) != ""
}

// data writes a paper for programs: the syntax CII of the European standard EN 16931.
func (p Paper) data(w *words) []byte {
	d, i, both := p.Details, p.Details.GetInvoice(), p.Details.GetParties()
	currency := i.GetGross().GetCurrency()
	credit := i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE
	kind := "380"
	if credit {
		kind = "381"
	}
	alone, bare := len(d.GetTaxes()) == 1, false
	type taxed struct{ code, reason, reasonCode, rate string }
	taxes := make([]taxed, len(d.GetTaxes()))
	for n, t := range d.GetTaxes() {
		x := &taxes[n]
		x.code, x.reason, x.reasonCode = w.category(t.GetTax(), both, alone)
		x.rate = strconv.FormatFloat(float64(t.GetTax().GetRate())/100, 'f', 2, 64)
		if x.code == "O" {
			// So the standard has it: no rate, and no VAT numbers either.
			x.rate, bare = "", true
		}
	}

	notes := []node{el("ram:IncludedNote", leaf("ram:Content", d.GetNote()))}
	if credit {
		notes = append(notes, el("ram:IncludedNote", leaf("ram:Content", fmt.Sprintf(w.takesBack, i.GetCorrectsNumber(), w.on(d.GetCorrectsOn().AsTime())))))
	}
	head := el("rsm:ExchangedDocument", leaf("ram:ID", i.GetNumber()), leaf("ram:TypeCode", kind), day("ram:IssueDateTime", i.GetIssuedOn().AsTime()))
	head.nodes = append(head.nodes, notes...)

	deal := el("rsm:SupplyChainTradeTransaction")
	for n, l := range d.GetLines() {
		one, of := price(l)
		x := taxes[l.GetTax()-1]
		period := node{}
		if l.GetFrom() != nil {
			period = el("ram:BillingSpecifiedPeriod", day("ram:StartDateTime", l.GetFrom().AsTime()), day("ram:EndDateTime", l.GetTo().AsTime()))
		}
		basis := node{}
		if of != "1" {
			basis = leaf("ram:BasisQuantity", of).with("unitCode", "C62")
		}
		deal.nodes = append(deal.nodes, el("ram:IncludedSupplyChainTradeLineItem",
			el("ram:AssociatedDocumentLineDocument", leaf("ram:LineID", strconv.Itoa(n+1))),
			el("ram:SpecifiedTradeProduct", leaf("ram:Name", l.GetDescription())),
			el("ram:SpecifiedLineTradeAgreement", el("ram:NetPriceProductTradePrice", leaf("ram:ChargeAmount", one), basis)),
			el("ram:SpecifiedLineTradeDelivery", leaf("ram:BilledQuantity", strconv.FormatUint(uint64(l.GetQuantity()), 10)).with("unitCode", "C62")), // one
			el("ram:SpecifiedLineTradeSettlement",
				el("ram:ApplicableTradeTax", leaf("ram:TypeCode", "VAT"), leaf("ram:CategoryCode", x.code), leaf("ram:RateApplicablePercent", x.rate)),
				period,
				el("ram:SpecifiedTradeSettlementLineMonetarySummation", leaf("ram:LineTotalAmount", plain(l.GetNet()))))))
	}
	deal.nodes = append(deal.nodes,
		el("ram:ApplicableHeaderTradeAgreement", party("ram:SellerTradeParty", both.GetSeller(), true, bare), party("ram:BuyerTradeParty", both.GetBuyer(), false, bare)))
	from, to, whole := period(d)
	if whole {
		deal.nodes = append(deal.nodes, node{name: "ram:ApplicableHeaderTradeDelivery", always: true})
	} else {
		deal.nodes = append(deal.nodes, el("ram:ApplicableHeaderTradeDelivery", el("ram:ActualDeliverySupplyChainEvent", day("ram:OccurrenceDateTime", i.GetIssuedOn().AsTime()))))
	}

	home := d.GetHomeTax()
	settle := el("ram:ApplicableHeaderTradeSettlement", leaf("ram:PaymentReference", i.GetReference()))
	if home != nil {
		settle.nodes = append(settle.nodes, leaf("ram:TaxCurrencyCode", home.GetCurrency()))
	}
	settle.nodes = append(settle.nodes, leaf("ram:InvoiceCurrencyCode", currency))
	if bank := both.GetSeller().GetBank(); bank != nil && !credit {
		iban, code, account := "", "30", bank.GetNumber()
		if isIBAN(bank.GetNumber()) {
			iban, account = strings.ReplaceAll(bank.GetNumber(), " ", ""), ""
			if currency == "EUR" {
				code = "58" // a transfer in the Single Euro Payments Area
			}
		}
		bic := ""
		if isBIC(bank.GetBankCode()) {
			bic = bank.GetBankCode()
		}
		settle.nodes = append(settle.nodes, el("ram:SpecifiedTradeSettlementPaymentMeans", leaf("ram:TypeCode", code),
			el("ram:PayeePartyCreditorFinancialAccount", leaf("ram:IBANID", iban), leaf("ram:AccountName", cmp.Or(bank.GetHolder(), both.GetSeller().GetName())), leaf("ram:ProprietaryID", account)),
			el("ram:PayeeSpecifiedCreditorFinancialInstitution", leaf("ram:BICID", bic))))
	}
	for n, t := range d.GetTaxes() {
		x := taxes[n]
		settle.nodes = append(settle.nodes, el("ram:ApplicableTradeTax", leaf("ram:CalculatedAmount", plain(t.GetAmount())), leaf("ram:TypeCode", "VAT"), leaf("ram:ExemptionReason", x.reason),
			leaf("ram:BasisAmount", plain(t.GetNet())), leaf("ram:CategoryCode", x.code), leaf("ram:ExemptionReasonCode", x.reasonCode), leaf("ram:RateApplicablePercent", x.rate)))
	}
	if whole {
		settle.nodes = append(settle.nodes, el("ram:BillingSpecifiedPeriod", day("ram:StartDateTime", from), day("ram:EndDateTime", to)))
	}
	if credit {
		settle.nodes = append(settle.nodes, el("ram:SpecifiedTradePaymentTerms", leaf("ram:Description", w.mailCreditRest)))
	}
	if i.GetDueOn() != nil {
		settle.nodes = append(settle.nodes, el("ram:SpecifiedTradePaymentTerms", day("ram:DueDateDateTime", i.GetDueOn().AsTime())))
	}
	totals := el("ram:SpecifiedTradeSettlementHeaderMonetarySummation", leaf("ram:LineTotalAmount", plain(i.GetNet())), leaf("ram:TaxBasisTotalAmount", plain(i.GetNet())),
		leaf("ram:TaxTotalAmount", plain(i.GetTax())).with("currencyID", currency))
	if home != nil {
		totals.nodes = append(totals.nodes, leaf("ram:TaxTotalAmount", plain(home)).with("currencyID", home.GetCurrency()))
	}
	totals.nodes = append(totals.nodes, leaf("ram:GrandTotalAmount", plain(i.GetGross())))
	toPay := i.GetGross()
	if paid := p.paid(); paid.GetUnits() > 0 {
		totals.nodes = append(totals.nodes, leaf("ram:TotalPrepaidAmount", plain(paid)))
		toPay = i.GetOwed()
	}
	totals.nodes = append(totals.nodes, leaf("ram:DuePayableAmount", plain(toPay)))
	settle.nodes = append(settle.nodes, totals)
	if credit {
		settle.nodes = append(settle.nodes, el("ram:InvoiceReferencedDocument", leaf("ram:IssuerAssignedID", i.GetCorrectsNumber()),
			el("ram:FormattedIssueDateTime", leaf("qdt:DateTimeString", d.GetCorrectsOn().AsTime().Format("20060102")).with("format", "102"))))
	}
	deal.nodes = append(deal.nodes, settle)

	var b bytes.Buffer
	b.WriteString(xml.Header)
	el("rsm:CrossIndustryInvoice",
		el("rsm:ExchangedDocumentContext", el("ram:GuidelineSpecifiedDocumentContextParameter", leaf("ram:ID", "urn:cen.eu:en16931:2017"))),
		head, deal,
	).with("xmlns:rsm", "urn:un:unece:uncefact:data:standard:CrossIndustryInvoice:100").
		with("xmlns:ram", "urn:un:unece:uncefact:data:standard:ReusableAggregateBusinessInformationEntity:100").
		with("xmlns:qdt", "urn:un:unece:uncefact:data:standard:QualifiedDataType:100").
		with("xmlns:udt", "urn:un:unece:uncefact:data:standard:UnqualifiedDataType:100").write(&b)
	return b.Bytes()
}

// period is the first and the last day of all lines, if all have some.
func period(d *billingv1.InvoiceDetails) (from, to time.Time, whole bool) {
	for _, l := range d.GetLines() {
		if l.GetFrom() == nil {
			return from, to, false
		}
		if f := l.GetFrom().AsTime(); from.IsZero() || f.Before(from) {
			from = f
		}
		if t := l.GetTo().AsTime(); t.After(to) {
			to = t
		}
	}
	return from, to, true
}

func isIBAN(s string) bool {
	s = strings.ReplaceAll(s, " ", "")
	return len(s) > 14 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' && s[2] >= '0' && s[2] <= '9' && s[3] >= '0' && s[3] <= '9'
}

// isBIC tells a BIC from a number of the country's own banks.
func isBIC(s string) bool {
	if len(s) != 8 && len(s) != 11 {
		return false
	}
	for _, c := range s[:6] {
		if c < 'A' || c > 'Z' {
			return false
		}
	}
	return true
}
