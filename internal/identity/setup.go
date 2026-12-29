// SPDX-License-Identifier: AGPL-3.0-only

package identity

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1/setupv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ErrSetupComplete means that the installation already has a user, so no
// setup token is needed.
var ErrSetupComplete = errors.New("setup is complete: the installation already has an administrator")

var (
	errBadSetupToken = connect.NewError(connect.CodePermissionDenied,
		"this setup link is invalid, expired or already used; run `innkeeper-core setup-url` on the server for a new one")
	errAlreadySetUp = connect.NewError(connect.CodeFailedPrecondition,
		"this installation already has an administrator; sign in instead")
)

// IssueSetupToken creates a new setup token, replacing any unused one, and
// returns the setup URL that carries it. It returns ErrSetupComplete once a
// user exists.
func (s *Service) IssueSetupToken(ctx context.Context) (string, error) {
	token, hash := NewToken()
	now := s.now()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		n, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return ErrSetupComplete
		}
		if err := q.DeleteUnusedSetupTokens(ctx); err != nil {
			return err
		}
		if err := q.InsertSetupToken(ctx, db.InsertSetupTokenParams{
			TokenHash: hash, Now: now, ExpiresAt: now.Add(SetupTokenTTL),
		}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:  audit.ActionSetupTokenIssued,
			Details: map[string]string{"expires_at": now.Add(SetupTokenTTL).UTC().Format("2006-01-02T15:04:05Z")},
		})
		return err
	})
	if err != nil {
		return "", err
	}
	return s.SetupURL(token), nil
}

// SetupURL returns the address of the setup page for token. The token is in
// the fragment, which browsers never send to a server or in a Referer.
func (s *Service) SetupURL(token string) string {
	return s.publicURL.String() + "/setup#token=" + token
}

// setupHandler implements innkeeper.setup.v1.SetupService: the first
// administrator here, the rest of the wizard in Wizard.
type setupHandler struct {
	s *Service
	Wizard
}

var _ setupv1connect.SetupServiceHandler = setupHandler{}

func (h setupHandler) GetSetupState(ctx context.Context, _ *setupv1.GetSetupStateRequest) (*setupv1.GetSetupStateResponse, error) {
	n, err := h.s.store.Queries().CountUsers(ctx)
	if err != nil {
		return nil, h.s.internal(ctx, "count users", err)
	}
	return &setupv1.GetSetupStateResponse{NeedsFirstAdmin: n == 0}, nil
}

func (h setupHandler) BeginCreateFirstAdmin(ctx context.Context, req *setupv1.BeginCreateFirstAdminRequest) (*setupv1.BeginCreateFirstAdminResponse, error) {
	s := h.s
	name, err := CheckName(req.GetName())
	if err != nil {
		return nil, err
	}
	email, err := CheckEmail(req.GetEmail())
	if err != nil {
		return nil, err
	}
	tokenHash, ok := hashToken(req.GetSetupToken())
	if !ok {
		return nil, errBadSetupToken
	}

	q := s.store.Queries()
	n, err := q.CountUsers(ctx)
	if err != nil {
		return nil, s.internal(ctx, "count users", err)
	}
	if n > 0 {
		return nil, errAlreadySetUp
	}
	valid, err := q.IsSetupTokenValid(ctx, db.IsSetupTokenValidParams{TokenHash: tokenHash, Now: s.now()})
	if err != nil {
		return nil, s.internal(ctx, "check setup token", err)
	}
	if !valid {
		return nil, errBadSetupToken
	}

	user := &webauthnUser{handle: make([]byte, 32), email: email, name: name}
	_, _ = rand.Read(user.handle)
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, s.internal(ctx, "begin passkey registration", err)
	}
	creation, session, err := wa.BeginRegistration(user, registrationOptions...)
	if err != nil {
		return nil, s.internal(ctx, "begin passkey registration", err)
	}
	id, err := s.openCeremony(ctx, db.InsertCeremonyParams{
		Kind:       kindFirstAdmin,
		UserName:   name,
		UserEmail:  email,
		UserHandle: user.handle,
		TokenHash:  tokenHash,
	}, session)
	if err != nil {
		return nil, s.internal(ctx, "store ceremony", err)
	}
	options, err := credentialOptions(creation.Response)
	if err != nil {
		return nil, s.internal(ctx, "encode options", err)
	}
	return &setupv1.BeginCreateFirstAdminResponse{CeremonyId: id.String(), CreationOptionsJson: options}, nil
}

