// SPDX-License-Identifier: AGPL-3.0-only

package billing

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/ledger"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const maxPaymentNote = 300

var (
	keyLike = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

	errNoPayment   = connect.NewError(connect.CodeNotFound, "this customer made no such payment")
	errGoneAlready = connect.NewError(connect.CodeFailedPrecondition, "this payment was taken back already")
	errOnline      = connect.NewError(connect.CodeFailedPrecondition, "this was paid through the payment service, which has the money. Give it back there")
	errNotFromBank = connect.NewError(connect.CodeFailedPrecondition, "this payment came from no bank's file: there is no list for it to go back to")
	errNothingOwed = connect.NewError(connect.CodeFailedPrecondition, "nothing is owed for this bill any more")

	methods = map[billingv1.PaymentMethod]ledger.Account{
		billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER: ledger.Bank,
		billingv1.PaymentMethod_PAYMENT_METHOD_CASH:     ledger.Cash,
	}
	movementKinds = map[string]billingv1.MovementKind{
		string(ledger.Issued): billingv1.MovementKind_MOVEMENT_KIND_ISSUED, string(ledger.Credited): billingv1.MovementKind_MOVEMENT_KIND_CREDITED,
		string(ledger.Received): billingv1.MovementKind_MOVEMENT_KIND_RECEIVED, string(ledger.Applied): billingv1.MovementKind_MOVEMENT_KIND_APPLIED,
		string(ledger.Refunded): billingv1.MovementKind_MOVEMENT_KIND_REFUNDED, string(ledger.Off): billingv1.MovementKind_MOVEMENT_KIND_WRITTEN_OFF,
		string(ledger.TakenBack): billingv1.MovementKind_MOVEMENT_KIND_TAKEN_BACK, string(ledger.Opening): billingv1.MovementKind_MOVEMENT_KIND_OPENING,
	}
)

func methodOf(a string) billingv1.PaymentMethod {
	if a == string(ledger.Gateway) {
		return billingv1.PaymentMethod_PAYMENT_METHOD_ONLINE // nobody can say so by hand
	}
	for m, account := range methods {
		if string(account) == a {
			return m
		}
	}
	return billingv1.PaymentMethod_PAYMENT_METHOD_UNSPECIFIED
}

// ReadAccount implements the PaymentService.
func (s *Service) ReadAccount(ctx context.Context, req *billingv1.ReadAccountRequest) (*billingv1.ReadAccountResponse, error) {
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	q, now := s.store.Queries(), s.now()
	if err := form.Open(ctx, q); err != nil {
		return nil, s.fail(ctx, "read an account", err)
	}
	seller, err := accountWith(ctx, q, customer)
	if err != nil {
		return nil, s.fail(ctx, "read who sells", err)
	}
	out, from := &billingv1.ReadAccountResponse{}, auth.FirmsFrom(ctx)
	if !from.Shows(seller) {
		// They buy from somebody else by now. If something is still open here, it is among the others.
		seller = uuid.Nil
	}
	if out.Balances, err = standing(ctx, q, seller, customer, now); err != nil {
		return nil, s.fail(ctx, "read how a customer stands", err)
	}
	others, err := q.OpenWithOthers(ctx, db.OpenWithOthersParams{SellerID: seller, CustomerID: customer})
	if err != nil {
		return nil, s.fail(ctx, "read with whom else something is open", err)
	}
	for _, o := range others {
		if !from.Shows(o.ID) {
			continue
		}
		one := &billingv1.OtherAccount{SellerId: o.ID.String(), SellerName: o.Name}
		if one.Balances, err = standing(ctx, q, o.ID, customer, now); err != nil {
			return nil, s.fail(ctx, "read how a customer stands with another firm", err)
		}
		out.Others = append(out.Others, one)
	}
	moved, err := q.ListMovements(ctx, db.ListMovementsParams{SellerID: &seller, CustomerID: customer})
	if err != nil {
		return nil, s.fail(ctx, "read what moved", err)
	}
	papers, err := q.ListInvoices(ctx, db.ListInvoicesParams{SellerID: &seller, CustomerID: &customer, Now: now, Most: 1000})
	if err != nil {
		return nil, s.fail(ctx, "list bills", err)
	}
	numbers := map[uuid.UUID]string{}
	for _, p := range papers {
		numbers[p.Invoice.ID] = *p.Invoice.Number
	}
	for _, m := range moved {
		one := &billingv1.Movement{
			Id: m.ID.String(), Kind: movementKinds[m.Kind], At: timestamppb.New(m.HappenedAt), Amount: units(m.Amount, m.Currency), Method: methodOf(m.Method), Note: m.Note, By: m.ByName, TakenBack: m.TakenBack, FromBank: m.FromBank,
		}
		if m.InvoiceID != uuid.Nil {
			one.InvoiceId, one.InvoiceNumber = m.InvoiceID.String(), numbers[m.InvoiceID]
		}
		out.Movements = append(out.Movements, one)
	}
	return out, nil
}

