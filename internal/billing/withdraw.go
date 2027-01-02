// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sales/withdrawal"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Consumers withdraw from what they ordered within 14 days (ADR-0051, decisions 28 to 32).

const (
	inPanel = "panel"

	withdrawalNew     = "new"
	withdrawalWaits   = "waits"
	withdrawalDone    = "done"
	withdrawalOpen    = "open"
	withdrawalRefused = "refused"

	// stopsAfter is how long a project goes on after a withdrawal without a sign-in: whoever only
	// knows an address must not take a site down.
	stopsAfter = 24 * time.Hour
	// moneyDays is within how many days the money is back (§ 357 BGB).
	moneyDays = 14
	// longestRight is for how long an order can matter: 14 days, a weekend, and the time zones.
	longestRight = 18 * 24 * time.Hour
	// soonAfter is within how many days of a renewal people have to hear that they can withdraw
	// from it. Whoever hears later pays nothing for the days until they do.
	soonAfter = 3

	// eventWithdrawal is a receipt that is to go out. Its subject is the withdrawal's ID.
	eventWithdrawal = "billing.withdrawal"
)

var (
	errNoRight      = connect.NewError(connect.CodeFailedPrecondition, "nobody can withdraw from this any more: that is for consumers, within 14 days of their order. You can end it instead")
	errNoWithdrawal = connect.NewError(connect.CodeNotFound, "nobody has to look at this withdrawal any more")
)

// right is something from which its customer may withdraw now.
type right struct {
	h having
	r db.LivingSubscriptionsRow
	// chain is what it was before, and is.
	chain []uuid.UUID
	// order is where it comes from. Nil for a renewal.
	order *db.Order
	// domain is the contract of a domain that was ordered together with it, if all of the order is
	// over: as long as nobody has paid it, and if somebody withdraws from the order by its number.
	domain *db.LivingSubscriptionsRow
	// name is the domain that they have by this, or by domain. Nil for none.
	name *db.Domain
	// hadBack says that they paid for getting it back, once.
	hadBack bool
	// since is the day of the contract, and until the last day.
	since, until time.Time
	// begun says that they asked for it to begin at once: then they pay the days until they
	// withdraw.
	begun bool
}

// rightsOf are those of a customer on the day that h has as today: a withdrawal counts from the day
// on which it came in, whenever it is carried out.
func rightsOf(ctx context.Context, q *db.Queries, h having) ([]right, error) {
	b := h.deal.Buyer
	if b == nil || b.Firm || !withdrawal.Applies(b.Country) {
		return nil, nil
	}
	orders, err := q.OrdersToWithdraw(ctx, db.OrdersToWithdrawParams{CustomerID: h.org.ID, Since: h.today.Add(-longestRight)})
	if err != nil {
		return nil, err
	}
	var out []right
	for _, o := range orders {
		r, err := h.one(o.Living)
		if err != nil {
			continue
		}
		since := period.DayIn(h.zone, *o.Order.AcceptedAt)
		x := right{h: h, r: r, chain: o.Chain, order: &o.Order, since: since, until: withdrawal.Last(since)}
		if x.begun, err = askedToBegin(o.Order); err != nil {
			return nil, err
		}
		if h.today.After(x.until) {
			continue
		}
		d, err := q.DomainOfOrder(ctx, o.Order.ID)
		if err != nil && !store.IsNotFound(err) {
			return nil, err
		}
		if one, gone := h.one(d.SubscriptionID); err == nil && gone == nil {
			switch {
			case one.Subscription.ID == r.Subscription.ID:
				x.name = &d
				of, err := q.GetOrderDomain(ctx, o.Order.ID)
				if err != nil {
					return nil, err
				}
				x.hadBack = of.BackID != nil && of.BackLate
			case !x.paid():
				x.domain, x.name = &one, &d
			default:
				// Each is a contract of its own, and goes on without the other.
				out = append(out, right{h: h, r: one, chain: []uuid.UUID{one.Subscription.ID}, order: &o.Order, name: &d, since: x.since, until: x.until, begun: x.begun})
			}
		}
		out = append(out, x)
	}
	if b.Country != "GB" {
		return out, nil
	}
	notices, err := q.RenewalNotices(ctx, db.RenewalNoticesParams{CustomerID: h.org.ID, Today: h.today})
	if err != nil {
		return nil, err
	}
	for _, n := range notices {
		r, err := h.one(n.SubscriptionID)
		if err != nil || slices.ContainsFunc(out, func(x right) bool { return x.r.Subscription.ID == n.SubscriptionID }) {
			continue
		}
		x := right{h: h, r: r, chain: []uuid.UUID{n.SubscriptionID}, since: n.Since, until: withdrawal.Last(n.Since)}
		if n.ToldOn == nil {
			// Whoever has not been told can do so for a year longer, and owes nothing for the days.
			x.until = x.until.AddDate(1, 0, 0)
		} else {
			x.begun = !n.ToldOn.After(n.Since.AddDate(0, 0, soonAfter))
			if n.ToldOn.After(n.Since) {
				x.until = withdrawal.Last(*n.ToldOn)
			}
		}
		if !h.today.After(x.until) {
			out = append(out, x)
		}
	}
	return out, nil
}

// again2027 is from when on contracts have the rules of the United Kingdom for subscriptions
// (Digital Markets, Competition and Consumers Act 2024, sections 265 and 275).
var again2027 = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

