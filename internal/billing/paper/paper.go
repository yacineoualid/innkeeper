// SPDX-License-Identifier: AGPL-3.0-only

// Package paper makes the papers of bills and credit notes (ADR-0047, decisions 9 to 12): a
// PDF in the customer's language, with the data of the European standard EN 16931 inside
// for programs (Factur-X, which is ZUGFeRD in Germany), and the words of the email with it.
package paper

import (
	"cmp"
	"fmt"
	"math/big"
	"strings"
	"time"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pdf"
)

// Paper is a bill or a credit note that was just issued.
type Paper struct {
	Details *billingv1.InvoiceDetails
	// Footer is what the host wants at the end of each.
	Footer string
	Made   time.Time
}

// paid is what the customer's credit paid of a bill at once.
func (p Paper) paid() *salesv1.Money {
	i := p.Details.GetInvoice()
	if i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
		return &salesv1.Money{Currency: i.GetGross().GetCurrency()}
	}
	return &salesv1.Money{Units: i.GetGross().GetUnits() - i.GetOwed().GetUnits(), Currency: i.GetGross().GetCurrency()}
}

// The places on a page, in points.
const (
	left   = 20 * pdf.MM
	right  = pdf.Width - 20*pdf.MM
	bottom = pdf.Height - 34*pdf.MM

	atQuantity = 118 * pdf.MM
	atEach     = 145 * pdf.MM
	atTax      = 160 * pdf.MM

	size  = 9.5
	small = 7.5
	line  = 13.0
)

var (
	black = pdf.Gray(0.1)
	gray  = pdf.Gray(0.42)
	rule  = pdf.Gray(0.75)
)

// sheet writes from the top to the bottom, and goes on with another page.
type sheet struct {
	*pdf.Page
	doc *pdf.Doc
	w   *words
	y   float64
	// head is written on top of each page but the first.
	head string
	// again is called on each new page, such as for the head of a table.
	again func()
}

func (s *sheet) next() {
	s.Page = s.doc.Page()
	s.y = 20 * pdf.MM
	if s.head != "" {
		s.Text(left, s.y, pdf.Regular, small, gray, s.head)
		s.y += 2 * line
	}
	if s.again != nil {
		s.again()
	}
}

// room goes on with another page if there is not so much space on this one.
func (s *sheet) room(height float64) {
	if s.y+height > bottom {
		s.next()
	}
}

// paragraph writes text over the whole width.
func (s *sheet) paragraph(f pdf.Font, color pdf.Color, text string) {
	if text == "" {
		return
	}
	for _, l := range pdf.Wrap(f, size, right-left, text) {
		s.room(line)
		s.Text(left, s.y, f, size, color, l)
		s.y += line
	}
	s.y += line / 2
}

// Make returns the file for people, and that for programs, which is empty where the seller's
// country has no use for it.
func (p Paper) Make() (file, data []byte) {
	d, i, both := p.Details, p.Details.GetInvoice(), p.Details.GetParties()
	w := wordsIn(i.GetLanguage())
	seller := cmp.Or(both.GetSeller().GetTradeName(), both.GetSeller().GetName())
	title := w.title(i)
	doc := pdf.New(pdf.Info{Title: title, Author: both.GetSeller().GetName(), Subject: title + ", " + seller, Language: cmp.Or(i.GetLanguage(), Usual), Producer: "Innkeeper", Made: p.Made})
	s := &sheet{doc: doc, w: w}
	s.next()
	s.head = seller + " · " + title

	s.Text(left, 24*pdf.MM, pdf.Bold, 15, black, seller)
	p.parties(s)
	s.y = 100 * pdf.MM
	s.Text(left, s.y, pdf.Bold, 15, black, title)
	s.y += 2 * line
	if i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
		s.paragraph(pdf.Regular, black, fmt.Sprintf(w.takesBack, i.GetCorrectsNumber(), w.on(d.GetCorrectsOn().AsTime())))
	}
	if isOpening(i) {
		s.paragraph(pdf.Regular, black, fmt.Sprintf(w.openingIs, i.GetNumber(), w.on(i.GetIssuedOn().AsTime())))
	}
	p.lines(s)
	p.sums(s)
	p.notes(s)
	p.feet(s)

	if usesData(d) && !isOpening(i) {
		data = p.data(w)
		doc.Invoice(data, level)
	}
	return doc.Bytes(), data
}

