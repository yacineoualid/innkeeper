// SPDX-License-Identifier: AGPL-3.0-only

// Package identity signs people in with passkeys, keeps their sessions and
// creates the first administrator of a new installation (ADR-0009).
package identity

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1/identityv1connect"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1/setupv1connect"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/team/v1/teamv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// CeremonyTTL is how long a passkey ceremony may take, from begin to finish.
	CeremonyTTL = 5 * time.Minute
	// MaxOpenSignIns caps the sign-ins waiting to be finished, so that strangers
	// cannot fill the database. The oldest make room for a new one: to keep
	// somebody from signing in, a stranger has to begin that many in the
	// seconds that it takes to use a passkey.
	MaxOpenSignIns = 10_000
	// SetupTokenTTL is how long a setup token stays valid.
	SetupTokenTTL = 24 * time.Hour
	// SessionIdleTimeout ends a session that has not been used for this long.
	SessionIdleTimeout = 12 * time.Hour
	// SessionLifetime ends every session this long after sign-in.
	SessionLifetime = 7 * 24 * time.Hour
	// StepUpWindow is how long a passkey use counts for step-up methods.
	StepUpWindow = 10 * time.Minute
	// InvitationTTL is how long an invitation link stays valid.
	InvitationTTL = 7 * 24 * time.Hour
	// RecoveryTokenTTL is how long a recovery link stays valid.
	RecoveryTokenTTL = time.Hour
	// LinkSessionLifetime ends a session that began with the link of a program. Whoever has it
	// showed no passkey, and gets the next one with a click.
	LinkSessionLifetime = 24 * time.Hour
	// SignInLinkTTL is how long a link stays valid that a program got for somebody.
	SignInLinkTTL = time.Minute
	// firstPasskeyWithin is how long whoever came with one can make a first passkey.
	firstPasskeyWithin = time.Hour
	// MaxPasskeys caps the passkeys of one user.
	MaxPasskeys = 20

	// touchInterval limits how often a session's last use is written.
	touchInterval = time.Minute
	// tokenBytes is the size of session and setup tokens: 256 bits.
	tokenBytes = 32

	kindFirstAdmin = "first_admin"
	kindSignIn     = "sign_in"
	kindVerify     = "verify"
	kindAddPasskey = "add_passkey"
	kindInvitation = "invitation"
	kindRecovery   = "recovery"

	maxNameLength      = 100
	maxPasskeyName     = 100
	maxEmailLength     = 254
	maxUserAgentLength = 512
	maxCredentialJSON  = 64 << 10
)

// Config configures the identity service.
type Config struct {
	// PublicURL is the address people use to reach the panel, for example
	// https://panel.example.com. Its host name is the WebAuthn relying party
	// ID, so passkeys work only on that host. It must use HTTPS, except for
	// localhost.
	PublicURL string
	// Brands are the other addresses of the panel, each with accounts and passkeys of its own
	// (ADR-0067). Nil for none.
	Brands *brands.Book
	// ExtraOrigins are other origins allowed to use passkeys, for example the
	// web development server http://localhost:5173. They must be on the same
	// host name as PublicURL or one of its subdomains.
	ExtraOrigins []string
	// Now returns the current time. Nil means time.Now; tests set it.
	Now func() time.Time
}

// Service implements the identity and setup API.
type Service struct {
	store     *store.Store
	log       *slog.Logger
	now       func() time.Time
	brands    *brands.Book
	publicURL *url.URL
	// origins are those from which passkeys of the first address can be used.
	origins []string
	cookie  cookieConfig
	// backIn sends ways back in by email; nil if nothing does.
	backIn *BackIn
}

