// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/access"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
	"github.com/yacineoualid/innkeeper/internal/tax/ecb"
)

type harness struct {
	t     *testing.T
	st    *store.Store
	s     *Service
	sales *sales.Service
	// resellers are those who are one by a product.
	resellers *resellers.Service
	now       time.Time
	ctx       context.Context
	anna      uuid.UUID

	// What the emails do: without a relay, there are none. Asked are the jobs to send one.
	relay  bool
	refuse error
	sent   []mailer.Email
	asked  []jobs.Event
	// told is what the staff hear.
	told []string
	// wrote is what customers get.
	wrote []string
	// bank is what the European Central Bank answers; empty for nothing.
	bank string
	// stripe is the made-up payment service.
	stripe *stripetest.Server
	// place says that there is one for backups, and leave are the projects to be removed.
	place bool
	leave []uuid.UUID
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return h.now }
	log := slog.New(slog.DiscardHandler)
	stop := func(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error) {
		_, err := suspend.Set(ctx, q, id, kind, reason, by, nil, now)
		return true, err
	}
	h.resellers = resellers.New(h.st, resellers.Config{
		Now: clock, Suspend: stop, PublicURL: "https://panel.example.com",
		Apply: func(context.Context, pgx.Tx, *db.Queries, []uuid.UUID, time.Time) error { return nil },
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, _ string) error {
			h.told = append(h.told, subject)
			return nil
		},
	}, log)
	h.sales = sales.New(h.st, sales.Config{
		Now: clock, Access: access.New(h.st, nil), ProjectChanged: func(context.Context, pgx.Tx, uuid.UUID) error { return nil },
		Suspend: stop, Resellers: h.resellers,
	}, log)
	bank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if h.bank == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_, _ = w.Write([]byte(h.bank))
	}))
	t.Cleanup(bank.Close)
	h.stripe = stripetest.New(clock)
	service := httptest.NewServer(h.stripe)
	t.Cleanup(service.Close)
	keyring, err := secrets.NewKeyring(make([]byte, 32))
	h.ok("make a keyring", err)
	h.s = New(h.st, Config{
		Keyring: keyring, StripeURL: service.URL,
		Now: clock, Rates: &ecb.Client{URL: bank.URL}, PublicURL: "https://panel.example.com",
		Emails: func(context.Context, *db.Queries) (bool, error) { return h.relay, nil },
		Send: func(_ context.Context, _ uuid.UUID, m mailer.Email) error {
			if h.refuse == nil {
				h.sent = append(h.sent, m)
			}
			return h.refuse
		},
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, _ string) (bool, error) {
			h.told = append(h.told, subject)
			return true, nil
		},
		Sales: h.sales, Suspend: stop, Resellers: h.resellers,
		HasPlace: func(context.Context, *db.Queries) (bool, error) { return h.place, nil },
		Remove: func(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error {
			h.leave = append(h.leave, id)
			_, err := q.LeaveHostingAccount(ctx, db.LeaveHostingAccountParams{ID: id, Now: now})
			return err
		},
		TellCustomer: func(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, subject, text string) (bool, error) {
			h.wrote = append(h.wrote, subject+"\n"+text)
			return true, nil
		},
		Publish: func(_ context.Context, _ pgx.Tx, e jobs.Event) error { h.asked = append(h.asked, e); return nil },
	}, log)
	h.s.pause = func(context.Context, time.Duration) error { return nil }
	h.exec(`UPDATE installation SET profile = 'commercial_shared', setup_finished_at = now()`)
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('ada@example.com', 'Ada', 'a') RETURNING id`)
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, SessionID: uuid.New(), Name: "Ada", Role: auth.RoleBilling})
	_, err = h.sales.SaveSeller(h.ctx, &salesv1.SaveSellerRequest{Seller: &salesv1.Seller{
		LegalName: "Ada Hosting GmbH", Address: &salesv1.PostalAddress{Lines: []string{"Musterstraße 1"}, Postcode: "10115", City: "Berlin", Country: "DE"},
		TaxNumber: "DE123456789", Currency: "EUR", Bank: &salesv1.BankAccount{Number: "DE89370400440532013000"},
	}})
	h.ok("save the seller", err)
	h.anna = h.customer("Annas Bakery")
	h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	return h
}

func (h *harness) customer(name string) uuid.UUID {
	h.t.Helper()
	id := h.one(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
	_, err := h.sales.SaveBuyer(h.ctx, &salesv1.SaveBuyerRequest{CustomerId: id.String(), Buyer: &salesv1.Buyer{
		Name: name, Address: &salesv1.PostalAddress{Lines: []string{"Backstraße 2"}, Postcode: "80331", City: "München", Country: "DE"},
	}})
	h.ok("save the buyer", err)
	return id
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
}

func (h *harness) one(sql string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (h *harness) number(sql string, args ...any) int64 {
	h.t.Helper()
	var n int64
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n); err != nil {
		h.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (h *harness) ok(what string, err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatalf("%s: %v", what, err)
	}
}

func (h *harness) code(what string, err error, want connect.Code, words string) {
	h.t.Helper()
	if err == nil || connect.CodeOf(err) != want || !strings.Contains(err.Error(), words) {
		h.t.Errorf("%s: %v, want %v with %q", what, err, want, words)
	}
}

func eur(n int64) *salesv1.Money { return &salesv1.Money{Units: n, Currency: "EUR"} }

func line(text string, price int64) *billingv1.InvoiceLine {
	return &billingv1.InvoiceLine{Description: text, Quantity: 1, Price: eur(price), TaxIncluded: true}
}

func (h *harness) draft(customer uuid.UUID, lines ...*billingv1.InvoiceLine) *billingv1.InvoiceDetails {
	h.t.Helper()
	res, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: customer.String(), Lines: lines, Note: "Thank you."})
	h.ok("make a draft", err)
	return res.GetDetails()
}

// bill makes a bill and issues it.
func (h *harness) bill(customer uuid.UUID, lines ...*billingv1.InvoiceLine) *billingv1.InvoiceDetails {
	h.t.Helper()
	d := h.draft(customer, lines...)
	res, err := h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: customer.String(), InvoiceId: d.GetInvoice().GetId()})
	h.ok("issue it", err)
	return res.GetDetails()
}

var keys int

func (h *harness) pay(customer uuid.UUID, n int64, invoice string) {
	h.t.Helper()
	keys++
	_, err := h.s.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{
		CustomerId: customer.String(), Amount: eur(n), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, InvoiceId: invoice, Key: fmt.Sprintf("key-%08d", keys),
	})
	h.ok("write a payment down", err)
}

func (h *harness) read(customer uuid.UUID, id string) *billingv1.InvoiceDetails {
	h.t.Helper()
	res, err := h.s.ReadInvoice(h.ctx, &billingv1.ReadInvoiceRequest{CustomerId: customer.String(), InvoiceId: id})
	h.ok("read a bill", err)
	return res.GetDetails()
}

func (h *harness) account(customer uuid.UUID) (owed, overdue, credit int64, moved []*billingv1.Movement) {
	h.t.Helper()
	res, err := h.s.ReadAccount(h.ctx, &billingv1.ReadAccountRequest{CustomerId: customer.String()})
	h.ok("read an account", err)
	for _, b := range res.GetBalances() {
		if b.GetOwed().GetCurrency() == "EUR" {
			owed, overdue, credit = b.GetOwed().GetUnits(), b.GetOverdue().GetUnits(), b.GetCredit().GetUnits()
		}
	}
	return owed, overdue, credit, res.GetMovements()
}

func TestInvoice(t *testing.T) {
	h := newHarness(t)
	from, to := timestamppb.New(time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)), timestamppb.New(time.Date(2027, 2, 3, 0, 0, 0, 0, time.UTC))
	hosting := line(" Small  hosting ", 500)
	hosting.From, hosting.To = from, to
	hour := &billingv1.InvoiceLine{Description: "An hour of work", Quantity: 2, Price: eur(6000), ByHand: true}
	d := h.draft(h.anna, hosting, hour)
	if i := d.GetInvoice(); i.GetState() != billingv1.InvoiceState_INVOICE_STATE_DRAFT || i.GetNumber() != "" || i.GetNet().GetUnits() != 12420 || i.GetTax().GetUnits() != 2360 || i.GetGross().GetUnits() != 14780 || d.GetMissing() != "" {
		t.Errorf("the draft is %v", d)
	}
	if n := h.number(`SELECT count(*) FROM ledger_movements`); n != 0 {
		t.Errorf("a draft moved money %d times", n)
	}
	res, err := h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: d.GetInvoice().GetId()})
	h.ok("issue it", err)
	got := res.GetDetails()
	i := got.GetInvoice()
	if i.GetNumber() != "INV-2027-0001" || i.GetState() != billingv1.InvoiceState_INVOICE_STATE_OPEN || i.GetOwed().GetUnits() != 14780 || i.GetReference() != "RF64INV20270001" ||
		i.GetDueOn().AsTime() != time.Date(2027, 1, 18, 0, 0, 0, 0, time.UTC) {
		t.Errorf("issued %v", i)
	}
	if p := got.GetParties(); p.GetSeller().GetName() != "Ada Hosting GmbH" || p.GetSeller().GetBank().GetNumber() != "DE89370400440532013000" || p.GetBuyer().GetName() != "Annas Bakery" || p.GetBuyer().GetAddress().GetCity() != "München" {
		t.Errorf("between %v", p)
	}
	if l := got.GetLines(); len(l) != 2 || l[0].GetDescription() != "Small hosting" || l[0].GetNet().GetUnits() != 420 || !l[0].GetTo().AsTime().Equal(to.AsTime()) || l[1].GetNet().GetUnits() != 12000 {
		t.Errorf("its lines are %v", l)
	}
	if x := got.GetTaxes(); len(x) != 1 || x[0].GetTax().GetRate() != 1900 || x[0].GetAmount().GetUnits() != 2360 {
		t.Errorf("its taxes are %v", x)
	}

	// What it says stays, whatever becomes of both.
	h.exec(`UPDATE sellers SET legal_name = 'Somebody Else'`)
	h.exec(`UPDATE buyers SET name = 'Bert'`)
	if p := h.read(h.anna, i.GetId()).GetParties(); p.GetSeller().GetName() != "Ada Hosting GmbH" || p.GetBuyer().GetName() != "Annas Bakery" {
		t.Errorf("now it is between %v", p)
	}
	id := i.GetId()
	for what, sql := range map[string]string{
		"its sum": `UPDATE invoices SET net = net + 1, gross = gross + 1 WHERE id = '` + id + `'`, "its number": `UPDATE invoices SET number = 'X' WHERE id = '` + id + `'`,
		"itself": `DELETE FROM invoices WHERE id = '` + id + `'`, "a line": `UPDATE invoice_lines SET description = 'Nothing'`, "all lines": `DELETE FROM invoice_lines`,
		"one more line": `INSERT INTO invoice_lines (invoice_id, position, description, quantity, price, tax_included, by_hand, net, tax_position) VALUES ('` + id + `', 3, 'More', 1, 1, true, false, 1, 1)`,
		"a tax":         `UPDATE invoice_taxes SET tax = 0`,
	} {
		if _, err := h.st.Pool().Exec(t.Context(), sql); err == nil || !strings.Contains(err.Error(), "never changes") {
			t.Errorf("%s could be changed: %v", what, err)
		}
	}
	for what, err := range map[string]error{
		"issue it twice": func() error {
			_, err := h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: id})
			return err
		}(),
		"throw it away": func() error {
			_, err := h.s.RemoveDraft(h.ctx, &billingv1.RemoveDraftRequest{CustomerId: h.anna.String(), InvoiceId: id})
			return err
		}(),
		"write it anew": func() error {
			_, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), InvoiceId: id, Lines: []*billingv1.InvoiceLine{line("x", 1)}})
			return err
		}(),
	} {
		h.code(what, err, connect.CodeFailedPrecondition, "it does not change any more")
	}
}

func TestDrafts(t *testing.T) {
	h := newHarness(t)
	d := h.draft(h.anna, line("Hosting", 500))
	id := d.GetInvoice().GetId()
	res, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), InvoiceId: id, Lines: []*billingv1.InvoiceLine{line("Hosting", 700), line("More room", 300)}})
	h.ok("write it anew", err)
	if got := res.GetDetails(); got.GetInvoice().GetId() != id || got.GetInvoice().GetGross().GetUnits() != 1000 || len(got.GetLines()) != 2 {
		t.Errorf("it is %v", got)
	}
	// A list says what a bill is for, by its first lines, and how many it has.
	for i := range 4 {
		lines := []*billingv1.InvoiceLine{line("Hosting", 700), line("More room", 300), line("A domain", 100), line("An hour", 100)}[:i+1]
		_, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), InvoiceId: id, Lines: lines})
		h.ok("write it with more lines", err)
		all, err := h.s.ListInvoices(h.ctx, &billingv1.ListInvoicesRequest{CustomerId: h.anna.String()})
		h.ok("list them", err)
		want := []string{"Hosting", "More room", "A domain"}[:min(i+1, 3)]
		if got := all.GetInvoices()[0]; !slices.Equal(got.GetWhat(), want) || int(got.GetLines()) != i+1 {
			t.Errorf("with %d lines, it is for %q, %d", i+1, got.GetWhat(), got.GetLines())
		}
	}
	// A customer sees no drafts, and nobody sees another's.
	owner := auth.WithPrincipal(t.Context(), &auth.Principal{UserID: uuid.New(), SessionID: uuid.New()})
	list, err := h.s.ListInvoices(owner, &billingv1.ListInvoicesRequest{CustomerId: h.anna.String()})
	h.ok("list as the customer", err)
	_, err = h.s.ReadInvoice(owner, &billingv1.ReadInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: id})
	h.code("read a draft as the customer", err, connect.CodeNotFound, "no such bill")
	bert := h.customer("Berts Bikes")
	_, err = h.s.ReadInvoice(h.ctx, &billingv1.ReadInvoiceRequest{CustomerId: bert.String(), InvoiceId: id})
	h.code("read it as another's", err, connect.CodeNotFound, "no such bill")
	if len(list.GetInvoices()) != 0 {
		t.Errorf("the customer sees %v", list)
	}
	_, err = h.s.RemoveDraft(h.ctx, &billingv1.RemoveDraftRequest{CustomerId: h.anna.String(), InvoiceId: id})
	h.ok("throw it away", err)
	if n := h.number(`SELECT count(*) FROM invoices`); n != 0 {
		t.Errorf("%d are left", n)
	}
	// The next one has the first number.
	if i := h.bill(h.anna, line("Hosting", 500)).GetInvoice(); i.GetNumber() != "INV-2027-0001" {
		t.Errorf("it is %s", i.GetNumber())
	}
	// Without billing details, a bill can be written and not issued.
	carl := h.one(`INSERT INTO organizations (name, kind) VALUES ('Carl', 'customer') RETURNING id`)
	d = h.draft(carl, line("Hosting", 500))
	if !strings.Contains(d.GetMissing(), "enter the customer's billing details") {
		t.Errorf("missing is %q", d.GetMissing())
	}
	_, err = h.s.IssueInvoice(h.ctx, &billingv1.IssueInvoiceRequest{CustomerId: carl.String(), InvoiceId: d.GetInvoice().GetId()})
	h.code("issue it to nobody", err, connect.CodeFailedPrecondition, "billing details")
}

func TestDraftsRefused(t *testing.T) {
	h := newHarness(t)
	for words, change := range map[string]func(*billingv1.InvoiceLine){
		"what line 1 is about": func(l *billingv1.InvoiceLine) { l.Description = " " },
		"how many":             func(l *billingv1.InvoiceLine) { l.Quantity = 0 },
		"not below zero":       func(l *billingv1.InvoiceLine) { l.Price = eur(-1) },
		"is no currency":       func(l *billingv1.InvoiceLine) { l.Price = nil },
		"first and the last":   func(l *billingv1.InvoiceLine) { l.From = timestamppb.New(h.now) },
		"comes before the firs": func(l *billingv1.InvoiceLine) {
			l.From, l.To = timestamppb.New(h.now), timestamppb.New(h.now.AddDate(0, 0, -1))
		},
	} {
		l := line("Hosting", 500)
		change(l)
		_, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), Lines: []*billingv1.InvoiceLine{l}})
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	dollars := line("Hosting", 500)
	dollars.Price.Currency = "USD"
	_, err := h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), Lines: []*billingv1.InvoiceLine{line("x", 1), dollars}})
	h.code("two currencies", err, connect.CodeInvalidArgument, "one currency")
	_, err = h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String()})
	h.code("nothing", err, connect.CodeInvalidArgument, "1 to 100 lines")
	// A reseller's customers get their bills from the reseller.
	agency, resold := h.customer("Agency"), h.customer("Resold")
	h.exec(`INSERT INTO resellers (organization_id, since) VALUES ($1, now())`, agency)
	h.exec(`UPDATE organizations SET reseller_id = $1 WHERE id = $2`, agency, resold)
	_, err = h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: resold.String(), Lines: []*billingv1.InvoiceLine{line("x", 1)}})
	h.code("a reseller's customer", err, connect.CodeFailedPrecondition, "a reseller looks after Resold")
	theirs := line("Hosting", 500)
	theirs.SubscriptionId = uuid.NewString()
	_, err = h.s.SaveDraft(h.ctx, &billingv1.SaveDraftRequest{CustomerId: h.anna.String(), Lines: []*billingv1.InvoiceLine{theirs}})
	h.code("somebody else's product", err, connect.CodeNotFound, "no such product")
}

// TestNumbersHaveNoGaps issues bills at once, some of which fail, and looks at the numbers.
func TestNumbersHaveNoGaps(t *testing.T) {
	h := newHarness(t)
	const many = 24
	customers := []uuid.UUID{h.anna, h.customer("Berts Bikes"), h.customer("Carls Cars")}
	var drafts [][2]string
	for i := range many {
		c := customers[i%len(customers)]
		drafts = append(drafts, [2]string{c.String(), h.draft(c, line("Hosting", 500)).GetInvoice().GetId()})
	}
	var wg sync.WaitGroup
	for i, d := range drafts {
		wg.Go(func() {
			ctx := h.ctx
			if i%4 == 3 { // whoever goes away in the middle leaves no hole
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, time.Duration(i)*time.Millisecond)
				defer cancel()
			}
			_, _ = h.s.IssueInvoice(ctx, &billingv1.IssueInvoiceRequest{CustomerId: d[0], InvoiceId: d[1]})
		})
	}
	wg.Wait()
	issued := h.number(`SELECT count(*) FROM invoices WHERE number IS NOT NULL`)
	highest := h.number(`SELECT max(right(number, 4)::bigint) FROM invoices`)
	if issued < many*3/4 || issued != highest {
		t.Errorf("%d bills, and the highest number is %d", issued, highest)
	}
	if n := h.number(`SELECT count(*) FROM ledger_movements WHERE kind = 'issued'`); n != issued {
		t.Errorf("%d bills moved money, of %d", n, issued)
	}
	// Another year begins at one.
	h.now = time.Date(2028, 1, 1, 0, 0, 1, 0, time.UTC)
	if i := h.bill(h.anna, line("Hosting", 500)).GetInvoice(); i.GetNumber() != "INV-2028-0001" {
		t.Errorf("the first of the year is %s", i.GetNumber())
	}
}

func TestBillingSettings(t *testing.T) {
	h := newHarness(t)
	h.exec(`UPDATE installation SET answers = '{"business":{"invoice_prefix":"AH-","invoice_next_number":"57"}}'`)
	read, err := h.s.ReadBillingSettings(h.ctx, &billingv1.ReadBillingSettingsRequest{})
	h.ok("read", err)
	if r := read.GetRule(); !r.GetEnough() || !strings.Contains(r.GetText(), "In Germany") || !strings.HasPrefix(r.GetSource(), "https://") {
		t.Errorf("the rule of Germany is %v", r)
	}
	if s := read.GetSettings(); s.GetInvoices().GetExample() != "AH-0057" || s.GetCreditNotes().GetExample() != "CN-2027-0001" || s.GetDueDays() != 14 {
		t.Errorf("before anybody saved them: %v", s)
	}
	if i := h.bill(h.anna, line("Hosting", 500)).GetInvoice(); i.GetNumber() != "AH-0057" {
		t.Errorf("the first is %s", i.GetNumber())
	}
	// In the last hour of a month by UTC, the next one has begun in Berlin: a page that offers months has to know.
	was := h.now
	h.now = time.Date(2027, 1, 31, 23, 30, 0, 0, time.UTC)
	late, err := h.s.ReadBillingSettings(h.ctx, &billingv1.ReadBillingSettingsRequest{})
	h.ok("read", err)
	if d := late.GetToday().AsTime(); !d.Equal(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("today is %s", d)
	}
	h.now = was
	save := func(prefix string, next uint64) error {
		_, err := h.s.SaveBillingSettings(h.ctx, &billingv1.SaveBillingSettingsRequest{Settings: &billingv1.BillingSettings{
			Invoices: &billingv1.NumberSeries{Prefix: prefix, Digits: 5, Next: next}, CreditNotes: &billingv1.NumberSeries{Prefix: "G", Digits: 3, Next: 1}, DueDays: 7, Footer: "Thank you.",
		}})
		return err
	}
	h.code("a number that was given", save("AH-", 57), connect.CodeFailedPrecondition, "the next number is 58 or above")
	h.ok("one above it", save("AH-", 60))
	h.ok("another beginning", save("{year}/", 1))
	h.code("two years", save("{year}{year}", 1), connect.CodeInvalidArgument, "{year} once")
	h.code("what is not safe in a name", save("A B", 1), connect.CodeInvalidArgument, "letters, digits")
	i := h.bill(h.anna, line("Hosting", 500)).GetInvoice()
	if i.GetNumber() != "2027/00001" || i.GetDueOn().AsTime().Day() != 11 {
		t.Errorf("the next is %v", i)
	}
}

func TestReference(t *testing.T) {
	// The standard's own example is RF18539007547034.
	for number, want := range map[string]string{"539007547034": "RF18539007547034", "INV-2027-0001": "RF64INV20270001", "2027/1": "RF5820271"} {
		if got := reference(number); got != want {
			t.Errorf("%s has %s, want %s", number, got, want)
		}
	}
	if got := reference(strings.Repeat("A1", 20)); len(got) != 25 {
		t.Errorf("a long one is %s", got)
	}
}

func TestPayments(t *testing.T) {
	h := newHarness(t)
	first := h.bill(h.anna, line("January", 500)).GetInvoice().GetId()
	h.now = h.now.AddDate(0, 0, 1)
	second := h.bill(h.anna, line("February", 700)).GetInvoice().GetId()
	owed := func(id string) int64 { return h.read(h.anna, id).GetInvoice().GetOwed().GetUnits() }

	// A payment for the second pays that one, and what is left the first.
	h.pay(h.anna, 900, second)
	if owed(first) != 300 || owed(second) != 0 {
		t.Errorf("%d and %d are owed", owed(first), owed(second))
	}
	// More than is owed is credit, which the next bill uses.
	h.pay(h.anna, 1000, "")
	if o, _, c, _ := h.account(h.anna); o != 0 || c != 700 {
		t.Errorf("%d owed, and %d of credit", o, c)
	}
	third := h.bill(h.anna, line("March", 1000)).GetInvoice()
	if third.GetOwed().GetUnits() != 300 || third.GetState() != billingv1.InvoiceState_INVOICE_STATE_OPEN {
		t.Errorf("the third is %v", third)
	}

	// The bank takes the 1,000 back. All that they paid is open again, the last one first.
	_, _, _, moved := h.account(h.anna)
	var last *billingv1.Movement
	for _, m := range moved {
		if m.GetKind() == billingv1.MovementKind_MOVEMENT_KIND_RECEIVED && m.GetAmount().GetUnits() == -1000 {
			last = m
		}
	}
	back := func() error {
		_, err := h.s.TakeBackPayment(h.ctx, &billingv1.TakeBackPaymentRequest{CustomerId: h.anna.String(), MovementId: last.GetId(), Why: "The bank took it back"})
		return err
	}
	h.ok("take it back", back())
	if o, _, c, _ := h.account(h.anna); o != 1300 || c != 0 {
		t.Errorf("%d owed, and %d of credit, once it is taken back", o, c)
	}
	if owed(third.GetId()) != 1000 || owed(first) != 300 {
		t.Errorf("%d and %d are owed", owed(third.GetId()), owed(first))
	}
	h.code("twice", back(), connect.CodeFailedPrecondition, "taken back already")

	// The same request again does nothing.
	req := &billingv1.RecordPaymentRequest{CustomerId: h.anna.String(), Amount: eur(300), Method: billingv1.PaymentMethod_PAYMENT_METHOD_CASH, Key: "the-same-key"}
	for range 3 {
		_, err := h.s.RecordPayment(h.ctx, req)
		h.ok("the same request", err)
	}
	if o, _, _, _ := h.account(h.anna); o != 1000 {
		t.Errorf("%d are owed after one payment of 300", o)
	}
	h.now = h.now.AddDate(0, 1, 0)
	if _, late, _, _ := h.account(h.anna); late != 1000 || h.read(h.anna, third.GetId()).GetInvoice().GetState() != billingv1.InvoiceState_INVOICE_STATE_OVERDUE {
		t.Errorf("%d are late", late)
	}
	_, err := h.s.WriteOff(h.ctx, &billingv1.WriteOffRequest{CustomerId: h.anna.String(), InvoiceId: third.GetId(), Why: "They are gone"})
	h.ok("give it up", err)
	if o, _, _, _ := h.account(h.anna); o != 0 {
		t.Errorf("%d are owed after it was given up", o)
	}
	_, err = h.s.WriteOff(h.ctx, &billingv1.WriteOffRequest{CustomerId: h.anna.String(), InvoiceId: third.GetId(), Why: "Once more"})
	h.code("give up nothing", err, connect.CodeFailedPrecondition, "nothing is owed")
	storetest.Happened(t, h.st, "customer.created bill.issued bill.issued payment.received bill.settled payment.received bill.settled bill.issued payment.taken_back bill.reopened payment.received bill.settled bill.settled")
}

func TestPaymentsRefused(t *testing.T) {
	h := newHarness(t)
	good := func() *billingv1.RecordPaymentRequest {
		return &billingv1.RecordPaymentRequest{CustomerId: h.anna.String(), Amount: eur(300), Method: billingv1.PaymentMethod_PAYMENT_METHOD_CASH, Key: "some-key-1"}
	}
	for words, change := range map[string]func(*billingv1.RecordPaymentRequest){
		"above zero":         func(r *billingv1.RecordPaymentRequest) { r.Amount = eur(0) },
		"how it was paid":    func(r *billingv1.RecordPaymentRequest) { r.Method = 0 },
		"no key":             func(r *billingv1.RecordPaymentRequest) { r.Key = "x" },
		"not in the future":  func(r *billingv1.RecordPaymentRequest) { r.ReceivedOn = timestamppb.New(h.now.AddDate(0, 0, 3)) },
		"is no currency":     func(r *billingv1.RecordPaymentRequest) { r.Amount = nil },
		"more than 300 char": func(r *billingv1.RecordPaymentRequest) { r.Note = strings.Repeat("x", 301) },
	} {
		r := good()
		change(r)
		_, err := h.s.RecordPayment(h.ctx, r)
		h.code(words, err, connect.CodeInvalidArgument, words)
	}
	bert := h.customer("Berts Bikes")
	r := good()
	r.InvoiceId = h.bill(bert, line("Hosting", 500)).GetInvoice().GetId()
	_, err := h.s.RecordPayment(h.ctx, r)
	h.code("for another's bill", err, connect.CodeNotFound, "no such bill")
	_, err = h.s.RecordRefund(h.ctx, &billingv1.RecordRefundRequest{CustomerId: h.anna.String(), Amount: eur(1), Method: billingv1.PaymentMethod_PAYMENT_METHOD_CASH, Key: "some-key-2"})
	h.code("more than they have", err, connect.CodeFailedPrecondition, "0.00 EUR of credit")
	if n := h.number(`SELECT count(*) FROM ledger_movements WHERE customer_id = $1`, h.anna); n != 0 {
		t.Errorf("%d movements came of it", n)
	}
}

func (h *harness) credit(customer uuid.UUID, id string, lines ...*billingv1.CreditLine) (*billingv1.InvoiceDetails, error) {
	res, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: customer.String(), InvoiceId: id, Lines: lines, Reason: "It was a mistake."})
	return res.GetDetails(), err
}

func TestCreditNotes(t *testing.T) {
	h := newHarness(t)
	id := h.bill(h.anna, line("Hosting", 500), line("Hosting", 500), line("Hosting", 500)).GetInvoice().GetId()
	h.pay(h.anna, 600, "")

	n, err := h.credit(h.anna, id, &billingv1.CreditLine{Line: 1, Amount: eur(500)})
	h.ok("take one line back", err)
	i := n.GetInvoice()
	if i.GetNumber() != "CN-2027-0001" || i.GetKind() != billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE || i.GetGross().GetUnits() != 500 || i.GetNet().GetUnits() != 420 || i.GetCorrectsNumber() != "INV-2027-0001" ||
		i.GetState() != billingv1.InvoiceState_INVOICE_STATE_SETTLED || n.GetNote() != "It was a mistake." || n.GetParties().GetBuyer().GetName() != "Annas Bakery" {
		t.Errorf("the credit note is %v", n)
	}
	if o, _, c, _ := h.account(h.anna); o != 400 || c != 0 {
		t.Errorf("%d owed, %d of credit", o, c)
	}
	_, err = h.credit(h.anna, id, &billingv1.CreditLine{Line: 1, Amount: eur(1001)})
	h.code("more than is left", err, connect.CodeInvalidArgument, "only 10.00 EUR is left")

	// The rest: its net and tax are what is left of the bill, to the cent.
	n, err = h.credit(h.anna, id)
	h.ok("take the rest back", err)
	if i := n.GetInvoice(); i.GetNet().GetUnits() != 1261-420 || i.GetTax().GetUnits() != 239-80 || i.GetGross().GetUnits() != 1000 {
		t.Errorf("the rest is %v", i)
	}
	if o, _, c, _ := h.account(h.anna); o != 0 || c != 600 {
		t.Errorf("%d owed, %d of credit, after all of it was taken back", o, c)
	}
	_, err = h.credit(h.anna, id)
	h.code("nothing is left", err, connect.CodeFailedPrecondition, "taken back already")
	_, err = h.credit(h.anna, n.GetInvoice().GetId())
	h.code("a credit note", err, connect.CodeFailedPrecondition, "write a new bill")
	d := h.read(h.anna, id)
	if len(d.GetCreditNotes()) != 2 || !d.GetInvoice().GetCredited() || d.GetInvoice().GetGross().GetUnits() != 1500 {
		t.Errorf("the bill is %v", d)
	}
	// They get their money back.
	_, err = h.s.RecordRefund(h.ctx, &billingv1.RecordRefundRequest{CustomerId: h.anna.String(), Amount: eur(600), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: "back-to-anna"})
	h.ok("pay it out", err)
	if o, _, c, _ := h.account(h.anna); o != 0 || c != 0 {
		t.Errorf("%d owed, %d of credit, at the end", o, c)
	}
	if n := h.number(`SELECT count(*) FROM (SELECT account FROM ledger_entries GROUP BY account HAVING sum(amount) <> 0) x`); n != 0 {
		t.Errorf("%d accounts are not zero after all was undone", n)
	}
}

// TestCustomerIsGone: their bills stay, and the staff can read them.
func TestCustomerIsGone(t *testing.T) {
	h := newHarness(t)
	id := h.bill(h.anna, line("Hosting", 500)).GetInvoice().GetId()
	if open, err := h.st.Queries().AccountIsOpen(t.Context(), h.anna); err != nil || !open {
		t.Errorf("open is %v, %v", open, err)
	}
	h.pay(h.anna, 500, "")
	if open, err := h.st.Queries().AccountIsOpen(t.Context(), h.anna); err != nil || open {
		t.Errorf("once it is paid, open is %v, %v", open, err)
	}
	h.exec(`DELETE FROM organizations WHERE id = $1`, h.anna)
	res, err := h.s.ReadAnyInvoice(h.ctx, &billingv1.ReadAnyInvoiceRequest{InvoiceId: id})
	h.ok("read it", err)
	if i := res.GetDetails().GetInvoice(); i.GetNumber() != "INV-2027-0001" || i.GetCustomerId() != "" || i.GetCustomerName() != "Annas Bakery" || i.GetState() != billingv1.InvoiceState_INVOICE_STATE_SETTLED {
		t.Errorf("it is %v", i)
	}
	_, err = h.s.ReadAnyInvoice(h.ctx, &billingv1.ReadAnyInvoiceRequest{InvoiceId: uuid.NewString()})
	h.code("one that is not there", err, connect.CodeNotFound, "no such bill")
}

func TestListAllInvoices(t *testing.T) {
	h := newHarness(t)
	bert := h.customer("Berts 100% Bikes")
	for range 60 {
		h.bill(h.anna, line("Hosting", 500))
		h.now = h.now.Add(time.Second)
		h.bill(bert, line("Hosting", 500))
		h.now = h.now.Add(time.Second)
	}
	h.draft(bert, line("Hosting", 500))
	list := func(r *billingv1.ListAllInvoicesRequest) *billingv1.ListAllInvoicesResponse {
		t.Helper()
		res, err := h.s.ListAllInvoices(h.ctx, r)
		h.ok("list all", err)
		return res
	}
	first := list(&billingv1.ListAllInvoicesRequest{})
	rest := list(&billingv1.ListAllInvoicesRequest{After: first.GetInvoices()[99].GetId()})
	if len(first.GetInvoices()) != 100 || !first.GetMore() || len(rest.GetInvoices()) != 21 || rest.GetMore() || rest.GetInvoices()[20].GetNumber() != "INV-2027-0001" {
		t.Errorf("%d, and then %d", len(first.GetInvoices()), len(rest.GetInvoices()))
	}
	for search, want := range map[string]int{"100%": 61, "0007": 1, "bakery": 60, "_": 0, "nobody": 0} {
		if got := list(&billingv1.ListAllInvoicesRequest{Search: search}); len(got.GetInvoices()) != want {
			t.Errorf("%q finds %d, want %d", search, len(got.GetInvoices()), want)
		}
	}
	h.pay(bert, 500*3, "")
	h.now = h.now.AddDate(0, 0, 30)
	for state, want := range map[billingv1.InvoiceState]int{
		billingv1.InvoiceState_INVOICE_STATE_DRAFT: 1, billingv1.InvoiceState_INVOICE_STATE_SETTLED: 3, billingv1.InvoiceState_INVOICE_STATE_OPEN: 0,
	} {
		if got := list(&billingv1.ListAllInvoicesRequest{State: state}); len(got.GetInvoices()) != want {
			t.Errorf("%v: %d, want %d", state, len(got.GetInvoices()), want)
		}
	}
	if got := list(&billingv1.ListAllInvoicesRequest{State: billingv1.InvoiceState_INVOICE_STATE_OVERDUE, Search: "bikes"}); len(got.GetInvoices()) != 57 {
		t.Errorf("%d of Bert's are late", len(got.GetInvoices()))
	}
	// One more that is not late, and a credit note, which is owed by nobody.
	_, err := h.s.CreditInvoice(h.ctx, &billingv1.CreditInvoiceRequest{CustomerId: h.anna.String(), InvoiceId: rest.GetInvoices()[20].GetId(), Reason: "It was down"})
	h.ok("take one back", err)
	h.bill(h.anna, line("Hosting", 1200))
	n, err := h.s.CountInvoices(h.ctx, &billingv1.CountInvoicesRequest{})
	h.ok("count them", err)
	if n.GetAll() != 123 || n.GetDrafts() != 1 || n.GetOpen() != 1 || n.GetOverdue() != 116 {
		t.Errorf("counted %v", n)
	}
	if o := n.GetOwed(); len(o) != 1 || o[0].GetOwed().GetUnits() != 116*500+1200 || o[0].GetOverdue().GetUnits() != 116*500 || o[0].GetOwed().GetCurrency() != "EUR" {
		t.Errorf("owed is %v", o)
	}
}

// TestMadeUpYears makes up what happens with some customers' money, mistakes included, and
// looks after each step whether all sums are right.
func TestMadeUpYears(t *testing.T) {
	h := newHarness(t)
	rnd := rand.New(rand.NewPCG(7, 8)) //nolint:gosec // the same each time
	customers := []uuid.UUID{h.anna, h.customer("Berts Bikes")}
	h.exec(`UPDATE buyers SET firm = true, country = 'FR', tax_number = 'FR12345678901', number_state = 'good' WHERE customer_id = $1`, customers[1])
	bills := map[uuid.UUID][]string{}
	steps := 250
	if testing.Short() {
		steps = 60
	}
	for step := range steps {
		h.now = h.now.Add(time.Duration(rnd.IntN(72)) * time.Hour)
		c := customers[rnd.IntN(len(customers))]
		what := rnd.IntN(10)
		switch {
		case what < 3 || len(bills[c]) == 0:
			var lines []*billingv1.InvoiceLine
			for range 1 + rnd.IntN(4) {
				lines = append(lines, &billingv1.InvoiceLine{Description: "Something", Quantity: uint32(1 + rnd.IntN(3)), Price: eur(rnd.Int64N(3000)), TaxIncluded: rnd.IntN(3) > 0, ByHand: rnd.IntN(4) == 0}) //nolint:gosec // small
			}
			bills[c] = append(bills[c], h.bill(c, lines...).GetInvoice().GetId())
		case what < 7:
			h.pay(c, 1+rnd.Int64N(6000), "")
		case what == 7:
			d := h.read(c, bills[c][rnd.IntN(len(bills[c]))])
			if rnd.IntN(2) == 0 {
				_, _ = h.credit(c, d.GetInvoice().GetId()) // nothing may be left
				break
			}
			l := 1 + rnd.IntN(len(d.GetLines()))
			_, _ = h.credit(c, d.GetInvoice().GetId(), &billingv1.CreditLine{Line: uint32(l), Amount: eur(1 + rnd.Int64N(max(1, d.GetLines()[l-1].GetNet().GetUnits())))}) //nolint:gosec // small
		case what == 8:
			_, _, credit, _ := h.account(c)
			if credit > 0 {
				keys++
				_, err := h.s.RecordRefund(h.ctx, &billingv1.RecordRefundRequest{CustomerId: c.String(), Amount: eur(1 + rnd.Int64N(credit)), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: fmt.Sprintf("key-%08d", keys)})
				h.ok("pay credit out", err)
			}
		default:
			_, _, _, moved := h.account(c)
			for _, m := range moved {
				if m.GetKind() == billingv1.MovementKind_MOVEMENT_KIND_RECEIVED && !m.GetTakenBack() {
					_, err := h.s.TakeBackPayment(h.ctx, &billingv1.TakeBackPaymentRequest{CustomerId: c.String(), MovementId: m.GetId(), Why: "A mistake"})
					h.ok("take a payment back", err)
					break
				}
			}
		}
		h.sums(step)
	}
}

// sums looks whether the ledger, the bills and the accounts say the same.
func (h *harness) sums(step int) {
	h.t.Helper()
	ledgertest.Check(h.t, h.st.Pool(), fmt.Sprintf("step %d", step))
}
