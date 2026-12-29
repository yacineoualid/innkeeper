// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/ledger/ledgertest"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

// brokeLater is a card that a bank lets somebody keep, and that never pays.
const brokeLater = "4000000000000341"

// year is a made-up host whose customers do by chance what customers do: order, pay or not, take
// something larger, leave, come back, want their money back, or have a stolen card.
type year struct {
	*openShop
	r      *rand.Rand
	world  *registrartest.World
	guests []*guest
	names  int
	// happened is what they did, for whoever has to find out why something does not add up.
	happened []string
	disputes map[string]time.Time
	debits   map[string]time.Time
	// said is what the numbers said of the months that are over.
	said map[string]string
	// blue is a second brand, at whose address half of them order (ADR-0067), and letters how many
	// went out in its name.
	blue    brands.Brand
	letters int
}

type guest struct {
	name string
	id   string
	ctx  context.Context //nolint:containedctx // for the calls of a test
	// honest ones pay by transfer what their card did not.
	honest bool
	// at is the brand at whose address they are.
	at brands.Brand
}

func newYear(t *testing.T, seed uint64) *year {
	t.Helper()
	y := &year{openShop: newShop(t), r: rand.New(rand.NewPCG(seed, 58)), disputes: map[string]time.Time{}, debits: map[string]time.Time{}, said: map[string]string{}} //nolint:gosec // a test
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("what happened, with the seed %d:\n%s", seed, strings.Join(y.happened[max(len(y.happened)-60, 0):], "\n")+"\n"+y.logged.String())
		}
	})
	withHost(y.openShop)
	y.world, _ = withDomains(y.openShop)
	y.world.SetBalance(10_000_000)
	y.valid = true
	y.sells("DE", func(s *salesv1.Seller) { s.TradeName = "Red Hosting" })
	y.blue = brands.Brand{Name: "Blue", URL: "https://panel.blue.example", Host: "panel.blue.example", Email: "hello@blue.example", ShopOpen: true}
	y.blue.ID = y.one(`INSERT INTO brands (seller_id, name, host, email, shop_open, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), $1, $2, $3, true, now(), now()) RETURNING id`, y.blue.Name, y.blue.Host, y.blue.Email)
	y.sees = y.reads
	_, err := y.billing.SaveLateRules(y.ctx, &billingv1.SaveLateRulesRequest{Rules: &billingv1.LateRules{On: true, FirstLetterDays: 3, SuspendDays: 14, EndDays: 45}})
	y.ok("have letters go out", err)
	_, err = y.billing.SaveRemoval(y.ctx, &billingv1.SaveRemovalRequest{Remove: true, RemoveDays: 30})
	y.ok("have projects removed", err)
	_, err = y.sales.CreateVoucher(y.ctx, &salesv1.CreateVoucherRequest{Voucher: &salesv1.Voucher{Code: "welcome", Kind: salesv1.VoucherKind_VOUCHER_KIND_PERCENT, Percent: 5000, Periods: 3}})
	y.ok("make a voucher", err)
	return y
}

// reads is what somebody sees who gets an email. Whoever is with one brand reads nothing of another.
func (y *year) reads(brand uuid.UUID, m mailer.Email) {
	theirs, other := []string{"Red Hosting", "hello@example.com"}, []string{"Blue", "blue.example"}
	if strings.HasPrefix(m.To, "blue") {
		theirs, other = []string{"Blue", "hello@blue.example"}, []string{"Red Hosting", "hello@example.com"}
		if len(m.Files) == 0 {
			// Who sells is on the bill, and is whom a bank asks for.
			other = append(other, "Ada Hosting")
		}
		y.letters++
	}
	if want := strings.HasPrefix(m.To, "blue"); want != (brand == y.blue.ID) {
		y.t.Errorf("an email to %s is one of the brand %s: %s", m.To, brand, m.Subject)
	}
	if m.From != theirs[0] || m.ReplyTo != theirs[1] {
		y.t.Errorf("%s hears from %q, and answers go to %q: %s", m.To, m.From, m.ReplyTo, m.Subject)
	}
	for _, w := range other {
		if strings.Contains(m.Subject+"\n"+m.Text, w) {
			y.t.Errorf("%s reads %q:\n%s\n\n%s", m.To, w, m.Subject, m.Text)
		}
	}
}

