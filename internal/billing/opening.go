// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/yacineoualid/innkeeper/internal/billing/paper"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales/period"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What a customer brings along who comes from another billing program (ADR-0071): what is still to be paid of each bill
// there, and credit. Neither is income or tax here, as both were counted when that program wrote the bill.

const (
	kindOpening = "opening"
	// taxBefore stands where a line says how it is taxed: that is on the bill of the other program.
	taxBefore = "before"
	// mostOpeningLines is how many lines an opening has; what is more is put together.
	mostOpeningLines = 100
)

// Opened is what is open of a bill of another program.
type Opened struct {
	// Number is that bill's.
	Number          string
	IssuedOn, DueOn time.Time
	// Open is what is still to be paid, and never nothing.
	Open  money.Amount
	Lines []OpenedLine
}

// OpenedLine is something that stands on that bill.
type OpenedLine struct {
	Text string
	// Weight is what it makes of the bill: what is open is shared by it. Nothing for what is free.
	Weight int64
	// Subscription is the contract that it is about here, and From and To the days that it is for; nil for none.
	Subscription *uuid.UUID
	From, To     *time.Time
}

var errNothingOpen = errors.New("nothing is open of this bill")

// Open books what is open of a bill of another program: the customer owes it, and can pay it as any other. They hear nothing
// of it. The customer is held.
func (s *Service) Open(ctx context.Context, q *db.Queries, customer uuid.UUID, o Opened, by uuid.UUID, now time.Time) (uuid.UUID, error) {
	if o.Open.Units() <= 0 || o.Number == "" || o.IssuedOn.IsZero() {
		return uuid.Nil, errNothingOpen
	}
	deal, set, today, err := readDeal(ctx, q, customer, now)
	if err != nil {
		return uuid.Nil, err
	}
	if deal.Buyer == nil {
		return uuid.Nil, errNoBuyer
	}
	t, err := o.total(languageOf(deal, set))
	if err != nil {
		return uuid.Nil, err
	}
	i, err := q.InsertInvoice(ctx, db.InsertInvoiceParams{
		SellerID: deal.Seller.ID, CustomerID: &customer, Kind: kindOpening, Currency: t.Gross.Currency(), Net: t.Net.Units(), Gross: t.Gross.Units(), Language: languageOf(deal, set), Now: now, By: &by,
	})
	if err != nil {
		return uuid.Nil, err
	}
	if err := put(ctx, q, i.ID, t, nil); err != nil {
		return i.ID, err
	}
	parties, err := protojson.Marshal(partiesOf(deal))
	if err != nil {
		return i.ID, err
	}
	due := o.DueOn
	if due.Before(o.IssuedOn) {
		due = o.IssuedOn
	}
	zone := period.Zone(set.zone, deal.Seller.Country)
	at := func(d time.Time) time.Time { return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, zone) }
	issued, until := at(o.IssuedOn), at(due.AddDate(0, 0, 1)).Add(-time.Second)
	if issued.After(now) {
		issued = now
	}
	if _, err := q.IssueInvoice(ctx, db.IssueInvoiceParams{
		ID: i.ID, Number: o.Number, Now: issued, IssuedOn: o.IssuedOn, DueOn: &due, DueAt: &until, Reference: reference(o.Number), Parties: parties,
		BuyerCountry: deal.Buyer.Country, BuyerFirm: deal.Buyer.Firm,
	}); err != nil {
		return i.ID, err
	}
	m := ledger.Movement{Key: "opening:" + i.ID.String(), Kind: ledger.Opening, Seller: deal.Seller.ID, Customer: customer, At: now, By: &by, Note: o.Number, Entries: []ledger.Entry{
		{Account: ledger.Receivable, Invoice: &i.ID, Amount: o.Open}, {Account: ledger.Opened, Amount: neg(o.Open)},
	}}
	if err := ledger.Post(ctx, q, m, now); err != nil {
		return i.ID, err
	}
	if due.Before(today) {
		// Letters about it count from today on: somebody else has written to them until now.
		if err := q.GiveMoreTime(ctx, db.GiveMoreTimeParams{InvoiceID: i.ID, Until: &today, Why: "It comes from another billing program", By: by}); err != nil {
			return i.ID, err
		}
	}
	return i.ID, s.openingPaper(ctx, q, i.ID, now)
}

// openingPaper makes the sheet that says what is open. It goes to nobody by itself.
func (s *Service) openingPaper(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	d, err := s.readDetails(ctx, q, nil, id, true, now)
	if err != nil {
		return err
	}
	file, _ := paper.Paper{Details: d, Made: now}.Make()
	if err := q.InsertPaper(ctx, db.InsertPaperParams{InvoiceID: id, Pdf: file, Data: []byte{}, Now: now}); err != nil {
		return err
	}
	return q.InsertPayLink(ctx, id)
}

