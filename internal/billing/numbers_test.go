// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
)

// nights lets the days pass until one, such as "2027-02-04". In the first hours of each, bills
// come and it is written down how it is.
func (h *harness) nights(until string) {
	h.t.Helper()
	for h.now.Format(time.DateOnly) < until {
		h.now = h.now.AddDate(0, 0, 1)
		h.run()
		h.ok("write down what comes in", h.s.each(h.ctx, h.s.markIncome))
	}
}

func (h *harness) numbers() *billingv1.ReadNumbersResponse {
	h.t.Helper()
	res, err := h.s.ReadNumbers(h.ctx, &billingv1.ReadNumbersRequest{})
	h.ok("read the numbers", err)
	return res
}

// euros is what a number of the numbers in euros says.
func (h *harness) euros() *billingv1.CurrencyNumbers {
	h.t.Helper()
	res := h.numbers()
	if len(res.GetCurrencies()) != 1 || res.GetCurrencies()[0].GetCurrency() != "EUR" {
		h.t.Fatalf("the currencies are %v", res.GetCurrencies())
	}
	return res.GetCurrencies()[0]
}

func cents(m *salesv1.Money) string {
	if m == nil {
		return "?"
	}
	return strings.TrimSuffix(amount(m.GetUnits(), m.GetCurrency()).String(), " "+m.GetCurrency())
}

