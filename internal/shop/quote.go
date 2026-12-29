// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sales/voucher"
	"github.com/yacineoualid/innkeeper/internal/sales/withdrawal"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

// maxFact is how much of a product's description stands above the button.
const maxFact = 300

// quote is what an order would be, worked out.
type quote struct {
	at       place
	prospect billing.Prospect
	// product is as the host calls it: the prospect has the words of the customer.
	product db.Product
	offer   billing.Offer
	out     *shopv1.QuoteResponse
	texts   []sales.Text
	// service is through which it can be paid; nil for none.
	service *db.PaymentService
	// own is set for somebody who is a customer already.
	own *own
	// domain is what is ordered, if that is a domain.
	domain *domains.Wanted
	// along is a domain that is ordered together with it. noDomain is why there is none, if somebody
	// wanted one.
	along    *domains.Wanted
	noDomain error
}

// registers is the domain that an order would register. Nil for none.
func (n quote) registers() *domains.Wanted {
	if n.domain != nil {
		return n.domain
	}
	return n.along
}

// Quote implements the ShopService.
func (s *Service) Quote(ctx context.Context, req *shopv1.QuoteRequest) (*shopv1.QuoteResponse, error) {
	q := s.store.Queries()
	at, err := s.at(ctx, q)
	if err != nil {
		return nil, s.shut(ctx, req.GetLanguage(), err)
	}
	out, err := s.quote(ctx, q, at, req, s.cfg.Sales.LooseBuyer(ctx, req.GetBuyer(), at.seller), nil, nil)
	if err != nil {
		return nil, s.fail(ctx, "work out what an order costs", err)
	}
	return out.out, nil
}

// quote works out what something costs for somebody, and all that has to stand next to the
// button. c is set for a customer who orders something more, and wish for one who orders a domain.
func (s *Service) quote(ctx context.Context, q *db.Queries, at place, req *shopv1.QuoteRequest, buyer db.Buyer, c *own, wish *shopv1.DomainWish) (quote, error) {
	out := quote{at: at, own: c}
	language, err := reads(ctx, q, at.seller.ID, req.GetLanguage())
	if err != nil {
		return out, err
	}
	var row db.GetPriceOfProductRow
	var until *time.Time
	if wish.GetBackId() != "" && c != nil && s.cfg.Domains != nil {
		// What it costs is not the page's to say.
		back, price, day, err := s.cfg.Domains.Back(ctx, q, c.org.ID, wish.GetBackId(), at.seller.Currency)
		if err != nil {
			return out, domains.Say(language, back.Name, err)
		}
		out.domain, row, until = &back, price, &day
	} else if row, err = s.offered(ctx, q, at.seller.ID, language, req.GetPriceId(), c != nil); err != nil {
		return out, err
	}
	if row.Product.PlanID != nil && at.numbers != nil {
		l, err := plans.LimitsOfPlans(ctx, q, *row.Product.PlanID)
		if err != nil {
			return out, err
		}
		if !at.hasRoom(l[*row.Product.PlanID], c == nil) {
			return out, soldOut.in(language)
		}
	}
	if row.Product.Kind == sales.KindReselling && c != nil {
		if err := s.cfg.Sales.MayResell(ctx, q, row.Product, c.org); connect.CodeOf(err) == connect.CodeFailedPrecondition {
			return out, resellsAlready.in(language)
		} else if err != nil {
			return out, err
		}
	}
	if row.Product.Kind == kindDomain && out.domain == nil {
		if out.domain, err = s.wants(ctx, q, at, language, wish, row); err != nil {
			return out, err
		}
	}
	in, err := sales.WordsIn(ctx, q, language)
	if err != nil {
		return out, err
	}
	buyer.Language = language
	out.product = row.Product
	shown := row.Product
	shown.Name, shown.Description = in.Name(shown.ID, shown.Name), in.Description(shown.ID, shown.Description)
	if out.domain != nil {
		shown.Name, shown.Description = sales.DomainName(out.domain.Name), ""
	}
	out.prospect = billing.Prospect{Buyer: buyer, Product: shown, Price: row.ProductPrice, Language: language, Until: until}
	out.out = &shopv1.QuoteResponse{ProductName: shown.Name, Button: wordsIn(language).button, NumberState: sales.BuyerMessage(buyer).GetNumberState()}
	if req.GetWish().GetName() != "" && c == nil {
		if err := s.goAlong(ctx, q, &out, req.GetWish()); err != nil {
			return out, err
		}
	}
	if strings.TrimSpace(req.GetVoucher()) != "" {
		if err := s.takeVoucher(ctx, q, &out, req.GetVoucher(), req.GetBuyer().GetEmail()); err != nil {
			return out, err
		}
	}
	// Stripe is asked for a tax of the USA only once there is an address.
	whole := len(buyer.AddressLines) > 0 && buyer.City != "" && buyer.Region != "" && buyer.Postcode != ""
	if whole && c == nil && buyer.Country == "US" {
		if ok, _ := s.prices.Allow(auth.PeerAddr(ctx)); !ok {
			return out, manyPrices.in(language)
		}
		if ok, _ := s.allPrices.Allow(netip.IPv4Unspecified()); !ok {
			s.log.WarnContext(ctx, "so many prices with a tax of the USA were asked for that the shop holds them back")
			return out, manyPrices.in(language)
		}
	}
	if out.offer, err = s.cfg.Billing.Offer(ctx, out.prospect, whole); err != nil {
		return out, err
	}
	if out.offer.First.Gross.Units() <= 0 {
		return out, freeFirst.in(language)
	}
	s.sums(&out)
	if err := s.consents(ctx, q, &out); err != nil || c != nil {
		return out, err
	}
	return out, s.ways(ctx, q, &out)
}

