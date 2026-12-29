// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/types/known/timestamppb"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// mostEndings is how many a host can sell, and askAtOnce how many a registrar is asked about
	// in one go.
	mostEndings, askAtOnce = 200, 20
)

var (
	errNoEnding = connect.NewError(connect.CodeNotFound, "you do not sell an ending with this ID")
	errNoRates  = connect.NewError(connect.CodeFailedPrecondition, "there is no rate of exchange between what the registrar charges in and this currency now")

	endingLike = regexp.MustCompile(`^[a-z]{2,63}$`)
	// ofCountries are endings of countries whose rules are known, and are like those of all
	// others as far as Innkeeper goes (ADR-0053, Q5).
	ofCountries = strings.Fields("at be ch co de eu io me nl us")
	// forSome are for members of a trade or a kind of organization, who have to prove it.
	forSome = strings.Fields("aero arpa asia bank cat coop edu gov insurance int jobs law mil museum music name ngo ong pharmacy post pro realtor tel travel xxx")
)

// notSold says why Innkeeper does not sell an ending, whatever a registrar says. Empty if it does.
func notSold(name string) string {
	switch {
	case strings.Contains(name, "."):
		return "Innkeeper sells names right below an ending of one part, such as .com."
	case strings.HasPrefix(name, "xn--"):
		return "Innkeeper does not sell endings in other scripts yet."
	case !endingLike.MatchString(name):
		return "This is no ending of a domain."
	case name == "uk":
		return "The rules of .uk change to those of .com on 11 May 2027. Innkeeper sells it after that."
	case len(name) == 2 && !slices.Contains(ofCountries, name):
		return "Innkeeper does not know the rules of this country's domains yet."
	case slices.Contains(forSome, name):
		return "This ending is only for members of a trade or of a kind of organization, who have to prove it."
	}
	return ""
}

func amountOf(units pgtype.Int8, currency *string) *money.Amount {
	if !units.Valid || currency == nil {
		return nil
	}
	a, err := money.New(units.Int64, *currency)
	if err != nil {
		return nil
	}
	return &a
}

func amountMessage(a *money.Amount) *salesv1.Money {
	if a == nil {
		return nil
	}
	return form.Message(a.Units(), a.Currency())
}

// costs is what the registrar charges.
type costs struct{ register, renew, move, restore, restoreEarly *money.Amount }

func costsOf(e db.DomainEnding) costs {
	of := func(n pgtype.Int8) *money.Amount { return amountOf(n, e.CostCurrency) }
	return costs{of(e.CostRegister), of(e.CostRenew), of(e.CostMove), of(e.CostRestore), of(e.CostRestoreEarly)}
}

// year is the most that a year costs: whoever buys one pays the same for each (Q1). Nil if that
// is not known.
func (c costs) year() *money.Amount {
	if c.register == nil || c.renew == nil {
		return nil
	}
	most := c.register
	for _, a := range []*money.Amount{c.renew, c.move} {
		if a != nil && a.Units() > most.Units() {
			most = a
		}
	}
	return most
}

// back is what it costs to get a domain back, with the year that has to be paid then.
func (c costs) back() *money.Amount {
	if c.restore == nil || c.renew == nil {
		return nil
	}
	sum, err := c.restore.Add(*c.renew)
	if err != nil {
		return nil
	}
	return &sum
}

