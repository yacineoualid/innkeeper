// SPDX-License-Identifier: AGPL-3.0-only

package identity_test

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/descope/virtualwebauthn"
	"github.com/google/uuid"

	auditv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1"
	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	teamv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/team/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/identity"
)

var bg = context.Background()

// isStepUpRequired reports whether err asks for a passkey confirmation.
func isStepUpRequired(err error) bool {
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
		return false
	}
	for _, d := range ce.Details() {
		if msg, err := connectproto.UnmarshalErrorDetail(d); err == nil {
			if _, ok := msg.(*optionsv1.StepUpRequired); ok {
				return true
			}
		}
	}
	return false
}

// verify confirms the signed-in user with passkey p.
func (b *browser) verify(t *testing.T, p passkey) error {
	t.Helper()
	res, err := b.auth.BeginVerification(bg, &identityv1.BeginVerificationRequest{})
	if err != nil {
		return err
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(res.GetRequestOptionsJson())
	if err != nil {
		t.Fatalf("parse request options: %v", err)
	}
	answer := virtualwebauthn.CreateAssertionResponse(panel, p.authenticator, p.credential, *opts)
	_, err = b.auth.FinishVerification(bg, &identityv1.FinishVerificationRequest{CeremonyId: res.GetCeremonyId(), CredentialJson: answer})
	return err
}

// addPasskey registers a new passkey for the signed-in user.
func (b *browser) addPasskey(t *testing.T, name string) (passkey, *identityv1.Passkey, error) {
	t.Helper()
	res, err := b.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{})
	if err != nil {
		return passkey{}, nil, err
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatalf("parse creation options: %v", err)
	}
	pk := newPasskey([]byte(opts.UserID))
	added, err := b.account.FinishAddPasskey(bg, &identityv1.FinishAddPasskeyRequest{
		CeremonyId: res.GetCeremonyId(), CredentialJson: pk.register(panel, opts), Name: name,
	})
	return pk, added.GetPasskey(), err
}

func (b *browser) passkeys(t *testing.T) []*identityv1.Passkey {
	t.Helper()
	res, err := b.account.ListPasskeys(bg, &identityv1.ListPasskeysRequest{})
	if err != nil {
		t.Fatalf("ListPasskeys: %v", err)
	}
	return res.GetPasskeys()
}

func (b *browser) me(t *testing.T) *identityv1.GetCurrentUserResponse {
	t.Helper()
	res, err := b.auth.GetCurrentUser(bg, &identityv1.GetCurrentUserRequest{})
	if err != nil {
		t.Fatalf("GetCurrentUser: %v", err)
	}
	return res
}

// invite creates an invitation as the signed-in owner and returns its token.
func invite(t *testing.T, owner *browser, email, role string) string {
	t.Helper()
	res, err := owner.team.CreateInvitation(bg, &teamv1.CreateInvitationRequest{Email: email, Role: role})
	if err != nil {
		t.Fatalf("CreateInvitation(%s): %v", email, err)
	}
	token, ok := strings.CutPrefix(res.GetUrl(), publicURL+"/invite#token=")
	if !ok {
		t.Fatalf("invitation URL %q has an unexpected form", res.GetUrl())
	}
	return token
}

