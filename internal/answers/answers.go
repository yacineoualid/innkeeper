// SPDX-License-Identifier: AGPL-3.0-only

// Package answers has what a host writes for many at once (ADR-0055): help pages, which show up while
// somebody writes a ticket, news, and the status page.
package answers

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/answers/v1/answersv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whether a page helped is said ten times at once from one address, and then once in ten minutes.
const (
	saysBurst  = 10
	saysRefill = 10 * time.Minute
)

// Config is what the service needs from others.
type Config struct {
	// Brands say in which colour the status page is; without them it is in ours.
	Brands *brands.Book
	// PublicURL is the panel's address, for links to pages in answers.
	PublicURL string
	// Host is who hosts a customer, and the customer's language. Without a customer it is the host's own.
	Host func(ctx context.Context, q *db.Queries, customer uuid.UUID) (suspend.Host, error)
	// Emails says whether there is a relay for emails.
	Emails func(ctx context.Context, q *db.Queries) (bool, error)
	// Tell writes to a customer's owners.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error)
	// Zone is the host's time zone, for times in letters.
	Zone func(ctx context.Context, q *db.Queries) (*time.Location, error)
	Now  func() time.Time
	// TellStaff writes to those of the staff who hear about servers.
	TellStaff func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error)
	// Publish announces that the status page has another address.
	Publish func(ctx context.Context, tx pgx.Tx, e jobs.Event) error
	// Keyring seals the key of the bucket in which the status page is, too.
	Keyring *secrets.Keyring
	// HTTP asks that bucket; nil is the usual one.
	HTTP *http.Client
	// Started is when this machine started; nil asks the system.
	Started func() time.Time
}

// Service implements the services of help pages, of news and of the status page.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	usual []usualPage
	says  *auth.Limiter
	// due says that news has to go out by email, perhaps now.
	due chan struct{}
	// planned says that customers may have to hear of work now.
	planned chan struct{}
	// served is the page on the panel's address.
	served servedStatus
	// changed says that the page in the bucket is to be written anew.
	changed chan struct{}
	// placing has one at a time write there, and placedAt is when somebody last did.
	placing  sync.Mutex
	placedAt time.Time
}

var (
	_ answersv1connect.HelpPageServiceHandler     = (*Service)(nil)
	_ answersv1connect.HelpEditorServiceHandler   = (*Service)(nil)
	_ answersv1connect.NewsServiceHandler         = (*Service)(nil)
	_ answersv1connect.NewsEditorServiceHandler   = (*Service)(nil)
	_ answersv1connect.StatusServiceHandler       = (*Service)(nil)
	_ answersv1connect.StatusEditorServiceHandler = (*Service)(nil)
)

// New returns the service, with the pages that Innkeeper brings.
func New(st *store.Store, cfg Config, log *slog.Logger) (*Service, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Started == nil {
		cfg.Started = startedAt
	}
	c := http.Client{}
	if cfg.HTTP != nil {
		c = *cfg.HTTP
	}
	// Whoever is led elsewhere has the wrong address.
	c.Timeout, c.CheckRedirect = placeTime, func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cfg.HTTP = &c
	usual, err := usualPages()
	if err != nil {
		return nil, err
	}
	return &Service{store: st, cfg: cfg, log: log, usual: usual, says: auth.NewLimiter(saysBurst, saysRefill, cfg.Now), due: make(chan struct{}, 1), planned: make(chan struct{}, 1), changed: make(chan struct{}, 1)}, nil
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	answersv1connect.RegisterHelpPageServiceHandler(server, s)
	answersv1connect.RegisterHelpEditorServiceHandler(server, s)
	answersv1connect.RegisterNewsServiceHandler(server, s)
	answersv1connect.RegisterNewsEditorServiceHandler(server, s)
	answersv1connect.RegisterStatusServiceHandler(server, s)
	answersv1connect.RegisterStatusEditorServiceHandler(server, s)
}

// Routes are the addresses at which pages have their pictures, the news for other programs, and the
// status page.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"GET /store/help-pictures/{id}": http.HandlerFunc(s.servePicture),
		"GET /store/news.xml":           http.HandlerFunc(s.serveFeed),
		"GET /status":                   http.RedirectHandler(statusPath, http.StatusMovedPermanently),
		"GET /status/{file...}":         http.HandlerFunc(s.serveStatus),
	}
}

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}