// accountWith is the firm whose account with a customer a call is about: the one that it names, or the one from
// which they buy.
func accountWith(ctx context.Context, q *db.Queries, customer uuid.UUID) (uuid.UUID, error) {
	if id, ok := auth.SellerFrom(ctx); ok {
		return id, nil
	}
	return sellers.IDOf(ctx, q, customer)
}

// standing is how a customer stands with a firm, one for each currency that they had something in.
func standing(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, now time.Time) (out []*billingv1.Balance, err error) {
	owed, err := q.OwedByCustomer(ctx, db.OwedByCustomerParams{SellerID: &seller, CustomerID: customer, Now: now})
	if err != nil {
		return nil, err
	}
	credit, err := q.CreditOfCustomer(ctx, db.CreditOfCustomerParams{SellerID: seller, CustomerID: customer})
	if err != nil {
		return nil, err
	}
	byCurrency := map[string]*billingv1.Balance{}
	balance := func(currency string) *billingv1.Balance {
		b := byCurrency[currency]
		if b == nil {
			b = &billingv1.Balance{Owed: units(0, currency), Overdue: units(0, currency), Credit: units(0, currency)}
			byCurrency[currency] = b
			out = append(out, b)
		}
		return b
	}
	for _, o := range owed {
		b := balance(o.Currency)
		b.Owed, b.Overdue = units(o.Owed, o.Currency), units(o.Overdue, o.Currency)
	}
	for _, c := range credit {
		balance(c.Currency).Credit = units(c.Credit, c.Currency)
	}
	return out, nil
}

// came is money that somebody says came or went.
type came struct {
	amount money.Amount
	where  ledger.Account
	at     time.Time
	note   string
	key    string
}

// parseMoney checks it. The key keeps what was sent twice from being there twice.
func parseMoney(in interface {
	GetMethod() billingv1.PaymentMethod
	GetNote() string
	GetKey() string
}, sum money.Amount, on *timestamppb.Timestamp, now time.Time,
) (came, error) {
	out := came{amount: sum, where: methods[in.GetMethod()], at: now, key: in.GetKey()}
	if sum.Units() <= 0 {
		return out, form.Invalid("enter an amount above zero")
	}
	if out.where == "" {
		return out, form.Invalid("say how it was paid")
	}
	if !keyLike.MatchString(out.key) {
		return out, form.Invalid("the request has no key of 8 to 64 letters and digits")
	}
	if on != nil {
		out.at = day(on.AsTime())
		if out.at.After(now.Add(24*time.Hour)) || out.at.Before(now.AddDate(-10, 0, 0)) {
			return out, form.Invalid("enter the day on which the money was there: it is not in the future, and not more than 10 years ago")
		}
	}
	var err error
	out.note, err = form.Line("the note", in.GetNote(), 0, maxPaymentNote)
	return out, err
}

// RecordPayment implements the PaymentService.
func (s *Service) RecordPayment(ctx context.Context, req *billingv1.RecordPaymentRequest) (*billingv1.RecordPaymentResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	sum, err := form.Amount(req.GetAmount())
	if err != nil {
		return nil, err
	}
	now := s.now()
	p, err := parseMoney(req, sum, req.GetReceivedOn(), now)
	if err != nil {
		return nil, err
	}
	var first *uuid.UUID
	if req.GetInvoiceId() != "" {
		id, err := uuid.Parse(req.GetInvoiceId())
		if err != nil {
			return nil, errNoInvoice
		}
		first = &id
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		seller, err := accountWith(ctx, q, customer)
		if err != nil {
			return err
		}
		if err := sellers.Theirs(ctx, q, seller, org); err != nil {
			return err
		}
		all := map[string]string{"customer": org.Name, "amount": p.amount.String(), "method": string(p.where), "on": p.at.Format(time.DateOnly)}
		if first != nil {
			i, err := payable(ctx, q, seller, customer, *first, p.amount.Currency())
			if err != nil {
				return err
			}
			all["number"] = *i.Number
		}
		if p.note != "" {
			all["note"] = p.note
		}
		err = s.receive(ctx, q, seller, customer, p, first, &by.User, now)
		if errors.Is(err, ledger.ErrDone) {
			return nil // it was sent twice
		}
		if err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionPaymentRecorded, "customer", customer, now, all)
	})
	if err != nil {
		return nil, s.fail(ctx, "write a payment down", err)
	}
	return &billingv1.RecordPaymentResponse{}, nil
}