// acceptNew accepts an invitation with a new account in a new browser.
func (h *harness) acceptNew(t *testing.T, token, name string) (*browser, passkey) {
	t.Helper()
	b := h.browser()
	res, err := b.invite.BeginAcceptInvitation(bg, &identityv1.BeginAcceptInvitationRequest{Token: token, Name: name})
	if err != nil {
		t.Fatalf("BeginAcceptInvitation: %v", err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatal(err)
	}
	pk := newPasskey([]byte(opts.UserID))
	if _, err := b.invite.FinishAcceptInvitation(bg, &identityv1.FinishAcceptInvitationRequest{
		CeremonyId: res.GetCeremonyId(), CredentialJson: pk.register(panel, opts),
	}); err != nil {
		t.Fatalf("FinishAcceptInvitation: %v", err)
	}
	return b, pk
}

func (b *browser) members(t *testing.T) map[string]*teamv1.Member {
	t.Helper()
	res, err := b.team.ListMembers(bg, &teamv1.ListMembersRequest{})
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	out := map[string]*teamv1.Member{}
	for _, m := range res.GetMembers() {
		out[m.GetUser().GetEmail()] = m
	}
	return out
}

// contains reports whether the audit log has all the actions.
func (h *harness) logged(t *testing.T, actions ...string) {
	t.Helper()
	got := h.actions()
	for _, a := range actions {
		if !slices.Contains(got, a) {
			t.Errorf("audit log %v has no %s", got, a)
		}
	}
}

func TestCurrentUserRole(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	h.createFirstAdmin(b)
	me := b.me(t)
	if me.GetRole() != "owner" || !slices.Equal(me.GetPermissions(), []string{
		"staff.read", "staff.manage", "audit.read", "jobs.read", "jobs.manage", "nodes.read", "nodes.manage",
		"hosting.read", "hosting.manage", "backups.take", "projects.read", "projects.manage", "projects.make",
		"customers.read", "customers.manage", "brands.manage", "plans.read", "plans.manage", "sales.read", "sales.manage", "billing.read", "billing.manage", "people.read", "people.manage", "settings.read", "settings.manage", "recovery.kit", "ai.use", "support.read", "support.answer", "answers.manage", "programs.manage",
	}) {
		t.Errorf("GetCurrentUser = role %q, permissions %v", me.GetRole(), me.GetPermissions())
	}
}

func TestStepUp(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)

	// Setup used a passkey a moment ago, so sensitive actions work at once.
	if _, err := b.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{}); err != nil {
		t.Fatalf("BeginAddPasskey just after setup: %v", err)
	}

	// Later, they need a fresh confirmation.
	h.clock.Advance(identity.StepUpWindow + time.Minute)
	_, err := b.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{})
	if !isStepUpRequired(err) {
		t.Fatalf("BeginAddPasskey after %v: %v, want StepUpRequired", identity.StepUpWindow, err)
	}
	_, err = b.team.CreateInvitation(bg, &teamv1.CreateInvitationRequest{Email: "x@example.com", Role: "support"})
	if !isStepUpRequired(err) {
		t.Fatalf("CreateInvitation: %v, want StepUpRequired", err)
	}
	// Methods without step-up still work.
	if _, err := b.team.ListMembers(bg, &teamv1.ListMembersRequest{}); err != nil {
		t.Fatalf("ListMembers: %v", err)
	}

	if err := b.verify(t, pk); err != nil {
		t.Fatalf("verify: %v", err)
	}
	if _, err := b.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{}); err != nil {
		t.Fatalf("BeginAddPasskey after verification: %v", err)
	}
	h.logged(t, audit.ActionVerified)

	// Only the user's own passkeys confirm them.
	bob, bobKey := h.acceptNew(t, invite(t, b, "bob@example.com", "sysadmin"), "Bob")
	h.clock.Advance(identity.StepUpWindow + time.Minute)
	err = b.verify(t, bobKey)
	wantCode(t, "verify with another user's passkey", err, connect.CodePermissionDenied)

	// A confirmation started by one user cannot be finished by another.
	res, err := b.auth.BeginVerification(bg, &identityv1.BeginVerificationRequest{})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := virtualwebauthn.ParseAssertionOptions(res.GetRequestOptionsJson())
	if err != nil {
		t.Fatal(err)
	}
	answer := virtualwebauthn.CreateAssertionResponse(panel, bobKey.authenticator, bobKey.credential, *opts)
	_, err = bob.auth.FinishVerification(bg, &identityv1.FinishVerificationRequest{CeremonyId: res.GetCeremonyId(), CredentialJson: answer})
	wantCode(t, "finish someone else's verification", err, connect.CodeFailedPrecondition)

	// Verification needs a session.
	_, err = h.browser().auth.BeginVerification(bg, &identityv1.BeginVerificationRequest{})
	wantCode(t, "anonymous verification", err, connect.CodeUnauthenticated)
}

