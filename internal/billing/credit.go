// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"math/big"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax"
)

var (
	errNothingLeft = connect.NewError(connect.CodeFailedPrecondition, "all of this bill was taken back already")
	errNotOurs     = connect.NewError(connect.CodeFailedPrecondition, "another program wrote this bill, and has its taxes: correct it there, and give up here what they need not pay")
	errNotABill    = connect.NewError(connect.CodeFailedPrecondition, "a credit note is not taken back: write a new bill instead")
)

// left is what of an invoice was not taken back yet.
type left struct {
	currency string
	lines    []Line         // with their net that is left
	whole    []money.Amount // what the net of each line was at first
	taxes    []Taxed
}

func readLeft(ctx context.Context, q *db.Queries, i db.Invoice) (left, error) {
	rows, err := q.ListInvoiceLines(ctx, i.ID)
	if err != nil {
		return left{}, err
	}
	taxes, err := q.ListInvoiceTaxes(ctx, i.ID)
	if err != nil {
		return left{}, err
	}
	goneLines, err := q.CreditedOfInvoice(ctx, i.ID)
	if err != nil {
		return left{}, err
	}
	goneTaxes, err := q.CreditedTaxOfInvoice(ctx, i.ID)
	if err != nil {
		return left{}, err
	}
	out := left{currency: i.Currency, lines: linesOf(rows, i.Currency)}
	for _, l := range out.lines {
		out.whole = append(out.whole, l.Net)
	}
	for _, g := range goneLines {
		l := &out.lines[g.Line-1]
		// A cent of rounding may have been taken from a line's neighbour.
		l.Net = amount(max(0, l.Net.Units()-g.Net), i.Currency)
	}
	for _, t := range taxes {
		places, err := placesOf(t.Parts, i.Currency)
		if err != nil {
			return left{}, err
		}
		out.taxes = append(out.taxes, Taxed{
			Kind: tax.Kind(t.Kind), Country: t.Country, Name: t.Name, Rate: tax.Rate(t.Rate), Net: amount(t.Net, i.Currency), Tax: amount(t.Tax, i.Currency), Places: places, first: amount(t.Net, i.Currency),
		})
	}
	for _, g := range goneTaxes {
		t := &out.taxes[g.Position-1]
		t.Net, t.Tax = amount(t.Net.Units()-g.Net, i.Currency), amount(t.Tax.Units()-g.Tax, i.Currency)
	}
	return out, nil
}

// credit works out a credit note: how much of each line comes back, with its tax, or all that
// is left. The taxes are in the same places as those of the bill, also those of which
// nothing comes back, so that later notes find them.
func (l left) credit(want map[int]int64) (Total, []int, error) {
	zero := amount(0, l.currency)
	out, from := Total{Net: zero, Tax: zero}, []int{}
	for at, t := range l.taxes {
		whole := t.Net.Units() + t.Tax.Units()
		var asked int64
		var lines []int
		for i, line := range l.lines {
			if line.Tax != at+1 {
				continue
			}
			if want == nil {
				lines = append(lines, i)
			} else if n := want[i+1]; n > 0 {
				lines, asked = append(lines, i), asked+n
			}
		}
		if want != nil && asked > whole {
			return Total{}, nil, form.Invalid("of what is taxed with %s %s, only %s is left to take back", t.Rate, t.Name, amount(whole, l.currency))
		}
		all := want == nil || asked == whole
		back := t
		if !all {
			inside, err := t.in(amount(asked, l.currency))
			if err != nil {
				return Total{}, nil, err
			}
			// Many small notes must not take back more tax than there was, nor leave less than
			// none of the rest.
			n := min(inside.Units(), t.Tax.Units())
			n = max(n, asked-t.Net.Units())
			back.Tax, back.Net = amount(n, l.currency), amount(asked-n, l.currency)
		}
		if err := back.sharePlaces(t); err != nil {
			return Total{}, nil, err
		}
		weights := make([]int64, len(lines))
		for j, i := range lines {
			if weights[j] = l.lines[i].Net.Units(); !all {
				weights[j] = want[i+1]
			}
		}
		if err := out.add(l, back, at+1, lines, weights, &from); err != nil {
			return Total{}, nil, err
		}
	}
	if len(out.Lines) == 0 {
		return Total{}, nil, errNothingLeft
	}
	var err error
	out.Gross, err = out.Net.Add(out.Tax)
	return out, from, err
}