// New checks cfg and returns a Service.
func New(s *store.Store, cfg Config, log *slog.Logger) (*Service, error) {
	public, err := parsePublicURL(cfg.PublicURL)
	if err != nil {
		return nil, err
	}
	origins := []string{origin(public)}
	for _, o := range cfg.ExtraOrigins {
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || strings.Trim(u.Path, "/") != "" {
			return nil, fmt.Errorf("extra origin %q must look like https://host[:port]", o)
		}
		origins = append(origins, origin(u))
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	book := cfg.Brands
	if book == nil {
		book = brands.NewBook(s, public.String(), log)
	}
	out := &Service{
		store:     s,
		log:       log,
		now:       now,
		brands:    book,
		publicURL: public,
		origins:   origins,
		cookie:    newCookieConfig(public.Scheme == "https"),
	}
	if _, err := out.webauthnAt(brands.Brand{}); err != nil {
		return nil, err
	}
	return out, nil
}

// Brands are those that the service knows: whoever changes them has it know of that (Book.Reload).
func (s *Service) Brands() *brands.Book { return s.brands }

// webauthn is what passkeys are made for and asked with at the address of a request. A passkey
// belongs to the name of a host, so that each brand has its own.
func (s *Service) webauthn(ctx context.Context) (*webauthn.WebAuthn, error) {
	return s.webauthnAt(brands.Here(ctx))
}

func (s *Service) webauthnAt(b brands.Brand) (*webauthn.WebAuthn, error) {
	host, origins := s.publicURL.Hostname(), s.origins
	if !b.IsFirst() {
		host, origins = b.Host, []string{b.URL}
	}
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: CeremonyTTL, TimeoutUVD: CeremonyTTL}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          host,
		RPDisplayName: cmp.Or(b.Name, "Innkeeper"),
		RPOrigins:     origins,
		Timeouts:      webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
	if err != nil {
		return nil, fmt.Errorf("configure passkeys: %w", err)
	}
	return wa, nil
}

// Wizard answers the setup service's methods for the signed-in part of the
// setup wizard (ADR-0014); package setup implements it.
type Wizard interface {
	GetInstallation(context.Context, *setupv1.GetInstallationRequest) (*setupv1.GetInstallationResponse, error)
	GetSetup(context.Context, *setupv1.GetSetupRequest) (*setupv1.GetSetupResponse, error)
	SaveSetup(context.Context, *setupv1.SaveSetupRequest) (*setupv1.SaveSetupResponse, error)
	CheckEmail(context.Context, *setupv1.CheckEmailRequest) (*setupv1.CheckEmailResponse, error)
	SendTestEmail(context.Context, *setupv1.SendTestEmailRequest) (*setupv1.SendTestEmailResponse, error)
	FinishSetup(context.Context, *setupv1.FinishSetupRequest) (*setupv1.FinishSetupResponse, error)
	LetCustomersIn(context.Context, *setupv1.LetCustomersInRequest) (*setupv1.LetCustomersInResponse, error)
	SellFromHere(context.Context, *setupv1.SellFromHereRequest) (*setupv1.SellFromHereResponse, error)
}

// Register adds the setup, sign-in, account, invitation, recovery and team
// services to server. The setup service's wizard methods go to wizard; with
// nil, they answer Unimplemented.
func (s *Service) Register(server *connect.Server, wizard Wizard) {
	if wizard == nil {
		wizard = setupv1connect.UnimplementedSetupServiceHandler{}
	}
	setupv1connect.RegisterSetupServiceHandler(server, setupHandler{s: s, Wizard: wizard})
	identityv1connect.RegisterAuthServiceHandler(server, authHandler{s})
	identityv1connect.RegisterAccountServiceHandler(server, accountHandler{s})
	identityv1connect.RegisterInvitationServiceHandler(server, invitationHandler{s})
	identityv1connect.RegisterRecoveryServiceHandler(server, recoveryHandler{s})
	teamv1connect.RegisterTeamServiceHandler(server, teamHandler{s})
}

// parsePublicURL checks that raw is a URL where browsers allow passkeys:
// HTTPS with a host name, or plain HTTP on localhost.
func parsePublicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("public URL %q must look like https://panel.example.com", raw)
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err == nil {
		return nil, fmt.Errorf("public URL %q uses an IP address: passkeys need a host name", raw)
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && (host == "localhost" || strings.HasSuffix(host, ".localhost")):
	default:
		return nil, fmt.Errorf("public URL %q must use https (plain http works only on localhost)", raw)
	}
	return &url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host)}, nil
}

