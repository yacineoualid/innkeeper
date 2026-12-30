// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/billing/unpaid"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// linkLasts is how long the address works at which a way to pay can be kept.
	linkLasts = 7 * 24 * time.Hour
	// takeFrom is the hour from which money is taken, where the seller is: whoever hears that
	// it did not work is awake.
	takeFrom = 8
	// leaveAlone is how long somebody has who is about to pay a bill themselves.
	leaveAlone = time.Hour
	// proofLasts is how long it is kept that somebody agreed. Banks can ask for 13 months.
	proofLasts = 14 * 31 * 24 * time.Hour
)

var (
	errNoWay      = connect.NewError(connect.CodeFailedPrecondition, "no way to pay is kept")
	errNoKeeping  = connect.NewError(connect.CodeFailedPrecondition, "no way to pay can be kept here now")
	errOtherWords = connect.NewError(connect.CodeFailedPrecondition, "the words that you agree to have changed. Open the page again")

	errBusy = errors.New("the customer is about to pay it")
)

func wayMessage(w db.WaysToPay) *billingv1.Way {
	return &billingv1.Way{
		Kind: w.Kind, Brand: w.Brand, Last4: w.Last4, EndsMonth: uint32(w.EndsMonth), EndsYear: uint32(w.EndsYear), //nolint:gosec // above zero, says the database
		AgreedAt: timestamppb.New(w.AgreedAt), AgreedText: w.AgreedText,
	}
}

// wayOf returns the way that a customer keeps and can pay a seller with now, or errNoWay.
func wayOf(ctx context.Context, q *db.Queries, seller, customer uuid.UUID) (db.PaymentService, db.WaysToPay, error) {
	p, err := offered(ctx, q, seller, customer)
	if errors.Is(err, errNoGateway) {
		return p, db.WaysToPay{}, errNoWay
	}
	if err != nil {
		return p, db.WaysToPay{}, err
	}
	w, err := q.GetWay(ctx, db.GetWayParams{CustomerID: customer, ServiceID: p.ID})
	if store.IsNotFound(err) {
		return p, w, errNoWay
	}
	return p, w, err
}

// ReadWay implements the WayService.
func (s *Service) ReadWay(ctx context.Context, req *billingv1.ReadWayRequest) (*billingv1.ReadWayResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q, out := s.store.Queries(), &billingv1.ReadWayResponse{}
	seller, set, err := sellerOf(ctx, q, customer, s.now())
	if err != nil {
		return nil, s.fail(ctx, "read the settings of bills", err)
	}
	out.Automatic = set.automatic
	if _, err := offered(ctx, q, seller.ID, customer); err == nil {
		out.Offered = s.cfg.PublicURL != ""
	} else if !errors.Is(err, errNoGateway) {
		return nil, s.fail(ctx, "read the payment service", err)
	}
	if _, w, err := wayOf(ctx, q, seller.ID, customer); err == nil {
		out.Way = wayMessage(w)
	} else if !errors.Is(err, errNoWay) {
		return nil, s.fail(ctx, "read a way to pay", err)
	}
	return out, nil
}

// AddWay implements the WayService.
func (s *Service) AddWay(ctx context.Context, req *billingv1.AddWayRequest) (*billingv1.AddWayResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	now, token := s.now(), ""
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := lock(ctx, q, customer); err != nil {
			return err
		}
		seller, err := sellers.IDOf(ctx, q, customer)
		if err != nil {
			return err
		}
		p, err := offered(ctx, q, seller, customer)
		if errors.Is(err, errNoGateway) || err == nil && s.cfg.PublicURL == "" {
			return errNoKeeping
		}
		if err != nil {
			return err
		}
		token, err = q.InsertKeepLink(ctx, db.InsertKeepLinkParams{ServiceID: p.ID, CustomerID: customer, Now: now, ExpiresAt: now.Add(linkLasts), By: &by.User})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "begin to keep a way to pay", err)
	}
	at, err := s.cfg.Brands.OfCustomer(ctx, s.store.Queries(), customer)
	if err != nil {
		return nil, s.fail(ctx, "read whose brand it is", err)
	}
	return &billingv1.AddWayResponse{Url: at.URL + "/pay/" + token, ExpiresAt: timestamppb.New(now.Add(linkLasts))}, nil
}