// sharePlaces says what the tax that comes back is made of, as much of each place as it had of
// the whole.
func (t *Taxed) sharePlaces(of Taxed) error {
	t.Places = nil
	if len(of.Places) == 0 || t.Tax.IsZero() {
		return nil
	}
	weights := make([]int64, len(of.Places))
	for i, p := range of.Places {
		weights[i] = p.Tax.Units()
	}
	parts, err := t.Tax.Share(weights...)
	if err != nil {
		return err
	}
	for i, p := range of.Places {
		on, err := portion(p.On, t.Net.Units(), of.first.Units())
		if err != nil {
			return err
		}
		t.Places = append(t.Places, pay.PlaceTax{Place: p.Place, Rate: p.Rate, On: on, Tax: parts[i]})
	}
	return nil
}

// add puts what comes back of one tax on the note, shared by its lines.
func (t *Total) add(l left, back Taxed, position int, lines []int, weights []int64, from *[]int) error {
	parts := make([]money.Amount, len(lines))
	var sum int64
	for _, w := range weights {
		sum += w
	}
	if sum > 0 {
		var err error
		if parts, err = back.Net.Share(weights...); err != nil {
			return err
		}
	}
	for j, i := range lines {
		if sum == 0 || weights[j] == 0 && parts[j].IsZero() {
			continue // nothing of it comes back
		}
		line := l.lines[i]
		t.Lines = append(t.Lines, Line{
			Description: line.Description, Quantity: 1, Price: parts[j], ByHand: line.ByHand, From: line.From, To: line.To, Subscription: line.Subscription, Net: parts[j], Tax: position,
		})
		*from = append(*from, i+1)
	}
	t.Taxes = append(t.Taxes, back)
	var err error
	if t.Net, err = t.Net.Add(back.Net); err != nil {
		return err
	}
	t.Tax, err = t.Tax.Add(back.Tax)
	return err
}

// CreditInvoice implements the InvoiceService.
func (s *Service) CreditInvoice(ctx context.Context, req *billingv1.CreditInvoiceRequest) (*billingv1.CreditInvoiceResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	reason, err := form.Paragraphs("why the bill is taken back", req.GetReason(), maxDescription)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		return nil, form.Invalid("say why the bill is taken back: the customer reads it")
	}
	var note uuid.UUID
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
		if store.IsNotFound(err) {
			return errNoInvoice
		}
		if err != nil {
			return err
		}
		switch {
		case i.Number == nil:
			return errDraftHasNone
		case i.Kind == kindOpening:
			return errNotOurs
		case i.Kind != kindInvoice:
			return errNotABill
		}
		rest, err := readLeft(ctx, q, i)
		if err != nil {
			return err
		}
		want, err := parseCredit(req.GetLines(), rest)
		if err != nil {
			return err
		}
		t, from, err := rest.credit(want)
		if err != nil {
			return err
		}
		n, hash, err := s.creditNote(ctx, tx, q, customer, i, t, from, reason, &by.User)
		if err != nil {
			return err
		}
		note = n.ID
		return by.Record(ctx, q, audit.ActionInvoiceCredited, "invoice", id, *n.IssuedAt, map[string]string{
			"customer": org.Name, "number": *i.Number, "credit_note": *n.Number, "gross": t.Gross.String(), "reason": reason, "sha256": hash,
		})
	})
	if err != nil {
		return nil, s.fail(ctx, "take a bill back", err)
	}
	d, err := s.details(ctx, customer, note, true)
	return &billingv1.CreditInvoiceResponse{Details: d}, err
}

