// SPDX-License-Identifier: AGPL-3.0-only

// Package billing writes bills and credit notes, and keeps customers' accounts (ADR-0047).
// What moves goes through internal/ledger. Whoever changes a customer's account holds the
// customer's row until the transaction ends, so that two payments at once, or a payment and
// a credit note, come one after the other.
package billing

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1/billingv1connect"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/pay"
	resell "github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax/ecb"
)

// Resellers is what billing needs of the resellers (ADR-0068). The caller holds the customer that they are.
type Resellers interface {
	// StopFor stops a reseller, or without a reason lets them go on.
	StopFor(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID, stop resell.Stop, reason string, now time.Time) error
	// SuspendBelow suspends what their customers have, until nothing stops them any more.
	SuspendBelow(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID, reason string, now time.Time) error
}

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Sales takes from a customer what ended.
	Sales *sales.Service
	// Suspend stops projects for which nobody pays, and lets them go on. Nil for never.
	Suspend sales.Suspend
	// Resellers stops those who do not pay for being one, and lets them go on. Nil where nobody can be one.
	Resellers Resellers
	// HasPlace reports whether there is a place for backups, and Remove has a project backed up a
	// last time, and then removed. The caller holds its lock. Nil for never.
	HasPlace func(ctx context.Context, q *db.Queries) (bool, error)
	Remove   func(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, now time.Time) error
	// Rates asks for the rates of exchange; nil means the European Central Bank itself.
	Rates *ecb.Client
	// Keyring seals the keys of payment services, and StripeURL is where Stripe is asked, for
	// tests; empty is Stripe itself.
	Keyring   *secrets.Keyring
	StripeURL string
	// Emails reports whether there is a relay, and Send sends an email, for a job: its error
	// ends the job if trying again cannot help. Nil for no emails at all.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	Send   func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	// Tell has an email sent to those of the staff who do the billing. Nil for none.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error)
	// TellReseller is that for a reseller who sells here: it goes to their owners. Nil for none.
	TellReseller func(ctx context.Context, tx pgx.Tx, q *db.Queries, reseller uuid.UUID, subject, text string) (bool, error)
	// TellCustomer has an email sent to a customer's owners. Nil for none.
	TellCustomer func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error)
	// Foot is what is around the page for paying, at the address at which it is asked for; nil for nothing.
	Foot func(ctx context.Context, q *db.Queries, language string) (*salesv1.Foot, error)
	// Publish adds a job to a transaction.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	// PublicURL is the panel's address, for the links in emails.
	PublicURL string
	// Brands are the names under which the host is known, each with an address.
	Brands *brands.Book
	// Ordered sees to a payment for an order of the shop, and reports whether it is for one that
	// is no bill yet. Nil for no shop.
	Ordered func(ctx context.Context, payment pay.Payment) (bool, error)
	// OrderWarned hears that a bank says that somebody else paid for an order, and reports whether
	// it is one that waits for the staff. Nil for no shop.
	OrderWarned func(ctx context.Context, payment pay.Payment) (bool, error)
	// RefundFailed hears of money that goes back and that a bank did not take, if it is not in the
	// books. ref is what GiveBackOrder got as its key.
	RefundFailed func(ctx context.Context, ref uuid.UUID, problem string) error
}

// Service answers the methods of the contract innkeeper.billing.v1.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	// wake has what is due billed at once.
	wake chan struct{}
	// cancelled has what came in on the public page looked at. Cancels bounds what comes in,
	// and strangers, with one key for all, the emails to addresses that nobody here knows.
	cancelled chan struct{}
	cancels   *auth.Limiter
	strangers *auth.Limiter
	// pause waits before a payment service is asked once more; nil as long as it takes.
	pause func(ctx context.Context, d time.Duration) error
	// rates says when the rates of exchange were read last.
	rates struct {
		sync.Mutex
		at time.Time
	}
}

