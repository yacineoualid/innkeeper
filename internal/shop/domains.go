// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Domains that people find and order here (ADR-0053, decisions 10 to 19). Package domains registers
// them. The shop has the prices, the words, and the order.

const kindDomain = "domain"

var frees = map[registrar.Free]shopv1.DomainFree{
	registrar.IsFree: shopv1.DomainFree_DOMAIN_FREE_YES, registrar.IsTaken: shopv1.DomainFree_DOMAIN_FREE_NO, registrar.IsPremium: shopv1.DomainFree_DOMAIN_FREE_PREMIUM,
}

// FindDomains implements the AgainService.
func (s *Service) FindDomains(ctx context.Context, req *shopv1.FindDomainsRequest) (*shopv1.FindDomainsResponse, error) {
	q := s.store.Queries()
	c, _, err := s.ofCustomer(ctx, q, req.GetCustomerId())
	if err != nil {
		return nil, s.fail(ctx, "read who looks for a domain", err)
	}
	if ctx, err = s.theirs(ctx, q, c); err != nil {
		return nil, s.fail(ctx, "read who sells to them", err)
	}
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, c.language, err)
	}
	var buyer *db.Buyer
	if c.buyer.CustomerID != uuid.Nil {
		buyer = &c.buyer
	}
	found, err := s.find(ctx, q, at, c.language, buyer, req.GetText(), int(req.GetPage()))
	if err != nil {
		return nil, s.fail(ctx, "look for a domain", err)
	}
	return &shopv1.FindDomainsResponse{Found: found}, nil
}

// find says whether a name is free with the endings on sale, a page of them at a time. The prices
// are those for a buyer, or for a consumer at home. Nothing of the name is written down.
func (s *Service) find(ctx context.Context, q *db.Queries, at place, language string, buyer *db.Buyer, text string, page int) (*shopv1.FoundDomains, error) {
	entered := domains.ReadName(text)
	out := &shopv1.FoundDomains{Label: entered.Label, Changed: entered.Changed}
	if entered.Label == "" || s.cfg.Domains == nil {
		return out, nil
	}
	if err := s.mayLook(ctx, language); err != nil {
		return nil, err
	}
	all, err := s.cfg.Domains.Sold(ctx, q, at.seller.ID, at.staff)
	if err != nil {
		return nil, err
	}
	offers, err := s.domainOffers(ctx, q, at, buyer, all)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(e domains.Sold) bool { return offers[e.Product.ID] == nil })
	if entered.Ending != "" {
		// What they entered comes first.
		if i := slices.IndexFunc(all, func(e domains.Sold) bool { return e.Ending.Name == entered.Ending }); i >= 0 {
			first := all[i]
			all = slices.Insert(slices.Delete(all, i, i+1), 0, first)
		} else {
			out.OtherEnding = entered.Ending
		}
	}
	from := min(max(page, 0)*domains.PageOf, len(all))
	to := min(from+domains.PageOf, len(all))
	out.More = to < len(all)
	all = all[from:to]
	for i, free := range s.cfg.Domains.Free(ctx, entered.Label, all) {
		o := offers[all[i].Product.ID]
		out.Domains = append(out.Domains, &shopv1.FoundDomain{
			Name: entered.Label + "." + all[i].Ending.Name, Free: frees[free], PriceId: o.GetPriceId(), Each: o.GetEach(), Asks: all[i].Asks(), CanMove: free == registrar.IsTaken && all[i].Ending.MovesByCode,
		})
	}
	return out, nil
}

