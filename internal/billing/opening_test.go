// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) staff() uuid.UUID {
	h.t.Helper()
	return h.one(`SELECT id FROM users WHERE name = 'Ada'`)
}

// opens books what is open of a bill of another program.
func (h *harness) opens(customer uuid.UUID, o Opened) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	h.ok("open an account", h.s.store.TxPgx(h.ctx, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := q.LockCustomer(h.ctx, customer); err != nil {
			return err
		}
		var err error
		id, err = h.s.Open(h.ctx, q, customer, o, h.staff(), h.now)
		return err
	}))
	return id
}

func (h *harness) givesCredit(customer uuid.UUID, units int64) {
	h.t.Helper()
	seller := h.one(`SELECT seller_id FROM brands WHERE host IS NULL`)
	h.ok("credit", h.s.store.TxPgx(h.ctx, func(_ pgx.Tx, q *db.Queries) error {
		return h.s.OpenCredit(h.ctx, q, seller, customer, amount(units, "EUR"), h.staff(), h.now)
	}))
}

func (h *harness) usesCredit(customer uuid.UUID) {
	h.t.Helper()
	seller := h.one(`SELECT seller_id FROM brands WHERE host IS NULL`)
	h.ok("use it", h.s.store.TxPgx(h.ctx, func(_ pgx.Tx, q *db.Queries) error {
		return h.s.UseOpenCredit(h.ctx, q, seller, customer, "EUR", h.staff(), h.now)
	}))
}

func (h *harness) brings(b sales.Brought) (string, error) {
	h.t.Helper()
	by, err := form.CallerOf(h.ctx)
	h.ok("who it is", err)
	var id uuid.UUID
	err = h.s.store.TxPgx(h.ctx, func(tx pgx.Tx, q *db.Queries) error {
		var err error
		id, err = h.sales.Bring(h.ctx, tx, q, by, b, h.now)
		return err
	})
	return id.String(), err
}

// wantAll is want for lines in any order.
func (h *harness) wantAll(what string, d *billingv1.InvoiceDetails, lines ...string) {
	h.t.Helper()
	slices.SortFunc(d.GetLines(), func(a, b *billingv1.InvoiceLine) int {
		return cmp.Compare(a.GetPrice().GetUnits(), b.GetPrice().GetUnits())
	})
	h.want(what, d, lines...)
}

// happenings are what programs hear of, of some kinds.
func (h *harness) happenings(like string) int64 {
	h.t.Helper()
	return h.number(`SELECT count(*) FROM happenings WHERE kind LIKE $1`, like)
}

func day2(s string) *time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return &d
}

