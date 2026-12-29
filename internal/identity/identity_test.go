// SPDX-License-Identifier: AGPL-3.0-only

package identity_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/descope/virtualwebauthn"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1/auditv1connect"
	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1/identityv1connect"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1/setupv1connect"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/team/v1/teamv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/core"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

const publicURL = "https://panel.example.com"

var (
	panel   = virtualwebauthn.RelyingParty{ID: "panel.example.com", Name: "Innkeeper", Origin: publicURL}
	foreign = virtualwebauthn.RelyingParty{ID: "panel.example.com", Name: "Innkeeper", Origin: "https://panel.example.net"}
)

// clock is a time source that tests move forward.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type harness struct {
	t     *testing.T
	store *store.Store
	svc   *identity.Service
	clock *clock
	ts    *httptest.Server
	// adminKey is the first administrator's passkey, once created.
	adminKey passkey
	// wrong counts the calls with a wrong passkey, link or token.
	wrong *atomic.Int32
	// post is where emails go.
	post *post
}

// browser is an HTTP client with its own cookies.
type browser struct {
	setup    setupv1connect.SetupServiceClient
	auth     identityv1connect.AuthServiceClient
	account  identityv1connect.AccountServiceClient
	invite   identityv1connect.InvitationServiceClient
	recovery identityv1connect.RecoveryServiceClient
	team     teamv1connect.TeamServiceClient
	audit    auditv1connect.AuditServiceClient
}

// passkey is a virtual authenticator holding one credential.
type passkey struct {
	authenticator virtualwebauthn.Authenticator
	credential    virtualwebauthn.Credential
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	s := storetest.New(t)
	clk := &clock{now: time.Now()}
	svc, err := identity.New(s, identity.Config{PublicURL: publicURL, Now: clk.Now}, log)
	if err != nil {
		t.Fatal(err)
	}
	post := newPost(t, s, svc.Brands(), clk)
	svc.LetBackIn(post.backIn)
	wrong := &atomic.Int32{}
	srv, err := core.New(core.Config{
		Interceptors: []connect.ServerInterceptor{func(next connect.ServerFunc) connect.ServerFunc {
			return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
				err := next(ctx, spec, stream)
				if identity.WrongCredential(err) {
					wrong.Add(1)
				}
				return err
			}
		}},
		Authenticator: svc,
		At:            svc.Brands().At,
		// Tests make many anonymous calls from one address; core's tests
		// cover the default limit.
		PublicLimiter: auth.NewLimiter(1_000_000, time.Nanosecond, nil),
		Register: func(server *connect.Server) {
			svc.Register(server, nil)
			audit.NewService(s, log).Register(server)
		},
	}, log)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &harness{t: t, store: s, svc: svc, clock: clk, ts: ts, wrong: wrong, post: post}
}

func (h *harness) browser() *browser {
	h.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return h.browserAt("", jar)
}

// atHost has requests say that they are for a host.
type atHost struct {
	http.RoundTripper
	host string
}

func (a atHost) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = a.host
	return a.RoundTripper.RoundTrip(r)
}

// browserAt is a browser at a host of the panel; empty for that of the test server.
func (h *harness) browserAt(host string, jar http.CookieJar) *browser {
	h.t.Helper()
	// ts.Client returns one shared client: copy it, so that each browser
	// keeps its own cookies.
	shared := *h.ts.Client()
	client := &shared
	client.Jar = jar
	if host != "" {
		client.Transport = atHost{client.Transport, host}
	}
	c := connect.NewClient(connecthttp.NewTransport(client, h.ts.URL+core.RPCPrefix))
	return &browser{
		setup:    setupv1connect.NewSetupServiceClient(c),
		auth:     identityv1connect.NewAuthServiceClient(c),
		account:  identityv1connect.NewAccountServiceClient(c),
		invite:   identityv1connect.NewInvitationServiceClient(c),
		recovery: identityv1connect.NewRecoveryServiceClient(c),
		team:     teamv1connect.NewTeamServiceClient(c),
		audit:    auditv1connect.NewAuditServiceClient(c),
	}
}