// isOpening says that a paper is about what is open of a bill that another program wrote. That one has the taxes: two of
// them for the same thing could be owed twice.
func isOpening(i *billingv1.Invoice) bool {
	return i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_OPENING
}

// OfBill says that something is open from a bill of another program.
func OfBill(language, number string) string { return wordsIn(language).opening + " " + number }

// title is what a paper is, with its number.
func (w *words) title(i *billingv1.Invoice) string {
	if isOpening(i) {
		return w.opening + " " + i.GetNumber()
	}
	if i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
		return w.creditNote + " " + i.GetNumber()
	}
	return w.invoice + " " + i.GetNumber()
}

// address is where somebody is, line by line. The country is named if it is another one
// than from.
func (w *words) address(a *salesv1.PostalAddress, from string) []string {
	out := append([]string(nil), a.GetLines()...)
	out = append(out, strings.Join(strings.Fields(a.GetPostcode()+" "+a.GetCity()+" "+a.GetRegion()), " "))
	if a.GetCountry() != from {
		out = append(out, w.country(a.GetCountry()))
	}
	return out
}

// parties writes who the paper is for, where the window of an envelope shows it, and beside
// it what one looks for first.
func (p Paper) parties(s *sheet) {
	both, i, w := p.Details.GetParties(), p.Details.GetInvoice(), s.w
	sender, buyer := both.GetSeller(), both.GetBuyer()
	const windowWidth = 85 * pdf.MM
	y := 45.0 * pdf.MM
	from := strings.Join(append([]string{sender.GetName()}, w.address(sender.GetAddress(), sender.GetAddress().GetCountry())...), " · ")
	s.Text(left, y, pdf.Regular, 6.5, gray, pdf.Wrap(pdf.Regular, 6.5, windowWidth, from)[0])
	y += 1.4 * line
	for n, l := range append([]string{buyer.GetName()}, w.address(buyer.GetAddress(), sender.GetAddress().GetCountry())...) {
		f := pdf.Regular
		if n == 0 {
			f = pdf.Bold
		}
		for _, part := range pdf.Wrap(f, 10, windowWidth, l) {
			s.Text(left, y, f, 10, black, part)
			y += line
		}
	}
	y = 45*pdf.MM + 1.4*line
	fact := func(name, value string) {
		if value == "" {
			return
		}
		s.Text(118*pdf.MM, y, pdf.Regular, size, gray, name)
		s.TextRight(right, y, pdf.Regular, size, black, value)
		y += 1.15 * line
	}
	fact(w.number, i.GetNumber())
	fact(w.date, w.on(i.GetIssuedOn().AsTime()))
	if i.GetDueOn() != nil {
		fact(w.due, w.on(i.GetDueOn().AsTime()))
	}
	fact(w.theirNumber, buyer.GetTaxNumber())
	fact(w.reference, i.GetReference())
}

// each is what one costs without tax: to the cent, or with up to four digits after the
// point if that is no whole cent.
func (w *words) each(l *billingv1.InvoiceLine) string {
	c, _ := money.CurrencyOf(l.GetNet().GetCurrency())
	if l.GetNet().GetUnits()%int64(l.GetQuantity()) == 0 {
		return w.figure(plain(&salesv1.Money{Units: l.GetNet().GetUnits() / int64(l.GetQuantity()), Currency: l.GetNet().GetCurrency()}))
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(c.Decimals)), nil)
	one := new(big.Rat).SetFrac(big.NewInt(l.GetNet().GetUnits()), scale.Mul(scale, big.NewInt(int64(l.GetQuantity()))))
	return w.figure(one.FloatString(max(4, c.Decimals)))
}