// RemoveWay implements the WayService.
func (s *Service) RemoveWay(ctx context.Context, req *billingv1.RemoveWayRequest) (*billingv1.RemoveWayResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	now := s.now()
	var service uuid.UUID
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		gone, err := q.RemoveWays(ctx, db.RemoveWaysParams{CustomerID: customer, Now: now})
		if err != nil {
			return err
		}
		if len(gone) == 0 {
			return errNoWay
		}
		service = gone[0].ServiceID
		return by.Record(ctx, q, audit.ActionWayRemoved, "customer", customer, now, map[string]string{"customer": org.Name, "way": wayName(gone[0])})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a way to pay", err)
	}
	// The service forgets it, too: now, or with the next look if it does not answer.
	p, err := s.store.Queries().PaymentServiceOf(ctx, service)
	if err == nil && p.KeySealed != nil {
		err = s.forget(ctx, p)
	}
	if err != nil {
		s.log.InfoContext(ctx, "the payment service could not forget a way to pay yet", "error", err)
	}
	return &billingv1.RemoveWayResponse{}, nil
}

// wayName is what the staff and the audit log have: "visa 4242".
func wayName(w db.WaysToPay) string {
	name := cmp.Or(w.Brand, w.Kind)
	if w.Last4 != "" {
		name += " " + w.Last4
	}
	return name
}

// forget has a service forget what is kept here no more, and drops old proofs.
func (s *Service) forget(ctx context.Context, p db.PaymentService) error {
	q := s.store.Queries()
	service, err := s.service(p)
	if err != nil {
		return err
	}
	ways, err := q.WaysToForget(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, w := range ways {
		if err := service.Forget(ctx, w.WayID); err != nil {
			return s.asked(ctx, p, err)
		}
		if err := q.ForgotWay(ctx, db.ForgotWayParams{ID: w.ID, Now: s.now()}); err != nil {
			return err
		}
	}
	payers, err := q.PayersToForget(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, payer := range payers {
		if err := service.ForgetPayer(ctx, payer); err != nil {
			return s.asked(ctx, p, err)
		}
		if err := q.DeletePayer(ctx, db.DeletePayerParams{ServiceID: p.ID, PayerID: payer}); err != nil {
			return err
		}
	}
	if _, err := q.DropOldWays(ctx, s.now().Add(-proofLasts)); err != nil {
		return err
	}
	_, err = q.DropOldKeepLinks(ctx, s.now().Add(-linkLasts))
	return err
}

// payer is a customer's entry at the service, which is made the first time that it is needed.
func (s *Service) payer(ctx context.Context, service pay.Service, p db.PaymentService, customer uuid.UUID) (string, error) {
	q := s.store.Queries()
	id, err := q.GetPayer(ctx, db.GetPayerParams{ServiceID: p.ID, CustomerID: customer})
	if err == nil || !store.IsNotFound(err) {
		return id, err
	}
	who := pay.Customer{ID: customer}
	if b, err := q.GetBuyer(ctx, customer); err == nil {
		who.Email = b.Buyer.Email
	} else if !store.IsNotFound(err) {
		return "", err
	}
	if who.Email == "" {
		people, err := q.ListMembers(ctx, customer)
		if err != nil {
			return "", err
		}
		for _, m := range people {
			if m.Role == auth.CustomerOwner {
				who.Email = m.Email
				break
			}
		}
	}
	if id, err = service.Payer(ctx, who); err != nil {
		return "", s.asked(ctx, p, err)
	}
	if err := q.InsertPayer(ctx, db.InsertPayerParams{ServiceID: p.ID, CustomerID: customer, PayerID: id}); err != nil {
		return "", err
	}
	// Somebody may have been faster: then theirs is the one.
	return q.GetPayer(ctx, db.GetPayerParams{ServiceID: p.ID, CustomerID: customer})
}

// agreed is what somebody agreed to who has a way kept, when and from where.
type agreed struct {
	text string
	at   time.Time
	ip   *netip.Addr
}

func peer(ctx context.Context) *netip.Addr {
	if ip := auth.PeerAddr(ctx); ip.IsValid() {
		return &ip
	}
	return nil
}

// keep writes down that a way to pay is kept, in the place of the one before, and tells the
// customer. The caller holds the customer.
func (s *Service) keep(ctx context.Context, tx pgx.Tx, q *db.Queries, org db.Organization, service uuid.UUID, way pay.Way, a agreed, now time.Time) error {
	if _, err := q.WayOfService(ctx, db.WayOfServiceParams{ServiceID: service, WayID: way.ID}); err == nil || !store.IsNotFound(err) {
		return err // it is kept already
	}
	seller, set, err := sellerOf(ctx, q, org.ID, now)
	if err != nil {
		return err
	}
	if _, err := q.RemoveWays(ctx, db.RemoveWaysParams{CustomerID: org.ID, Now: now}); err != nil {
		return err
	}
	id, err := q.InsertWay(ctx, db.InsertWayParams{
		ServiceID: service, CustomerID: org.ID, WayID: way.ID, Kind: cut(way.Kind, 40), Brand: cut(way.Brand, 40), Last4: cut(way.Last4, 10), EndsMonth: int32(way.Month), EndsYear: int32(way.Year), //nolint:gosec // of a date
		AgreedText: a.text, AgreedAt: a.at, AgreedOn: dayOf(set, seller, a.at), AgreedIp: a.ip,
	})
	if err != nil {
		return err
	}
	w, err := q.WayByID(ctx, id)
	if err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionWayKept, ActorIP: a.ip, TargetType: "customer", TargetID: org.ID.String(), Details: map[string]string{"customer": org.Name, "way": wayName(w)},
	}); err != nil {
		return err
	}
	return s.wayLetter(ctx, tx, q, org.ID, paper.TakenLetter{Way: wayMessage(w), Link: s.cfg.PublicURL + "/panel/bills"}, now)
}

