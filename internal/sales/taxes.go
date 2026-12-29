// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

const (
	maxNote     = 300
	maxRegions  = 100
	maxTaxName  = 40
	maxOwnRates = 500
)

var (
	errNoSeller = connect.NewError(connect.CodeFailedPrecondition, "say who sells first: how a sale is taxed depends on where the seller is")
	errNoRate   = connect.NewError(connect.CodeNotFound, "there is no such rate, or it was removed")
	errRateDay  = connect.NewError(connect.CodeAlreadyExists, "this place has a rate from the same day on: remove that one first")

	taxStatuses = map[salesv1.TaxStatus]string{
		salesv1.TaxStatus_TAX_STATUS_REGISTERED: string(tax.Registered),
		salesv1.TaxStatus_TAX_STATUS_SMALL:      string(tax.Small),
		salesv1.TaxStatus_TAX_STATUS_UNTAXED:    string(tax.Untaxed),
	}
	saleKinds = map[salesv1.SaleKind]string{
		salesv1.SaleKind_SALE_KIND_HOME:    string(tax.Home),
		salesv1.SaleKind_SALE_KIND_ABROAD:  string(tax.Abroad),
		salesv1.SaleKind_SALE_KIND_REVERSE: string(tax.Reverse),
		salesv1.SaleKind_SALE_KIND_OUTSIDE: string(tax.Outside),
		salesv1.SaleKind_SALE_KIND_EXEMPT:  string(tax.Exempt),
		salesv1.SaleKind_SALE_KIND_NONE:    string(tax.None),
		salesv1.SaleKind_SALE_KIND_OWN:     string(tax.Own),
		salesv1.SaleKind_SALE_KIND_ASKED:   string(tax.Asked),
	}
	cautions = map[salesv1.TaxCaution]string{
		salesv1.TaxCaution_TAX_CAUTION_NEEDS_ONE_STOP:     string(tax.NeedsOneStop),
		salesv1.TaxCaution_TAX_CAUTION_NEEDS_REGISTRATION: string(tax.NeedsRegistration),
		salesv1.TaxCaution_TAX_CAUTION_NOT_PROVEN:         string(tax.NotProven),
		salesv1.TaxCaution_TAX_CAUTION_UNKNOWN:            string(tax.Unknown),
		salesv1.TaxCaution_TAX_CAUTION_OWN_RULES:          string(tax.OwnRules),
	}
)

// taxes is all that the seller said about taxes.
type taxes struct {
	seller db.Seller
	// saved is nil as long as nobody said how the seller stands with the tax office.
	saved *db.SellerTax
	rates []db.TaxRate
	// usa is who says the taxes for buyers in the USA. Nil for nobody.
	usa *db.UsTaxServiceRow
}

// taxesFor are those of whoever sells to a customer; with uuid.Nil, to whoever is at the address of a brand.
func taxesFor(ctx context.Context, q *db.Queries, customer uuid.UUID) (taxes, error) {
	seller, err := sellers.Of(ctx, q, customer)
	if err != nil {
		return taxes{}, noSeller(err)
	}
	return readTaxes(ctx, q, seller)
}

// taxesAsked are those of the seller whom somebody of the staff looks at.
func taxesAsked(ctx context.Context, q *db.Queries) (taxes, error) {
	seller, err := sellers.Asked(ctx, q)
	if err != nil {
		return taxes{}, noSeller(err)
	}
	return readTaxes(ctx, q, seller)
}

// noSeller has the words for an error of package sellers.
func noSeller(err error) error {
	if store.IsNotFound(err) {
		return errNoSeller
	}
	return err
}

func readTaxes(ctx context.Context, q *db.Queries, seller db.Seller) (taxes, error) {
	out := taxes{seller: seller}
	saved, err := q.GetSellerTaxes(ctx, out.seller.ID)
	if err == nil {
		out.saved = &saved
	} else if !store.IsNotFound(err) {
		return out, err
	}
	if out.rates, err = q.ListTaxRates(ctx, out.seller.ID); err != nil {
		return out, err
	}
	usa, err := q.UsTaxService(ctx, out.seller.ID)
	if err == nil {
		out.usa = &usa
	} else if !store.IsNotFound(err) {
		return out, err
	}
	return out, nil
}

// on is the seller for the tax office on a day, with the rates that hold then, towards a
// customer, or towards nobody in particular.
func (t taxes) on(day time.Time, customer uuid.UUID) tax.Seller {
	out := tax.Seller{
		At:     tax.Place{Country: t.seller.Country, Region: t.seller.Region, Postcode: t.seller.Postcode},
		Status: tax.Registered,
		// An account for trying out says nothing that counts, but for whoever tries it.
		USA: t.usa != nil && (t.usa.Real || t.usa.TrialCustomerID != nil && *t.usa.TrialCustomerID == customer),
	}
	if t.saved != nil {
		out.Status, out.OneStop, out.Elsewhere = tax.Status(t.saved.Status), t.saved.OneStop, t.saved.Elsewhere
	}
	for i, r := range t.rates {
		if r.HoldsFrom.After(day) {
			continue
		}
		// They come the newest first: the first of a place that holds is the one.
		if slices.ContainsFunc(t.rates[:i], func(o db.TaxRate) bool {
			return o.Country == r.Country && strings.EqualFold(o.Region, r.Region) && !o.HoldsFrom.After(day)
		}) {
			continue
		}
		out.Own = append(out.Own, tax.OwnRate{Country: r.Country, Region: r.Region, Name: r.Name, Rate: tax.Rate(r.Rate), Firms: r.Firms})
	}
	return out
}

