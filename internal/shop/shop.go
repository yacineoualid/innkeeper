// SPDX-License-Identifier: AGPL-3.0-only

// Package shop is where people order for themselves (ADR-0051).
package shop

import (
	"context"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1/shopv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Config is what the shop needs of others.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// PublicURL is the panel's address.
	PublicURL string
	Sales     *sales.Service
	Billing   *billing.Service
	Customers *customers.Service
	// Publish adds a job to a transaction, and Send sends an email.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	Send    func(ctx context.Context, m mailer.Email) error
	// Emails reports whether Innkeeper can write emails, and HasPlace whether there is a place
	// for backups.
	Emails   func(ctx context.Context, q *db.Queries) (bool, error)
	HasPlace func(ctx context.Context, q *db.Queries) (bool, error)
}

// Service answers the methods of the contract innkeeper.shop.v1.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	// orders bounds how many come from one address, and codes how many vouchers are tried that
	// do not exist.
	orders, codes *auth.Limiter
}

var (
	_ shopv1connect.OrderServiceHandler = (*Service)(nil)
	_ shopv1connect.ShopServiceHandler  = (*Service)(nil)
)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{
		store: st, cfg: cfg, log: log,
		orders: auth.NewLimiter(10, 3*time.Minute, cfg.Now), codes: auth.NewLimiter(10, 6*time.Minute, cfg.Now),
	}
}

// Register adds the service to the API's server.
func (s *Service) Register(server *connect.Server) {
	shopv1connect.RegisterOrderServiceHandler(server, s)
	shopv1connect.RegisterShopServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}
