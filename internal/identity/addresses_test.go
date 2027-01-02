// SPDX-License-Identifier: AGPL-3.0-only

package identity_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ordered adds what an order leaves: a customer, and the invitation of whoever ordered, with the
// link in the email and the one on the page.
func (h *harness) ordered(name, email string) (mail, page string) {
	h.t.Helper()
	customer := h.sql(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
	mail, inMail := identity.NewToken()
	page, onPage := identity.NewToken()
	h.sql(`INSERT INTO invitations (organization_id, email, role, token_hash, page_token_hash, created_at, expires_at)
		VALUES ($1, $2, 'owner', $3, $4, $5, $5::timestamptz + interval '7 days') RETURNING id`, customer, email, inMail, onPage, h.clock.Now())
	h.sql(`INSERT INTO buyers (customer_id, firm, name, address_lines, postcode, city, region, country, email, language, tax_number, number_state, created_at, updated_at)
		VALUES ($1, false, $2, '{Backstraße 2}', '80331', 'München', '', 'DE', $3, 'de', '', 'none', now(), now()) RETURNING customer_id`, customer, name, email)
	return mail, page
}

var addressLink = regexp.MustCompile(regexp.QuoteMeta(publicURL) + `/confirm\?language=de#token=([A-Za-z0-9_-]+)`)

func linkIn(t *testing.T, m mail) string {
	t.Helper()
	found := addressLink.FindStringSubmatch(m.text)
	if found == nil {
		t.Fatalf("no link in %q", m.text)
	}
	return found[1]
}

func (b *browser) confirm(token string) error {
	_, err := b.account.ConfirmAddress(bg, &identityv1.ConfirmAddressRequest{Token: token})
	return err
}

func (b *browser) change(email string) error {
	_, err := b.account.ChangeAddress(bg, &identityv1.ChangeAddressRequest{Email: email})
	return err
}

// TestAccountOnThePageOfAnOrder: it opens at once, but the address is theirs only with the link
// in the email.
func TestAccountOnThePageOfAnOrder(t *testing.T) {
	h := newHarness(t)
	admin := h.browser()
	h.createFirstAdmin(admin)
	if !admin.me(t).GetEmailConfirmed() {
		t.Error("the first administrator is asked for their address")
	}
	h.post.relay = true
	inMail, onPage := h.ordered("Anna Müller", "anna@example.com")
	read := func(token string) *identityv1.GetInvitationResponse {
		t.Helper()
		inv, err := h.browser().invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: token})
		if err != nil {
			t.Fatal(err)
		}
		return inv
	}
	if inv := read(onPage); inv.GetAccountExists() || inv.GetConfirms() || inv.GetEmail() != "anna@example.com" {
		t.Errorf("on the page: %v", inv)
	}
	anna, _ := h.acceptNew(t, onPage, "Anna")
	if me := anna.me(t); me.GetEmailConfirmed() || len(me.GetCustomers()) != 1 {
		t.Errorf("Anna is %v", me)
	}
	_, err := h.browser().invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: onPage})
	wantCode(t, "the page's link a second time", err, connect.CodeNotFound)

	// Nobody gets in with the address yet, not even with the help of the staff.
	if _, err := h.browser().recovery.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: "anna@example.com"}); err != nil {
		t.Fatal(err)
	}
	if m := h.post.deliver(1); len(m) != 1 || !strings.Contains(m[0].text, "Nobody has shown yet that this address belongs to the account") || strings.Contains(m[0].text, "#token") {
		t.Errorf("sent %v", m)
	}

	err = h.store.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		var by, whom uuid.UUID
		if err := tx.QueryRow(bg, `SELECT (SELECT id FROM users WHERE email = 'ada@example.com'), (SELECT id FROM users WHERE email = 'anna@example.com')`).Scan(&by, &whom); err != nil {
			return err
		}
		return h.post.backIn.Ask(bg, tx, q, whom, &by, nil)
	})
	wantCode(t, "the staff send her a way back in", err, connect.CodeFailedPrecondition)

	// The link in the email says so to whoever opens it, and counts for her alone.
	if inv := read(inMail); !inv.GetConfirms() || inv.GetEmail() != "anna@example.com" {
		t.Errorf("in the email: %v", inv)
	}
	wantCode(t, "somebody else opens it", admin.confirm(inMail), connect.CodePermissionDenied)
	wantCode(t, "nobody is signed in", h.browser().confirm(inMail), connect.CodeUnauthenticated)
	wantCode(t, "the page's link confirms", anna.confirm(onPage), connect.CodeNotFound)
	if err := anna.confirm(inMail); err != nil {
		t.Fatal(err)
	}
	if !anna.me(t).GetEmailConfirmed() {
		t.Error("the address is not hers")
	}
	h.logged(t, "account.address_confirmed")
	wantCode(t, "the email's link a second time", anna.confirm(inMail), connect.CodeNotFound)
	if _, err := h.browser().recovery.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: "anna@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.recover(backInLink(t, h.post.deliver(1)[0])); err != nil {
		t.Errorf("she does not get back in: %v", err)
	}
	// Whoever has the address already signs in, on the page as well.
	if _, onPage = h.ordered("Anna Müller, München", "anna@example.com"); !read(onPage).GetAccountExists() {
		t.Error("the page of a second order offers another account")
	}
}