// wayLetter writes to a customer's owners about the way that they keep, in their language.
func (s *Service) wayLetter(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, l paper.TakenLetter, now time.Time) error {
	deal, set, _, err := readDeal(ctx, q, customer, now)
	if err != nil {
		return err
	}
	l.Language, l.Host = languageOf(deal, set), cmp.Or(deal.Seller.TradeName, deal.Seller.LegalName)
	subject, text := l.Letter()
	_, err = s.write(ctx, tx, q, customer, subject, text)
	return err
}

// keeping is the page for keeping a way to pay without a bill. It returns the bills, too, that
// are late and that its words name.
func (s *Service) keeping(ctx context.Context, q *db.Queries, l db.KeepLink) (*billingv1.ReadPayPageResponse, []uuid.UUID, error) {
	seller, set, err := sellerOf(ctx, q, l.CustomerID, s.now())
	if err == nil {
		seller, err = brands.SellerFor(ctx, q, seller, l.CustomerID)
	}
	if err != nil {
		return nil, nil, err
	}
	out := &billingv1.ReadPayPageResponse{Keeping: true, Host: cmp.Or(seller.TradeName, seller.LegalName), Language: set.language, State: billingv1.PayState_PAY_STATE_CLOSED}
	if b, err := q.GetBuyer(ctx, l.CustomerID); err == nil && b.Buyer.Language != "" {
		out.Language = b.Buyer.Language
	} else if err != nil && !store.IsNotFound(err) {
		return nil, nil, err
	}
	if l.DoneAt != nil {
		out.State = billingv1.PayState_PAY_STATE_SETTLED
		return out, nil, nil
	}
	p, err := offered(ctx, q, seller.ID, l.CustomerID)
	if errors.Is(err, errNoGateway) || err == nil && p.ID != l.ServiceID {
		return out, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	// The sum says nothing here. The currency decides which ways are shown.
	currency, err := q.CurrencyOfCustomer(ctx, l.CustomerID)
	if store.IsNotFound(err) || err == nil && currency == "" {
		currency, err = seller.Currency, nil // they have nothing yet
	}
	if err != nil {
		return nil, nil, err
	}
	c, err := s.stripe(p.PublicKey, "").Checkout(amount(1_000_000, currency))
	if err != nil {
		return out, nil, nil //nolint:nilerr // the service does not take this currency
	}
	out.State, out.Trial, out.KeepText = billingv1.PayState_PAY_STATE_OPEN, !p.Real, paper.Agreement(out.Language, out.Host)
	late, err := s.takeable(ctx, q, l.CustomerID)
	if err != nil {
		return nil, nil, err
	}
	open, named := make([]paper.Open, len(late)), make([]uuid.UUID, len(late))
	for i, b := range late {
		named[i] = b.ID
		open[i] = paper.Open{Number: b.Number, Owed: units(b.Owed, b.Currency)}
	}
	out.KeepText += paper.LateToo(out.Language, open)
	out.Checkout = &billingv1.Checkout{Service: c.Service, Script: c.Script, Key: c.Key, Currency: c.Currency}
	return out, named, nil
}

// beginKeeping gets it ready that a way is kept without a bill.
func (s *Service) beginKeeping(ctx context.Context, l db.KeepLink, text string) (string, error) {
	q := s.store.Queries()
	page, named, err := s.keeping(ctx, q, l)
	if err != nil {
		return "", err
	}
	if page.State != billingv1.PayState_PAY_STATE_OPEN {
		return "", errNoKeeping
	}
	if text != page.KeepText {
		return "", errOtherWords
	}
	p, err := q.PaymentServiceOf(ctx, l.ServiceID)
	if err != nil {
		return "", err
	}
	service, err := s.service(p)
	if err != nil {
		return "", err
	}
	var k pay.Kept
	if l.SetupID != nil {
		k, err = service.LookKept(ctx, *l.SetupID)
	} else {
		var payer string
		if payer, err = s.payer(ctx, service, p, l.CustomerID); err == nil {
			k, err = service.Keep(ctx, payer, l.Token)
		}
	}
	if err != nil {
		return "", s.asked(ctx, p, err)
	}
	return k.ForBrowser, q.BeginKeepLink(ctx, db.BeginKeepLinkParams{
		Token: l.Token, SetupID: k.ID, AgreedText: text, Now: s.now(), Ip: peer(ctx), LateBills: named,
	})
}

// finishKeeping asks the service whether a way is kept now, and writes it down.
func (s *Service) finishKeeping(ctx context.Context, l db.KeepLink) error {
	if l.SetupID == nil || l.DoneAt != nil {
		return nil
	}
	q := s.store.Queries()
	p, err := q.PaymentServiceOf(ctx, l.ServiceID)
	if err != nil || p.KeySealed == nil {
		return err
	}
	service, err := s.service(p)
	if err != nil {
		return err
	}
	k, err := service.LookKept(ctx, *l.SetupID)
	if err != nil {
		return s.asked(ctx, p, err)
	}
	if k.Way == nil {
		return nil
	}
	now := s.now()
	var named []uuid.UUID
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, l.CustomerID)
		if err != nil {
			return err
		}
		l, err := q.LockKeepLink(ctx, l.Token)
		if err != nil || l.DoneAt != nil || l.AgreedAt == nil {
			return err // somebody else was here
		}
		named = l.LateBills
		if err := s.keep(ctx, tx, q, org, p.ID, *k.Way, agreed{l.AgreedText, *l.AgreedAt, l.AgreedIp}, now); err != nil {
			return err
		}
		return q.FinishKeepLink(ctx, db.FinishKeepLinkParams{Token: l.Token, Now: now})
	})
	if err != nil || len(named) == 0 {
		return err
	}
	// The way is kept. What goes wrong from here is about the bills, and they hear of that.
	if err := s.takeLate(ctx, l.CustomerID, named); err != nil {
		s.log.ErrorContext(ctx, "take what is late with a new way to pay", "customer", l.CustomerID, "error", err)
	}
	return nil
}

