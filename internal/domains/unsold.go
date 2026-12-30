// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Domains that are in the host's account at a registrar, and that no customer has here (ADR-0053,
// decision 27): those that a host had before Innkeeper, and those that were registered after the last
// backup. The staff give each to a customer, or say that it is their own.

var (
	errNotUnsold = connect.NewError(connect.CodeNotFound, "nobody has to give this domain to anybody: it is with a customer already, or not in your account any more")
	errOwn       = connect.NewError(connect.CodeFailedPrecondition, "this domain is marked as your own. Take that mark away first")
	errNoTld     = "%s cannot be given to a customer yet, as the ending .%s has no price here. Add the ending above first, with its price. It need not be on sale"
)

// saveUnsold writes down which domains of an account nobody has here. there are those that the registrar
// lists.
func (s *Service) saveUnsold(ctx context.Context, account uuid.UUID, there map[string]registrar.Domain) error {
	now := s.now()
	all := []string{}
	for name, d := range there {
		if d.State == registrar.StateActive && d.Ends.After(now) {
			all = append(all, name)
		}
	}
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		// As it is now: somebody may have ordered one while the list was read.
		living, err := q.LivingNames(ctx, all)
		if err != nil {
			return err
		}
		has := map[string]bool{}
		for _, name := range living {
			has[name] = true
		}
		p := db.SaveUnsoldParams{RegistrarID: account, Names: []string{}, Ends: []time.Time{}, Locked: []bool{}, Now: now}
		for _, name := range all {
			if has[name] {
				continue
			}
			p.Names, p.Ends, p.Locked = append(p.Names, name), append(p.Ends, there[name].Ends), append(p.Locked, there[name].Locked)
		}
		if err := q.ForgetUnsold(ctx, db.ForgetUnsoldParams{RegistrarID: account, Names: p.Names}); err != nil {
			return err
		}
		return q.SaveUnsold(ctx, p)
	})
}

// ListUnsoldDomains implements the SoldDomainService.
func (s *Service) ListUnsoldDomains(ctx context.Context, _ *domainv1.ListUnsoldDomainsRequest) (*domainv1.ListUnsoldDomainsResponse, error) {
	q := s.store.Queries()
	seller, err := sellers.FirstID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListUnsold(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "list the domains that nobody has", err)
	}
	accounts, err := registrarsOf(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list the registrars", err)
	}
	out := &domainv1.ListUnsoldDomainsResponse{}
	for i, r := range accounts {
		if r.ListedAt == nil {
			out.LookedAt = nil
			break
		}
		if i == 0 || r.ListedAt.Before(out.GetLookedAt().AsTime()) {
			out.LookedAt = timestamppb.New(*r.ListedAt)
		}
	}
	prices := map[string][]db.ProductPrice{}
	for _, r := range rows {
		u := r.UnsoldDomain
		_, ending := registrar.Cut(u.Name)
		if _, known := prices[ending]; !known {
			_, prices[ending], err = s.yearly(ctx, q, ending)
			if err != nil {
				return nil, s.fail(ctx, "read what an ending costs", err)
			}
		}
		m := &domainv1.UnsoldDomain{
			RegistrarId: u.RegistrarID.String(), Name: u.Name, Registrar: kindMessage(r.RegistrarKind), Trial: r.Trial, EndsAt: timestamppb.New(u.EndsAt), Own: u.Own, CustomerName: r.CustomerName,
		}
		if r.CustomerID != nil {
			m.CustomerId = r.CustomerID.String()
		}
		for _, p := range prices[ending] {
			m.Prices = append(m.Prices, sales.PriceMessage(p))
		}
		out.Domains = append(out.Domains, m)
	}
	return out, nil
}

// yearly finds the product of an ending, and what a year of it costs now. The product is that of no ending
// if it is not in the list of endings.
func (s *Service) yearly(ctx context.Context, q *db.Queries, ending string) (uuid.UUID, []db.ProductPrice, error) {
	product, err := q.ProductOfEnding(ctx, ending)
	if store.IsNotFound(err) {
		return uuid.Nil, nil, nil
	}
	if err != nil {
		return uuid.Nil, nil, err
	}
	all, err := q.ListOfferedPrices(ctx, []uuid.UUID{product})
	return product, slices.DeleteFunc(all, func(p db.ProductPrice) bool { return period.Period(p.Period) != period.Year }), err
}

// LookForUnsoldDomains implements the SoldDomainService.
func (s *Service) LookForUnsoldDomains(ctx context.Context, _ *domainv1.LookForUnsoldDomainsRequest) (*domainv1.LookForUnsoldDomainsResponse, error) {
	q := s.store.Queries()
	if err := s.booksHold(ctx, q); err != nil {
		return nil, s.fail(ctx, "look for domains", err)
	}
	all, err := registrarsOf(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list the registrars", err)
	}
	for _, r := range all {
		if err := s.lookAtAllOf(ctx, r); err != nil {
			return nil, s.fail(ctx, "look for domains", whyNot(r.Kind, err))
		}
	}
	s.Wake()
	return &domainv1.LookForUnsoldDomainsResponse{}, nil
}