// TestSomebodyElsesAddress: whoever orders with it keeps nobody from it, and gets into nothing.
func TestSomebodyElsesAddress(t *testing.T) {
	h := newHarness(t)
	h.createFirstAdmin(h.browser())
	h.post.relay = true
	inMail, onPage := h.ordered("Mallory", "anna@example.com")
	mallory, _ := h.acceptNew(t, onPage, "Mallory")

	// Anna orders, too, and her account is another one.
	hers, page := h.ordered("Anna Müller", "anna@example.com")
	if inv, err := h.browser().invite.GetInvitation(bg, &identityv1.GetInvitationRequest{Token: page}); err != nil || inv.GetAccountExists() {
		t.Errorf("the account of somebody else is hers: %v, %v", inv, err)
	}
	anna, _ := h.acceptNew(t, hers, "Anna")
	if me := anna.me(t); !me.GetEmailConfirmed() || len(me.GetCustomers()) != 1 || me.GetCustomers()[0].GetName() != "Anna Müller" {
		t.Errorf("Anna is %v", me)
	}
	wantCode(t, "Mallory finds the link", mallory.confirm(inMail), connect.CodeAlreadyExists)
	if mallory.me(t).GetEmailConfirmed() {
		t.Error("the address is Mallory's")
	}
	// A way back in is hers, and so is the next invitation.
	if _, err := h.browser().recovery.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: "anna@example.com"}); err != nil {
		t.Fatal(err)
	}
	b, _, err := h.recover(backInLink(t, h.post.deliver(1)[0]))
	if err != nil || b.me(t).GetUser().GetName() != "Anna" {
		t.Errorf("the way back leads to %v, %v", b.me(t).GetUser(), err)
	}
	h.post.deliver(1) // Anna hears of it
	// If Mallory asks, the email says that the address is taken, and has no link.
	if _, err := mallory.account.SendAddressLink(bg, &identityv1.SendAddressLinkRequest{}); err != nil {
		t.Fatal(err)
	}
	if m := h.post.deliver(1); len(m) != 1 || m[0].to != "anna@example.com" || !strings.Contains(m[0].text, "gehört dort aber schon zu einem anderen Zugang") || strings.Contains(m[0].text, "#token") {
		t.Errorf("sent %v", m)
	}
	// On the command line, the address means her account, too.
	if url, err := h.svc.IssueRecoveryURL(bg, "anna@example.com"); err != nil {
		t.Error(err)
	} else if b, _, err := h.recover(strings.TrimPrefix(url, publicURL+"/recover#token=")); err != nil || b.me(t).GetUser().GetName() != "Anna" {
		t.Errorf("recovery-url leads to %v, %v", b.me(t).GetUser(), err)
	}
}

