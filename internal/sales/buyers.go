// SPDX-License-Identifier: AGPL-3.0-only

package sales

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
	"github.com/yacineoualid/innkeeper/internal/tax/vies"
)

// What is known of a tax number (migration 00073).
const (
	numberNone     = "none"
	numberUnasked  = "unasked"
	numberAsking   = "asking"
	numberGood     = "good"
	numberBad      = "bad"
	numberAccepted = "accepted"
)

const (
	// eventNumber has a tax number asked about. Its subject is the customer.
	eventNumber = "sales.tax_number_entered"
	// askAgainAfter is the least time between two questions about a number: VIES shuts out
	// whoever asks too often.
	askAgainAfter = time.Minute
	maxWhy        = 300
	mostCopies    = 5
)

var (
	numberStates = map[salesv1.NumberState]string{
		salesv1.NumberState_NUMBER_STATE_UNSPECIFIED: numberNone,
		salesv1.NumberState_NUMBER_STATE_UNASKED:     numberUnasked,
		salesv1.NumberState_NUMBER_STATE_ASKING:      numberAsking,
		salesv1.NumberState_NUMBER_STATE_GOOD:        numberGood,
		salesv1.NumberState_NUMBER_STATE_BAD:         numberBad,
		salesv1.NumberState_NUMBER_STATE_ACCEPTED:    numberAccepted,
	}

	errNoNumber  = connect.NewError(connect.CodeFailedPrecondition, "there is no tax number: enter it first")
	errNobodyAsk = connect.NewError(connect.CodeFailedPrecondition, "nobody can be asked about this number: VIES knows those of the EU only")
	errJustAsked = connect.NewError(connect.CodeFailedPrecondition, "the tax office was asked a moment ago: try again in a minute")
)

// postal is an address in parts, checked.
type postal struct {
	lines                           []string
	postcode, city, region, country string
}

// postal reads the address of whoever sells or buys.
func (c *checked) postal(a *salesv1.PostalAddress) postal {
	out := postal{
		postcode: c.line("the postcode", a.GetPostcode(), 0, 20),
		city:     c.line("the city", a.GetCity(), 1, maxAddress),
		region:   c.line("the state or province", a.GetRegion(), 0, maxAddress),
		country:  c.match(strings.ToUpper(strings.TrimSpace(a.GetCountry())), countryCode, "choose a country"),
	}
	for _, l := range a.GetLines() {
		if l = c.line("a line of the address", l, 0, maxAddress); l != "" {
			out.lines = append(out.lines, l)
		}
	}
	switch {
	case c.err != nil:
	case len(out.lines) == 0:
		c.err = invalid("enter the street with its number")
	case len(out.lines) > maxLines:
		c.err = invalid("the address has more than %d lines before the city: postcode, city and country have fields of their own", maxLines)
	}
	return out
}

// parseBuyer checks a customer's billing details.
func parseBuyer(in *salesv1.Buyer) (db.SaveBuyerParams, error) {
	c := &checked{}
	what := "your name"
	if in.GetFirm() {
		what = "the firm's legal name"
	}
	name, at := c.line(what, in.GetName(), 1, maxName), c.postal(in.GetAddress())
	out := db.SaveBuyerParams{
		Firm: in.GetFirm(), Name: name, AddressLines: at.lines, Postcode: at.postcode, City: at.city, Region: at.region, Country: at.country, NumberState: numberNone,
	}
	if c.err != nil {
		return out, c.err
	}
	if in.GetEmail() != "" {
		var err error
		if out.Email, err = identity.CheckEmail(in.GetEmail()); err != nil {
			return out, err
		}
	}
	out.Copies = []string{}
	for _, c := range in.GetCopies() {
		c, err := identity.CheckEmail(c)
		if err != nil {
			return out, err
		}
		if same := func(o string) bool { return strings.EqualFold(o, c) }; !same(out.Email) && !slices.ContainsFunc(out.Copies, same) {
			out.Copies = append(out.Copies, c)
		}
	}
	if len(out.Copies) > mostCopies {
		return out, invalid("bills go to %d more addresses at most", mostCopies)
	}
	if out.Language = in.GetLanguage(); out.Language != "" && !paper.Known(out.Language) {
		return out, invalid("bills come in these languages: %s", strings.Join(paper.Languages(), ", "))
	}
	number := strings.ToUpper(strings.TrimSpace(in.GetTaxNumber()))
	switch {
	case number == "":
		return out, nil
	case !out.Firm:
		return out, invalid("only a firm has a tax number here: say that you buy as one, or leave it empty")
	case !taxNumber.MatchString(number):
		return out, invalid("enter the tax number with letters, digits, spaces, dots, slashes and hyphens only")
	}
	if n, err := tax.ParseNumber(out.Country, number); err == nil {
		out.TaxNumber, out.NumberState = n.String(), numberAsking
		return out, nil
	} else if tax.InEU(out.Country) {
		return out, invalid("this is no VAT number of the country in the address. Compare it with the firm's papers, or leave it empty")
	}
	out.TaxNumber, out.NumberState = number, numberUnasked
	return out, nil
}

