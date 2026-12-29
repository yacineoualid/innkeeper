// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/bankfile"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	pageOfEntries = 200
	rowsToShow    = 5
	maxBankText   = 1000
	// largestUpload is what a request has room for: 4 MiB, in which a browser writes three
	// bytes as four.
	largestUpload = 3_000_000
)

var errNoEntry = connect.NewError(connect.CodeFailedPrecondition, "this is not on the list any more: somebody booked it, or set it aside")

func columnsOf(c *billingv1.BankColumns) bankfile.Columns {
	n := func(v uint32) int { return int(min(v, 10_000)) }
	return bankfile.Columns{
		Date: n(c.GetDate()), Amount: n(c.GetAmount()), Payer: n(c.GetPayer()), Account: n(c.GetAccount()), Text: n(c.GetText()), Text2: n(c.GetText2()),
		Kind: n(c.GetKind()), Currency: n(c.GetCurrency()), MonthFirst: c.GetMonthFirst(),
	}
}

func columnsMessage(c bankfile.Columns) *billingv1.BankColumns {
	n := func(v int) uint32 { return uint32(v) } //nolint:gosec // a column that is there, or 0
	return &billingv1.BankColumns{
		Date: n(c.Date), Amount: n(c.Amount), Payer: n(c.Payer), Account: n(c.Account), Text: n(c.Text), Text2: n(c.Text2), Kind: n(c.Kind), Currency: n(c.Currency), MonthFirst: c.MonthFirst,
	}
}

func cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// tableMessage shows what a table looks like, and what its columns probably are.
func tableMessage(ctx context.Context, q *db.Queries, seller db.Seller, t bankfile.Table, guess bankfile.Columns) (*billingv1.BankTable, error) {
	out := &billingv1.BankTable{Columns: columnsMessage(guess)}
	for _, h := range t.Header {
		out.Header = append(out.Header, cut(h, 100))
	}
	for _, r := range t.Rows {
		if len(r) < 2 {
			continue
		}
		row := &billingv1.BankRow{}
		for _, c := range r[:min(len(r), len(t.Header))] {
			row.Cells = append(row.Cells, cut(strings.ToValidUTF8(c, "?"), 100))
		}
		if out.Rows = append(out.Rows, row); len(out.Rows) == rowsToShow {
			break
		}
	}
	// In the USA, the month comes first.
	out.Columns.MonthFirst = seller.Country == "US"
	saved, err := q.GetBankTable(ctx, db.GetBankTableParams{SellerID: seller.ID, Header: strings.Join(t.Header, "\n")})
	if store.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	was := &billingv1.BankColumns{}
	if err := protojson.Unmarshal(saved, was); err != nil {
		return nil, err
	}
	out.Columns = was
	return out, nil
}

// fileError makes what is wrong with a file an answer for people.
func fileError(err error) error {
	if bankfile.IsError(err) {
		return connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	return err
}

// LoadBankFile implements the BankService.
func (s *Service) LoadBankFile(ctx context.Context, req *billingv1.LoadBankFileRequest) (*billingv1.LoadBankFileResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	content := req.GetContent()
	if len(content) == 0 || len(content) > largestUpload {
		return nil, form.Invalid("choose a file of up to 3 MB. A larger one fits as an archive (ZIP), or take a shorter time")
	}
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read a bank's file", err)
	}
	seller, err := sellers.Asked(ctx, q)
	if store.IsNotFound(err) {
		return nil, errNoSeller
	}
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	files, err := bankfile.Unpack(content)
	if err != nil {
		return nil, s.fail(ctx, "unpack a bank's file", fileError(err))
	}
	var (
		all    []bankfile.File
		header string
	)
	for _, f := range files {
		if bankfile.IsXML(f) {
			got, err := bankfile.XML(f)
			if err != nil {
				return nil, s.fail(ctx, "read a bank's file", fileError(err))
			}
			all = append(all, got)
			continue
		}
		if len(files) > 1 {
			return nil, form.Invalid("the archive has something else in it than account statements in XML: load tables one by one")
		}
		table, guess, err := bankfile.CSV(f)
		if err != nil {
			return nil, s.fail(ctx, "read a bank's table", fileError(err))
		}
		if req.GetColumns() == nil {
			t, err := tableMessage(ctx, q, seller, table, guess)
			if err != nil {
				return nil, s.fail(ctx, "show a bank's table", err)
			}
			return &billingv1.LoadBankFileResponse{Table: t}, nil
		}
		got, err := table.Entries(columnsOf(req.GetColumns()), seller.Currency)
		if err != nil {
			return nil, s.fail(ctx, "read a bank's table", fileError(err))
		}
		all, header = append(all, got), strings.Join(table.Header, "\n")
	}

	out, now := &billingv1.LoadBankFileResponse{}, s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		out.Added, out.Known, out.Out = 0, 0, 0
		for _, f := range all {
			out.Out += uint32(f.Out) //nolint:gosec // up to 50,000
			for _, a := range f.Accounts {
				if own := plain(seller.BankNumber); own != "" && plain(a) != own {
					out.OtherAccount = a
				}
			}
			for _, e := range f.Entries {
				n, err := q.InsertBankEntry(ctx, db.InsertBankEntryParams{
					SellerID: seller.ID, Key: e.Key, BookedOn: e.On, Currency: e.Amount.Currency(), Amount: e.Amount.Units(), Payer: cut(e.Payer, 200), PayerAccount: cut(e.PayerAccount, 60),
					Reference: cut(e.Reference, 200), Text: cut(e.Text, maxBankText), Now: now, By: &by.User,
				})
				if err != nil {
					return err
				}
				if n == 0 {
					out.Known++
				} else {
					out.Added++
				}
			}
		}
		// The books know the transfers until the last one in it.
		var last time.Time
		for _, f := range all {
			for _, e := range f.Entries {
				if e.On.After(last) && !e.On.After(now) {
					last = e.On
				}
			}
		}
		if !last.IsZero() {
			if err := q.TransfersKnown(ctx, db.TransfersKnownParams{SellerID: seller.ID, DueDays: usualDueDays, Until: last, Now: now}); err != nil {
				return err
			}
		}
		if header != "" {
			columns, err := protojson.Marshal(req.GetColumns())
			if err != nil {
				return err
			}
			if err := q.SaveBankTable(ctx, db.SaveBankTableParams{SellerID: seller.ID, Header: header, Columns: columns, Now: now}); err != nil {
				return err
			}
		}
		return by.Record(ctx, q, audit.ActionBankFileLoaded, "seller", seller.ID, now, map[string]string{"added": strconv.Itoa(int(out.GetAdded())), "known": strconv.Itoa(int(out.GetKnown()))})
	})
	if err != nil {
		return nil, s.fail(ctx, "save what came in", err)
	}
	return out, nil
}