// lines writes the table of what is billed.
func (p Paper) lines(s *sheet) {
	w, whole := s.w, !isOpening(p.Details.GetInvoice())
	head := func() {
		s.Text(left, s.y, pdf.Regular, small, gray, w.what)
		if whole {
			s.TextRight(atQuantity, s.y, pdf.Regular, small, gray, w.quantity)
			s.TextRight(atEach, s.y, pdf.Regular, small, gray, w.one)
			s.TextRight(atTax, s.y, pdf.Regular, small, gray, w.tax)
		}
		s.TextRight(right, s.y, pdf.Regular, small, gray, w.amount)
		s.y += 0.5 * line
		s.Line(left, s.y, right, s.y, 0.6, rule)
		s.y += 1.2 * line
	}
	s.room(4 * line)
	head()
	s.again = head
	for _, l := range p.Details.GetLines() {
		text := pdf.Wrap(pdf.Regular, size, atQuantity-left-18*pdf.MM, l.GetDescription())
		// A line of the table stays on one page, unless it is longer than half of one.
		s.room(min(float64(len(text)+1)*line, pdf.Height/2))
		if whole {
			s.TextRight(atQuantity, s.y, pdf.Regular, size, black, w.figure(fmt.Sprint(l.GetQuantity())))
			s.TextRight(atEach, s.y, pdf.Regular, size, black, w.each(l))
			s.TextRight(atTax, s.y, pdf.Regular, size, black, w.rateOf(p.Details.GetTaxes()[l.GetTax()-1]))
		}
		s.TextRight(right, s.y, pdf.Regular, size, black, w.figure(plain(l.GetNet())))
		for _, t := range text {
			s.room(line)
			s.Text(left, s.y, pdf.Regular, size, black, t)
			s.y += line
		}
		if l.GetFrom() != nil {
			s.Text(left, s.y, pdf.Regular, small+0.5, gray, fmt.Sprintf(w.period, w.on(l.GetFrom().AsTime()), w.on(l.GetTo().AsTime())))
			s.y += line
		}
		s.y -= 0.35 * line
		s.Line(left, s.y, right, s.y, 0.3, rule)
		s.y += 1.2 * line
	}
	s.again = nil
}

// sums writes what comes out of it.
func (p Paper) sums(s *sheet) {
	d, i, w := p.Details, p.Details.GetInvoice(), s.w
	rows := 5
	for _, t := range d.GetTaxes() {
		rows += max(1, len(t.GetPlaces()))
	}
	s.room(float64(rows) * 1.2 * line)
	s.y += 0.3 * line
	sum := func(f pdf.Font, name string, m *salesv1.Money) {
		color := gray
		if f == pdf.Bold {
			color = black
		}
		s.Text(104*pdf.MM, s.y, f, size, color, name)
		s.TextRight(right, s.y, f, size, black, w.money(m))
		s.y += 1.2 * line
	}
	if isOpening(i) {
		sum(pdf.Bold, w.toPay, i.GetOwed())
		s.y += line
		return
	}
	sum(pdf.Regular, w.net, i.GetNet())
	home := d.GetParties().GetSeller().GetAddress().GetCountry()
	for _, t := range d.GetTaxes() {
		for _, x := range t.GetPlaces() {
			sum(pdf.Regular, fmt.Sprintf(w.onNet, x.GetPlace()+" "+w.exact(x.GetRate()), w.money(x.GetOn())), x.GetAmount())
		}
		if t.GetAmount().GetUnits() == 0 && t.GetTax().GetRate() == 0 || len(t.GetPlaces()) > 0 {
			continue
		}
		name := w.taxName(t.GetTax())
		if c := t.GetTax().GetCountry(); c != "" && c != home {
			name += " (" + w.country(c) + ")"
		}
		sum(pdf.Regular, fmt.Sprintf(w.onNet, name, w.money(t.GetNet())), t.GetAmount())
	}
	s.Line(104*pdf.MM, s.y-0.8*line, right, s.y-0.8*line, 0.6, rule)
	s.y += 0.25 * line
	if i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
		sum(pdf.Bold, w.back, i.GetGross())
	} else {
		sum(pdf.Bold, w.total, i.GetGross())
	}
	if paid := p.paid(); paid.GetUnits() > 0 {
		sum(pdf.Regular, w.paid, paid)
		sum(pdf.Bold, w.toPay, i.GetOwed())
	}
	s.y += line
}

