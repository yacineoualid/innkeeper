// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/mailer"
)

func (h *harness) paper(customer uuid.UUID, id string, format billingv1.PaperFormat) *billingv1.Paper {
	h.t.Helper()
	res, err := h.s.ReadPaper(h.ctx, &billingv1.ReadPaperRequest{CustomerId: customer.String(), InvoiceId: id, Format: format})
	h.ok("read the paper", err)
	return res.GetPaper()
}

func (h *harness) text(sql string, args ...any) string {
	h.t.Helper()
	var s string
	h.ok(sql, h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&s))
	return s
}

func (h *harness) buyer(customer uuid.UUID, b *salesv1.Buyer) {
	h.t.Helper()
	if b.Address == nil {
		b.Address = &salesv1.PostalAddress{Lines: []string{"Backstraße 2"}, Postcode: "80331", City: "München", Country: "DE"}
	}
	b.Name = "Anna Example"
	_, err := h.sales.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: customer.String(), Buyer: b})
	h.ok("save the buyer", err)
}

func TestPaper(t *testing.T) {
	h := newHarness(t)
	draft := h.draft(h.anna, line("Hosting", 500)).GetInvoice().GetId()
	ask := &billingv1.ReadPaperRequest{CustomerId: h.anna.String(), InvoiceId: draft}
	_, err := h.s.ReadPaper(h.ctx, ask)
	h.code("the paper of a draft", err, connect.CodeFailedPrecondition, "made when it is issued")
	// Customers do not hear that there is a draft.
	guest := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Name: "Anna"})
	_, err = h.s.ReadPaper(guest, ask)
	h.code("a draft for the customer", err, connect.CodeNotFound, "no such bill")

	id := h.bill(h.anna, line("Hosting", 500)).GetInvoice().GetId()
	file := h.paper(h.anna, id, billingv1.PaperFormat_PAPER_FORMAT_PDF)
	if file.GetName() != "INV-2027-0001.pdf" || file.GetType() != "application/pdf" || !bytes.HasPrefix(file.GetContent(), []byte("%PDF")) {
		t.Errorf("it is %s, %s", file.GetName(), file.GetType())
	}
	hash := sha256.Sum256(file.GetContent())
	if got := h.text(`SELECT details->>'sha256' FROM audit_events WHERE action = 'billing.invoice_issued'`); got != hex.EncodeToString(hash[:]) {
		t.Errorf("the audit log has %q", got)
	}
	data := h.paper(h.anna, id, billingv1.PaperFormat_PAPER_FORMAT_XML)
	if data.GetName() != "INV-2027-0001.xml" || !strings.Contains(string(data.GetContent()), "<ram:GrandTotalAmount>5.00</ram:GrandTotalAmount>") {
		t.Errorf("the data is %s, %s", data.GetName(), data.GetContent())
	}

	// It stays as it is, whatever changes, and whoever writes to the database.
	h.exec(`UPDATE sellers SET legal_name = 'Somebody else'`)
	h.pay(h.anna, 500, "")
	if again := h.paper(h.anna, id, billingv1.PaperFormat_PAPER_FORMAT_PDF); !bytes.Equal(again.GetContent(), file.GetContent()) {
		t.Error("the paper is another one now")
	}
	for _, sql := range []string{`UPDATE invoice_papers SET pdf = ''`, `DELETE FROM invoice_papers`, `TRUNCATE invoice_papers`} {
		if _, err := h.st.Pool().Exec(t.Context(), sql); err == nil || !strings.Contains(err.Error(), "made once") {
			t.Errorf("%s: %v", sql, err)
		}
	}

	bert := h.customer("Berts Bikes")
	_, err = h.s.ReadPaper(h.ctx, &billingv1.ReadPaperRequest{CustomerId: bert.String(), InvoiceId: id})
	h.code("a paper of somebody else", err, connect.CodeNotFound, "no such bill")
	h.exec(`DELETE FROM organizations WHERE id = $1`, h.anna)
	res, err := h.s.ReadAnyPaper(h.ctx, &billingv1.ReadAnyPaperRequest{InvoiceId: id})
	h.ok("read the paper of a customer who is gone", err)
	if !bytes.Equal(res.GetPaper().GetContent(), file.GetContent()) {
		t.Error("once the customer is gone, it is another one")
	}
}