func (y *year) says(format string, args ...any) {
	y.happened = append(y.happened, y.now.Format("2006-01-02 ")+fmt.Sprintf(format, args...))
}

// chance is true so many times in a hundred.
func (y *year) chance(percent int) bool { return y.r.IntN(100) < percent }

// may is for what is not always possible. If it is not, there is a reason for people to read.
func (y *year) may(what string, err error) bool {
	y.t.Helper()
	if err == nil {
		y.says("%s", what)
		return true
	}
	switch connect.CodeOf(err) {
	case connect.CodeFailedPrecondition, connect.CodeNotFound, connect.CodeInvalidArgument, connect.CodeAlreadyExists, connect.CodeResourceExhausted:
		y.says("%s: no, %v", what, err)
	default:
		y.t.Fatalf("%s: %v", what, err)
	}
	return false
}

// arrives has somebody new order something, and pay it or not.
func (y *year) arrives() {
	y.t.Helper()
	y.names++
	g := &guest{name: "Guest" + strconv.Itoa(y.names), honest: y.chance(70)}
	if y.chance(50) {
		g.name, g.at = "Blue"+strconv.Itoa(y.names), y.blue
	}
	y.at = g.at
	b := anna()
	b.Name, b.Email = g.name, strings.ToLower(g.name)+"@example.com"
	switch {
	case y.chance(12):
		b.Address = &salesv1.PostalAddress{Lines: []string{"Rue du Four 1"}, Postcode: "75006", City: "Paris", Country: "FR"}
	case y.chance(12):
		b.Firm, b.TaxNumber, b.Address = true, fmt.Sprintf("NL%09dB01", y.names), &salesv1.PostalAddress{Lines: []string{"Broodstraat 1"}, Postcode: "1011", City: "Amsterdam", Country: "NL"}
	}
	voucher, language, price := "", []string{"en", "de"}[y.r.IntN(2)], y.small
	if y.chance(25) {
		voucher = "welcome"
	}
	var p *shopv1.PlaceOrderRequest
	what := "hosting"
	if y.chance(30) {
		what = "hosting and " + strings.ToLower(g.name) + ".de"
		p, _ = y.asksFor(strings.ToLower(g.name)+".de", voucher, language, b)
	} else {
		if y.chance(30) {
			price, what = y.yearly, "hosting for a year"
		}
		p = order(y.ask(price, voucher, language, b))
	}
	p.Begins = empty
	card := goodCard
	switch n := y.r.IntN(100); {
	case n < 12:
		card, p.Transfer, p.KeepText = "", true, ""
	case n < 24:
		card = goodDebit
	case n < 30:
		card = emptyCard
	case n < 36:
		card = "nothing"
	}
	res, err := y.s.PlaceOrder(y.stranger(), p)
	y.ok("order", err)
	token := res.GetToken()
	y.says("%s from %s orders %s with %q, paying with %q", g.name, b.GetAddress().GetCountry(), what, voucher, card)
	switch card {
	case "":
		if y.chance(75) {
			y.transfers(y.row(token).CustomerID.String(), y.owed(token))
		}
	case "nothing":
		return
	default:
		if err := y.stripe.Pay(*y.row(token).PaymentID, card, true); (err != nil) != (card == emptyCard) {
			y.t.Fatalf("pay with %s: %v", card, err)
		}
		if card == goodDebit {
			y.debits[*y.row(token).PaymentID] = y.now.AddDate(0, 0, 3+y.r.IntN(6))
		}
		y.finish(token)
	}
	y.ok("look after the orders", y.s.Tend(y.t.Context()))
	switch o := y.row(token); o.State {
	case orderReview:
		if y.chance(70) {
			_, err := y.s.AcceptOrder(y.ctx, &shopv1.AcceptOrderRequest{Id: o.ID.String()})
			y.may("accept the order of "+g.name, err)
		} else {
			_, err := y.s.RefuseOrder(y.ctx, &shopv1.RefuseOrderRequest{Id: o.ID.String(), Reason: "Strange."})
			y.may("refuse the order of "+g.name, err)
			return
		}
	case orderAccepted, orderWaiting, orderMoving:
	default:
		return
	}
	y.ok("make the site", y.s.MakeSites(y.t.Context()))
	g.ctx, g.id = y.owner(token, b.GetEmail())
	g.ctx = brands.With(g.ctx, g.at)
	y.guests = append(y.guests, g)
}