// income is a line for each month of which something is known.
func income(c *billingv1.CurrencyNumbers) string {
	var out []string
	for _, m := range c.GetMonths() {
		if m.GetMonthly() == nil {
			continue
		}
		s := fmt.Sprintf("%s: %s from %d", m.GetMonth().AsTime().Format("2006-01"), cents(m.GetMonthly()), m.GetCustomers())
		if g := m.GetChange(); g != nil {
			for _, p := range []struct {
				word string
				of   *salesv1.Money
				n    uint32
			}{{"new", g.GetFromNew(), g.GetCustomersNew()}, {"back", g.GetFromBack(), g.GetCustomersBack()}, {"more", g.GetFromMore(), 0}, {"less", g.GetFromLess(), 0}, {"left", g.GetFromLeft(), g.GetCustomersLeft()}} {
				if p.of.GetUnits() != 0 || p.n != 0 {
					s += fmt.Sprintf(", %s %s", p.word, cents(p.of))
					if p.n > 0 {
						s += fmt.Sprintf(" (%d)", p.n)
					}
				}
			}
			s += fmt.Sprintf(", before %d", g.GetCustomersBefore())
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func ways(c *billingv1.CurrencyNumbers) string {
	var out []string
	for _, l := range c.GetLost() {
		out = append(out, fmt.Sprintf("%s %d %s", strings.TrimPrefix(l.GetWay().String(), "LEAVING_WAY_"), l.GetCustomers(), cents(l.GetMonthly())))
	}
	return strings.Join(out, ", ")
}

func (h *harness) same2(what, got, want string) {
	h.t.Helper()
	if got != want {
		h.t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
	}
}

// endedBy looks how it is written down that contracts ended, each of them in the same way.
func (h *harness) endedBy(how string) {
	h.t.Helper()
	got := h.text(`SELECT coalesce(string_agg(DISTINCT coalesce(e.how, 'unknown'), ' '), 'none') FROM subscriptions s LEFT JOIN income_ends e ON e.subscription_id = s.id AND e.customer_id = s.customer_id WHERE s.ended_at IS NOT NULL`)
	if got != how {
		h.t.Errorf("contracts ended by %q, want %q", got, how)
	}
}

// TestNumbers goes through half a year of a small host.
func TestNumbers(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1190, 500)
	large, year := h.product("hosting", "Large", "year", 23800, 0)
	quarter := h.price(small, "quarter", 3213)
	once, paid := h.product("other", "Move", "once", 9900, 0)
	bert, cleo, dora := h.customer("Berts Bikes"), h.customer("Cleos Cafe"), h.customer("Doras Den")

	empty := h.numbers()
	if len(empty.GetCurrencies()) != 0 || empty.GetKnownSince() != nil {
		t.Errorf("without customers, the numbers are %v", empty)
	}

	anna := h.give(h.anna, small, month, "")
	h.give(h.anna, once, paid, "")
	bertHas := h.give(bert, large, year, "")
	c := h.euros()
	h.same2("on the first day", income(c), "2027-01: 26.67 from 2") // 10.00, and 200.00 a year
	if since := h.numbers().GetKnownSince(); since != nil {
		t.Errorf("it is known since %v", since)
	}
	h.nights("2027-02-10")
	h.give(cleo, small, quarter, "")
	h.same2("in February", income(h.euros()), "2027-01: 26.67 from 2\n2027-02: 35.67 from 3, new 9.00 (1), before 2")

	// Anna leaves at the end of a period, and says why.
	mine := h.owner("Anna Example")
	last := h.leaves(mine, h.anna, anna)
	h.same2("Anna's last day", last.Format(time.DateOnly), "2027-03-03")
	_, err := h.s.SayWhyItEnds(mine, &billingv1.SayWhyItEndsRequest{CustomerId: h.anna.String(), SubscriptionId: anna, Words: "  Too much for one page.  "})
	h.ok("say why", err)
	c = h.euros()
	h.same2("of which ends", cents(c.GetEnding()), "10.00")
	var brings []string
	for _, p := range c.GetProducts() {
		brings = append(brings, fmt.Sprintf("%s %d of %d end, %s", p.GetName(), p.GetEnding(), p.GetTimes(), cents(p.GetMonthly())))
	}
	h.same2("what each brings", strings.Join(brings, ", "), "Small 1 of 2 end, 19.00, Large 0 of 1 end, 16.67")
	h.nights("2027-03-03")
	h.same2("on Anna's last day", income(h.euros()), "2027-01: 26.67 from 2\n2027-02: 35.67 from 3, new 9.00 (1), before 2\n2027-03: 35.67 from 3, before 3")
	h.nights("2027-03-04")
	c = h.euros()
	h.same2("the day after", income(c), "2027-01: 26.67 from 2\n2027-02: 35.67 from 3, new 9.00 (1), before 2\n2027-03: 25.67 from 2, left -10.00 (1), before 3")
	h.same2("how she left", ways(c), "CANCELLED 1 10.00")
	words := h.numbers().GetWords()
	if len(words) != 1 || words[0].GetWords() != "Too much for one page." || words[0].GetCustomerName() != "Annas Bakery" || words[0].GetProduct() != "Small" || words[0].GetCustomerId() != h.anna.String() {
		t.Errorf("the words are %v", words)
	}

	// Bert takes less, for a month each. Dora begins and is thrown out. Anna comes back.
	h.nights("2027-04-12")
	_, err = h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: bert.String(), SubscriptionId: bertHas})
	h.ok("end Bert's", err)
	h.give(bert, small, month, "")
	doras := h.give(dora, small, month, "")
	h.give(h.anna, small, month, "")
	h.nights("2027-05-03")
	h.same2("in April and May", income(h.euros()), "2027-01: 26.67 from 2\n2027-02: 35.67 from 3, new 9.00 (1), before 2\n2027-03: 25.67 from 2, left -10.00 (1), before 3\n"+
		"2027-04: 39.00 from 4, new 10.00 (1), back 10.00 (1), less -6.67, before 2\n2027-05: 39.00 from 4, before 4")
	_, err = h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: dora.String(), SubscriptionId: doras})
	h.ok("end Dora's", err)
	c = h.euros()
	h.same2("how they left", ways(c), "CANCELLED 1 10.00, HOST 1 10.00")
	var products []string
	for _, p := range c.GetProducts() {
		products = append(products, fmt.Sprintf("%d %s %s", p.GetTimes(), p.GetName(), cents(p.GetMonthly())))
	}
	h.same2("by product", strings.Join(products, ", "), "3 Small 29.00")

	// Anna came back and left once more. How she left in March does not change by that.
	_, ids := h.living(h.anna)
	_, err = h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: h.anna.String(), SubscriptionId: ids[len(ids)-1]})
	h.ok("end Anna's", err)
	h.same2("how they left once more", ways(h.euros()), "HOST 2 20.00, CANCELLED 1 10.00")

	// A year on, the twelve months are others, and what is known of the time before still counts.
	h.nights("2028-06-02")
	c = h.euros()
	if got := c.GetMonths(); len(got) != 12 || got[0].GetMonth().AsTime() != ymd(2027, 7, 1) || got[11].GetMonth().AsTime() != ymd(2028, 6, 1) || got[0].GetChange() == nil {
		t.Errorf("a year later the months are %v", got)
	}
	h.same2("how they left a year later", ways(c), "")
	h.give(dora, small, month, "") // she had something before all of these months
	if got := h.euros().GetMonths()[11].GetChange(); got.GetCustomersBack() != 1 || got.GetCustomersNew() != 0 || got.GetFromBack().GetUnits() != 1000 {
		t.Errorf("Dora is back, and it changed by %v", got)
	}
	if n := h.numbers(); n.GetKnownSince().AsTime() != ymd(2027, 1, 1) || len(n.GetWords()) != 0 {
		t.Errorf("it is known since %v, and the words are %v", n.GetKnownSince(), n.GetWords())
	}
}

