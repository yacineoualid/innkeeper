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

	// Begin makes a payment that does nothing until somebody pays it in the browser, or until
	// Take does. For the same attempt it is the same one, for a day at least.
	Begin(ctx context.Context, o Order) (Payment, error)
	// Change says of a payment that nobody made yet for whom it is, and whether the way to
	// pay is to be kept.
	Change(ctx context.Context, id, payer string, keep bool) (Payment, error)
	// Take makes a payment with a way that was kept, while the customer is not there. What
	// the bank refuses is no error: the payment says it. For the same attempt, it happens once,
	// also after a lost answer; after a day, look first.
	Take(ctx context.Context, id, way string, attempt uuid.UUID) (Payment, error)
	// Look returns a payment as it is now.
	Look(ctx context.Context, id string) (Payment, error)
	// Refusals is how many tries to pay it were refused, up to a hundred.
	Refusals(ctx context.Context, id string) (int, error)
	// Cancel ends a payment that nobody paid, and returns what it is then: somebody may have
	// been faster.
	Cancel(ctx context.Context, id string) (Payment, error)
	// News returns about what something is new, the oldest first, and what to ask with the
	// next time. With an empty last, that is the newest one alone. ErrGone if last is too long
	// ago: then begin anew, and look at all that is not finished.
	News(ctx context.Context, last string) (news []News, next string, err error)

	// Since goes through all payments that Innkeeper made from a time on, the newest first, as
	// far as they are paid or on their way.
	Since(ctx context.Context, from time.Time, do func(Payment) error) error

	// Announce tells the service on which host the page for paying is, as some ways to pay are
	// only shown on hosts that it knows. It returns those that it does not show there, each
	// with why.
	Announce(ctx context.Context, host string) ([]string, error)

	// GiveBack gives money back to where a payment came from, or a part of it. For the same ID
	// it happens once, for a day at least; after that, FindRefund says whether it did. An error
	// that is none of ErrLater, ErrKey and ErrRight says that the service does not do it.
	GiveBack(ctx context.Context, id uuid.UUID, payment string, a money.Amount) (Refund, error)
	// FindRefund returns what GiveBack did for an ID, or ErrGone.
	FindRefund(ctx context.Context, id uuid.UUID, payment string) (Refund, error)
	LookRefund(ctx context.Context, id string) (Refund, error)
	LookDispute(ctx context.Context, id string) (Dispute, error)
	LookWarning(ctx context.Context, id string) (Warning, error)
	LookPayout(ctx context.Context, id string) (Payout, error)

	// Statement returns what moved on the host's account there, the oldest first, and what to
	// ask with the next time. With an empty last, it begins at a time.
	Statement(ctx context.Context, last string, since time.Time) (entries []Entry, next string, err error)
	// PartsOf returns the names of the entries that a payout is made of. ErrLater if the
	// service does not know yet, or never will.
	PartsOf(ctx context.Context, payout string) ([]Entry, error)
	// Balance is all that the service has of the host's, by currency, also what it does not
	// pay out yet.
	Balance(ctx context.Context) ([]money.Amount, error)

	// Payer makes an entry for a customer, for whom a way to pay can be kept, and returns its
	// name. For the same customer it is the same one, for a day at least.
	Payer(ctx context.Context, c Customer) (string, error)
	// ForgetPayer has the service forget a customer, with all that is kept for them. That it
	// does not know them is no error.
	ForgetPayer(ctx context.Context, payer string) error
	// Keep begins to keep a way to pay without a payment, and LookKept returns what came of
	// it. once is a name for the try.
	Keep(ctx context.Context, payer, once string) (Kept, error)
	LookKept(ctx context.Context, id string) (Kept, error)
	// WaysOf returns the cards that are kept for a customer, the newest first. ErrGone if the service does not know them.
	WaysOf(ctx context.Context, payer string) ([]Way, error)
	// LookWay returns a way that is kept, such as after the bank sent a new card. ErrGone if it
	// is not kept any more.
	LookWay(ctx context.Context, id string) (Way, error)
	// Forget has the service forget a way to pay. That it does not know it is no error.
	Forget(ctx context.Context, way string) error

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
	// Payer is the customer's entry there, from Payer. Empty for none: then nothing can be
	// kept, and nothing that was kept can be used. Keep has the way to pay kept.
	Payer string
	Keep  bool
}