// transfers writes down what somebody sent to the bank.
func (y *year) transfers(customer string, n int64) {
	y.t.Helper()
	if n <= 0 {
		return
	}
	_, err := y.billing.RecordPayment(y.ctx, &billingv1.RecordPaymentRequest{CustomerId: customer, Amount: euros(n), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: uuid.NewString()})
	y.ok("write a transfer down", err)
	y.says("a transfer of %d from %s", n, customer)
}

func (y *year) owes(customer string) int64 {
	y.t.Helper()
	return y.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE customer_id = $1 AND account = 'receivable'`, uuid.MustParse(customer))
}

// something of what a guest has, or nothing.
func (y *year) something(g *guest) string {
	y.t.Helper()
	res, err := y.sales.ListSubscriptions(y.ctx, &salesv1.ListSubscriptionsRequest{CustomerId: g.id})
	y.ok("list what they have", err)
	var ids []string
	for _, s := range res.GetSubscriptions() {
		if s.GetEndedAt() == nil {
			ids = append(ids, s.GetId())
		}
	}
	if len(ids) == 0 {
		return ""
	}
	return ids[y.r.IntN(len(ids))]
}

// does has a guest do something.
func (y *year) does(g *guest) {
	y.t.Helper()
	sub := y.something(g)
	who := func(what string) string { return g.name + " " + what }
	switch n := y.r.IntN(100); {
	case n < 10:
		_, err := y.billing.PlanEnding(g.ctx, &billingv1.PlanEndingRequest{CustomerId: g.id, SubscriptionId: sub})
		if y.may(who("cancels something"), err) && y.chance(30) {
			_, err := y.billing.SayWhyItEnds(g.ctx, &billingv1.SayWhyItEndsRequest{CustomerId: g.id, SubscriptionId: sub, Words: "Too dear."})
			y.may(who("says why"), err)
		}
	case n < 16:
		_, err := y.billing.TakeBackEnding(g.ctx, &billingv1.TakeBackEndingRequest{CustomerId: g.id, SubscriptionId: sub})
		y.may(who("stays after all"), err)
	case n < 32:
		_, err := y.billing.ChangeSubscription(g.ctx, &billingv1.ChangeSubscriptionRequest{CustomerId: g.id, SubscriptionId: sub, PriceId: []string{y.small, y.yearly}[y.r.IntN(2)]})
		y.may(who("wants another period"), err)
	case n < 42:
		q, err := y.s.QuoteAgain(g.ctx, &shopv1.QuoteAgainRequest{CustomerId: g.id, PriceId: y.small})
		if !y.may(who("looks at what one more costs"), err) {
			return
		}
		_, err = y.s.OrderAgain(g.ctx, &shopv1.OrderAgainRequest{CustomerId: g.id, Key: uuid.NewString(), PriceId: y.small, Gross: q.GetQuote().GetGross(), Facts: q.GetQuote().GetFacts(), Consents: q.GetQuote().GetConsents(), Begins: empty})
		y.may(who("orders one more"), err)
	case n < 50:
		name := fmt.Sprintf("%s-%d.com", strings.ToLower(g.name), y.r.IntN(1000))
		found := y.finds(g.ctx, g.id, name).GetDomains()
		i := slices.IndexFunc(found, func(d *shopv1.FoundDomain) bool { return d.GetName() == name })
		wish := &shopv1.DomainWish{Name: name}
		q, err := y.s.QuoteAgain(g.ctx, &shopv1.QuoteAgainRequest{CustomerId: g.id, PriceId: found[i].GetPriceId(), Wish: wish})
		if !y.may(who("looks at "+name), err) {
			return
		}
		wish.Holder, wish.NameServers = holder(), []string{"ns1.x.example", "ns2.x.example"}
		_, err = y.s.OrderAgain(g.ctx, &shopv1.OrderAgainRequest{CustomerId: g.id, Key: uuid.NewString(), PriceId: found[i].GetPriceId(), Gross: q.GetQuote().GetGross(), Facts: q.GetQuote().GetFacts(), Consents: q.GetQuote().GetConsents(), Wish: wish})
		y.may(who("orders "+name), err)
	case n < 58:
		_, err := y.billing.WithdrawFrom(g.ctx, &billingv1.WithdrawFromRequest{CustomerId: g.id, SubscriptionId: sub})
		y.may(who("withdraws"), err)
	case n < 70:
		y.keeps(g, brokeLater)
	case n < 78:
		y.keeps(g, goodCard)
	case n < 82:
		_, err := y.billing.EndSubscription(y.ctx, &billingv1.EndSubscriptionRequest{CustomerId: g.id, SubscriptionId: sub, KeepProject: y.chance(20), KeepMoney: y.chance(20)})
		y.may("the staff end something of "+g.name, err)
	case n < 88:
		y.gets(g)
	case n < 92:
		y.transfers(g.id, 1+y.r.Int64N(2000)) // more than they owe, or less
	case n < 95:
		y.mistake(g)
	case n < 98:
		y.disputed(g)
	default:
		y.stolen(g)
	}
}

// keeps has a guest enter another card for the next bills.
func (y *year) keeps(g *guest, card string) {
	y.t.Helper()
	r, err := y.billing.AddWay(g.ctx, &billingv1.AddWayRequest{CustomerId: g.id})
	if !y.may(g.name+" wants to enter another card", err) {
		return
	}
	token, there := strings.CutPrefix(r.GetUrl(), cmp.Or(g.at.URL, "https://panel.example.com")+"/pay/")
	if !there {
		y.t.Errorf("%s pays at %s", g.name, r.GetUrl())
	}
	p, err := y.billing.ReadPayPage(g.ctx, &billingv1.ReadPayPageRequest{Token: token})
	y.ok("read the page for paying", err)
	_, err = y.billing.StartPaying(g.ctx, &billingv1.StartPayingRequest{Token: token, Keep: true, KeepText: p.GetKeepText()})
	if !y.may(g.name+" begins to enter it", err) {
		return
	}
	all := y.stripe.Setups()
	y.ok("enter it", y.stripe.SetUp(all[len(all)-1], card, true))
	_, err = y.billing.FinishPaying(g.ctx, &billingv1.FinishPayingRequest{Token: token})
	y.ok("keep it", err)
	y.says("%s keeps the card %s", g.name, card)
}

// gets has the staff take a part of a bill back, and send some of what a guest has with them.
func (y *year) gets(g *guest) {
	y.t.Helper()
	all, err := y.billing.ListInvoices(y.ctx, &billingv1.ListInvoicesRequest{CustomerId: g.id})
	y.ok("list the bills", err)
	bills := slices.DeleteFunc(all.GetInvoices(), func(i *billingv1.Invoice) bool {
		return i.GetNumber() == "" || i.GetKind() != billingv1.InvoiceKind_INVOICE_KIND_INVOICE || i.GetGross().GetUnits() == 0
	})
	if len(bills) == 0 {
		return
	}
	i := bills[y.r.IntN(len(bills))]
	_, err = y.billing.CreditInvoice(y.ctx, &billingv1.CreditInvoiceRequest{CustomerId: g.id, InvoiceId: i.GetId(), Reason: "Sorry.", Lines: []*billingv1.CreditLine{{Line: 1, Amount: euros(1 + y.r.Int64N(i.GetGross().GetUnits()))}}})
	y.may("the staff take a part of "+i.GetNumber()+" of "+g.name+" back", err)
	res, err := y.billing.ListGiveBacks(y.ctx, &billingv1.ListGiveBacksRequest{CustomerId: g.id})
	y.ok("list what can go back", err)
	for _, p := range res.GetPayments() {
		if has := y.hasWithUs(g); has > 0 && p.GetLeft().GetUnits() > 0 {
			_, err := y.billing.GiveBack(y.ctx, &billingv1.GiveBackRequest{CustomerId: g.id, PaymentId: p.GetId(), Amount: euros(1 + y.r.Int64N(min(has, p.GetLeft().GetUnits()))), Key: uuid.NewString()})
			y.may("the staff send money back to "+g.name, err)
			return
		}
	}
	if has := y.hasWithUs(g); has > 0 {
		_, err := y.billing.RecordRefund(y.ctx, &billingv1.RecordRefundRequest{CustomerId: g.id, Amount: euros(1 + y.r.Int64N(has)), Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, Key: uuid.NewString()})
		y.may("the staff pay out to "+g.name, err)
	}
}

func (y *year) hasWithUs(g *guest) int64 {
	y.t.Helper()
	return -y.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE customer_id = $1 AND account = 'credit'`, uuid.MustParse(g.id))
}