// total shares what is open among the lines of the bill, to the cent.
func (o Opened) total(language string) (Total, error) {
	zero := amount(0, o.Open.Currency())
	out := Total{Net: o.Open, Tax: zero, Gross: o.Open, Taxes: []Taxed{{Kind: taxBefore, Net: o.Open, Tax: zero}}}
	lines := slices.DeleteFunc(slices.Clone(o.Lines), func(l OpenedLine) bool { return l.Weight <= 0 })
	if len(lines) > mostOpeningLines || len(lines) == 0 {
		lines = []OpenedLine{{Text: paper.OfBill(language, o.Number), Weight: 1}}
	}
	weights := make([]int64, len(lines))
	for i, l := range lines {
		weights[i] = l.Weight
	}
	parts, err := o.Open.Share(weights...)
	if err != nil {
		return out, err
	}
	for i, l := range lines {
		if parts[i].IsZero() && len(lines) > 1 && l.Subscription == nil {
			continue
		}
		text := l.Text
		if text == "" {
			text = paper.OfBill(language, o.Number)
		}
		out.Lines = append(out.Lines, Line{Description: text, Quantity: 1, Price: parts[i], Net: parts[i], Tax: 1, Subscription: l.Subscription, From: l.From, To: l.To})
	}
	return out, nil
}

// OpenCredit books the credit that a customer had in another program: their next bill is paid with it. The customer is
// held.
func (s *Service) OpenCredit(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, credit money.Amount, by uuid.UUID, now time.Time) error {
	if credit.Units() <= 0 {
		return errNothingOpen
	}
	return ledger.Post(ctx, q, ledger.Movement{Key: "opening:credit:" + uuid.NewString(), Kind: ledger.Opening, Seller: seller, Customer: customer, At: now, By: &by, Entries: []ledger.Entry{
		{Account: ledger.Opened, Amount: credit}, {Account: ledger.Credit, Amount: neg(credit)},
	}}, now)
}

// UseOpenCredit pays what is open with the credit that a customer has brought along: nobody has both here. It comes last, once
// what they owe and what they have was compared with the other program.
func (s *Service) UseOpenCredit(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, currency string, by uuid.UUID, now time.Time) error {
	return s.useCredit(ctx, q, seller, customer, currency, nil, "opening:used:"+uuid.NewString(), &by, now, now)
}

// errMoved says that a customer's account has changed since the opening.
var errMoved = connect.NewError(connect.CodeFailedPrecondition, "something has been booked for this customer since they came")

// TakeOpeningsBack takes back all that Open and OpenCredit have booked for a customer, as if it had not been. Nothing else may be on
// their account. The books remember both. The customer is held.
func (s *Service) TakeOpeningsBack(ctx context.Context, q *db.Queries, customer, by uuid.UUID, now time.Time) error {
	rows, err := q.MovementsOfOpening(ctx, customer)
	if err != nil {
		return err
	}
	of := map[uuid.UUID]*ledger.Movement{}
	var order []uuid.UUID
	var since time.Time
	for _, r := range rows {
		if r.Kind == string(ledger.Opening) && !r.Undone && r.UndoesID == nil && (since.IsZero() || r.CreatedAt.Before(since)) {
			since = r.CreatedAt
		}
	}
	for _, r := range rows {
		switch {
		case since.IsZero() || r.CreatedAt.Before(since):
			continue // it was here before, or is taken back already
		case !strings.HasPrefix(r.Key, "opening:") && !strings.HasPrefix(r.Key, "apply:opening:"):
			return errMoved
		}
		m := of[r.ID]
		if m == nil {
			m = &ledger.Movement{Key: "opening:back:" + r.ID.String(), Kind: ledger.Opening, Seller: r.SellerID, Customer: customer, At: now, By: &by, Note: r.Note, Undoes: &r.ID}
			of[r.ID] = m
			order = append(order, r.ID)
		}
		m.Entries = append(m.Entries, ledger.Entry{Account: ledger.Account(r.Account), Invoice: r.InvoiceID, Amount: neg(amount(r.Amount, r.Currency))})
	}
	for _, id := range order {
		if err := ledger.Post(ctx, q, *of[id], now); err != nil {
			return err
		}
	}
	return nil
}

// StoppedFor has a project stay suspended that somebody else has suspended because this bill is not paid: it goes on once it is.
// Nobody is written to. The customer and the project are held.
func (s *Service) StoppedFor(ctx context.Context, tx pgx.Tx, q *db.Queries, invoice, project uuid.UUID, now time.Time) error {
	i, err := q.GetInvoice(ctx, invoice)
	if err != nil {
		return err
	}
	seller, set, err := sellerWith(ctx, q, i.SellerID, now)
	if err != nil {
		return err
	}
	if _, err := s.cfg.Suspend(ctx, tx, q, project, suspend.Unpaid, paper.UnpaidReason(i.Language, *i.Number), nil, now); err != nil {
		return err
	}
	if err := q.AddLateProject(ctx, db.AddLateProjectParams{InvoiceID: i.ID, AccountID: project}); err != nil {
		return err
	}
	return q.StoppedBefore(ctx, db.StoppedBeforeParams{InvoiceID: i.ID, Today: dayOf(set, seller, now)})
}

// AccountOf is what a customer owes and what credit they have with a seller, in a currency.
func AccountOf(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, currency string) (owed, credit money.Amount, err error) {
	owed, credit = amount(0, currency), amount(0, currency)
	open, err := q.OpenInvoices(ctx, db.OpenInvoicesParams{SellerID: seller, CustomerID: customer, Currency: currency})
	if err != nil {
		return owed, credit, err
	}
	for _, o := range open {
		if owed, err = owed.Add(amount(o.Owed, currency)); err != nil {
			return owed, credit, err
		}
	}
	has, err := q.CreditOfCustomer(ctx, db.CreditOfCustomerParams{SellerID: seller, CustomerID: customer})
	for _, c := range has {
		if c.Currency == currency {
			credit = amount(c.Credit, currency)
		}
	}
	return owed, credit, err
}