// Customer is what a service hears of one: no name and no address, unless they enter it
// there.
type Customer struct {
	ID    uuid.UUID
	Email string
}

// Topic is what something new is about.
type Topic string

const (
	// AboutPayment is a payment, and AboutWay a way to pay that is kept.
	AboutPayment Topic = "payment"
	AboutWay     Topic = "way"
	// AboutRefund, AboutDispute and AboutPayout are about those.
	AboutRefund  Topic = "refund"
	AboutDispute Topic = "dispute"
	AboutPayout  Topic = "payout"
	// AboutWarning is about a bank that says that somebody else paid with a card.
	AboutWarning Topic = "warning"
)

// News says that something is new about a thing, by the service's name for it. What is new
// about it, only a look at it can say.
type News struct {
	About Topic
	ID    string
	// Ours says that Innkeeper made the payment, this one or another one with the same account.
	Ours bool
}

// Kept is a way to pay that somebody is about to have kept.
type Kept struct {
	ID         string
	ForBrowser string
	// Way is the one that is kept. Nil as long as it is not.
	Way *Way
	// Refusal is why the last try failed; nil if none did.
	Refusal *Refusal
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
	// Kept is the way that is kept now because of this payment. With some, it is another one
	// than that with which they paid: an iDEAL payment leaves a SEPA debit. Nil for none.
	Kept *Way
	// Refusal is why the last try failed; nil if none did.
	Refusal *Refusal
	// At is when it was paid.
	At time.Time
	// Money is the name of its money on the statement. Empty as long as there is none.
	Money string
	// Number is that of the bill, as Begin said it, and Began when the service heard of it.
	Number string
	Began  time.Time
	// GivenBack says that some of it went back already.
	GivenBack bool
	// Seen is what the service and the bank think of it, once it is paid or on its way.
	Seen Seen
}

// Seen is what is known of a payment beside that it was made.
type Seen struct {
	// Risky says that the service takes it for more dangerous than usual.
	Risky bool
	// Card is the service's name for the card, the same each time, and Country where its bank is,
	// such as "DE". Prepaid says that there is no account behind it. All are empty without a card.
	Card, Country string
	Prepaid       bool
	// WrongCode and WrongPostcode say that the bank has others for this card than were entered.
	WrongCode, WrongPostcode bool
}

// Refund is money that is given back.
type Refund struct {
	ID string
	// Ref is what GiveBack said, or nothing if somebody did it at the service.
	Ref     uuid.UUID
	Payment string
	Amount  money.Amount
	// Failed says that the money came back to the host, and Problem why.
	Failed  bool
	Problem string
	At      time.Time
}

// DisputeState is how far it is that somebody takes a payment back through their bank.
type DisputeState string

const (
	// DisputeAsked: the bank only asks, and has taken nothing.
	DisputeAsked DisputeState = "asked"
	// DisputeOpen: the bank took the money, and the host can answer.
	DisputeOpen DisputeState = "open"
	// DisputeWaiting: the host has answered.
	DisputeWaiting DisputeState = "waiting"
	// DisputeWon and DisputeLost: it is over.
	DisputeWon  DisputeState = "won"
	DisputeLost DisputeState = "lost"
)

// Dispute is a payment that somebody takes back through their bank.
type Dispute struct {
	ID, Payment string
	Amount      money.Amount
	State       DisputeState
	// Taken says that the bank took the money, and Returned that it gave it back.
	Taken, Returned bool
	// Reason is the service's word, and Fraud says that the bank means that somebody else paid.
	Reason string
	Fraud  bool
	// AnswerBy is the last moment to answer. Zero for none.
	AnswerBy time.Time
	At       time.Time
}

// Warning is that a bank says of a payment that the owner of the card did not make it. Often it
// comes before a dispute, and a payment that went back in full by then gets none.
type Warning struct {
	ID, Payment string
	// Reason is the service's word.
	Reason string
	At     time.Time
}