// TestMonthly: what each customer pays a month is as the last night wrote it down, with what came and went since.
func TestMonthly(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1190, 500)
	large, year := h.product("hosting", "Large", "year", 23800, 0)
	once, paid := h.product("other", "Move", "once", 9900, 0)
	bert, cleo := h.customer("Berts Bikes"), h.customer("Cleos Cafe")
	firms := []uuid.UUID{h.one(`SELECT id FROM sellers`)}
	monthly := func() string {
		t.Helper()
		all, err := h.s.Monthly(h.ctx, h.st.Queries(), firms)
		h.ok("read what they pay", err)
		var out []string
		for name, id := range map[string]uuid.UUID{"Anna": h.anna, "Bert": bert, "Cleo": cleo} {
			for _, m := range all[id] {
				out = append(out, name+" "+cents(m))
			}
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	h.same2("before anybody has something", monthly(), "")
	annas := h.give(h.anna, small, month, "")
	h.give(h.anna, small, month, "")
	h.give(h.anna, once, paid, "")
	h.same2("on the first day, before any night", monthly(), "Anna 20.00")
	h.nights("2027-01-06")
	h.same2("as the night wrote it down", monthly(), "Anna 20.00")
	h.now = h.now.Add(time.Hour)
	h.give(bert, large, year, "")
	h.give(cleo, once, paid, "")
	h.same2("with what came since", monthly(), "Anna 20.00, Bert 16.67")
	_, err := h.s.EndSubscription(h.ctx, &billingv1.EndSubscriptionRequest{CustomerId: h.anna.String(), SubscriptionId: annas})
	h.ok("end one of Anna's", err)
	h.same2("without what has ended since", monthly(), "Anna 10.00, Bert 16.67")
	h.nights("2027-01-08")
	h.same2("two nights later", monthly(), "Anna 10.00, Bert 16.67")
	h.same2("and together", cents(h.euros().GetMonthly()), "26.67")
	if all, err := h.s.Monthly(h.ctx, h.st.Queries(), nil); err != nil || len(all) != 0 {
		t.Errorf("of no firm: %v, %v", all, err)
	}
}

// TestNumbersOfMoney is about bills, payments and what is late.
func TestNumbersOfMoney(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1190, 0)
	h.give(h.anna, small, month, "")
	h.run()
	h.pay(h.anna, 1190, "")
	h.nights("2027-05-20") // the bills of 4 February, March, April and May stay open
	c := h.euros()
	var months, owed []string
	for _, m := range c.GetMonths()[7:] {
		months = append(months, fmt.Sprintf("%s billed %s, credited %s, received %s, returned %s, fees %s", m.GetMonth().AsTime().Format("2006-01"), cents(m.GetBilled()), cents(m.GetCredited()), cents(m.GetReceived()), cents(m.GetReturned()), cents(m.GetFees())))
	}
	h.same2("the money", strings.Join(months, "\n"), "2027-01 billed 10.00, credited 0.00, received 11.90, returned 0.00, fees 0.00\n2027-02 billed 10.00, credited 0.00, received 0.00, returned 0.00, fees 0.00\n"+
		"2027-03 billed 10.00, credited 0.00, received 0.00, returned 0.00, fees 0.00\n2027-04 billed 10.00, credited 0.00, received 0.00, returned 0.00, fees 0.00\n2027-05 billed 10.00, credited 0.00, received 0.00, returned 0.00, fees 0.00")
	for _, o := range c.GetOwed() {
		owed = append(owed, fmt.Sprintf("from %d: %d of %d, %s", o.GetLateFrom(), o.GetBills(), o.GetCustomers(), cents(o.GetOwed())))
	}
	// They are due 14 days after they come: on 18 February, 18 March, 18 April and 18 May.
	h.same2("what is late", strings.Join(owed, "\n"), "from 1: 1 of 1, 11.90\nfrom 31: 1 of 1, 11.90\nfrom 61: 1 of 1, 11.90\nfrom 91: 1 of 1, 11.90")
}

