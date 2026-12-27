// SPDX-License-Identifier: AGPL-3.0-only

// Package pay says what a payment service does for Innkeeper (ADR-0049): it takes money from
// a customer and pays it out to the host. Innkeeper keeps the bills and the books itself.
//
// Two rules hold for whoever writes another service:
//
//   - Money moves in two steps. Begin makes a payment that does nothing, and Innkeeper writes
//     its name down before anybody pays it. After a lost answer, it can look at that payment,
//     and never begins a second one for the same thing.
//   - What a service calls or sends by itself is no proof of anything. Innkeeper always asks
//     for the payment again, and books only what fits what it wrote down.
package pay

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/money"
)

var (
	// ErrLater means that nobody can say now, or that the service has too much to do. What
	// was asked for may have happened all the same.
	ErrLater = errors.New("the payment service does not answer now")
	// ErrKey means that the key is not good, or not any more.
	ErrKey = errors.New("the payment service does not take the key")
	// ErrRight means that the key is good, and may not do this.
	ErrRight = errors.New("the key has no right to this")
	// ErrGone means that the service does not have what was asked for.
	ErrGone = errors.New("the payment service does not know this")
	// ErrAmount means that the service does not take so little, or not this currency.
	ErrAmount = errors.New("the payment service does not take this sum")
)

// Service is an account with a payment service.
type Service interface {
	// Account checks the key, and says whose it is.
	Account(ctx context.Context) (Account, error)

	// Begin makes a payment that does nothing until somebody pays it in the browser. For the
	// same attempt it is the same one, for a day at least.
	Begin(ctx context.Context, o Order) (Payment, error)
	// Look returns a payment as it is now.
	Look(ctx context.Context, id string) (Payment, error)
	// Cancel ends a payment that nobody paid, and returns what it is then: somebody may have
	// been faster.
	Cancel(ctx context.Context, id string) (Payment, error)
	// News returns the names of payments about which something is new, the oldest first, and
	// what to ask with the next time. With an empty last, that is the newest one alone.
	// ErrGone if last is too long ago: then begin anew, and look at all that is not finished.
	News(ctx context.Context, last string) (payments []string, next string, err error)

	// Checkout is what the browser of whoever pays needs for the fields of the service.
	Checkout(a money.Amount) (Checkout, error)
}

// Account is one with a payment service.
type Account struct {
	ID string
	// Name is what the host sees there, and Country where the account is.
	Name, Country string
	// Real says that real money moves with this key.
	Real bool
	// Missing are the rights that the key lacks, by their names.
	Missing []string
}

// Right is one that a key needs.
type Right struct {
	// Name is the service's word for it, and Why what Innkeeper does with it.
	Name, Why string
	// Write says that it changes things, and does not read them alone.
	Write bool
	// Optional is a right for something that not every host uses.
	Optional bool
}

// Checkout is what a browser needs to show the fields of a service.
type Checkout struct {
	// Service is its name, and Script where its program is.
	Service, Script string
	// Key is the one that everybody may have.
	Key string
	// Amount and Currency are the sum as the service counts and names it.
	Amount   int64
	Currency string
}

// Sources are the addresses that the browser may use on the page for paying, besides ours, as
// a Content-Security-Policy has them.
type Sources struct {
	Scripts, Frames, Calls, Images []string
}

// Ref says which of Innkeeper's things a payment is for. It goes with the payment, so that
// Innkeeper finds what an older copy of its database does not have.
type Ref struct {
	Attempt, Invoice, Customer uuid.UUID
}

// Order is a payment to begin.
type Order struct {
	Ref
	Amount money.Amount
	// Number is that of the bill, which the customer finds on the bank's statement.
	Number string
}

// State is how far a payment is.
type State string

const (
	// Open: nobody has paid it yet, or a try was refused and another one can follow.
	Open State = "open"
	// Asked: the bank wants to see the customer.
	Asked State = "asked"
	// Moving: it is on its way. That takes days with some ways to pay.
	Moving State = "moving"
	// Paid: the money is there.
	Paid State = "paid"
	// Cancelled: it is over, and nothing was paid.
	Cancelled State = "cancelled"
)

// Payment is one, as the service has it now.
type Payment struct {
	ID    string
	State State
	// Ref is what Begin said, as far as the service still has it.
	Ref Ref
	// Amount is what was asked for, and Received what came. They are no money if the service
	// has them in a currency that Innkeeper does not know.
	Amount, Received money.Amount
	// Real says that it is real money.
	Real bool
	// ForBrowser is what the customer's browser needs to pay it. It is of no use for
	// anything else.
	ForBrowser string
	// Way is with what it was paid, or tried last. Nil if nobody tried.
	Way *Way
	// Refusal is why the last try failed; nil if none did.
	Refusal *Refusal
	// At is when it was paid.
	At time.Time
}

// Way is a way to pay, such as a card. Only the service has its number.
type Way struct {
	ID string
	// Kind is the service's word, such as "card" or "sepa_debit".
	Kind string
	// Brand is a card's, such as "visa", and Last4 the last digits of it or of an account.
	Brand, Last4 string
}

// Next is what helps after a refusal.
type Next string

const (
	// Again: another try on another day can work, such as when there was no money.
	Again Next = "again"
	// Another: this way to pay does not work any more. Trying it again costs a fee, and
	// helps nobody.
	Another Next = "another"
	// See: the bank wants to see the customer.
	See Next = "see"
)

// Refusal is why somebody's bank did not pay.
type Refusal struct {
	// Code is the service's word for it, such as "insufficient_funds", and Text what it
	// says of it in English.
	Code, Text string
	Next       Next
}