func TestLanguages(t *testing.T) {
	h := newHarness(t)
	language := func() string { return h.bill(h.anna, line("Hosting", 500)).GetInvoice().GetLanguage() }
	if got := language(); got != "en" {
		t.Errorf("without a choice, it is %q", got)
	}
	set := &billingv1.BillingSettings{Invoices: &billingv1.NumberSeries{Prefix: "R-", Digits: 4, Next: 1}, CreditNotes: &billingv1.NumberSeries{Prefix: "K-", Digits: 4, Next: 1}, DueDays: 14, Language: "de"}
	_, err := h.s.SaveBillingSettings(h.ctx, &billingv1.SaveBillingSettingsRequest{Settings: set})
	h.ok("save the settings", err)
	if got := language(); got != "de" {
		t.Errorf("in a German house, it is %q", got)
	}
	h.buyer(h.anna, &salesv1.Buyer{Language: "en"})
	if got := language(); got != "en" {
		t.Errorf("for a customer who wants English, it is %q", got)
	}
	set.Language = "xx"
	_, err = h.s.SaveBillingSettings(h.ctx, &billingv1.SaveBillingSettingsRequest{Settings: set})
	h.code("a language that nobody wrote", err, connect.CodeInvalidArgument, "de, en")
	set.Language = "de"
	for _, zone := range []string{"Berlin", "Local", "../etc/passwd"} {
		set.TimeZone = zone
		_, err = h.s.SaveBillingSettings(h.ctx, &billingv1.SaveBillingSettingsRequest{Settings: set})
		h.code("the time zone "+zone, err, connect.CodeInvalidArgument, "Europe/Berlin")
	}
}

// TestDays: the day of a bill is that of the seller, and not that of Greenwich.
func TestDays(t *testing.T) {
	h := newHarness(t)
	h.now = time.Date(2026, 12, 31, 22, 59, 0, 0, time.UTC) // a minute to midnight in Berlin
	if i := h.bill(h.anna, line("Hosting", 500)).GetInvoice(); i.GetNumber() != "INV-2026-0001" || i.GetIssuedOn().AsTime() != time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) {
		t.Errorf("it is %v", i)
	}
	h.now = h.now.Add(2 * time.Minute)
	i := h.bill(h.anna, line("Hosting", 500)).GetInvoice()
	if i.GetNumber() != "INV-2027-0001" || i.GetIssuedOn().AsTime() != time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) || i.GetDueOn().AsTime() != time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC) {
		t.Errorf("a minute into the new year, it is %v", i)
	}
	// It is late once the last day is over in Berlin.
	for at, want := range map[time.Time]billingv1.InvoiceState{
		time.Date(2027, 1, 15, 22, 59, 0, 0, time.UTC): billingv1.InvoiceState_INVOICE_STATE_OPEN,
		time.Date(2027, 1, 15, 23, 0, 0, 0, time.UTC):  billingv1.InvoiceState_INVOICE_STATE_OVERDUE,
	} {
		h.now = at
		if got := h.read(h.anna, i.GetId()).GetInvoice().GetState(); got != want {
			t.Errorf("at %s, it is %v", at, got)
		}
	}
	for country, want := range map[string]string{"DE": "Europe/Berlin", "US": "America/New_York", "AU": "Australia/Sydney", "": "UTC", "XX": "UTC"} {
		if got := zoneOf("", country).String(); got != want {
			t.Errorf("the zone of %q is %s", country, got)
		}
	}
	for country, name := range zones {
		if got := zoneOf("", country).String(); got != name {
			t.Errorf("%s is in %s, which is not known", country, name)
		}
	}
}

func rates(day string, all ...string) string {
	out := `<Envelope><Cube><Cube time="` + day + `">`
	for i := 0; i < len(all); i += 2 {
		out += `<Cube currency="` + all[i] + `" rate="` + all[i+1] + `"/>`
	}
	return out + `</Cube></Cube></Envelope>`
}