// withdrawsAgain reports whether the 14 days begin again when something of theirs is renewed.
func (h having) withdrawsAgain(id uuid.UUID) bool {
	b := h.deal.Buyer
	if b == nil || b.Firm || b.Country != "GB" {
		return false
	}
	r, err := h.one(id)
	if err != nil {
		return false
	}
	since := r.Subscription.StartedAt
	if r.Subscription.ContractSince != nil {
		since = *r.Subscription.ContractSince
	}
	return !period.DayIn(h.zone, since).Before(again2027)
}

// tellRenewed writes to those customers of a seller whose 14 days begin again, on that day, in the
// morning.
func (s *Service) tellRenewed(ctx context.Context, seller db.Seller, set settings) error {
	q, now := s.store.Queries(), s.now()
	if now.In(set.place).Hour() < lettersFrom {
		return nil
	}
	if ok, err := s.cfg.Emails(ctx, q); err != nil || !ok {
		return err
	}
	customers, err := q.RenewalsToTell(ctx, db.RenewalsToTellParams{SellerID: seller.ID, Today: dayOf(set, seller, now)})
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range customers {
		errs = append(errs, s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			org, err := lock(ctx, q, id)
			if err != nil {
				return err
			}
			h, err := s.having(ctx, q, org)
			if err != nil {
				return err
			}
			notices, err := q.RenewalNotices(ctx, db.RenewalNoticesParams{CustomerID: id, Today: h.today})
			if err != nil {
				return err
			}
			for _, n := range notices {
				r, err := h.one(n.SubscriptionID)
				if err != nil || n.ToldOn != nil {
					continue
				}
				if h.withdrawsAgain(n.SubscriptionID) {
					letter := paper.Renewed{
						Language: languageOf(h.deal, h.set), Host: hostName(h.deal.Seller), What: describe(r), From: n.Since, Until: withdrawal.Last(h.today), Late: h.today.After(n.Since), AllBack: h.set.allBack || h.today.After(n.Since.AddDate(0, 0, soonAfter)),
						To: period.Period(r.ProductPrice.Period).Next(n.Since, int(r.Subscription.Anchor.Int16)).AddDate(0, 0, -1), Panel: s.cfg.PublicURL + "/panel/products", Page: s.cfg.PublicURL + "/withdraw",
					}
					if r.Kind == "hosting" {
						letter.Project = r.ProjectName
					}
					subject, text := letter.Letter()
					if told, err := s.write(ctx, tx, q, id, subject, text); err != nil || !told {
						return err
					}
				}
				if err := q.ToldOfRenewal(ctx, db.ToldOfRenewalParams{SubscriptionID: n.SubscriptionID, Since: n.Since, Today: h.today}); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	return errors.Join(errs...)
}

// askedToBegin reports whether whoever ordered ticked that it is to begin at once.
func askedToBegin(o db.Order) (bool, error) {
	var agreed []struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(o.Agreed, &agreed); err != nil {
		return false, err
	}
	for _, a := range agreed {
		if a.Kind == shopv1.ConsentKind_CONSENT_KIND_BEGIN.String() {
			return true, nil
		}
	}
	return false, nil
}

// back is what comes back of the bills if they withdraw on a day, and the last day that they pay.
// That day itself they have for nothing: it is not over when they say so.
func (x right) back(ctx context.Context, q *db.Queries, on time.Time) ([]back, time.Time, error) {
	last := x.since.AddDate(0, 0, -1)
	if x.pays() && on.After(x.since) {
		last = on.AddDate(0, 0, -1)
	}
	how := backHow{last: last, fees: x.order != nil && !x.keepsFee()}
	subs := append(idsOf(x.h.with(x.r)), x.chain...)
	if x.domain != nil {
		subs = append(subs, x.domain.Subscription.ID)
		if !x.has() {
			how.never = append(how.never, x.domain.Subscription.ID)
		}
	}
	all, err := comingBack(ctx, q, x.h.org.ID, subs, how)
	return all, last, err
}

// has is false for a domain that is not registered yet, or not had back: then there is nothing to pay.
func (x right) has() bool { return x.name == nil || x.name.State == "active" }

// pays says that they pay for what they had until now.
func (x right) pays() bool {
	return x.begun && !x.h.set.allBack && x.paid() && (x.domain != nil || x.has())
}

// keepsFee says that getting a domain back is done, and paid: that had a price of its own.
func (x right) keepsFee() bool { return x.hadBack && x.pays() }

// paid is false for an order whose transfer has not come: then nothing has begun.
func (x right) paid() bool { return x.order == nil || x.order.State == "accepted" }

// sums are what a withdrawal gives back of the bills, and what of it is their money: what they
// owe less is none. A bill can be for something else, too, which has no part in this. Moving says that some of that is still on its way here.
type sums struct {
	currency string
	// money is what they get back, and kept what they pay of these bills.
	money, kept int64
	moving      bool
}

func sumsOf(ctx context.Context, q *db.Queries, all []back) (sums, error) {
	var out sums
	for _, b := range all {
		i := b.invoice
		owed, err := owedFor(ctx, q, i.ID)
		if err != nil {
			return out, err
		}
		moving, err := q.MovingFor(ctx, i.ID)
		if err != nil {
			return out, err
		}
		c := b.total.Gross.Units()
		out.currency = i.Currency
		out.kept += b.of - c
		out.money += max(0, c-owed) + max(0, moving-max(0, owed-c))
		out.moving = out.moving || moving > 0
	}
	return out, nil
}

// withdrawalPage returns who sells here, or false if nobody does, or if no law asks for it.
func (s *Service) withdrawalPage(ctx context.Context, q *db.Queries, brand uuid.UUID) (db.Seller, settings, bool, error) {
	seller, set, ok, err := s.cancelPage(ctx, q, brand)
	if err != nil || !ok || withdrawal.Applies(seller.Country) {
		return seller, set, ok, err
	}
	// A host elsewhere who tells customers in the EU how to withdraw has the page for it, too.
	told, err := q.HasTextOf(ctx, db.HasTextOfParams{SellerID: seller.ID, Role: "withdrawal"})
	return seller, set, told, err
}

// Withdraws reports whether the page to withdraw is offered at the address at which somebody is, for the shop.
func (s *Service) Withdraws(ctx context.Context, q *db.Queries) (bool, error) {
	_, _, ok, err := s.withdrawalPage(ctx, q, brands.Here(ctx).ID)
	return ok, err
}

// LastToWithdraw is the last day on which somebody can withdraw from an order in the shop of a brand
// that was accepted then, or false if they cannot.
func (s *Service) LastToWithdraw(ctx context.Context, q *db.Queries, brand uuid.UUID, country string, firm bool, accepted time.Time) (time.Time, bool, error) {
	seller, set, ok, err := s.withdrawalPage(ctx, q, brand)
	if err != nil || !ok || firm || !withdrawal.Applies(country) {
		return time.Time{}, false, err
	}
	return withdrawal.Last(period.DayIn(period.Zone(set.zone, seller.Country), accepted)), true, nil
}

// ReadWithdrawalPage implements the WithdrawalService.
func (s *Service) ReadWithdrawalPage(ctx context.Context, _ *billingv1.ReadWithdrawalPageRequest) (*billingv1.ReadWithdrawalPageResponse, error) {
	seller, set, ok, err := s.withdrawalPage(ctx, s.store.Queries(), brands.Here(ctx).ID)
	if err != nil {
		return nil, s.fail(ctx, "see whether people withdraw here", err)
	}
	if !ok {
		return &billingv1.ReadWithdrawalPageResponse{}, nil
	}
	language := set.language
	if slices.Contains([]string{"DE", "AT"}, seller.Country) {
		language = "de"
	}
	return &billingv1.ReadWithdrawalPageResponse{Offered: true, Host: hostName(seller), Language: language}, nil
}

// Withdraw implements the WithdrawalService.
func (s *Service) Withdraw(ctx context.Context, req *billingv1.WithdrawRequest) (*billingv1.WithdrawResponse, error) {
	row := db.InsertWithdrawalParams{SellerID: uuid.Nil, How: howPage, Language: req.GetLanguage(), Now: s.now()}
	if !paper.Known(row.Language) {
		row.Language = paper.Usual
	}
	var err error
	if row.Name, err = form.Line("your name", req.GetName(), 1, maxName); err != nil {
		return nil, err
	}
	if row.Contract, err = form.Line("the contract", req.GetContract(), 1, maxContract); err != nil {
		return nil, err
	}
	if row.Email, err = identity.CheckEmail(req.GetEmail()); err != nil {
		return nil, form.Invalid("enter an email address, such as name@example.com, for the receipt")
	}
	q := s.store.Queries()
	row.BrandID = brands.Here(ctx).ID
	seller, set, ok, err := s.withdrawalPage(ctx, q, row.BrandID)
	if err != nil {
		return nil, s.fail(ctx, "take a withdrawal", err)
	}
	if !ok {
		return nil, errNoSeller
	}
	row.SellerID = seller.ID
	tooMany := connect.NewError(connect.CodeResourceExhausted, "too many withdrawals came in from here: write an email to "+cmp.Or(seller.Email, hostName(seller)))
	peer := auth.PeerAddr(ctx)
	if ok, _ := s.cancels.Allow(peer); !ok {
		return nil, tooMany
	}
	var w db.Withdrawal
	emailed := false
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.CountWithdrawalsOf(ctx, db.CountWithdrawalsOfParams{Email: row.Email, Since: row.Now.Add(-24 * time.Hour)})
		if err != nil {
			return err
		}
		if n >= cancelsADay {
			return tooMany
		}
		if emailed, err = s.cfg.Emails(ctx, q); err != nil {
			return err
		}
		if w, err = q.InsertWithdrawal(ctx, row); err != nil {
			return err
		}
		var ip *netip.Addr
		if peer.IsValid() {
			ip = &peer
		}
		_, err = audit.Append(ctx, q, row.Now, audit.Event{Action: audit.ActionWithdrawalReceived, ActorIP: ip, TargetType: "withdrawal", TargetID: w.ID.String(), Details: map[string]string{"contract": row.Contract}})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "take a withdrawal", err)
	}
	s.wakeCancels()
	return &billingv1.WithdrawResponse{ReceivedAt: timestamppb.New(w.ReceivedAt), Text: declared(w, seller, set).Text(), Emailed: emailed}, nil
}

// declared is a withdrawal as it came in, for its letters.
func declared(w db.Withdrawal, seller db.Seller, set settings) paper.Withdrawal {
	return paper.Withdrawal{Language: w.Language, Host: hostName(seller), At: w.ReceivedAt.In(period.Zone(set.zone, seller.Country)), Name: w.Name, Contract: w.Contract, Mail: w.Email}
}

// LookAtWithdrawals goes one step further with each that needs it. RunCancellations does so.
func (s *Service) LookAtWithdrawals(ctx context.Context) error {
	q := s.store.Queries()
	all, err := q.WithdrawalsToSee(ctx, s.now())
	if err != nil {
		return err
	}
	errs := []error{s.each(ctx, s.tellRenewed)}
	held := map[uuid.UUID]bool{}
	for _, w := range all {
		if _, known := held[w.SellerID]; !known {
			if held[w.SellerID], err = q.HeldAfterRestore(ctx, w.SellerID); err != nil {
				return err
			}
		}
		if held[w.SellerID] && w.State != withdrawalNew {
			continue // the numbers of the credit notes, and what was sent back, are not known any more
		}
		step := s.sendMoney
		switch w.State {
		case withdrawalNew:
			step = s.findContract
		case withdrawalWaits:
			step = s.stopWithdrawn
		}
		errs = append(errs, step(ctx, w.ID))
	}
	return errors.Join(append(errs, q.DeleteOldWithdrawals(ctx, s.now().Add(-cancellationsKept)))...)
}

var orderNumbers = regexp.MustCompile(`[2-9A-HJ-NP-TV-Z]{4}-[2-9A-HJ-NP-TV-Z]{4}`)

// findContract finds out what a withdrawal without a sign-in is about. If that is clear, it is
// carried out a day later, and those who have the contract hear of it. Otherwise the staff do. The
// receipt goes out in both cases.
func (s *Service) findContract(ctx context.Context, id uuid.UUID) error {
	q := s.store.Queries()
	w, err := q.GetWithdrawal(ctx, id)
	if err != nil {
		return err
	}
	customers, err := q.CustomersOfAddress(ctx, db.CustomersOfAddressParams{SellerID: w.SellerID, Email: w.Email})
	if err != nil {
		return err
	}
	numbers := orderNumbers.FindAllString(strings.ToUpper(w.Contract), 5)
	if ordered, err := q.CustomerOfOrder(ctx, db.CustomerOfOrderParams{SellerID: w.SellerID, Numbers: numbers}); err != nil {
		return err
	} else if len(ordered) > 0 {
		customers = ordered // it says which one
	}
	if len(customers) == 0 {
		// An email to a stranger, with words that somebody chose. Too many of them wait.
		if ok, _ := s.strangers.AllowPerson(uuid.Nil); !ok {
			return nil
		}
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		var all []right
		var last having
		here := 0
		for _, id := range customers {
			org, err := lock(ctx, q, id)
			if connect.CodeOf(err) == connect.CodeNotFound {
				continue
			}
			if err != nil {
				return err
			}
			if last, err = s.having(ctx, q, org); err != nil {
				return err
			}
			here++
			rights, err := rightsOf(ctx, q, last)
			if err != nil {
				return err
			}
			all = append(all, rights...)
		}
		w, err := q.LockWithdrawal(ctx, id)
		if err != nil || w.State != withdrawalNew {
			return err
		}
		set := db.SetWithdrawalParams{ID: id, State: withdrawalOpen}
		if here == 1 {
			set.CustomerID = &last.org.ID
		}
		x, err := meantBy(ctx, q, whole(all, numbers), w.Contract, numbers)
		if err != nil {
			return err
		}
		if x != nil {
			waits, err := q.WaitingWithdrawals(ctx, x.h.org.ID)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(waits, func(o db.Withdrawal) bool { return *o.SubscriptionID == x.r.Subscription.ID }) {
				// They sent it twice. One is enough, and the receipt says that this one came in, too.
				set.State, set.CustomerID, set.SubscriptionID, set.What = "closed", &x.h.org.ID, &x.r.Subscription.ID, describe(x.r)
				x = nil
			}
		}
		if x != nil {
			stops := w.ReceivedAt.Add(stopsAfter)
			set.State, set.CustomerID, set.SubscriptionID, set.What, set.StopsAt = withdrawalWaits, &x.h.org.ID, &x.r.Subscription.ID, describe(x.r), &stops
		}
		if err := q.SetWithdrawal(ctx, set); err != nil {
			return err
		}
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventWithdrawal, Subject: id.String()}); err != nil {
			return err
		}
		if x != nil {
			letter, _, err := s.withdrawn(ctx, q, *x, w)
			if err != nil {
				return err
			}
			letter.Stops, letter.Link = set.StopsAt.In(x.h.zone), s.cfg.PublicURL+"/panel/products"
			subject, text := letter.Coming()
			_, err = s.write(ctx, tx, q, x.h.org.ID, subject, text)
			return err
		}
		if set.State != withdrawalOpen {
			return nil
		}
		w.Language = paper.Usual
		return s.tell(ctx, tx, q, w.SellerID, "Innkeeper: a withdrawal needs you",
			"Somebody withdrew from a contract without signing in, and Innkeeper cannot tell which one, or it is not one from which people can withdraw. They got a receipt. If they may withdraw, their money has to be back within 14 days. The page says what to do:\n\n"+
				s.cfg.PublicURL+"/console/sales/renewals\n\n"+declared(w, db.Seller{}, settings{}).Lines())
	})
}