func buyerMessage(b db.Buyer, acceptedBy *string) *salesv1.Buyer {
	out := &salesv1.Buyer{
		Firm: b.Firm, Name: b.Name, Email: b.Email, TaxNumber: b.TaxNumber,
		Address:     &salesv1.PostalAddress{Lines: b.AddressLines, Postcode: b.Postcode, City: b.City, Region: b.Region, Country: b.Country},
		NumberState: valueOf(numberStates, b.NumberState), NumberName: b.NumberName, NumberAddress: b.NumberAddress, NumberProof: b.NumberProof,
		AcceptedWhy: b.AcceptedWhy, Language: b.Language, Copies: b.Copies, UpdatedAt: timestamppb.New(b.UpdatedAt),
	}
	if b.NumberAt != nil {
		out.NumberAt = timestamppb.New(*b.NumberAt)
	}
	if acceptedBy != nil {
		out.AcceptedBy = *acceptedBy
	}
	return out
}

// buyerOf is a customer for the tax office. Of one who entered nothing, nobody knows where
// they are.
func buyerOf(b *db.Buyer) tax.Buyer {
	if b == nil {
		return tax.Buyer{}
	}
	return tax.Buyer{
		At:   tax.Place{Country: b.Country, Region: b.Region, Postcode: b.Postcode},
		Firm: b.Firm, Proven: Proven(*b),
	}
}

// Proven says that a firm's tax number was found good, or that the staff took it as good.
func Proven(b db.Buyer) bool {
	return slices.Contains([]string{numberGood, numberAccepted}, b.NumberState)
}

// buyer returns a customer's billing details, or nil if nobody entered them.
func buyer(ctx context.Context, q *db.Queries, customer uuid.UUID) (*db.GetBuyerRow, error) {
	row, err := q.GetBuyer(ctx, customer)
	if store.IsNotFound(err) {
		return nil, nil //nolint:nilnil // nobody entered them, which is no error
	}
	return &row, err
}

// ReadBuyer implements the BuyerService.
func (s *Service) ReadBuyer(ctx context.Context, req *salesv1.ReadBuyerRequest) (*salesv1.ReadBuyerResponse, error) {
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q := s.store.Queries()
	if err := open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read who buys", err)
	}
	if _, err := q.GetCustomer(ctx, id); store.IsNotFound(err) {
		return nil, errNoCustomer
	} else if err != nil {
		return nil, s.fail(ctx, "read a customer", err)
	}
	out := &salesv1.ReadBuyerResponse{}
	row, err := buyer(ctx, q, id)
	if err != nil {
		return nil, s.fail(ctx, "read who buys", err)
	}
	var known *db.Buyer
	if row != nil {
		known, out.Buyer = &row.Buyer, buyerMessage(row.Buyer, row.AcceptedByName)
	}
	t, err := taxesFor(ctx, q, id)
	switch {
	case errors.Is(err, errNoSeller):
	case err != nil:
		return nil, s.fail(ctx, "read the taxes", err)
	default:
		now := s.cfg.Now()
		out.Tax = taxMessage(tax.Decide(t.on(now, id), buyerOf(known), false, now))
	}
	return out, nil
}

