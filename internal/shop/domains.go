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

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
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
	all, err := s.cfg.Domains.Sold(ctx, q, at.staff)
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
			Name: entered.Label + "." + all[i].Ending.Name, Free: frees[free], PriceId: o.GetPriceId(), Each: o.GetEach(), Asks: all[i].Asks(),
		})
	}
	return out, nil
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
	language, err := reads(ctx, q, req.GetLanguage())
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
	all, err := s.cfg.Domains.Sold(ctx, q, at.staff)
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
	language, err := reads(ctx, q, req.GetLanguage())
	if err != nil {
		return nil, s.fail(ctx, "read the usual language", err)
	}
	out := &shopv1.ListDomainPricesResponse{RightsUrl: domains.RightsURL}
	if sold, err := s.sellsDomains(ctx, q, at); err != nil {
		return nil, s.fail(ctx, "see whether domains are sold", err)
	} else if !sold {
		return out, nil
	}
	all, err := s.cfg.Domains.Sold(ctx, q, at.staff)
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
	all, err := s.cfg.Domains.Sold(ctx, q, at.staff)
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
	w, err := s.cfg.Domains.Want(ctx, q, at.staff, wish.GetName(), func() error { return s.mayLook(ctx, language) })
	if err != nil {
		return nil, faultIn(language, wish.GetName(), err)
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
	w, err := s.cfg.Domains.Want(ctx, q, out.at.staff, wish.GetName(), func() error { return s.mayLook(ctx, language) })
	if err != nil {
		return no(faultIn(language, wish.GetName(), err))
	}
	prices, err := q.ListOfferedPrices(ctx, []uuid.UUID{w.Sold.Product.ID})
	if err != nil {
		return err
	}
	i := slices.IndexFunc(prices, func(p db.ProductPrice) bool {
		return p.Currency == out.prospect.Price.Currency && period.Period(p.Period) == period.Year
	})
	if i < 0 {
		return no(faultIn(language, w.Name, &domains.OrderError{Kind: domains.NotSold}))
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
		return faultIn(n.prospect.Language, wish.GetName(), err)
	}
	n.along = &got
	return nil
}

// startAlong gives a customer the domain that they ordered with their hosting. It is registered once
// their site is there. It returns the contract, or nil if there is no domain, and its name.
func (s *Service) startAlong(ctx context.Context, q *db.Queries, o db.Order, main sales.Ordered, paid bool, now time.Time) (*uuid.UUID, string, error) {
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
	sub, err := s.cfg.Sales.StartOrdered(ctx, q, along, now)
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
	if n.domain == nil {
		return nil
	}
	got, err := s.cfg.Domains.Check(ctx, q, c.org.ID, domains.Wish{
		Name: wish.GetName(), Holder: wish.GetHolder(), Project: wish.GetProjectId(), Site: wish.GetSiteId(), NameServers: wish.GetNameServers(),
	}, *n.domain, c.language)
	if err != nil {
		return faultIn(c.language, wish.GetName(), err)
	}
	n.domain = &got
	return nil
}

// faultIn is why a domain cannot be ordered, in the language of whoever orders it. Any other error
// stays what it is.
func faultIn(language, name string, err error) error {
	var f *domains.OrderError
	if !errors.As(err, &f) {
		return err
	}
	w := wordsIn(language).domain
	code := connect.CodeFailedPrecondition
	text := w.faults[f.Kind]
	switch f.Kind {
	case domains.Taken, domains.Premium:
		text = fmt.Sprintf(text, name)
	case domains.Missing, domains.Wrong:
		code, text = connect.CodeInvalidArgument, fmt.Sprintf(text, w.fields[f.Field])
	case domains.WrongServer:
		code, text = connect.CodeInvalidArgument, fmt.Sprintf(text, f.Field)
	case domains.Refused, domains.NoPlace:
		text = fmt.Sprintf(text, f.Text)
	case domains.NotAName, domains.WrongPhone, domains.NoTarget:
		code = connect.CodeInvalidArgument
	case domains.NobodyKnows:
		code = connect.CodeUnavailable
	}
	return connect.NewError(code, text)
}