// in says what an amount is in another currency. Nil if there is none, or no rate.
func (s *Service) in(ctx context.Context, a *money.Amount, currency string) (*money.Amount, error) {
	if a == nil {
		return nil, nil
	}
	out, err := s.cfg.InCurrency(ctx, *a, currency)
	if connect.CodeOf(err) == connect.CodeFailedPrecondition {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// home is how a consumer in the seller's own country is taxed.
func home(ctx context.Context, q *db.Queries, seller db.Seller, on time.Time) (sales.Deal, error) {
	return sales.DealOf(ctx, q, seller, uuid.Nil, &db.Buyer{Country: seller.Country, Region: seller.Region, Postcode: seller.Postcode, AddressLines: seller.AddressLines, City: seller.City}, on)
}

// left is what stays with the host of a price: without tax, and less what a year costs.
func left(deal sales.Deal, price money.Amount, taxIncluded bool, cost *money.Amount) (*money.Amount, error) {
	if cost == nil {
		return nil, nil
	}
	t, err := deal.Tax(false).Price(price, taxIncluded)
	if err != nil {
		return nil, err
	}
	less, err := cost.Neg()
	if err != nil {
		return nil, err
	}
	out, err := t.Net.Add(less)
	return &out, err
}

// reading is what there is to know about endings before one looks at them.
type reading struct {
	seller db.Seller
	deal   sales.Deal
	prices map[uuid.UUID][]db.ProductPrice
	rows   []db.ListDomainEndingsRow
}

func (s *Service) read(ctx context.Context, q *db.Queries, id uuid.UUID) (reading, error) {
	var (
		r   reading
		err error
	)
	if r.seller, err = sellers.First(ctx, q); store.IsNotFound(err) {
		return r, errNoSeller
	}
	if err != nil {
		return r, err
	}
	if r.deal, err = home(ctx, q, r.seller, s.now()); err != nil {
		return r, err
	}
	if r.rows, err = q.ListDomainEndings(ctx, id); err != nil {
		return r, err
	}
	ids := make([]uuid.UUID, len(r.rows))
	for i, e := range r.rows {
		ids[i] = e.Product.ID
	}
	offered, err := q.ListOfferedPrices(ctx, ids)
	r.prices = map[uuid.UUID][]db.ProductPrice{}
	for _, p := range offered {
		r.prices[p.ProductID] = append(r.prices[p.ProductID], p)
	}
	return r, err
}

// yearly is the price for a year in a currency, or nil.
func (r reading) yearly(product uuid.UUID, currency string) *db.ProductPrice {
	for _, p := range r.prices[product] {
		if p.Period == "year" && p.Currency == currency {
			return &p
		}
	}
	return nil
}

// leftOf is what stays of the price for a year in the seller's currency. Nil if there is none, or
// if nobody can say.
func (s *Service) leftOf(ctx context.Context, r reading, e db.ListDomainEndingsRow) (*money.Amount, error) {
	p := r.yearly(e.Product.ID, r.seller.Currency)
	if p == nil {
		return nil, nil
	}
	cost, err := s.in(ctx, costsOf(e.DomainEnding).year(), r.seller.Currency)
	if err != nil {
		return nil, err
	}
	price, err := money.New(p.Amount, p.Currency)
	if err != nil {
		return nil, err
	}
	return left(r.deal, price, p.TaxIncluded, cost)
}

func (s *Service) endingMessage(ctx context.Context, r reading, row db.ListDomainEndingsRow) (*domainv1.Tld, error) {
	e, c := row.DomainEnding, costsOf(row.DomainEnding)
	out := &domainv1.Tld{
		Id: e.ProductID.String(), Name: e.Name, OnSale: row.Product.Shelf == sales.ShelfOnSale, Cannot: e.Cannot, EarlyDays: uint32(e.EarlyDays), RestoreDays: uint32(e.RestoreDays), //nolint:gosec // some days
		Signs: e.Signs, Domains: uint32(row.Living), //nolint:gosec // a count
		Costs: &domainv1.TldCosts{
			Register: amountMessage(c.register), Renew: amountMessage(c.renew), Move: amountMessage(c.move), Restore: amountMessage(c.restore), RestoreEarly: amountMessage(c.restoreEarly), LookedAt: timestamppb.New(e.LookedAt),
		},
	}
	if row.RegistrarThere {
		out.RegistrarId = e.RegistrarID.String()
	} else {
		out.Cannot = "The account with " + names[row.RegistrarKind] + " is disconnected."
	}
	for _, p := range r.prices[e.ProductID] {
		out.Prices = append(out.Prices, sales.PriceMessage(p))
	}
	year, err := s.in(ctx, c.year(), r.seller.Currency)
	if err != nil {
		return nil, err
	}
	back, err := s.in(ctx, c.back(), r.seller.Currency)
	if err != nil {
		return nil, err
	}
	out.Costs.YearHere, out.Costs.RestoreHere = amountMessage(year), amountMessage(back)
	stays, err := s.leftOf(ctx, r, row)
	out.Left = amountMessage(stays)
	return out, err
}

var roundings = map[domainv1.Rounding]string{
	domainv1.Rounding_ROUNDING_NONE: "none", domainv1.Rounding_ROUNDING_99: "99", domainv1.Rounding_ROUNDING_90: "90", domainv1.Rounding_ROUNDING_50: "50", domainv1.Rounding_ROUNDING_WHOLE: "whole",
}

// ListTlds implements the TldService.
func (s *Service) ListTlds(ctx context.Context, _ *domainv1.ListTldsRequest) (*domainv1.ListTldsResponse, error) {
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list the endings", err)
	}
	r, err := s.read(ctx, q, uuid.Nil)
	if errors.Is(err, errNoSeller) {
		return &domainv1.ListTldsResponse{}, nil
	}
	if err != nil {
		return nil, s.fail(ctx, "list the endings", err)
	}
	out := &domainv1.ListTldsResponse{Currency: r.seller.Currency}
	for _, row := range r.rows {
		m, err := s.endingMessage(ctx, r, row)
		if err != nil {
			return nil, s.fail(ctx, "read an ending", err)
		}
		out.Tlds = append(out.Tlds, m)
	}
	if out.NameServers, err = s.LeadsHere(ctx, q); err != nil {
		return nil, s.fail(ctx, "read the name servers", err)
	}
	set, err := q.GetDomainSettings(ctx, r.seller.ID)
	switch {
	case store.IsNotFound(err):
		// People who buy for themselves read prices with tax, where there is one.
		out.Rule = &domainv1.PriceRule{Percent: 30, Rounding: domainv1.Rounding_ROUNDING_90, TaxIncluded: r.deal.Tax(false).Rate > 0}
	case err != nil:
		return nil, s.fail(ctx, "read how prices are proposed", err)
	default:
		out.Rule = &domainv1.PriceRule{Percent: uint32(set.RulePercent), TaxIncluded: set.RuleTaxIncluded} //nolint:gosec // up to 1,000
		for k, n := range roundings {
			if n == set.RuleRounding {
				out.Rule.Rounding = k
			}
		}
		if set.RulePlus > 0 {
			out.Rule.Plus = form.Message(set.RulePlus, set.RuleCurrency)
		}
	}
	return out, nil
}

// asked are the endings that somebody wrote, each once, and why some cannot be sold.
func asked(in []string) (good []string, refused []*domainv1.AddTldsResponse_Refused) {
	seen := map[string]bool{}
	for _, one := range in {
		name := strings.TrimLeft(strings.ToLower(strings.TrimSpace(one)), ".")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if why := notSold(name); why != "" {
			refused = append(refused, &domainv1.AddTldsResponse_Refused{Name: name[:min(len(name), 80)], Why: why})
			continue
		}
		good = append(good, name)
	}
	return good, refused
}

// ask asks a registrar about endings.
func (s *Service) ask(ctx context.Context, r db.Registrar, names []string) (map[string]registrar.Ending, error) {
	c, err := s.registrarOf(r)
	if err != nil {
		return nil, err
	}
	out := map[string]registrar.Ending{}
	for some := range slices.Chunk(names, askAtOnce) {
		all, err := c.Endings(ctx, some)
		if err != nil {
			return nil, err
		}
		for _, e := range all {
			out[e.Name] = e
		}
	}
	return out, nil
}

// note keeps what a registrar said of an ending.
func note(ctx context.Context, q *db.Queries, product, with uuid.UUID, e registrar.Ending, now time.Time) error {
	p := db.NoteDomainEndingParams{
		ProductID: product, RegistrarID: with, Cannot: e.Cannot, EarlyDays: int32(e.EarlyDays), RestoreDays: int32(e.RestoreDays), Signs: e.Signs, MovesByCode: e.MovesByCode, Asks: []string{}, Now: now, //nolint:gosec // some days
	}
	for _, a := range e.Asks {
		p.Asks = append(p.Asks, string(a))
	}
	for to, a := range map[*pgtype.Int8]*money.Amount{&p.CostRegister: e.Register, &p.CostRenew: e.Renew, &p.CostMove: e.Move, &p.CostRestore: e.Restore, &p.CostRestoreEarly: e.RestoreEarly} {
		if a == nil {
			continue
		}
		if currency := a.Currency(); p.CostCurrency == nil {
			p.CostCurrency = &currency
		} else if *p.CostCurrency != currency {
			return fmt.Errorf("the registrar charges for .%s in two currencies", e.Name)
		}
		*to = pgtype.Int8{Int64: a.Units(), Valid: true}
	}
	return q.NoteDomainEnding(ctx, p)
}

// AddTlds implements the TldService.
func (s *Service) AddTlds(ctx context.Context, req *domainv1.AddTldsRequest) (*domainv1.AddTldsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	good, refused := asked(req.GetNames())
	if len(good) == 0 && len(refused) == 0 {
		return nil, form.Invalid("enter an ending, such as .com")
	}
	if len(good)+len(refused) > mostEndings {
		return nil, form.Invalid("you can sell up to %d endings", mostEndings)
	}
	q := s.store.Queries()
	seller, err := sellers.First(ctx, q)
	if store.IsNotFound(err) {
		return nil, errNoSeller
	}
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	with, err := registrarsOf(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "list the registrars", err)
	}
	if id := req.GetRegistrarId(); id != "" {
		with = slices.DeleteFunc(with, func(r db.Registrar) bool { return r.ID.String() != id })
	}
	if len(with) == 0 {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "connect your account with a registrar first")
	}
	// Whoever has an ending for less gets it.
	type choice struct {
		of    db.Registrar
		said  registrar.Ending
		costs int64
	}
	best, why := map[string]choice{}, map[string]string{}
	for _, r := range with {
		all, err := s.ask(ctx, r, good)
		if err != nil {
			return nil, s.fail(ctx, "ask a registrar about endings", whyNot(r.Kind, err))
		}
		for _, name := range good {
			e := all[name]
			if e.Cannot != "" {
				why[name] = e.Cannot
				continue
			}
			here, err := s.in(ctx, costs{register: e.Register, renew: e.Renew, move: e.Move}.year(), seller.Currency)
			if err != nil {
				return nil, s.fail(ctx, "compare what registrars charge", err)
			}
			c := choice{of: r, said: e, costs: 1<<62 - 1}
			if here != nil {
				c.costs = here.Units()
			}
			if was, ok := best[name]; !ok || c.costs < was.costs {
				best[name] = c
			}
		}
	}
	now := s.now()
	out := &domainv1.AddTldsResponse{}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		out.Added, out.Refused = nil, slices.Clone(refused)
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		if _, err := q.LockSeller(ctx, seller.ID); err != nil { // one after the other
			return err
		}
		have, err := q.ListDomainEndings(ctx, uuid.Nil)
		if err != nil {
			return err
		}
		if len(have)+len(best) > mostEndings {
			return form.Invalid("you can sell up to %d endings", mostEndings)
		}
		for _, name := range good {
			c, ok := best[name]
			if !ok {
				out.Refused = append(out.Refused, &domainv1.AddTldsResponse_Refused{Name: name, Why: why[name]})
				continue
			}
			if slices.ContainsFunc(have, func(r db.ListDomainEndingsRow) bool { return r.DomainEnding.Name == name }) {
				out.Refused = append(out.Refused, &domainv1.AddTldsResponse_Refused{Name: name, Why: "It is in your list already."})
				continue
			}
			p, err := sales.NewEnding(ctx, q, seller.ID, name, now)
			if err != nil {
				return err
			}
			if err := q.InsertDomainEnding(ctx, db.InsertDomainEndingParams{ProductID: p.ID, Name: name, RegistrarID: c.of.ID, Now: now}); err != nil {
				return err
			}
			if err := note(ctx, q, p.ID, c.of.ID, c.said, now); err != nil {
				return err
			}
			out.Added = append(out.Added, name)
		}
		if len(out.Added) == 0 {
			return nil
		}
		return by.Record(ctx, q, audit.ActionEndingsAdded, "seller", seller.ID, now, map[string]string{"endings": strings.Join(out.GetAdded(), " ")})
	})
	if err != nil {
		return nil, s.fail(ctx, "add endings", err)
	}
	return out, nil
}