// booksHold refuses what changes contracts or domains as long as nobody has said that the books are right
// after a restore.
func (s *Service) booksHold(ctx context.Context, q *db.Queries) error {
	if err := form.Open(ctx, q); err != nil {
		return err
	}
	held, err := heldAfterRestore(ctx, q)
	if err == nil && held {
		return errOldBooks
	}
	return err
}

// unsold finds one with which somebody of the staff is about to do something.
func (s *Service) unsold(ctx context.Context, q *db.Queries, account, name string) (db.Registrar, db.UnsoldDomain, error) {
	r, err := s.registrarByID(ctx, q, account)
	if err != nil {
		return r, db.UnsoldDomain{}, err
	}
	u, err := q.GetUnsold(ctx, db.GetUnsoldParams{RegistrarID: r.ID, Name: name})
	if store.IsNotFound(err) || err == nil && r.DisconnectedAt != nil {
		return r, u, errNotUnsold
	}
	return r, u, err
}

// SaveUnsoldDomain implements the SoldDomainService.
func (s *Service) SaveUnsoldDomain(ctx context.Context, req *domainv1.SaveUnsoldDomainRequest) (*domainv1.SaveUnsoldDomainResponse, error) {
	if _, err := form.CallerOf(ctx); err != nil {
		return nil, err
	}
	q := s.store.Queries()
	r, u, err := s.unsold(ctx, q, req.GetRegistrarId(), req.GetName())
	if err != nil {
		return nil, s.fail(ctx, "find a domain that nobody has", err)
	}
	if n, err := q.SetUnsoldOwn(ctx, db.SetUnsoldOwnParams{RegistrarID: r.ID, Name: u.Name, Own: req.GetOwn()}); err != nil {
		return nil, s.fail(ctx, "say whose a domain is", err)
	} else if n == 0 {
		return nil, errNotUnsold
	}
	return &domainv1.SaveUnsoldDomainResponse{}, nil
}

// GiveUnsoldDomain implements the SoldDomainService.
func (s *Service) GiveUnsoldDomain(ctx context.Context, req *domainv1.GiveUnsoldDomainRequest) (*domainv1.GiveUnsoldDomainResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.give(ctx, by, req)
	if err != nil {
		return nil, s.fail(ctx, "give a domain to a customer", err)
	}
	s.Wake()
	return &domainv1.GiveUnsoldDomainResponse{Id: id.String()}, nil
}

func (s *Service) give(ctx context.Context, by form.Caller, req *domainv1.GiveUnsoldDomainRequest) (uuid.UUID, error) {
	q := s.store.Queries()
	if err := s.booksHold(ctx, q); err != nil {
		return uuid.Nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return uuid.Nil, form.Invalid("choose the customer who gets the domain")
	}
	r, u, err := s.unsold(ctx, q, req.GetRegistrarId(), req.GetName())
	if err != nil {
		return uuid.Nil, err
	}
	if u.Own {
		return uuid.Nil, errOwn
	}
	_, ending := registrar.Cut(u.Name)
	product, prices, err := s.yearly(ctx, q, ending)
	if err != nil {
		return uuid.Nil, err
	}
	if len(prices) == 0 {
		return uuid.Nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(errNoTld, u.Name, ending))
	}
	there, err := s.asItIs(ctx, r, u.Name)
	if err != nil {
		return uuid.Nil, err
	}
	now := s.now()
	var id uuid.UUID
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		contract, err := s.cfg.StartGiven(ctx, q, by, sales.Given{Customer: customer, Product: product, Name: u.Name, Price: req.GetPriceId(), Agreed: req.GetAgreed(), Until: there.Ends.UTC()}, now)
		if err != nil {
			return err
		}
		if id, err = s.HandOver(ctx, tx, q, by, customer, contract, there, now); err != nil || !req.GetTell() {
			return err
		}
		language, err := s.cfg.LanguageOf(ctx, q, customer)
		if err != nil {
			return err
		}
		subject, all := wordsIn(language).given(language, there.Name, there.Ends, s.cfg.PublicURL+"/panel/domains/"+customer.String()+"/"+id.String())
		_, err = s.cfg.ToCustomer(ctx, tx, q, customer, subject, paragraphs(all...))
		return err
	})
	return id, err
}

// There is a domain in the host's account at a registrar that nobody has here, as the registrar has just said.
type There struct {
	registrar.Domain

	Registrar uuid.UUID
	Holder    []byte
}

// ErrNotThere says that a domain is not in an account any more, or that somebody here has it.
var ErrNotThere = errNotUnsold

