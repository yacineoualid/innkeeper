// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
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
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	howPage = "page"

	// eventReceipt is a confirmation that is to go out. Its subject is the cancellation's ID.
	eventReceipt = "billing.cancellation"

	// cancelBurst and cancelRefill bound what comes in from one network, and cancelsADay what
	// comes in for one address.
	cancelBurst  = 10
	cancelRefill = 6 * time.Minute
	cancelsADay  = 5
	// strangersBurst and strangersRefill bound the emails to addresses that are no
	// customer's. More of them wait.
	strangersBurst  = 50
	strangersRefill = time.Minute
	// lookAgain is how often those that wait are looked at.
	lookAgain = time.Minute
	// cancellationsKept is for how long they can matter to a court: three years from the end
	// of the year, in Germany.
	cancellationsKept = 4 * 366 * 24 * time.Hour

	maxName, maxContract, maxReasonText = 120, 200, 1000
)

var errNoCancellation = connect.NewError(connect.CodeNotFound, "nobody has to look at this cancellation any more")

// cancelPage returns who sells here, or false if nobody does.
func (s *Service) cancelPage(ctx context.Context, q *db.Queries, brand uuid.UUID) (db.Seller, settings, bool, error) {
	who, err := q.SellerOfBrand(ctx, brand)
	if store.IsNotFound(err) {
		return db.Seller{}, settings{}, false, nil // the brand is gone
	}
	if err != nil {
		return db.Seller{}, settings{}, false, err
	}
	seller, set, err := sellerWith(ctx, q, who.ID, s.now())
	if err == nil {
		seller, err = brands.Seller(ctx, q, seller, brand)
	}
	if err == nil {
		var sells bool
		if sells, err = brands.SellsAt(ctx, q, brand); err == nil && !sells {
			return seller, set, false, nil
		}
	}
	if c := connect.CodeOf(err); err != nil && (c == connect.CodeFailedPrecondition || c == connect.CodeNotFound) {
		return seller, set, false, nil
	}
	return seller, set, err == nil, err
}

// Cancels says whether contracts can be ended at the address at which it is asked for.
func (s *Service) Cancels(ctx context.Context, q *db.Queries) (bool, error) {
	_, _, ok, err := s.cancelPage(ctx, q, brands.Here(ctx).ID)
	return ok, err
}

func hostName(s db.Seller) string { return cmp.Or(s.TradeName, s.LegalName) }

// ReadCancellationPage implements the CancellationService.
func (s *Service) ReadCancellationPage(ctx context.Context, _ *billingv1.ReadCancellationPageRequest) (*billingv1.ReadCancellationPageResponse, error) {
	seller, set, ok, err := s.cancelPage(ctx, s.store.Queries(), brands.Here(ctx).ID)
	if err != nil {
		return nil, s.fail(ctx, "see whether contracts are ended here", err)
	}
	if !ok {
		return &billingv1.ReadCancellationPageResponse{}, nil
	}
	language := set.language
	if slices.Contains([]string{"DE", "AT"}, seller.Country) {
		language = "de"
	}
	return &billingv1.ReadCancellationPageResponse{Offered: true, Host: hostName(seller), HostEmail: seller.Email, Language: language}, nil
}