// rule makes a price of what something costs.
type rule struct {
	percent     int64
	plus        money.Amount
	rounding    string
	taxIncluded bool
}

func parseRule(in *domainv1.PriceRule, currency string) (rule, error) {
	r := rule{percent: int64(in.GetPercent()), rounding: roundings[in.GetRounding()], taxIncluded: in.GetTaxIncluded()}
	if r.percent > 1000 {
		return r, form.Invalid("more than 1,000%% on top is too much")
	}
	if r.rounding == "" {
		return r, form.Invalid("say how prices are rounded")
	}
	var err error
	if r.plus, err = money.New(0, currency); err != nil {
		return r, form.Invalid("choose a currency")
	}
	if in.GetPlus() != nil {
		if r.plus, err = form.Amount(in.GetPlus()); err != nil {
			return r, err
		}
		if r.plus.Currency() != currency || r.plus.Units() < 0 {
			return r, form.Invalid("what comes on top has to be in %s", currency)
		}
	}
	return r, nil
}

// up divides and rounds up: a price is never lower than the rule says.
func up(a, b int64) int64 { return (a + b - 1) / b }

// price is what the rule makes of a cost, which is in the currency of the price.
func (r rule) price(cost money.Amount, deal sales.Deal) (money.Amount, error) {
	// In millionths, nothing overflows: a cost is a few cents to some thousands.
	if cost.Units() < 0 || cost.Units() > 1e12 {
		return money.Amount{}, money.ErrTooLarge
	}
	net, err := money.New(up(cost.Units()*(100+r.percent), 100), cost.Currency())
	if err != nil {
		return net, err
	}
	if net, err = net.Add(r.plus); err != nil {
		return net, err
	}
	out := net
	if r.taxIncluded {
		tax, err := deal.Tax(false).Rate.On(net)
		if err != nil {
			return net, err
		}
		if out, err = net.Add(tax); err != nil {
			return net, err
		}
	}
	return r.round(out)
}