func (t taxes) message() *salesv1.TaxSettings {
	if t.saved == nil {
		return &salesv1.TaxSettings{}
	}
	return &salesv1.TaxSettings{
		Status: valueOf(taxStatuses, t.saved.Status), OneStop: t.saved.OneStop, Elsewhere: t.saved.Elsewhere, Note: t.saved.Note, UpdatedAt: timestamppb.New(t.saved.UpdatedAt),
	}
}

func rateMessage(r db.TaxRate) *salesv1.TaxRate {
	return &salesv1.TaxRate{
		Id: r.ID.String(), Country: r.Country, Region: r.Region, Name: r.Name, Rate: uint32(r.Rate), Firms: r.Firms, HoldsFrom: timestamppb.New(r.HoldsFrom), //nolint:gosec // 0 to 10,000, says the database
	}
}

func taxMessage(d tax.Decision) *salesv1.Tax {
	return &salesv1.Tax{
		Kind: valueOf(saleKinds, string(d.Kind)), Country: d.Country, Name: d.Name, Rate: uint32(d.Rate), Caution: valueOf(cautions, string(d.Caution)), //nolint:gosec // 0 to 10,000
	}
}

func taxedMessage(t tax.Taxed) *salesv1.TaxedAmount {
	one := func(a money.Amount) *salesv1.Money { return message(a.Units(), a.Currency()) }
	return &salesv1.TaxedAmount{Net: one(t.Net), Tax: one(t.Tax), Gross: one(t.Gross)}
}

// ReadTaxes implements the TaxService.
func (s *Service) ReadTaxes(ctx context.Context, _ *salesv1.ReadTaxesRequest) (*salesv1.ReadTaxesResponse, error) {
	q := s.store.Queries()
	err := open(ctx, q)
	var t taxes
	if err == nil {
		t, err = taxesAsked(ctx, q)
	}
	if err != nil {
		return nil, s.fail(ctx, "read the taxes", err)
	}
	out := &salesv1.ReadTaxesResponse{Settings: t.message(), Country: t.seller.Country, InEu: tax.InEU(t.seller.Country), UsualNote: tax.SmallNote(t.seller.Country)}
	for _, r := range t.rates {
		out.Rates = append(out.Rates, rateMessage(r))
	}
	for _, r := range tax.Known() {
		out.Known = append(out.Known, &salesv1.TaxRate{Country: r.Country, Name: "VAT", Rate: uint32(r.Rate), Firms: true, HoldsFrom: timestamppb.New(r.From)}) //nolint:gosec // 0 to 10,000
	}
	return out, nil
}

// lockSeller finds the seller for whoever changes something about it, and keeps others from
// doing so at the same time.
func lockSeller(ctx context.Context, q *db.Queries) (db.Seller, error) {
	i, err := q.LockInstallationSetup(ctx)
	if err != nil {
		return db.Seller{}, err
	}
	if err := opened(i.Profile); err != nil {
		return db.Seller{}, err
	}
	out, err := sellers.Asked(ctx, q)
	return out, noSeller(err)
}

// SaveTaxes implements the TaxService.
func (s *Service) SaveTaxes(ctx context.Context, req *salesv1.SaveTaxesRequest) (*salesv1.SaveTaxesResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	in := req.GetSettings()
	want := db.SaveSellerTaxesParams{SellerID: uuid.Nil, Status: taxStatuses[in.GetStatus()], OneStop: in.GetOneStop(), Elsewhere: []string{}, Now: s.cfg.Now()}
	if want.Status == "" {
		return nil, invalid("say how you stand with the tax office")
	}
	if want.Note, err = line("the sentence for invoices", in.GetNote(), 0, maxNote); err != nil {
		return nil, err
	}
	for _, c := range in.GetElsewhere() {
		if c = strings.ToUpper(strings.TrimSpace(c)); !countryCode.MatchString(c) {
			return nil, invalid("choose the countries where you are registered from the list")
		}
		if !slices.Contains(want.Elsewhere, c) {
			want.Elsewhere = append(want.Elsewhere, c)
		}
	}
	slices.Sort(want.Elsewhere)
	var out taxes
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		seller, err := lockSeller(ctx, q)
		if err != nil {
			return err
		}
		if slices.Contains(want.Elsewhere, seller.Country) {
			return invalid("%s is where the seller is: that is what the first question is about", seller.Country)
		}
		want.SellerID = seller.ID
		if err := q.SaveSellerTaxes(ctx, want); err != nil {
			return err
		}
		if out, err = readTaxes(ctx, q, seller); err != nil {
			return err
		}
		all := map[string]string{"status": want.Status}
		if want.OneStop {
			all["one_stop"] = "yes"
		}
		if len(want.Elsewhere) > 0 {
			all["elsewhere"] = strings.Join(want.Elsewhere, ", ")
		}
		if want.Note != "" {
			all["note"] = want.Note
		}
		return s.record(ctx, q, by, audit.ActionTaxesSaved, "seller", seller.ID, want.Now, all)
	})
	if err != nil {
		return nil, s.fail(ctx, "save the taxes", err)
	}
	return &salesv1.SaveTaxesResponse{Settings: out.message()}, nil
}