// offered finds a price that somebody can order at, of the firm whose shop it is. again says that they are a customer already.
func (s *Service) offered(ctx context.Context, q *db.Queries, seller uuid.UUID, language, price string, again bool) (db.GetPriceOfProductRow, error) {
	id, err := uuid.Parse(price)
	if err != nil {
		return db.GetPriceOfProductRow{}, notSold.in(language)
	}
	row, err := q.GetPriceOfProduct(ctx, id)
	known := goods[row.Product.Kind] != salesv1.ProductKind_PRODUCT_KIND_UNSPECIFIED || row.Product.Kind == kindDomain && again
	if store.IsNotFound(err) || err == nil && (row.Product.SellerID != seller || row.ProductPrice.EndedAt != nil || row.Product.Shelf != "on_sale" || !known) {
		return row, notSold.in(language)
	}
	return row, err
}

// takeVoucher takes a voucher off what it is for: the hosting, or else the domain that goes with it.
func (s *Service) takeVoucher(ctx context.Context, q *db.Queries, out *quote, code, email string) error {
	p := &out.prospect
	v, problem, err := s.voucher(ctx, q, p.Language, code, p.Price, email, out.own != nil, false)
	if err != nil {
		return err
	}
	if problem == "" {
		p.Voucher, out.out.Voucher = &v, v.Code
		return nil
	}
	out.out.VoucherProblem = problem
	if p.Along == nil {
		return nil
	}
	if v, problem, err = s.voucher(ctx, q, p.Language, code, p.Along.Price, email, out.own != nil, false); err != nil || problem != "" {
		return err
	}
	p.Along.Voucher, out.along.Voucher = &v, true
	out.out.Voucher, out.out.VoucherProblem = v.Code, ""
	return nil
}

// voucher finds one by its code, or says why it cannot be used. Whoever tries many that do not
// exist waits.
func (s *Service) voucher(ctx context.Context, q *db.Queries, language, code string, price db.ProductPrice, email string, known, lock bool) (db.Voucher, string, error) {
	from := auth.PeerAddr(ctx)
	if !s.codes.Left(from) {
		return db.Voucher{}, wordsIn(language).manyCodes, nil
	}
	if !known && email != "" {
		var err error
		if known, err = q.KnownEmail(ctx, db.KnownEmailParams{BrandID: brands.Here(ctx).ID, Email: strings.TrimSpace(email)}); err != nil {
			return db.Voucher{}, "", err
		}
	}
	v, why, err := sales.FindVoucher(ctx, q, code, price, known, s.cfg.Now(), lock)
	if why == voucher.Unknown {
		s.codes.Allow(from)
	}
	return v, wordsIn(language).vouchers[why], err
}

// sums fills in what it costs, and the facts above the button.
func (s *Service) sums(q *quote) {
	o, p, out := q.offer, q.prospect, q.out
	money := func(units int64) *salesv1.Money { return form.Message(units, p.Price.Currency) }
	out.Lines, out.Taxes = o.Messages()
	out.Net, out.Tax, out.Gross, out.PlusTax = money(o.First.Net.Units()), money(o.First.Tax.Units()), money(o.First.Gross.Units()), o.First.PlusTax
	d := deal{language: p.Language, gross: out.GetGross(), nowPlus: o.First.PlusTax, plusTax: o.Tax.Kind == tax.Asked}
	d.tax, d.untaxed = paper.TaxText(p.Language, o.TaxMessage(), o.Note)
	// of is the deal about one of the things that are ordered.
	of := func(product db.Product, price db.ProductPrice, c billing.Costs, v *db.Voucher) deal {
		d := d
		d.product, d.description, d.period, d.months = product.Name, oneLine(product.Description, maxFact), price.Period, period.Period(price.Period).Months()
		d.each, d.later, d.times, d.from, d.to = money(c.Each.Units()), money(c.Later.Units()), c.Times, c.From, c.To
		if c.Fee.Units() > 0 {
			d.fee = money(c.Fee.Units())
		}
		if v != nil {
			d.voucher = v.Code
		}
		return d
	}
	main := of(p.Product, p.Price, o.Costs, p.Voucher)
	main.early = o.Early
	main.back = q.domain != nil && q.domain.Back != nil
	if q.domain == nil { // nobody rents a name by the month
		main.byMonth = perMonth(main.each, main.months)
	}
	if p.Along == nil {
		out.Facts = main.facts()
		if q.domain != nil {
			out.Facts = append(out.Facts, domainFacts(p.Language, q.domain, false)...)
		}
		return
	}
	along := of(p.Along.Product, p.Along.Price, *o.Along, p.Along.Voucher)
	along.early = !p.Buyer.Firm && o.Early
	main.together, along.together = true, true
	out.DomainName = along.product
	out.Facts = append(append(main.facts(), along.facts()...), domainFacts(p.Language, q.along, true)...)
	out.Facts = append(out.Facts, main.sum())
}