// TestNumbersWithStripe: a payout is no money that came in, and a fee is none that went back.
func TestNumbersWithStripe(t *testing.T) {
	h, bill, _ := online(t)
	h.paysOnline(h.anna, bill, goodCard)
	_, err := h.credit(h.anna, bill.GetInvoice().GetId(), &billingv1.CreditLine{Line: 1, Amount: eur(700)})
	h.ok("take a part of the bill back", err)
	_, err = h.giveBack(h.anna, h.giveBacks(h.anna)[0].GetId(), 500, uuid.NewString())
	h.ok("give some of it back", err)
	h.now = h.now.AddDate(0, 0, 1)
	h.hour()
	h.stripe.Payout()
	h.hour()
	if h.has("bank") == 0 || h.has("fees") != cardFee {
		t.Fatalf("%d are in the bank, and the fees are %d", h.has("bank"), h.has("fees"))
	}
	m, b := h.euros().GetMonths()[11], bill.GetInvoice()
	h.same2("with Stripe", fmt.Sprintf("billed %s, credited %s, received %s, returned %s, fees %s", cents(m.GetBilled()), cents(m.GetCredited()), cents(m.GetReceived()), cents(m.GetReturned()), cents(m.GetFees())),
		fmt.Sprintf("billed %s, credited 5.88, received 11.90, returned 5.00, fees 0.43", cents(b.GetNet())))
}

