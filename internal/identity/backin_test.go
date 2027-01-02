// SPDX-License-Identifier: AGPL-3.0-only

package identity_test

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/descope/virtualwebauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// post stands for the job runner and the email relay.
type post struct {
	t      *testing.T
	store  *store.Store
	clock  *clock
	backIn *identity.BackIn

	mu     sync.Mutex
	relay  bool
	events []jobs.Event
	mails  []mail
}

type mail struct{ to, subject, text string }

func newPost(t *testing.T, st *store.Store, book *brands.Book, clk *clock) *post {
	p := &post{t: t, store: st, clock: clk}
	p.backIn = identity.NewBackIn(st, book, identity.Mail{
		Events: p,
		Emails: func(context.Context, *db.Queries) (bool, error) {
			p.mu.Lock()
			defer p.mu.Unlock()
			return p.relay, nil
		},
		Send: func(_ context.Context, _ uuid.UUID, m mailer.Email) error {
			p.mails = append(p.mails, mail{m.To, m.Subject, m.Text})
			return nil
		},
	}, clk.Now, slog.New(slog.DiscardHandler))
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.backIn.Run(ctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	return p
}

func (p *post) Publish(_ context.Context, _ pgx.Tx, e jobs.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	e.At = p.clock.Now()
	p.events = append(p.events, e)
	return nil
}

// deliver waits for a number of events, and returns the emails they make.
func (p *post) deliver(n int) []mail {
	p.t.Helper()
	var events []jobs.Event
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		if len(p.events) >= n || time.Now().After(deadline) {
			events, p.events = p.events, nil
			p.mu.Unlock()
			break
		}
		p.mu.Unlock()
	}
	if len(events) != n {
		p.t.Fatalf("%d events, want %d: %v", len(events), n, events)
	}
	p.mails = nil
	for _, e := range events {
		for _, v := range e.Data {
			if strings.Contains(v, "token") {
				p.t.Errorf("a job has a link: %v", e)
			}
		}
		p.committed(e)
		if err := p.backIn.Subscribers()[0].Handle(bg, e); err != nil {
			p.t.Fatal(err)
		}
	}
	return p.mails
}

// committed waits until the transaction that published a request for a way back
// in has ended: the job runner starts a job only then.
func (p *post) committed(e jobs.Event) {
	p.t.Helper()
	table := map[string]string{"identity.recovery": "recovery_requests", "identity.address": "address_requests"}[e.Type]
	if table == "" {
		return // about somebody who is there already
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		var there bool
		if err := p.store.Pool().QueryRow(bg, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, e.Subject).Scan(&there); err != nil {
			p.t.Fatal(err)
		}
		if there {
			return
		}
	}
	p.t.Fatalf("the request %s never came", e.Subject)
}

var recoveryLink = regexp.MustCompile(regexp.QuoteMeta(publicURL) + `/recover#token=([A-Za-z0-9_-]+)`)

// backInLink returns the token in an email.
func backInLink(t *testing.T, m mail) string {
	t.Helper()
	found := recoveryLink.FindStringSubmatch(m.text)
	if found == nil {
		t.Fatalf("no link in %q", m.text)
	}
	return found[1]
}

func (h *harness) sql(query string, args ...any) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.store.Pool().QueryRow(bg, query, args...).Scan(&id); err != nil {
		h.t.Fatalf("%s: %v", query, err)
	}
	return id
}

