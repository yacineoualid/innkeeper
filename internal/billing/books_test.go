// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
)

func ymd(y, m, d int) time.Time { return time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC) }

func TestChargeable(t *testing.T) {
	// A year of hosting for 120 and its tax of 24, and 10 with 2 for what was done at once.
	bill := func(paid ...payment) billed {
		return billed{
			parts: []part{{position: 1, tax: 1, net: 12000, on: ymd(2027, 12, 31)}, {position: 2, tax: 1, net: 1000, on: ymd(2027, 1, 4)}},
			taxes: map[int32]int64{1: 2600}, paid: paid,
		}
	}
	quarters := func(b billed) (out []share) {
		for q := range 4 {
			first, last := quarter(ymd(2027, 1+3*q, 1))
			out = append(out, b.between(first, last)[1])
		}
		return out
	}
	for name, tc := range map[string]struct {
		b    billed
		want []share
	}{
		"nobody paid":  {bill(), []share{{1000, 200}, {}, {}, {12000, 2400}}},
		"paid at once": {bill(payment{ymd(2027, 1, 10), 15600}), []share{{13000, 2600}, {}, {}, {}}},
		// Half of it: the half of each line, and the line that is done in any case.
		"half in May":              {bill(payment{ymd(2027, 5, 1), 7800}), []share{{1000, 200}, {6000, 1200}, {}, {6000, 1200}}},
		"paid, and taken back":     {bill(payment{ymd(2027, 1, 10), 15600}, payment{ymd(2027, 4, 1), -15600}), []share{{13000, 2600}, {-12000, -2400}, {}, {12000, 2400}}},
		"paid after it was over":   {bill(payment{ymd(2028, 1, 10), 15600}), []share{{1000, 200}, {}, {}, {12000, 2400}}},
		"more than all of it paid": {bill(payment{ymd(2027, 1, 10), 99999}), []share{{13000, 2600}, {}, {}, {}}},
	} {
		if got := quarters(tc.b); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	// All of the year is taken back in August: once it was paid, that corrects the first
	// quarter. If it was not, nothing was ever charged.
	back := []taken{{on: ymd(2027, 8, 1), line: 1, amount: 12000}, {on: ymd(2027, 8, 1), tax: 1, amount: 2400}}
	b := bill(payment{ymd(2027, 1, 10), 15600})
	b.back = back
	if got := quarters(b); !slices.Equal(got, []share{{13000, 2600}, {}, {-12000, -2400}, {}}) {
		t.Errorf("paid, and then credited: %v", got)
	}
	if on := b.chargedOn(1, ymd(2027, 7, 1)); on != ymd(2027, 1, 10) {
		t.Errorf("it was charged on %s", on)
	}
	b = bill()
	b.back = back
	if got := quarters(b); !slices.Equal(got, []share{{1000, 200}, {}, {}, {}}) {
		t.Errorf("never paid, and credited: %v", got)
	}
}

// TestChargeableLosesNothing: whatever happens to a bill, all of its months together are what
// is left of it at the end.
func TestChargeableLosesNothing(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7)) //nolint:gosec // a test
	for n := range 3000 {
		b := billed{taxes: map[int32]int64{}}
		left := map[int32]share{}
		var gross int64
		for i := range int32(1 + r.IntN(4)) {
			p := part{position: i + 1, tax: 1 + r.Int32N(2), net: r.Int64N(100_00), on: ymd(2027, 1+r.IntN(12), 1+r.IntN(28))}
			b.parts = append(b.parts, p)
			s := left[p.tax]
			left[p.tax] = share{s.net + p.net, s.tax}
		}
		for k, s := range left {
			b.taxes[k] = s.net / 5
			left[k] = share{s.net, s.net / 5}
			gross += s.net + s.net/5
		}
		for range r.IntN(4) {
			b.paid = append(b.paid, payment{ymd(2027, 1+r.IntN(12), 1+r.IntN(28)), r.Int64N(gross+1) - gross/3})
		}
		if r.IntN(2) == 0 { // a half of the first line comes back
			p, on := b.parts[0], ymd(2027, 1+r.IntN(12), 1+r.IntN(28))
			s := left[p.tax]
			net, tax := p.net/2, min(s.tax, p.net/10)
			b.back = append(b.back, taken{on: on, line: 1, amount: net}, taken{on: on, tax: p.tax, amount: tax})
			left[p.tax] = share{s.net - net, s.tax - tax}
		}
		sum := map[int32]share{}
		for m := range 12 {
			first := ymd(2027, 1+m, 1)
			for k, s := range b.between(first, first.AddDate(0, 1, -1)) {
				sum[k] = share{sum[k].net + s.net, sum[k].tax + s.tax}
			}
		}
		for k, want := range left {
			if sum[k] != want && want.net > 0 {
				t.Fatalf("bill %d: of tax %d, the months have %v, and it has %v: %+v", n, k, sum[k], want, b)
			}
		}
	}
}

