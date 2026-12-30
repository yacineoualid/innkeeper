// SPDX-License-Identifier: AGPL-3.0-only

package paper_test

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
)

func on(y, m, d int) *timestamppb.Timestamp {
	return timestamppb.New(time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC))
}

type line struct {
	text     string
	quantity uint32
	net      int64
	tax      uint32
	timed    bool
}

type taxed struct {
	kind        salesv1.SaleKind
	country     string
	rate        uint32
	net, amount int64
}

// bill makes one whose sums are those of its taxes.
func bill(currency, language string, lines []line, taxes ...taxed) paper.Paper {
	m := func(n int64) *salesv1.Money { return &salesv1.Money{Units: n, Currency: currency} }
	var net, tax int64
	d := &billingv1.InvoiceDetails{Parties: &billingv1.Parties{
		Seller: &billingv1.Party{
			Name: "Ada Hosting GmbH", TradeName: "Ada Hosting", Firm: true, TaxNumber: "DE123456789", Registration: "Amtsgericht Berlin HRB 12345", Email: "bills@ada.example", Phone: "+49 30 1234567",
			Address: &salesv1.PostalAddress{Lines: []string{"Musterstraße 1"}, Postcode: "10115", City: "Berlin", Country: "DE"},
			Bank:    &salesv1.BankAccount{Number: "DE89 3704 0044 0532 0130 00", BankCode: "COBADEFFXXX", BankName: "Commerzbank"},
		},
		Buyer: &billingv1.Party{
			Name: "Anna Łukasik-Παππά", Email: "anna@bakery.example", Address: &salesv1.PostalAddress{Lines: []string{"Backstraße 2", "Hinterhaus"}, Postcode: "80331", City: "München", Country: "DE"},
		},
	}}
	for _, l := range lines {
		x := &billingv1.InvoiceLine{Description: l.text, Quantity: l.quantity, Net: m(l.net), Price: m(l.net), Tax: l.tax}
		if l.timed {
			x.From, x.To = on(2027, 1, 1), on(2027, 1, 31)
		}
		d.Lines = append(d.Lines, x)
	}
	for _, t := range taxes {
		net, tax = net+t.net, tax+t.amount
		d.Taxes = append(d.Taxes, &billingv1.InvoiceTax{Tax: &salesv1.Tax{Kind: t.kind, Country: t.country, Name: "VAT", Rate: t.rate}, Net: m(t.net), Amount: m(t.amount)})
	}
	d.Invoice = &billingv1.Invoice{
		Kind: billingv1.InvoiceKind_INVOICE_KIND_INVOICE, State: billingv1.InvoiceState_INVOICE_STATE_OPEN, Number: "INV-2027-0001", Reference: "RF64INV20270001", Language: language,
		IssuedOn: on(2027, 1, 4), DueOn: on(2027, 1, 18), Net: m(net), Tax: m(tax), Gross: m(net + tax), Owed: m(net + tax),
	}
	return paper.Paper{Details: d, Made: time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)}
}