// whole puts the two contracts of an order together whose number somebody wrote: they withdraw from all
// of it.
func whole(all []right, numbers []string) []right {
	var out []right
	for _, x := range all {
		if x.order == nil || !slices.Contains(numbers, x.order.Number) {
			out = append(out, x)
			continue
		}
		i := slices.IndexFunc(out, func(o right) bool { return o.order != nil && o.order.ID == x.order.ID })
		switch {
		case i < 0:
			out = append(out, x)
		case x.name != nil && out[i].name == nil:
			one := x.r
			out[i].domain, out[i].name = &one, x.name
		case x.name == nil && out[i].name != nil:
			one := out[i].r
			x.domain, x.name = &one, out[i].name
			out[i] = x
		}
	}
	return out
}

// meantBy finds the one thing that somebody's words are about, as meant does.
func meantBy(ctx context.Context, q *db.Queries, all []right, words string, numbers []string) (*right, error) {
	if len(numbers) > 0 {
		var found []right
		for _, x := range all {
			if x.order != nil && slices.Contains(numbers, x.order.Number) {
				found = append(found, x)
			}
		}
		if len(found) != 1 {
			return nil, nil
		}
		return &found[0], nil
	}
	if len(all) == 1 {
		return &all[0], nil
	}
	seen := map[uuid.UUID]bool{}
	var having []having
	for _, x := range all {
		if !seen[x.h.org.ID] {
			seen[x.h.org.ID] = true
			h := x.h
			h.all = slices.DeleteFunc(slices.Clone(h.all), func(r db.LivingSubscriptionsRow) bool {
				return !slices.ContainsFunc(all, func(y right) bool { return y.r.Subscription.ID == r.Subscription.ID })
			})
			having = append(having, h)
		}
	}
	_, r, err := meant(ctx, q, having, words)
	if err != nil || r == nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(x right) bool { return x.r.Subscription.ID == r.Subscription.ID })
	return &all[i], nil
}