func TestPasskeyManagement(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	first := h.createFirstAdmin(b)

	second, added, err := b.addPasskey(t, "  Phone ")
	if err != nil {
		t.Fatalf("add passkey: %v", err)
	}
	if added.GetName() != "Phone" {
		t.Errorf("new passkey name = %q, want Phone", added.GetName())
	}
	list := b.passkeys(t)
	if len(list) != 2 {
		t.Fatalf("%d passkeys, want 2", len(list))
	}
	secondID := added.GetId()
	firstID := list[0].GetId()
	if firstID == secondID {
		firstID = list[1].GetId()
	}

	// The new passkey signs in.
	other := h.browser()
	if err := other.signIn(t, second); err != nil {
		t.Fatalf("sign in with the new passkey: %v", err)
	}

	if _, err := b.account.RenamePasskey(bg, &identityv1.RenamePasskeyRequest{Id: firstID, Name: "Laptop"}); err != nil {
		t.Fatalf("RenamePasskey: %v", err)
	}
	for _, p := range b.passkeys(t) {
		if p.GetId() == firstID && p.GetName() != "Laptop" {
			t.Errorf("renamed passkey is called %q", p.GetName())
		}
	}
	_, err = b.account.RenamePasskey(bg, &identityv1.RenamePasskeyRequest{Id: firstID, Name: strings.Repeat("x", 101)})
	wantCode(t, "too long a name", err, connect.CodeInvalidArgument)

	// Another user cannot see, rename or remove these passkeys.
	stranger, _ := h.acceptNew(t, invite(t, b, "eve@example.com", "support"), "Eve")
	if got := stranger.passkeys(t); len(got) != 1 {
		t.Errorf("stranger sees %d passkeys, want only their own", len(got))
	}
	_, err = stranger.account.RenamePasskey(bg, &identityv1.RenamePasskeyRequest{Id: firstID, Name: "mine"})
	wantCode(t, "rename someone else's passkey", err, connect.CodeNotFound)
	_, err = stranger.account.DeletePasskey(bg, &identityv1.DeletePasskeyRequest{Id: firstID})
	wantCode(t, "remove someone else's passkey", err, connect.CodeNotFound)

	if _, err := b.account.DeletePasskey(bg, &identityv1.DeletePasskeyRequest{Id: firstID}); err != nil {
		t.Fatalf("DeletePasskey: %v", err)
	}
	err = h.browser().signIn(t, first)
	wantCode(t, "sign in with a removed passkey", err, connect.CodeUnauthenticated)

	_, err = b.account.DeletePasskey(bg, &identityv1.DeletePasskeyRequest{Id: secondID})
	wantCode(t, "remove the last passkey", err, connect.CodeFailedPrecondition)
	_, err = b.account.DeletePasskey(bg, &identityv1.DeletePasskeyRequest{Id: "!!"})
	wantCode(t, "remove a malformed ID", err, connect.CodeNotFound)

	h.logged(t, audit.ActionPasskeyAdded, audit.ActionPasskeyRemoved)
}

func TestPasskeyLimits(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	first := h.createFirstAdmin(b)

	// The browser is told which passkeys the account has, so one device
	// does not register twice; the server refuses a repeat too.
	res, err := b.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{})
	if err != nil {
		t.Fatalf("BeginAddPasskey: %v", err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatalf("parse creation options: %v", err)
	}
	existing := b.passkeys(t)[0].GetId()
	if !slices.Equal(opts.ExcludeCredentials, []string{existing}) {
		t.Errorf("excluded credentials = %v, want [%s]", opts.ExcludeCredentials, existing)
	}
	_, err = b.account.FinishAddPasskey(bg, &identityv1.FinishAddPasskeyRequest{
		CeremonyId: res.GetCeremonyId(), CredentialJson: first.register(panel, opts),
	})
	wantCode(t, "register the same passkey again", err, connect.CodeAlreadyExists)

	// At most MaxPasskeys per person.
	for i := 1; i < identity.MaxPasskeys; i++ {
		if _, _, err := b.addPasskey(t, ""); err != nil {
			t.Fatalf("add passkey %d: %v", i+1, err)
		}
	}
	_, _, err = b.addPasskey(t, "")
	wantCode(t, "one passkey too many", err, connect.CodeResourceExhausted)
	if n := len(b.passkeys(t)); n != identity.MaxPasskeys {
		t.Errorf("%d passkeys, want %d", n, identity.MaxPasskeys)
	}
}

func TestPasskeyCeremonyKinds(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	h.createFirstAdmin(b)

	res, err := b.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatal(err)
	}
	answer := newPasskey([]byte(opts.UserID)).register(panel, opts)

	// An add-passkey ceremony cannot finish an invitation or a recovery...
	_, err = b.invite.FinishAcceptInvitation(bg, &identityv1.FinishAcceptInvitationRequest{CeremonyId: res.GetCeremonyId(), CredentialJson: answer})
	wantCode(t, "invitation with an add-passkey ceremony", err, connect.CodeFailedPrecondition)
	_, err = b.recovery.FinishRecovery(bg, &identityv1.FinishRecoveryRequest{CeremonyId: res.GetCeremonyId(), CredentialJson: answer})
	wantCode(t, "recovery with an add-passkey ceremony", err, connect.CodeFailedPrecondition)

	// ...and those attempts do not use it up.
	if _, err := b.account.FinishAddPasskey(bg, &identityv1.FinishAddPasskeyRequest{CeremonyId: res.GetCeremonyId(), CredentialJson: answer}); err != nil {
		t.Fatalf("FinishAddPasskey: %v", err)
	}
}