func origin(u *url.URL) string { return u.Scheme + "://" + strings.ToLower(u.Host) }

// NewToken returns a random token for a cookie or URL and the SHA-256 hash
// that the database stores instead.
func NewToken() (token string, hash []byte) {
	b := make([]byte, tokenBytes)
	_, _ = rand.Read(b) // never fails; panics if the system has no randomness
	sum := sha256.Sum256(b)
	return base64.RawURLEncoding.EncodeToString(b), sum[:]
}

// hashToken returns the hash of a token made by NewToken, or false if token
// cannot be one.
func hashToken(token string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(b) != tokenBytes {
		return nil, false
	}
	sum := sha256.Sum256(b)
	return sum[:], true
}

// webauthnUser adapts a user to go-webauthn.
type webauthnUser struct {
	id          uuid.UUID
	handle      []byte
	email, name string
	credentials []webauthn.Credential
}

func (u *webauthnUser) WebAuthnID() []byte                         { return u.handle }
func (u *webauthnUser) WebAuthnName() string                       { return u.email }
func (u *webauthnUser) WebAuthnDisplayName() string                { return u.name }
func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// loadUser reads a user and their passkeys for go-webauthn.
func (s *Service) loadUser(ctx context.Context, q *db.Queries, id uuid.UUID) (*webauthnUser, db.User, error) {
	u, err := q.GetUser(ctx, id)
	if err != nil {
		return nil, u, err
	}
	creds, err := s.credentials(ctx, q, u)
	if err != nil {
		return nil, u, err
	}
	return &webauthnUser{id: u.ID, handle: u.WebauthnHandle, email: u.Email, name: u.Name, credentials: creds}, u, nil
}

// exclusions keeps a browser from registering a passkey that the user
// already has.
func exclusions(u *webauthnUser) webauthn.RegistrationOption {
	return webauthn.WithExclusions(webauthn.Credentials(u.credentials).CredentialDescriptors())
}

// principal returns the caller of a method that the interceptor already
// limits to signed-in users. The check is repeated so that a handler never
// runs without one.
func principal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return p, nil
}

// checkPasskeyName trims a passkey name and checks its length. It may be
// empty.
func checkPasskeyName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) > maxPasskeyName || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter a passkey name of up to 100 characters")
	}
	return name, nil
}

// beginRegistration starts a passkey registration for u and stores the
// ceremony described by p. It returns the ceremony ID and the options for
// the browser.
func (s *Service) beginRegistration(ctx context.Context, u *webauthnUser, p db.InsertCeremonyParams) (string, string, error) {
	opts := append(slices.Clone(registrationOptions), exclusions(u))
	wa, err := s.webauthn(ctx)
	if err != nil {
		return "", "", s.internal(ctx, "begin passkey registration", err)
	}
	creation, session, err := wa.BeginRegistration(u, opts...)
	if err != nil {
		return "", "", s.internal(ctx, "begin passkey registration", err)
	}
	id, err := s.openCeremony(ctx, p, session)
	if err != nil {
		return "", "", s.internal(ctx, "store ceremony", err)
	}
	options, err := credentialOptions(creation.Response)
	if err != nil {
		return "", "", s.internal(ctx, "encode options", err)
	}
	return id.String(), options, nil
}

// finishRegistration verifies the browser's answer to a registration
// ceremony for u and returns the credential to store.
func (s *Service) finishRegistration(ctx context.Context, u *webauthnUser, session webauthn.SessionData, parsed *protocol.ParsedCredentialCreationData) (*webauthn.Credential, []byte, error) {
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, nil, s.internal(ctx, "verify a new passkey", err)
	}
	credential, err := wa.CreateCredential(u, session, parsed)
	if err != nil {
		s.log.InfoContext(ctx, "passkey registration rejected", "error", describe(err))
		return nil, nil, connect.NewError(connect.CodePermissionDenied, "the passkey could not be verified; try again")
	}
	stored, err := json.Marshal(credential)
	if err != nil {
		return nil, nil, s.internal(ctx, "encode credential", err)
	}
	return credential, stored, nil
}