// round goes up to the next price that looks like one. Where there are no cents, it is the last
// two digits that count.
func (r rule) round(a money.Amount) (money.Amount, error) {
	c, _ := money.CurrencyOf(a.Currency())
	whole := int64(100)
	for range c.Decimals - 2 {
		whole *= 10
	}
	if c.Decimals == 1 {
		whole = 10
	}
	tail := map[string]int64{"99": whole - whole/100, "90": whole * 9 / 10, "50": whole / 2, "whole": 0}
	end, ok := tail[r.rounding]
	if !ok {
		return a, nil
	}
	n := a.Units() - a.Units()%whole + end
	if n < a.Units() {
		n += whole
	}
	return money.New(n, a.Currency())
}

// ProposePrices implements the TldService.
func (s *Service) ProposePrices(ctx context.Context, req *domainv1.ProposePricesRequest) (*domainv1.ProposePricesResponse, error) {
	if _, err := form.CallerOf(ctx); err != nil {
		return nil, err
	}
	by, err := parseRule(req.GetRule(), req.GetCurrency())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "propose prices", err)
	}
	r, err := s.read(ctx, q, uuid.Nil)
	if err != nil {
		return nil, s.fail(ctx, "propose prices", err)
	}
	out := &domainv1.ProposePricesResponse{}
	unknown := 0
	for _, row := range r.rows {
		c := costsOf(row.DomainEnding)
		proposed := &domainv1.ProposePricesResponse_Proposal{TldId: row.Product.ID.String()}
		for to, cost := range map[**salesv1.Money]*money.Amount{&proposed.Year: c.year(), &proposed.Back: c.back()} {
			here, err := s.in(ctx, cost, req.GetCurrency())
			if err != nil {
				return nil, s.fail(ctx, "read the rates of exchange", err)
			}
			if here == nil {
				if cost != nil {
					unknown++
				}
				continue
			}
			p, err := by.price(*here, r.deal)
			if err != nil {
				return nil, s.fail(ctx, "work out a price", err)
			}
			*to = amountMessage(&p)
		}
		if proposed.GetYear() != nil {
			out.Proposals = append(out.Proposals, proposed)
		}
	}
	if len(out.GetProposals()) == 0 && unknown > 0 {
		return nil, errNoRates
	}
	if err := q.SaveDomainRule(ctx, db.SaveDomainRuleParams{
		SellerID: r.seller.ID, Percent: int32(by.percent), Plus: by.plus.Units(), Currency: req.GetCurrency(), Rounding: by.rounding, TaxIncluded: by.taxIncluded, //nolint:gosec // up to 1,000
	}); err != nil {
		return nil, s.fail(ctx, "keep how prices are proposed", err)
	}
	return out, nil
}