func TestSessionManagement(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	pk := h.createFirstAdmin(b)
	other := h.browser()
	if err := other.signIn(t, pk); err != nil {
		t.Fatal(err)
	}

	res, err := b.account.ListSessions(bg, &identityv1.ListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	var current, rest []string
	for _, s := range res.GetSessions() {
		if s.GetCurrent() {
			current = append(current, s.GetId())
		} else {
			rest = append(rest, s.GetId())
		}
	}
	if len(current) != 1 || len(rest) != 1 {
		t.Fatalf("sessions: current %v, others %v; want one of each", current, rest)
	}

	_, err = b.account.RevokeSession(bg, &identityv1.RevokeSessionRequest{Id: current[0]})
	wantCode(t, "revoke the current session", err, connect.CodeFailedPrecondition)
	if _, err := b.account.RevokeSession(bg, &identityv1.RevokeSessionRequest{Id: rest[0]}); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	_, err = other.currentUser()
	wantCode(t, "revoked session", err, connect.CodeUnauthenticated)
	_, err = b.account.RevokeSession(bg, &identityv1.RevokeSessionRequest{Id: rest[0]})
	wantCode(t, "revoke it again", err, connect.CodeNotFound)

	// Another user's session cannot be ended.
	stranger, _ := h.acceptNew(t, invite(t, b, "eve@example.com", "support"), "Eve")
	_, err = stranger.account.RevokeSession(bg, &identityv1.RevokeSessionRequest{Id: current[0]})
	wantCode(t, "revoke another user's session", err, connect.CodeNotFound)

	for range 2 {
		if err := h.browser().signIn(t, pk); err != nil {
			t.Fatal(err)
		}
	}
	n, err := b.account.RevokeOtherSessions(bg, &identityv1.RevokeOtherSessionsRequest{})
	if err != nil || n.GetRevoked() != 2 {
		t.Fatalf("RevokeOtherSessions = %v, %v; want 2", n, err)
	}
	if _, err := b.currentUser(); err != nil {
		t.Fatalf("current session ended too: %v", err)
	}
	h.logged(t, audit.ActionSessionRevoked, audit.ActionOtherSessionsRevoked)
}

func TestInvitationNewAccount(t *testing.T) {
	h := newHarness(t)
	owner := h.browser()
	h.createFirstAdmin(owner)
	token := invite(t, owner, "Bob@Example.com", "support")

	anon := h.browser()
	info, err := anon.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
	if err != nil {
		t.Fatalf("GetInvitation: %v", err)
	}
	if info.GetEmail() != "Bob@Example.com" || info.GetRoleName() != "Support" || info.GetInviterName() != "Ada Lovelace" ||
		info.GetOrganizationName() != "Host" || info.GetAccountExists() || !slices.Contains(info.GetPermissions(), "support.answer") {
		t.Errorf("GetInvitation = %v", info)
	}
	_, err = anon.invite.BeginAcceptInvitation(bg, &identityv1.BeginAcceptInvitationRequest{Token: token, Name: " "})
	wantCode(t, "accept without a name", err, connect.CodeInvalidArgument)

	bob, bobKey := h.acceptNew(t, token, "Bob")
	me := bob.me(t)
	if me.GetUser().GetEmail() != "Bob@Example.com" || me.GetRole() != "support" ||
		!slices.Equal(me.GetPermissions(), []string{"staff.read", "nodes.read", "hosting.read", "projects.read", "customers.read", "plans.read", "people.read", "support.read", "support.answer", "answers.manage"}) {
		t.Errorf("new member = %v", me)
	}
	if err := h.browser().signIn(t, bobKey); err != nil {
		t.Errorf("Bob signs in again: %v", err)
	}

	// The link works once.
	_, err = anon.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
	wantCode(t, "used invitation", err, connect.CodeNotFound)

	// Support sees the staff but cannot change it.
	if m := bob.members(t); len(m) != 2 || m["Bob@Example.com"].GetRole() != "support" {
		t.Errorf("members = %v", m)
	}
	_, err = bob.team.CreateInvitation(bg, &teamv1.CreateInvitationRequest{Email: "x@example.com", Role: "owner"})
	wantCode(t, "support invites", err, connect.CodePermissionDenied)
	_, err = bob.audit.ListEvents(bg, &auditv1.ListEventsRequest{})
	wantCode(t, "support reads the audit log", err, connect.CodePermissionDenied)

	h.logged(t, audit.ActionInvitationCreated, audit.ActionInvitationAccepted)
}

func TestInvitationLifecycle(t *testing.T) {
	h := newHarness(t)
	owner := h.browser()
	h.createFirstAdmin(owner)
	anon := h.browser()
	valid := func(token string) bool {
		_, err := anon.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
		return err == nil
	}

	first := invite(t, owner, "carol@example.com", "billing")
	second := invite(t, owner, "carol@example.com", "auditor")
	if valid(first) || !valid(second) {
		t.Errorf("after a second invitation: first valid %v, second valid %v; want only the second", valid(first), valid(second))
	}
	list, err := owner.team.ListInvitations(bg, &teamv1.ListInvitationsRequest{})
	if err != nil || len(list.GetInvitations()) != 1 || list.GetInvitations()[0].GetRole() != "auditor" {
		t.Fatalf("ListInvitations = %v, %v", list, err)
	}
	if inv := list.GetInvitations()[0]; inv.GetInviter().GetEmail() != "ada@example.com" {
		t.Errorf("inviter = %v", inv.GetInviter())
	}

	id := list.GetInvitations()[0].GetId()
	if _, err := owner.team.RevokeInvitation(bg, &teamv1.RevokeInvitationRequest{Id: id}); err != nil {
		t.Fatalf("RevokeInvitation: %v", err)
	}
	if valid(second) {
		t.Error("a revoked invitation still works")
	}
	_, err = owner.team.RevokeInvitation(bg, &teamv1.RevokeInvitationRequest{Id: id})
	wantCode(t, "revoke twice", err, connect.CodeNotFound)

	expiring := invite(t, owner, "dan@example.com", "support")
	h.clock.Advance(identity.InvitationTTL + time.Minute)
	if valid(expiring) {
		t.Error("an expired invitation still works")
	}

	// Inviting needs a role from the list, a valid address and someone not
	// on the staff yet. (The owner's session ended while the clock moved.)
	if err := owner.signIn(t, h.adminKey); err != nil {
		t.Fatal(err)
	}
	_, err = owner.team.CreateInvitation(bg, &teamv1.CreateInvitationRequest{Email: "erin@example.com", Role: "root"})
	wantCode(t, "unknown role", err, connect.CodeInvalidArgument)
	_, err = owner.team.CreateInvitation(bg, &teamv1.CreateInvitationRequest{Email: "not an address", Role: "support"})
	wantCode(t, "bad address", err, connect.CodeInvalidArgument)
	_, err = owner.team.CreateInvitation(bg, &teamv1.CreateInvitationRequest{Email: "ADA@example.com", Role: "support"})
	wantCode(t, "invite a member", err, connect.CodeAlreadyExists)
	_, err = anon.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: "nonsense"})
	wantCode(t, "malformed token", err, connect.CodeNotFound)
	h.logged(t, audit.ActionInvitationRevoked)
}