// Payout is what the service sends to the host's bank, or takes from there, below zero.
type Payout struct {
	ID     string
	Amount money.Amount
	// Arrives is the day on which it should be there.
	Arrives time.Time
	Failed  bool
}

// Taxes is a payment service that knows the taxes of the USA. Not every one does.
type Taxes interface {
	// TaxStates returns the states in which the host is registered there. ErrNotReady if the
	// host has not finished setting it up.
	TaxStates(ctx context.Context) ([]string, error)
	// Tax says what the tax on a sale is, and changes nothing. ErrAddress if it does not know
	// the place.
	Tax(ctx context.Context, s Sale) (TaxAnswer, error)
	// TellSale tells it that a sale happened as it worked it out. The reference is one of its own
	// for each sale. It returns its name for the sale, and those of its parts by theirs.
	TellSale(ctx context.Context, calculation, reference string, at time.Time) (sale string, parts map[string]string, err error)
	// TellCredit tells it that something of a sale was taken back.
	TellCredit(ctx context.Context, sale, reference string, back []TaxBack) (string, error)
}

var (
	// ErrNotReady means that the host has to do something at the service first.
	ErrNotReady = errors.New("the payment service is not set up for this yet")
	// ErrAddress means that the service does not know the buyer's place.
	ErrAddress = errors.New("the payment service does not know this address")
	// ErrTold means that the service has a sale with this reference already.
	ErrTold = errors.New("the payment service has a sale with this reference already")
)

// Sale is what the tax is asked for, all of it in one currency.
type Sale struct {
	Currency string
	// Lines are those of the address before the city.
	Lines                  []string
	City, Region, Postcode string
	// Exempt says that the buyer pays no tax there, such as for what they sell on.
	Exempt bool
	Parts  []SalePart
}

// SalePart is a part of a sale that is taxed in one way.
type SalePart struct {
	Name string
	Net  money.Amount
	// ByHand says that people did it, and not a program.
	ByHand bool
}

// TaxAnswer is what the tax on a sale is.
type TaxAnswer struct {
	// Calculation is the service's name for it.
	Calculation string
	Parts       map[string]PartTax
}

// PartTax is the tax on a part of a sale, and what it is made of.
type PartTax struct {
	Tax    money.Amount
	Places []PlaceTax
}

// PlaceTax is the tax of a state, a county or a city.
type PlaceTax struct {
	Place string
	// Rate is in percent, with as many digits as it needs, such as "6.875".
	Rate string
	// On is how much of the part is taxed.
	On, Tax money.Amount
}

// TaxBack is how much of a part of a sale was taken back, both above zero.
type TaxBack struct {
	// Part is the service's name for it, and Name that of the credit note.
	Part, Name string
	Net, Tax   money.Amount
}

// EntryKind is what an entry of the statement is.
type EntryKind string

const (
	EntryPayment       EntryKind = "payment"
	EntryPaymentFailed EntryKind = "payment_failed"
	EntryRefund        EntryKind = "refund"
	EntryRefundFailed  EntryKind = "refund_failed"
	EntryDispute       EntryKind = "dispute"
	EntryDisputeWon    EntryKind = "dispute_won"
	EntryPayout        EntryKind = "payout"
	EntryPayoutFailed  EntryKind = "payout_failed"
	EntryFee           EntryKind = "fee"
	EntryOther         EntryKind = "other"
)

// Entry is something that moved on the host's account at the service.
type Entry struct {
	ID   string
	Kind EntryKind
	// Amount is above zero for what came, and Fee what the service kept of it. Both are in
	// the currency of the account, which may be another one than that of the payment.
	Amount, Fee money.Amount
	// Source is what it is about, by the service's name.
	Source string
	At     time.Time
}

// Way is a way to pay, such as a card. Only the service has its number.
type Way struct {
	ID string
	// Kind is the service's word, such as "card" or "sepa_debit".
	Kind string
	// Brand is a card's, such as "visa", and Last4 the last digits of it or of an account.
	Brand, Last4 string
	// Month and Year are when a card ends; 0 for what does not.
	Month, Year int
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