// lockEnding returns an ending that nobody else changes until the transaction ends.
func lockEnding(ctx context.Context, q *db.Queries, id string) (db.LockDomainEndingRow, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return db.LockDomainEndingRow{}, errNoEnding
	}
	e, err := q.LockDomainEnding(ctx, parsed)
	if store.IsNotFound(err) {
		return e, errNoEnding
	}
	return e, err
}

// SetTldPrices implements the TldService.
func (s *Service) SetTldPrices(ctx context.Context, req *domainv1.SetTldPricesRequest) (*domainv1.SetTldPricesResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := money.CurrencyOf(req.GetCurrency()); !ok {
		return nil, form.Invalid("choose a currency")
	}
	if len(req.GetPrices()) > mostEndings {
		return nil, form.Invalid("these are more endings than you can sell")
	}
	units := func(m *salesv1.Money) (*int64, error) {
		if m == nil {
			return nil, nil
		}
		a, err := form.Amount(m)
		if err != nil {
			return nil, err
		}
		if a.Currency() != req.GetCurrency() {
			return nil, form.Invalid("a price is in %s, and not in %s", a.Currency(), req.GetCurrency())
		}
		if a.Units() <= 0 {
			return nil, form.Invalid("a domain has to cost something: the registrar charges you for each")
		}
		n := a.Units()
		return &n, nil
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		for _, p := range req.GetPrices() {
			e, err := lockEnding(ctx, q, p.GetTldId())
			if err != nil {
				return err
			}
			want := sales.EndingPrice{TaxIncluded: req.GetTaxIncluded()}
			if want.Year, err = units(p.GetYear()); err != nil {
				return err
			}
			if want.Back, err = units(p.GetBack()); err != nil {
				return err
			}
			if want.Year == nil && want.Back != nil {
				return form.Invalid(".%s has a price for getting one back, and none for a year", e.DomainEnding.Name)
			}
			changes, err := sales.PriceEnding(ctx, q, e.Product.ID, req.GetCurrency(), want, now)
			if err != nil {
				return err
			}
			if len(changes) == 0 {
				continue
			}
			if e.Product.Shelf == sales.ShelfOnSale {
				if offered, err := q.ListOfferedPrices(ctx, []uuid.UUID{e.Product.ID}); err != nil {
					return err
				} else if len(offered) == 0 {
					return connect.NewError(connect.CodeFailedPrecondition, "."+e.DomainEnding.Name+" is on sale, and needs a price")
				}
			}
			// If the new one is too low, too, the staff hear of it again.
			if err := q.NoteLowPrice(ctx, db.NoteLowPriceParams{ProductID: e.Product.ID}); err != nil {
				return err
			}
			changes["ending"] = e.DomainEnding.Name
			if err := by.Record(ctx, q, audit.ActionEndingPriced, "product", e.Product.ID, now, changes); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "price endings", err)
	}
	return &domainv1.SetTldPricesResponse{}, nil
}