// TestAcceptWithAnUnconfirmedAccount: whoever is signed in and opens the link of a second order
// shows with it that the address is theirs.
func TestAcceptWithAnUnconfirmedAccount(t *testing.T) {
	h := newHarness(t)
	h.createFirstAdmin(h.browser())
	_, onPage := h.ordered("Anna Müller", "anna@example.com")
	anna, _ := h.acceptNew(t, onPage, "Anna")
	accept := func(token string) {
		t.Helper()
		if _, err := anna.invite.AcceptInvitation(bg, &identityv1.AcceptInvitationRequest{Token: token}); err != nil {
			t.Fatal(err)
		}
	}
	_, onPage = h.ordered("Anna Müller, München", "anna@example.com")
	accept(onPage)
	if me := anna.me(t); me.GetEmailConfirmed() || len(me.GetCustomers()) != 2 {
		t.Errorf("after the link of a page: %v", me)
	}
	inMail, _ := h.ordered("Anna Müller, München (2)", "anna@example.com")
	accept(inMail)
	if me := anna.me(t); !me.GetEmailConfirmed() || len(me.GetCustomers()) != 3 {
		t.Errorf("after the link of an email: %v", me)
	}
}

func TestChangeAddress(t *testing.T) {
	h := newHarness(t)
	owner := h.browser()
	h.createFirstAdmin(owner)
	_, onPage := h.ordered("Anna Müller", "anna@exmaple.com")
	anna, pk := h.acceptNew(t, onPage, "Anna")
	wantCode(t, "without a relay", anna.change("anna@example.com"), connect.CodeFailedPrecondition)
	h.post.relay = true

	// Another address takes the passkey: whoever finds an open browser must not take the account.
	h.clock.Advance(identity.StepUpWindow + time.Minute)
	if err := anna.change("anna@example.com"); !isStepUpRequired(err) {
		t.Fatalf("without the passkey: %v", err)
	}
	if err := anna.verify(t, pk); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "no address", anna.change("anna"), connect.CodeInvalidArgument)
	wantCode(t, "the same one", anna.change("anna@exmaple.com"), connect.CodeInvalidArgument)
	send := func(b *browser, email string) string {
		t.Helper()
		if err := b.change(email); err != nil {
			t.Fatal(err)
		}
		m := h.post.deliver(1)
		if len(m) != 1 || m[0].to != email {
			t.Fatalf("sent %v", m)
		}
		h.clock.Advance(time.Second)
		return linkIn(t, m[0])
	}
	first := send(anna, "anna@example.com")
	if me := anna.me(t); me.GetUser().GetEmail() != "anna@exmaple.com" {
		t.Errorf("it changed before anybody opened the link: %v", me.GetUser())
	}
	second := send(anna, "a.mueller@example.com")
	wantCode(t, "an older link", anna.confirm(first), connect.CodeNotFound)
	wantCode(t, "somebody else", owner.confirm(second), connect.CodePermissionDenied)
	if err := anna.confirm(second); err != nil {
		t.Fatal(err)
	}
	if me := anna.me(t); me.GetUser().GetEmail() != "a.mueller@example.com" || !me.GetEmailConfirmed() {
		t.Errorf("she is %v", me)
	}
	wantCode(t, "a second time", anna.confirm(second), connect.CodeNotFound)
	// The old address was never hers: whoever has it hears nothing.
	if m := h.post.deliver(1); len(m) != 0 {
		t.Errorf("sent %v", m)
	}

	// Now the old one was hers, and hears of it. Its links lead nowhere any more.
	h.clock.Advance(time.Hour)
	if err := anna.verify(t, pk); err != nil {
		t.Fatal(err)
	}
	if _, err := h.browser().recovery.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: "a.mueller@example.com"}); err != nil {
		t.Fatal(err)
	}
	old := backInLink(t, h.post.deliver(1)[0])
	if err := anna.confirm(send(anna, "anna@example.com")); err != nil {
		t.Fatal(err)
	}
	if m := h.post.deliver(1); len(m) != 1 || m[0].to != "a.mueller@example.com" || m[0].subject != "Ihr Zugang hat eine andere E-Mail-Adresse" || !strings.Contains(m[0].text, "anna@example.com") {
		t.Errorf("sent %v", m)
	}
	_, _, err := h.recover(old)
	wantCode(t, "a way back that went to the old address", err, connect.CodeNotFound)

	// One that is somebody's stays theirs.
	h.clock.Advance(time.Hour)
	if err := anna.verify(t, pk); err != nil {
		t.Fatal(err)
	}
	if err := anna.change("ADA@example.com"); err != nil {
		t.Fatalf("the answer says who has an account: %v", err)
	}
	if m := h.post.deliver(1); len(m) != 1 || strings.Contains(m[0].text, "#token") {
		t.Errorf("sent %v", m)
	}

	// Nobody floods a mailbox, and a link does not hold for ever.
	h.clock.Advance(2 * time.Hour)
	if err := anna.verify(t, pk); err != nil {
		t.Fatal(err)
	}
	link := send(anna, "x@example.com")
	for range 2 {
		link = send(anna, "x@example.com")
	}
	wantCode(t, "a fourth within the hour", anna.change("x@example.com"), connect.CodeResourceExhausted)
	h.clock.Advance(identity.AddressLinkTTL)
	if err := anna.signIn(t, pk); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "a day later", anna.confirm(link), connect.CodeNotFound)
	wantCode(t, "no link", anna.confirm("x"), connect.CodeNotFound)
}

