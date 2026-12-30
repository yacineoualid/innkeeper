// SPDX-License-Identifier: AGPL-3.0-only

// Package domains sells domains to the host's customers (ADR-0053). They are registered with
// a registrar, on the host's account there, and Innkeeper keeps whose they are, until when
// they are paid, and where they lead.
package domains

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1/domainv1connect"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// checkEvery is how often Innkeeper looks at the accounts with registrars, and checkFirst
	// how long after a start.
	checkEvery, checkFirst = time.Hour, time.Minute
	// lookAfter is how old what a registrar said of its prices gets, before it is asked again.
	lookAfter = 20 * time.Hour
)

// Config configures the service.
type Config struct {
	// Keyring seals what is needed to sign in at registrars.
	Keyring *secrets.Keyring
	// OpenproviderURL and OpenSRSURL are where to ask instead of the registrars, for tests.
	OpenproviderURL, OpenSRSURL string
	// PublicURL is the panel's address, for links.
	PublicURL string
	// InCurrency says what an amount is in another currency today; *billing.Service does.
	InCurrency func(ctx context.Context, a money.Amount, currency string) (money.Amount, error)
	// Hosting makes the DNS of a domain and gives it to a site; nil for none.
	Hosting Hosting
	// TakeBack ends a contract that cannot be kept, SendBack sends its money back once that is
	// written down, EndContract ends that of a domain that is not here any more: in is a day of
	// the last year for which they pay. ToCustomer writes to a customer, and LanguageOf says in which
	// language.
	// *billing.Service does all of it.
	TakeBack    func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer, subscription uuid.UUID, reason func(language string) string) (*billing.Unmade, error)
	SendBack    func(ctx context.Context, id uuid.UUID) error
	EndContract func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer, subscription uuid.UUID, in time.Time, reason func(language string) string) error
	ToCustomer  func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, subject, text string) (bool, error)
	LanguageOf  func(ctx context.Context, q *db.Queries, customer uuid.UUID) (string, error)
	// StartGiven gives a customer the contract for a domain that is there; *sales.Service does it.
	StartGiven func(ctx context.Context, q *db.Queries, by form.Caller, g sales.Given, now time.Time) (uuid.UUID, error)
	// Tell has an email sent to those of the staff who do the billing.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, subject, text string) (bool, error)
	Now  func() time.Time
}

// Hosting is what a domain needs here; *hosting.Service does it.
type Hosting interface {
	NameServers(ctx context.Context, q *db.Queries, customer uuid.UUID) ([]string, error)
	// OwnNameServers are all names by which anybody knows them.
	OwnNameServers(ctx context.Context, q *db.Queries) ([]string, error)
	MayRegister(ctx context.Context, customer, project, site uuid.UUID, name string) error
	MayHave(ctx context.Context, q *db.Queries, customer uuid.UUID, name string) error
	MayBring(ctx context.Context, customer, project, site uuid.UUID, name string) error
	HasZone(ctx context.Context, q *db.Queries, customer uuid.UUID, name string) (project *uuid.UUID, err error)
	LeadsNow(ctx context.Context, name string) (servers []string, here, signed bool, err error)
	RecordsToBring(name string, records []*hostingv1.Record) ([]byte, error)
	SiteTakesOver(ctx context.Context, tx pgx.Tx, q *db.Queries, zone uuid.UUID, brought []byte) error
	RegisteredZone(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, name string, records []byte, now time.Time) (id *uuid.UUID, made bool, err error)
	ZoneNow(ctx context.Context, q *db.Queries, id uuid.UUID) (hosting.ZoneNow, error)
	LeaveSigning(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error
	UnsignRegistered(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error
	DropRegisteredZone(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, now time.Time) error
	DomainRegistered(ctx context.Context, tx pgx.Tx, q *db.Queries, customer uuid.UUID, name string, now time.Time) error
	AddRegisteredDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, site uuid.UUID, name string, now time.Time) (leftOut string, err error)
	MoveToRegistered(ctx context.Context, site uuid.UUID, name string) (over bool, err error)
}

// Service sells domains.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger

	mu sync.Mutex
	// clients keep what they need to stay signed in, by the ID of the account.
	clients map[uuid.UUID]client
	// found is what the registrars said of names a moment ago.
	found answers
	// woken has the domains looked at that were ordered.
	woken chan struct{}
	// connected has the domains listed that are in an account that was just connected.
	connected chan struct{}
	// compared is when Innkeeper looked last which domains have to be renewed.
	compared time.Time
}

// client is a registrar's, with what it was made of: another secret makes another one.
type client struct {
	registrar.Registrar
	of string
}

var (
	_ domainv1connect.RegistrarServiceHandler  = (*Service)(nil)
	_ domainv1connect.TldServiceHandler        = (*Service)(nil)
	_ domainv1connect.SoldDomainServiceHandler = (*Service)(nil)
	_ domainv1connect.OwnDomainServiceHandler  = (*Service)(nil)
)

// New returns the service. Run it.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log, clients: map[uuid.UUID]client{}, woken: make(chan struct{}, 1), connected: make(chan struct{}, 1)}
}

// Register adds the services to the web API's server.
func (s *Service) Register(server *connect.Server) {
	domainv1connect.RegisterRegistrarServiceHandler(server, s)
	domainv1connect.RegisterTldServiceHandler(server, s)
	domainv1connect.RegisterSoldDomainServiceHandler(server, s)
	domainv1connect.RegisterOwnDomainServiceHandler(server, s)
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Microsecond) }

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	return form.Fail(ctx, s.log, doing, err)
}

func (s *Service) tx(ctx context.Context, do func(tx pgx.Tx, q *db.Queries) error) error {
	return s.store.TxPgx(ctx, do)
}

// Run looks after all of it until the context ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { s.tendAll(ctx) })
	wait := checkFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.connected:
			// Whoever leaves another program wants to know now which domains are there, and not tomorrow.
			if err := s.LookAtAll(ctx); err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "could not look at the domains of a new account", "error", err)
			}
			continue
		case <-time.After(wait):
		}
		wait = checkEvery
		if err := s.CheckRegistrars(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look at all accounts with registrars", "error", err)
		}
		if err := s.LookAtOldEndings(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not ask all registrars what they charge", "error", err)
		}
		if err := s.LookAtAll(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look at all domains", "error", err)
		}
	}
}
