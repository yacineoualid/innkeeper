// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/money"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider/openprovidertest"
	"github.com/yacineoualid/innkeeper/internal/registrar/opensrs/opensrstest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
	"github.com/yacineoualid/innkeeper/internal/sales"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// harness has a host who sells, and two made-up registrars with a world each.
type harness struct {
	t   *testing.T
	st  *store.Store
	s   *Service
	now time.Time
	ctx context.Context // of the owner

	openprovider *openprovidertest.Server
	opensrs      *opensrstest.Server
	staff        []string
	noRates      bool

	host *madeUpHost
	// letters are what customers got, and undone the contracts that were taken back, with the
	// reason. sent are those whose money was sent.
	letters []string
	undone  map[uuid.UUID]string
	sent    []uuid.UUID
	// paidIn is a day in the last year that somebody pays of a contract that ended.
	paidIn time.Time
	logged bytes.Buffer
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC), undone: map[uuid.UUID]string{}, host: &madeUpHost{ready: true, claimed: map[string]uuid.UUID{}, brought: map[string]string{}, servers: []string{"ns1.old.example", "ns2.old.example"}}}
	h.openprovider, h.opensrs = openprovidertest.New(registrartest.New(h.now)), &opensrstest.Server{World: registrartest.New(h.now)}
	one, two := httptest.NewServer(h.openprovider), httptest.NewServer(h.opensrs)
	t.Cleanup(one.Close)
	t.Cleanup(two.Close)
	keyring, err := secrets.NewKeyring(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h.s = New(h.st, Config{
		Keyring: keyring, OpenproviderURL: one.URL, OpenSRSURL: two.URL, PublicURL: "https://panel.example.com", Now: func() time.Time { return h.now },
		// A dollar is 80 cents of a euro.
		InCurrency: func(_ context.Context, a money.Amount, currency string) (money.Amount, error) {
			switch {
			case a.Currency() == currency:
				return a, nil
			case h.noRates:
				return money.Amount{}, connect.NewError(connect.CodeFailedPrecondition, "no rate")
			case a.Currency() == "USD" && currency == "EUR":
				return money.New(a.Units()*4/5, currency)
			case a.Currency() == "EUR" && currency == "USD":
				return money.New(a.Units()*5/4, currency)
			}
			return money.Amount{}, connect.NewError(connect.CodeFailedPrecondition, "no rate")
		},
		Tell: func(_ context.Context, _ pgx.Tx, _ *db.Queries, subject, text string) (bool, error) {
			h.staff = append(h.staff, subject+"\n"+text)
			return true, nil
		},
		Hosting: h.host,
		TakeBack: func(ctx context.Context, _ pgx.Tx, q *db.Queries, _, subscription uuid.UUID, reason func(string) string) (*billing.Unmade, error) {
			h.undone[subscription] = reason("en")
			return &billing.Unmade{ID: subscription, Money: true}, q.EndSubscription(ctx, db.EndSubscriptionParams{ID: subscription, Now: h.now})
		},
		SendBack: func(_ context.Context, id uuid.UUID) error { h.sent = append(h.sent, id); return nil },
		EndContract: func(ctx context.Context, _ pgx.Tx, q *db.Queries, _, subscription uuid.UUID, in time.Time, reason func(string) string) error {
			h.paidIn = in
			h.undone[subscription] = reason("en")
			return q.EndSubscription(ctx, db.EndSubscriptionParams{ID: subscription, Now: h.now})
		},
		ToCustomer: func(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, subject, text string) (bool, error) {
			h.letters = append(h.letters, subject+"\n"+text)
			return true, nil
		},
		LanguageOf: func(context.Context, *db.Queries, uuid.UUID) (string, error) { return "en", nil },
		StartGiven: sales.New(h.st, sales.Config{Now: func() time.Time { return h.now }}, slog.New(slog.DiscardHandler)).StartGiven,
	}, slog.New(slog.NewTextHandler(&h.logged, nil)))
	h.exec(`UPDATE installation SET profile = 'commercial_shared', setup_finished_at = now()`)
	h.exec(`INSERT INTO sellers (legal_name, trade_name, address_lines, city, country, email, currency, created_at, updated_at) VALUES ('Ada Hosting GmbH', 'Ada Hosting', '{x}', 'Berlin', 'DE', 'hello@ada.example', 'EUR', now(), now())`)
	var user uuid.UUID
	h.ok(h.st.Pool().QueryRow(t.Context(), `INSERT INTO users (email, name, webauthn_handle) VALUES ('ada@example.com', 'Ada', 'a') RETURNING id`).Scan(&user))
	h.ctx = auth.WithPrincipal(t.Context(), &auth.Principal{UserID: user, Name: "Ada", Role: auth.RoleOwner})
	return h
}

func (h *harness) ok(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	_, err := h.st.Pool().Exec(h.t.Context(), sql, args...)
	h.ok(err)
}

func (h *harness) number(sql string, args ...any) (n int64) {
	h.t.Helper()
	h.ok(h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n))
	return n
}

// pass lets time go by, here and at the registrars.
func (h *harness) pass(d time.Duration) {
	h.now = h.now.Add(d)
	h.openprovider.World.Pass(d)
	h.opensrs.World.Pass(d)
}

func (h *harness) connect(kind domainv1.RegistrarKind, username, secret string, trial bool) (*domainv1.Registrar, error) {
	r, err := h.s.ConnectRegistrar(h.ctx, &domainv1.ConnectRegistrarRequest{Kind: kind, Username: username, Secret: secret, Trial: trial})
	return r.GetRegistrar(), err
}

func (h *harness) registrars() []*domainv1.Registrar {
	h.t.Helper()
	r, err := h.s.ListRegistrars(h.ctx, &domainv1.ListRegistrarsRequest{})
	h.ok(err)
	return r.GetRegistrars()
}

func (h *harness) both() (openprovider, opensrs string) {
	h.t.Helper()
	a, err := h.connect(domainv1.RegistrarKind_REGISTRAR_KIND_OPENPROVIDER, openprovidertest.Username, openprovidertest.Password, false)
	h.ok(err)
	b, err := h.connect(domainv1.RegistrarKind_REGISTRAR_KIND_OPENSRS, opensrstest.Username, opensrstest.Key, false)
	h.ok(err)
	return a.GetId(), b.GetId()
}