// SellTlds implements the TldService.
func (s *Service) SellTlds(ctx context.Context, req *domainv1.SellTldsRequest) (*domainv1.SellTldsResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.First(ctx, q)
		if err != nil {
			return err
		}
		var changed []string
		for _, id := range req.GetIds() {
			e, err := lockEnding(ctx, q, id)
			if err != nil {
				return err
			}
			shelf := sales.ShelfPreparing
			if req.GetOnSale() {
				shelf = sales.ShelfOnSale
				if err := sellable(ctx, q, e, seller.Currency); err != nil {
					return err
				}
			}
			if e.Product.Shelf == shelf {
				continue
			}
			if err := q.SetShelf(ctx, db.SetShelfParams{ID: e.Product.ID, Shelf: shelf, Now: now}); err != nil {
				return err
			}
			changed = append(changed, e.DomainEnding.Name)
		}
		if len(changed) == 0 {
			return nil
		}
		action := audit.ActionEndingsOffSale
		if req.GetOnSale() {
			action = audit.ActionEndingsOnSale
		}
		return by.Record(ctx, q, action, "seller", seller.ID, now, map[string]string{"endings": strings.Join(changed, " ")})
	})
	if err != nil {
		return nil, s.fail(ctx, "put endings on sale", err)
	}
	return &domainv1.SellTldsResponse{}, nil
}