var (
	_ billingv1connect.InvoiceServiceHandler         = (*Service)(nil)
	_ billingv1connect.PaymentServiceHandler         = (*Service)(nil)
	_ billingv1connect.BankServiceHandler            = (*Service)(nil)
	_ billingv1connect.BooksServiceHandler           = (*Service)(nil)
	_ billingv1connect.NumbersServiceHandler         = (*Service)(nil)
	_ billingv1connect.GatewayServiceHandler         = (*Service)(nil)
	_ billingv1connect.PayServiceHandler             = (*Service)(nil)
	_ billingv1connect.RenewalServiceHandler         = (*Service)(nil)
	_ billingv1connect.WayServiceHandler             = (*Service)(nil)
	_ billingv1connect.LateServiceHandler            = (*Service)(nil)
	_ billingv1connect.FraudServiceHandler           = (*Service)(nil)
	_ billingv1connect.EndingServiceHandler          = (*Service)(nil)
	_ billingv1connect.ChangeServiceHandler          = (*Service)(nil)
	_ billingv1connect.PriceChangeServiceHandler     = (*Service)(nil)
	_ billingv1connect.CancellationServiceHandler    = (*Service)(nil)
	_ billingv1connect.WithdrawalServiceHandler      = (*Service)(nil)
	_ billingv1connect.BillingSettingsServiceHandler = (*Service)(nil)
)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Brands == nil {
		cfg.Brands = brands.NewBook(st, cfg.PublicURL, log)
	}
	if cfg.Rates == nil {
		cfg.Rates = &ecb.Client{}
	}
	if cfg.Emails == nil {
		cfg.Emails = func(context.Context, *db.Queries) (bool, error) { return false, nil }
	}
	if cfg.Tell == nil {
		cfg.Tell = func(context.Context, pgx.Tx, *db.Queries, string, string) (bool, error) { return false, nil }
	}
	return &Service{
		store: st, cfg: cfg, log: log, wake: make(chan struct{}, 1), cancelled: make(chan struct{}, 1),
		cancels: auth.NewLimiter(cancelBurst, cancelRefill, cfg.Now), strangers: auth.NewLimiter(strangersBurst, strangersRefill, cfg.Now),
	}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	billingv1connect.RegisterInvoiceServiceHandler(server, s)
	billingv1connect.RegisterPaymentServiceHandler(server, s)
	billingv1connect.RegisterBankServiceHandler(server, s)
	billingv1connect.RegisterBooksServiceHandler(server, s)
	billingv1connect.RegisterNumbersServiceHandler(server, s)
	billingv1connect.RegisterGatewayServiceHandler(server, s)
	billingv1connect.RegisterPayServiceHandler(server, s)
	billingv1connect.RegisterRenewalServiceHandler(server, s)
	billingv1connect.RegisterAheadServiceHandler(server, s)
	billingv1connect.RegisterWayServiceHandler(server, s)
	billingv1connect.RegisterLateServiceHandler(server, s)
	billingv1connect.RegisterFraudServiceHandler(server, s)
	billingv1connect.RegisterEndingServiceHandler(server, s)
	billingv1connect.RegisterChangeServiceHandler(server, s)
	billingv1connect.RegisterPriceChangeServiceHandler(server, s)
	billingv1connect.RegisterCancellationServiceHandler(server, s)
	billingv1connect.RegisterWithdrawalServiceHandler(server, s)
	billingv1connect.RegisterBillingSettingsServiceHandler(server, s)
}

var (
	errNoCustomer = connect.NewError(connect.CodeNotFound, "no customer has this ID")
	errNoInvoice  = connect.NewError(connect.CodeNotFound, "this customer has no such bill")
)

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}

// now is the time as the database keeps it.
func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

// lock holds a customer for whoever changes their account.
func lock(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Organization, error) {
	if err := form.KeepOpen(ctx, q); err != nil {
		return db.Organization{}, err
	}
	c, err := q.LockCustomer(ctx, id)
	if store.IsNotFound(err) {
		return c, errNoCustomer
	}
	return c, err
}

// ids reads the IDs of a customer and of something of theirs.
func ids(customer, part string, none error) (uuid.UUID, uuid.UUID, error) {
	c, err := uuid.Parse(customer)
	if err != nil {
		return c, c, errNoCustomer
	}
	p, err := uuid.Parse(part)
	if err != nil {
		return c, p, none
	}
	return c, p, nil
}

func units(n int64, currency string) *salesv1.Money { return form.Message(n, currency) }

// amount is one that the database has, whose currency is good.
func amount(n int64, currency string) money.Amount {
	a, err := money.New(n, currency)
	if err != nil {
		panic(err) // the database has currencies that were checked
	}
	return a
}

func neg(a money.Amount) money.Amount { return amount(-a.Units(), a.Currency()) }

func least(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// day is the day of a time, at midnight in UTC.
func day(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