// Cancel implements the CancellationService.
func (s *Service) Cancel(ctx context.Context, req *billingv1.CancelRequest) (*billingv1.CancelResponse, error) {
	row := db.InsertCancellationParams{SellerID: uuid.Nil, Extraordinary: req.GetExtraordinary(), Language: req.GetLanguage()}
	if !paper.Known(row.Language) {
		row.Language = paper.Usual
	}
	var err error
	for _, f := range []struct {
		to       *string
		what, in string
		least    int
		most     int
	}{
		{&row.Name, "your name", req.GetName(), 1, maxName},
		{&row.Identity, "your address", req.GetIdentity(), 0, maxContract},
		{&row.Contract, "the contract", req.GetContract(), 1, maxContract},
	} {
		if *f.to, err = form.Line(f.what, f.in, f.least, f.most); err != nil {
			return nil, err
		}
	}
	if row.Reason, err = form.Paragraphs("the reason", req.GetReason(), maxReasonText); err != nil {
		return nil, err
	}
	if row.Extraordinary && row.Reason == "" {
		return nil, form.Invalid("say why: to end a contract without notice, there has to be a good cause")
	}
	if !row.Extraordinary {
		row.Reason = ""
	}
	if row.Email, err = identity.CheckEmail(req.GetEmail()); err != nil {
		return nil, form.Invalid("enter an email address, such as name@example.com, for the confirmation")
	}
	q, now := s.store.Queries(), s.now()
	row.BrandID = brands.Here(ctx).ID
	seller, set, ok, err := s.cancelPage(ctx, q, row.BrandID)
	if err != nil {
		return nil, s.fail(ctx, "take a cancellation", err)
	}
	if !ok {
		return nil, errNoSeller
	}
	row.SellerID = seller.ID
	if req.GetEndsOn() != nil {
		on := day(req.GetEndsOn().AsTime())
		if on.Before(dayOf(set, seller, now)) || on.After(now.AddDate(10, 0, 0)) {
			return nil, form.Invalid("choose a day from today on, or as soon as possible")
		}
		row.WantedOn = &on
	}
	tooMany := connect.NewError(connect.CodeResourceExhausted, "too many cancellations came in from here: write an email to "+cmp.Or(seller.Email, hostName(seller)))
	peer := auth.PeerAddr(ctx)
	if ok, _ := s.cancels.Allow(peer); !ok {
		return nil, tooMany
	}
	row.Now = now
	emailed := false
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.CountCancellationsOf(ctx, db.CountCancellationsOfParams{Email: row.Email, Since: now.Add(-24 * time.Hour)})
		if err != nil {
			return err
		}
		if n >= cancelsADay {
			return tooMany
		}
		if emailed, err = s.cfg.Emails(ctx, q); err != nil {
			return err
		}
		id, err := q.InsertCancellation(ctx, row)
		if err != nil {
			return err
		}
		var ip *netip.Addr
		if peer.IsValid() {
			ip = &peer
		}
		_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionCancellationReceived, ActorIP: ip, TargetType: "cancellation", TargetID: id.String(), Details: map[string]string{"contract": row.Contract}})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "take a cancellation", err)
	}
	s.wakeCancels()
	r := receipt(db.Cancellation{
		ReceivedAt: now, Extraordinary: row.Extraordinary, Reason: row.Reason, Name: row.Name, Identity: row.Identity, Contract: row.Contract, Email: row.Email, WantedOn: row.WantedOn, Language: row.Language,
	}, seller, set)
	return &billingv1.CancelResponse{ReceivedAt: timestamppb.New(now), Text: r.Text(), Emailed: emailed}, nil
}

func receipt(c db.Cancellation, seller db.Seller, set settings) paper.Receipt {
	r := paper.Receipt{
		Language: c.Language, Host: hostName(seller), At: c.ReceivedAt.In(period.Zone(set.zone, seller.Country)), Extraordinary: c.Extraordinary,
		Reason: c.Reason, Name: c.Name, Identity: c.Identity, Contract: c.Contract, Mail: c.Email, On: c.WantedOn, What: c.What,
	}
	if c.EndsOn != nil {
		r.Last = *c.EndsOn
	}
	return r
}

func (s *Service) wakeCancels() {
	select {
	case s.cancelled <- struct{}{}:
	default:
	}
}

// RunCancellations looks at what came in on the public pages, until ctx ends. It is done apart
// from the answer, which then takes as long for somebody who is no customer.
func (s *Service) RunCancellations(ctx context.Context) {
	for {
		if err := s.LookAtCancellations(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look at cancellations", "error", err)
		}
		if err := s.LookAtWithdrawals(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look at withdrawals", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.cancelled:
		case <-time.After(lookAgain):
		}
	}
}

