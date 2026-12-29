// SPDX-License-Identifier: AGPL-3.0-only

// Package sales is about what the host sells, at which prices and as whom (ADR-0045).
package sales

import (
	"context"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1/salesv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/resellers"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/tax/vies"
)

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Access says who may see what a customer pays.
	Access auth.Access
	// ProjectChanged has a project's server learn of its new limits, once the
	// transaction is done.
	ProjectChanged func(ctx context.Context, tx pgx.Tx, project uuid.UUID) error
	// Tell has a customer's owners get an email; nil for none.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error)
	// PublicURL is the panel's address, for emails.
	PublicURL string
	// Publish has something done once the transaction is.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	// VIES says whether a VAT number of the EU is good.
	VIES *vies.Client
	// Renew has what is due billed now; nil for nothing.
	Renew func()
	// Suspend gives a project a reason to be suspended, or without a text takes the one of this
	// kind away.
	Suspend Suspend
	// Resellers makes whoever has a product with a plan for resellers one of them, and ends that with the
	// product. Nil where nobody can be one.
	Resellers Resellers
	// Brands knows at which brand which firm sells. Nil reads them anew.
	Brands *brands.Book
}

// Resellers is what sales needs of the resellers (ADR-0068, decision 16). The caller holds the customer.
type Resellers interface {
	MaySell(ctx context.Context, q *db.Queries, customer db.Organization) error
	Sell(ctx context.Context, tx pgx.Tx, q *db.Queries, w resellers.Sold, now time.Time) error
	Unsell(ctx context.Context, tx pgx.Tx, q *db.Queries, w resellers.Sold, now time.Time) (int64, error)
}

// Suspend gives a project a reason to be suspended, in a transaction that has its lock, or
// without a text takes the one of this kind away. It reports whether the project stands still,
// or goes on, since then. Its people do not hear of it from there.
type Suspend func(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error)

// Service answers the methods of the contract innkeeper.sales.v1.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	plans *plans.Service
	// numbers are for whoever orders and waits.
	numbers numbers
}

var (
	_ salesv1connect.SellerServiceHandler  = (*Service)(nil)
	_ salesv1connect.ProductServiceHandler = (*Service)(nil)

	_ salesv1connect.SubscriptionServiceHandler = (*Service)(nil)
	_ salesv1connect.TermsServiceHandler        = (*Service)(nil)
	_ salesv1connect.TaxServiceHandler          = (*Service)(nil)
	_ salesv1connect.BuyerServiceHandler        = (*Service)(nil)
	_ salesv1connect.VoucherServiceHandler      = (*Service)(nil)
)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Publish == nil {
		cfg.Publish = func(context.Context, pgx.Tx, jobs.Event) error { return nil }
	}
	if cfg.VIES == nil {
		cfg.VIES = &vies.Client{}
	}
	if cfg.Renew == nil {
		cfg.Renew = func() {}
	}
	if cfg.Access == nil {
		cfg.Access = auth.StaffOnly{}
	}
	if cfg.Brands == nil {
		cfg.Brands = brands.NewBook(st, cfg.PublicURL, log)
	}
	return &Service{store: st, cfg: cfg, log: log, plans: plans.New(st, plans.Config{Now: cfg.Now, ProjectChanged: cfg.ProjectChanged}, log)}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	salesv1connect.RegisterSellerServiceHandler(server, s)
	salesv1connect.RegisterProductServiceHandler(server, s)
	salesv1connect.RegisterSubscriptionServiceHandler(server, s)
	salesv1connect.RegisterTermsServiceHandler(server, s)
	salesv1connect.RegisterTaxServiceHandler(server, s)
	salesv1connect.RegisterBuyerServiceHandler(server, s)
	salesv1connect.RegisterVoucherServiceHandler(server, s)
}

// What requests are read with is shared with internal/billing.
var (
	opened     = form.Opened
	open       = form.Open
	keepOpen   = form.KeepOpen
	invalid    = form.Invalid
	line       = form.Line
	paragraphs = form.Paragraphs
	amountOf   = form.Amount
	message    = form.Message
	callerOf   = form.CallerOf
)

type caller = form.Caller

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action, kind string, id uuid.UUID, now time.Time, details map[string]string) error {
	return by.Record(ctx, q, action, kind, id, now, details)
}

// ListCurrencies implements the SellerService.
func (s *Service) ListCurrencies(context.Context, *salesv1.ListCurrenciesRequest) (*salesv1.ListCurrenciesResponse, error) {
	out := &salesv1.ListCurrenciesResponse{}
	for _, c := range money.Currencies() {
		out.Currencies = append(out.Currencies, &salesv1.Currency{Code: c.Code, Name: c.Name, Decimals: uint32(c.Decimals)}) //nolint:gosec // up to 3
	}
	return out, nil
}