func (h *harness) setupToken() string {
	h.t.Helper()
	u, err := h.svc.IssueSetupToken(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	prefix := publicURL + "/setup#token="
	if !strings.HasPrefix(u, prefix) {
		h.t.Fatalf("setup URL %q does not start with %q", u, prefix)
	}
	return strings.TrimPrefix(u, prefix)
}

// beginFirstAdmin starts the setup and returns the ceremony and its options.
func (b *browser) beginFirstAdmin(t *testing.T, token string) (string, *virtualwebauthn.AttestationOptions, error) {
	t.Helper()
	res, err := b.setup.BeginCreateFirstAdmin(context.Background(), &setupv1.BeginCreateFirstAdminRequest{
		SetupToken: token, Name: "Ada Lovelace", Email: "ada@example.com",
	})
	if err != nil {
		return "", nil, err
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatalf("parse creation options: %v", err)
	}
	return res.GetCeremonyId(), opts, nil
}

// createFirstAdmin runs the whole setup and returns the admin's passkey.
func (h *harness) createFirstAdmin(b *browser) passkey {
	h.t.Helper()
	ceremony, opts, err := b.beginFirstAdmin(h.t, h.setupToken())
	if err != nil {
		h.t.Fatalf("BeginCreateFirstAdmin: %v", err)
	}
	pk := newPasskey([]byte(opts.UserID))
	if _, err := b.finishFirstAdmin(ceremony, pk.register(panel, opts)); err != nil {
		h.t.Fatalf("FinishCreateFirstAdmin: %v", err)
	}
	h.adminKey = pk
	return pk
}

func (b *browser) finishFirstAdmin(ceremony, credential string) (*setupv1.FinishCreateFirstAdminResponse, error) {
	return b.setup.FinishCreateFirstAdmin(context.Background(), &setupv1.FinishCreateFirstAdminRequest{
		CeremonyId: ceremony, CredentialJson: credential,
	})
}

func newPasskey(userHandle []byte) passkey {
	a := virtualwebauthn.NewAuthenticatorWithOptions(virtualwebauthn.AuthenticatorOptions{UserHandle: userHandle})
	c := virtualwebauthn.NewCredential(virtualwebauthn.KeyTypeEC2)
	a.AddCredential(c)
	return passkey{authenticator: a, credential: c}
}

func (p passkey) register(rp virtualwebauthn.RelyingParty, opts *virtualwebauthn.AttestationOptions) string {
	return virtualwebauthn.CreateAttestationResponse(rp, p.authenticator, p.credential, *opts)
}

// beginSignIn starts a sign-in and returns the ceremony and the answer of p.
func (b *browser) beginSignIn(t *testing.T, p passkey, rp virtualwebauthn.RelyingParty) (string, string) {
	t.Helper()
	res, err := b.auth.BeginSignIn(context.Background(), &identityv1.BeginSignInRequest{})
	if err != nil {
		t.Fatalf("BeginSignIn: %v", err)
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(res.GetRequestOptionsJson())
	if err != nil {
		t.Fatalf("parse request options: %v", err)
	}
	return res.GetCeremonyId(), virtualwebauthn.CreateAssertionResponse(rp, p.authenticator, p.credential, *opts)
}

func (b *browser) finishSignIn(ceremony, answer string) (*identityv1.FinishSignInResponse, error) {
	return b.auth.FinishSignIn(context.Background(), &identityv1.FinishSignInRequest{CeremonyId: ceremony, CredentialJson: answer})
}

func (b *browser) signIn(t *testing.T, p passkey) error {
	t.Helper()
	ceremony, answer := b.beginSignIn(t, p, panel)
	_, err := b.finishSignIn(ceremony, answer)
	return err
}

func (b *browser) currentUser() (*identityv1.User, error) {
	res, err := b.auth.GetCurrentUser(context.Background(), &identityv1.GetCurrentUserRequest{})
	return res.GetUser(), err
}

func wantCode(t *testing.T, what string, err error, want connect.Code) {
	t.Helper()
	if got := connect.CodeOf(err); err == nil || got != want {
		t.Fatalf("%s: got %v (%v), want %v", what, got, err, want)
	}
}

func (h *harness) actions() []string {
	h.t.Helper()
	rows, err := h.store.Pool().Query(context.Background(), "SELECT action FROM audit_events ORDER BY id")
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			h.t.Fatal(err)
		}
		actions = append(actions, a)
	}
	if _, err := audit.Verify(context.Background(), h.store.Queries()); err != nil {
		h.t.Fatalf("audit chain: %v", err)
	}
	return actions
}