func papers() map[string]paper.Paper {
	home := func(net, tax int64) taxed { return taxed{salesv1.SaleKind_SALE_KIND_HOME, "DE", 1900, net, tax} }
	hosting := line{"Small hosting (bakery)", 1, 420, 1, true}
	out := map[string]paper.Paper{
		"home":      bill("EUR", "en", []line{hosting, {"Moving your site here, with its email and all that belongs to it, and a look at whether it still works afterwards", 2, 12000, 1, false}}, home(12420, 2360)),
		"german":    bill("EUR", "de", []line{hosting, {"Umzug Ihrer Seite", 3, 100001, 1, false}}, home(100421, 19080)),
		"reverse":   bill("EUR", "en", []line{hosting}, taxed{salesv1.SaleKind_SALE_KIND_REVERSE, "FR", 0, 420, 0}),
		"outside":   bill("EUR", "en", []line{hosting}, taxed{salesv1.SaleKind_SALE_KIND_OUTSIDE, "", 0, 420, 0}),
		"mixed":     bill("EUR", "de", []line{hosting, {"Umzug", 1, 5000, 2, false}}, taxed{salesv1.SaleKind_SALE_KIND_OUTSIDE, "", 0, 420, 0}, home(5000, 950)),
		"abroad":    bill("EUR", "en", []line{hosting}, taxed{salesv1.SaleKind_SALE_KIND_ABROAD, "FR", 2000, 420, 84}),
		"small":     bill("EUR", "de", []line{hosting}, taxed{salesv1.SaleKind_SALE_KIND_EXEMPT, "", 0, 420, 0}),
		"dollars":   bill("USD", "en", []line{hosting}, home(420, 80)),
		"free":      bill("EUR", "en", []line{{"A present", 1, 0, 1, true}}, home(0, 0)),
		"credit":    bill("EUR", "en", []line{{"Moving your site here", 1, 5000, 1, false}}, home(5000, 950)),
		"korrektur": bill("EUR", "de", []line{{"Umzug Ihrer Seite", 1, 5000, 1, false}}, home(5000, 950)),
	}
	firm := out["reverse"].Details.Parties.Buyer
	firm.Firm, firm.Name, firm.TaxNumber, firm.Address = true, "Boulangerie Anne SARL", "FR12345678901", &salesv1.PostalAddress{Lines: []string{"1 rue du Pain"}, Postcode: "75001", City: "Paris", Country: "FR"}
	for _, n := range []string{"outside", "mixed"} {
		out[n].Details.Parties.Buyer.Address = &salesv1.PostalAddress{Lines: []string{"1 Bread Street"}, Postcode: "10001", City: "New York", Region: "NY", Country: "US"}
	}
	out["abroad"].Details.Parties.Buyer.Address.Country = "FR"
	small := out["small"].Details.Parties
	small.ExemptNote, small.Seller.TaxNumber, small.Seller.TradeName = "Steuerbefreit als Kleinunternehmer (§ 19 UStG)", "12/345/67890", ""
	dollars := out["dollars"].Details
	dollars.HomeTax, dollars.HomeRate, dollars.HomeRateOn = &salesv1.Money{Units: 68, Currency: "EUR"}, "0.854482", on(2026, 12, 31)
	for _, n := range []string{"credit", "korrektur"} {
		c := out[n].Details
		c.Invoice.Kind, c.Invoice.Number, c.Invoice.CorrectsNumber, c.Invoice.Reference = billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE, "CN-2027-0001", "INV-2027-0001", ""
		c.Invoice.DueOn, c.Invoice.Owed, c.CorrectsOn, c.Note = nil, &salesv1.Money{Currency: "EUR"}, on(2027, 1, 4), "You moved it yourself."
	}
	paid := out["home"]
	paid.Details.Invoice.Owed = &salesv1.Money{Units: 10000, Currency: "EUR"}
	paid.Footer = "Thank you for being our customer.\nWe answer the phone from 9 to 5."
	out["home"] = paid

	for name, language := range map[string]string{"opening": "en", "offen": "de"} {
		o := bill("EUR", language, []line{{"Small Hosting - bakery.example (05/12/2026 - 04/01/2027)", 1, 1190, 0, true}, {"Work", 1, 500, 0, false}})
		i := o.Details.Invoice
		i.Kind, i.Number, i.Reference, i.IssuedOn, i.DueOn = billingv1.InvoiceKind_INVOICE_KIND_OPENING, "90", "RF7890", on(2026, 12, 6), on(2026, 12, 20)
		i.Net, i.Gross, i.Owed = &salesv1.Money{Units: 1690, Currency: "EUR"}, &salesv1.Money{Units: 1690, Currency: "EUR"}, &salesv1.Money{Units: 1690, Currency: "EUR"}
		out[name] = o
	}

	long := make([]line, 90)
	var net int64
	for i := range long {
		long[i] = line{"Hosting of a site " + strings.Repeat("with many words ", i%9), uint32(i%4 + 1), int64(1000 + i), 1, i%2 == 0} //nolint:gosec // few
		net += long[i].net
	}
	out["long"] = bill("EUR", "en", long, home(net, (net*19+50)/100))
	return out
}