// withdrawn is what a withdrawal comes to: the letter about it, and the credit notes.
func (s *Service) withdrawn(ctx context.Context, q *db.Queries, x right, w db.Withdrawal) (paper.Withdrawal, []back, error) {
	h := x.h
	out := declared(w, h.deal.Seller, h.set)
	out.Language, out.What, out.Renewal = languageOf(h.deal, h.set), describe(x.r), x.order == nil
	on := period.DayIn(h.zone, w.ReceivedAt)
	all, last, err := x.back(ctx, q, on)
	if err != nil {
		return out, nil, err
	}
	sum, err := sumsOf(ctx, q, all)
	if err != nil {
		return out, nil, err
	}
	if sum.money > 0 {
		out.Back, out.Moving, out.By = units(sum.money, sum.currency), sum.moving, on.AddDate(0, 0, moneyDays)
		rows, err := q.PaymentsToGiveBack(ctx, db.PaymentsToGiveBackParams{SellerID: h.deal.Seller.ID, CustomerID: h.org.ID})
		if err != nil {
			return out, nil, err
		}
		for _, p := range rows {
			if slices.ContainsFunc(all, func(b back) bool { return b.invoice.Number != nil && *b.invoice.Number == p.Number }) {
				out.To = strings.TrimSuffix(wayText(db.SetAttemptParams{WayKind: p.WayKind, WayBrand: p.WayBrand, WayLast4: p.WayLast4}), ", ")
			}
		}
	}
	if days := period.Days(x.since, last.AddDate(0, 0, 1)); (days > 0 || x.keepsFee()) && sum.kept > 0 {
		out.Kept, out.Days, out.HadBack = units(sum.kept, sum.currency), int(days), x.keepsFee()
	}
	if x.r.Kind == "hosting" {
		out.Project = x.r.ProjectName
	}
	out.Reseller = x.r.Kind == sales.KindReselling && x.paid()
	if x.domain != nil {
		out.What += ", " + describe(*x.domain)
	}
	if x.paid() && x.name != nil && (x.has() || x.name.Brought && x.name.State == "asked") {
		out.Stays, out.Registered = x.name.Brought, x.name.EndsAt
		out.Domain, out.Taken, out.Move = x.name.Name, x.name.CodeReadAt != nil, s.cfg.PublicURL+"/panel/domains/"+h.org.ID.String()+"/"+x.name.ID.String()
	}
	return out, all, nil
}