func (s *Service) LookAtCancellations(ctx context.Context) error {
	q := s.store.Queries()
	all, err := q.NewCancellations(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range all {
		if err := s.enter(ctx, c.ID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, q.DeleteOldCancellations(ctx, s.now().Add(-cancellationsKept)))...)
}

// enter ends the contract that a cancellation is about, if it is clear which one that is.
// Otherwise the staff hear of it. The confirmation goes out in both cases.
func (s *Service) enter(ctx context.Context, id uuid.UUID) error {
	q := s.store.Queries()
	c, err := q.GetCancellation(ctx, id)
	if err != nil {
		return err
	}
	customers, err := q.CustomersOfAddress(ctx, db.CustomersOfAddressParams{SellerID: c.SellerID, Email: c.Email})
	if err != nil {
		return err
	}
	if len(customers) == 0 {
		// An email to a stranger, with words that somebody chose. Too many of them wait.
		if ok, _ := s.strangers.AllowPerson(uuid.Nil); !ok {
			return nil
		}
	}
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// The customers first, as wherever something of theirs changes.
		var all []having
		for _, id := range customers {
			org, err := lock(ctx, q, id)
			if connect.CodeOf(err) == connect.CodeNotFound {
				continue
			}
			if err != nil {
				return err
			}
			h, err := s.having(ctx, q, org)
			if err != nil {
				return err
			}
			all = append(all, h)
		}
		c, err := q.LockCancellation(ctx, id)
		if err != nil || c.State != "new" {
			return err
		}
		set := db.SetCancellationParams{ID: id, State: "open"}
		if len(all) == 1 {
			set.CustomerID = &all[0].org.ID
		}
		held, err := q.HeldAfterRestore(ctx, c.SellerID)
		if err != nil {
			return err
		}
		// Ending something can take a credit note, whose number nobody knows after a restore.
		if !c.Extraordinary && !held {
			h, r, err := meant(ctx, q, all, c.Contract)
			if err != nil {
				return err
			}
			if r != nil {
				last, err := h.wanted(*r, c.WantedOn)
				if err != nil {
					return err
				}
				if _, _, err := s.plan(ctx, tx, q, h, *r, end{on: &last, how: howPage, name: c.Name}); err != nil {
					return err
				}
				set.State, set.CustomerID, set.SubscriptionID, set.What, set.EndsOn = "entered", &h.org.ID, &r.Subscription.ID, describe(*r), &last
			}
		}
		if err := q.SetCancellation(ctx, set); err != nil {
			return err
		}
		if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventReceipt, Subject: id.String()}); err != nil {
			return err
		}
		if set.State == "entered" {
			return nil
		}
		c.Language = paper.Usual
		return s.tell(ctx, tx, q, c.SellerID, "Innkeeper: a cancellation needs you",
			"Somebody cancelled a contract without signing in, and Innkeeper cannot tell which one, it is for a good cause, or bills wait after a restore. They got a confirmation, and wait for the day on which it ends. The page says what to do:\n\n"+
				s.cfg.PublicURL+"/console/sales/renewals\n\n"+receipt(c, db.Seller{}, settings{}).Lines())
	})
}

// wanted is the last day of something for whoever wants to leave on a day, or as soon as
// possible: never before the rules allow it, and for firms at the end of a period.
func (h having) wanted(r db.LivingSubscriptionsRow, on *time.Time) (time.Time, error) {
	early, _, err := h.last(r)
	if err != nil || on == nil || !on.After(early) {
		return early, err
	}
	if !h.set.leaveEarly || h.deal.Buyer != nil && h.deal.Buyer.Firm {
		then := h
		then.today = *on
		later, _, err := then.last(r)
		return later, err
	}
	return *on, nil
}

var inWords = regexp.MustCompile(`[^\p{L}\p{N}.-]+`)

// aboutDomains are words around the name of a domain that do not say whether something else is meant.
var aboutDomains = []string{"", "domain", "domains", "domainname", "die", "der", "the", "my", "meine", "meiner", "for", "für", "of", "contract", "vertrag"}