// notes writes what the law and the host want to say, and how to pay.
func (p Paper) notes(s *sheet) {
	d, i, w := p.Details, p.Details.GetInvoice(), s.w
	said := map[string]bool{"": true}
	say := func(text string) {
		if !said[text] {
			said[text] = true
			s.paragraph(pdf.Regular, black, text)
		}
	}
	say(d.GetNote())
	for _, t := range d.GetTaxes() {
		switch t.GetTax().GetKind() {
		case salesv1.SaleKind_SALE_KIND_REVERSE:
			say(w.reverse)
		case salesv1.SaleKind_SALE_KIND_OUTSIDE:
			say(w.outside)
		case salesv1.SaleKind_SALE_KIND_EXEMPT:
			say(d.GetParties().GetExemptNote())
		default:
		}
	}
	if d.GetHomeTax() != nil {
		say(fmt.Sprintf(w.homeTax, w.money(d.GetHomeTax()), w.figure(d.GetHomeRate()), w.on(d.GetHomeRateOn().AsTime())))
	}
	credit := i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE
	if _, _, whole := period(d); !whole && !credit && !isOpening(i) {
		say(w.sameDay)
	}
	if !credit {
		p.pay(s)
	}
	say(p.Footer)
}

// pay writes how to pay.
func (p Paper) pay(s *sheet) {
	i, w := p.Details.GetInvoice(), s.w
	if i.GetOwed().GetUnits() == 0 {
		s.paragraph(pdf.Regular, black, w.covered)
		return
	}
	if i.GetMovingSince() != nil {
		s.paragraph(pdf.Regular, black, w.moving)
		return
	}
	rows := w.transfer(p.Details)
	if len(rows) == 0 {
		return // the host said nothing of a bank account
	}
	code := PayCode(p.Details)
	const codeWidth = 28 * pdf.MM
	s.room(max(float64(len(rows)+2)*1.1*line, codeWidth+2.5*line))
	s.paragraph(pdf.Regular, black, fmt.Sprintf(w.pay, w.money(i.GetOwed()), w.on(i.GetDueOn().AsTime())))
	top := s.y - 0.8*line
	for _, r := range rows {
		s.Text(left, s.y, pdf.Regular, size, gray, r[0])
		s.Text(left+34*pdf.MM, s.y, pdf.Regular, size, black, r[1])
		s.y += 1.1 * line
	}
	if code != nil {
		drawCode(s.Page, code, right-codeWidth, top, codeWidth)
		s.TextRight(right, top+codeWidth+0.9*line, pdf.Regular, small, gray, w.scan)
		s.y = max(s.y, top+codeWidth+2*line)
	}
	s.y += line / 2
}

// transfer is what one enters to pay by bank transfer: names and values.
func (w *words) transfer(d *billingv1.InvoiceDetails) [][2]string {
	bank := d.GetParties().GetSeller().GetBank()
	if bank.GetNumber() == "" {
		return nil
	}
	out := [][2]string{{w.holder, cmp.Or(bank.GetHolder(), d.GetParties().GetSeller().GetName())}}
	if isIBAN(bank.GetNumber()) {
		out = append(out, [2]string{w.iban, inFours(bank.GetNumber())})
	} else {
		out = append(out, [2]string{w.account, bank.GetNumber()})
	}
	switch {
	case bank.GetBankCode() == "":
	case isBIC(bank.GetBankCode()):
		out = append(out, [2]string{w.bic, bank.GetBankCode()})
	default:
		out = append(out, [2]string{w.bankCode, bank.GetBankCode()})
	}
	if bank.GetBankName() != "" {
		out = append(out, [2]string{w.bank, bank.GetBankName()})
	}
	return append(out, [2]string{w.reference, d.GetInvoice().GetReference()})
}