// parseRate checks a rate that somebody enters.
func parseRate(in *salesv1.TaxRate, now time.Time) (db.InsertTaxRateParams, error) {
	c := &checked{}
	out := db.InsertTaxRateParams{
		SellerID: uuid.Nil, // whoever saves it says so
		Country:  c.match(strings.ToUpper(strings.TrimSpace(in.GetCountry())), countryCode, "choose a country"),
		Region:   c.line("the state or province", in.GetRegion(), 0, maxRegions),
		Name:     c.line("the tax's name", in.GetName(), 1, maxTaxName),
		Firms:    in.GetFirms(),
		Now:      now,
	}
	if c.err != nil {
		return out, c.err
	}
	if in.GetRate() > uint32(tax.Most) {
		return out, invalid("a rate is between 0%% and 100%%")
	}
	out.Rate = int32(in.GetRate()) //nolint:gosec // looked at above
	from := now
	if in.GetHoldsFrom() != nil {
		from = in.GetHoldsFrom().AsTime()
	}
	if from.Year() < 2000 || from.Year() > now.Year()+10 {
		return out, invalid("enter the day from which the rate holds")
	}
	out.HoldsFrom = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	return out, nil
}

func rateDetails(r db.TaxRate) map[string]string {
	out := map[string]string{"country": r.Country, "name": r.Name, "rate": tax.Rate(r.Rate).String(), "holds_from": r.HoldsFrom.Format(time.DateOnly)}
	if r.Region != "" {
		out["region"] = r.Region
	}
	return out
}

// AddTaxRate implements the TaxService.
func (s *Service) AddTaxRate(ctx context.Context, req *salesv1.AddTaxRateRequest) (*salesv1.AddTaxRateResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	want, err := parseRate(req.GetRate(), s.cfg.Now())
	if err != nil {
		return nil, err
	}
	var made db.TaxRate
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		seller, err := lockSeller(ctx, q)
		if err != nil {
			return err
		}
		want.SellerID = seller.ID
		there, err := q.ListTaxRates(ctx, seller.ID)
		if err != nil {
			return err
		}
		if len(there) >= maxOwnRates {
			return invalid("there are %d rates already: remove those that no longer hold", len(there))
		}
		made, err = q.InsertTaxRate(ctx, want)
		if store.IsUniqueViolation(err) {
			return errRateDay
		}
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionTaxRateAdded, "tax_rate", made.ID, want.Now, rateDetails(made))
	})
	if err != nil {
		return nil, s.fail(ctx, "add a rate", err)
	}
	return &salesv1.AddTaxRateResponse{Rate: rateMessage(made)}, nil
}

// RemoveTaxRate implements the TaxService.
func (s *Service) RemoveTaxRate(ctx context.Context, req *salesv1.RemoveTaxRateRequest) (*salesv1.RemoveTaxRateResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, errNoRate
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := lockSeller(ctx, q); err != nil {
			return err
		}
		gone, err := q.RemoveTaxRate(ctx, db.RemoveTaxRateParams{ID: id, Now: now})
		if store.IsNotFound(err) {
			return errNoRate
		}
		if err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionTaxRateRemoved, "tax_rate", id, now, rateDetails(gone))
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a rate", err)
	}
	return &salesv1.RemoveTaxRateResponse{}, nil
}

// TryTax implements the TaxService.
func (s *Service) TryTax(ctx context.Context, req *salesv1.TryTaxRequest) (*salesv1.TryTaxResponse, error) {
	c := &checked{}
	buyer := tax.Buyer{
		At: tax.Place{
			Country:  c.match(strings.ToUpper(strings.TrimSpace(req.GetCountry())), countryCode, "choose the buyer's country"),
			Region:   c.line("the state or province", req.GetRegion(), 0, maxRegions),
			Postcode: c.line("the postcode", req.GetPostcode(), 0, 20),
		},
		Firm: req.GetFirm(), Proven: req.GetFirm() && req.GetProven(),
	}
	if c.err != nil {
		return nil, c.err
	}
	price, err := amountOf(req.GetAmount())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	var t taxes
	if err = open(ctx, q); err == nil {
		t, err = taxesAsked(ctx, q)
	}
	if err != nil {
		return nil, s.fail(ctx, "try a tax", err)
	}
	now := s.cfg.Now()
	d := tax.Decide(t.on(now, uuid.Nil), buyer, req.GetByHand(), now)
	got, err := d.Price(price, req.GetTaxIncluded())
	if err != nil {
		return nil, invalid("the amount is too large")
	}
	return &salesv1.TryTaxResponse{Tax: taxMessage(d), Amount: taxedMessage(got)}, nil
}