// domainFacts are what stands above the button besides the price: who the registrar is, and what
// cannot be changed afterwards.
// afterwards says that it is registered with the payment, and not with the order.
func domainFacts(language string, w *domains.Wanted, afterwards bool) []string {
	words := wordsIn(language).domain
	holder := words.holder
	if afterwards {
		holder = words.holderPaid
	}
	return []string{fmt.Sprintf(words.registrar, agreementOf(language, w).Registrar), holder}
}

func agreementOf(language string, w *domains.Wanted) domains.Agreement {
	return domains.AgreementFor(w.Sold.Registrar.Kind, w.Sold.Ending.Name, language)
}

// agreementText is what the holder ticks: the agreement with the registrar, and what comes with it.
func agreementText(language string, w *domains.Wanted) string {
	words, a := wordsIn(language).domain, agreementOf(language, w)
	if a.Rights {
		return fmt.Sprintf(words.agree, w.Name, a.Registrar, a.URL, domains.RightsURL)
	}
	return fmt.Sprintf(words.agreeCountry, w.Name, a.Registrar, a.URL, w.Sold.Ending.Name, a.Registry)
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
		Name: d.Name, Late: d.Late, ProofOpen: d.ProofOpen, LeftOut: d.LeftOut,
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
	// agree is for endings whose rules are ICANN's, and agreeCountry for those of countries.
	agree, agreeCountry string
	// being is what the email says that confirms the order, and beingPaid what it says if the money is
	// to come by transfer.
	being, beingPaid string
	faults           map[domains.Fault]string
	fields           map[string]string
}