// TestOpening: what was open in another program is owed here, and paid as any other bill. It is no income, and no tax.
func TestOpening(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.relay = true
	h.address(h.anna, "en")
	help, _ := h.product("other", "Help", "month", 9900, 0)
	sub, err := h.brings(sales.Brought{Customer: h.anna, Product: help, Price: amount(1000, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20), Since: ymd(2024, 5, 20), From: "whmcs"})
	h.ok("bring a contract", err)
	of := uuid.MustParse(sub)
	late := h.opens(h.anna, Opened{Number: "90", IssuedOn: ymd(2026, 12, 6), DueOn: ymd(2026, 12, 20), Open: amount(1400, "EUR"), Lines: []OpenedLine{
		{Text: "Help (20/12/2026 - 19/01/2027)", Weight: 1000, Subscription: &of, From: day2("2026-12-20"), To: day2("2027-01-19")}, {Text: "Work", Weight: 2000}, {Text: "For nothing"},
	}})
	soon := h.opens(h.anna, Opened{Number: "91", IssuedOn: ymd(2026, 12, 30), DueOn: ymd(2027, 1, 13), Open: amount(500, "EUR")})
	h.givesCredit(h.anna, 300)
	owed, overdue, credit, moved := h.account(h.anna)
	if owed != 1900 || overdue != 1400 || credit != 300 || len(moved) != 3 || moved[0].GetKind() != billingv1.MovementKind_MOVEMENT_KIND_OPENING {
		t.Errorf("they owe %d, %d of it since long, and have %d: %v", owed, overdue, credit, moved)
	}
	d := h.read(h.anna, late.String())
	i := d.GetInvoice()
	if i.GetKind() != billingv1.InvoiceKind_INVOICE_KIND_OPENING || i.GetNumber() != "90" || i.GetState() != billingv1.InvoiceState_INVOICE_STATE_OVERDUE || !i.GetIssuedOn().AsTime().Equal(ymd(2026, 12, 6)) || !i.GetDueOn().AsTime().Equal(ymd(2026, 12, 20)) ||
		i.GetGross().GetUnits() != 1400 || i.GetOwed().GetUnits() != 1400 || i.GetTax().GetUnits() != 0 || len(d.GetTaxes()) != 0 {
		t.Errorf("the old bill is %v", d)
	}
	h.want("the old bill", d, "Help (20/12/2026 - 19/01/2027) 2026-12-20 to 2027-01-19 4.67 EUR", "Work 9.33 EUR")
	h.want("one without lines", h.read(h.anna, soon.String()), "Open from invoice 91 5.00 EUR")
	if len(h.asked) != 0 || h.happenings("%issued") != 0 {
		t.Errorf("somebody hears of it: %v, and %d programs", h.asked, h.happenings("%issued"))
	}

	// The tax office has it from the other program.
	from, to := ymd(2026, 12, 1), ymd(2027, 1, 31)
	if f := h.figures(from, to); len(f.GetSales()) != 0 {
		t.Errorf("the tax office would hear of %v", f.GetSales())
	}
	if h.has("income") != 0 || h.has("tax") != 0 || h.has("opening") != -1600 {
		t.Errorf("income %d, tax %d, opening %d", h.has("income"), h.has("tax"), h.has("opening"))
	}
	for name, n := range map[string]int64{
		"papers for the bookkeeper": h.number(`SELECT count(*) FROM invoices WHERE kind <> 'opening'`), "numbers of ours": h.number(`SELECT count(*) FROM invoice_series WHERE next > 1`),
	} {
		if n != 0 {
			t.Errorf("%d %s", n, name)
		}
	}
	q, seller := h.st.Queries(), h.one(`SELECT seller_id FROM brands WHERE host IS NULL`)
	papers, err := q.PapersOfTime(h.ctx, db.PapersOfTimeParams{SellerID: seller, First: from, Last: to})
	if err != nil || len(papers) != 0 {
		t.Errorf("the bookkeeper gets %v, %v", papers, err)
	}
	books, err := q.BooksOfPapers(h.ctx, db.BooksOfPapersParams{SellerID: seller, First: from, Last: to})
	if err != nil || len(books) != 0 {
		t.Errorf("the bookkeeper's table has %v, %v", books, err)
	}
	if rows, err := q.OwedBills(h.ctx, seller); err != nil || len(rows) != 2 {
		t.Errorf("the numbers say that %v is owed, %v", rows, err)
	}
	if rows, err := q.BilledByMonth(h.ctx, db.BilledByMonthParams{SellerID: seller, Since: from}); err != nil || len(rows) > 0 && (rows[0].Billed != 0 || rows[0].Credited != 0) {
		t.Errorf("the numbers say that %v was billed, %v", rows, err)
	}
	// Whoever pays by a transfer names it, as any other. What was billed there is not billed here once more.
	h.load(statement(ownAccount, paid{"2027-01-05", "14.00", "Anna", "", i.GetReference(), ""}), nil)
	if e := h.entries()["Anna"]; e.GetInvoiceNumber() != "90" || !e.GetCertain() {
		t.Errorf("a transfer for it is taken for %v", e)
	}
	_, err = h.s.SetBilledTo(h.ctx, &billingv1.SetBilledToRequest{SubscriptionId: sub, BilledTo: timestamppb.New(ymd(2026, 12, 19))})
	h.code("bill it anew", err, connect.CodeFailedPrecondition, "90")

	// It has no taxes that a credit note could take back. It can be given up.
	_, err = h.credit(h.anna, late.String())
	h.code("a credit note", err, connect.CodeFailedPrecondition, "another program wrote this bill")

	// Nobody has credit beside an open bill: it pays what is due first.
	h.usesCredit(h.anna)
	h.sums(1)
	if owed, _, credit, _ = h.account(h.anna); owed != 1600 || credit != 0 || h.read(h.anna, late.String()).GetInvoice().GetOwed().GetUnits() != 1100 {
		t.Errorf("once it is used, they owe %d and have %d", owed, credit)
	}

	// The next bill is of here, for what is not billed yet, at their own price.
	h.automatic(14)
	h.now = ymd(2027, 1, 6).Add(10 * time.Hour)
	h.run()
	bill := h.newest(h.anna)
	h.want("the first bill of here", bill, "Help 2027-01-20 to 2027-02-19 10.00 EUR")
	if n := bill.GetInvoice().GetNumber(); n != "INV-2027-0001" {
		t.Errorf("its number is %s", n)
	}
	if owed, _, credit, _ = h.account(h.anna); owed != 1600+1190 || credit != 0 {
		t.Errorf("after it: %d owed, and %d credit", owed, credit)
	}
	h.pay(h.anna, 1100, late.String())
	if s := h.read(h.anna, late.String()).GetInvoice().GetState(); s != billingv1.InvoiceState_INVOICE_STATE_SETTLED || h.happenings("bill.settled") != 1 {
		t.Errorf("after they paid: %v, and programs heard %d times", s, h.happenings("bill.settled"))
	}
	_, err = h.s.WriteOff(h.ctx, &billingv1.WriteOffRequest{CustomerId: h.anna.String(), InvoiceId: soon.String(), Why: "a mistake there"})
	h.ok("give the other one up", err)
	h.sums(2)

	// The same number may come once more, such as after a move that was taken back.
	small := h.opens(h.anna, Opened{Number: "90", IssuedOn: h.now.AddDate(0, 0, 3), DueOn: ymd(2026, 12, 20), Open: amount(1, "EUR"), Lines: []OpenedLine{{Text: "A", Weight: 1}, {Text: "B", Weight: 9}, {Text: "C", Weight: 1}}})
	d = h.read(h.anna, small.String())
	h.want("a cent", d, "B 0.01 EUR")
	if on := d.GetInvoice(); !on.GetDueOn().AsTime().Equal(on.GetIssuedOn().AsTime()) || h.number(`SELECT count(*) FROM invoices WHERE issued_at > $1`, h.now) != 0 {
		t.Errorf("one with odd days: %v", on)
	}
	long := make([]OpenedLine, mostOpeningLines+1)
	for i := range long {
		long[i] = OpenedLine{Text: "A line", Weight: 1}
	}
	h.want("a long one", h.read(h.anna, h.opens(h.anna, Opened{Number: "92", IssuedOn: h.now, Open: amount(5000, "EUR"), Lines: long}).String()), "Open from invoice 92 50.00 EUR")
	for what, bad := range map[string]Opened{
		"nothing": {Number: "1", IssuedOn: h.now, Open: amount(0, "EUR")}, "less than that": {Number: "1", IssuedOn: h.now, Open: amount(-5, "EUR")}, "no number": {IssuedOn: h.now, Open: amount(5, "EUR")}, "no day": {Number: "1", Open: amount(5, "EUR")},
	} {
		if err := h.s.store.TxPgx(h.ctx, func(_ pgx.Tx, q *db.Queries) error {
			_, err := h.s.Open(h.ctx, q, h.anna, bad, h.staff(), h.now)
			return err
		}); err == nil {
			t.Errorf("%s was opened", what)
		}
	}
}