// TestTaxAtHome: a bill in dollars says its tax in euros, too.
func TestTaxAtHome(t *testing.T) {
	h := newHarness(t)
	dollars := func(n int64) *billingv1.InvoiceLine {
		return &billingv1.InvoiceLine{Description: "Hosting", Quantity: 1, Price: &salesv1.Money{Units: n, Currency: "USD"}, TaxIncluded: true}
	}
	d := h.draft(h.anna, dollars(11900))
	issue := func() (*billingv1.InvoiceDetails, error) {
		res, err := h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: d.GetInvoice().GetId()})
		return res.GetDetails(), err
	}
	_, err := issue()
	h.code("as long as the bank is silent", err, connect.CodeFailedPrecondition, "no rate of the European Central Bank for USD")
	h.bank = rates("2026-12-31", "USD", "1.25", "CZK", "25")
	got, err := issue()
	h.ok("issue it in dollars", err)
	// 19 dollars at 1.25 for a euro.
	if got.GetHomeTax().GetUnits() != 1520 || got.GetHomeTax().GetCurrency() != "EUR" || got.GetHomeRate() != "0.800000" || got.GetHomeRateOn().AsTime().Day() != 31 {
		t.Errorf("the tax at home is %v at %s of %v", got.GetHomeTax(), got.GetHomeRate(), got.GetHomeRateOn().AsTime())
	}
	if !strings.Contains(string(h.paper(h.anna, got.GetInvoice().GetId(), billingv1.PaperFormat_PAPER_FORMAT_XML).GetContent()), `<ram:TaxTotalAmount currencyID="EUR">15.20</ram:TaxTotalAmount>`) {
		t.Error("its data does not say so")
	}

	// A part that comes back has the rate of the bill, also once the bank has another one.
	h.now = h.now.Add(48 * time.Hour)
	h.bank = rates("2027-01-06", "USD", "2")
	res, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: got.GetInvoice().GetId(), Lines: []*billingv1.CreditLine{{Line: 1, Amount: &salesv1.Money{Units: 5950, Currency: "USD"}}}, Reason: "Half"})
	h.ok("take a half back", err)
	if c := res.GetDetails(); c.GetHomeTax().GetUnits() != 760 || c.GetHomeRate() != "0.800000" {
		t.Errorf("of it, %v came back at %s", c.GetHomeTax(), c.GetHomeRate())
	}
	d = h.draft(h.anna, dollars(11900))
	got, err = issue()
	h.ok("issue another one", err)
	if got.GetHomeTax().GetUnits() != 950 {
		t.Errorf("at the new rate, it is %v", got.GetHomeTax())
	}

	// The last rate does for some days, and not for ever.
	h.bank = ""
	h.now = h.now.Add(9 * 24 * time.Hour)
	d = h.draft(h.anna, dollars(11900))
	_, err = issue()
	h.ok("with a rate of nine days ago", err)
	h.now = h.now.Add(3 * 24 * time.Hour)
	d = h.draft(h.anna, dollars(11900))
	_, err = issue()
	h.code("with one of twelve days ago", err, connect.CodeFailedPrecondition, "no rate")

	// In the currency of home, nobody needs a rate.
	if in := h.bill(h.anna, line("Hosting", 500)); in.GetHomeTax() != nil {
		t.Errorf("a bill in euros has %v", in.GetHomeTax())
	}
}

func TestExchange(t *testing.T) {
	for _, tc := range []struct {
		units, rate int64
		from, to    string
		want        int64
	}{
		{1900, 800_000, "USD", "EUR", 1520},
		{1, 500_000, "USD", "EUR", 1}, // a half goes up
		{1, 499_999, "USD", "EUR", 0},
		{1000, 5_773, "JPY", "EUR", 577},
		{577, 173_210_000, "EUR", "JPY", 999},
		{1000, 1_000_000, "TND", "EUR", 100},
	} {
		if got := exchange(tc.units, tc.rate, tc.from, tc.to); got != tc.want {
			t.Errorf("%d %s at %d is %d %s, want %d", tc.units, tc.from, tc.rate, got, tc.to, tc.want)
		}
	}
}