var domainIn = map[string]domainWords{
	"en": {
		registrar:  "It is registered with %s.",
		holder:     "It is registered as soon as you have ordered it, for whoever you enter as its holder. The registry does not take it back.",
		holderPaid: "It is registered as soon as your payment is here, for whoever you enter as its holder. Until then, somebody else can take it, and you get the money for it back. The registry does not take it back.",
		first:      "The first period is from %s to %s.", both: "To pay now for both: %s.", renews: "%s at %s",
		agree:        "As the holder of %s, or in their name, I agree to the registration agreement with %s: %s. I have rights and duties as a holder: %s",
		agreeCountry: "As the holder of %s, or in their name, I agree to the registration agreement with %s: %s, and to the terms of the registry of .%s: %s",
		being:        "The domain is being registered now. That usually takes some minutes, and you get another email then. If somebody else was faster, the money goes back to you.",
		beingPaid:    "The domain is registered as soon as your money is here. If somebody else is faster until then, you get back what you paid for it.",
		faults: map[domains.Fault]string{
			domains.NotAName: "a name has letters from a to z, digits, and hyphens between them", domains.NotSold: "domains with this ending are not on sale here",
			domains.Taken: "somebody has %s already. Choose another name", domains.Premium: "%s costs more than others of its ending, and is not sold here. Choose another name",
			domains.NobodyKnows: "the registry does not say now whether this name is free. Try again in a minute",
			domains.Missing:     "enter the holder's %s", domains.Wrong: "the holder's %s cannot be right", domains.WrongPhone: "enter the holder's telephone number with the code of the country, such as +49 30 1234567",
			domains.Refused: "the registrar does not take this: %s", domains.NoTarget: "choose the project that gets the domain, or enter two name servers or more",
			domains.WrongServer: "%s cannot be a name server for this domain", domains.NoPlace: "the project cannot have it: %s",
			domains.PayFirst: "the bills for your last domains are not paid yet. Pay them first",
		},
		fields: map[string]string{
			domains.FieldFirstName: "first name", domains.FieldLastName: "last name", domains.FieldFirm: "firm", domains.FieldStreet: "street, with the number of the house", domains.FieldPostcode: "postcode",
			domains.FieldCity: "city", domains.FieldRegion: "region", domains.FieldCountry: "country", domains.FieldEmail: "email address", domains.FieldPhone: "telephone number",
		},
	},
	"de": {
		registrar:  "Registriert wird bei %s.",
		holder:     "Die Domain wird registriert, sobald Sie bestellt haben, für die Person oder Firma, die Sie als Inhaber eintragen. Die Vergabestelle nimmt sie nicht zurück.",
		holderPaid: "Die Domain wird registriert, sobald Ihre Zahlung da ist, für die Person oder Firma, die Sie als Inhaber eintragen. Bis dahin kann sie jemand anderes bekommen, dann erhalten Sie das Geld dafür zurück. Die Vergabestelle nimmt sie nicht zurück.",
		first:      "Der erste Zeitraum geht vom %s bis zum %s.", both: "Jetzt für beides zu bezahlen: %s.", renews: "für %s von %s",
		agree:        "Als Inhaber von %s oder in dessen Namen stimme ich dem Registrierungsvertrag mit %s zu: %s. Als Inhaber habe ich Rechte und Pflichten: %s",
		agreeCountry: "Als Inhaber von %s oder in dessen Namen stimme ich dem Registrierungsvertrag mit %s zu: %s, und den Bedingungen der Vergabestelle für .%s: %s",
		being:        "Die Domain wird jetzt registriert. Das dauert meist einige Minuten, danach bekommen Sie noch eine E-Mail. Falls jemand anderes schneller war, bekommen Sie das Geld zurück.",
		beingPaid:    "Die Domain wird registriert, sobald Ihr Geld da ist. Falls bis dahin jemand anderes schneller ist, bekommen Sie zurück, was Sie dafür bezahlt haben.",
		faults: map[domains.Fault]string{
			domains.NotAName: "ein Name besteht aus Buchstaben von a bis z, Ziffern und Bindestrichen dazwischen", domains.NotSold: "Domains mit dieser Endung gibt es hier nicht",
			domains.Taken: "%s hat schon jemand. Bitte wählen Sie einen anderen Namen", domains.Premium: "%s kostet mehr als andere mit dieser Endung und wird hier nicht verkauft. Bitte wählen Sie einen anderen Namen",
			domains.NobodyKnows: "die Vergabestelle sagt gerade nicht, ob dieser Name frei ist. Versuchen Sie es in einer Minute noch einmal",
			domains.Missing:     "geben Sie zum Inhaber noch an: %s", domains.Wrong: "das kann zum Inhaber nicht stimmen: %s", domains.WrongPhone: "geben Sie die Telefonnummer des Inhabers mit der Vorwahl des Landes ein, zum Beispiel +49 30 1234567",
			domains.Refused: "der Registrar nimmt das nicht an: %s", domains.NoTarget: "wählen Sie das Projekt, das die Domain bekommt, oder geben Sie mindestens zwei Nameserver ein",
			domains.WrongServer: "%s kann kein Nameserver für diese Domain sein", domains.NoPlace: "das Projekt kann sie nicht bekommen: %s",
			domains.PayFirst: "die Rechnungen für Ihre letzten Domains sind noch nicht bezahlt. Bitte bezahlen Sie sie zuerst",
		},
		fields: map[string]string{
			domains.FieldFirstName: "Vorname", domains.FieldLastName: "Nachname", domains.FieldFirm: "Firma", domains.FieldStreet: "Straße mit Hausnummer", domains.FieldPostcode: "Postleitzahl",
			domains.FieldCity: "Ort", domains.FieldRegion: "Region", domains.FieldCountry: "Land", domains.FieldEmail: "E-Mail-Adresse", domains.FieldPhone: "Telefonnummer",
		},
	},
}