// customer adds a customer with somebody in it.
func (h *harness) customer(name, email, role string) (customer, user uuid.UUID) {
	h.t.Helper()
	customer = h.sql(`INSERT INTO organizations (name, kind) VALUES ($1, 'customer') RETURNING id`, name)
	user = h.sql(`INSERT INTO users (email, email_confirmed_at, name, webauthn_handle) VALUES ($1, now(), $1, $2) RETURNING id`, email, []byte(email+strings.Repeat("-", 64-len(email))))
	h.sql(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, $3) RETURNING user_id`, customer, user, role)
	return customer, user
}

// recover uses a link in a new browser, up to the end.
func (h *harness) recover(token string) (*browser, passkey, error) {
	h.t.Helper()
	b := h.browser()
	res, err := b.recovery.BeginRecovery(bg, &identityv1.BeginRecoveryRequest{Token: token})
	if err != nil {
		return b, passkey{}, err
	}
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		h.t.Fatal(err)
	}
	pk := newPasskey([]byte(opts.UserID))
	_, err = b.recovery.FinishRecovery(bg, &identityv1.FinishRecoveryRequest{CeremonyId: res.GetCeremonyId(), CredentialJson: pk.register(panel, opts)})
	return b, pk, err
}

func TestBackInByEmail(t *testing.T) {
	h := newHarness(t)
	h.createFirstAdmin(h.browser())
	customer, anna := h.customer("Annas Bakery", "anna@example.com", "owner")
	anon := h.browser().recovery
	ask := func(email string) error {
		_, err := anon.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: email})
		return err
	}
	emails := func(want bool) {
		t.Helper()
		res, err := anon.GetRecoveryOptions(bg, &identityv1.GetRecoveryOptionsRequest{})
		if err != nil || res.GetEmails() != want {
			t.Errorf("emails: %v, %v", res, err)
		}
	}

	// Without a relay, that is the answer for everybody.
	emails(false)
	wantCode(t, "without a relay", ask("anna@example.com"), connect.CodeFailedPrecondition)
	wantCode(t, "without a relay, unknown", ask("nobody@example.com"), connect.CodeFailedPrecondition)
	h.post.relay = true
	emails(true)
	wantCode(t, "no address", ask("anna"), connect.CodeInvalidArgument)

	// Whoever is unknown, or cannot sign in, gets the same answer and no email.
	h.sql(`INSERT INTO users (email, name, webauthn_handle, disabled_at) VALUES ('gone@example.com', 'Gone', 'gone', now()) RETURNING id`)
	for _, email := range []string{"nobody@example.com", "gone@example.com", "Anna@Example.com"} {
		if err := ask(email); err != nil {
			t.Errorf("%s: %v", email, err)
		}
	}
	mails := h.post.deliver(1)
	if len(mails) != 1 || mails[0].to != "anna@example.com" || !strings.Contains(mails[0].text, "Somebody asked for a way back") {
		t.Fatalf("emails: %v", mails)
	}
	first := backInLink(t, mails[0])
	if err := ask("anna@example.com"); err != nil {
		t.Fatal(err)
	}
	second := backInLink(t, h.post.deliver(1)[0])

	b, pk, err := h.recover(first)
	if err != nil {
		t.Fatalf("recover: %v", err)
	}
	if me := b.me(t); me.GetUser().GetId() != anna.String() || len(me.GetCustomers()) != 1 || me.GetRole() != "" {
		t.Errorf("signed in as %v", me)
	}
	// They are told, and neither link works any longer.
	mails = h.post.deliver(1)
	if len(mails) != 1 || mails[0].to != "anna@example.com" || !strings.Contains(mails[0].text, "from the address 127.0.0.1") || strings.Contains(mails[0].text, "token=") {
		t.Errorf("told: %v", mails)
	}
	for name, token := range map[string]string{"used": first, "other": second} {
		_, _, err := h.recover(token)
		wantCode(t, name+" link", err, connect.CodeNotFound)
	}
	if err := h.browser().signIn(t, pk); err != nil {
		t.Errorf("sign in: %v", err)
	}

	// The third in an hour is the last. That is not said either.
	for range 3 {
		if err := ask("anna@example.com"); err != nil {
			t.Error(err)
		}
	}
	late := backInLink(t, h.post.deliver(1)[0])
	h.clock.Advance(identity.EmailedRecoveryTTL + time.Second)
	_, _, err = h.recover(late)
	wantCode(t, "after half an hour", err, connect.CodeNotFound)

	// A customer that wants no links by email: they learn whom to ask.
	h.clock.Advance(time.Hour)
	h.sql(`UPDATE organizations SET email_recovery = false WHERE id = $1 RETURNING id`, customer)
	if err := ask("anna@example.com"); err != nil {
		t.Fatal(err)
	}
	mails = h.post.deliver(1)
	if !strings.Contains(mails[0].text, "Annas Bakery has decided that nobody gets back in by email alone") || recoveryLink.MatchString(mails[0].text) {
		t.Errorf("a customer without: %q", mails[0].text)
	}
	h.logged(t, audit.ActionRecoveryRequested, audit.ActionRecoveryCompleted)
}

// TestStaffGetNoLinks: a mailbox does not open the server.
func TestStaffGetNoLinks(t *testing.T) {
	h := newHarness(t)
	h.createFirstAdmin(h.browser())
	h.post.relay = true
	_, anna := h.customer("Annas Bakery", "anna@example.com", "owner")
	host := h.sql(`SELECT id FROM organizations WHERE kind = 'host'`)
	for _, email := range []string{"ada@example.com", "anna@example.com"} {
		if _, err := h.browser().recovery.RequestRecovery(bg, &identityv1.RequestRecoveryRequest{Email: email}); err != nil {
			t.Fatal(err)
		}
	}
	mails := h.post.deliver(2)
	if mails[0].to != "ada@example.com" || recoveryLink.MatchString(mails[0].text) || !strings.Contains(mails[0].text, "recovery-url --email ada@example.com") {
		t.Errorf("staff got %v", mails[0])
	}
	// Anna joins the staff with a link in her mailbox: it is worth nothing now.
	token := backInLink(t, mails[1])
	res, err := h.browser().recovery.BeginRecovery(bg, &identityv1.BeginRecoveryRequest{Token: token})
	if err != nil {
		t.Fatal(err)
	}
	h.sql(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'support') RETURNING user_id`, host, anna)
	_, _, err = h.recover(token)
	wantCode(t, "begin as staff", err, connect.CodeNotFound)
	opts, err := virtualwebauthn.ParseAttestationOptions(res.GetCreationOptionsJson())
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.browser().recovery.FinishRecovery(bg, &identityv1.FinishRecoveryRequest{
		CeremonyId: res.GetCeremonyId(), CredentialJson: newPasskey([]byte(opts.UserID)).register(panel, opts),
	})
	wantCode(t, "finish as staff", err, connect.CodeNotFound)
	// One from the server still lets them in, and they are told of it.
	u, err := h.svc.IssueRecoveryURL(bg, "anna@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.recover(recoveryLink.FindStringSubmatch(u)[1]); err != nil {
		t.Errorf("a link from the server: %v", err)
	}
	if mails = h.post.deliver(1); mails[0].to != "anna@example.com" {
		t.Errorf("told %v", mails)
	}
}

func TestPlainName(t *testing.T) {
	for name, want := range map[string]string{
		"Anna": "Anna", "Dr. Bert Bike": "Dr. Bert Bike", "Anna B.": "Anna B.",
		"evil.example": "Somebody", "Go to https://x": "Somebody", "www.x": "Somebody", "Visit Evil.COM now": "Somebody",
	} {
		if got := identity.PlainName(&name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if identity.PlainName(nil) != "Somebody" {
		t.Error("somebody who is gone")
	}
}