// TestNumbersToCome is about the bills of the next year.
func TestNumbersToCome(t *testing.T) {
	h := newHarness(t) // it is 4 January 2027
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1190, 0)
	h.price(small, "year", 11900)
	large, year := h.product("hosting", "Large", "year", 23800, 0)
	h.voucher(half(2))
	annas := h.giveWith("half", small, month, "")
	bert := h.customer("Berts Bikes")
	h.give(bert, large, year, "")
	come := func() string {
		var out []string
		for _, m := range h.euros().GetToCome() {
			out = append(out, m.GetMonth().AsTime().Format("01")+" "+cents(m.GetNet()))
		}
		return strings.Join(out, ", ")
	}
	h.run()
	h.same2("what comes", come(), "01 0.00, 02 5.00, 03 10.00, 04 10.00, 05 10.00, 06 10.00, 07 10.00, 08 10.00, 09 10.00, 10 10.00, 11 10.00, 12 10.00")
	h.same2("what comes in with a voucher", cents(h.euros().GetMonthly()), "21.67")
	h.nights("2027-03-06")
	h.same2("what comes in after the voucher", cents(h.euros().GetMonthly()), "26.67")
	h.same2("in March", come(), "03 0.00, 04 10.00, 05 10.00, 06 10.00, 07 10.00, 08 10.00, 09 10.00, 10 10.00, 11 10.00, 12 10.00, 01 210.00, 02 10.00")
	// A larger plan is there at once, and a smaller one from the next period on. That is no end.
	larger := h.price(large, "month", 3570)
	_, err := h.changes(h.ctx, h.anna, annas, larger, false)
	h.ok("change to the larger plan", err)
	h.same2("with the larger plan", cents(h.euros().GetMonthly()), "46.67")
	_, ids := h.living(h.anna)
	_, err = h.changes(h.ctx, h.anna, ids[0], month, false)
	h.ok("change to the smaller plan", err)
	h.same2("with a smaller plan to come", come(), "03 0.00, 04 10.00, 05 10.00, 06 10.00, 07 10.00, 08 10.00, 09 10.00, 10 10.00, 11 10.00, 12 10.00, 01 210.00, 02 10.00")
	// Its first bill comes on the day on which it begins, and the others two weeks ahead.
	h.automatic(14)
	h.same2("two weeks ahead", come(), "03 0.00, 04 20.00, 05 10.00, 06 10.00, 07 10.00, 08 10.00, 09 10.00, 10 10.00, 11 10.00, 12 210.00, 01 10.00, 02 10.00")
	c := h.euros()
	h.same2("what ends with a smaller plan to come", cents(c.GetEnding())+" of "+cents(c.GetMonthly()), "0.00 of 46.67")
}

// TestNumbersUnpaid is about somebody who does not pay, until it ends.
func TestNumbersUnpaid(t *testing.T) {
	h := newHarness(t)
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1190, 0)
	project := h.project("bakery", h.anna, h.give(h.anna, small, month, ""))
	h.run()
	h.exec(`INSERT INTO suspensions (account_id, kind, reason, at) VALUES ($1, 'unpaid', 'x', now())`, project)
	c := h.euros()
	h.same2("not paid", cents(c.GetUnpaid())+" of "+cents(c.GetMonthly()), "10.00 of 10.00")
	for _, m := range c.GetToCome() {
		if m.GetNet().GetUnits() != 0 {
			t.Errorf("from somebody who does not pay, %s are to come", cents(m.GetNet()))
		}
	}
}

func TestSayWhyItEnds(t *testing.T) {
	h := newHarness(t)
	h.automatic(0)
	small, month := h.product("hosting", "Small", "month", 1190, 0)
	sub := h.give(h.anna, small, month, "")
	h.run()
	say := func(customer uuid.UUID, words string) error {
		_, err := h.s.SayWhyItEnds(h.ctx, &billingv1.SayWhyItEndsRequest{CustomerId: customer.String(), SubscriptionId: sub, Words: words})
		return err
	}
	h.code("before it ends", say(h.anna, "x"), connect.CodeFailedPrecondition, "does not end")
	h.leaves(h.ctx, h.anna, sub)
	h.code("another customer's", say(h.customer("Berts Bikes"), "x"), connect.CodeFailedPrecondition, "does not end")
	h.code("a book", say(h.anna, strings.Repeat("ä", 1001)), connect.CodeInvalidArgument, "1,000")
	h.ok("a page", say(h.anna, strings.Repeat("ä", 1000)))
	_, err := h.s.TakeBackEnding(h.ctx, &billingv1.TakeBackEndingRequest{CustomerId: h.anna.String(), SubscriptionId: sub})
	h.ok("take it back", err)
	if n := h.number(`SELECT count(*) FROM subscriptions WHERE ending_why <> ''`); n != 0 {
		t.Error("the words stayed when the ending was taken back")
	}
}

