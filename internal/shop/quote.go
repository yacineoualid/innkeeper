// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/google/uuid"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	shopv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/domains"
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
	language, err := reads(ctx, q, req.GetLanguage())
	if err != nil {
		return out, err
	}
	id, err := uuid.Parse(req.GetPriceId())
	if err != nil {
		return out, notSold.in(language)
	}
	row, err := q.GetPriceOfProduct(ctx, id)
	known := goods[row.Product.Kind] != salesv1.ProductKind_PRODUCT_KIND_UNSPECIFIED || row.Product.Kind == kindDomain && c != nil
	if store.IsNotFound(err) || err == nil && (row.ProductPrice.EndedAt != nil || row.Product.Shelf != "on_sale" || !known) {
		return out, notSold.in(language)
	}
	if err != nil {
		return out, err
	}
	if row.Product.Kind == kindDomain {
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
	out.prospect = billing.Prospect{Buyer: buyer, Product: shown, Price: row.ProductPrice, Language: language}
	out.out = &shopv1.QuoteResponse{ProductName: shown.Name, Button: wordsIn(language).button, NumberState: sales.BuyerMessage(buyer).GetNumberState()}
	if strings.TrimSpace(req.GetVoucher()) != "" {
		v, problem, err := s.voucher(ctx, q, language, req.GetVoucher(), row.ProductPrice, req.GetBuyer().GetEmail(), c != nil, false)
		if err != nil {
			return out, err
		}
		if problem == "" {
			out.prospect.Voucher, out.out.Voucher = &v, v.Code
		}
		out.out.VoucherProblem = problem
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

// voucher finds one by its code, or says why it cannot be used. Whoever tries many that do not
// exist waits.
func (s *Service) voucher(ctx context.Context, q *db.Queries, language, code string, price db.ProductPrice, email string, known, lock bool) (db.Voucher, string, error) {
	from := auth.PeerAddr(ctx)
	if !s.codes.Left(from) {
		return db.Voucher{}, wordsIn(language).manyCodes, nil
	}
	if !known && email != "" {
		var err error
		if known, err = q.KnownEmail(ctx, strings.TrimSpace(email)); err != nil {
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
	months := period.Period(p.Price.Period).Months()
	d := deal{
		language: p.Language, product: p.Product.Name, description: oneLine(p.Product.Description, maxFact), period: p.Price.Period, months: months, early: o.Early,
		each: money(o.Each.Units()), later: money(o.Later.Units()), gross: out.GetGross(), times: o.Times, plusTax: o.Tax.Kind == tax.Asked, nowPlus: o.First.PlusTax, voucher: out.GetVoucher(),
	}
	if o.Fee.Units() > 0 {
		d.fee = money(o.Fee.Units())
	}
	if q.domain == nil { // nobody rents a name by the month
		d.byMonth = perMonth(d.each, months)
	}
	d.tax, d.untaxed = paper.TaxText(p.Language, o.TaxMessage(), o.Note)
	for _, l := range o.First.Lines {
		if l.From != nil && l.To != nil {
			d.from, d.to = *l.From, *l.To
		}
	}
	if d.from.IsZero() && months > 0 {
		// The first period costs nothing, and the fee something.
		d.from = o.Day
		d.to = period.Period(p.Price.Period).Next(d.from, d.from.Day()).AddDate(0, 0, -1)
	}
	out.Facts = d.facts()
	if q.domain != nil {
		out.Facts = append(out.Facts, domainFacts(p.Language, q.domain)...)
	}
}

// consents fills in what has to be ticked, and the texts that it is about.
func (s *Service) consents(ctx context.Context, db *db.Queries, q *quote) error {
	w, p := wordsIn(q.prospect.Language), q.prospect
	shown, all, err := s.texts(ctx, db, p.Language)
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
	if q.domain != nil {
		add(shopv1.ConsentKind_CONSENT_KIND_DOMAIN, agreementText(p.Language, q.domain))
	}
	if p.Buyer.Firm {
		return nil
	}
	switch {
	case withdrawal.Applies(p.Buyer.Country):
		add(shopv1.ConsentKind_CONSENT_KIND_BEGIN, w.begin)
	case p.Buyer.Country == "US" && period.Period(p.Price.Period).Months() > 0:
		later := paper.Every(p.Language, form.Message(q.offer.Later.Units(), p.Price.Currency), p.Price.Period)
		if q.offer.Tax.Kind == tax.Asked {
			later += paper.PlusTax(p.Language)
		}
		add(shopv1.ConsentKind_CONSENT_KIND_RENEWAL, fmt.Sprintf(w.renewal, later))
	}
	return nil
}

// ways fills in how it can be paid.
func (s *Service) ways(ctx context.Context, db *db.Queries, q *quote) error {
	service, err := billing.ShopService(ctx, db, q.at.staff)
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