// parseCredit reads how much of each line comes back; nil for all that is left.
func parseCredit(in []*billingv1.CreditLine, l left) (map[int]int64, error) {
	if len(in) == 0 {
		return nil, nil //nolint:nilnil // that is all of it
	}
	out := map[int]int64{}
	for _, c := range in {
		n := int(c.GetLine())
		if n < 1 || n > len(l.lines) || out[n] != 0 {
			return nil, form.Invalid("choose each line of the bill once")
		}
		a, err := form.Amount(c.GetAmount())
		if err != nil {
			return nil, err
		}
		if a.Currency() != l.currency || a.Units() <= 0 {
			return nil, form.Invalid("line %d: enter how much comes back, in %s", n, l.currency)
		}
		out[n] = a.Units()
	}
	return out, nil
}

// creditNote writes a credit note and what it moves: the income and the tax are less, and so
// is what the customer owes for the bill. What they paid already is theirs.
func (s *Service) creditNote(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, i db.Invoice, t Total, from []int, reason string, by *uuid.UUID) (db.Invoice, string, error) {
	now := s.now()
	old := &billingv1.Parties{}
	if err := protojson.Unmarshal(i.Parties, old); err != nil {
		return db.Invoice{}, "", err
	}
	deal, err := dealOfBill(ctx, q, customer, i, old.GetSeller(), now)
	if err != nil {
		return db.Invoice{}, "", err
	}
	made, err := q.InsertInvoice(ctx, db.InsertInvoiceParams{
		SellerID: i.SellerID, CustomerID: &customer, Kind: kindCreditNote, CorrectsID: &i.ID, Currency: i.Currency, Net: t.Net.Units(), Tax: t.Tax.Units(), Gross: t.Gross.Units(),
		Language: i.Language, Note: reason, Now: now, By: by,
	})
	if err != nil {
		return db.Invoice{}, "", err
	}
	if err := put(ctx, q, made.ID, t, from); err != nil {
		return db.Invoice{}, "", err
	}
	// The buyer is who was billed, and the seller who they are today.
	parties := partiesOf(deal)
	parties.Buyer, parties.ExemptNote = old.GetBuyer(), old.GetExemptNote()
	// The part of the tax that comes back, at the rate that the bill had.
	home := homeTax{}
	if i.HomeRateOn != nil {
		home = homeTax{currency: i.HomeCurrency, rate: i.HomeRate, on: i.HomeRateOn}
		taxes, err := q.ListInvoiceTaxes(ctx, i.ID)
		if err != nil {
			return db.Invoice{}, "", err
		}
		all := int64(0)
		for _, x := range taxes {
			if x.Kind != string(tax.Asked) {
				all += x.Tax
			}
		}
		if all > 0 {
			home.tax = round(new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(i.HomeTax), big.NewInt(t.ours().Units())), big.NewInt(all)))
		}
	}
	n, err := issue(ctx, q, made.ID, kindCreditNote, deal, parties, home, paidBy{}, now)
	if err != nil {
		return n, "", err
	}
	if err := q.ReportTaxBack(ctx, db.ReportTaxBackParams{InvoiceID: made.ID, CorrectsID: i.ID, Now: now}); err != nil {
		return n, "", err
	}
	if !t.Gross.IsZero() {
		if err := s.moveBack(ctx, q, customer, i, made.ID, t, by, now); err != nil {
			return n, "", err
		}
	}
	hash, err := s.makePaper(ctx, tx, q, made.ID, now)
	return n, hash, err
}

