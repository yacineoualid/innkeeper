// SPDX-License-Identifier: AGPL-3.0-only

package notices

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer/mailertest"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

type events []jobs.Event

func (e *events) Publish(_ context.Context, _ pgx.Tx, ev jobs.Event) error {
	ev.At = time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	*e = append(*e, ev)
	return nil
}

type harness struct {
	t      *testing.T
	st     *store.Store
	svc    *Service
	setup  *setup.Service
	relay  *mailertest.Relay
	events events
	now    time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	kek := make([]byte, secrets.KeySize)
	_, _ = rand.Read(kek)
	keyring, err := secrets.NewKeyring(kek)
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, st: storetest.New(t), relay: mailertest.New(t, false), now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	log := slog.New(slog.DiscardHandler)
	h.svc = New(h.st, Config{Keyring: keyring, Events: &h.events, PublicURL: "https://panel.example.com", Now: func() time.Time { return h.now }, Roots: h.relay.Roots}, log)
	h.setup = setup.New(h.st, keyring, setup.Config{Now: func() time.Time { return h.now }}, log)
	if _, err := h.st.Pool().Exec(bg, `
INSERT INTO organizations (id, name, kind) VALUES ('00000000-0000-0000-0000-0000000000aa', 'Host', 'host'), ('00000000-0000-0000-0000-0000000000bb', 'Customer', 'customer');
INSERT INTO users (email, name, webauthn_handle, disabled_at) VALUES
    ('olive@example.org', 'Olive Owner', '1', NULL), ('sam@example.org', 'Sam Sysadmin', '2', NULL), ('billie@example.org', 'Billie Billing', '3', NULL),
    ('gone@example.org', 'Gone Owner', '4', now()), ('cleo@example.org', 'Cleo Customer', '5', NULL);
INSERT INTO memberships (user_id, organization_id, role)
SELECT id, CASE WHEN email LIKE 'cleo%' THEN '00000000-0000-0000-0000-0000000000bb'::uuid ELSE '00000000-0000-0000-0000-0000000000aa'::uuid END,
    CASE left(email, 3) WHEN 'sam' THEN 'sysadmin' WHEN 'bil' THEN 'billing' ELSE 'owner' END
FROM users`); err != nil {
		t.Fatal(err)
	}
	return h
}

