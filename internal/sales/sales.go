// SPDX-License-Identifier: AGPL-3.0-only

// Package sales is about what the host sells, at which prices and as whom (ADR-0045).
package sales

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1/salesv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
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
}

// Service answers the methods of the contract innkeeper.sales.v1.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	plans *plans.Service
}

var (
	_ salesv1connect.SellerServiceHandler  = (*Service)(nil)
	_ salesv1connect.ProductServiceHandler = (*Service)(nil)

	_ salesv1connect.SubscriptionServiceHandler = (*Service)(nil)
	_ salesv1connect.TermsServiceHandler        = (*Service)(nil)
	_ salesv1connect.TaxServiceHandler          = (*Service)(nil)
	_ salesv1connect.BuyerServiceHandler        = (*Service)(nil)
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
	if cfg.Access == nil {
		cfg.Access = auth.StaffOnly{}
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
}

var errClosed = connect.NewError(connect.CodeFailedPrecondition, "nothing is sold here: this installation is not a commercial hosting service")

// opened refuses where nothing is sold (decision 21).
func opened(profile string) error {
	if !setup.Has(profile, setup.FeatureCommerce) {
		return errClosed
	}
	return nil
}

// open is opened for whoever only reads.
func open(ctx context.Context, q *db.Queries) error {
	i, err := q.GetInstallation(ctx)
	if err != nil {
		return err
	}
	return opened(i.Profile)
}

// keepOpen is opened for whoever changes something: it stays so until the transaction
// ends.
func keepOpen(ctx context.Context, q *db.Queries) error {
	profile, err := q.ShareProfile(ctx)
	if err != nil {
		return err
	}
	return opened(profile)
}

// fail returns err as it is if it is for people, and otherwise logs it.
func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

func invalid(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, args...))
}

// caller is who calls, and from where.
type caller struct {
	user uuid.UUID
	ip   netip.Addr
}

func callerOf(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return caller{p.UserID, auth.PeerAddr(ctx)}, nil
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action, kind string, id uuid.UUID, now time.Time, details map[string]string) error {
	_, err := audit.Append(ctx, q, now, audit.Event{
		Action: action, ActorUserID: &by.user, ActorIP: &by.ip, TargetType: kind, TargetID: id.String(), Details: details,
	})
	return err
}

// line makes a text of a request's fit into a line, and checks its length.
func line(what, text string, least, most int) (string, error) {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	return text, fits(what, text, least, most)
}

// paragraphs is line for a text that may have several.
func paragraphs(what, text string, most int) (string, error) {
	text = strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsPrint(r) && !unicode.IsSpace(r) || r == '\r' {
			return -1
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
	text = strings.TrimSpace(text)
	return text, fits(what, text, 0, most)
}

func fits(what, text string, least, most int) error {
	switch n := utf8.RuneCountInString(text); {
	case n < least:
		return invalid("enter %s", what)
	case n > most:
		return invalid("%s has more than %d characters", what, most)
	}
	return nil
}

// amountOf checks an amount of a request's.
func amountOf(m *salesv1.Money) (money.Amount, error) {
	c, ok := money.CurrencyOf(m.GetCurrency())
	if !ok {
		return money.Amount{}, invalid("%.10q is no currency: use a code such as EUR", m.GetCurrency())
	}
	if m.Decimals != nil && int64(m.GetDecimals()) != int64(c.Decimals) {
		// Whoever takes yen for a currency with cents would be off by a factor of 100.
		return money.Amount{}, invalid("%s has %d digits after the point, and not %d", c.Code, c.Decimals, m.GetDecimals())
	}
	return money.New(m.GetUnits(), c.Code)
}

// message is an amount as the contract has it.
func message(units int64, currency string) *salesv1.Money {
	c, _ := money.CurrencyOf(currency)
	decimals := uint32(c.Decimals) //nolint:gosec // up to 3
	return &salesv1.Money{Units: units, Currency: currency, Decimals: &decimals}
}

// ListCurrencies implements the SellerService.
func (s *Service) ListCurrencies(context.Context, *salesv1.ListCurrenciesRequest) (*salesv1.ListCurrenciesResponse, error) {
	out := &salesv1.ListCurrenciesResponse{}
	for _, c := range money.Currencies() {
		out.Currencies = append(out.Currencies, &salesv1.Currency{Code: c.Code, Name: c.Name, Decimals: uint32(c.Decimals)}) //nolint:gosec // up to 3
	}
	return out, nil
}