// errBadLink is returned for an invitation or recovery link that cannot be
// used.
func errBadLink(what string) error {
	return connect.NewError(connect.CodeNotFound, "this "+what+" link is invalid, expired or already used")
}

// caller describes where a call comes from, for sessions and the audit log.
type caller struct {
	ip        *netip.Addr
	userAgent string
}

func callerOf(ctx context.Context) caller {
	var c caller
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return c
	}
	if ap, err := netip.ParseAddrPort(info.PeerAddr); err == nil {
		ip := ap.Addr().Unmap()
		c.ip = &ip
	} else if ip, err := netip.ParseAddr(info.PeerAddr); err == nil {
		ip = ip.Unmap()
		c.ip = &ip
	}
	c.userAgent = truncate(info.RequestHeader().Get("User-Agent"), maxUserAgentLength)
	return c
}

// truncate cuts s to at most n bytes without splitting a character.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// openCeremony stores the state of a new passkey ceremony and returns its ID.
func (s *Service) openCeremony(ctx context.Context, p db.InsertCeremonyParams, session *webauthn.SessionData) (uuid.UUID, error) {
	data, err := json.Marshal(session)
	if err != nil {
		return uuid.Nil, err
	}
	now := s.now()
	p.SessionData, p.Now, p.ExpiresAt = data, now, now.Add(CeremonyTTL)

	var id uuid.UUID
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteExpiredCeremonies(ctx, now); err != nil {
			return err
		}
		if p.Kind == kindSignIn {
			if err := q.KeepNewestSignIns(ctx, MaxOpenSignIns-1); err != nil {
				return err
			}
		}
		var err error
		id, err = q.InsertCeremony(ctx, p)
		return err
	})
	return id, err
}

// takeCeremony removes the ceremony from the database and returns it. It
// commits at once, so a ceremony is used up even if the rest of the call
// fails: each challenge gets one answer.
func (s *Service) takeCeremony(ctx context.Context, id, kind string) (db.WebauthnCeremony, webauthn.SessionData, error) {
	var session webauthn.SessionData
	cid, err := uuid.Parse(id)
	if err != nil {
		return db.WebauthnCeremony{}, session, connect.NewError(connect.CodeInvalidArgument, "invalid ceremony ID")
	}
	c, err := s.store.Queries().TakeCeremony(ctx, db.TakeCeremonyParams{ID: cid, Kind: kind, Now: s.now()})
	if store.IsNotFound(err) {
		return c, session, connect.NewError(connect.CodeFailedPrecondition, "this attempt has expired or was already used; start again")
	}
	if err != nil {
		return c, session, s.internal(ctx, "take ceremony", err)
	}
	if err := json.Unmarshal(c.SessionData, &session); err != nil {
		return c, session, s.internal(ctx, "decode ceremony", err)
	}
	return c, session, nil
}

// internal logs err and returns a Connect error that reveals nothing.
func (s *Service) internal(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// credentialOptions marshals the options a browser passes to WebAuthn.
func credentialOptions(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

// checkCredentialJSON rejects answers that are too large to be real.
func checkCredentialJSON(s string) error {
	if s == "" || len(s) > maxCredentialJSON {
		return connect.NewError(connect.CodeInvalidArgument, "the passkey answer is missing or too large")
	}
	return nil
}

// Discoverable, user-verified passkeys without attestation (ADR-0009).
var registrationOptions = []webauthn.RegistrationOption{
	webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
		ResidentKey:        protocol.ResidentKeyRequirementRequired,
		RequireResidentKey: protocol.ResidentKeyRequired(),
		UserVerification:   protocol.VerificationRequired,
	}),
	webauthn.WithConveyancePreference(protocol.PreferNoAttestation),
}

// WrongCredential reports whether an error is what a caller gets for a passkey
// that is not right, or for a link for setup, an invitation or recovery that
// was never made, or no longer works (ADR-0029, decision 12).
func WrongCredential(err error) bool {
	for _, e := range []error{errPasskeyRejected, errBadSetupToken, errBadInvitation, errBadRecovery} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}