// tryAgain returns the day on which money is taken once more, after a bank refused. False for
// no more: a way that is refused for good is not tried again, and neither is a direct debit.
func (set settings) tryAgain(t db.TriesOfRow) (time.Time, bool) {
	if t.Result != string(pay.Again) || t.Kind != "card" && t.Kind != "link" {
		return time.Time{}, false
	}
	return unpaid.Again(period.DayIn(set.place, t.FirstAt), int(t.Tries))
}

// takes says whether a bill will be paid by itself, on which day and with what.
func takes(ctx context.Context, q *db.Queries, i db.Invoice, owed int64, set settings, today time.Time) (*time.Time, *billingv1.Way, error) {
	if !set.automatic || i.CustomerID == nil || i.Kind == kindCreditNote || i.DueOn == nil || owed <= 0 {
		return nil, nil, nil
	}
	_, w, err := wayOf(ctx, q, i.SellerID, *i.CustomerID)
	if errors.Is(err, errNoWay) || err == nil && i.DueOn.Before(w.AgreedOn) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	on := *i.DueOn
	tried, err := q.TriesOf(ctx, []uuid.UUID{i.ID})
	if err != nil {
		return nil, nil, err
	}
	if len(tried) > 0 {
		var more bool
		if on, more = set.tryAgain(tried[0]); !more {
			return nil, nil, nil
		}
	}
	if on.Before(today) {
		on = today
	}
	return &on, wayMessage(w), nil
}