// undo ends what somebody withdrew from, takes the bills back, and writes to them. The caller
// holds the customer.
func (s *Service) undo(ctx context.Context, tx pgx.Tx, q *db.Queries, x right, w db.Withdrawal, by *form.Caller) (paper.Withdrawal, error) {
	h, now := x.h, x.h.now
	letter, all, err := s.withdrawn(ctx, q, x, w)
	if err != nil {
		return letter, err
	}
	// A domain stays for a day, so that they can take it along. Without a sign-in, they had that.
	goes := now
	var user *uuid.UUID
	if by != nil {
		user, goes = &by.User, now.Add(stopsAfter)
		letter.Goes = goes.In(h.zone)
	}
	if x.r.ProjectID != nil && letter.Project != "" {
		if letter.Take, err = s.takeAlong(ctx, q, *x.r.ProjectID); err != nil {
			return letter, err
		}
		if h.set.removeFrom != nil && letter.Take != "" {
			day := h.today.AddDate(0, 0, h.set.removeAfter)
			letter.Until = &day
		}
	}
	if _, err := s.giveBack(ctx, tx, q, h.org, all, letter.CreditReason, user); err != nil {
		return letter, err
	}
	// The extras first: what they gave goes with the plan.
	ends := []db.LivingSubscriptionsRow{x.r}
	if x.r.Kind == "hosting" {
		ends = append(h.with(x.r), x.r)
	}
	if x.domain != nil {
		ends = append(ends, *x.domain)
	}
	switch {
	case x.name == nil:
	case !x.paid():
		if _, err := q.LapseDomainOfOrder(ctx, db.LapseDomainOfOrderParams{OrderID: x.order.ID, Now: now}); err != nil {
			return letter, err
		}
	default:
		if err := q.DomainGoesBack(ctx, db.DomainGoesBackParams{SubscriptionID: x.name.SubscriptionID, At: goes, Why: "withdrawn", Now: now}); err != nil {
			return letter, err
		}
	}
	for _, one := range ends {
		details, err := s.cfg.Sales.End(ctx, tx, q, one.Subscription, h.org, sales.End{Now: now, How: sales.EndWithdrawn, By: user, Reason: letter.Reason()})
		if err != nil {
			return letter, err
		}
		event := audit.Event{Action: audit.ActionWithdrawn, ActorUserID: user, TargetType: "customer", TargetID: h.org.ID.String(), Details: details}
		if by != nil {
			event.ActorIP = &by.IP
		}
		if _, err := audit.Append(ctx, q, now, event); err != nil {
			return letter, err
		}
	}
	if !x.paid() {
		// Nobody waits for the transfer any more.
		if err := q.LapseOrder(ctx, db.LapseOrderParams{ID: x.order.ID, Now: now}); err != nil {
			return letter, err
		}
	}
	if err := q.WithdrawalDone(ctx, db.WithdrawalDoneParams{ID: w.ID, Currency: cmp.Or(letter.Back.GetCurrency(), x.r.ProductPrice.Currency), Back: letter.Back.GetUnits()}); err != nil {
		return letter, err
	}
	subject, text := letter.Done()
	_, err = s.write(ctx, tx, q, h.org.ID, subject, text)
	return letter, err
}