// mistake is a payment that the staff wrote down for the wrong one, and take back.
func (y *year) mistake(g *guest) {
	y.t.Helper()
	y.transfers(g.id, 100+y.r.Int64N(5000))
	acc, err := y.billing.ReadAccount(y.ctx, &billingv1.ReadAccountRequest{CustomerId: g.id})
	y.ok("read an account", err)
	for _, m := range acc.GetMovements() {
		if m.GetKind() == billingv1.MovementKind_MOVEMENT_KIND_RECEIVED && !m.GetTakenBack() {
			_, err := y.billing.TakeBackPayment(y.ctx, &billingv1.TakeBackPaymentRequest{CustomerId: g.id, MovementId: m.GetId(), Why: "It was somebody else's"})
			y.may("the staff take a payment of "+g.name+" back", err)
			return
		}
	}
}

// payment is one of a guest's with a card or an account, which nobody disputes yet.
func (y *year) payment(g *guest) (id string, n int64) {
	y.t.Helper()
	res, err := y.billing.ListGiveBacks(y.ctx, &billingv1.ListGiveBacksRequest{CustomerId: g.id})
	y.ok("list the payments", err)
	for _, p := range res.GetPayments() {
		if left := p.GetLeft().GetUnits(); left > 0 && left == p.GetAmount().GetUnits() {
			y.ok("find a payment", y.st.Pool().QueryRow(y.t.Context(), `SELECT coalesce((SELECT payment_id FROM payment_attempts a WHERE a.id = $1 AND NOT EXISTS (SELECT 1 FROM gateway_disputes d WHERE d.attempt_id = a.id)), '')`, uuid.MustParse(p.GetId())).Scan(&id))
			if id != "" {
				return id, left
			}
		}
	}
	return "", 0
}