// sellable says why an ending cannot be put on sale.
func sellable(ctx context.Context, q *db.Queries, e db.LockDomainEndingRow, currency string) error {
	no := func(why string) error {
		return connect.NewError(connect.CodeFailedPrecondition, "."+e.DomainEnding.Name+" cannot be sold: "+why)
	}
	if e.DomainEnding.Cannot != "" {
		return no(e.DomainEnding.Cannot)
	}
	if _, err := q.GetRegistrar(ctx, e.DomainEnding.RegistrarID); store.IsNotFound(err) {
		return no("the account with its registrar is disconnected")
	} else if err != nil {
		return err
	}
	offered, err := q.ListOfferedPrices(ctx, []uuid.UUID{e.Product.ID})
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(offered, func(p db.ProductPrice) bool { return p.Period == "year" && p.Currency == currency }) {
		return no("it has no price for a year in " + currency)
	}
	return nil
}

// SortTlds implements the TldService.
func (s *Service) SortTlds(ctx context.Context, req *domainv1.SortTldsRequest) (*domainv1.SortTldsResponse, error) {
	if _, err := form.CallerOf(ctx); err != nil {
		return nil, err
	}
	ids := map[uuid.UUID]bool{}
	var order []uuid.UUID
	for _, id := range req.GetIds() {
		parsed, err := uuid.Parse(id)
		if err != nil || ids[parsed] {
			return nil, errNoEnding
		}
		ids[parsed] = true
		order = append(order, parsed)
	}
	err := s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		have, err := q.ListDomainEndings(ctx, uuid.Nil)
		if err != nil {
			return err
		}
		n, err := q.PlaceDomainEndings(ctx, order)
		if err != nil {
			return err
		}
		if int(n) != len(order) || len(have) != len(order) {
			return connect.NewError(connect.CodeAborted, "somebody else changed the list meanwhile: look at it again")
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "sort the endings", err)
	}
	return &domainv1.SortTldsResponse{}, nil
}

// SetTldRegistrar implements the TldService.
func (s *Service) SetTldRegistrar(ctx context.Context, req *domainv1.SetTldRegistrarRequest) (*domainv1.SetTldRegistrarResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	r, err := s.registrarByID(ctx, q, req.GetRegistrarId())
	if err != nil {
		return nil, s.fail(ctx, "read the registrar", err)
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoEnding
	}
	rows, err := q.ListDomainEndings(ctx, id)
	if err != nil {
		return nil, s.fail(ctx, "read an ending", err)
	}
	if len(rows) != 1 {
		return nil, errNoEnding
	}
	name := rows[0].DomainEnding.Name
	said, err := s.ask(ctx, r, []string{name})
	if err != nil {
		return nil, s.fail(ctx, "ask a registrar about an ending", whyNot(r.Kind, err))
	}
	if why := said[name].Cannot; why != "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, why)
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		e, err := lockEnding(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		if err := q.SetDomainEndingRegistrar(ctx, db.SetDomainEndingRegistrarParams{ProductID: id, RegistrarID: r.ID}); err != nil {
			return err
		}
		if err := note(ctx, q, id, r.ID, said[name], now); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionEndingRegistrarSet, "product", id, now, map[string]string{"ending": e.DomainEnding.Name, "registrar": r.Kind})
	})
	if err != nil {
		return nil, s.fail(ctx, "set the registrar of an ending", err)
	}
	return &domainv1.SetTldRegistrarResponse{}, nil
}

// RemoveTld implements the TldService.
func (s *Service) RemoveTld(ctx context.Context, req *domainv1.RemoveTldRequest) (*domainv1.RemoveTldResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		e, err := lockEnding(ctx, q, req.GetId())
		if err != nil {
			return err
		}
		used, err := q.CountSubscriptions(ctx, []uuid.UUID{e.Product.ID})
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition, "somebody has or had a domain that ends in ."+e.DomainEnding.Name+": take it off sale instead")
		}
		if err := q.DeleteProduct(ctx, e.Product.ID); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionEndingRemoved, "product", e.Product.ID, now, map[string]string{"ending": e.DomainEnding.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove an ending", err)
	}
	return &domainv1.RemoveTldResponse{}, nil
}

