// SPDX-License-Identifier: AGPL-3.0-only

// Package shop is where people order for themselves (ADR-0051).
package shop

import (
	"context"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/shop/v1/shopv1connect"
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
}

var _ shopv1connect.OrderServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to the API's server.
func (s *Service) Register(server *connect.Server) {
	shopv1connect.RegisterOrderServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}