func (y *year) disputed(g *guest) {
	y.t.Helper()
	if id, n := y.payment(g); id != "" {
		d := y.stripe.Dispute(id, n, "fraudulent", y.chance(20))
		y.disputes[d] = y.now.AddDate(0, 0, 5+y.r.IntN(40))
		y.says("%s has their bank take %d of %s back: %s", g.name, n, id, d)
	}
}

// stolen is a card that was not theirs. The staff look at it a day later.
func (y *year) stolen(g *guest) {
	y.t.Helper()
	id, _ := y.payment(g)
	if id == "" {
		return
	}
	y.stripe.Warn(id, "made_with_stolen_card")
	y.says("the bank of %s warns of %s", g.name, id)
	y.news()
	if y.chance(50) {
		_, err := y.billing.EndWarned(y.ctx, &billingv1.EndWarnedRequest{CustomerId: g.id})
		y.may("the staff end all of "+g.name, err)
	} else {
		_, err := y.billing.LetWarnedGoOn(y.ctx, &billingv1.LetWarnedGoOnRequest{CustomerId: g.id})
		y.may("the staff let "+g.name+" go on", err)
	}
}

// loops does once what a control plane does all the time.
func (y *year) loops() {
	y.t.Helper()
	ctx := y.t.Context()
	y.news()
	y.ok("look after the orders", y.s.Tend(ctx))
	y.ok("make the sites", y.s.MakeSites(ctx))
	for range 3 {
		y.ok("look after the domains", y.s.cfg.Domains.Tend(ctx))
		y.now = y.now.Add(time.Second)
	}
	y.ok("compare the domains", y.s.cfg.Domains.LookAtAll(ctx))
	y.ok("bill all", y.billing.Round(ctx))
	y.ok("look at the withdrawals", y.billing.LookAtWithdrawals(ctx))
	y.delivers()
}

// delivers sends all emails that are due, as the jobs do.
func (h *openShop) delivers() {
	h.t.Helper()
	h.mu.Lock()
	due := h.jobs
	h.jobs, h.sent = nil, nil
	h.mu.Unlock()
	for _, e := range due {
		switch {
		case strings.HasPrefix(e.Type, "shop."):
			h.ok("write about "+e.Type, h.s.letter(h.t.Context(), e))
		case strings.HasPrefix(e.Type, "billing."):
			h.ok("send "+e.Type, h.billing.Subscribers()[0].Handle(h.t.Context(), e))
		}
	}
}