// stopWithdrawn carries out a withdrawal without a sign-in, a day after it came in.
func (s *Service) stopWithdrawn(ctx context.Context, id uuid.UUID) error {
	seen, err := s.store.Queries().GetWithdrawal(ctx, id)
	if err != nil || seen.State != withdrawalWaits || seen.CustomerID == nil {
		return err
	}
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, *seen.CustomerID)
		if err != nil {
			return err
		}
		w, err := q.LockWithdrawal(ctx, id)
		if err != nil || w.State != withdrawalWaits {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		// Whether they may is about the day on which it came in.
		then := h
		then.today = period.DayIn(h.zone, w.ReceivedAt)
		rights, err := rightsOf(ctx, q, then)
		if err != nil {
			return err
		}
		rights = whole(rights, orderNumbers.FindAllString(strings.ToUpper(w.Contract), 5))
		i := slices.IndexFunc(rights, func(x right) bool { return slices.Contains(x.chain, *w.SubscriptionID) })
		if i < 0 {
			// It has ended meanwhile.
			return q.DropWaitingWithdrawal(ctx, db.DropWaitingWithdrawalParams{SubscriptionID: *w.SubscriptionID, Now: h.now})
		}
		x := rights[i]
		x.h.today = h.today
		_, err = s.undo(ctx, tx, q, x, w, nil)
		return err
	})
	if err != nil {
		return err
	}
	return s.sendMoney(ctx, id)
}

// asOf returns the customer as on the day on which something came in on the page, and that. Whoever
// withdrew in time did so, however long it takes until somebody reads it.
func asOf(ctx context.Context, q *db.Queries, h having, id string) (having, *db.Withdrawal, error) {
	if id == "" {
		return h, nil, nil
	}
	at, err := uuid.Parse(id)
	if err != nil {
		return h, nil, errNoWithdrawal
	}
	w, err := q.LockWithdrawal(ctx, at)
	if store.IsNotFound(err) || err == nil && (w.State != withdrawalOpen || w.CustomerID == nil || *w.CustomerID != h.org.ID) {
		return h, nil, errNoWithdrawal
	}
	h.today = period.DayIn(h.zone, w.ReceivedAt)
	return h, &w, err
}

// ListRights implements the WithdrawalService.
func (s *Service) ListRights(ctx context.Context, req *billingv1.ListRightsRequest) (*billingv1.ListRightsResponse, error) {
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	out := &billingv1.ListRightsResponse{}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if c := connect.CodeOf(err); err != nil && c == connect.CodeFailedPrecondition {
			return nil // nobody sells here yet
		}
		if err != nil {
			return err
		}
		waits, err := q.WaitingWithdrawals(ctx, id)
		if err != nil {
			return err
		}
		for _, w := range waits {
			out.Waiting = append(out.Waiting, &billingv1.WaitingWithdrawal{Id: w.ID.String(), ReceivedAt: timestamppb.New(w.ReceivedAt), StopsAt: timestamppb.New(*w.StopsAt), What: w.What, Name: w.Name})
		}
		then, came, err := asOf(ctx, q, h, req.GetWithdrawalId())
		if err != nil {
			return err
		}
		on := db.Withdrawal{ReceivedAt: h.now}
		if came != nil {
			on = *came
		}
		rights, err := rightsOf(ctx, q, then)
		if err != nil {
			return err
		}
		for _, x := range rights {
			if slices.ContainsFunc(waits, func(w db.Withdrawal) bool { return slices.Contains(x.chain, *w.SubscriptionID) }) {
				continue
			}
			l, _, err := s.withdrawn(ctx, q, x, on)
			if err != nil {
				return err
			}
			m := &billingv1.Right{SubscriptionId: x.r.Subscription.ID.String(), Until: timestamppb.New(x.until), Back: l.Back, Kept: l.Kept, KeptForBack: l.HadBack, ProjectName: l.Project, Renewal: x.order == nil, DomainName: l.Domain, DomainTaken: l.Taken, DomainStays: l.Stays}
			if x.domain == nil && x.name == nil {
				if i := slices.IndexFunc(rights, func(o right) bool { return o.name != nil && o.order == x.order && o.order != nil }); i >= 0 {
					m.KeepsDomain = rights[i].name.Name
				}
			}
			out.Rights = append(out.Rights, m)
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "list from what a customer can withdraw", err)
	}
	return out, nil
}

