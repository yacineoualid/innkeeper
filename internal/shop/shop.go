// SPDX-License-Identifier: AGPL-3.0-only

// Package shop is where people order for themselves (ADR-0051).
package shop

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1/shopv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/customers"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/hosting"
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
	Send    func(ctx context.Context, brand uuid.UUID, m mailer.Email) error
	// Emails reports whether Innkeeper can write emails, and HasPlace whether there is a place
	// for backups.
	Emails   func(ctx context.Context, q *db.Queries) (bool, error)
	HasPlace func(ctx context.Context, q *db.Queries) (bool, error)
	// Hosting makes the projects and sites; nil to make none.
	Hosting Hosting
	// Domains registers domains; nil to sell none.
	Domains *domains.Service
	// Ideas finds names for a domain; nil if nobody does.
	Ideas Ideas
	// Brands knows at which address a customer is, and so who sells to them; nil if there is but one.
	Brands *brands.Book
	// Reports says whether anybody can report something at the address; nil for no.
	Reports func(ctx context.Context, q *db.Queries) (bool, error)
	// StatusURL is where the status page is, or empty if there is none; nil says that, too.
	StatusURL func(ctx context.Context, q *db.Queries) (string, error)
}

// Ideas has a language model think of names; *ai.Service does.
type Ideas interface {
	// FindsNames reports whether it does that at the moment.
	FindsNames(ctx context.Context, q *db.Queries) (bool, error)
	// Names returns some for what a site is about, best first, without an ending. They are what the
	// model said, and can be anything.
	Names(ctx context.Context, about, language string, most int) ([]string, error)
}

// Hosting makes what was ordered; *hosting.Service does.
type Hosting interface {
	CheckDomain(ctx context.Context, q *db.Queries, name string) (string, error)
	LeadsHere(ctx context.Context, customer uuid.UUID, domain string) (bool, error)
	DomainProof(ctx context.Context, q *db.Queries, customer uuid.UUID, domain string) (*hostingv1.DomainProof, error)
	MakeOrdered(ctx context.Context, tx pgx.Tx, q *db.Queries, o hosting.Ordered, now time.Time) (hosting.MadeSite, error)
	OrderedState(ctx context.Context, q *db.Queries, site uuid.UUID) (hosting.OrderedState, error)
	RetryOrdered(ctx context.Context, o hosting.OrderedState, now time.Time) error
	SiteAnswers(ctx context.Context, o hosting.OrderedState, address string) (problem string, err error)
	AddOrderedDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, site uuid.UUID, domain string, now time.Time) (leftOut string, err error)
	PrepareForSites(ctx context.Context) (waits string, err error)
}

// Service answers the methods of the contract innkeeper.shop.v1.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	// orders bounds how many come from one address, and codes how many vouchers are tried that
	// do not exist.
	orders, codes *auth.Limiter
	// prices bounds how many prices with a tax of the USA are asked for from one address, and
	// allPrices how many in all: each costs the host something (ADR-0052, decision 8).
	prices, allPrices *auth.Limiter
	// finds bounds how many names are looked for from one address, and allFinds how many in all:
	// each is a question to a registrar, who counts them, too.
	finds, allFinds *auth.Limiter
	// ideas bounds how often names are thought of for one address, and allIdeas how often in a day.
	ideas, allIdeas *auth.Limiter
	// paid wakes who makes the sites.
	paid chan struct{}
	// prepared is when the servers were last asked to get ready for new sites.
	prepared atomic.Int64
}

var (
	_ shopv1connect.OrderServiceHandler = (*Service)(nil)
	_ shopv1connect.AgainServiceHandler = (*Service)(nil)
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
		prices: auth.NewLimiter(30, time.Minute, cfg.Now), allPrices: auth.NewLimiter(500, 3*time.Minute, cfg.Now),
		finds: auth.NewLimiter(30, 5*time.Second, cfg.Now), allFinds: auth.NewLimiter(200, 500*time.Millisecond, cfg.Now),
		ideas: auth.NewLimiter(5, 12*time.Minute, cfg.Now), allIdeas: auth.NewLimiter(100, 24*time.Hour/200, cfg.Now),
		paid: make(chan struct{}, 1),
	}
}

// Register adds the service to the API's server.
func (s *Service) Register(server *connect.Server) {
	shopv1connect.RegisterOrderServiceHandler(server, s)
	shopv1connect.RegisterAgainServiceHandler(server, s)
	shopv1connect.RegisterShopServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}
