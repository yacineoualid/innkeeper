// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

const (
	maxInvoiceLines = 100
	maxDescription  = 500
	maxQuantity     = 100_000
	maxInvoiceNote  = 1000
	pageOfInvoices  = 100
)

var (
	errIssued       = connect.NewError(connect.CodeFailedPrecondition, "this bill was issued: it does not change any more. A credit note takes it back")
	errNoBuyer      = connect.NewError(connect.CodeFailedPrecondition, "enter the customer's billing details first: a bill needs their name and address")
	errTooMuch      = connect.NewError(connect.CodeInvalidArgument, "the amount is too large")
	errNoSuchWhat   = connect.NewError(connect.CodeNotFound, "the customer has no such product")
	errDraftHasNone = connect.NewError(connect.CodeFailedPrecondition, "this is a draft: throw it away instead")

	saleKinds = map[string]salesv1.SaleKind{
		string(tax.Home): salesv1.SaleKind_SALE_KIND_HOME, string(tax.Abroad): salesv1.SaleKind_SALE_KIND_ABROAD, string(tax.Reverse): salesv1.SaleKind_SALE_KIND_REVERSE,
		string(tax.Outside): salesv1.SaleKind_SALE_KIND_OUTSIDE, string(tax.Exempt): salesv1.SaleKind_SALE_KIND_EXEMPT, string(tax.None): salesv1.SaleKind_SALE_KIND_NONE,
		string(tax.Own): salesv1.SaleKind_SALE_KIND_OWN, string(tax.Asked): salesv1.SaleKind_SALE_KIND_ASKED,
	}
	states = map[billingv1.InvoiceState]string{
		billingv1.InvoiceState_INVOICE_STATE_UNSPECIFIED: "", billingv1.InvoiceState_INVOICE_STATE_DRAFT: "draft", billingv1.InvoiceState_INVOICE_STATE_OPEN: "open",
		billingv1.InvoiceState_INVOICE_STATE_OVERDUE: "overdue", billingv1.InvoiceState_INVOICE_STATE_SETTLED: "settled",
	}
)

// parseLines checks what is to be billed. All of it is in one currency.
func parseLines(in []*billingv1.InvoiceLine) ([]Line, string, error) {
	if len(in) == 0 || len(in) > maxInvoiceLines {
		return nil, "", form.Invalid("a bill has 1 to %d lines", maxInvoiceLines)
	}
	out, currency := make([]Line, len(in)), ""
	for i, l := range in {
		text, err := form.Line("what line "+strconv.Itoa(i+1)+" is about", l.GetDescription(), 1, maxDescription)
		if err != nil {
			return nil, "", err
		}
		if l.GetQuantity() < 1 || l.GetQuantity() > maxQuantity {
			return nil, "", form.Invalid("line %d: enter how many, from 1 to %d", i+1, maxQuantity)
		}
		price, err := form.Amount(l.GetPrice())
		if err != nil {
			return nil, "", err
		}
		if price.Units() < 0 {
			return nil, "", form.Invalid("line %d: a price is not below zero. To give money back, use a credit note", i+1)
		}
		if currency == "" {
			currency = price.Currency()
		}
		if price.Currency() != currency {
			return nil, "", form.Invalid("a bill is in one currency: %s and %s do not go together", currency, price.Currency())
		}
		out[i] = Line{Description: text, Quantity: int(l.GetQuantity()), Price: price, TaxIncluded: l.GetTaxIncluded(), ByHand: l.GetByHand()}
		if (l.GetFrom() == nil) != (l.GetTo() == nil) {
			return nil, "", form.Invalid("line %d: enter the first and the last day, or neither", i+1)
		}
		if l.GetFrom() != nil {
			from, to := day(l.GetFrom().AsTime()), day(l.GetTo().AsTime())
			if to.Before(from) || from.Year() < 2000 || to.Year() > 2200 {
				return nil, "", form.Invalid("line %d: the last day comes before the first", i+1)
			}
			out[i].From, out[i].To = &from, &to
		}
		if id := l.GetSubscriptionId(); id != "" {
			sub, err := uuid.Parse(id)
			if err != nil {
				return nil, "", errNoSuchWhat
			}
			out[i].Subscription = &sub
		}
	}
	return out, currency, nil
}