func TestFirstAdminThenSignIn(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	b := h.browser()

	state, err := b.setup.GetSetupState(ctx, &setupv1.GetSetupStateRequest{})
	if err != nil || !state.GetNeedsFirstAdmin() {
		t.Fatalf("GetSetupState = %v, %v; want needs_first_admin", state, err)
	}
	if _, err := b.currentUser(); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("GetCurrentUser before setup: %v, want unauthenticated", err)
	}

	pk := h.createFirstAdmin(b)

	// Setup signs the new administrator in.
	u, err := b.currentUser()
	if err != nil {
		t.Fatalf("GetCurrentUser after setup: %v", err)
	}
	if u.GetEmail() != "ada@example.com" || u.GetName() != "Ada Lovelace" {
		t.Errorf("current user = %v", u)
	}

	// Setup is over.
	state, err = b.setup.GetSetupState(ctx, &setupv1.GetSetupStateRequest{})
	if err != nil || state.GetNeedsFirstAdmin() {
		t.Fatalf("GetSetupState after setup = %v, %v", state, err)
	}
	if _, err := h.svc.IssueSetupToken(ctx); !errors.Is(err, identity.ErrSetupComplete) {
		t.Fatalf("IssueSetupToken after setup: %v, want ErrSetupComplete", err)
	}

	// The administrator owns the host organisation.
	var role, kind string
	if err := h.store.Pool().QueryRow(ctx,
		"SELECT m.role, o.kind FROM memberships m JOIN organizations o ON o.id = m.organization_id").Scan(&role, &kind); err != nil {
		t.Fatal(err)
	}
	if role != "owner" || kind != "host" {
		t.Errorf("membership = %s of %s, want owner of host", role, kind)
	}

	if _, err := b.auth.SignOut(ctx, &identityv1.SignOutRequest{}); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if _, err := b.currentUser(); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("GetCurrentUser after sign-out: %v, want unauthenticated", err)
	}

	// Sign in again, from another browser.
	other := h.browser()
	if err := other.signIn(t, pk); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	if u, err := other.currentUser(); err != nil || u.GetEmail() != "ada@example.com" {
		t.Fatalf("GetCurrentUser after sign-in = %v, %v", u, err)
	}

	want := []string{
		audit.ActionSetupTokenIssued, audit.ActionFirstAdminCreated, audit.ActionSignIn,
		audit.ActionSignOut, audit.ActionSignIn,
	}
	if got := h.actions(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("audit actions = %v, want %v", got, want)
	}
}

func TestSessionCookie(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	ctx, info := connect.NewClientContext(context.Background())
	ceremony, answer := b.beginSignIn(t, pk, panel)
	if _, err := b.auth.FinishSignIn(ctx, &identityv1.FinishSignInRequest{CeremonyId: ceremony, CredentialJson: answer}); err != nil {
		t.Fatal(err)
	}
	lines := info.ResponseHeader().Values("Set-Cookie")
	if len(lines) != 1 {
		t.Fatalf("Set-Cookie = %q, want one cookie", lines)
	}
	c, err := http.ParseSetCookie(lines[0])
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != identity.CookieNameSecure || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode ||
		c.Path != "/" || c.Domain != "" || c.MaxAge != int(identity.SessionLifetime/time.Second) {
		t.Errorf("cookie = %+v", c)
	}

	// The database keeps only the hash of the token.
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token %q is not 32 bytes of base64url", c.Value)
	}
	sum := sha256.Sum256(raw)
	var n int
	if err := h.store.Pool().QueryRow(context.Background(),
		"SELECT count(*) FROM sessions WHERE token_hash = $1", sum[:]).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("found %d sessions with the token's hash, want 1", n)
	}
	if err := h.store.Pool().QueryRow(context.Background(),
		"SELECT count(*) FROM sessions WHERE token_hash = $1", raw).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("the database stores the raw session token")
	}

	// Every sign-in gets a new token.
	ctx2, info2 := connect.NewClientContext(context.Background())
	ceremony, answer = b.beginSignIn(t, pk, panel)
	if _, err := b.auth.FinishSignIn(ctx2, &identityv1.FinishSignInRequest{CeremonyId: ceremony, CredentialJson: answer}); err != nil {
		t.Fatal(err)
	}
	if again := info2.ResponseHeader().Get("Set-Cookie"); strings.Contains(again, c.Value) {
		t.Error("second sign-in reused the session token")
	}
}