// consents fills in what has to be ticked, and the texts that it is about.
func (s *Service) consents(ctx context.Context, db *db.Queries, q *quote) error {
	w, p := wordsIn(q.prospect.Language), q.prospect
	shown, all, err := s.texts(ctx, db, q.at.seller.ID, p.Language)
	if err != nil {
		return err
	}
	var asks map[uuid.UUID]bool
	if q.own != nil {
		if asks, err = notYet(ctx, db, q.own.org.ID, all); err != nil {
			return err
		}
	}
	var names []string
	for i, t := range all {
		// What they agreed to before holds for this, too: it is shown and sent, and not asked for.
		holds := t.Asks
		t.Asks = holds && (q.own == nil || asks[t.Version])
		// Only consumers can withdraw.
		if holds || slices.Contains([]string{"privacy", "data"}, t.Role) || t.Role == "withdrawal" && !p.Buyer.Firm {
			q.texts, q.out.Texts = append(q.texts, t), append(q.out.Texts, shown[i])
		}
		if t.Asks {
			names = append(names, t.Name)
		}
	}
	add := func(kind shopv1.ConsentKind, text string) {
		q.out.Consents = append(q.out.Consents, &shopv1.Consent{Kind: kind, Text: text})
	}
	if len(names) > 0 {
		add(shopv1.ConsentKind_CONSENT_KIND_TERMS, fmt.Sprintf(w.terms, strings.Join(names, ", ")))
	}
	if d := q.registers(); d != nil {
		add(shopv1.ConsentKind_CONSENT_KIND_DOMAIN, domains.AgreementText(p.Language, d.Name, d.Sold))
	}
	if p.Buyer.Firm {
		return nil
	}
	switch {
	case withdrawal.Applies(p.Buyer.Country):
		begin := w.begin
		if q.domain != nil && q.domain.BackLate {
			begin = w.domain.beginBack
		}
		add(shopv1.ConsentKind_CONSENT_KIND_BEGIN, begin)
	case p.Buyer.Country == "US" && (period.Period(p.Price.Period).Months() > 0 || p.Along != nil):
		add(shopv1.ConsentKind_CONSENT_KIND_RENEWAL, fmt.Sprintf(w.renewal, q.laters()))
	}
	return nil
}

// laters are the prices at which it renews, such as "€6.50 a month, and tulips.com at €9 a year".
func (n quote) laters() string {
	p := n.prospect
	later := func(c billing.Costs, price db.ProductPrice) string {
		out := paper.Every(p.Language, form.Message(c.Later.Units(), price.Currency), price.Period)
		if n.offer.Tax.Kind == tax.Asked {
			out += paper.PlusTax(p.Language)
		}
		return out
	}
	var all []string
	if period.Period(p.Price.Period).Months() > 0 {
		all = append(all, later(n.offer.Costs, p.Price))
	}
	if p.Along != nil {
		all = append(all, fmt.Sprintf(wordsIn(p.Language).domain.renews, n.along.Name, later(*n.offer.Along, p.Along.Price)))
	}
	return strings.Join(all, ", ")
}

// ways fills in how it can be paid.
func (s *Service) ways(ctx context.Context, db *db.Queries, q *quote) error {
	service, err := billing.ShopService(ctx, db, q.at.seller.ID, q.at.staff)
	switch {
	case billing.NoGateway(err):
	case err != nil:
		return err
	default:
		if q.out.Checkout = s.cfg.Billing.ShopCheckout(service, q.offer.First.Gross); q.out.GetCheckout() != nil {
			q.service, q.out.Trial = &service, !service.Real
			if period.Period(q.prospect.Price.Period).Months() > 0 {
				q.out.KeepText = billing.KeepText(q.prospect.Language, q.at.host())
			}
		}
	}
	// Somebody in another country cannot always send money for nothing. That is theirs to know.
	q.out.Transfer = q.at.seller.BankNumber != ""
	if q.out.GetCheckout() == nil && !q.out.GetTransfer() {
		return nobodyPays.in(q.prospect.Language)
	}
	return nil
}
