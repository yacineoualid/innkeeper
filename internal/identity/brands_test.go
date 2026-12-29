// SPDX-License-Identifier: AGPL-3.0-only

package identity_test

import (
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/descope/virtualwebauthn"
	"github.com/google/uuid"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const blueHost = "panel.blue.example"

var blue = virtualwebauthn.RelyingParty{ID: blueHost, Name: "Blue Hosting", Origin: "https://" + blueHost}

// brand adds the brand Blue Hosting, and a customer of a brand.
func (h *harness) brand() (id uuid.UUID, customer func(brand uuid.UUID, name string) uuid.UUID) {
	h.t.Helper()
	q := h.store.Queries()
	first, err := q.SellerOfBrand(bg, brands.First)
	if err != nil {
		h.t.Fatal(err)
	}
	id, err = q.InsertBrand(bg, db.InsertBrandParams{SellerID: first.ID, Name: blue.Name, Host: blueHost, Now: h.clock.Now()})
	if err == nil {
		err = h.svc.Brands().Reload(bg)
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return id, func(brand uuid.UUID, name string) uuid.UUID {
		h.t.Helper()
		org, err := q.InsertOrganization(bg, db.InsertOrganizationParams{Name: name, Kind: "customer", BrandID: brand, Now: h.clock.Now()})
		if err != nil {
			h.t.Fatal(err)
		}
		return org.ID
	}
}

// invited is a link into a customer, as it comes by email.
func (h *harness) invited(customer uuid.UUID, email string) string {
	h.t.Helper()
	token, hash := identity.NewToken()
	if _, err := h.store.Queries().InsertPersonInvitation(bg, db.InsertPersonInvitationParams{
		OrganizationID: customer, Email: email, Role: auth.CustomerOwner, TokenHash: hash, Proves: true, Now: h.clock.Now(), ExpiresAt: h.clock.Now().Add(time.Hour),
	}); err != nil {
		h.t.Fatal(err)
	}
	return token
}

// accept makes an account with a link, and a passkey for the address where the browser is.
func (b *browser) accept(t *testing.T, token string, rp virtualwebauthn.RelyingParty) passkey {
	t.Helper()
	begun, err := b.invite.BeginAcceptInvitation(bg, &identityv1.BeginAcceptInvitationRequest{Token: token, Name: "Tina"})
	if err != nil {
		t.Fatal(err)
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(begun.GetCreationOptionsJson())
	if err != nil {
		t.Fatal(err)
	}
	if opts.RelyingPartyID != rp.ID || opts.RelyingPartyName != rp.Name {
		t.Fatalf("the passkey is for %s (%s), want %s (%s)", opts.RelyingPartyID, opts.RelyingPartyName, rp.ID, rp.Name)
	}
	pk := newPasskey([]byte(opts.UserID))
	if _, err := b.invite.FinishAcceptInvitation(bg, &identityv1.FinishAcceptInvitationRequest{CeremonyId: begun.GetCeremonyId(), CredentialJson: pk.register(rp, opts)}); err != nil {
		t.Fatal(err)
	}
	return pk
}

func (b *browser) signInAt(t *testing.T, pk passkey, rp virtualwebauthn.RelyingParty) error {
	t.Helper()
	ceremony, answer := b.beginSignIn(t, pk, rp)
	_, err := b.finishSignIn(ceremony, answer)
	return err
}

// TestAccountsOfBrands: each brand has accounts of its own, with passkeys for its address. What works
// at one address is worth nothing at another.
func TestAccountsOfBrands(t *testing.T) {
	h := newHarness(t)
	h.post.relay = true
	ada := h.browser()
	h.createFirstAdmin(ada)
	brand, customer := h.brand()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// One browser at both addresses, with a jar that does not tell them apart: a real one would.
	there, here := h.browserAt(blueHost, jar), h.browserAt("Panel.example.com:443", jar)

	// The link of an invitation is for the address of the customer's brand.
	token := h.invited(customer(brand, "Tinas Bakery"), "tina@example.com")
	_, err = here.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
	wantCode(t, "a link of another brand", err, connect.CodeNotFound)
	_, err = here.invite.BeginAcceptInvitation(bg, &identityv1.BeginAcceptInvitationRequest{Token: token, Name: "Tina"})
	wantCode(t, "accepting at another brand", err, connect.CodeNotFound)
	pk := there.accept(t, token, blue)
	me, err := there.auth.GetCurrentUser(bg, &identityv1.GetCurrentUserRequest{})
	if err != nil || me.GetUser().GetEmail() != "tina@example.com" || me.GetRole() != "" || !me.GetHasPasskey() || len(me.GetCustomers()) != 1 {
		t.Fatalf("%v, %v", me, err)
	}

	// The same session, at the other address.
	_, err = here.currentUser()
	wantCode(t, "a session of another brand", err, connect.CodeUnauthenticated)
	// The passkey opens nothing there, whatever it says that it was asked for.
	wantCode(t, "a passkey of another brand", here.signInAt(t, pk, panel), connect.CodeUnauthenticated)
	wantCode(t, "a passkey that was asked for another address", here.signInAt(t, pk, blue), connect.CodeUnauthenticated)
	if _, err := there.currentUser(); err != nil {
		t.Fatalf("her own session: %v", err)
	}
	other := h.browserAt(blueHost, nil)
	if err := other.signInAt(t, pk, blue); err != nil {
		t.Errorf("signing in: %v", err)
	}
	// Those who run the server have no account there.
	wantCode(t, "the staff at a brand", h.browserAt(blueHost, nil).signInAt(t, h.adminKey, blue), connect.CodeUnauthenticated)

	// The same person is with the first brand, too. The two accounts know nothing of each other.
	token = h.invited(customer(brands.First, "Tinas Cafe"), "tina@example.com")
	if inv, err := here.invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token}); err != nil || inv.GetAccountExists() {
		t.Errorf("%v, %v", inv, err)
	}
	pk2 := h.browser().accept(t, token, panel)
	first := h.browser()
	if err := first.signIn(t, pk2); err != nil {
		t.Fatal(err)
	}
	if me, err := first.auth.GetCurrentUser(bg, &identityv1.GetCurrentUserRequest{}); err != nil || len(me.GetCustomers()) != 1 || me.GetCustomers()[0].GetName() != "Tinas Cafe" {
		t.Errorf("%v, %v", me, err)
	}
	if keys, err := first.account.ListPasskeys(bg, &identityv1.ListPasskeysRequest{}); err != nil || len(keys.GetPasskeys()) != 1 {
		t.Errorf("%v, %v", keys, err)
	}
	var n int
	if err := h.store.Pool().QueryRow(bg, `SELECT count(*) FROM users WHERE lower(email) = 'tina@example.com'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("%d accounts, %v", n, err)
	}
	h.post.mu.Lock()
	h.post.events = nil
	h.post.mu.Unlock()

	// A way back in is for the account of the address where somebody asks.
	ask := func(b *browser, email string) {
		t.Helper()
		if _, err := b.recovery.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: email}); err != nil {
			t.Fatal(err)
		}
	}
	ask(there, "ada@example.com") // she is not there, and nobody says so
	ask(there, "tina@example.com")
	mails := h.post.deliver(1)
	if len(mails) != 1 || !strings.Contains(mails[0].text, "https://"+blueHost+"/recover#token=") || strings.Contains(mails[0].text, "panel.example.com") {
		t.Fatalf("%v", mails)
	}
	_, link, _ := strings.Cut(mails[0].text, "/recover#token=")
	link, _, _ = strings.Cut(link, "\n")
	_, err = here.recovery.GetRecovery(bg, &identityv1.GetRecoveryRequest{Token: link})
	wantCode(t, "a way back into another brand", err, connect.CodeNotFound)
	if r, err := there.recovery.GetRecovery(bg, &identityv1.GetRecoveryRequest{Token: link}); err != nil || r.GetEmail() != "tina@example.com" {
		t.Errorf("%v, %v", r, err)
	}

	// On the server's command line, the accounts of the first brand come first.
	for email, at := range map[string]string{"tina@example.com": publicURL, "ada@example.com": publicURL} {
		if u, err := h.svc.IssueRecoveryURL(bg, email); err != nil || !strings.HasPrefix(u, at+"/recover#token=") {
			t.Errorf("%s: %q, %v", email, u, err)
		}
	}
	if _, err := h.store.Pool().Exec(bg, `UPDATE users SET email = 'only@example.com' WHERE brand_id = $1`, brand); err != nil {
		t.Fatal(err)
	}
	if u, err := h.svc.IssueRecoveryURL(bg, "only@example.com"); err != nil || !strings.HasPrefix(u, "https://"+blueHost+"/recover#token=") {
		t.Errorf("%q, %v", u, err)
	}
}

// TestNoRoleInAnotherBrand: the database itself refuses what a forgotten question would let through.
func TestNoRoleInAnotherBrand(t *testing.T) {
	h := newHarness(t)
	h.createFirstAdmin(h.browser())
	brand, customer := h.brand()
	theirs := customer(brand, "Tinas Bakery")
	var ada uuid.UUID
	if err := h.store.Pool().QueryRow(bg, `SELECT id FROM users`).Scan(&ada); err != nil {
		t.Fatal(err)
	}
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "somebody of one brand cannot have a role in another") {
			t.Errorf("%s: %v", what, err)
		}
	}
	q := h.store.Queries()
	refused("a member", q.InsertMembership(bg, db.InsertMembershipParams{UserID: ada, OrganizationID: theirs, Role: auth.CustomerOwner, Now: h.clock.Now()}))
	if _, err := h.store.Pool().Exec(bg, `UPDATE users SET brand_id = $1 WHERE id = $2`, brand, ada); err != nil {
		t.Fatal(err)
	}
	_, err := h.store.Pool().Exec(bg, `UPDATE memberships SET role = 'sysadmin'`)
	refused("somebody on the staff who went to another brand", err)
}