func TestSetupToken(t *testing.T) {
	h := newHarness(t)
	b := h.browser()

	_, _, err := b.beginFirstAdmin(t, "not-a-token")
	wantCode(t, "malformed token", err, connect.CodePermissionDenied)

	unknown := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	_, _, err = b.beginFirstAdmin(t, unknown)
	wantCode(t, "unknown token", err, connect.CodePermissionDenied)

	// A new token replaces the old one.
	old := h.setupToken()
	current := h.setupToken()
	_, _, err = b.beginFirstAdmin(t, old)
	wantCode(t, "replaced token", err, connect.CodePermissionDenied)
	if _, _, err := b.beginFirstAdmin(t, current); err != nil {
		t.Fatalf("current token: %v", err)
	}

	// Tokens expire.
	h.clock.Advance(identity.SetupTokenTTL + time.Minute)
	_, _, err = b.beginFirstAdmin(t, current)
	wantCode(t, "expired token", err, connect.CodePermissionDenied)
}

func TestSetupTokenExpiresBeforeFinish(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	token := h.setupToken()
	h.clock.Advance(identity.SetupTokenTTL - time.Minute)
	ceremony, opts, err := b.beginFirstAdmin(t, token)
	if err != nil {
		t.Fatal(err)
	}
	// The ceremony is still open, but the token has expired meanwhile: it
	// must still be valid when the administrator is created.
	h.clock.Advance(2 * time.Minute)
	pk := newPasskey([]byte(opts.UserID))
	_, err = b.finishFirstAdmin(ceremony, pk.register(panel, opts))
	wantCode(t, "finish after token expiry", err, connect.CodePermissionDenied)
	if n, _ := h.store.Queries().CountUsers(context.Background()); n != 0 {
		t.Fatalf("%d users exist, want 0", n)
	}
}