// abroad makes a consumer in France, or a firm there whose number is good.
func (h *harness) abroad(name, number string) uuid.UUID {
	h.t.Helper()
	id := h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
	_, err := h.sales.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: id.String(), Buyer: &salesv1.Buyer{
		Name: name, Firm: number != "", TaxNumber: number, Address: &salesv1.PostalAddress{Lines: []string{"1 rue du Pain"}, Postcode: "75001", City: "Paris", Country: "FR"},
	}})
	h.ok("save a buyer in France", err)
	if number != "" {
		h.exec(`UPDATE buyers SET number_state = 'good' WHERE customer_id = $1`, id)
	}
	return id
}

func TestLimitOfTheEU(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	anne, firm := h.abroad("Anne", ""), h.abroad("Boulangerie", "FR40303265045")
	read := func() *billingv1.ReadDistanceSalesResponse {
		res, err := h.s.ReadDistanceSales(h.ctx, &billingv1.ReadDistanceSalesRequest{})
		h.ok("read the sales", err)
		return res
	}
	taxOf := func(d *billingv1.InvoiceDetails) string {
		x := d.GetTaxes()[0].GetTax()
		return x.GetCountry() + " " + x.GetKind().String()
	}
	// Those at home, to firms and by hand do not count.
	h.bill(h.anna, line("Hosting", 5_000_00))
	h.bill(firm, line("Hosting", 5_000_00))
	byHand := line("Work", 5_000_00)
	byHand.ByHand = true
	h.bill(anne, byHand)
	if got := read(); !got.GetApplies() || got.GetThisYear().GetUnits() != 0 || got.GetOneStop() {
		t.Errorf("at the beginning: %v", got)
	}
	d := h.bill(anne, line("Hosting", 9_401_00)) // 7,900 without tax
	if got := read(); got.GetThisYear().GetUnits() != 7_900_00 || taxOf(d) != "DE SALE_KIND_HOME" || len(h.told) != 0 {
		t.Errorf("below the limit: %v, %s, %v", got, taxOf(d), h.told)
	}
	h.bill(anne, line("Hosting", 119_00))
	h.bill(anne, line("Hosting", 119_00))
	if len(h.told) != 1 || !strings.Contains(h.told[0], "is near") {
		t.Errorf("near the limit, the staff hear %v", h.told)
	}
	// Taking one back makes room.
	c, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: anne.String(), InvoiceId: d.GetInvoice().GetId(), Lines: []*billingv1.CreditLine{{Line: 1, Amount: eur(1190_00)}}, Reason: "x"})
	h.ok("take a part back", err)
	if got := read(); got.GetThisYear().GetUnits() != 7_100_00 || c == nil {
		t.Errorf("with a credit note: %v", got)
	}
	// The sale that goes over it has the tax of France, at the same price.
	d = h.bill(anne, line("Hosting", 3_600_00))
	if taxOf(d) != "FR SALE_KIND_ABROAD" || d.GetInvoice().GetGross().GetUnits() != 3_600_00 || d.GetInvoice().GetTax().GetUnits() != 600_00 {
		t.Errorf("over the limit: %s, %v", taxOf(d), d.GetInvoice())
	}
	if got := read(); !got.GetOneStop() || got.GetThisYear().GetUnits() != 10_100_00 || len(h.told) != 2 || !strings.Contains(h.told[1], "of their own country now") {
		t.Errorf("then: %v, %v", got, h.told)
	}
	if d := h.bill(anne, line("Hosting", 1_20)); taxOf(d) != "FR SALE_KIND_ABROAD" || len(h.told) != 2 {
		t.Errorf("and it stays so: %s", taxOf(d))
	}
	if n := h.number(`SELECT count(*) FROM audit_events WHERE action = 'billing.limit_passed'`); n != 1 {
		t.Errorf("the audit log has it %d times", n)
	}
	// In the next year, last year's sales count. A host who turns it off is corrected.
	h.exec(`UPDATE seller_taxes SET one_stop = false`)
	h.now = h.now.AddDate(1, 0, 0)
	if d := h.bill(anne, line("Hosting", 1_20)); taxOf(d) != "FR SALE_KIND_ABROAD" {
		t.Errorf("in the next year: %s", taxOf(d))
	}
}