func TestInvitationExistingAccount(t *testing.T) {
	h := newHarness(t)
	owner := h.browser()
	h.createFirstAdmin(owner)
	bob, bobKey := h.acceptNew(t, invite(t, owner, "bob@example.com", "support"), "Bob")
	bobID := bob.me(t).GetUser().GetId()

	if _, err := owner.team.RemoveMember(bg, &teamv1.RemoveMemberRequest{UserId: bobID}); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	_, err := bob.currentUser()
	wantCode(t, "removed member's session", err, connect.CodeUnauthenticated)

	// Bob's account remains, without a role.
	if err := bob.signIn(t, bobKey); err != nil {
		t.Fatalf("sign in after removal: %v", err)
	}
	if me := bob.me(t); me.GetRole() != "" || len(me.GetPermissions()) != 0 {
		t.Errorf("removed member still has role %q", me.GetRole())
	}
	_, err = bob.team.ListMembers(bg, &teamv1.ListMembersRequest{})
	wantCode(t, "removed member lists staff", err, connect.CodePermissionDenied)

	// Invited again, Bob accepts with his existing account.
	token := invite(t, owner, "bob@example.com", "auditor")
	info, err := h.browser().invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
	if err != nil || !info.GetAccountExists() {
		t.Fatalf("GetInvitation = %v, %v; want account_exists", info, err)
	}
	_, err = h.browser().invite.BeginAcceptInvitation(bg, &identityv1.BeginAcceptInvitationRequest{Token: token, Name: "Impostor"})
	wantCode(t, "new account for an existing address", err, connect.CodeFailedPrecondition)
	_, err = h.browser().invite.AcceptInvitation(bg, &identityv1.AcceptInvitationRequest{Token: token})
	wantCode(t, "accept while signed out", err, connect.CodeUnauthenticated)
	_, err = owner.invite.AcceptInvitation(bg, &identityv1.AcceptInvitationRequest{Token: token})
	wantCode(t, "accept someone else's invitation", err, connect.CodePermissionDenied)

	if _, err := bob.invite.AcceptInvitation(bg, &identityv1.AcceptInvitationRequest{Token: token}); err != nil {
		t.Fatalf("AcceptInvitation: %v", err)
	}
	if me := bob.me(t); me.GetRole() != "auditor" {
		t.Errorf("role after accepting = %q, want auditor", me.GetRole())
	}
	if _, err := bob.audit.ListEvents(bg, &auditv1.ListEventsRequest{}); err != nil {
		t.Errorf("auditor reads the audit log: %v", err)
	}
	h.logged(t, audit.ActionMemberRemoved, audit.ActionInvitationAccepted)
}