// LookAtTlds implements the TldService.
func (s *Service) LookAtTlds(ctx context.Context, _ *domainv1.LookAtTldsRequest) (*domainv1.LookAtTldsResponse, error) {
	if err := s.lookAtEndings(ctx, s.now()); err != nil {
		return nil, s.fail(ctx, "ask the registrars what they charge", asPeopleSay(err))
	}
	return &domainv1.LookAtTldsResponse{}, nil
}

// LookAtOldEndings asks the registrars what they charge for endings of which they were not asked
// for a day.
func (s *Service) LookAtOldEndings(ctx context.Context) error {
	return s.lookAtEndings(ctx, s.now().Add(-lookAfter))
}

// registrarError is an error with the registrar that it is about.
type registrarError struct {
	kind string
	err  error
}

func (e *registrarError) Error() string { return names[e.kind] + ": " + e.err.Error() }
func (e *registrarError) Unwrap() error { return e.err }

func asPeopleSay(err error) error {
	if at := new(registrarError); errors.As(err, &at) {
		return whyNot(at.kind, at.err)
	}
	return err
}

// lookAtEndings asks about those that were looked at before a time, or then.
func (s *Service) lookAtEndings(ctx context.Context, before time.Time) error {
	q := s.store.Queries()
	rows, err := q.ListDomainEndings(ctx, uuid.Nil)
	if err != nil {
		return err
	}
	due := map[uuid.UUID][]db.DomainEnding{}
	for _, r := range rows {
		if r.RegistrarThere && !r.DomainEnding.LookedAt.After(before) {
			due[r.DomainEnding.RegistrarID] = append(due[r.DomainEnding.RegistrarID], r.DomainEnding)
		}
	}
	if len(due) == 0 {
		return nil
	}
	for _, id := range slices.SortedFunc(maps.Keys(due), func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) }) {
		r, e := q.GetRegistrar(ctx, id)
		if store.IsNotFound(e) {
			continue
		}
		if e == nil {
			var asks []string
			for _, d := range due[id] {
				asks = append(asks, d.Name)
			}
			var said map[string]registrar.Ending
			if said, e = s.ask(ctx, r, asks); e == nil {
				for _, d := range due[id] {
					if e = note(ctx, q, d.ProductID, id, said[d.Name], s.now()); e != nil {
						break
					}
				}
			}
			if e != nil {
				e = &registrarError{r.Kind, e}
			}
		}
		err = errors.Join(err, e)
	}
	return errors.Join(err, s.tellLowPrices(ctx))
}

// tellLowPrices has the staff hear once of each ending on sale for which the registrar charges
// more than they take.
func (s *Service) tellLowPrices(ctx context.Context) error {
	r, err := s.read(ctx, s.store.Queries(), uuid.Nil)
	if errors.Is(err, errNoSeller) {
		return nil
	}
	if err != nil {
		return err
	}
	var low []db.ListDomainEndingsRow
	var lines []string
	for _, row := range r.rows {
		stays, err := s.leftOf(ctx, r, row)
		if err != nil {
			return err
		}
		if stays == nil || stays.Units() >= 0 || row.Product.Shelf != sales.ShelfOnSale || row.DomainEnding.LowToldAt != nil {
			continue
		}
		low = append(low, row)
		lines = append(lines, "- ."+row.DomainEnding.Name+": the registrar takes "+costsOf(row.DomainEnding).year().String()+" for a year")
	}
	if len(low) == 0 || s.cfg.Tell == nil {
		return nil
	}
	now := s.now()
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		for _, row := range low {
			if err := q.NoteLowPrice(ctx, db.NoteLowPriceParams{ProductID: row.Product.ID, ToldAt: &now}); err != nil {
				return err
			}
		}
		_, err := s.cfg.Tell(ctx, tx, q, "Some domains cost you more than you take for them",
			"Your registrar charges more for these than what stays of your price without the tax:\n\n"+strings.Join(lines, "\n")+"\n\nChange the prices here: "+s.cfg.PublicURL+"/console/sales/domains\n")
		return err
	})
}