// lives lets a day pass.
func (y *year) lives(quiet bool) {
	y.t.Helper()
	y.pass(1)
	y.world.Pass(24 * time.Hour)
	for id, on := range y.debits {
		if !on.After(y.now) {
			y.stripe.Arrive(id)
			delete(y.debits, id)
		}
	}
	for id, on := range y.disputes {
		if !on.After(y.now) {
			won := y.chance(50)
			y.stripe.CloseDispute(id, won)
			y.says("the dispute %s is over, won: %v", id, won)
			delete(y.disputes, id)
		}
	}
	_, err := y.billing.SayTransfersBooked(y.ctx, &billingv1.SayTransfersBookedRequest{})
	y.ok("say that all is booked", err)
	y.loops()
	for _, g := range y.guests {
		if n := y.owes(g.id); n > 0 && (quiet || g.honest && y.chance(15)) {
			y.transfers(g.id, n)
		}
	}
	if !quiet {
		if y.chance(12) {
			y.arrives()
		}
		if len(y.guests) > 0 && y.chance(60) {
			y.does(y.guests[y.r.IntN(len(y.guests))])
		}
		if y.chance(8) && y.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE account = 'gateway'`) > 0 {
			id, n := y.stripe.Payout()
			y.says("a payout %s of %d", id, n)
		}
		if y.chance(3) {
			y.stripe.Fail(stripetest.Fault{Call: "GET /v1/events", Status: 500}, stripetest.Fault{Call: "POST /v1/payment_intents", After: true, Status: 500})
			y.says("Stripe has a bad day")
		}
	}
	if !quiet || y.now.Weekday() == time.Monday {
		y.adds()
	}
}

// nothing are questions about contracts and projects to which the answer is nothing.
var nothing = map[string]string{
	"nobody is billed twice for a day": `SELECT count(*) FROM invoice_lines a JOIN invoices i ON i.id = a.invoice_id AND i.kind = 'invoice' AND i.number IS NOT NULL
		JOIN invoice_lines b ON b.subscription_id = a.subscription_id AND (b.invoice_id, b.position) > (a.invoice_id, a.position) JOIN invoices j ON j.id = b.invoice_id AND j.kind = 'invoice' AND j.number IS NOT NULL
		WHERE a.period_from <= b.period_to AND b.period_from <= a.period_to
			AND a.net > (SELECT coalesce(sum(c.net), 0) FROM invoice_lines c JOIN invoices n ON n.id = c.invoice_id AND n.corrects_id = a.invoice_id WHERE c.credits_line = a.position)
			AND b.net > (SELECT coalesce(sum(c.net), 0) FROM invoice_lines c JOIN invoices n ON n.id = c.invoice_id AND n.corrects_id = b.invoice_id WHERE c.credits_line = b.position)`,
	"no day is left out": `SELECT count(*) FROM (
		SELECT l.period_from, lag(l.period_to) OVER (PARTITION BY l.subscription_id ORDER BY l.period_from) AS before FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id AND i.kind = 'invoice' AND i.number IS NOT NULL
		WHERE l.period_from IS NOT NULL AND l.net > (SELECT coalesce(sum(c.net), 0) FROM invoice_lines c JOIN invoices n ON n.id = c.invoice_id AND n.corrects_id = l.invoice_id WHERE c.credits_line = l.position)) x
		WHERE x.before + 1 <> x.period_from`,
	"nobody is suspended for a bill who owes nothing": `SELECT count(*) FROM suspensions s JOIN hosting_accounts a ON a.id = s.account_id
		WHERE s.kind = 'unpaid' AND a.removed_at IS NULL AND NOT EXISTS (SELECT 1 FROM ledger_entries e WHERE e.customer_id = a.customer_id AND e.account = 'receivable' GROUP BY e.customer_id HAVING sum(e.amount) > 0)`,
	"no project goes on without its hosting": `SELECT count(*) FROM hosting_accounts a WHERE a.removed_at IS NULL AND a.suspended_at IS NULL AND a.ended_with IS NOT NULL`,
	"each ending is written down":            `SELECT count(*) FROM subscriptions s WHERE s.ended_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM subscriptions n WHERE n.follows_id = s.id) AND NOT EXISTS (SELECT 1 FROM income_ends e WHERE e.subscription_id = s.id)`,
	"bills are numbered without a hole":      `SELECT count(*) FROM (SELECT kind, left(number, 8) FROM invoices WHERE number IS NOT NULL GROUP BY 1, 2 HAVING count(*) <> max(right(number, 4)::bigint)) x`,
}

// adds looks whether everything adds up.
func (y *year) adds() {
	y.t.Helper()
	when := y.now.Format(time.DateOnly)
	ledgertest.Check(y.t, y.st.Pool(), when)
	ledgertest.None(y.t, y.st.Pool(), when, nothing)
	money, err := y.billing.ReadGatewayMoney(y.ctx, &billingv1.ReadGatewayMoneyRequest{})
	y.ok("read what Stripe has", err)
	for _, b := range money.GetBalances() {
		if money.GetWaiting() == 0 && b.GetHas().GetUnits() != b.GetBooks().GetUnits() {
			y.t.Fatalf("%s: Stripe has %d, and the books say %d", when, b.GetHas().GetUnits(), b.GetBooks().GetUnits())
		}
	}
	res, err := y.billing.ReadNumbers(y.ctx, &billingv1.ReadNumbersRequest{})
	y.ok("read the numbers", err)
	if len(res.GetCurrencies()) == 0 {
		return
	}
	c := res.GetCurrencies()[0]
	want := func(what string, got, want int64) {
		y.t.Helper()
		if got != want {
			y.t.Fatalf("%s: %s: %d, want %d", when, what, got, want)
		}
	}
	want("currencies", int64(len(res.GetCurrencies())), 1)
	var products, owed int64
	for _, p := range c.GetProducts() {
		products += p.GetMonthly().GetUnits()
	}
	want("what the products bring", products, c.GetMonthly().GetUnits())
	for _, o := range c.GetOwed() {
		owed += o.GetOwed().GetUnits()
	}
	want("what is owed", owed, y.count(`SELECT coalesce(sum(amount), 0)::bigint FROM ledger_entries WHERE account = 'receivable'`))
	var before *billingv1.IncomeMonth
	var left, lost uint32
	for i, m := range c.GetMonths() {
		on := m.GetMonth().AsTime()
		name := on.Format("2006-01")
		want("what was billed in "+name, m.GetBilled().GetUnits()-m.GetCredited().GetUnits(),
			-y.count(`SELECT coalesce(sum(e.amount), 0)::bigint FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id WHERE e.account = 'income' AND date_trunc('month', m.happened_at AT TIME ZONE 'Europe/Berlin') = $1::date`, on))
		// Money from elsewhere is none of the customers', such as that of an order that was refused.
		want("the money of "+name, m.GetReceived().GetUnits()-m.GetReturned().GetUnits()-m.GetFees().GetUnits(),
			y.count(`SELECT coalesce(sum(e.amount), 0)::bigint FROM ledger_entries e JOIN ledger_movements m ON m.id = e.movement_id WHERE e.account IN ('bank', 'cash', 'gateway', 'elsewhere', 'exchange') AND date_trunc('month', m.happened_at AT TIME ZONE 'UTC') = $1::date`, on))
		if g := m.GetChange(); g != nil {
			if before != nil && before.GetMonthly() != nil {
				want("the parts of the change in "+name, g.GetFromNew().GetUnits()+g.GetFromBack().GetUnits()+g.GetFromMore().GetUnits()+g.GetFromLess().GetUnits()+g.GetFromLeft().GetUnits(), m.GetMonthly().GetUnits()-before.GetMonthly().GetUnits())
				want("customers before "+name, int64(g.GetCustomersBefore()), int64(before.GetCustomers()))
			}
			want("customers in "+name, int64(g.GetCustomersBefore()+g.GetCustomersNew()+g.GetCustomersBack())-int64(g.GetCustomersLeft()), int64(m.GetCustomers()))
			left += g.GetCustomersLeft()
		}
		if m.GetMonthly() == nil && !on.Before(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
			y.t.Fatalf("%s: nobody wrote down what came in in %s", when, name)
		}
		if i < len(c.GetMonths())-1 && m.GetMonthly() != nil {
			now := fmt.Sprint(m.GetMonthly().GetUnits(), m.GetCustomers())
			if was, ok := y.said[name]; ok && was != now {
				y.t.Fatalf("%s: of %s, it said %s, and says %s now", when, name, was, now)
			}
			y.said[name] = now
		}
		before = m
	}
	for _, l := range c.GetLost() {
		lost += l.GetCustomers()
	}
	want("who left", int64(lost), int64(left))
	for _, m := range c.GetToCome() {
		if m.GetNet().GetUnits() < 0 {
			y.t.Fatalf("%s: %d are to come in %v", when, m.GetNet().GetUnits(), m.GetMonth().AsTime())
		}
	}
}

// seeds are for which made-up hosts the test runs: one, or more if somebody looks for faults with
// INNKEEPER_YEARS=1-20.
func seeds(t *testing.T) (out []uint64) {
	from, to, ok := strings.Cut(os.Getenv("INNKEEPER_YEARS"), "-")
	if !ok {
		return []uint64{2027}
	}
	a, err := strconv.ParseUint(from, 10, 32)
	b, err2 := strconv.ParseUint(to, 10, 32)
	if err != nil || err2 != nil {
		t.Fatalf("INNKEEPER_YEARS is %q, want something like 1-20", os.Getenv("INNKEEPER_YEARS"))
	}
	for n := a; n <= b; n++ {
		out = append(out, n)
	}
	return out
}

// TestAYear lets a made-up host live through more than a year. While its customers do what they like,
// the ledger, the bills and the numbers have to agree after each day. Then nobody does anything for a
// year, and what is billed in each month has to be what the numbers said before.
func TestAYear(t *testing.T) {
	for _, seed := range seeds(t) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			y := newYear(t, seed)
			for range 150 {
				y.lives(false)
			}
			t.Logf("%d ordered, and %d of them were customers. %d bills, %d credit notes, %d movements of money, %d contracts. How contracts ended: %s", y.names, len(y.guests),
				y.count(`SELECT count(*) FROM invoices WHERE kind = 'invoice'`), y.count(`SELECT count(*) FROM invoices WHERE kind = 'credit_note'`), y.count(`SELECT count(*) FROM ledger_movements`),
				y.count(`SELECT count(*) FROM subscriptions`), y.tells(`SELECT coalesce(string_agg(x.how || ' ' || x.n, ', ' ORDER BY x.how), 'not') FROM (SELECT how, count(*) AS n FROM income_ends GROUP BY how) x`))
			y.calms()
			y.foresees()
			if y.letters < 10 {
				t.Errorf("only %d emails went out for the second brand", y.letters)
			}
		})
	}
}

func (h *openShop) tells(sql string) (s string) {
	h.t.Helper()
	h.ok("ask", h.st.Pool().QueryRow(h.t.Context(), sql).Scan(&s))
	return s
}

// calms has all that is open come to its end, and everybody pay.
func (y *year) calms() {
	y.t.Helper()
	for id := range y.disputes {
		y.stripe.CloseDispute(id, true)
	}
	clear(y.disputes)
	for id := range y.debits {
		y.stripe.Arrive(id)
	}
	clear(y.debits)
	for range 40 {
		y.lives(true)
	}
	for y.now.Day() != 1 {
		y.lives(true)
	}
}

// foresees compares what the numbers say of the next year with what is billed then.
func (y *year) foresees() {
	y.t.Helper()
	read := func() *billingv1.CurrencyNumbers {
		res, err := y.billing.ReadNumbers(y.ctx, &billingv1.ReadNumbersRequest{})
		y.ok("read the numbers", err)
		return res.GetCurrencies()[0]
	}
	// Today's bills are there already.
	said, months := map[time.Time]int64{}, []time.Time{}
	for _, m := range read().GetToCome() {
		on := m.GetMonth().AsTime()
		said[on], months = m.GetNet().GetUnits(), append(months, on)
	}
	billed := func(on time.Time) int64 {
		return y.count(`SELECT coalesce(sum(net), 0)::bigint FROM invoices WHERE kind = 'invoice' AND date_trunc('month', issued_on) = $1::date`, on)
	}
	already := billed(months[0])
	for i := 0; y.now.Before(months[11].AddDate(0, 1, 0)); i++ {
		y.lives(true)
	}
	for i, on := range months {
		got := billed(on)
		if i == 0 {
			got -= already
		}
		if got != said[on] {
			y.t.Errorf("for %s, the numbers said that %d would be billed, and it was %d", on.Format("2006-01"), said[on], got)
			y.t.Log(y.tells(`SELECT coalesce(string_agg(i.number || ' on ' || i.issued_on || ': ' || l.description || ' from ' || l.period_from || ' to ' || l.period_to || ', ' || l.net, E'\n' ORDER BY i.issued_at, l.position), '')
				FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id WHERE i.kind = 'invoice' AND date_trunc('month', i.issued_on) = '` + on.Format(time.DateOnly) + `'`))
		}
	}
}