// TestPapers writes the papers into a folder if one is named, for programs of others that
// judge them (.github/workflows/ci.yml).
func TestPapers(t *testing.T) {
	folder := os.Getenv("INNKEEPER_TEST_PAPERS")
	for name, p := range papers() {
		t.Run(name, func(t *testing.T) {
			file, data := p.Make()
			if again, _ := p.Make(); !bytes.Equal(file, again) {
				t.Error("the same paper is another file")
			}
			if !bytes.HasPrefix(file, []byte("%PDF-1.7")) || len(file) > 60_000 {
				t.Errorf("the file has %d bytes", len(file))
			}
			for d := xml.NewDecoder(bytes.NewReader(data)); ; {
				if _, err := d.Token(); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatal(err)
				}
			}
			// Whatever has the data of the standard is a bill for a program that reads it, with taxes to be paid.
			old := p.Details.Invoice.Kind == billingv1.InvoiceKind_INVOICE_KIND_OPENING
			if (len(data) == 0) != old {
				t.Errorf("it has %d bytes of data", len(data))
			}
			if folder != "" && !old {
				for ext, content := range map[string][]byte{".pdf": file, ".xml": data} {
					if err := os.WriteFile(filepath.Join(folder, name+ext), content, 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

// TestData looks at what the data says, where the standard is particular.
func TestData(t *testing.T) {
	all := papers()
	for name, want := range map[string][]string{
		"home": {
			"<ram:TypeCode>380</ram:TypeCode>", `<udt:DateTimeString format="102">20270104</udt:DateTimeString>`, `<ram:ID schemeID="VA">DE123456789</ram:ID>`, "<ram:ChargeAmount>60.00</ram:ChargeAmount>",
			"<ram:IBANID>DE89370400440532013000</ram:IBANID>", "<ram:TotalPrepaidAmount>47.80</ram:TotalPrepaidAmount><ram:DuePayableAmount>100.00</ram:DuePayableAmount>", "<ram:TypeCode>58</ram:TypeCode>",
		},
		// 1000.01 for three is no price of one.
		"german":  {`<ram:ChargeAmount>1000.01</ram:ChargeAmount><ram:BasisQuantity unitCode="C62">3</ram:BasisQuantity>`},
		"reverse": {"<ram:CategoryCode>AE</ram:CategoryCode>", "VATEX-EU-AE", `<ram:ID schemeID="VA">FR12345678901</ram:ID>`, "<ram:BillingSpecifiedPeriod>"},
		// Who names a VAT number there breaks the standard.
		"outside": {"<ram:CategoryCode>O</ram:CategoryCode><ram:ExemptionReasonCode>VATEX-EU-O</ram:ExemptionReasonCode></ram:ApplicableTradeTax>", `<ram:ID schemeID="FC">DE123456789</ram:ID>`},
		"mixed":   {"<ram:CategoryCode>E</ram:CategoryCode>", "<ram:CategoryCode>S</ram:CategoryCode>", `<ram:ID schemeID="VA">DE123456789</ram:ID>`},
		"small":   {"<ram:CategoryCode>E</ram:CategoryCode>", "Kleinunternehmer", `<ram:ID schemeID="FC">12/345/67890</ram:ID>`},
		"dollars": {"<ram:TaxCurrencyCode>EUR</ram:TaxCurrencyCode>", `<ram:TaxTotalAmount currencyID="EUR">0.68</ram:TaxTotalAmount>`, "<ram:TypeCode>30</ram:TypeCode>"},
		"credit":  {"<ram:TypeCode>381</ram:TypeCode>", "<ram:IssuerAssignedID>INV-2027-0001</ram:IssuerAssignedID>"},
	} {
		_, data := all[name].Make()
		for _, w := range want {
			if !strings.Contains(string(data), w) {
				t.Errorf("%s has no %s", name, w)
			}
		}
	}
	if _, data := all["outside"].Make(); strings.Contains(string(data), `schemeID="VA"`) {
		t.Error("a sale outside of the tax names a VAT number")
	}
	yen := bill("JPY", "en", []line{{"Hosting", 1, 500, 1, true}}, taxed{salesv1.SaleKind_SALE_KIND_HOME, "JP", 1000, 500, 50})
	yen.Details.Parties.Seller.Address.Country = "JP"
	if file, data := yen.Make(); len(data) != 0 || bytes.Contains(file, []byte("/EmbeddedFile")) {
		t.Error("a paper from Japan has the data of the European standard")
	}
}

// TestStates has a bill for somebody in Texas, with the taxes of three places. The European
// standard knows none of them.
func TestStates(t *testing.T) {
	usd := func(n int64) *salesv1.Money { return &salesv1.Money{Units: n, Currency: "USD"} }
	p := bill("USD", "en", []line{{"Small hosting (tacos)", 1, 2000, 1, true}, {"Moving a site", 1, 5000, 2, false}}, taxed{salesv1.SaleKind_SALE_KIND_ASKED, "US", 0, 2000, 132}, taxed{salesv1.SaleKind_SALE_KIND_ASKED, "US", 0, 5000, 0})
	p.Details.Parties.Buyer.Address = &salesv1.PostalAddress{Lines: []string{"1100 Congress Ave"}, Postcode: "78701", City: "Austin", Region: "TX", Country: "US"}
	p.Details.Taxes[0].Places = []*billingv1.PlaceTax{{Place: "Texas", Rate: "6.25", On: usd(1600), Amount: usd(100)}, {Place: "Austin", Rate: "1", On: usd(1600), Amount: usd(16)}, {Place: "Austin MTA", Rate: "1", On: usd(1600), Amount: usd(16)}}
	file, data := p.Make()
	if len(data) != 0 || bytes.Contains(file, []byte("/EmbeddedFile")) || !bytes.HasPrefix(file, []byte("%PDF-1.7")) {
		t.Error("a bill with taxes of the USA has the data of the European standard")
	}
	if folder := os.Getenv("INNKEEPER_TEST_PAPERS"); folder != "" {
		if err := os.WriteFile(filepath.Join(folder, "states.pdf"), file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEmail(t *testing.T) {
	all := papers()
	subject, text := all["home"].Email("https://panel.example.com/panel/bills")
	if subject != "Invoice INV-2027-0001 from Ada Hosting" {
		t.Errorf("the subject is %q", subject)
	}
	for _, want := range []string{"invoice INV-2027-0001 of 4 January 2027 for €147.80.", "transfer €100.00 by 18 January 2027:", "IBAN: DE89 3704 0044 0532 0130 00", "Reference: RF64INV20270001", "https://panel.example.com/panel/bills"} {
		if !strings.Contains(text, want) {
			t.Errorf("the email has no %q:\n%s", want, text)
		}
	}
	subject, text = all["german"].Email("")
	if subject != "Rechnung INV-2027-0001 von Ada Hosting" || !strings.Contains(text, "vom 4. Januar 2027 über 1.195,01 €.") || !strings.Contains(text, "bis zum 18. Januar 2027:") || strings.Contains(text, "https") {
		t.Errorf("%s\n%s", subject, text)
	}
	subject, text = all["korrektur"].Email("")
	if !strings.HasPrefix(subject, "Rechnungskorrektur CN-2027-0001") || !strings.Contains(text, "korrigiert die Rechnung INV-2027-0001") || strings.Contains(text, "IBAN") {
		t.Errorf("%s\n%s", subject, text)
	}
	subject, text = all["offen"].Email("https://panel.example.com/panel/bills")
	if subject != "Offen aus Rechnung 90 von Ada Hosting" || !strings.Contains(text, "aus der Rechnung 90 vom 6. Dezember 2026 sind noch 16,90 € offen") || !strings.Contains(text, "RF7890") {
		t.Errorf("%s\n%s", subject, text)
	}
	subject, text = all["opening"].Email("")
	if subject != "Open from invoice 90 from Ada Hosting" || !strings.Contains(text, "Of invoice 90 of 6 December 2026, €16.90 are still to be paid.") {
		t.Errorf("%s\n%s", subject, text)
	}
	free, text := all["free"].Email("")
	if !strings.Contains(text, "Nothing is to be paid any more.") {
		t.Errorf("%s\n%s", free, text)
	}
}

// TestWaysToPay: "or" is for a second way, and not for the only one.
func TestWaysToPay(t *testing.T) {
	p := papers()["home"]
	p.Details.PayUrl = "https://panel.example.com/pay/x"
	if _, text := p.Email(""); !strings.Contains(text, "IBAN") || !strings.Contains(text, "\nOr pay it by card and in other ways here: https://panel.example.com/pay/x\n") {
		t.Errorf("with a bank account, it says\n%s", text)
	}
	p.Details.Parties.Seller.Bank = nil
	if _, text := p.Email(""); strings.Contains(text, "Or pay") || !strings.Contains(text, "€147.80.\n\nYou can pay it by card and in other ways here: https://panel.example.com/pay/x\n") {
		t.Errorf("without one, it says\n%s", text)
	}
}

// TestOnItsWay: whoever has paid already is not asked for the money again.
func TestOnItsWay(t *testing.T) {
	for name, want := range map[string]string{
		"home": "Your payment is on its way. You need not do anything.", "german": "Ihre Zahlung ist unterwegs. Sie müssen nichts tun.",
		// It has no code to scan either way.
		"dollars": "Your payment is on its way. You need not do anything.",
	} {
		p := papers()[name]
		p.Details.PayUrl = "https://panel.example.com/pay/x"
		asks, _ := p.Make()
		p.Details.Invoice.MovingSince, p.Details.PayUrl = on(2027, 1, 4), ""
		_, text := p.Email("https://panel.example.com/panel/bills")
		if !strings.Contains(text, want) || strings.Contains(text, "IBAN") || strings.Contains(text, "18") {
			t.Errorf("the email of %s says\n%s", name, text)
		}
		file, _ := p.Make()
		if paper.PayCodeMessage(p.Details) != nil || len(file) >= len(asks) {
			t.Errorf("the paper of %s still asks for a transfer: it has %d bytes, and had %d", name, len(file), len(asks))
		}
	}
}

func TestPayCode(t *testing.T) {
	all := papers()
	if c := paper.PayCode(all["home"].Details); c == nil || c.Size != 41 {
		t.Errorf("the code for a bill in euros is %v", c)
	}
	m := paper.PayCodeMessage(all["home"].Details)
	// The large squares are at three corners, and not at the fourth.
	dark := func(x, y uint32) bool { i := y*m.GetSize() + x; return m.GetDark()[i/8]>>(7-i%8)&1 == 1 }
	if last := m.GetSize() - 1; !dark(0, 0) || !dark(last, 0) || !dark(0, last) || dark(1, 1) || !dark(3, 3) {
		t.Error("the message has another code")
	}
	for name, change := range map[string]func(d *billingv1.InvoiceDetails){
		"dollars":         func(d *billingv1.InvoiceDetails) { d.Invoice.Owed.Currency = "USD" },
		"nothing owed":    func(d *billingv1.InvoiceDetails) { d.Invoice.Owed.Units = 0 },
		"another account": func(d *billingv1.InvoiceDetails) { d.Parties.Seller.Bank.Number = "12345678" },
		"outside of it":   func(d *billingv1.InvoiceDetails) { d.Parties.Seller.Bank.Number = "AE070331234567890123456" },
		"no account":      func(d *billingv1.InvoiceDetails) { d.Parties.Seller.Bank = nil },
		"a draft":         func(d *billingv1.InvoiceDetails) { d.Invoice.Number = "" },
	} {
		d := papers()["home"].Details
		change(d)
		if paper.PayCode(d) != nil {
			t.Errorf("%s: there is a code", name)
		}
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{"INV-2027-0001": "INV-2027-0001", "2027/00001": "2027-00001"} {
		if got := paper.FileName(in); got != want {
			t.Errorf("%q is %q", in, got)
		}
	}
}