func TestTeamRules(t *testing.T) {
	h := newHarness(t)
	ada := h.browser()
	h.createFirstAdmin(ada)
	adaID := ada.me(t).GetUser().GetId()
	bob, _ := h.acceptNew(t, invite(t, ada, "bob@example.com", "support"), "Bob")
	bobID := bob.me(t).GetUser().GetId()

	_, err := ada.team.UpdateMemberRole(bg, &teamv1.UpdateMemberRoleRequest{UserId: adaID, Role: "support"})
	wantCode(t, "change own role", err, connect.CodeFailedPrecondition)
	_, err = ada.team.RemoveMember(bg, &teamv1.RemoveMemberRequest{UserId: adaID})
	wantCode(t, "remove self", err, connect.CodeFailedPrecondition)
	_, err = ada.team.UpdateMemberRole(bg, &teamv1.UpdateMemberRoleRequest{UserId: bobID, Role: "god"})
	wantCode(t, "unknown role", err, connect.CodeInvalidArgument)
	_, err = ada.team.UpdateMemberRole(bg, &teamv1.UpdateMemberRoleRequest{UserId: "00000000-0000-0000-0000-000000000001", Role: "support"})
	wantCode(t, "unknown member", err, connect.CodeNotFound)

	// Bob becomes an owner, and can then manage the staff, including Ada.
	res, err := ada.team.UpdateMemberRole(bg, &teamv1.UpdateMemberRoleRequest{UserId: bobID, Role: "owner"})
	if err != nil || res.GetMember().GetRole() != "owner" {
		t.Fatalf("UpdateMemberRole = %v, %v", res, err)
	}
	if me := bob.me(t); me.GetRole() != "owner" {
		t.Errorf("Bob's role = %q right after the change, want owner", me.GetRole())
	}
	if _, err := bob.team.UpdateMemberRole(bg, &teamv1.UpdateMemberRoleRequest{UserId: adaID, Role: "sysadmin"}); err != nil {
		t.Fatalf("second owner demotes the first: %v", err)
	}
	_, err = ada.team.ListInvitations(bg, &teamv1.ListInvitationsRequest{})
	if err != nil {
		t.Errorf("sysadmin lists invitations: %v", err)
	}
	_, err = ada.team.RemoveMember(bg, &teamv1.RemoveMemberRequest{UserId: bobID})
	wantCode(t, "sysadmin removes the owner", err, connect.CodePermissionDenied)

	h.logged(t, audit.ActionMemberRoleChanged)
}