// WithdrawFrom implements the WithdrawalService.
func (s *Service) WithdrawFrom(ctx context.Context, req *billingv1.WithdrawFromRequest) (*billingv1.WithdrawFromResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, sub, err := ids(req.GetCustomerId(), req.GetSubscriptionId(), errNoSubscription)
	if err != nil {
		return nil, err
	}
	var w db.Withdrawal
	var letter paper.Withdrawal
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		h, err := s.having(ctx, q, org)
		if err != nil {
			return err
		}
		r, err := h.one(sub)
		if err != nil {
			return err
		}
		then, came, err := asOf(ctx, q, h, req.GetWithdrawalId())
		if err != nil {
			return err
		}
		rights, err := rightsOf(ctx, q, then)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rights, func(x right) bool { return x.r.Subscription.ID == sub })
		if i < 0 {
			return errNoRight
		}
		rights[i].h.today = h.today
		who, err := q.GetUser(ctx, by.User)
		if err != nil {
			return err
		}
		contract := describe(r)
		if o := rights[i].order; o != nil {
			contract += ", " + o.Number
		}
		if err := q.DropWaitingWithdrawal(ctx, db.DropWaitingWithdrawalParams{SubscriptionID: sub, Now: h.now}); err != nil {
			return err
		}
		if came != nil {
			w = *came // it has its receipt already
		} else {
			if w, err = q.InsertWithdrawal(ctx, db.InsertWithdrawalParams{SellerID: h.deal.Seller.ID, BrandID: h.org.BrandID, Now: h.now, How: inPanel, ByUser: &by.User, Name: who.Name, Contract: contract, Email: who.Email, Language: languageOf(h.deal, h.set)}); err != nil {
				return err
			}
			if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventWithdrawal, Subject: w.ID.String()}); err != nil {
				return err
			}
		}
		if err := q.SetWithdrawal(ctx, db.SetWithdrawalParams{ID: w.ID, State: withdrawalOpen, CustomerID: &org.ID, SubscriptionID: &sub, What: describe(r)}); err != nil {
			return err
		}
		letter, err = s.undo(ctx, tx, q, rights[i], w, &by)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "withdraw from what somebody ordered", err)
	}
	// It is done, whatever becomes of this: what is still to go back is tried again.
	if err := s.sendMoney(ctx, w.ID); err != nil {
		s.log.WarnContext(ctx, "send money back after a withdrawal", "withdrawal", w.ID, "error", err)
	}
	return &billingv1.WithdrawFromResponse{Back: letter.Back}, nil
}

// RefuseWithdrawal implements the WithdrawalService.
func (s *Service) RefuseWithdrawal(ctx context.Context, req *billingv1.RefuseWithdrawalRequest) (*billingv1.RefuseWithdrawalResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetId(), errNoWithdrawal)
	if err != nil {
		return nil, err
	}
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		n, err := q.RefuseWithdrawal(ctx, db.RefuseWithdrawalParams{ID: id, CustomerID: customer})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoWithdrawal
		}
		w, err := q.GetWithdrawal(ctx, id)
		if err != nil {
			return err
		}
		if err := by.Record(ctx, q, audit.ActionWithdrawalRefused, "customer", customer, s.now(), map[string]string{"customer": org.Name, "product": w.What}); err != nil {
			return err
		}
		w.Language = paper.Usual
		return s.tell(ctx, tx, q, w.SellerID, "Innkeeper: a withdrawal was not "+org.Name+"'s",
			"On the page that needs no sign-in, somebody withdrew from "+w.What+" of "+org.Name+". The customer says that it was not them, so it goes on. If you think otherwise, talk to them:\n\n"+
				s.cfg.PublicURL+"/console/customers/"+org.ID.String()+"\n\n"+declared(w, db.Seller{}, settings{}).Lines())
	})
	if err != nil {
		return nil, s.fail(ctx, "refuse a withdrawal", err)
	}
	return &billingv1.RefuseWithdrawalResponse{}, nil
}

