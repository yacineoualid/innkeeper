// SPDX-License-Identifier: AGPL-3.0-only

// Package ledger writes down every movement of money (ADR-0047). Each movement has two
// sides or more that are zero together: what a customer owes grows as the income does, and
// falls as the bank's money grows. Nothing in it is ever changed. A mistake is taken back
// by another movement. The database refuses what does not balance, whoever writes it.
package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Account is where money is, or what it is.
type Account string

const (
	// Receivable is what customers owe, for an invoice each.
	Receivable Account = "receivable"
	// Credit is money of customers' that belongs to no invoice yet: the host owes it.
	Credit Account = "credit"
	// Income is what was sold, without tax.
	Income Account = "income"
	// Tax is what the tax offices get.
	Tax Account = "tax"
	// Bank and Cash are where the host's money is.
	Bank Account = "bank"
	Cash Account = "cash"
	// Gateway is money of the host's that a payment service has, and has not paid out.
	Gateway Account = "gateway"
	// Fees are what payment services keep, and Exchange is the difference between the
	// currency in which somebody paid and that in which the service counts.
	Fees     Account = "fees"
	Exchange Account = "exchange"
	// Elsewhere is money at a payment service that has nothing to do with Innkeeper.
	Elsewhere Account = "elsewhere"
	// WrittenOff is what nobody will pay any more.
	WrittenOff Account = "written_off"
	// Opened is the other side of what customers brought along from another billing program.
	Opened Account = "opening"
)

// Kind is what happened.
type Kind string

const (
	Issued    Kind = "issued"
	Credited  Kind = "credited"
	Received  Kind = "received"
	Applied   Kind = "applied"
	Refunded  Kind = "refunded"
	Off       Kind = "written_off"
	TakenBack Kind = "taken_back"
	// Settled is what a payment service did with the host's money: a fee, an exchange, or
	// a payout.
	Settled Kind = "settled"
	// Opening is what a customer owed or had in another billing program, when they came from it.
	Opening Kind = "opening"
)

// Entry is one side of a movement.
type Entry struct {
	Account Account
	// Invoice is for which one something is owed; only Receivable has it.
	Invoice *uuid.UUID
	// Amount is above zero for a debit, and below it for a credit.
	Amount money.Amount
}

// Debit has an account grow that is the host's: what is owed, or the bank.
func Debit(a Account, m money.Amount) Entry { return Entry{Account: a, Amount: m} }

// Movement is something that happened with money.
type Movement struct {
	// Key says what it is about, such as "issue:" and an invoice's ID. Nothing moves twice
	// for a key of a seller's.
	Key  string
	Kind Kind
	// Seller is whose books it is in.
	Seller uuid.UUID
	// Customer is whose account it is on. Empty for none.
	Customer uuid.UUID
	// At is when it happened, and not when it is written down.
	At   time.Time
	By   *uuid.UUID
	Note string
	// Undoes is the movement that this one takes back; nil for none.
	Undoes  *uuid.UUID
	Entries []Entry
}

var (
	// ErrBalance is about sides that are not zero together: a mistake in the program.
	ErrBalance = errors.New("the sides of a movement of money are not zero together")
	// ErrDone says that this happened already. The ledger has it, and nothing was added.
	ErrDone = errors.New("this movement of money is in the ledger already")
)

func (m Movement) check() error {
	if m.Key == "" || m.Kind == "" || m.At.IsZero() {
		return errors.New("a movement of money needs a key, a kind and a time")
	}
	if m.Seller == uuid.Nil {
		return errors.New("a movement of money is in the books of a seller")
	}
	sums := map[string]money.Amount{}
	for _, e := range m.Entries {
		if e.Amount.IsZero() {
			return errors.New("a side of a movement of money is nothing")
		}
		if (e.Account == Receivable) != (e.Invoice != nil) {
			return errors.New("what is owed is owed for an invoice, and nothing else is")
		}
		was, ok := sums[e.Amount.Currency()]
		if !ok {
			sums[e.Amount.Currency()] = e.Amount
			continue
		}
		sum, err := was.Add(e.Amount)
		if err != nil {
			return err
		}
		sums[e.Amount.Currency()] = sum
	}
	if len(m.Entries) < 2 {
		return ErrBalance
	}
	for _, s := range sums {
		if !s.IsZero() {
			return fmt.Errorf("%w: %s is left", ErrBalance, s)
		}
	}
	return nil
}

// Post writes a movement down, in the transaction of q. ErrDone says that it is there
// already, which is no failure: the transaction can go on.
func Post(ctx context.Context, q *db.Queries, m Movement, now time.Time) error {
	if err := m.check(); err != nil {
		return err
	}
	var customer *uuid.UUID
	if m.Customer != uuid.Nil {
		customer = &m.Customer
	}
	id, err := q.InsertMovement(ctx, db.InsertMovementParams{SellerID: m.Seller, Key: m.Key, Kind: string(m.Kind), CustomerID: customer, HappenedAt: m.At, Now: now, By: m.By, Note: m.Note, UndoesID: m.Undoes})
	if store.IsNotFound(err) {
		return ErrDone
	}
	if err != nil {
		return err
	}
	for _, e := range m.Entries {
		if err := q.InsertEntry(ctx, db.InsertEntryParams{
			MovementID: id, Account: string(e.Account), CustomerID: customer, InvoiceID: e.Invoice, Currency: e.Amount.Currency(), Amount: e.Amount.Units(),
		}); err != nil {
			return err
		}
	}
	return nil
}