// SaveBuyer implements the BuyerService.
func (s *Service) SaveBuyer(ctx context.Context, req *salesv1.SaveBuyerRequest) (*salesv1.SaveBuyerResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	want, err := parseBuyer(req.GetBuyer())
	if err != nil {
		return nil, err
	}
	if want.CustomerID, err = uuid.Parse(req.GetCustomerId()); err != nil {
		return nil, errNoCustomer
	}
	want.Now = s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := keepOpen(ctx, q); err != nil {
			return err
		}
		org, err := q.LockCustomer(ctx, want.CustomerID)
		if store.IsNotFound(err) {
			return errNoCustomer
		}
		if err != nil {
			return err
		}
		was, err := q.LockBuyer(ctx, want.CustomerID)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		// What is known of a number stays, as long as it is the same firm's.
		if err == nil && was.TaxNumber == want.TaxNumber && was.Country == want.Country && was.Name == want.Name {
			want.SameNumber, want.NumberState = true, was.NumberState
		}
		saved, err := q.SaveBuyer(ctx, want)
		if err != nil {
			return err
		}
		if saved.NumberState == numberAsking && !want.SameNumber {
			if err := s.cfg.Publish(ctx, tx, jobs.Event{Type: eventNumber, Subject: want.CustomerID.String()}); err != nil {
				return err
			}
		}
		return s.record(ctx, q, by, audit.ActionBuyerSaved, "customer", want.CustomerID, want.Now, buyerDetails(org.Name, was, saved))
	})
	if err != nil {
		return nil, s.fail(ctx, "save who buys", err)
	}
	row, err := s.store.Queries().GetBuyer(ctx, want.CustomerID)
	if err != nil {
		return nil, s.fail(ctx, "read who buys", err)
	}
	return &salesv1.SaveBuyerResponse{Buyer: buyerMessage(row.Buyer, row.AcceptedByName)}, nil
}

// buyerDetails says for the audit log what changed.
func buyerDetails(customer string, was, is db.Buyer) map[string]string {
	out := map[string]string{"customer": customer}
	add := func(name, old, now string) {
		if old != now {
			out[name] = now
			if old != "" {
				out["old_"+name] = old
			}
		}
	}
	kind := func(b db.Buyer) string {
		switch {
		case b.Country == "":
			return "" // there was nothing
		case b.Firm:
			return "firm"
		}
		return "person"
	}
	address := func(b db.Buyer) string {
		return strings.Join(slices.DeleteFunc(append(slices.Clone(b.AddressLines), b.Postcode, b.City, b.Region, b.Country), func(l string) bool { return l == "" }), ", ")
	}
	add("kind", kind(was), kind(is))
	add("name", was.Name, is.Name)
	add("address", address(was), address(is))
	add("email", was.Email, is.Email)
	add("copies", strings.Join(was.Copies, ", "), strings.Join(is.Copies, ", "))
	add("tax_number", was.TaxNumber, is.TaxNumber)
	return out
}

// CheckTaxNumber implements the BuyerService.
func (s *Service) CheckTaxNumber(ctx context.Context, req *salesv1.CheckTaxNumberRequest) (*salesv1.CheckTaxNumberResponse, error) {
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		b, err := s.lockNumber(ctx, q, id)
		if err != nil {
			return err
		}
		if _, err := tax.ParseNumber(b.Country, b.TaxNumber); err != nil {
			return errNobodyAsk
		}
		if last := b.NumberAt; last != nil && now.Sub(*last) < askAgainAfter || now.Sub(b.UpdatedAt) < askAgainAfter {
			return errJustAsked
		}
		if err := q.AskNumberAgain(ctx, db.AskNumberAgainParams{CustomerID: id, Now: now}); err != nil {
			return err
		}
		return s.cfg.Publish(ctx, tx, jobs.Event{Type: eventNumber, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "ask about a tax number", err)
	}
	return &salesv1.CheckTaxNumberResponse{}, nil
}