// takeWith writes down that a bill is to be paid with the way that its customer keeps. now
// says that they asked for it, or ordered what it is for. The caller holds the customer.
func (s *Service) takeWith(ctx context.Context, q *db.Queries, customer, id uuid.UUID, asked bool, now time.Time) (db.PaymentAttempt, error) {
	var none db.PaymentAttempt
	i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
	if store.IsNotFound(err) || err == nil && (i.Number == nil || i.Kind == kindCreditNote) {
		return none, errNoInvoice
	}
	if err != nil {
		return none, err
	}
	p, w, err := wayOf(ctx, q, i.SellerID, customer)
	if err != nil {
		return none, err
	}
	owed, err := owedFor(ctx, q, id)
	if err != nil {
		return none, err
	}
	if owed <= 0 {
		return none, errNothingOwed
	}
	if _, err := s.stripe(p.PublicKey, "").Checkout(amount(owed, i.Currency)); err != nil {
		return none, errNotOnline
	}
	a, err := q.OpenAttempt(ctx, id)
	if store.IsNotFound(err) {
		return q.InsertAttempt(ctx, db.InsertAttemptParams{ServiceID: p.ID, CustomerID: customer, InvoiceID: id, Currency: i.Currency, Amount: owed, Real: p.Real, WayID: &w.ID, Now: now})
	}
	switch {
	case err != nil:
		return none, err
	case a.State == string(pay.Moving):
		return none, errMoving
	case a.WayID != nil && *a.WayID == w.ID && a.TakenAt == nil && a.Amount == owed && a.ServiceID == p.ID:
		return a, nil // it is about to be done
	case !asked && a.WayID == nil && now.Sub(a.CreatedAt) < leaveAlone:
		return none, errBusy
	}
	return a, errStale
}

// take has a bill paid with the way that is kept, and returns the attempt that does it.
func (s *Service) take(ctx context.Context, customer, invoice uuid.UUID, asked bool) (a db.PaymentAttempt, err error) {
	for range 3 {
		err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
			if _, err := lock(ctx, q, customer); err != nil {
				return err
			}
			a, err = s.takeWith(ctx, q, customer, invoice, asked, s.now())
			return err
		})
		if !errors.Is(err, errStale) {
			return a, err
		}
		if err := s.finish(ctx, a); err != nil {
			return a, err
		}
	}
	return a, err
}