func TestRecovery(t *testing.T) {
	h := newHarness(t)
	n := 0
	if _, err := h.svc.IssueOwnerRecoveryURL(bg); !errors.Is(err, identity.ErrNoOwner) {
		t.Fatalf("without an owner: %v", err)
	}
	b := h.browser()
	h.createFirstAdmin(b)

	if _, err := h.svc.IssueRecoveryURL(bg, "nobody@example.com"); !errors.Is(err, identity.ErrUnknownAccount) {
		t.Fatalf("IssueRecoveryURL(unknown) = %v, want ErrUnknownAccount", err)
	}
	link := func() string {
		// By the address, or as the first owner.
		u, err := h.svc.IssueRecoveryURL(bg, "ADA@example.com")
		if n++; n > 1 {
			u, err = h.svc.IssueOwnerRecoveryURL(bg)
		}
		if err != nil {
			t.Fatalf("IssueRecoveryURL: %v", err)
		}
		token, ok := strings.CutPrefix(u, publicURL+"/recover#token=")
		if !ok {
			t.Fatalf("recovery URL %q has an unexpected form", u)
		}
		return token
	}
	old := link()
	token := link()
	other := h.browser()
	_, err := other.recovery.GetRecovery(bg, &identityv1.GetRecoveryRequest{Token: old})
	wantCode(t, "replaced recovery link", err, connect.CodeNotFound)
	info, err := other.recovery.GetRecovery(bg, &identityv1.GetRecoveryRequest{Token: token})
	if err != nil || info.GetEmail() != "ada@example.com" {
		t.Fatalf("GetRecovery = %v, %v", info, err)
	}

	res, err := other.recovery.BeginRecovery(bg, &identityv1.BeginRecoveryRequest{Token: token})
	if err != nil {
		t.Fatalf("BeginRecovery: %v", err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatal(err)
	}
	pk := newPasskey([]byte(opts.UserID))
	if _, err := other.recovery.FinishRecovery(bg, &identityv1.FinishRecoveryRequest{
		CeremonyId: res.GetCeremonyId(), CredentialJson: pk.register(panel, opts),
	}); err != nil {
		t.Fatalf("FinishRecovery: %v", err)
	}

	// The old sessions ended; the new one works and counts as verified.
	_, err = b.currentUser()
	wantCode(t, "session from before the recovery", err, connect.CodeUnauthenticated)
	if got := other.passkeys(t); len(got) != 2 {
		t.Errorf("%d passkeys after recovery, want 2", len(got))
	}
	if _, err := other.account.BeginAddPasskey(bg, &identityv1.BeginAddPasskeyRequest{}); err != nil {
		t.Errorf("step-up right after recovery: %v", err)
	}
	if err := h.browser().signIn(t, pk); err != nil {
		t.Errorf("sign in with the recovered passkey: %v", err)
	}

	// The link works once, and expires.
	_, err = h.browser().recovery.BeginRecovery(bg, &identityv1.BeginRecoveryRequest{Token: token})
	wantCode(t, "used recovery link", err, connect.CodeNotFound)
	expiring := link()
	h.clock.Advance(identity.RecoveryTokenTTL + time.Minute)
	_, err = h.browser().recovery.BeginRecovery(bg, &identityv1.BeginRecoveryRequest{Token: expiring})
	wantCode(t, "expired recovery link", err, connect.CodeNotFound)

	h.logged(t, audit.ActionRecoveryLinkIssued, audit.ActionRecoveryCompleted)
}

// TestWrongCredential shows which calls count as failed sign-ins (ADR-0029,
// decision 12).
func TestWrongCredential(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	expect := func(what string, want int32, err error) {
		t.Helper()
		if err == nil {
			t.Errorf("%s: accepted", what)
		}
		if got := h.wrong.Swap(0); got != want {
			t.Errorf("%s: counted %d times, want %d", what, got, want)
		}
	}
	_, _, err := b.beginFirstAdmin(t, "nonsense")
	expect("a setup link", 1, err)
	h.createFirstAdmin(b)
	if got := h.wrong.Swap(0); got != 0 {
		t.Errorf("the first administrator: counted %d times", got)
	}
	anon := h.browser()
	_, err = anon.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: "nonsense"})
	expect("an invitation", 1, err)
	_, err = anon.recovery.GetRecovery(bg, &identityv1.GetRecoveryRequest{Token: base64.RawURLEncoding.EncodeToString(make([]byte, 32))})
	expect("a recovery link", 1, err)
	expect("a passkey that was never here", 1, h.browser().signIn(t, newPasskey([]byte("nobody"))))
	_, err = anon.auth.GetCurrentUser(bg, &identityv1.GetCurrentUserRequest{})
	expect("a call without a session", 0, err)
	_, err = anon.auth.FinishSignIn(bg, &identityv1.FinishSignInRequest{CredentialJson: "{}"})
	expect("an answer that is none", 0, err)
}

func TestAuditService(t *testing.T) {
	h := newHarness(t)
	b := h.browser()
	h.createFirstAdmin(b)
	if _, err := b.auth.SignOut(bg, &identityv1.SignOutRequest{}); err != nil {
		t.Fatal(err)
	}
	if err := b.signIn(t, h.adminKey); err != nil {
		t.Fatal(err)
	}
	// Events so far: token issued, admin created, sign-in, sign-out, sign-in.
	page, err := b.audit.ListEvents(bg, &auditv1.ListEventsRequest{PageSize: 3})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	events := page.GetEvents()
	if len(events) != 3 || events[0].GetAction() != audit.ActionSignIn || events[1].GetAction() != audit.ActionSignOut {
		t.Fatalf("first page = %v", events)
	}
	if events[0].GetActorName() != "Ada Lovelace" || events[0].GetDetails()["method"] != "passkey" {
		t.Errorf("newest event = %v", events[0])
	}
	if page.GetNextBeforeId() != events[2].GetId() {
		t.Errorf("next_before_id = %d, want %d", page.GetNextBeforeId(), events[2].GetId())
	}
	rest, err := b.audit.ListEvents(bg, &auditv1.ListEventsRequest{PageSize: 3, BeforeId: page.GetNextBeforeId()})
	if err != nil || len(rest.GetEvents()) != 2 || rest.GetNextBeforeId() != 0 {
		t.Fatalf("second page = %v, %v", rest, err)
	}
	if last := rest.GetEvents()[1]; last.GetAction() != audit.ActionSetupTokenIssued || last.GetActorUserId() != "" {
		t.Errorf("oldest event = %v", last)
	}
	_, err = b.audit.ListEvents(bg, &auditv1.ListEventsRequest{PageSize: 500})
	wantCode(t, "page too large", err, connect.CodeInvalidArgument)

	v, err := b.audit.VerifyLog(bg, &auditv1.VerifyLogRequest{})
	if err != nil || !v.GetIntact() || v.GetEventsChecked() != 5 {
		t.Fatalf("VerifyLog = %v, %v", v, err)
	}
	_, err = h.browser().audit.VerifyLog(bg, &auditv1.VerifyLogRequest{})
	wantCode(t, "anonymous VerifyLog", err, connect.CodeUnauthenticated)
}