// saveRelay puts the relay into the settings, with a password.
func (h *harness) saveRelay(password string) {
	h.t.Helper()
	ip := netip.MustParseAddr("192.0.2.1")
	if err := h.setup.Save(bg, setup.Actor{IP: &ip, Source: "console"}, setup.Input{
		Answers: &setupv1.SetupAnswers{Email: &setupv1.EmailRelay{Host: "127.0.0.1", Port: uint32(h.relay.Port), Sender: "panel@example.com", User: "innkeeper"}}, //nolint:gosec // a port
		Secrets: &setupv1.SetupSecrets{SmtpPassword: &password},
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) send() bool {
	h.t.Helper()
	sent := false
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) (err error) {
		sent, err = h.svc.Send(bg, tx, q, Notice{Subject: "Backups: alice needs attention", Text: "It failed.\n"})
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	return sent
}

func (h *harness) status() *setupv1.EmailStatus {
	h.t.Helper()
	r, err := h.setup.GetSetup(bg, &setupv1.GetSetupRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	return r.GetSetup().GetEmailStatus()
}

func TestNotices(t *testing.T) {
	h := newHarness(t)
	if h.send() || len(h.events) != 0 {
		t.Error("something was sent without a relay")
	}
	h.saveRelay("s3cret")
	if !h.send() || len(h.events) != 2 {
		t.Fatalf("events %v", h.events)
	}
	handle := h.svc.Subscribers()[0].Handle
	for _, e := range h.events {
		if err := handle(bg, e); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(e.Data["text"]+e.Data["subject"], "s3cret") {
			t.Error("the password is in a job")
		}
	}
	got := h.relay.Emails()
	if len(got) != 2 || got[0].To != "olive@example.org" || got[1].To != "sam@example.org" || got[0].Text != "It failed.\n" || got[0].Header.Get("Subject") != "Backups: alice needs attention" {
		t.Fatalf("emails %+v", got)
	}
	if s := h.status(); !s.GetSentAt().AsTime().Equal(h.now) || s.GetProblem() != "" {
		t.Errorf("status %v", s)
	}

	// Whoever is no longer an administrator gets nothing, and it is no error.
	if _, err := h.st.Pool().Exec(bg, "UPDATE memberships SET role = 'support' WHERE user_id = $1", h.events[1].Subject); err != nil {
		t.Fatal(err)
	}
	if err := handle(bg, h.events[1]); err != nil || len(h.relay.Emails()) != 2 {
		t.Errorf("after losing the role: %v", err)
	}

	// A relay that is busy is tried again; one that says no is not.
	h.relay.Set(func(r *mailertest.How) { r.Refuse["MAIL"] = "451 4.3.2 Busy" })
	h.now = h.now.Add(time.Hour)
	err := handle(bg, h.events[0])
	if err == nil || strings.Contains(err.Error(), "JobCancel") {
		t.Errorf("a busy relay: %v", err)
	}
	if s := h.status(); s.GetProblem() != "127.0.0.1 does not take emails from panel@example.com: 451 4.3.2 Busy." || !s.GetFailedAt().AsTime().Equal(h.now) {
		t.Errorf("status %v", s)
	}
	h.relay.Set(func(r *mailertest.How) { r.Refuse["MAIL"] = "553 5.7.1 Not yours" })
	if err := handle(bg, h.events[0]); err == nil || !strings.Contains(err.Error(), "JobCancel") {
		t.Errorf("a refusal: %v", err)
	}
	// Another password may be the right one: what is wrong is told again. While
	// emails get through, it is not.
	told := func() (at *time.Time) {
		if err := h.st.Pool().QueryRow(bg, "SELECT told_at FROM notices").Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if _, err := h.st.Pool().Exec(bg, "UPDATE notices SET told_at = now(), open = true"); err != nil {
		t.Fatal(err)
	}
	h.saveRelay("s3cret")
	if at := told(); at != nil {
		t.Errorf("told at %v", at)
	}
	if _, err := h.st.Pool().Exec(bg, "UPDATE notices SET told_at = now()"); err != nil {
		t.Fatal(err)
	}
	h.saveRelay("s3cret")
	if told() == nil {
		t.Error("told again though emails get through")
	}
	if s := h.status(); s.GetProblem() != "" || s.GetFailedAt() != nil {
		t.Errorf("status after new settings %v", s)
	}
}

// TestRefusedAddress: that one address is refused stays known though others
// work, until it works or nobody has it.
func TestRefusedAddress(t *testing.T) {
	h := newHarness(t)
	h.saveRelay("s3cret")
	refuse := func(answer string) {
		h.relay.Set(func(r *mailertest.How) {
			clear(r.Refuse)
			if answer != "" {
				r.Refuse["RCPT TO:<sam@"] = answer
			}
		})
	}
	refuse("550 5.1.1 No such user")
	if err := h.svc.SendTest(bg, "sam@example.org"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "refused the address sam@example.org: 550") {
		t.Fatal(err)
	}
	if err := h.svc.SendTest(bg, "olive@example.org"); err != nil {
		t.Fatal(err)
	}
	if s := h.status(); !strings.Contains(s.GetProblem(), "sam@example.org") {
		t.Errorf("status %v", s)
	}
	refuse("")
	if err := h.svc.SendTest(bg, "sam@example.org"); err != nil {
		t.Fatal(err)
	}
	if s := h.status(); s.GetProblem() != "" {
		t.Errorf("once it works: %v", s)
	}
	refuse("550 5.1.1 No such user")
	_ = h.svc.SendTest(bg, "sam@example.org")
	if _, err := h.st.Pool().Exec(bg, "UPDATE users SET disabled_at = now() WHERE email LIKE 'sam%'"); err != nil {
		t.Fatal(err)
	}
	if s := h.status(); s.GetProblem() != "" {
		t.Errorf("once nobody has it: %v", s)
	}
}

func TestSendTestWithoutRelay(t *testing.T) {
	h := newHarness(t)
	if err := h.svc.SendTest(bg, "olive@example.org"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "no email relay") {
		t.Error(err)
	}
	h.saveRelay("wrong")
	if err := h.svc.SendTest(bg, "olive@example.org"); err == nil || !strings.Contains(err.Error(), "refused the user name or the password") || strings.Contains(err.Error(), "wrong") {
		t.Error(err)
	}
}