// TestOpeningIsLate: letters about what was late already begin with the day on which the customer came, and what stops for it is
// what stands on it.
func TestOpeningIsLate(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	hosting, _ := h.product("hosting", "Small", "month", 1000, 0)
	h.exec(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id, plan_id) SELECT 'bakery', (SELECT id FROM nodes), 100, 1073741824, 100, now(), now(), $1, plan_id FROM products WHERE id = $2`, h.anna, hosting)
	project := h.one(`SELECT id FROM hosting_accounts`)
	sub, err := h.brings(sales.Brought{Customer: h.anna, Product: hosting, Project: &project, Price: amount(1000, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20), From: "whmcs"})
	h.ok("bring a contract", err)
	if h.one(`SELECT subscription_id FROM hosting_accounts`).String() != sub {
		t.Error("the project does not belong to it")
	}
	h.now = h.now.AddDate(0, 0, -8) // letters are on since a week before they came
	h.ok("letters", func() error {
		_, err := h.s.SaveLateRules(h.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14}})
		return err
	}())
	h.now = h.now.AddDate(0, 0, 8)
	of := uuid.MustParse(sub)
	id := h.opens(h.anna, Opened{Number: "90", IssuedOn: ymd(2026, 11, 6), DueOn: ymd(2026, 11, 20), Open: amount(1190, "EUR"), Lines: []OpenedLine{{Text: "Small", Weight: 1, Subscription: &of}}})
	h.day()
	h.days(2)
	if len(h.sent) != 0 {
		t.Fatalf("they are written to at once: %s", h.subjects(0))
	}
	h.days(1)
	h.mailed("bills@bakery.example", "Reminder: invoice 90 is not paid yet", "of 6 November 2026 was to be paid by 20 November 2026")
	if m := h.sent[len(h.sent)-1]; len(m.Files) != 1 || m.Files[0].Name != "90.pdf" {
		t.Errorf("with %v", m.Files)
	}
	h.until("2027-01-21")
	if h.why(project) != "unpaid" {
		t.Fatal("it is late by now, and the project goes on")
	}
	h.mailed("bills@bakery.example", "Suspended, as invoice 90 is not paid", "So we have suspended your project bakery.")
	h.pay(h.anna, 1190, id.String())
	if h.why(project) != "" {
		t.Error("they paid, and the project stands still")
	}
}

// TestOpeningAndCards: a card is charged for what is due from the day on which they agreed, and not for what was late before.
func TestOpeningAndCards(t *testing.T) {
	h := newHarness(t)
	_, err := h.connect(stripetest.RealPublic, stripetest.RealKey)
	h.ok("connect Stripe", err)
	h.automatic(14)
	h.keeps(h.anna, goodCard) // on 4 January
	late := h.opens(h.anna, Opened{Number: "90", IssuedOn: ymd(2026, 12, 6), DueOn: ymd(2026, 12, 20), Open: amount(1400, "EUR")})
	soon := h.opens(h.anna, Opened{Number: "91", IssuedOn: ymd(2026, 12, 30), DueOn: ymd(2027, 1, 13), Open: amount(500, "EUR")})
	for range 12 {
		h.now = h.now.AddDate(0, 0, 1)
		h.takeAll()
		h.watch()
	}
	if d := h.read(h.anna, late.String()); !strings.HasPrefix(d.GetPayUrl(), "https://panel.example.com/") {
		t.Errorf("it can be paid at %q", d.GetPayUrl())
	}
	if a, b := h.read(h.anna, late.String()).GetInvoice().GetOwed().GetUnits(), h.read(h.anna, soon.String()).GetInvoice().GetOwed().GetUnits(); a != 1400 || b != 0 {
		t.Errorf("%d is open of what was late, and %d of what was not", a, b)
	}
}

// TestCopiesOfBills: whoever gets copies gets the bills, and no letters about what is late.
func TestCopiesOfBills(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.exec(`UPDATE buyers SET copies = '{books@bakery.example}'`)
	h.letters(true)
	h.due(h.anna, 1190)
	h.post()
	if len(h.sent) != 2 || h.sent[0].To != "bills@bakery.example" || h.sent[1].To != "books@bakery.example" {
		t.Fatalf("%d emails: %s", len(h.sent), h.subjects(0))
	}
	h.days(20)
	if len(h.sent) != 3 || h.sent[2].To != "bills@bakery.example" {
		t.Errorf("%d emails: %s", len(h.sent), h.subjects(0))
	}
	h.exec(`UPDATE buyers SET email = ''`) // and the customer has no owner
	h.due(h.anna, 1190)
	h.post()
	if len(h.sent) != 4 || h.sent[3].To != "books@bakery.example" {
		t.Errorf("%d emails: %s", len(h.sent), h.subjects(0))
	}
}

// TestTakeOpeningsBack: as if they had never come.
func TestTakeOpeningsBack(t *testing.T) {
	h := newHarness(t)
	was := h.due(h.anna, 1190) // they were a customer here before
	h.now = h.now.Add(time.Hour)
	back := func() error {
		return h.s.store.TxPgx(h.ctx, func(_ pgx.Tx, q *db.Queries) error { return h.s.TakeOpeningsBack(h.ctx, q, h.anna, h.staff(), h.now) })
	}
	h.opens(h.anna, Opened{Number: "90", IssuedOn: ymd(2026, 12, 6), DueOn: ymd(2026, 12, 20), Open: amount(1400, "EUR")})
	h.givesCredit(h.anna, 1500)
	h.usesCredit(h.anna) // all of the old bill, and a bit of the one of here
	if owed, _, credit, _ := h.account(h.anna); owed != 1090 || credit != 0 {
		t.Errorf("before: %d owed, %d credit", owed, credit)
	}
	h.ok("take it back", back())
	h.ok("take nothing back", back())
	h.sums(1)
	if owed, _, credit, _ := h.account(h.anna); owed != 1190 || credit != 0 || h.has("opening") != 0 || h.happenings("bill.reopened") != 0 {
		t.Errorf("they owe %d and have %d, opening has %d", owed, credit, h.has("opening"))
	}
	// Once more, and somebody pays.
	h.now = h.now.Add(time.Hour)
	id := h.opens(h.anna, Opened{Number: "90", IssuedOn: ymd(2026, 12, 6), DueOn: ymd(2026, 12, 20), Open: amount(1400, "EUR")})
	h.now = h.now.Add(time.Hour)
	h.pay(h.anna, 100, id.String())
	h.code("after a payment", back(), connect.CodeFailedPrecondition, "something has been booked")
	if owed, _, _, _ := h.account(h.anna); owed != 1190+1300 || h.read(h.anna, was.GetInvoice().GetId()).GetInvoice().GetOwed().GetUnits() != 1190 {
		t.Errorf("they owe %d", owed)
	}
	h.sums(2)
}

// TestBring: a contract goes on at its own price, on its own day.
func TestBring(t *testing.T) {
	h := newHarness(t)
	h.relay = true
	h.address(h.anna, "en")
	h.exec(`UPDATE sellers SET country = 'DE'`)
	small, offered := h.product("other", "Help", "month", 1000, 500)
	other := h.customer("Boris")
	last := ymd(2027, 3, 19)
	for what, b := range map[string]sales.Brought{
		"like all others":      {Customer: h.anna, Product: small, Price: amount(1000, "EUR"), Period: period.Month, TaxIncluded: true, Next: ymd(2027, 1, 20), Since: ymd(2024, 5, 20)},
		"their own price":      {Customer: h.anna, Product: small, Price: amount(799, "EUR"), Period: period.Month, TaxIncluded: true, Next: ymd(2027, 1, 20), Since: ymd(2024, 5, 20)},
		"without the tax":      {Customer: h.anna, Product: small, Price: amount(700, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20)},
		"a year":               {Customer: h.anna, Product: small, Price: amount(5000, "EUR"), Period: period.Year, TaxIncluded: true, Next: ymd(2027, 1, 31), Since: ymd(2020, 1, 31)},
		"three times still":    {Customer: h.anna, Product: small, Price: amount(100, "EUR"), Period: period.Month, TaxIncluded: true, Next: ymd(2027, 1, 20), Until: &last},
		"once, on a day":       {Customer: other, Product: small, Price: amount(5500, "EUR"), Period: period.Once, TaxIncluded: true, Next: ymd(2027, 1, 25)},
		"once, long ago":       {Customer: other, Product: small, Price: amount(6600, "EUR"), Period: period.Once, TaxIncluded: true, Next: ymd(2026, 1, 25)},
		"free, and it goes on": {Customer: other, Product: small, Price: amount(0, "EUR"), Period: period.Month, TaxIncluded: true, Next: ymd(2027, 1, 20)},
	} {
		b.From = "whmcs"
		if _, err := h.brings(b); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Nobody else can have what one customer has, and the list shows what is offered.
	res, err := h.sales.ListProducts(h.ctx, &salesv1.ListProductsRequest{})
	h.ok("list products", err)
	if p := res.GetProducts()[0]; len(p.GetPrices()) != 1 || p.GetPrices()[0].GetId() != offered.String() {
		t.Errorf("prices on the list: %v", p.GetPrices())
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE price_id = $1`, offered); n != 4 {
		t.Errorf("%d of them have the price that is offered", n)
	}
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE price_id = $1 AND agreed_amount IS NULL AND started_at = '2024-05-20'`, offered); n != 1 {
		t.Errorf("%d of them pay what all pay, since 2024", n)
	}
	h.exec(`UPDATE billing_settings SET remind_days = 45, remind_short = true`)
	h.ownedBy(h.anna, "anna@bakery.example")
	h.automatic(14)
	h.run() // on 4 January: what was to be paid long ago
	h.want("at once", h.newest(other), "Help 66.00 EUR")
	if h.newest(h.anna) != nil {
		t.Errorf("Anna has a bill: %v", h.newest(h.anna))
	}
	h.now = ymd(2027, 1, 6).Add(10 * time.Hour)
	h.run()
	h.wantAll("two weeks before", h.newest(h.anna), "Help 2027-01-20 to 2027-02-19 1.00 EUR", "Help 2027-01-20 to 2027-02-19 7.00 EUR", "Help 2027-01-20 to 2027-02-19 7.99 EUR", "Help 2027-01-20 to 2027-02-19 10.00 EUR")
	h.now = ymd(2027, 1, 10).Add(10 * time.Hour)
	h.run()
	h.want("not yet", h.newest(other), "Help 66.00 EUR")
	h.now = ymd(2027, 1, 17).Add(10 * time.Hour)
	h.run()
	h.want("the year, from the end of a month", h.newest(h.anna), "Help 2027-01-31 to 2028-01-30 50.00 EUR")
	h.want("two weeks before its day", h.newest(other), "Help 55.00 EUR")
	if len(h.wrote) != 0 {
		t.Errorf("they are reminded of what they know: %v", h.wrote)
	}
	for _, d := range []time.Time{ymd(2027, 2, 6), ymd(2027, 3, 6), ymd(2027, 4, 6)} {
		h.now = d.Add(10 * time.Hour)
		h.run()
	}
	if n := h.number(`SELECT count(*) FROM invoice_lines WHERE net = 84`); n != 2 { // 1.00 with its tax
		t.Errorf("what ends in March was billed %d times", n)
	}

	for what, x := range map[string]struct {
		b     sales.Brought
		words string
	}{
		"another currency":    {sales.Brought{Customer: h.anna, Product: small, Price: amount(100, "USD"), Period: period.Month, Next: ymd(2027, 1, 20)}, "nobody can owe in two currencies"},
		"no day":              {sales.Brought{Customer: h.anna, Product: small, Price: amount(100, "EUR"), Period: period.Month}, "nobody knows from when on"},
		"nobody":              {sales.Brought{Customer: uuid.New(), Product: small, Price: amount(100, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20)}, "no customer has this"},
		"no product":          {sales.Brought{Customer: h.anna, Product: uuid.New(), Price: amount(100, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20)}, "no product has this"},
		"a project of nobody": {sales.Brought{Customer: h.anna, Product: small, Project: &small, Price: amount(100, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20)}, "not about a project"},
	} {
		if _, err := h.brings(x.b); err == nil || !strings.Contains(err.Error(), x.words) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// TestBringReselling: whoever could host for others there can do so here.
func TestBringReselling(t *testing.T) {
	h := newHarness(t)
	product, _ := h.reselling("Studio", 10, 2380, true)
	if _, err := h.brings(sales.Brought{Customer: h.anna, Product: product, Price: amount(2000, "EUR"), Period: period.Month, Next: ymd(2027, 1, 20), From: "whmcs"}); err != nil {
		t.Fatal(err)
	}
	if got := h.stops(h.anna); got != "free" {
		t.Errorf("as a reseller, she is %s", got)
	}
}

// TestOpeningOfDomain: the next year of a domain was billed there, and is not paid. Its registrar renews it once it is.
func TestOpeningOfDomain(t *testing.T) {
	h := newHarness(t)
	_, year := h.product("domain", ".com", "year", 1190, 0)
	sub := uuid.MustParse(h.domain(h.anna, year, "tulips.com", ymd(2027, 1, 15)))
	h.exec(`UPDATE subscriptions SET billed_to = '2028-01-14', anchor = 15, fresh = false`)
	id := h.opens(h.anna, Opened{Number: "90", IssuedOn: ymd(2026, 12, 6), DueOn: ymd(2026, 12, 20), Open: amount(1500, "EUR"), Lines: []OpenedLine{{Text: "tulips.com", Weight: 1, Subscription: &sub, From: day2("2027-01-15"), To: day2("2028-01-14")}}})
	contract := func() db.ContractsOfDomainsRow {
		rows, err := h.st.Queries().ContractsOfDomains(h.ctx, db.ContractsOfDomainsParams{Today: h.now})
		if err != nil || len(rows) != 1 {
			t.Fatalf("%v, %v", rows, err)
		}
		return rows[0]
	}
	if c := contract(); c.Paid || c.BillNumber != "90" || c.Owes {
		t.Errorf("before it is paid: %+v", c)
	}
	h.pay(h.anna, 1500, id.String())
	if c := contract(); !c.Paid {
		t.Errorf("once it is paid: %+v", c)
	}
	// Something else that is late: this one is not renewed on trust.
	h.opens(h.anna, Opened{Number: "91", IssuedOn: ymd(2026, 12, 6), DueOn: ymd(2026, 12, 20), Open: amount(1500, "EUR")})
	if c := contract(); !c.Owes {
		t.Errorf("with another one that is late: %+v", c)
	}
}

// eitherWay are the queries about bills for which it does not matter whether another program wrote one, and those that are
// asked for one bill.
var eitherWay = strings.Fields(`
	BuysHere SellersOf InvoicesOwed CustomersOf LinesOfBills TaxesOfBills BooksOfLedger ListFraudWarnings InvoiceOfPayLink OddAttempts PaymentsToGiveBack ListDisputes OpenTaxReports ListTaxReportProblems
	CustomerOwes HighestInvoiceNumber InsertInvoice UpdateDraftInvoice IssueInvoice DeleteDraftInvoice GetInvoice LockInvoice ListInvoices CreditedOfInvoice CreditedTaxOfInvoice OpenInvoices OwedByCustomer DeleteDraftsOfCustomer
	GetPaper HasIssuedInvoices ForgetDays CurrenciesInUse BeginAnew ProjectsOfBills ResellersOfBills PaidBills PaidProjects MyData OwedForInvoices PaidForInvoices FirmsWith BuysFrom WaitingOrders ListOrders BillsToAskAbout
	WarningsThatNeed DisputesThatNeed`)

// TestQueriesKnowOpenings: each query about bills says whether it means what is open from another program as well. The tax office
// and the numbers must not have it, and whoever pays must.
func TestQueriesKnowOpenings(t *testing.T) {
	files, err := filepath.Glob("../store/queries/*.sql")
	if err != nil || len(files) < 20 {
		t.Fatalf("%d files: %v", len(files), err)
	}
	about, says := regexp.MustCompile(`\binvoices\b`), regexp.MustCompile(`kind (=|<>) '(invoice|credit_note|opening)'|CASE i\.kind WHEN 'invoice'.*\n(.*\n)*.*t\.kind IN \(`)
	seen := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // ours
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range strings.Split(string(b), "-- name: ")[1:] {
			name, rest, _ := strings.Cut(q, " ")
			if !about.MatchString(rest) {
				continue
			}
			if known := slices.Contains(eitherWay, name); known {
				seen[name] = true
			} else if !says.MatchString(rest) {
				t.Errorf("%s: %s reads bills, and does not say whether it means what is open from another program (kind 'opening')", filepath.Base(f), name)
			}
		}
	}
	for _, name := range eitherWay {
		if !seen[name] {
			t.Errorf("%s does not read bills any more", name)
		}
	}
}