// ListBankEntries implements the BankService.
func (s *Service) ListBankEntries(ctx context.Context, _ *billingv1.ListBankEntriesRequest) (*billingv1.ListBankEntriesResponse, error) {
	q := s.store.Queries()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "list what came in", err)
	}
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	rows, err := q.ListOpenBankEntries(ctx, db.ListOpenBankEntriesParams{SellerID: seller, Most: pageOfEntries})
	if err != nil {
		return nil, s.fail(ctx, "list what came in", err)
	}
	all, err := q.CountOpenBankEntries(ctx, seller)
	if err != nil {
		return nil, s.fail(ctx, "count what came in", err)
	}
	k, err := readKnown(ctx, q, seller, rows)
	if err != nil {
		return nil, s.fail(ctx, "find the bills that were paid", err)
	}
	payouts, err := q.PayoutsForBank(ctx, db.PayoutsForBankParams{SellerID: seller, Since: s.now().AddDate(-1, 0, 0)})
	if err != nil {
		return nil, s.fail(ctx, "list the payouts", err)
	}
	out := &billingv1.ListBankEntriesResponse{All: uint32(all)} //nolint:gosec // a count
	for _, r := range rows {
		m := k.match(r)
		if p, sure := payoutFor(payouts, r); p != nil && (sure || m.why == billingv1.BankMatch_BANK_MATCH_UNSPECIFIED) {
			// It is in the books already, and no customer's.
			out.Entries = append(out.Entries, &billingv1.BankEntry{
				Id: r.ID.String(), BookedOn: timestamppb.New(r.BookedOn), Amount: units(r.Amount, r.Currency), Payer: r.Payer, PayerAccount: r.PayerAccount, Reference: r.Reference, Text: r.Text,
				Match: billingv1.BankMatch_BANK_MATCH_PAYOUT, Certain: sure, PayoutId: p.PayoutID,
			})
			continue
		}
		e := &billingv1.BankEntry{
			Id: r.ID.String(), BookedOn: timestamppb.New(r.BookedOn), Amount: units(r.Amount, r.Currency), Payer: r.Payer, PayerAccount: r.PayerAccount, Reference: r.Reference, Text: r.Text,
			Match: m.why, Certain: m.certain,
		}
		if m.customer != uuid.Nil {
			e.CustomerId, e.CustomerName = m.customer.String(), m.customerName
		}
		if m.bill != nil {
			e.InvoiceId, e.InvoiceNumber, e.Owed = m.bill.id.String(), m.bill.number, units(m.bill.owed, m.bill.currency)
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// BookBankEntries implements the BankService.
func (s *Service) BookBankEntries(ctx context.Context, req *billingv1.BookBankEntriesRequest) (*billingv1.BookBankEntriesResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if n := len(req.GetBookings()); n == 0 || n > pageOfEntries {
		return nil, form.Invalid("choose 1 to %d payments", pageOfEntries)
	}
	out := &billingv1.BookBankEntriesResponse{}
	for _, b := range req.GetBookings() {
		err := s.bookEntry(ctx, b, by)
		var known *connect.Error
		switch {
		case err == nil:
			out.Booked++
		case errors.As(err, &known) && known.Code() != connect.CodeInternal:
			out.Problems = append(out.Problems, &billingv1.BankProblem{EntryId: b.GetEntryId(), Problem: known.Message()})
		default:
			return nil, s.fail(ctx, "book a payment", err)
		}
	}
	return out, nil
}

// bookPayout says that an entry is what the payment service paid out.
func (s *Service) bookPayout(ctx context.Context, b *billingv1.BankBooking, by form.Caller) error {
	id, err := uuid.Parse(b.GetEntryId())
	if err != nil {
		return errNoEntry
	}
	now := s.now()
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		e, err := q.LockBankEntry(ctx, id)
		if store.IsNotFound(err) || err == nil && e.State != "open" {
			return errNoEntry
		}
		if err != nil {
			return err
		}
		all, err := q.PayoutsForBank(ctx, db.PayoutsForBankParams{SellerID: e.SellerID, Since: now.AddDate(-1, 0, 0)})
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(p db.GatewayPayout) bool { return p.PayoutID == b.GetPayoutId() })
		if i < 0 || all[i].Amount != e.Amount || all[i].Currency != e.Currency {
			return connect.NewError(connect.CodeFailedPrecondition, "this is not that payout: it is over another sum, or it is said to be another entry")
		}
		if _, err := q.BankEntryIsPayout(ctx, db.BankEntryIsPayoutParams{ID: id, ServiceID: all[i].ServiceID, PayoutID: all[i].PayoutID}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionBankEntriesSetAside, "seller", e.SellerID, now, map[string]string{"count": "1", "payout": all[i].PayoutID, "amount": amount(e.Amount, e.Currency).String()})
	})
}