func (h *harness) figures(first, last time.Time) *billingv1.ReadFiguresResponse {
	h.t.Helper()
	res, err := h.s.ReadFigures(h.ctx, &billingv1.ReadFiguresRequest{First: timestamppb.New(first), Last: timestamppb.New(last)})
	h.ok("read the figures", err)
	return res
}

func TestFigures(t *testing.T) {
	h := newHarness(t)
	h.exec(`INSERT INTO seller_taxes (seller_id, status, one_stop, elsewhere, note, updated_at) SELECT id, 'registered', true, '{}', '', now() FROM sellers`)
	h.bank = rates("2027-01-04", "USD", "1.25")
	anne, firm := h.abroad("Anne", ""), h.abroad("Boulangerie", "FR40303265045")
	year := func(price int64) *billingv1.InvoiceLine {
		l := line("A year", price)
		l.From, l.To = timestamppb.New(ymd(2027, 1, 4)), timestamppb.New(ymd(2027, 12, 31))
		return l
	}
	first := h.bill(anne, year(120_00)).GetInvoice()
	h.pay(anne, 60_00, first.GetId())
	dollars := line("In dollars", 0)
	dollars.Price = &salesv1.Money{Units: 12_00, Currency: "USD"}
	h.bill(anne, dollars)
	h.bill(firm, line("Hosting", 119_00))
	h.bill(h.anna, line("Hosting", 119_00))

	q1, q1end := quarter(h.now)
	got := h.figures(q1, q1end)
	// A half of the year's hosting is paid: 50 and 10. Ten dollars are eight euros.
	if len(got.GetForeign()) != 1 || got.GetForeign()[0].GetNet().GetUnits() != 58_00 || got.GetForeign()[0].GetTax().GetUnits() != 11_60 || got.GetForeign()[0].GetCountry() != "FR" || got.GetForeign()[0].GetRate() != 2000 || !got.GetPreliminary() {
		t.Errorf("for the One-Stop-Shop: %v", got)
	}
	if len(got.GetFirms()) != 1 || got.GetFirms()[0].GetTaxNumber() != "FR40303265045" || got.GetFirms()[0].GetNet().GetUnits() != 100_00 {
		t.Errorf("firms: %v", got.GetFirms())
	}
	var home *billingv1.TaxedSales
	for _, x := range got.GetSales() {
		if x.GetTax().GetKind() == salesv1.SaleKind_SALE_KIND_HOME {
			home = x
		}
	}
	if home.GetNet().GetUnits() != 100_00 || home.GetAmount().GetUnits() != 19_00 || home.GetPapers() != 1 || len(got.GetSales()) != 4 {
		t.Errorf("all sales: %v", got.GetSales())
	}

	// Once the bank has the rate of the quarter's last day, or of the next one, that holds.
	h.now = ymd(2027, 4, 7).Add(10 * time.Hour)
	h.bank = rates("2027-04-01", "USD", "2")
	got = h.figures(q1, q1end)
	if got.GetForeign()[0].GetNet().GetUnits() != 55_00 || got.GetPreliminary() {
		t.Errorf("after the quarter: %v", got)
	}
	// In May, all of the year is taken back: what was charged of it corrects the first quarter.
	h.now = ymd(2027, 5, 3).Add(10 * time.Hour)
	_, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: anne.String(), InvoiceId: first.GetId(), Reason: "It ends"})
	h.ok("take the year back", err)
	q2, q2end := quarter(h.now)
	got = h.figures(q2, q2end)
	if c := got.GetCorrections(); len(got.GetForeign()) != 0 || len(c) != 1 || c[0].GetNet().GetUnits() != -50_00 || c[0].GetTax().GetUnits() != -10_00 || !c[0].GetCorrects().AsTime().Equal(q1) {
		t.Errorf("what is corrected: %v", got)
	}
	if got := h.figures(quarter(ymd(2027, 12, 1))); len(got.GetForeign())+len(got.GetCorrections())+len(got.GetSales()) != 0 {
		t.Errorf("at the end of the year, nothing is left: %v", got)
	}
	for _, bad := range [][2]time.Time{{q1end, q1}, {q1, q1.AddDate(2, 0, 0)}} {
		_, err := h.s.ReadFigures(h.ctx, &billingv1.ReadFiguresRequest{First: timestamppb.New(bad[0]), Last: timestamppb.New(bad[1])})
		h.code("a time that is none", err, connect.CodeInvalidArgument, "up to a year")
	}
}