// carryOut takes the money of an attempt that Innkeeper makes by itself. It can be called
// again after a lost answer, and then goes on where it was.
func (s *Service) carryOut(ctx context.Context, a db.PaymentAttempt) error {
	q := s.store.Queries()
	p, err := q.PaymentServiceOf(ctx, a.ServiceID)
	if err != nil {
		return err
	}
	w, err := q.WayByID(ctx, *a.WayID)
	if err != nil {
		return err
	}
	owed, err := owedFor(ctx, q, a.InvoiceID)
	if err != nil {
		return err
	}
	if p.KeySealed == nil || a.CustomerID == nil || w.RemovedAt != nil && a.PaymentID == nil || owed != a.Amount && a.PaymentID == nil {
		return s.finish(ctx, a) // it is not to be done any more
	}
	service, err := s.service(p)
	if err != nil {
		return err
	}
	var payment pay.Payment
	if a.PaymentID == nil {
		payer, err := s.payer(ctx, service, p, *a.CustomerID)
		if err != nil {
			return err
		}
		i, err := q.GetInvoice(ctx, a.InvoiceID)
		if err != nil {
			return err
		}
		if payment, err = service.Begin(ctx, pay.Order{
			Ref: pay.Ref{Attempt: a.ID, Invoice: a.InvoiceID, Customer: *a.CustomerID}, Amount: amount(a.Amount, a.Currency), Number: *i.Number, Payer: payer,
		}); err != nil {
			return s.asked(ctx, p, err)
		}
		if err := q.NameAttempt(ctx, db.NameAttemptParams{ID: a.ID, PaymentID: payment.ID}); err != nil {
			return err
		}
		a.PaymentID = &payment.ID
	} else if payment, err = service.Look(ctx, *a.PaymentID); err != nil {
		return s.asked(ctx, p, err)
	}
	if payment.State == pay.Open && payment.Refusal == nil {
		if w.RemovedAt != nil || owed != a.Amount {
			return s.finish(ctx, a)
		}
		taken, err := service.Take(ctx, payment.ID, w.WayID, a.ID)
		switch {
		case err == nil:
			payment = taken
		case errors.Is(err, pay.ErrLater), errors.Is(err, pay.ErrKey), errors.Is(err, pay.ErrRight), ctx.Err() != nil:
			return s.asked(ctx, p, err)
		default:
			// The service does not do it at all, such as with a way that it does not have any
			// more. For the customer, that is a refusal, and the staff see the words.
			payment.Refusal = &pay.Refusal{Code: "not_possible", Text: err.Error(), Next: pay.Another}
			payment.Way = &pay.Way{ID: w.WayID, Kind: w.Kind, Brand: w.Brand, Last4: w.Last4}
		}
	}
	return s.settle(ctx, a, payment)
}