// lockNumber finds a customer's tax number for whoever changes what is known of it.
func (s *Service) lockNumber(ctx context.Context, q *db.Queries, customer uuid.UUID) (db.Buyer, error) {
	if err := keepOpen(ctx, q); err != nil {
		return db.Buyer{}, err
	}
	b, err := q.LockBuyer(ctx, customer)
	if store.IsNotFound(err) || err == nil && b.TaxNumber == "" {
		return b, errNoNumber
	}
	return b, err
}

// AcceptTaxNumber implements the BuyerService.
func (s *Service) AcceptTaxNumber(ctx context.Context, req *salesv1.AcceptTaxNumberRequest) (*salesv1.AcceptTaxNumberResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	why, err := line("why the number is good", req.GetWhy(), 1, maxWhy)
	if err != nil {
		return nil, err
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		b, err := s.lockNumber(ctx, q, id)
		if err != nil {
			return err
		}
		if err := q.AcceptNumber(ctx, db.AcceptNumberParams{CustomerID: id, By: &by.User, Why: why, Now: now}); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionTaxNumberAccepted, "customer", id, now, map[string]string{"name": b.Name, "tax_number": b.TaxNumber, "why": why, "was": b.NumberState})
	})
	if err != nil {
		return nil, s.fail(ctx, "accept a tax number", err)
	}
	return &salesv1.AcceptTaxNumberResponse{}, nil
}

// Subscribers returns the job that asks about tax numbers.
func (s *Service) Subscribers() []jobs.Subscriber {
	return []jobs.Subscriber{{Name: "tax-numbers", Types: []string{eventNumber}, Handle: s.askNumber}}
}

// askNumber asks VIES about a customer's number. If nobody can say now, the job tries again
// later, and more and more seldom.
func (s *Service) askNumber(ctx context.Context, e jobs.Event) error {
	id, err := uuid.Parse(e.Subject)
	if err != nil {
		return jobs.GiveUp(err)
	}
	q := s.store.Queries()
	row, err := buyer(ctx, q, id)
	if err != nil {
		return err
	}
	if row == nil || row.Buyer.NumberState != numberAsking {
		return nil // somebody changed or accepted it
	}
	b := row.Buyer
	n, err := tax.ParseNumber(b.Country, b.TaxNumber)
	if err != nil {
		return jobs.GiveUp(err)
	}
	var own *tax.Number
	if seller, err := sellers.Of(ctx, q, id); err == nil {
		if n, err := tax.ParseNumber(seller.Country, seller.TaxNumber); err == nil {
			own = &n
		}
	} else if !store.IsNotFound(err) {
		return err
	}
	got, err := s.cfg.VIES.Check(ctx, n, own)
	if err != nil {
		return err
	}
	return s.keepAnswer(ctx, b, got)
}

// keepAnswer writes down what the tax office said, and tells a firm whose number is bad.
func (s *Service) keepAnswer(ctx context.Context, b db.Buyer, got vies.Answer) error {
	state := numberBad
	if got.Valid {
		state = numberGood
	}
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.SetNumberAnswer(ctx, db.SetNumberAnswerParams{
			CustomerID: b.CustomerID, TaxNumber: b.TaxNumber, Country: b.Country, NumberState: state, NumberName: got.Name, NumberAddress: got.Address, NumberProof: got.Proof, Now: now,
		})
		if err != nil || n == 0 {
			return err // n is 0 if it is another number by now
		}
		all := map[string]string{"tax_number": b.TaxNumber, "result": state}
		if got.Name != "" {
			all["name"] = got.Name
		}
		if got.Proof != "" {
			all["proof"] = got.Proof
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionTaxNumberChecked, TargetType: "customer", TargetID: b.CustomerID.String(), Details: all}); err != nil {
			return err
		}
		if got.Valid || s.cfg.Tell == nil {
			return nil
		}
		_, err = s.cfg.Tell(ctx, tx, q, b.CustomerID, "Your VAT number could not be confirmed",
			"The tax office says that the VAT number "+b.TaxNumber+" of "+b.Name+" is not valid. As long as it is so, your bills have tax on them, as those of consumers do.\n\n"+
				"Please look whether it is right, and whether it is registered for business in other countries. You can correct it here:\n"+s.cfg.PublicURL+"/panel/products\n")
		return err
	})
}
