// SPDX-License-Identifier: AGPL-3.0-only

// Package answers has what a host writes for many at once (ADR-0055): help pages, which show up while
// somebody writes a ticket.
package answers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1/answersv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
)

// Whether a page helped is said ten times at once from one address, and then once in ten minutes.
const (
	saysBurst  = 10
	saysRefill = 10 * time.Minute
)

// Config is what the service needs from others.
type Config struct {
	// PublicURL is the panel's address, for links to pages in answers.
	PublicURL string
	Now       func() time.Time
}

// Service implements the HelpPageService and the HelpEditorService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	usual []usualPage
	says  *auth.Limiter
}

var (
	_ answersv1connect.HelpPageServiceHandler   = (*Service)(nil)
	_ answersv1connect.HelpEditorServiceHandler = (*Service)(nil)
)

// New returns the service, with the pages that Innkeeper brings.
func New(st *store.Store, cfg Config, log *slog.Logger) (*Service, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	usual, err := usualPages()
	if err != nil {
		return nil, err
	}
	return &Service{store: st, cfg: cfg, log: log, usual: usual, says: auth.NewLimiter(saysBurst, saysRefill, cfg.Now)}, nil
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	answersv1connect.RegisterHelpPageServiceHandler(server, s)
	answersv1connect.RegisterHelpEditorServiceHandler(server, s)
}

// Routes are the addresses at which pages have their pictures.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{"GET /store/help-pictures/{id}": http.HandlerFunc(s.servePicture)}
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}