// LookAtMove implements the AgainService.
func (s *Service) LookAtMove(ctx context.Context, req *shopv1.LookAtMoveRequest) (*shopv1.LookAtMoveResponse, error) {
	q := s.store.Queries()
	c, _, err := s.ofCustomer(ctx, q, req.GetCustomerId())
	if err != nil {
		return nil, s.fail(ctx, "read who moves a domain", err)
	}
	if ctx, err = s.theirs(ctx, q, c); err != nil {
		return nil, s.fail(ctx, "read who sells to them", err)
	}
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, c.language, err)
	}
	if s.cfg.Domains == nil {
		return nil, notSold.in(c.language)
	}
	entered := domains.ReadName(req.GetName())
	name := entered.Label + "." + entered.Ending
	w, err := s.cfg.Domains.LookAtMove(ctx, q, at.seller.ID, c.org.ID, at.staff, name, func() error { return s.mayLook(ctx, c.language) })
	if err != nil {
		return nil, s.fail(ctx, "look at a domain that is to move here", domains.Say(c.language, name, err))
	}
	var buyer *db.Buyer
	if c.buyer.CustomerID != uuid.Nil {
		buyer = &c.buyer
	}
	offers, err := s.domainOffers(ctx, q, at, buyer, []domains.Sold{w.Sold})
	if err != nil {
		return nil, s.fail(ctx, "read what moving a domain costs", err)
	}
	o := offers[w.Sold.Product.ID]
	if o == nil {
		return nil, notSold.in(c.language)
	}
	out := &shopv1.MovableDomain{
		Domain:      &shopv1.FoundDomain{Name: w.Name, Free: frees[registrar.IsTaken], PriceId: o.GetPriceId(), Each: o.GetEach(), Asks: w.Sold.Asks(), CanMove: true},
		NameServers: w.Servers, LeadsHere: w.Here, Signed: w.Signed,
	}
	if w.Project != nil {
		out.ProjectId = w.Project.String()
	}
	return &shopv1.LookAtMoveResponse{Domain: out}, nil
}

// mayLook holds back whoever looks for very many names: each costs a question at a registrar.
func (s *Service) mayLook(ctx context.Context, language string) error {
	if ok, _ := s.finds.Allow(auth.PeerAddr(ctx)); !ok {
		return manyNames.in(language)
	}
	if ok, _ := s.allFinds.Allow(netip.IPv4Unspecified()); !ok {
		s.log.WarnContext(ctx, "so many names were looked for that the shop holds them back")
		return manyNames.in(language)
	}
	return nil
}

// FindNames implements the ShopService.
func (s *Service) FindNames(ctx context.Context, req *shopv1.FindNamesRequest) (*shopv1.FindNamesResponse, error) {
	q := s.store.Queries()
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, req.GetLanguage(), err)
	}
	language, err := reads(ctx, q, at.seller.ID, req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read the usual language", err)
	}
	sold, err := s.sellsDomains(ctx, q, at)
	if err != nil {
		return nil, s.fail(ctx, "see whether domains are sold", err)
	}
	if !sold {
		return nil, notSold.in(language)
	}
	found, err := s.find(ctx, q, at, language, nil, req.GetText(), int(req.GetPage()))
	if err != nil {
		return nil, s.fail(ctx, "look for a name", err)
	}
	return &shopv1.FindNamesResponse{Found: found}, nil
}

// sellsDomains reports whether a domain can be ordered with hosting. It leads to that, for which the
// host needs name servers.
func (s *Service) sellsDomains(ctx context.Context, q *db.Queries, at place) (bool, error) {
	if s.cfg.Domains == nil {
		return false, nil
	}
	all, err := s.cfg.Domains.Sold(ctx, q, at.seller.ID, at.staff)
	if err != nil || len(all) == 0 {
		return false, err
	}
	return s.cfg.Domains.LeadsHere(ctx, q)
}

// ListDomainPrices implements the ShopService.
func (s *Service) ListDomainPrices(ctx context.Context, req *shopv1.ListDomainPricesRequest) (*shopv1.ListDomainPricesResponse, error) {
	q := s.store.Queries()
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, req.GetLanguage(), err)
	}
	language, err := reads(ctx, q, at.seller.ID, req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read the usual language", err)
	}
	out := &shopv1.ListDomainPricesResponse{RightsUrl: domains.RightsURL}
	if sold, err := s.sellsDomains(ctx, q, at); err != nil {
		return nil, s.fail(ctx, "see whether domains are sold", err)
	} else if !sold {
		return out, nil
	}
	all, err := s.cfg.Domains.Sold(ctx, q, at.seller.ID, at.staff)
	if err != nil {
		return nil, s.fail(ctx, "read the endings", err)
	}
	year, err := s.domainPrices(ctx, q, at, nil, all, period.Year)
	if err != nil {
		return nil, s.fail(ctx, "read what a year costs", err)
	}
	back, err := s.domainPrices(ctx, q, at, nil, all, period.Once)
	if err != nil {
		return nil, s.fail(ctx, "read what getting a domain back costs", err)
	}
	for _, e := range all {
		if o := year[e.Product.ID]; o != nil {
			a := domains.AgreementFor(e.Registrar.Kind, e.Ending.Name, language)
			out.Prices = append(out.Prices, &shopv1.DomainPrice{Ending: e.Ending.Name, Each: o.GetEach(), Back: back[e.Product.ID].GetEach(), Registrar: a.Registrar, AgreementUrl: a.URL})
		}
	}
	return out, nil
}