// bookEntry makes a payment of an entry.
func (s *Service) bookEntry(ctx context.Context, b *billingv1.BankBooking, by form.Caller) error {
	if b.GetPayoutId() != "" {
		return s.bookPayout(ctx, b, by)
	}
	customer, id, err := ids(b.GetCustomerId(), b.GetEntryId(), errNoEntry)
	if err != nil {
		return err
	}
	var first *uuid.UUID
	if b.GetInvoiceId() != "" {
		i, err := uuid.Parse(b.GetInvoiceId())
		if err != nil {
			return errNoInvoice
		}
		first = &i
	}
	now := s.now()
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		e, err := q.LockBankEntry(ctx, id)
		if store.IsNotFound(err) || err == nil && e.State != "open" {
			return errNoEntry
		}
		if err != nil {
			return err
		}
		if err := sellers.Theirs(ctx, q, e.SellerID, org); err != nil {
			return err
		}
		all := map[string]string{"customer": org.Name, "amount": amount(e.Amount, e.Currency).String(), "method": string(ledger.Bank), "on": e.BookedOn.Format(time.DateOnly), "from": "the bank's file"}
		if first != nil {
			i, err := payable(ctx, q, e.SellerID, customer, *first, e.Currency)
			if err != nil {
				return err
			}
			all["number"] = *i.Number
		}
		p := came{amount: amount(e.Amount, e.Currency), where: ledger.Bank, at: e.BookedOn, note: cut(strings.TrimSpace(e.Payer+" "+cmp.Or(e.Text, e.Reference)), maxPaymentNote), key: uuid.NewString()}
		if err := s.receive(ctx, q, e.SellerID, customer, p, first, &by.User, now); err != nil {
			return err
		}
		moved, err := q.MovementOfKey(ctx, db.MovementOfKeyParams{SellerID: e.SellerID, Key: paymentKey(customer, p.key)})
		if err != nil {
			return err
		}
		if err := q.BookBankEntry(ctx, db.BookBankEntryParams{ID: id, MovementID: moved, CustomerID: customer}); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionPaymentRecorded, "customer", customer, now, all)
	})
}

// SetAsideBankEntries implements the BankService.
func (s *Service) SetAsideBankEntries(ctx context.Context, req *billingv1.SetAsideBankEntriesRequest) (*billingv1.SetAsideBankEntriesResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	if n := len(req.GetEntryIds()); n == 0 || n > pageOfEntries {
		return nil, form.Invalid("choose 1 to %d payments", pageOfEntries)
	}
	all := make([]uuid.UUID, len(req.GetEntryIds()))
	for i, id := range req.GetEntryIds() {
		if all[i], err = uuid.Parse(id); err != nil {
			return nil, errNoEntry
		}
	}
	var n int64
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if err := form.KeepOpen(ctx, q); err != nil {
			return err
		}
		seller, err := sellers.AskedID(ctx, q)
		if err != nil {
			return err
		}
		if n, err = q.SetAsideBankEntries(ctx, db.SetAsideBankEntriesParams{SellerID: seller, Ids: all}); err != nil || n == 0 {
			return err
		}
		return by.Record(ctx, q, audit.ActionBankEntriesSetAside, "seller", seller, s.now(), map[string]string{"count": strconv.FormatInt(n, 10)})
	})
	if err != nil {
		return nil, s.fail(ctx, "set payments aside", err)
	}
	return &billingv1.SetAsideBankEntriesResponse{SetAside: uint32(n)}, nil //nolint:gosec // up to 200
}