// dealOfBill is with whoever wrote a bill, as they are today, also if the customer buys from another firm by now.
// Then nobody knows that one here by the name of a brand, and it has the one that is on the bill.
func dealOfBill(ctx context.Context, q *db.Queries, customer uuid.UUID, i db.Invoice, was *billingv1.Party, now time.Time) (sales.Deal, error) {
	deal, _, _, err := readDeal(ctx, q, customer, now)
	if err == nil && deal.Seller.ID == i.SellerID {
		return deal, nil
	}
	seller, err := sellers.ByID(ctx, q, i.SellerID)
	if store.IsNotFound(err) {
		return sales.Deal{}, errNoSeller
	}
	if err != nil {
		return sales.Deal{}, err
	}
	set, err := readSettings(ctx, q, seller, now)
	if err != nil {
		return sales.Deal{}, err
	}
	if deal, err = sales.DealOf(ctx, q, seller, customer, nil, dayOf(set, seller, now)); err != nil {
		return sales.Deal{}, err
	}
	deal.Seller.TradeName, deal.Seller.Email = was.GetTradeName(), cmp.Or(was.GetEmail(), seller.Email)
	return deal, nil
}

// moveBack writes down what a credit note moves.
func (s *Service) moveBack(ctx context.Context, q *db.Queries, customer uuid.UUID, i db.Invoice, note uuid.UUID, t Total, by *uuid.UUID, now time.Time) error {
	owed, err := owedFor(ctx, q, i.ID)
	if err != nil {
		return err
	}
	less := least(owed, t.Gross.Units())
	m := ledger.Movement{Key: "credit:" + note.String(), Kind: ledger.Credited, Seller: i.SellerID, Customer: customer, At: now, By: by, Entries: append(nonzero(ledger.Income, t.Net), nonzero(ledger.Tax, t.Tax)...)}
	if less > 0 {
		m.Entries = append(m.Entries, ledger.Entry{Account: ledger.Receivable, Invoice: &i.ID, Amount: amount(-less, i.Currency)})
	}
	m.Entries = append(m.Entries, nonzero(ledger.Credit, amount(less-t.Gross.Units(), i.Currency))...)
	if err := ledger.Post(ctx, q, m, now); err != nil {
		return err
	}
	// Other bills may be open, which this pays.
	return s.useCredit(ctx, q, i.SellerID, customer, i.Currency, nil, "credit:"+note.String(), by, now, now)
}

// owedFor is what is still owed for an invoice.
func owedFor(ctx context.Context, q *db.Queries, id uuid.UUID) (int64, error) {
	rows, err := q.OwedForInvoices(ctx, []uuid.UUID{id})
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return rows[0].Owed, nil
}

// creditOf is a customer's money with a seller that belongs to no bill, in a currency.
func creditOf(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, currency string) (int64, error) {
	rows, err := q.CreditOfCustomer(ctx, db.CreditOfCustomerParams{SellerID: seller, CustomerID: customer})
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if r.Currency == currency {
			return r.Credit, nil
		}
	}
	return 0, nil
}

// useCredit pays open bills of a seller with the credit that a customer has with it: first the one that is
// named, and then those that are due first. The key says after what.
func (s *Service) useCredit(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, currency string, first *uuid.UUID, after string, by *uuid.UUID, at, now time.Time) error {
	credit, err := creditOf(ctx, q, seller, customer, currency)
	if err != nil || credit <= 0 {
		return err
	}
	open, err := q.OpenInvoices(ctx, db.OpenInvoicesParams{SellerID: seller, CustomerID: customer, Currency: currency})
	if err != nil {
		return err
	}
	for i, o := range open {
		if first != nil && o.ID == *first {
			open = append([]db.OpenInvoicesRow{o}, append(open[:i:i], open[i+1:]...)...)
			break
		}
	}
	for _, o := range open {
		if credit == 0 {
			return nil
		}
		n := least(credit, o.Owed)
		if err := ledger.Post(ctx, q, ledger.Movement{
			Key: "apply:" + after + ":" + o.ID.String(), Kind: ledger.Applied, Seller: seller, Customer: customer, At: at, By: by,
			Entries: []ledger.Entry{ledger.Debit(ledger.Credit, amount(n, currency)), {Account: ledger.Receivable, Invoice: &o.ID, Amount: amount(-n, currency)}},
		}, now); err != nil {
			return err
		}
		credit -= n
	}
	return nil
}