// TestAddressOnThisServer: a link to an address whose mail is here reaches nobody while the server is away.
func TestAddressOnThisServer(t *testing.T) {
	h := newHarness(t)
	ada := h.browser()
	h.createFirstAdmin(ada) // ada@example.com
	here := func(want bool, when string) {
		t.Helper()
		if got := ada.me(t).GetEmailHere(); got != want {
			t.Errorf("%s: her mail is here: %v", when, got)
		}
	}
	here(false, "without mail")
	node := h.sql(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := h.sql(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at) VALUES ('shop', $1, 1, 1, 1, now(), now()) RETURNING id`, node)
	domain := h.sql(`INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at) VALUES ($1, 'example.com', 's', 'p', '', now(), now()) RETURNING id`, project)
	here(false, "while the mail leads elsewhere")
	h.sql(`UPDATE mail_domains SET leads = 'used' WHERE id = $1 RETURNING id`, domain)
	here(true, "once it leads here")
	h.sql(`UPDATE mail_domains SET removed_at = now() WHERE id = $1 RETURNING id`, domain)
	here(false, "after the domain has gone")
}

// TestSeveralWithAnAddress: the command line says so if nobody knows who is meant.
func TestSeveralWithAnAddress(t *testing.T) {
	h := newHarness(t)
	h.createFirstAdmin(h.browser())
	add := func(name string) uuid.UUID {
		return h.sql(`INSERT INTO users (email, name, webauthn_handle) VALUES ('anna@example.com', $1, $2) RETURNING id`, name, []byte(name))
	}
	add("one")
	if _, err := h.svc.IssueRecoveryURL(bg, "anna@example.com"); err != nil {
		t.Errorf("the only one: %v", err)
	}
	add("two")
	if _, err := h.svc.IssueRecoveryURL(bg, "anna@example.com"); err == nil || !strings.Contains(err.Error(), "several accounts") {
		t.Errorf("two of them: %v", err)
	}
}