// TestCustomersInvitations: an invitation can be to a customer, or to one
// project, for somebody new and for somebody who has an account (ADR-0034).
func TestCustomersInvitations(t *testing.T) {
	h := newHarness(t)
	owner := h.browser()
	h.createFirstAdmin(owner)
	one := func(sql string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := h.store.Pool().QueryRow(bg, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	host := one(`SELECT id FROM organizations`)
	customer := one(`INSERT INTO organizations (name, kind) VALUES ('Annas Bakery', 'customer') RETURNING id`)
	node := one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := func(name string, customer *uuid.UUID) uuid.UUID {
		return one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id)
			VALUES ($1, $2, 1, 1, 1, now(), now(), $3) RETURNING id`, name, node, customer)
	}
	shop, own, gone := project("shop", &customer), project("mine", nil), project("gone", nil)
	invite := func(org uuid.UUID, project *uuid.UUID, email, role string) string {
		token, hash := identity.NewToken()
		one(`INSERT INTO invitations (organization_id, account_id, email, role, token_hash, created_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, now(), now() + interval '1 day') RETURNING id`, org, project, email, role, hash)
		return token
	}
	kind := func(token string, want identityv1.InvitationKind, words string) {
		t.Helper()
		inv, err := h.browser().invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
		if got := inv.GetOrganizationName() + "/" + inv.GetProjectName() + "/" + inv.GetRoleName(); err != nil || inv.GetKind() != want || got != words {
			t.Errorf("the invitation is %v %s, %v; want %v %s", inv.GetKind(), got, err, want, words)
		}
	}
	kind(invite(host, nil, "x@example.com", "support"), identityv1.InvitationKind_INVITATION_KIND_STAFF, "Host//Support")
	kind(invite(host, &own, "x@example.com", "read_only"), identityv1.InvitationKind_INVITATION_KIND_PROJECT, "/mine/Read-only")
	// It says what somebody gets, before they accept: a guest gets into no bills.
	inv, err := h.browser().invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: invite(customer, &shop, "y@example.com", "member")})
	if got := inv.GetPermissions(); err != nil || !slices.Equal(got, []string{"hosting.read", "hosting.manage", "backups.take"}) {
		t.Errorf("a guest gets %v, %v", got, err)
	}
	kind(invite(customer, &shop, "x@example.com", "member"), identityv1.InvitationKind_INVITATION_KIND_PROJECT, "Annas Bakery/shop/Member")

	// A new account: no role on the staff, one in the customer.
	token := invite(customer, nil, "anna@example.com", "owner")
	kind(token, identityv1.InvitationKind_INVITATION_KIND_CUSTOMER, "Annas Bakery//Owner")
	anna, _ := h.acceptNew(t, token, "Anna")
	me := anna.me(t)
	if me.GetRole() != "" || len(me.GetPermissions()) != 0 || me.GetGuest() || len(me.GetCustomers()) != 1 ||
		me.GetCustomers()[0].GetName() != "Annas Bakery" || me.GetCustomers()[0].GetRole() != "owner" || !slices.Contains(me.GetCustomers()[0].GetPermissions(), "people.manage") {
		t.Errorf("Anna is %v", me)
	}
	_, err = anna.team.ListMembers(bg, &teamv1.ListMembersRequest{})
	wantCode(t, "a customer's owner lists the staff", err, connect.CodePermissionDenied)

	// The same person as a guest of the host's own project.
	accept := func(token string) error {
		_, err := anna.invite.AcceptInvitation(bg, &identityv1.AcceptInvitationRequest{Token: token})
		return err
	}
	if err := accept(invite(host, &own, "anna@example.com", "member")); err != nil {
		t.Fatal(err)
	}
	if me := anna.me(t); !me.GetGuest() || me.GetRole() != "" || len(me.GetCustomers()) != 1 {
		t.Errorf("Anna, as a guest too, is %v", me)
	}
	// What one has already is not to be accepted, and the invitation stays open.
	again := invite(customer, nil, "anna@example.com", "read_only")
	wantCode(t, "accept what one has", accept(again), connect.CodeAlreadyExists)
	kind(again, identityv1.InvitationKind_INVITATION_KIND_CUSTOMER, "Annas Bakery//Read-only")
	if me := anna.me(t); me.GetCustomers()[0].GetRole() != "owner" {
		t.Error("the role changed")
	}
	// A project that goes takes its invitations along.
	late := invite(host, &gone, "anna@example.com", "member")
	one(`UPDATE hosting_accounts SET removed_at = now() WHERE id = $1 RETURNING id`, gone)
	wantCode(t, "a project that is gone", accept(late), connect.CodeNotFound)
	h.logged(t, audit.ActionInvitationAccepted, audit.ActionInvitationAccepted)
}