func TestSetupOnlyOnce(t *testing.T) {
	h := newHarness(t)
	b := h.browser()

	// Two setups race; only the first to finish wins.
	token := h.setupToken()
	c1, o1, err := b.beginFirstAdmin(t, token)
	if err != nil {
		t.Fatal(err)
	}
	c2, o2, err := b.beginFirstAdmin(t, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.finishFirstAdmin(c1, newPasskey([]byte(o1.UserID)).register(panel, o1)); err != nil {
		t.Fatalf("first finish: %v", err)
	}
	_, err = b.finishFirstAdmin(c2, newPasskey([]byte(o2.UserID)).register(panel, o2))
	wantCode(t, "second finish", err, connect.CodeFailedPrecondition)

	_, _, err = b.beginFirstAdmin(t, token)
	wantCode(t, "begin after setup", err, connect.CodeFailedPrecondition)
}

func TestSetupValidatesInput(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	token := h.setupToken()
	for _, tt := range []struct{ name, email string }{
		{"", "ada@example.com"},
		{strings.Repeat("a", 101), "ada@example.com"},
		{"Ada\nLovelace", "ada@example.com"},
		{"Ada", "not an email"},
		{"Ada", "Ada <ada@example.com>"},
		{"Ada", strings.Repeat("a", 250) + "@example.com"},
	} {
		_, err := b.setup.BeginCreateFirstAdmin(context.Background(), &setupv1.BeginCreateFirstAdminRequest{
			SetupToken: token, Name: tt.name, Email: tt.email,
		})
		wantCode(t, "name "+tt.name+" email "+tt.email, err, connect.CodeInvalidArgument)
	}
}

func TestCeremonyIsSingleUse(t *testing.T) {
	h := newHarness(t)
	b := h.browser()

	// Setup: a failed answer still uses up the ceremony.
	ceremony, opts, err := b.beginFirstAdmin(t, h.setupToken())
	if err != nil {
		t.Fatal(err)
	}
	pk := newPasskey([]byte(opts.UserID))
	_, err = b.finishFirstAdmin(ceremony, pk.register(foreign, opts))
	wantCode(t, "registration from a foreign origin", err, connect.CodePermissionDenied)
	_, err = b.finishFirstAdmin(ceremony, pk.register(panel, opts))
	wantCode(t, "second answer to a setup ceremony", err, connect.CodeFailedPrecondition)

	pk = h.createFirstAdmin(b)

	// Sign-in: a replayed answer is refused.
	ceremony, answer := b.beginSignIn(t, pk, panel)
	if _, err := b.finishSignIn(ceremony, answer); err != nil {
		t.Fatal(err)
	}
	_, err = b.finishSignIn(ceremony, answer)
	wantCode(t, "replayed sign-in", err, connect.CodeFailedPrecondition)
}

func TestCeremonyExpires(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	ceremony, answer := b.beginSignIn(t, pk, panel)
	h.clock.Advance(identity.CeremonyTTL + time.Second)
	_, err := b.finishSignIn(ceremony, answer)
	wantCode(t, "expired ceremony", err, connect.CodeFailedPrecondition)
}

// TestStrangersSignIns: strangers begin sign-ins without end. The table stays
// small, and neither somebody who signs in meanwhile nor a ceremony of another
// kind is pushed out.
func TestStrangersSignIns(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)
	bg := context.Background()
	strangers := func(n int) {
		t.Helper()
		if _, err := h.store.Pool().Exec(bg,
			`INSERT INTO webauthn_ceremonies (kind, session_data, expires_at)
			 SELECT 'sign_in', '{}', $1 FROM generate_series(1, $2)`,
			h.clock.Now().Add(identity.CeremonyTTL), n); err != nil {
			t.Fatal(err)
		}
	}
	count := func(kind string) (n int) {
		t.Helper()
		if err := h.store.Pool().QueryRow(bg, `SELECT count(*) FROM webauthn_ceremonies WHERE kind = $1`, kind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := h.store.Pool().Exec(bg,
		`INSERT INTO webauthn_ceremonies (kind, session_data, expires_at) VALUES ('verify', '{}', $1)`,
		h.clock.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	strangers(identity.MaxOpenSignIns + 50)

	h.clock.Advance(time.Second)
	ceremony, answer := b.beginSignIn(t, pk, panel)
	if n := count("sign_in"); n != identity.MaxOpenSignIns {
		t.Errorf("%d sign-ins are open, want %d", n, identity.MaxOpenSignIns)
	}
	if n := count("verify"); n != 1 {
		t.Error("a sign-in pushed out a ceremony of another kind")
	}

	// While somebody uses their passkey, more come.
	h.clock.Advance(time.Second)
	strangers(identity.MaxOpenSignIns / 2)
	if _, err := h.browser().auth.BeginSignIn(bg, &identityv1.BeginSignInRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.finishSignIn(ceremony, answer); err != nil {
		t.Errorf("sign in while strangers begin many: %v", err)
	}
}

func TestSignInRejections(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	// From a foreign origin, as a phishing site would.
	ceremony, answer := b.beginSignIn(t, pk, foreign)
	_, err := b.finishSignIn(ceremony, answer)
	wantCode(t, "foreign origin", err, connect.CodeUnauthenticated)

	// A passkey this panel does not know.
	stranger := newPasskey(bytes.Repeat([]byte{1}, 32))
	ceremony, answer = b.beginSignIn(t, stranger, panel)
	_, err = b.finishSignIn(ceremony, answer)
	wantCode(t, "unknown passkey", err, connect.CodeUnauthenticated)

	// Garbage.
	ceremony, _ = b.beginSignIn(t, pk, panel)
	_, err = b.finishSignIn(ceremony, `{"id":"nope"}`)
	wantCode(t, "malformed answer", err, connect.CodeInvalidArgument)
	_, err = b.finishSignIn("not-a-uuid", "{}")
	wantCode(t, "malformed ceremony ID", err, connect.CodeInvalidArgument)

	// Only the failure against a known user is audited.
	got := h.actions()
	if got[len(got)-1] != audit.ActionSignInFailed || strings.Count(strings.Join(got, ","), audit.ActionSignInFailed) != 1 {
		t.Errorf("audit actions = %v, want one sign-in failure at the end", got)
	}
}

func TestClonedPasskeyRefused(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	pk.credential.Counter = 5
	if err := b.signIn(t, pk); err != nil {
		t.Fatal(err)
	}
	pk.credential.Counter = 3 // a copy of the key that lags behind
	err := b.signIn(t, pk)
	wantCode(t, "counter went backwards", err, connect.CodePermissionDenied)
	if got := h.actions(); got[len(got)-1] != audit.ActionCloneWarning {
		t.Errorf("last audit action = %s, want %s", got[len(got)-1], audit.ActionCloneWarning)
	}
}

func TestSessionTimeouts(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	// Use keeps a session alive...
	for range 3 {
		h.clock.Advance(identity.SessionIdleTimeout - time.Hour)
		if _, err := b.currentUser(); err != nil {
			t.Fatalf("session ended while in use: %v", err)
		}
	}
	// ...but not when idle for too long.
	h.clock.Advance(identity.SessionIdleTimeout + time.Minute)
	_, err := b.currentUser()
	wantCode(t, "idle session", err, connect.CodeUnauthenticated)

	// And never beyond its lifetime.
	if err := b.signIn(t, pk); err != nil {
		t.Fatal(err)
	}
	for elapsed := time.Duration(0); elapsed < identity.SessionLifetime-identity.SessionIdleTimeout; elapsed += 6 * time.Hour {
		h.clock.Advance(6 * time.Hour)
		if _, err := b.currentUser(); err != nil {
			t.Fatalf("session ended after %v: %v", elapsed, err)
		}
	}
	h.clock.Advance(identity.SessionIdleTimeout)
	_, err = b.currentUser()
	wantCode(t, "session past its lifetime", err, connect.CodeUnauthenticated)
}

func TestDisabledUser(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	if _, err := h.store.Pool().Exec(context.Background(), "UPDATE users SET disabled_at = now()"); err != nil {
		t.Fatal(err)
	}
	_, err := b.currentUser()
	wantCode(t, "session of a disabled user", err, connect.CodeUnauthenticated)
	err = b.signIn(t, pk)
	wantCode(t, "sign-in of a disabled user", err, connect.CodeUnauthenticated)
}

func TestNewChecksPublicURL(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for _, tt := range []struct {
		url   string
		valid bool
	}{
		{"https://panel.example.com", true},
		{"https://panel.example.com:8443/", true},
		{"http://localhost:8443", true},
		{"http://dev.localhost:5173", true},
		{"http://panel.example.com", false},
		{"https://203.0.113.5", false},
		{"https://[2001:db8::1]:8443", false},
		{"https://panel.example.com/innkeeper", false},
		{"panel.example.com", false},
		{"", false},
	} {
		_, err := identity.New(nil, identity.Config{PublicURL: tt.url}, log)
		if (err == nil) != tt.valid {
			t.Errorf("New(%q) error = %v, want valid = %v", tt.url, err, tt.valid)
		}
	}
	if _, err := identity.New(nil, identity.Config{PublicURL: publicURL, ExtraOrigins: []string{"localhost:5173"}}, log); err == nil {
		t.Error("New accepted an extra origin without a scheme")
	}
}