// TestLastNight is about what stays of a month.
func TestLastNight(t *testing.T) {
	h := newHarness(t)
	small, month := h.product("hosting", "Small", "month", 1190, 0)
	h.give(h.anna, small, month, "")
	mark := func(on time.Time) string {
		h.now = on
		h.ok("write it down", h.s.each(h.ctx, h.s.markIncome))
		return h.text(`SELECT coalesce(string_agg(to_char(m.month, 'YYYY-MM') || ' ' || (SELECT count(*) FROM income_marks x WHERE x.month = m.month), ', ' ORDER BY m.month), '') FROM income_months m`)
	}
	h.same2("in January", mark(ymd(2027, 1, 31).Add(3*time.Hour)), "2027-01 1")
	h.give(h.customer("Berts Bikes"), small, month, "")
	h.same2("once more on that day", mark(ymd(2027, 1, 31).Add(9*time.Hour)), "2027-01 1")
	h.same2("in the night to February", mark(ymd(2027, 2, 1).Add(3*time.Hour)), "2027-01 2")
	h.give(h.customer("Cleos Cafe"), small, month, "")
	h.same2("in February", mark(ymd(2027, 2, 2).Add(3*time.Hour)), "2027-01 2, 2027-02 3")
	// The server was off for a while. In Berlin, it is April already.
	h.same2("in the night to April", mark(time.Date(2027, 3, 31, 22, 30, 0, 0, time.UTC)), "2027-01 2, 2027-02 3, 2027-03 3")
	if h.numbers().GetCurrencies()[0].GetMonths()[11].GetMonth().AsTime() != ymd(2027, 4, 1) {
		t.Error("this month is not April")
	}
}

func TestSpread(t *testing.T) {
	for _, p := range []period.Period{period.Month, period.Quarter, period.HalfYear, period.Year, period.TwoYears, period.ThreeYears} {
		if p.Months() == 0 || spread%p.Months() != 0 {
			t.Errorf("%s does not go into %d months", p, spread)
		}
	}
	for six, want := range map[int64]int64{0: 0, 35: 0, 36: 1, 71: 1, 72: 1, 107: 1, 108: 2, -35: 0, -36: -1, -108: -2} {
		if got := monthly(six); got != want {
			t.Errorf("%d in six years are %d a month, want %d", six, got, want)
		}
	}
}

// TestParts looks whether what people read adds up, and whether each number is right to the cent.
func TestParts(t *testing.T) {
	r := rand.New(rand.NewPCG(14, 58)) //nolint:gosec // a test
	for range 20000 {
		six := make([]int64, 1+r.IntN(6))
		var before, now int64
		before = r.Int64N(100000)
		now = before
		for i := range six {
			six[i] = r.Int64N(4001) - 2000
			if r.IntN(3) == 0 {
				six[i] = 0
			}
			now += six[i]
		}
		if now < 0 {
			continue
		}
		total := monthly(now) - monthly(before)
		got := parts(total, six)
		var sum int64
		for i, n := range got {
			sum += n
			if d := n*spread - six[i]; d >= 2*spread || d <= -2*spread {
				t.Fatalf("of %v, %d became %d", six, six[i], n)
			}
			if six[i] == 0 && n != 0 {
				t.Fatalf("of %v, nothing became %d", six, n)
			}
		}
		if sum != total {
			t.Fatalf("the parts of %d are %v from %v", total, got, six)
		}
	}
}

func TestCompare(t *testing.T) {
	a, b, c, d, e := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	m := compare(map[uuid.UUID]int64{a: 5, b: 5, c: 5}, map[uuid.UUID]int64{a: 7, b: 2, d: 11, e: 13}, map[uuid.UUID]bool{a: true, e: true})
	if m.more != 2 || m.less != -3 || m.fresh != 11 || m.back != 13 || m.left != -5 || m.freshCount != 1 || m.backCount != 1 || m.leftCount != 1 || m.hadThem != 3 || !slices.Equal(m.gone, []uuid.UUID{c}) {
		t.Errorf("it changed by %+v", m)
	}
}