func (h setupHandler) FinishCreateFirstAdmin(ctx context.Context, req *setupv1.FinishCreateFirstAdminRequest) (*setupv1.FinishCreateFirstAdminResponse, error) {
	s := h.s
	if err := checkCredentialJSON(req.GetCredentialJson()); err != nil {
		return nil, err
	}
	parsed, err := parseCreation(req.GetCredentialJson())
	if err != nil {
		return nil, err
	}
	c, session, err := s.takeCeremony(ctx, req.GetCeremonyId(), kindFirstAdmin)
	if err != nil {
		return nil, err
	}
	user := &webauthnUser{handle: c.UserHandle, email: c.UserEmail, name: c.UserName}
	wa, err := s.webauthn(ctx)
	if err != nil {
		return nil, s.internal(ctx, "verify a new passkey", err)
	}
	credential, err := wa.CreateCredential(user, session, parsed)
	if err != nil {
		s.log.InfoContext(ctx, "passkey registration rejected", "error", describe(err))
		return nil, connect.NewError(connect.CodePermissionDenied, "the passkey could not be verified; try again")
	}
	stored, err := json.Marshal(credential)
	if err != nil {
		return nil, s.internal(ctx, "encode credential", err)
	}

	now := s.now()
	from := callerOf(ctx)
	var (
		created db.User
		cookie  *http.Cookie
	)
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.LockInstallation(ctx); err != nil {
			return err
		}
		n, err := q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return errAlreadySetUp
		}
		used, err := q.UseSetupToken(ctx, db.UseSetupTokenParams{Now: now, TokenHash: c.TokenHash})
		if err != nil {
			return err
		}
		if used != 1 {
			return errBadSetupToken
		}
		created, err = q.InsertUser(ctx, db.InsertUserParams{
			BrandID: brands.First, Email: c.UserEmail, ConfirmedAt: &now, Name: c.UserName, WebauthnHandle: c.UserHandle, Now: now,
		})
		if err != nil {
			return err
		}
		org, err := q.InsertOrganization(ctx, db.InsertOrganizationParams{Name: "Host", Kind: "host", BrandID: brands.First, Now: now})
		if err != nil {
			return err
		}
		if err := q.InsertMembership(ctx, db.InsertMembershipParams{
			UserID: created.ID, OrganizationID: org.ID, Role: auth.RoleOwner, Now: now,
		}); err != nil {
			return err
		}
		if _, err := q.InsertPasskey(ctx, db.InsertPasskeyParams{
			ID: credential.ID, UserID: created.ID, Credential: stored, Now: now,
		}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionFirstAdminCreated,
			ActorUserID: &created.ID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    created.ID.String(),
			Details:     map[string]string{"email": created.Email, "organization_id": org.ID.String()},
		}); err != nil {
			return err
		}
		if cookie, err = s.startSession(ctx, q, created.ID, now, from); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action:      audit.ActionSignIn,
			ActorUserID: &created.ID,
			ActorIP:     from.ip,
			TargetType:  "user",
			TargetID:    created.ID.String(),
			Details:     map[string]string{"method": "setup"},
		})
		return err
	})
	if err != nil {
		return nil, s.internal(ctx, "create first administrator", err)
	}
	setCookie(ctx, cookie)
	s.log.InfoContext(ctx, "first administrator created", "user_id", created.ID)
	return &setupv1.FinishCreateFirstAdminResponse{User: userMessage(created.ID.String(), created.Email, created.Name)}, nil
}

func userMessage(id, email, name string) *identityv1.User {
	return &identityv1.User{Id: id, Email: email, Name: name}
}

// checkName trims a person's name and checks its length.
func CheckName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > maxNameLength || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter a name of 1 to 100 characters")
	}
	return name, nil
}

// CheckEmail checks that raw is a bare email address such as
// someone@example.com.
func CheckEmail(raw string) (string, error) {
	email := strings.TrimSpace(raw)
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || addr.Name != "" || len(email) > maxEmailLength {
		return "", connect.NewError(connect.CodeInvalidArgument, "enter a valid email address")
	}
	return email, nil
}