// payable is a bill of a customer's that money in a currency can pay, if a seller got it.
func payable(ctx context.Context, q *db.Queries, seller, customer, id uuid.UUID, currency string) (db.Invoice, error) {
	i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
	if store.IsNotFound(err) || err == nil && (i.Number == nil || i.Kind == kindCreditNote || i.SellerID != seller) {
		return i, errNoInvoice
	}
	if err == nil && i.Currency != currency {
		return i, form.Invalid("the bill %s is in %s", *i.Number, i.Currency)
	}
	return i, err
}

func paymentKey(customer uuid.UUID, key string) string {
	return "payment:" + customer.String() + ":" + key
}

// receive writes down that money came to a seller, and pays bills with it.
func (s *Service) receive(ctx context.Context, q *db.Queries, seller, customer uuid.UUID, p came, first, by *uuid.UUID, now time.Time) error {
	key := paymentKey(customer, p.key)
	if err := ledger.Post(ctx, q, ledger.Movement{
		Key: key, Kind: ledger.Received, Seller: seller, Customer: customer, At: p.at, By: by, Note: p.note,
		Entries: []ledger.Entry{ledger.Debit(p.where, p.amount), {Account: ledger.Credit, Amount: neg(p.amount)}},
	}, now); err != nil {
		return err
	}
	return s.useCredit(ctx, q, seller, customer, p.amount.Currency(), first, key, by, p.at, now)
}

// TakeBackPayment implements the PaymentService.
func (s *Service) TakeBackPayment(ctx context.Context, req *billingv1.TakeBackPaymentRequest) (*billingv1.TakeBackPaymentResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetMovementId(), errNoPayment)
	if err != nil {
		return nil, err
	}
	why, err := form.Line("why the payment is taken back", req.GetWhy(), 1, maxPaymentNote)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		m, err := q.GetMovement(ctx, id)
		if store.IsNotFound(err) || err == nil && (m.CustomerID == nil || *m.CustomerID != customer || m.Kind != string(ledger.Received)) {
			return errNoPayment
		}
		if err != nil {
			return err
		}
		if m.TakenBack {
			return errGoneAlready
		}
		if m.Method == string(ledger.Gateway) {
			return errOnline
		}
		if err := s.takeBack(ctx, q, customer, m, why, &by.User, now); err != nil {
			return err
		}
		if req.GetPutBack() {
			if n, err := q.PutBankEntryBack(ctx, id); err != nil {
				return err
			} else if n == 0 {
				return errNotFromBank
			}
		}
		return by.Record(ctx, q, audit.ActionPaymentTakenBack, "customer", customer, now, map[string]string{"customer": org.Name, "amount": amount(m.Amount, m.Currency).String(), "on": m.HappenedAt.Format(time.DateOnly), "why": why})
	})
	if err != nil {
		return nil, s.fail(ctx, "take a payment back", err)
	}
	return &billingv1.TakeBackPaymentResponse{}, nil
}

// takeBack undoes a payment. What of it is still credit goes first. For the rest, the bills
// that were paid last are open again.
func (s *Service) takeBack(ctx context.Context, q *db.Queries, customer uuid.UUID, m db.GetMovementRow, why string, by *uuid.UUID, now time.Time) error {
	credit, err := creditOf(ctx, q, m.SellerID, customer, m.Currency)
	if err != nil {
		return err
	}
	entries, err := reopens(ctx, q, m.SellerID, customer, uuid.Nil, amount(m.Amount, m.Currency), credit)
	if err != nil {
		return err
	}
	entries = append(entries, ledger.Entry{Account: ledger.Account(m.Method), Amount: amount(-m.Amount, m.Currency)})
	return ledger.Post(ctx, q, ledger.Movement{Key: "undo:" + m.ID.String(), Kind: ledger.TakenBack, Seller: m.SellerID, Customer: customer, At: now, By: by, Note: why, Undoes: &m.ID, Entries: entries}, now)
}

// reopens is what a customer owes a seller again if money of theirs is gone: what of it is still credit
// goes first. For the rest, bills are open again: the one that is named, and then those that
// were paid last.
func reopens(ctx context.Context, q *db.Queries, seller, customer, first uuid.UUID, sum money.Amount, credit int64) ([]ledger.Entry, error) {
	currency := sum.Currency()
	fromCredit := least(max(credit, 0), sum.Units())
	entries := nonzero(ledger.Credit, amount(fromCredit, currency))
	if rest := sum.Units() - fromCredit; rest > 0 {
		paid, err := q.PaidForInvoices(ctx, db.PaidForInvoicesParams{SellerID: seller, CustomerID: customer, Currency: currency})
		if err != nil {
			return nil, err
		}
		slices.SortStableFunc(paid, func(a, b db.PaidForInvoicesRow) int {
			switch {
			case a.InvoiceID == first && b.InvoiceID != first:
				return -1
			case b.InvoiceID == first && a.InvoiceID != first:
				return 1
			}
			return 0
		})
		for _, p := range paid {
			if rest == 0 {
				break
			}
			n := least(rest, p.Paid)
			entries = append(entries, ledger.Entry{Account: ledger.Receivable, Invoice: &p.InvoiceID, Amount: amount(n, currency)})
			rest -= n
		}
		// It was paid out to them since: they owe it, as credit below zero.
		entries = append(entries, nonzero(ledger.Credit, amount(rest, currency))...)
	}
	return entries, nil
}