// domainOffers are what a year of each ending costs, by its product. One without a price in the
// seller's currency has none.
func (s *Service) domainOffers(ctx context.Context, q *db.Queries, at place, buyer *db.Buyer, all []domains.Sold) (map[uuid.UUID]*shopv1.Offer, error) {
	return s.domainPrices(ctx, q, at, buyer, all, period.Year)
}

// domainFrom is what a year of the cheapest ending costs, or nil if none has a price.
func (s *Service) domainFrom(ctx context.Context, q *db.Queries, at place, buyer *db.Buyer) (*salesv1.Money, error) {
	all, err := s.cfg.Domains.Sold(ctx, q, at.seller.ID, at.staff)
	if err != nil {
		return nil, err
	}
	offers, err := s.domainOffers(ctx, q, at, buyer, all)
	var least *salesv1.Money
	for _, o := range offers {
		if each := o.GetEach(); each != nil && (least == nil || each.GetUnits() < least.GetUnits()) {
			least = each
		}
	}
	return least, err
}

func (s *Service) domainPrices(ctx context.Context, q *db.Queries, at place, buyer *db.Buyer, all []domains.Sold, what period.Period) (map[uuid.UUID]*shopv1.Offer, error) {
	ids := make([]uuid.UUID, len(all))
	byID := map[uuid.UUID]db.Product{}
	for i, e := range all {
		ids[i], byID[e.Product.ID] = e.Product.ID, e.Product
	}
	prices, err := q.ListOfferedPrices(ctx, ids)
	if err != nil {
		return nil, err
	}
	if buyer == nil {
		buyer = &db.Buyer{Country: at.seller.Country, Region: at.seller.Region, Postcode: at.seller.Postcode}
	}
	deal, err := sales.DealWith(ctx, q, buyer.CustomerID, buyer, s.cfg.Now())
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]*shopv1.Offer{}
	for _, p := range prices {
		if p.Currency != at.seller.Currency || period.Period(p.Period) != what {
			continue
		}
		if out[p.ProductID], err = offerOf(deal, byID[p.ProductID], p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// known is what is known of the holder of a domain that a customer orders: that of their last one, or
// what their bills say. Nil if no domains are sold.
func (s *Service) known(ctx context.Context, q *db.Queries, at place, c own) (*domainv1.Holder, error) {
	if s.cfg.Domains == nil {
		return nil, nil
	}
	all, err := s.cfg.Domains.Sold(ctx, q, at.seller.ID, at.staff)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	h, err := s.cfg.Domains.HolderBefore(ctx, q, c.org.ID)
	if err != nil || h != nil {
		return h, err
	}
	b := c.buyer
	h = &domainv1.Holder{Street: strings.Join(b.AddressLines, ", "), Postcode: b.Postcode, City: b.City, Region: b.Region, Country: b.Country, Email: b.Email}
	if b.Firm {
		h.Firm = b.Name
		return h, nil
	}
	h.LastName = b.Name
	if i := strings.LastIndex(b.Name, " "); i > 0 {
		h.FirstName, h.LastName = b.Name[:i], b.Name[i+1:]
	}
	return h, nil
}

// wants finds the domain that somebody asks a price for. The price has to be that of its ending
// for a year: the other one is for getting a domain back.
func (s *Service) wants(ctx context.Context, q *db.Queries, at place, language string, wish *shopv1.DomainWish, row db.GetPriceOfProductRow) (*domains.Wanted, error) {
	if s.cfg.Domains == nil || wish.GetName() == "" || period.Period(row.ProductPrice.Period) != period.Year {
		return nil, notSold.in(language)
	}
	w, err := s.cfg.Domains.Want(ctx, q, at.seller.ID, at.staff, wish.GetName(), wish.GetMove(), func() error { return s.mayLook(ctx, language) })
	if err != nil {
		return nil, domains.Say(language, wish.GetName(), err)
	}
	if w.Sold.Product.ID != row.Product.ID {
		return nil, notSold.in(language)
	}
	return &w, nil
}

// goAlong adds the domain that somebody wants with their hosting, or says why they cannot have it. The
// rest is worked out without it then.
func (s *Service) goAlong(ctx context.Context, q *db.Queries, out *quote, wish *shopv1.DomainWish) error {
	language := out.prospect.Language
	no := func(err error) error {
		var known *connect.Error
		if !errors.As(err, &known) {
			return err
		}
		out.noDomain, out.out.DomainProblem = err, known.Message()
		return nil
	}
	sold, err := s.sellsDomains(ctx, q, out.at)
	if err != nil {
		return err
	}
	site, _, err := planAllows(ctx, q, out.product)
	if err != nil {
		return err
	}
	if !sold || !site {
		return no(noneWith.in(language))
	}
	w, err := s.cfg.Domains.Want(ctx, q, out.at.seller.ID, out.at.staff, wish.GetName(), false, func() error { return s.mayLook(ctx, language) })
	if err != nil {
		return no(domains.Say(language, wish.GetName(), err))
	}
	prices, err := q.ListOfferedPrices(ctx, []uuid.UUID{w.Sold.Product.ID})
	if err != nil {
		return err
	}
	i := slices.IndexFunc(prices, func(p db.ProductPrice) bool {
		return p.Currency == out.prospect.Price.Currency && period.Period(p.Period) == period.Year
	})
	if i < 0 {
		return no(domains.Say(language, w.Name, &domains.OrderError{Kind: domains.NotSold}))
	}
	shown := w.Sold.Product
	shown.Name, shown.Description = sales.DomainName(w.Name), ""
	out.along, out.prospect.Along = &w, &billing.Along{Product: shown, Price: prices[i]}
	out.out.DomainAsks = w.Sold.Asks()
	return nil
}

// checkAlong looks at whose the domain is to be that somebody orders with their hosting.
func (s *Service) checkAlong(n *quote, wish *shopv1.DomainWish) error {
	if n.along == nil {
		return nil
	}
	got, err := s.cfg.Domains.CheckHolder(*n.along, wish.GetHolder(), n.prospect.Language)
	if err != nil {
		return domains.Say(n.prospect.Language, wish.GetName(), err)
	}
	n.along = &got
	return nil
}

// startAlong gives a customer the domain that they ordered with their hosting. It is registered once
// their site is there. It returns the contract, or nil if there is no domain, and its name.
func (s *Service) startAlong(ctx context.Context, tx pgx.Tx, q *db.Queries, o db.Order, main sales.Ordered, paid bool, now time.Time) (*uuid.UUID, string, error) {
	d, err := q.GetOrderDomain(ctx, o.ID)
	if store.IsNotFound(err) || err == nil && main.Product.Kind == kindDomain {
		return nil, d.Name, nil
	}
	if err != nil {
		return nil, "", err
	}
	row, err := q.GetPriceOfProduct(ctx, d.PriceID)
	if err != nil {
		return nil, "", err
	}
	along := sales.Ordered{Customer: main.Customer, Product: row.Product, Price: row.ProductPrice, Number: o.Number}
	if d.Voucher {
		v, err := q.LockVoucher(ctx, *o.VoucherID)
		if err != nil {
			return nil, "", err
		}
		along.Voucher = &v
	}
	sub, err := s.cfg.Sales.StartOrdered(ctx, tx, q, along, now)
	if err != nil {
		return nil, "", err
	}
	return &sub, d.Name, s.cfg.Domains.Start(ctx, q, o.ID, main.Customer.ID, sub, paid, now)
}

// nameOf is the domain that an order registers. Empty for none.
func nameOf(ctx context.Context, q *db.Queries, order uuid.UUID) (string, error) {
	d, err := q.GetOrderDomain(ctx, order)
	if store.IsNotFound(err) {
		return "", nil
	}
	return d.Name, err
}

// checkWish looks at all else that somebody entered for a domain, before the order is written down.
func (s *Service) checkWish(ctx context.Context, q *db.Queries, c own, n *quote, wish *shopv1.DomainWish) error {
	if n.domain == nil || n.domain.Back != nil {
		return nil // whose it is and where it leads stays
	}
	got, err := s.cfg.Domains.Check(ctx, q, c.org.ID, domains.Wish{
		Name: wish.GetName(), Holder: wish.GetHolder(), Project: wish.GetProjectId(), Site: wish.GetSiteId(), NameServers: wish.GetNameServers(), Code: wish.GetCode(), Records: wish.GetRecords(),
	}, *n.domain, c.language)
	if err != nil {
		return domains.Say(c.language, wish.GetName(), err)
	}
	n.domain = &got
	return nil
}

// domainFacts are what stands above the button besides the price: who the registrar is, and what
// cannot be changed afterwards.
// afterwards says that it is registered with the payment, and not with the order.
func domainFacts(language string, w *domains.Wanted, afterwards bool) []string {
	words := wordsIn(language).domain
	holder := words.holder
	switch {
	case w.Back != nil && w.Nowhere:
		holder = words.backNowhere
	case w.Back != nil:
		holder = words.back
	case w.Brought:
		holder = words.moves
	case afterwards:
		holder = words.holderPaid
	}
	return []string{fmt.Sprintf(words.registrar, agreementOf(language, w).Registrar), holder}
}

func agreementOf(language string, w *domains.Wanted) domains.Agreement {
	return domains.AgreementFor(w.Sold.Registrar.Kind, w.Sold.Ending.Name, language)
}

// registers is how far the domain of an order is, for whoever ordered it. Nil for none.
func (s *Service) registers(ctx context.Context, q *db.Queries, o db.Order) (*shopv1.OrderedDomain, error) {
	if s.cfg.Domains == nil {
		return nil, nil
	}
	d, err := s.cfg.Domains.Ordered(ctx, q, o.ID)
	if err != nil {
		return nil, err
	}
	if d == nil {
		// Until the order is accepted, it is only known which one it is about.
		name, err := nameOf(ctx, q, o.ID)
		if err != nil || name == "" {
			return nil, err
		}
		return &shopv1.OrderedDomain{Name: name}, nil
	}
	return &shopv1.OrderedDomain{
		Moves: d.Brought, WaitsForHolder: d.WaitsForHolder, NeedsThem: d.Needs, CustomerId: d.Customer.String(), DomainId: d.ID.String(),
		Name: d.Name, Late: d.Late, Back: d.Back, ProofOpen: d.ProofOpen, LeftOut: d.LeftOut,
		Step: map[domains.Step]shopv1.DomainStep{
			domains.StepDNS: shopv1.DomainStep_DOMAIN_STEP_DNS, domains.StepRegistry: shopv1.DomainStep_DOMAIN_STEP_REGISTRY, domains.StepSite: shopv1.DomainStep_DOMAIN_STEP_SITE,
			domains.StepReady: shopv1.DomainStep_DOMAIN_STEP_READY, domains.StepLost: shopv1.DomainStep_DOMAIN_STEP_LOST,
		}[d.Step],
	}, nil
}

// domainWords are the words about domains, in one language.
type domainWords struct {
	// registrar and holder are facts above the button.
	registrar, holder, holderPaid string
	// first is the first period of one of two things, and both what is to pay now for both. renews is
	// at what a domain renews.
	first, both, renews string
	// being is what the email says that confirms the order, and beingPaid what it says if the money is
	// to come by transfer.
	being, beingPaid string
	// back is a fact about one that they had, backFee what that costs besides, and beingBack what the
	// email says.
	back, backNowhere, backFee, backUntil, beingBack, beginBack string
	// moves is a fact about one that they have with somebody else, and beingMoved what the email says.
	moves, beingMoved string
}

var domainIn = map[string]domainWords{
	"en": {
		registrar:  "It is registered with %s.",
		holder:     "It is registered as soon as you have ordered it, for whoever you enter as its holder. The registry does not take it back.",
		holderPaid: "It is registered as soon as your payment is here, for whoever you enter as its holder. Until then, somebody else can take it, and you get the money for it back. The registry does not take it back.",
		first:      "The first period is from %s to %s.", both: "To pay now for both: %s.", renews: "%s at %s",
		being:       "The domain is being registered now. That usually takes some minutes, and you get another email then. If somebody else was faster, the money goes back to you.",
		beingPaid:   "The domain is registered as soon as your money is here. If somebody else is faster until then, you get back what you paid for it.",
		back:        "We get it back as soon as it is paid, and it leads where it led. If the registry does not give it out any more by then, you get your money back.",
		backNowhere: "We get it back as soon as it is paid. The project to which it led is not there any more, so you say afterwards where it leads. If the registry does not give it out any more by then, you get your money back.",
		backFee:     "Once, for getting it back: %s.",
		backUntil:   "You take it until %s at least. After that, you can end it whenever you like, with a month's notice.",
		moves:       "It moves to us with the code from its present provider. That takes some minutes or some days, as its registry has it, and until then it stays as it is. If it is not here within 30 days, you get your money back. If it is registered for longer than a year then, your next bill comes only for the time after that.",
		beingMoved:  "The domain moves to us now. That takes some minutes or some days, as its registry has it. You get an email once it is here, and also if you have to do something for it.",
		beginBack:   "I ask you to begin at once, and not only after the 14 days in which I can withdraw. If I withdraw, I pay for the time until then, and for getting the domain back once that is done.",
		beingBack:   "The domain comes back as soon as this is paid. That usually takes some minutes then, and you get another email. The registry keeps it for a while only, so please pay soon.",
	},
	"de": {
		registrar:  "Registriert wird bei %s.",
		holder:     "Die Domain wird registriert, sobald Sie bestellt haben, für die Person oder Firma, die Sie als Inhaber eintragen. Die Vergabestelle nimmt sie nicht zurück.",
		holderPaid: "Die Domain wird registriert, sobald Ihre Zahlung da ist, für die Person oder Firma, die Sie als Inhaber eintragen. Bis dahin kann sie jemand anderes bekommen, dann erhalten Sie das Geld dafür zurück. Die Vergabestelle nimmt sie nicht zurück.",
		first:      "Der erste Zeitraum geht vom %s bis zum %s.", both: "Jetzt für beides zu bezahlen: %s.", renews: "für %s von %s",
		being:       "Die Domain wird jetzt registriert. Das dauert meist einige Minuten, danach bekommen Sie noch eine E-Mail. Falls jemand anderes schneller war, bekommen Sie das Geld zurück.",
		beingPaid:   "Die Domain wird registriert, sobald Ihr Geld da ist. Falls bis dahin jemand anderes schneller ist, bekommen Sie zurück, was Sie dafür bezahlt haben.",
		back:        "Wir holen sie zurück, sobald sie bezahlt ist, und sie führt dorthin, wohin sie führte. Falls die Vergabestelle sie dann nicht mehr herausgibt, bekommen Sie Ihr Geld zurück.",
		backNowhere: "Wir holen sie zurück, sobald sie bezahlt ist. Das Projekt, zu dem sie führte, gibt es nicht mehr. Sie sagen deshalb danach, wohin sie führen soll. Falls die Vergabestelle sie dann nicht mehr herausgibt, bekommen Sie Ihr Geld zurück.",
		backFee:     "Einmalig für das Zurückholen: %s.",
		backUntil:   "Die Mindestlaufzeit geht bis zum %s. Danach können Sie jederzeit mit einer Frist von einem Monat kündigen.",
		moves:       "Sie zieht mit dem Code ihres bisherigen Anbieters zu uns um. Das dauert je nach Vergabestelle einige Minuten oder einige Tage, und bis dahin bleibt sie, wie sie ist. Ist sie nach 30 Tagen nicht hier, bekommen Sie Ihr Geld zurück. Ist sie dann länger als ein Jahr registriert, kommt Ihre nächste Rechnung erst für die Zeit danach.",
		beingMoved:  "Die Domain zieht jetzt zu uns um. Das dauert je nach Vergabestelle einige Minuten oder einige Tage. Sie bekommen eine E-Mail, sobald sie da ist, und auch, falls Sie dafür etwas tun müssen.",
		beginBack:   "Ich verlange ausdrücklich, dass Sie sofort beginnen und nicht erst nach den 14 Tagen, in denen ich widerrufen kann. Wenn ich widerrufe, bezahle ich die Zeit bis dahin und das Zurückholen der Domain, sobald das geschehen ist.",
		beingBack:   "Die Domain kommt zurück, sobald das bezahlt ist. Das dauert dann meist einige Minuten, und Sie bekommen noch eine E-Mail. Die Vergabestelle behält sie nur eine Weile, bitte bezahlen Sie deshalb bald.",
	},
}