// meant finds the one thing that somebody's words are about, among all that is theirs: by
// its project, a domain of it or the product's name, or because there is only one. It
// returns nil if that is not clear. A name can be that of a contract for a domain, and of a site in
// their hosting. Then it is clear only if they say little more than that it is about the domain.
func meant(ctx context.Context, q *db.Queries, all []having, words string) (having, *db.LivingSubscriptionsRow, error) {
	type one struct {
		h having
		r db.LivingSubscriptionsRow
	}
	text := strings.ToLower(words)
	var said []string
	for _, w := range inWords.Split(text, -1) {
		said = append(said, strings.TrimPrefix(strings.Trim(w, ".-"), "www."))
	}
	var any, project, product, domain []one
	for _, h := range all {
		for _, r := range h.all {
			// Extras end with their project's hosting, or are ended in the panel.
			if period.Period(r.ProductPrice.Period).Months() == 0 || r.Kind == "extra" || r.Subscription.EndsOn != nil {
				continue
			}
			any = append(any, one{h, r})
			if r.Kind == kindDomain {
				if slices.Contains(said, domainOf(r)) {
					domain = append(domain, one{h, r})
				}
				continue
			}
			if strings.Contains(text, strings.ToLower(r.ProductName)) || strings.Contains(text, strings.ToLower(h.usual[r.Subscription.ProductID])) {
				product = append(product, one{h, r})
			}
			names := []string{strings.ToLower(r.ProjectName)}
			if r.ProjectID != nil {
				domains, err := q.DomainsOfProject(ctx, *r.ProjectID)
				if err != nil {
					return having{}, nil, err
				}
				names = append(names, domains...)
			}
			if slices.ContainsFunc(names, func(n string) bool { return n != "" && slices.Contains(said, strings.TrimPrefix(n, "www.")) }) {
				project = append(project, one{h, r})
			}
		}
	}
	if len(domain) > 0 {
		if only := !slices.ContainsFunc(said, func(w string) bool { return !slices.Contains(aboutDomains, w) && w != domainOf(domain[0].r) }); len(domain) > 1 ||
			(!only || !slices.Contains(said, "domain")) && len(project)+len(product) > 0 {
			return having{}, nil, nil
		}
		return domain[0].h, &domain[0].r, nil
	}
	for _, found := range [][]one{project, product, any} {
		if len(found) == 1 {
			return found[0].h, &found[0].r, nil
		}
		if len(found) > 1 {
			break // they said something, and it fits more than one
		}
	}
	return having{}, nil, nil
}

// confirm sends the confirmation of a cancellation, for a job.
func (s *Service) confirm(ctx context.Context, id uuid.UUID) error {
	q := s.store.Queries()
	c, err := q.GetCancellation(ctx, id)
	if store.IsNotFound(err) || err == nil && c.ConfirmedAt != nil {
		return nil
	}
	if err != nil {
		return err
	}
	seller, set, ok, err := s.cancelPage(ctx, q, c.BrandID)
	if err != nil {
		return err
	}
	if !ok {
		return jobs.GiveUp(errNoSeller)
	}
	m := mailer.Email{To: c.Email, From: hostName(seller), ReplyTo: seller.Email, Language: c.Language}
	m.Subject, m.Text = receipt(c, seller, set).Email()
	err = s.cfg.Send(ctx, c.BrandID, m)
	done := db.ConfirmedCancellationParams{ID: id}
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
	if saved := q.ConfirmedCancellation(context.WithoutCancel(ctx), done); saved != nil {
		s.log.ErrorContext(ctx, "write down what became of a confirmation", "error", saved)
	}
	return err
}

// ListCancellations implements the CancellationService.
func (s *Service) ListCancellations(ctx context.Context, _ *billingv1.ListCancellationsRequest) (*billingv1.ListCancellationsResponse, error) {
	q := s.store.Queries()
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListCancellations(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list cancellations", err)
	}
	out := &billingv1.ListCancellationsResponse{}
	for _, r := range rows {
		c := r.Cancellation
		m := &billingv1.Cancellation{
			Id: c.ID.String(), ReceivedAt: timestamppb.New(c.ReceivedAt), Extraordinary: c.Extraordinary, Reason: c.Reason, Name: c.Name, Identity: c.Identity, Contract: c.Contract, Email: c.Email, CustomerName: r.CustomerName, Problem: c.Problem,
		}
		if c.WantedOn != nil {
			m.EndsOn = timestamppb.New(*c.WantedOn)
		}
		if c.CustomerID != nil {
			m.CustomerId = c.CustomerID.String()
		}
		if c.EndsOn != nil {
			m.Entered, m.EnteredOn = c.What, timestamppb.New(*c.EndsOn)
		}
		out.Cancellations = append(out.Cancellations, m)
	}
	return out, nil
}

// CloseCancellation implements the CancellationService.
func (s *Service) CloseCancellation(ctx context.Context, req *billingv1.CloseCancellationRequest) (*billingv1.CloseCancellationResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoCancellation
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		n, err := q.CloseCancellation(ctx, db.CloseCancellationParams{ID: id, Now: now, By: &by.User})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoCancellation
		}
		return by.Record(ctx, q, audit.ActionCancellationClosed, "cancellation", id, now, nil)
	})
	if err != nil {
		return nil, s.fail(ctx, "close a cancellation", err)
	}
	return &billingv1.CloseCancellationResponse{}, nil
}