// AskFor asks the registrar of a domain that nobody here has how it is, so that a customer can get it. It takes its time, so it is for
// before a transaction.
func (s *Service) AskFor(ctx context.Context, seller uuid.UUID, name string) (There, error) {
	q := s.store.Queries()
	if err := s.booksHold(ctx, q); err != nil {
		return There{}, err
	}
	r, err := q.RegistrarOfUnsold(ctx, db.RegistrarOfUnsoldParams{SellerID: seller, Name: name})
	if store.IsNotFound(err) {
		return There{}, errNotUnsold
	}
	if err != nil {
		return There{}, err
	}
	return s.asItIs(ctx, r, name)
}

// HandOver has a customer have a domain that AskFor has found, by a contract that they have for it. The caller holds the customer.
func (s *Service) HandOver(ctx context.Context, tx pgx.Tx, q *db.Queries, by form.Caller, customer, contract uuid.UUID, there There, now time.Time) (uuid.UUID, error) {
	since := there.Since
	if since.IsZero() || since.After(now) {
		// At least since its year began: nobody has to know it more exactly.
		if since = there.Ends.AddDate(-1, 0, 0); since.After(now) {
			since = now
		}
	}
	p := db.InsertGivenDomainParams{Name: there.Name, CustomerID: customer, SubscriptionID: contract, RegistrarID: there.Registrar, Holder: there.Holder, NameServers: []string{}, RegisteredAt: &since, EndsAt: &there.Ends, Now: now}
	if err := s.whereItLeads(ctx, q, customer, there.Domain, &p); err != nil {
		return uuid.Nil, err
	}
	if s.cfg.Hosting != nil {
		if err := s.cfg.Hosting.MayHave(ctx, q, customer, there.Name); err != nil {
			return uuid.Nil, err
		}
		if err := s.cfg.Hosting.DomainRegistered(ctx, tx, q, customer, there.Name, now); err != nil {
			return uuid.Nil, err
		}
	}
	d, err := q.InsertGivenDomain(ctx, p)
	if store.IsNotFound(err) {
		return uuid.Nil, errNotUnsold
	}
	if err != nil {
		return uuid.Nil, err
	}
	if err := q.DropUnsold(ctx, there.Name); err != nil {
		return uuid.Nil, err
	}
	return d.ID, by.Record(ctx, q, audit.ActionDomainGiven, "domain", d.ID, now, map[string]string{"domain": d.Name, "until": there.Ends.UTC().Format(time.DateOnly)})
}

// asItIs asks a registrar how a domain is, and whose. A holder of whom it does not say is empty: the
// customer enters who it is once they change something.
func (s *Service) asItIs(ctx context.Context, r db.Registrar, name string) (There, error) {
	c, err := s.registrarOf(r)
	if err != nil {
		return There{}, err
	}
	at, err := c.Look(ctx, name)
	out := There{Domain: at, Registrar: r.ID}
	out.Name = name
	if errors.Is(err, registrar.ErrGone) || err == nil && (at.State != registrar.StateActive || !at.Ends.After(s.now())) {
		return out, errNotUnsold
	}
	if err != nil {
		return out, whyNot(r.Kind, err)
	}
	h, err := c.HolderOf(ctx, name)
	if errors.Is(err, registrar.ErrCannot) || errors.Is(err, registrar.ErrGone) || errors.Is(err, registrar.ErrRefused) {
		h, err = registrar.Holder{}, nil
	}
	if err != nil {
		return out, whyNot(r.Kind, err)
	}
	out.Holder, err = protojson.Marshal(&domainv1.Holder{
		FirstName: h.FirstName, LastName: h.LastName, Firm: h.Firm, Street: h.Street, Postcode: h.Postcode, City: h.City, Region: h.Region, Country: h.Country, Email: h.Email, Phone: h.Phone,
	})
	return out, err
}

// whereItLeads finds the project of a customer to which a domain leads, if its name servers are the
// installation's, or keeps those that it has.
func (s *Service) whereItLeads(ctx context.Context, q *db.Queries, customer uuid.UUID, at registrar.Domain, p *db.InsertGivenDomainParams) error {
	p.NameServers = append(p.NameServers, at.NameServers...)
	if s.cfg.Hosting == nil {
		return nil
	}
	ours, err := s.cfg.Hosting.OwnNameServers(ctx, q)
	if err != nil || !slices.ContainsFunc(at.NameServers, func(n string) bool { return slices.Contains(ours, n) }) {
		return err
	}
	project, err := s.cfg.Hosting.HasZone(ctx, q, customer, at.Name)
	if err != nil || project == nil {
		return err
	}
	z, err := q.ZoneNamed(ctx, at.Name)
	if err != nil {
		return err
	}
	p.ProjectID, p.ZoneID, p.NameServers = project, &z.ID, []string{}
	return nil
}