// checkSubscriptions looks whether what the lines are about is the customer's.
func checkSubscriptions(ctx context.Context, q *db.Queries, customer uuid.UUID, lines []Line) error {
	for _, l := range lines {
		if l.Subscription == nil {
			continue
		}
		s, err := q.GetSubscription(ctx, *l.Subscription)
		if store.IsNotFound(err) || err == nil && s.CustomerID != customer {
			return errNoSuchWhat
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// put writes the lines and taxes of a draft, or of a credit note before it has its number.
func put(ctx context.Context, q *db.Queries, invoice uuid.UUID, t Total, credits []int) error {
	if err := q.DeleteInvoiceLines(ctx, invoice); err != nil {
		return err
	}
	if err := q.DeleteInvoiceTaxes(ctx, invoice); err != nil {
		return err
	}
	for i, x := range t.Taxes {
		parts, err := partsOf(x.Places)
		if err != nil {
			return err
		}
		if err := q.InsertInvoiceTax(ctx, db.InsertInvoiceTaxParams{
			InvoiceID: invoice, Position: int32(i + 1), Kind: string(x.Kind), Country: x.Country, Name: x.Name, Rate: int32(x.Rate), Net: x.Net.Units(), Tax: x.Tax.Units(), Parts: parts, //nolint:gosec // few
		}); err != nil {
			return err
		}
	}
	for i, l := range t.Lines {
		p := db.InsertInvoiceLineParams{
			InvoiceID: invoice, Position: int32(i + 1), Description: l.Description, Quantity: int32(l.Quantity), Price: l.Price.Units(), TaxIncluded: l.TaxIncluded, //nolint:gosec // up to 100,000
			ByHand: l.ByHand, Net: l.Net.Units(), TaxPosition: int32(l.Tax), PeriodFrom: l.From, PeriodTo: l.To, SubscriptionID: l.Subscription, //nolint:gosec // few
		}
		if credits != nil {
			p.CreditsLine = pgtype.Int4{Int32: int32(credits[i]), Valid: true} //nolint:gosec // few
		}
		if err := q.InsertInvoiceLine(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// SaveDraft implements the InvoiceService.
func (s *Service) SaveDraft(ctx context.Context, req *billingv1.SaveDraftRequest) (*billingv1.SaveDraftResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	lines, currency, err := parseLines(req.GetLines())
	if err != nil {
		return nil, err
	}
	note, err := form.Paragraphs("the note", req.GetNote(), maxInvoiceNote)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	now := s.now()
	err = s.asking(ctx, func(ctx context.Context, _ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		if _, err := sales.SellsTo(ctx, q, org); err != nil {
			return err
		}
		if err := checkSubscriptions(ctx, q, customer, lines); err != nil {
			return err
		}
		deal, set, _, err := readDeal(ctx, q, customer, now)
		if err != nil {
			return err
		}
		language := languageOf(deal, set)
		t, err := Sum(currency, lines, taxesOf(ctx, deal))
		var ask *unknownTaxError
		if errors.As(err, &ask) {
			return err
		}
		if err != nil {
			return errTooMuch
		}
		if req.GetInvoiceId() == "" {
			made, err := q.InsertInvoice(ctx, db.InsertInvoiceParams{
				SellerID: deal.Seller.ID, CustomerID: &customer, Kind: kindInvoice, Currency: currency, Net: t.Net.Units(), Tax: t.Tax.Units(), Gross: t.Gross.Units(),
				Language: language, Note: note, Now: now, By: &by.User,
			})
			if err != nil {
				return err
			}
			id = made.ID
			return put(ctx, q, id, t, nil)
		}
		if id, err = uuid.Parse(req.GetInvoiceId()); err != nil {
			return errNoInvoice
		}
		if err := draft(ctx, q, customer, id); err != nil {
			return err
		}
		if _, err := q.UpdateDraftInvoice(ctx, db.UpdateDraftInvoiceParams{ID: id, Currency: currency, Net: t.Net.Units(), Tax: t.Tax.Units(), Gross: t.Gross.Units(), Language: language, Note: note, Now: now}); err != nil {
			return err
		}
		return put(ctx, q, id, t, nil)
	})
	if err != nil {
		return nil, s.fail(ctx, "save a draft", err)
	}
	d, err := s.details(ctx, customer, id, true)
	return &billingv1.SaveDraftResponse{Details: d}, err
}

// draft looks whether something is a draft of a customer's, and holds it.
func draft(ctx context.Context, q *db.Queries, customer, id uuid.UUID) error {
	i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
	if store.IsNotFound(err) {
		return errNoInvoice
	}
	if err == nil && i.Number != nil {
		return errIssued
	}
	return err
}

// RemoveDraft implements the InvoiceService.
func (s *Service) RemoveDraft(ctx context.Context, req *billingv1.RemoveDraftRequest) (*billingv1.RemoveDraftResponse, error) {
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := lock(ctx, q, customer); err != nil {
			return err
		}
		if err := draft(ctx, q, customer, id); err != nil {
			return err
		}
		_, err := q.DeleteDraftInvoice(ctx, db.DeleteDraftInvoiceParams{ID: id, CustomerID: customer})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "throw a draft away", err)
	}
	return &billingv1.RemoveDraftResponse{}, nil
}

// linesOf reads the lines of an invoice as they were entered.
func linesOf(rows []db.InvoiceLine, currency string) []Line {
	out := make([]Line, len(rows))
	for i, r := range rows {
		out[i] = Line{
			Description: r.Description, Quantity: int(r.Quantity), Price: amount(r.Price, currency), TaxIncluded: r.TaxIncluded, ByHand: r.ByHand,
			From: r.PeriodFrom, To: r.PeriodTo, Subscription: r.SubscriptionID, Net: amount(r.Net, currency), Tax: int(r.TaxPosition),
		}
	}
	return out
}

// partiesOf is both sides of a deal, as a bill has them.
func partiesOf(d sales.Deal) *billingv1.Parties {
	s := d.Seller
	out := &billingv1.Parties{Seller: &billingv1.Party{
		Name: s.LegalName, TradeName: s.TradeName, TaxNumber: s.TaxNumber, Registration: s.Registration, Email: s.Email, Phone: s.Phone, Firm: true,
		Address: &salesv1.PostalAddress{Lines: s.AddressLines, Postcode: s.Postcode, City: s.City, Region: s.Region, Country: s.Country},
	}}
	if s.BankNumber != "" {
		out.Seller.Bank = &salesv1.BankAccount{Holder: s.BankHolder, Number: s.BankNumber, BankCode: s.BankCode, BankName: s.BankName}
	}
	if d.Tax(false).Kind == tax.Exempt || d.Tax(true).Kind == tax.Exempt {
		out.ExemptNote = d.ExemptNote
	}
	if b := d.Buyer; b != nil {
		out.Buyer = &billingv1.Party{
			Name: b.Name, TaxNumber: b.TaxNumber, Email: b.Email, Firm: b.Firm,
			Address: &salesv1.PostalAddress{Lines: b.AddressLines, Postcode: b.Postcode, City: b.City, Region: b.Region, Country: b.Country},
		}
	}
	return out
}

// paidBy says when a bill is to be paid, if not just in the days that the host gives: not before a
// day, or by one, as then a registrar has to know whether a domain goes on. The second counts.
type paidBy struct{ notBefore, by *time.Time }

// due is the last day on which a bill of today is to be paid.
func (p paidBy) due(today time.Time, days int) time.Time {
	due := today.AddDate(0, 0, days)
	switch {
	case p.by != nil:
		if soonest := today.AddDate(0, 0, min(days, leastDue)); p.by.Before(soonest) {
			return soonest
		}
		return *p.by
	case p.notBefore != nil && p.notBefore.After(due):
		return *p.notBefore
	}
	return due
}

// issue gives a paper its number, its day, and all that it says of both sides.
func issue(ctx context.Context, q *db.Queries, id uuid.UUID, kind string, deal sales.Deal, parties *billingv1.Parties, home homeTax, when paidBy, now time.Time) (db.Invoice, error) {
	set, err := readSettings(ctx, q, deal.Seller, now)
	if err != nil {
		return db.Invoice{}, err
	}
	if set.restored != nil && !auth.Sells(ctx) {
		return db.Invoice{}, errHeld
	}
	zone := period.Zone(set.zone, deal.Seller.Country)
	today := period.DayIn(zone, now)
	number, err := takeNumber(ctx, q, deal.Seller, kind, today, now)
	if err != nil {
		return db.Invoice{}, err
	}
	both, err := protojson.Marshal(parties)
	if err != nil {
		return db.Invoice{}, err
	}
	p := db.IssueInvoiceParams{
		ID: id, Number: number, Now: now, IssuedOn: today, Parties: both, BuyerCountry: parties.GetBuyer().GetAddress().GetCountry(), BuyerFirm: parties.GetBuyer().GetFirm(),
		HomeCurrency: home.currency, HomeTax: home.tax, HomeRate: home.rate, HomeRateOn: home.on,
	}
	if kind == kindInvoice {
		// The whole of the last day is theirs.
		due := when.due(today, int(set.dueDays))
		until := time.Date(due.Year(), due.Month(), due.Day()+1, 0, 0, 0, 0, zone).Add(-time.Second)
		p.DueOn, p.DueAt, p.Reference = &due, &until, reference(number)
	}
	return q.IssueInvoice(ctx, p)
}

// reference makes a number the reference of a transfer (ISO 11649): "RF", two check digits,
// and up to 21 letters and digits. Banks find a digit that was mistyped.
func reference(number string) string {
	rest := strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9' || r >= 'A' && r <= 'Z':
			return r
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return -1
	}, number)
	if len(rest) > 21 {
		rest = rest[len(rest)-21:]
	}
	mod := 0
	for _, r := range rest + "RF00" {
		if r >= 'A' {
			mod = (mod*100 + int(r-'A') + 10) % 97
		} else {
			mod = (mod*10 + int(r-'0')) % 97
		}
	}
	return fmt.Sprintf("RF%02d%s", 98-mod, rest)
}

// IssueInvoice implements the InvoiceService.
func (s *Service) IssueInvoice(ctx context.Context, req *billingv1.IssueInvoiceRequest) (*billingv1.IssueInvoiceResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	if was, err := s.store.Queries().GetInvoice(ctx, id); err == nil {
		// Whoever waits for the bank holds nobody's row.
		if err := s.freshRates(ctx, customer, was.Currency); err != nil {
			return nil, s.fail(ctx, "read the rates of exchange", err)
		}
	}
	err = s.asking(ctx, func(ctx context.Context, tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		if err := draft(ctx, q, customer, id); err != nil {
			return err
		}
		i, hash, err := s.issueDraft(ctx, tx, q, customer, id, paidBy{}, &by.User)
		if err != nil {
			return err
		}
		if err := billedByHand(ctx, q, id); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionInvoiceIssued, "invoice", id, *i.IssuedAt, map[string]string{
			"customer": org.Name, "number": *i.Number, "gross": amount(i.Gross, i.Currency).String(), "sha256": hash,
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "issue a bill", err)
	}
	d, err := s.details(ctx, customer, id, true)
	return &billingv1.IssueInvoiceResponse{Details: d}, err
}

// issueDraft issues a draft of a customer who is held, and returns the hash of its paper.
// The tax is worked out anew, for the day on which it is issued.
func (s *Service) issueDraft(ctx context.Context, tx pgx.Tx, q *db.Queries, customer, id uuid.UUID, when paidBy, by *uuid.UUID) (db.Invoice, string, error) {
	now := s.now()
	deal, set, today, err := readDeal(ctx, q, customer, now)
	if err != nil {
		return db.Invoice{}, "", err
	}
	if deal.Buyer == nil {
		return db.Invoice{}, "", errNoBuyer
	}
	was, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
	if err != nil {
		return db.Invoice{}, "", err
	}
	rows, err := q.ListInvoiceLines(ctx, id)
	if err != nil {
		return db.Invoice{}, "", err
	}
	t, err := Sum(was.Currency, linesOf(rows, was.Currency), taxesOf(ctx, deal))
	if err != nil {
		return db.Invoice{}, "", err
	}
	if t, err = s.passLimit(ctx, tx, q, &deal, was.Currency, linesOf(rows, was.Currency), t, by, today, now); err != nil {
		return db.Invoice{}, "", err
	}
	home, err := atHome(ctx, q, deal.Seller.Country, t.ours(), today)
	if err != nil {
		return db.Invoice{}, "", err
	}
	if _, err := q.UpdateDraftInvoice(ctx, db.UpdateDraftInvoiceParams{
		ID: id, Currency: was.Currency, Net: t.Net.Units(), Tax: t.Tax.Units(), Gross: t.Gross.Units(), Language: languageOf(deal, set), Note: was.Note, Now: now,
	}); err != nil {
		return db.Invoice{}, "", err
	}
	if err := put(ctx, q, id, t, nil); err != nil {
		return db.Invoice{}, "", err
	}
	i, err := issue(ctx, q, id, kindInvoice, deal, partiesOf(deal), home, when, now)
	if err != nil {
		return db.Invoice{}, "", err
	}
	if t.Calculation != "" {
		if err := q.ReportTax(ctx, db.ReportTaxParams{InvoiceID: id, ServiceID: *deal.USA, CalculationID: t.Calculation, Now: now}); err != nil {
			return db.Invoice{}, "", err
		}
	}
	if !t.Gross.IsZero() {
		m := ledger.Movement{Key: "issue:" + id.String(), Kind: ledger.Issued, Seller: deal.Seller.ID, Customer: customer, At: now, By: by, Entries: []ledger.Entry{{Account: ledger.Receivable, Invoice: &id, Amount: t.Gross}}}
		m.Entries = append(m.Entries, nonzero(ledger.Income, neg(t.Net))...)
		m.Entries = append(m.Entries, nonzero(ledger.Tax, neg(t.Tax))...)
		if err := ledger.Post(ctx, q, m, now); err != nil {
			return db.Invoice{}, "", err
		}
		if err := s.useCredit(ctx, q, deal.Seller.ID, customer, was.Currency, nil, "issue:"+id.String(), by, now, now); err != nil {
			return db.Invoice{}, "", err
		}
	}
	hash, err := s.makePaper(ctx, tx, q, id, now)
	return i, hash, err
}

// readDeal is the deal with a customer today, which is a day where the seller is.
func readDeal(ctx context.Context, q *db.Queries, customer uuid.UUID, now time.Time) (sales.Deal, settings, time.Time, error) {
	seller, err := sellers.Of(ctx, q, customer)
	if store.IsNotFound(err) {
		return sales.Deal{}, settings{}, now, errNoSeller
	}
	if err != nil {
		return sales.Deal{}, settings{}, now, err
	}
	set, err := readSettings(ctx, q, seller, now)
	if err != nil {
		return sales.Deal{}, settings{}, now, err
	}
	today := dayOf(set, seller, now)
	deal, err := sales.ReadDeal(ctx, q, customer, today)
	return deal, set, today, err
}

// languageOf is the language that a customer reads.
func languageOf(deal sales.Deal, set settings) string {
	if deal.Buyer != nil && paper.Known(deal.Buyer.Language) {
		return deal.Buyer.Language
	}
	return set.language
}

func nonzero(a ledger.Account, m money.Amount) []ledger.Entry {
	if m.IsZero() {
		return nil
	}
	return []ledger.Entry{{Account: a, Amount: m}}
}

// invoiceMessage is an invoice as the contract has it.
func invoiceMessage(r db.ListInvoicesRow, now time.Time) *billingv1.Invoice {
	i := r.Invoice
	out := &billingv1.Invoice{
		Id: i.ID.String(), Kind: billingv1.InvoiceKind_INVOICE_KIND_INVOICE, Net: units(i.Net, i.Currency), Tax: units(i.Tax, i.Currency), Gross: units(i.Gross, i.Currency), Owed: units(r.Owed, i.Currency),
		CustomerName: r.CustomerName, CorrectsNumber: r.CorrectsNumber, Reference: i.Reference, Credited: r.Credited, Language: i.Language,
		SellerId: i.SellerID.String(), SellerName: r.SellerName, What: r.What, Lines: r.Lines,
	}
	switch i.Kind {
	case kindCreditNote:
		out.Kind = billingv1.InvoiceKind_INVOICE_KIND_CREDIT_NOTE
	case kindOpening:
		out.Kind = billingv1.InvoiceKind_INVOICE_KIND_OPENING
	}
	if i.CustomerID != nil {
		out.CustomerId = i.CustomerID.String()
	}
	if i.CorrectsID != nil {
		out.CorrectsId = i.CorrectsID.String()
	}
	if since := cmp.Or(r.MovingSince, r.PayingSince); since != nil {
		out.MovingSince = timestamppb.New(*since)
	}
	if i.Number == nil {
		out.State, out.Owed = billingv1.InvoiceState_INVOICE_STATE_DRAFT, units(i.Gross, i.Currency)
		return out
	}
	out.Number, out.IssuedOn = *i.Number, timestamppb.New(*i.IssuedOn)
	if i.DueOn != nil {
		out.DueOn = timestamppb.New(*i.DueOn)
	}
	switch {
	case r.Owed == 0:
		out.State = billingv1.InvoiceState_INVOICE_STATE_SETTLED
	case i.DueAt != nil && i.DueAt.Before(now):
		out.State = billingv1.InvoiceState_INVOICE_STATE_OVERDUE
	default:
		out.State = billingv1.InvoiceState_INVOICE_STATE_OPEN
	}
	return out
}

// staff reports whether whoever calls works for the one who sells, the host or a reseller: customers see no
// drafts.
func staff(ctx context.Context) bool { return auth.Sells(ctx) }

// ListInvoices implements the InvoiceService. It has all bills of a customer, also those of a firm from which
// they do not buy any more.
func (s *Service) ListInvoices(ctx context.Context, req *billingv1.ListInvoicesRequest) (*billingv1.ListInvoicesResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q, now := s.store.Queries(), s.now()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list bills", err)
	}
	rows, err := q.ListInvoices(ctx, db.ListInvoicesParams{SellerID: nil, CustomerID: &customer, Drafts: staff(ctx), Now: now, Most: 1000})
	if err != nil {
		return nil, s.fail(ctx, "list bills", err)
	}
	out, from := &billingv1.ListInvoicesResponse{}, auth.FirmsFrom(ctx)
	for _, r := range rows {
		if !from.Shows(r.Invoice.SellerID) {
			continue // what a reseller sold is not for the staff, nor the other way round
		}
		out.Invoices = append(out.Invoices, invoiceMessage(r, now))
	}
	return out, nil
}

// ListAllInvoices implements the InvoiceService.
func (s *Service) ListAllInvoices(ctx context.Context, req *billingv1.ListAllInvoicesRequest) (*billingv1.ListAllInvoicesResponse, error) {
	q, now := s.store.Queries(), s.now()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list all bills", err)
	}
	search, err := form.Line("what you look for", req.GetSearch(), 0, 100)
	if err != nil {
		return nil, err
	}
	// Whoever types % or _ means just that.
	search = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(search)
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	p := db.ListInvoicesParams{SellerID: &seller, Drafts: true, Now: now, Most: pageOfInvoices + 1, Search: search, State: states[req.GetState()]}
	if req.GetAfter() != "" {
		id, err := uuid.Parse(req.GetAfter())
		if err != nil {
			return nil, errNoInvoice
		}
		last, err := q.ListInvoices(ctx, db.ListInvoicesParams{SellerID: &seller, ID: &id, Drafts: true, Now: now, Most: 1})
		if err != nil {
			return nil, s.fail(ctx, "list all bills", err)
		}
		if len(last) == 0 {
			return nil, errNoInvoice
		}
		at := last[0].Invoice.CreatedAt
		if last[0].Invoice.IssuedAt != nil {
			at = *last[0].Invoice.IssuedAt
		}
		p.Before, p.BeforeID = &at, &id
	}
	rows, err := q.ListInvoices(ctx, p)
	if err != nil {
		return nil, s.fail(ctx, "list all bills", err)
	}
	out := &billingv1.ListAllInvoicesResponse{}
	if len(rows) > pageOfInvoices {
		rows, out.More = rows[:pageOfInvoices], true
	}
	for _, r := range rows {
		out.Invoices = append(out.Invoices, invoiceMessage(r, now))
	}
	return out, nil
}

// CountInvoices implements the InvoiceService.
func (s *Service) CountInvoices(ctx context.Context, _ *billingv1.CountInvoicesRequest) (*billingv1.CountInvoicesResponse, error) {
	q := s.store.Queries()
	out := &billingv1.CountInvoicesResponse{}
	err := form.Open(ctx, q)
	var seller uuid.UUID
	if err == nil {
		seller, err = sellers.AskedID(ctx, q)
	}
	var rows []db.CountInvoicesRow
	if err == nil {
		rows, err = q.CountInvoices(ctx, db.CountInvoicesParams{SellerID: seller, Now: s.now()})
	}
	if err != nil {
		return nil, s.fail(ctx, "count the bills", err)
	}
	for _, r := range rows {
		out.All, out.Drafts = out.All+uint32(r.All), out.Drafts+uint32(r.Drafts)       //nolint:gosec // bills of one firm
		out.Open, out.Overdue = out.Open+uint32(r.Open), out.Overdue+uint32(r.Overdue) //nolint:gosec // and these
		if r.Owed != 0 {
			out.Owed = append(out.Owed, &billingv1.OwedSum{Owed: units(r.Owed, r.Currency), Overdue: units(r.Late, r.Currency)})
		}
	}
	return out, nil
}

// ReadInvoice implements the InvoiceService.
func (s *Service) ReadInvoice(ctx context.Context, req *billingv1.ReadInvoiceRequest) (*billingv1.ReadInvoiceResponse, error) {
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	if err := form.Open(ctx, s.store.Queries()); err != nil {
		return nil, s.fail(ctx, "read a bill", err)
	}
	d, err := s.details(ctx, customer, id, staff(ctx))
	return &billingv1.ReadInvoiceResponse{Details: d}, err
}

// ReadAnyInvoice implements the InvoiceService.
func (s *Service) ReadAnyInvoice(ctx context.Context, req *billingv1.ReadAnyInvoiceRequest) (*billingv1.ReadAnyInvoiceResponse, error) {
	id, err := uuid.Parse(req.GetInvoiceId())
	if err != nil {
		return nil, errNoInvoice
	}
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read a bill", err)
	}
	d, err := s.readDetails(ctx, q, nil, id, true, s.now())
	if err != nil {
		return nil, s.fail(ctx, "read a bill", err)
	}
	return &billingv1.ReadAnyInvoiceResponse{Details: d}, nil
}