func TestExportBooks(t *testing.T) {
	h := newHarness(t)
	h.exec(`UPDATE buyers SET name = '=HYPERLINK("http://evil.example")' WHERE customer_id = $1`, h.anna)
	d := h.bill(h.anna, line("Hosting", 1190_00)).GetInvoice()
	h.pay(h.anna, 1190_00, d.GetId())
	h.now = h.now.Add(time.Minute)
	_, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: d.GetId(), Reason: "x"})
	h.ok("take it back", err)
	export := func(papers bool) map[string][]byte {
		var file bytes.Buffer
		err := h.s.exportBooks(h.ctx, &billingv1.ExportBooksRequest{First: timestamppb.New(ymd(2027, 1, 1)), Last: timestamppb.New(ymd(2027, 1, 31)), Papers: papers}, func(r *billingv1.ExportBooksResponse) error {
			file.Write(r.GetPart())
			return nil
		})
		h.ok("export the books", err)
		z, err := zip.NewReader(bytes.NewReader(file.Bytes()), int64(file.Len()))
		h.ok("open them", err)
		out := map[string][]byte{}
		for _, f := range z.File {
			r, err := f.Open()
			h.ok("open "+f.Name, err)
			out[f.Name], err = io.ReadAll(r)
			h.ok("read "+f.Name, err)
		}
		return out
	}
	all := export(true)
	if len(all) != 4 || !bytes.Equal(all["papers/INV-2027-0001.pdf"], h.paper(h.anna, d.GetId(), billingv1.PaperFormat_PAPER_FORMAT_PDF).GetContent()) || all["papers/CN-2027-0001.pdf"] == nil {
		t.Errorf("%d files are in it", len(all))
	}
	rows := func(file []byte, comma rune) [][]string {
		r := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(file), "\uFEFF")))
		r.Comma = comma
		out, err := r.ReadAll()
		h.ok("read a table", err)
		return out
	}
	bills := rows(all["bills.csv"], ',')
	column := func(name string) int { return slices.Index(bills[0], name) }
	if len(bills) != 3 || bills[1][column("net")] != "1000.00" || bills[2][column("net")] != "-1000.00" || bills[2][column("corrects")] != "INV-2027-0001" || bills[1][column("tax_rate")] != "19" {
		t.Errorf("the bills are %v", bills)
	}
	if got := bills[1][column("customer")]; got != `'=HYPERLINK("http://evil.example")` {
		t.Errorf("a name that is a formula is %s", got)
	}
	// The ledger's sides are the same on both, and each movement has a number.
	ledger := rows(all["ledger.csv"], ',')
	debit, credit := 0, 0
	for _, r := range ledger[1:] {
		if r[7] != "" {
			debit++
		} else if r[8] != "" {
			credit++
		}
	}
	if len(ledger) < 9 || debit == 0 || credit == 0 || ledger[1][0] != "1" {
		t.Errorf("the ledger is %v", ledger)
	}
	h.exec(`INSERT INTO billing_settings (seller_id, due_days, footer, language, updated_at) SELECT id, 14, '', 'de', now() FROM sellers`)
	if german := rows(export(false)["bills.csv"], ';'); german[1][column("net")] != "1000,00" {
		t.Errorf("in Germany, the bills are %v", german)
	}
}