// RecordRefund implements the PaymentService.
func (s *Service) RecordRefund(ctx context.Context, req *billingv1.RecordRefundRequest) (*billingv1.RecordRefundResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, err := uuid.Parse(req.GetCustomerId())
	if err != nil {
		return nil, errNoCustomer
	}
	sum, err := form.Amount(req.GetAmount())
	if err != nil {
		return nil, err
	}
	now := s.now()
	p, err := parseMoney(req, sum, req.GetPaidOn(), now)
	if err != nil {
		return nil, err
	}
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		seller, err := accountWith(ctx, q, customer)
		if err != nil {
			return err
		}
		if err := sellers.Theirs(ctx, q, seller, org); err != nil {
			return err
		}
		m := ledger.Movement{
			Key: "refund:" + customer.String() + ":" + p.key, Kind: ledger.Refunded, Seller: seller, Customer: customer, At: p.at, By: &by.User, Note: p.note,
			Entries: []ledger.Entry{ledger.Debit(ledger.Credit, p.amount), {Account: p.where, Amount: neg(p.amount)}},
		}
		credit, err := creditOf(ctx, q, seller, customer, p.amount.Currency())
		if err != nil {
			return err
		}
		if err := ledger.Post(ctx, q, m, now); errors.Is(err, ledger.ErrDone) {
			return nil // it was sent twice
		} else if err != nil {
			return err
		}
		if credit < p.amount.Units() {
			return connect.NewError(connect.CodeFailedPrecondition, "they have "+amount(max(credit, 0), p.amount.Currency()).String()+" of credit. To give more back, take a bill back first")
		}
		return by.Record(ctx, q, audit.ActionRefundRecorded, "customer", customer, now, map[string]string{"customer": org.Name, "amount": p.amount.String(), "method": string(p.where), "on": p.at.Format(time.DateOnly)})
	})
	if err != nil {
		return nil, s.fail(ctx, "write a refund down", err)
	}
	return &billingv1.RecordRefundResponse{}, nil
}

// WriteOff implements the PaymentService.
func (s *Service) WriteOff(ctx context.Context, req *billingv1.WriteOffRequest) (*billingv1.WriteOffResponse, error) {
	by, err := form.CallerOf(ctx)
	if err != nil {
		return nil, err
	}
	customer, id, err := ids(req.GetCustomerId(), req.GetInvoiceId(), errNoInvoice)
	if err != nil {
		return nil, err
	}
	why, err := form.Line("why it is given up", req.GetWhy(), 1, maxPaymentNote)
	if err != nil {
		return nil, err
	}
	now := s.now()
	err = s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		org, err := lock(ctx, q, customer)
		if err != nil {
			return err
		}
		i, err := q.LockInvoice(ctx, db.LockInvoiceParams{ID: id, CustomerID: customer})
		if store.IsNotFound(err) || err == nil && i.Number == nil {
			return errNoInvoice
		}
		if err != nil {
			return err
		}
		owed, err := owedFor(ctx, q, id)
		if err != nil {
			return err
		}
		if owed <= 0 {
			return errNothingOwed
		}
		if err := ledger.Post(ctx, q, ledger.Movement{
			// Money that came for it can be taken back, and the rest given up again.
			Key: "off:" + id.String() + ":" + now.Format(time.RFC3339Nano), Kind: ledger.Off, Seller: i.SellerID, Customer: customer, At: now, By: &by.User, Note: why,
			Entries: []ledger.Entry{ledger.Debit(ledger.WrittenOff, amount(owed, i.Currency)), {Account: ledger.Receivable, Invoice: &id, Amount: amount(-owed, i.Currency)}},
		}, now); err != nil {
			return err
		}
		return by.Record(ctx, q, audit.ActionInvoiceWrittenOff, "invoice", id, now, map[string]string{"customer": org.Name, "number": *i.Number, "amount": amount(owed, i.Currency).String(), "why": why})
	})
	if err != nil {
		return nil, s.fail(ctx, "give a bill up", err)
	}
	return &billingv1.WriteOffResponse{}, nil
}