// details is an invoice with all that is on it.
func (s *Service) details(ctx context.Context, customer, id uuid.UUID, drafts bool) (*billingv1.InvoiceDetails, error) {
	q, now := s.store.Queries(), s.now()
	out, err := s.readDetails(ctx, q, &customer, id, drafts, now)
	if err != nil {
		return nil, s.fail(ctx, "read a bill", err)
	}
	return out, nil
}

// readDetails is details within what goes on in q. Without a customer, it is anybody's.
func (s *Service) readDetails(ctx context.Context, q *db.Queries, customer *uuid.UUID, id uuid.UUID, drafts bool, now time.Time) (*billingv1.InvoiceDetails, error) {
	rows, err := q.ListInvoices(ctx, db.ListInvoicesParams{SellerID: nil, CustomerID: customer, ID: &id, Drafts: drafts, Now: now, Most: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 || !auth.FirmsFrom(ctx).Shows(rows[0].Invoice.SellerID) {
		return nil, errNoInvoice
	}
	i := rows[0].Invoice
	out := &billingv1.InvoiceDetails{Invoice: invoiceMessage(rows[0], now), Note: i.Note, Parties: &billingv1.Parties{}}
	if i.Number != nil {
		if err := protojson.Unmarshal(i.Parties, out.Parties); err != nil {
			return nil, err
		}
	} else if i.CustomerID != nil {
		if err := s.draftDetails(ctx, q, *i.CustomerID, now, out); err != nil {
			return nil, err
		}
	}
	lines, err := q.ListInvoiceLines(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		m := &billingv1.InvoiceLine{
			Description: l.Description, Quantity: uint32(l.Quantity), Price: units(l.Price, i.Currency), TaxIncluded: l.TaxIncluded, ByHand: l.ByHand, Net: units(l.Net, i.Currency), Tax: uint32(l.TaxPosition), //nolint:gosec // above zero, says the database
		}
		if l.PeriodFrom != nil && l.PeriodTo != nil {
			m.From, m.To = timestamppb.New(*l.PeriodFrom), timestamppb.New(*l.PeriodTo)
		}
		if l.SubscriptionID != nil {
			m.SubscriptionId = l.SubscriptionID.String()
		}
		out.Lines = append(out.Lines, m)
	}
	taxes, err := q.ListInvoiceTaxes(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, x := range taxes {
		m := &billingv1.InvoiceTax{
			Tax: &salesv1.Tax{Kind: saleKinds[x.Kind], Country: x.Country, Name: x.Name, Rate: uint32(x.Rate)}, Net: units(x.Net, i.Currency), Amount: units(x.Tax, i.Currency), //nolint:gosec // 0 to 10,000
		}
		places, err := placesOf(x.Parts, i.Currency)
		if err != nil {
			return nil, err
		}
		for _, p := range places {
			m.Places = append(m.Places, &billingv1.PlaceTax{Place: p.Place, Rate: p.Rate, On: units(p.On.Units(), i.Currency), Amount: units(p.Tax.Units(), i.Currency)})
		}
		if i.Kind != kindOpening { // the other program's bill has them
			out.Taxes = append(out.Taxes, m)
		}
	}
	if i.HomeRateOn != nil && i.HomeTax > 0 {
		out.HomeTax, out.HomeRate, out.HomeRateOn = units(i.HomeTax, i.HomeCurrency), rateText(i.HomeRate), timestamppb.New(*i.HomeRateOn)
	}
	if i.CorrectsID != nil {
		bill, err := q.GetInvoice(ctx, *i.CorrectsID)
		if err != nil {
			return nil, err
		}
		out.CorrectsOn = timestamppb.New(*bill.IssuedOn)
	}
	if drafts { // that is the staff
		emails, err := q.ListInvoiceEmails(ctx, id)
		if err != nil {
			return nil, err
		}
		out.Emails = emailMessages(emails)
		if out.Tries, err = tries(ctx, q, id); err != nil {
			return nil, err
		}
	}
	if out.PayUrl, err = s.payURL(ctx, q, rows[0]); err != nil {
		return nil, err
	}
	if out.PayUrl != "" {
		seller, set, err := sellerWith(ctx, q, i.SellerID, now)
		if err != nil {
			return nil, err
		}
		on, way, err := takes(ctx, q, i, rows[0].Owed, set, dayOf(set, seller, now))
		if err != nil {
			return nil, err
		}
		if on != nil {
			out.TakenOn, out.Way = timestamppb.New(*on), way
		}
	}
	out.PayCode = paper.PayCodeMessage(out)
	notes, err := q.ListInvoices(ctx, db.ListInvoicesParams{SellerID: &i.SellerID, CorrectsID: &id, Drafts: false, Now: now, Most: 1000})
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		out.CreditNotes = append(out.CreditNotes, invoiceMessage(n, now))
	}
	return out, nil
}

// draftDetails fills in who sells and who buys as they are now, and what is missing.
func (s *Service) draftDetails(ctx context.Context, q *db.Queries, customer uuid.UUID, now time.Time, out *billingv1.InvoiceDetails) error {
	deal, _, _, err := readDeal(ctx, q, customer, now)
	var known *connect.Error
	if errors.As(err, &known) {
		out.Missing = known.Message()
		return nil
	}
	if err != nil {
		return err
	}
	out.Parties = partiesOf(deal)
	if deal.Buyer == nil {
		out.Missing = errNoBuyer.Message()
	}
	return nil
}