func TestEmails(t *testing.T) {
	h := newHarness(t)
	quiet := h.bill(h.anna, line("Hosting", 500))
	if len(h.asked) != 0 || len(quiet.GetEmails()) != 0 {
		t.Errorf("without a relay, %v is asked for", h.asked)
	}
	send := &billingv1.SendInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: quiet.GetInvoice().GetId()}
	_, err := h.s.SendInvoice(h.ctx, send)
	h.code("send it without a relay", err, connect.CodeFailedPrecondition, "no email relay")
	h.relay = true
	_, err = h.s.SendInvoice(h.ctx, send)
	h.code("send it to nobody", err, connect.CodeFailedPrecondition, "nobody can be written to")
	h.bill(h.anna, line("Hosting", 500)) // it is issued all the same

	for email, role := range map[string]string{"anna@bakery.example": "owner", "bob@bakery.example": "member"} {
		user := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1, $1, $1::text::bytea) RETURNING id`, email)
		h.exec(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3)`, user, h.anna, role)
	}
	_, err = h.s.SendInvoice(h.ctx, send)
	h.ok("send it to the owner", err)
	if len(h.asked) != 1 {
		t.Fatalf("asked for is %v", h.asked)
	}
	_, err = h.s.SendInvoice(h.ctx, send)
	h.code("send it at once again", err, connect.CodeFailedPrecondition, "a moment ago")

	// The relay does not want it, and then it does.
	h.refuse = &mailer.Error{Reason: "The relay is full."}
	if err := h.s.deliver(h.ctx, h.asked[0]); !errors.Is(err, h.refuse) {
		t.Errorf("a relay that refuses gives %v", err)
	}
	if e := h.read(h.anna, send.GetInvoiceId()).GetEmails()[0]; e.GetProblem() != "The relay is full." || e.GetSentAt() != nil || e.GetAddress() != "anna@bakery.example" {
		t.Errorf("the page says %v", e)
	}
	h.refuse = nil
	for range 2 { // a job may run twice
		h.ok("send it", h.s.deliver(h.ctx, h.asked[0]))
	}
	if len(h.sent) != 1 {
		t.Fatalf("%d emails were sent", len(h.sent))
	}
	m := h.sent[0]
	if m.To != "anna@bakery.example" || m.From != "Ada Hosting GmbH" || m.Subject != "Invoice INV-2027-0001 from Ada Hosting GmbH" || !strings.Contains(m.Text, "https://panel.example.com/panel/bills") {
		t.Errorf("it is %q from %q to %q:\n%s", m.Subject, m.From, m.To, m.Text)
	}
	if len(m.Files) != 1 || m.Files[0].Name != "INV-2027-0001.pdf" || !bytes.Equal(m.Files[0].Data, h.paper(h.anna, send.GetInvoiceId(), billingv1.PaperFormat_PAPER_FORMAT_PDF).GetContent()) {
		t.Errorf("it has the files %v", m.Files)
	}
	if e := h.read(h.anna, send.GetInvoiceId()).GetEmails()[0]; e.GetProblem() != "" || e.GetSentAt() == nil {
		t.Errorf("then the page says %v", e)
	}

	// An address in the billing details goes before the owners, and hears of new bills at once.
	h.buyer(h.anna, &salesv1.Buyer{Email: "books@bakery.example", Language: "de"})
	h.asked, h.sent = nil, nil
	d := h.bill(h.anna, line("Hosting", 500))
	if len(h.asked) != 1 || d.GetEmails()[0].GetAddress() != "books@bakery.example" {
		t.Fatalf("asked for is %v, %v", h.asked, d.GetEmails())
	}
	h.ok("send it", h.s.deliver(h.ctx, h.asked[0]))
	if !strings.HasPrefix(h.sent[0].Subject, "Rechnung ") {
		t.Errorf("the subject is %q", h.sent[0].Subject)
	}
	// What the emails were is for the staff.
	guest := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), Name: "Anna"})
	res, err := h.s.ReadInvoice(guest, &billingv1.ReadInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: d.GetInvoice().GetId()})
	h.ok("read it as the customer", err)
	if len(res.GetDetails().GetEmails()) != 0 {
		t.Error("the customer reads what went wrong with an email")
	}
}