// inFours writes an IBAN as people read it.
func inFours(s string) string {
	s = strings.ReplaceAll(s, " ", "")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// feet writes who sells at the bottom of each page, with all that the law wants to know.
func (p Paper) feet(s *sheet) {
	w, seller := s.w, p.Details.GetParties().GetSeller()
	name := seller.GetName()
	if t := seller.GetTradeName(); t != "" && t != name {
		name = t + " · " + name
	}
	number := named(w.taxNumber, seller.GetTaxNumber())
	if vatNumber(seller) != "" {
		number = named(w.vatNumber, seller.GetTaxNumber())
	}
	facts := []string{name, strings.Join(w.address(seller.GetAddress(), ""), ", ")}
	var rest []string
	for _, x := range []string{seller.GetRegistration(), number, seller.GetEmail(), seller.GetPhone()} {
		if x != "" {
			rest = append(rest, x)
		}
	}
	facts = append(facts, strings.Join(rest, " · "))
	pages := s.doc.Pages()
	for n, page := range pages {
		y := pdf.Height - 26*pdf.MM
		page.Line(left, y, right, y, 0.3, rule)
		y += 1.2 * line
		page.TextRight(right, y, pdf.Regular, small, gray, fmt.Sprintf(w.page, n+1, len(pages)))
		for _, f := range facts {
			for _, l := range pdf.Wrap(pdf.Regular, small, right-left-25*pdf.MM, f) {
				if l != "" {
					page.Text(left, y, pdf.Regular, small, gray, l)
					y += 0.8 * line
				}
			}
		}
	}
}

func named(name, value string) string {
	if value == "" {
		return ""
	}
	return name + " " + value
}

// FileName is what the file of a paper is called, without what comes after the point.
func FileName(number string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r == '-', r == '.', r == '_':
			return r
		}
		return '-'
	}, number)
}

// Email returns the subject and the text of the email that brings a paper. All is where the
// customer finds the others.
func (p Paper) Email(all string) (subject, text string) {
	d, i := p.Details, p.Details.GetInvoice()
	w := wordsIn(i.GetLanguage())
	seller := d.GetParties().GetSeller()
	name := cmp.Or(seller.GetTradeName(), seller.GetName())
	kind := w.invoice
	var b strings.Builder
	b.WriteString(w.mailGreeting + "\n\n")
	if i.GetKind() == billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE {
		kind = w.creditNote
		fmt.Fprintf(&b, w.mailCredit+"\n\n"+w.mailCreditRest+"\n", i.GetNumber(), w.on(i.GetIssuedOn().AsTime()), w.money(i.GetGross()), i.GetCorrectsNumber())
	} else {
		if isOpening(i) {
			kind = w.opening
			fmt.Fprintf(&b, w.mailOpening+"\n\n", i.GetNumber(), w.on(i.GetIssuedOn().AsTime()), w.money(i.GetOwed()))
		} else {
			fmt.Fprintf(&b, w.mailInvoice+"\n\n", i.GetNumber(), w.on(i.GetIssuedOn().AsTime()), w.money(i.GetGross()))
		}
		rows := w.transfer(d)
		switch {
		case i.GetOwed().GetUnits() == 0:
			b.WriteString(w.covered + "\n")
		case i.GetMovingSince() != nil:
			b.WriteString(w.moving + "\n")
		case d.GetTakenOn() != nil:
			b.WriteString(willTake(i.GetLanguage(), i.GetOwed(), d.GetWay(), d.GetTakenOn().AsTime(), all) + "\n")
		case len(rows) > 0:
			fmt.Fprintf(&b, w.pay+"\n\n", w.money(i.GetOwed()), w.on(i.GetDueOn().AsTime()))
			for _, r := range rows {
				fmt.Fprintf(&b, "  %s: %s\n", r[0], r[1])
			}
			if d.GetPayUrl() != "" {
				fmt.Fprintf(&b, "\n"+w.mailPay+"\n", d.GetPayUrl())
			}
		case d.GetPayUrl() != "":
			fmt.Fprintf(&b, w.mailPayOnly+"\n", d.GetPayUrl())
		}
	}
	if all != "" {
		fmt.Fprintf(&b, "\n"+w.mailAll+"\n", all)
	}
	b.WriteString("\n" + name + "\n")
	return strings.ReplaceAll(fmt.Sprintf(w.mailSubject, kind, i.GetNumber(), name), "\u00A0", " "), strings.ReplaceAll(b.String(), "\u00A0", " ")
}

// PayIt is what the button says that leads to where the paper is paid.
func (p Paper) PayIt() string {
	w := wordsIn(p.Details.GetInvoice().GetLanguage())
	return fmt.Sprintf(w.payIt, w.money(p.Details.GetInvoice().GetOwed()))
}