// takeDue has all bills of a seller paid that are due, of customers who keep a way to pay, and goes on
// with what was begun. One with whom it fails does not keep the others from it.
func (s *Service) takeDue(ctx context.Context, seller db.Seller, set settings) error {
	q, now := s.store.Queries(), s.now()
	r, err := gateway(ctx, q, seller.ID)
	if errors.Is(err, errNoGateway) || err == nil && !usable(r.PaymentService) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed []error
	if today := dayOf(set, seller, now); set.automatic && now.In(set.place).Hour() >= takeFrom {
		bills, err := q.BillsToTake(ctx, db.BillsToTakeParams{ServiceID: r.PaymentService.ID, Today: today})
		if err != nil {
			return err
		}
		for _, b := range bills {
			if b.Tries > 0 {
				if on, more := unpaid.Again(period.DayIn(set.place, b.FirstAt), int(b.Tries)); !more || on.After(today) {
					continue
				}
			}
			var known *connect.Error
			if _, err := s.take(ctx, b.CustomerID, b.ID, false); err != nil && !errors.Is(err, errBusy) && !errors.As(err, &known) {
				failed = append(failed, err)
			}
		}
	}
	todo, err := q.AttemptsToTake(ctx, r.PaymentService.ID)
	if err != nil {
		return err
	}
	for _, a := range todo {
		if err := s.carryOut(ctx, a); err != nil {
			failed = append(failed, err)
			if errors.Is(err, pay.ErrKey) || ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(failed...)
}

// took writes to the customer what came of it when Innkeeper took money by itself.
func (s *Service) took(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.PaymentAttempt, set db.SetAttemptParams, now time.Time) error {
	w, err := q.WayByID(ctx, *a.WayID)
	if err != nil {
		return err
	}
	i, err := q.GetInvoice(ctx, a.InvoiceID)
	if err != nil {
		return err
	}
	l := paper.TakenLetter{Way: wayMessage(w), Number: *i.Number, Sum: units(a.Amount, a.Currency), Link: s.cfg.PublicURL + "/panel/bills", Next: set.RefusalNext}
	switch {
	case set.State == string(pay.Paid):
		l.Next = ""
	case set.State == string(pay.Asked):
		l.Next = string(pay.See)
	case set.State != string(pay.Open) || l.Next == "":
		return nil // on its way, or over
	}
	if l.Next != "" {
		seller, rules, err := sellerWith(ctx, q, i.SellerID, now)
		if err != nil {
			return err
		}
		tried, err := q.TriesOf(ctx, []uuid.UUID{i.ID})
		if err != nil {
			return err
		}
		if len(tried) > 0 && rules.automatic {
			if on, more := rules.tryAgain(tried[0]); more {
				l.Again = &on
			}
			// They heard of the first refusal. The next ones are in the letters about late
			// bills, unless there is something new to say.
			if tried[0].Tries > 1 && l.Next == string(pay.Again) && (l.Again != nil || rules.lateFrom != nil) {
				return nil
			}
		}
		if err := q.ToldAbout(ctx, db.ToldAboutParams{InvoiceID: i.ID, Today: dayOf(rules, seller, now)}); err != nil {
			return err
		}
		token, err := q.GetPayLink(ctx, i.ID)
		if err != nil {
			return err
		}
		l.Link = s.cfg.PublicURL + "/pay/" + token
	}
	return s.wayLetter(ctx, tx, q, *a.CustomerID, l, now)
}

// PayWithWay implements the WayService.
func (s *Service) PayWithWay(ctx context.Context, req *billingv1.PayWithWayRequest) (*billingv1.PayWithWayResponse, error) {
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	a, err := s.take(ctx, customer, id, true)
	if err != nil {
		return nil, s.fail(ctx, "pay a bill with the way that is kept", payProblem(err))
	}
	if err := s.carryOut(ctx, a); errors.Is(err, pay.ErrLater) {
		return &billingv1.PayWithWayResponse{Result: billingv1.WayResult_WAY_RESULT_LATER}, nil // it goes on by itself
	} else if err != nil {
		return nil, s.fail(ctx, "pay a bill with the way that is kept", payProblem(err))
	}
	if a, err = s.store.Queries().GetAttempt(ctx, a.ID); err != nil {
		return nil, s.fail(ctx, "read what became of a payment", err)
	}
	out := &billingv1.PayWithWayResponse{Result: billingv1.WayResult_WAY_RESULT_REFUSED}
	switch {
	case a.State == string(pay.Paid):
		out.Result = billingv1.WayResult_WAY_RESULT_PAID
	case a.State == string(pay.Moving):
		out.Result = billingv1.WayResult_WAY_RESULT_MOVING
	case a.State == string(pay.Asked), a.RefusalNext == string(pay.See):
		out.Result = billingv1.WayResult_WAY_RESULT_ASKED
	}
	return out, nil
}

// lookAtWay sees what is new about a way that is kept: the bank sent a new card, or somebody
// removed it at the service.
func (s *Service) lookAtWay(ctx context.Context, service pay.Service, p db.PaymentService, id string) error {
	q := s.store.Queries()
	w, err := q.WayOfService(ctx, db.WayOfServiceParams{ServiceID: p.ID, WayID: id})
	if store.IsNotFound(err) || err == nil && w.CustomerID == nil {
		return nil
	}
	if err != nil {
		return err
	}
	now, err := service.LookWay(ctx, id)
	if errors.Is(err, pay.ErrGone) {
		_, err := q.RemoveWays(ctx, db.RemoveWaysParams{CustomerID: *w.CustomerID, Now: s.now()})
		return err
	}
	if err != nil {
		return err
	}
	return q.SetWay(ctx, db.SetWayParams{ID: w.ID, Kind: cut(now.Kind, 40), Brand: cut(now.Brand, 40), Last4: cut(now.Last4, 10), EndsMonth: int32(now.Month), EndsYear: int32(now.Year)}) //nolint:gosec // of a date
}