// sendMoney sends back what a withdrawal gives back, to the way with which it was paid. What did
// not come through a payment service takes a transfer by the staff, who hear of it.
func (s *Service) sendMoney(ctx context.Context, id uuid.UUID) error {
	seen, err := s.store.Queries().GetWithdrawal(ctx, id)
	if err != nil || seen.State != withdrawalDone || seen.Sent >= seen.Back || seen.ToSend || seen.CustomerID == nil {
		return err
	}
	var refunds []db.GatewayRefund
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, *seen.CustomerID)
		if err != nil {
			return err
		}
		w, err := q.LockWithdrawal(ctx, id)
		if err != nil || w.State != withdrawalDone || w.ToSend {
			return err
		}
		credit, err := creditOf(ctx, q, w.SellerID, org.ID, w.Currency)
		if err != nil {
			return err
		}
		rows, err := q.PaymentsToGiveBack(ctx, db.PaymentsToGiveBackParams{SellerID: w.SellerID, CustomerID: org.ID})
		if err != nil {
			return err
		}
		now, rest := s.now(), w.Back-w.Sent
		for _, p := range rows { // the last one first
			n := min(rest, credit, p.LeftOfIt)
			if p.Currency != w.Currency || n <= 0 {
				continue
			}
			a, err := q.GetAttempt(ctx, p.ID)
			if err != nil {
				return err
			}
			r, err := s.leaves(ctx, q, w.SellerID, uuid.NewSHA1(w.ID, fmt.Appendf(nil, "%s after %d", p.ID, w.Sent)), a, amount(n, w.Currency), nil, refundNew, w.ByUser, now)
			if err != nil {
				return err
			}
			if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionGivenBack, ActorUserID: w.ByUser, TargetType: "customer", TargetID: org.ID.String(), Details: map[string]string{
				"customer": org.Name, "amount": amount(n, w.Currency).String(), "number": p.Number, "payment": *a.PaymentID,
			}}); err != nil {
				return err
			}
			refunds, rest, credit, w.Sent = append(refunds, r), rest-n, credit-n, w.Sent+n
		}
		set := db.WithdrawalSentParams{ID: id, Sent: w.Sent, Back: w.Back}
		if rest > 0 {
			moving, err := q.CustomerHasMoving(ctx, org.ID)
			if err != nil {
				return err
			}
			if !moving {
				// What is left did not come through a payment service, or never came.
				rest = min(rest, max(credit, 0))
				set.Back, set.ToSend = w.Sent+rest, rest > 0
			}
		}
		if err := q.WithdrawalSent(ctx, set); err != nil || !set.ToSend {
			return err
		}
		a := amount(rest, w.Currency).String()
		why := org.Name + " withdrew from " + w.What
		if w.How == howHost {
			why = w.What + " could not be had, so " + org.Name + " gets the money for it back"
		}
		return s.tell(ctx, tx, q, w.SellerID, "Innkeeper: send "+a+" back to "+org.Name,
			why+". "+a+" of theirs did not come through a payment service, so send it back with a transfer, by "+w.ReceivedAt.AddDate(0, 0, moneyDays).Format("2 January 2006")+" at the latest. Then write that down on the customer's page:\n\n"+
				s.cfg.PublicURL+"/console/customers/"+org.ID.String()+"\n")
	})
	if err != nil {
		return err
	}
	for _, r := range refunds {
		// If there is no answer now, it is tried again with all others.
		if err := s.carryBack(ctx, r); err != nil && !errors.Is(err, pay.ErrLater) {
			return err
		}
	}
	return nil
}

// receiptOf sends the receipt of a withdrawal, for a job.
func (s *Service) receiptOf(ctx context.Context, id uuid.UUID) error {
	q := s.store.Queries()
	w, err := q.GetWithdrawal(ctx, id)
	if store.IsNotFound(err) || err == nil && w.ConfirmedAt != nil {
		return nil
	}
	if err != nil {
		return err
	}
	seller, set, ok, err := s.cancelPage(ctx, q, w.BrandID)
	if err != nil {
		return err
	}
	if !ok {
		return jobs.GiveUp(errNoSeller)
	}
	m := mailer.Email{To: w.Email, From: hostName(seller), ReplyTo: seller.Email, Language: w.Language}
	m.Subject, m.Text = declared(w, seller, set).Receipt()
	err = s.cfg.Send(ctx, w.BrandID, m)
	done := db.ReceiptOfWithdrawalParams{ID: id}
	var why *mailer.Error
	switch {
	case err == nil:
		at := s.now()
		done.ConfirmedAt = &at
	case errors.As(err, &why):
		done.Problem = why.Reason
	default:
		return err
	}
	if saved := q.ReceiptOfWithdrawal(context.WithoutCancel(ctx), done); saved != nil {
		s.log.ErrorContext(ctx, "write down what became of a receipt", "error", saved)
	}
	return err
}

// ListWithdrawals implements the WithdrawalService.
func (s *Service) ListWithdrawals(ctx context.Context, _ *billingv1.ListWithdrawalsRequest) (*billingv1.ListWithdrawalsResponse, error) {
	q := s.store.Queries()
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListWithdrawals(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list withdrawals", err)
	}
	out := &billingv1.ListWithdrawalsResponse{}
	for _, r := range rows {
		w := r.Withdrawal
		m := &billingv1.Withdrawal{
			Id: w.ID.String(), ReceivedAt: timestamppb.New(w.ReceivedAt), Name: w.Name, Contract: cmp.Or(w.What, w.Contract), Email: w.Email, CustomerName: r.CustomerName, MoneyBy: timestamppb.New(day(w.ReceivedAt).AddDate(0, 0, moneyDays)),
			Problem: w.Problem, Refused: w.State == withdrawalRefused, CarriedOut: w.State == withdrawalDone, NotToBeHad: w.How == howHost,
		}
		if w.CustomerID != nil {
			m.CustomerId = w.CustomerID.String()
		}
		if w.ToSend {
			m.ToSend = units(w.Back-w.Sent, w.Currency)
		}
		out.Withdrawals = append(out.Withdrawals, m)
	}
	return out, nil
}

// CloseWithdrawal implements the WithdrawalService.
func (s *Service) CloseWithdrawal(ctx context.Context, req *billingv1.CloseWithdrawalRequest) (*billingv1.CloseWithdrawalResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoWithdrawal
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.CloseWithdrawal(ctx, db.CloseWithdrawalParams{ID: id, Now: now, By: &by.User})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoWithdrawal
		}
		return by.Record(ctx, q, audit.ActionWithdrawalClosed, "withdrawal", id, now, nil)
	})
	if err != nil {
		return nil, s.fail(ctx, "close a withdrawal", err)
	}
	return &billingv1.CloseWithdrawalResponse{}, nil
}
