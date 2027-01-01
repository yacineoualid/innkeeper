// SPDX-License-Identifier: AGPL-3.0-only

package notices

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	brandv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/brand/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	noticev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/notice/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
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
		sent, err = h.svc.Send(bg, tx, q, nil, Backups, "Backups: alice needs attention", "It failed.\n")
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

// TestFromTheHost: customers know their host, and not Innkeeper. So what they get comes from the
// host, and answers go there. The staff's own comes from Innkeeper.
func TestFromTheHost(t *testing.T) {
	h := newHarness(t)
	h.saveRelay("s3cret")
	customer := uuid.MustParse("00000000-0000-0000-0000-0000000000bb")
	host := suspend.Host{Name: "Ada Hosting", Email: "hello@ada.example", Language: "de"}
	var asked []uuid.UUID
	h.svc.cfg.Host = func(_ context.Context, _ *db.Queries, of uuid.UUID) (suspend.Host, error) {
		asked = append(asked, of)
		return host, nil
	}
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		for _, tell := range []func(context.Context, pgx.Tx, *db.Queries, uuid.UUID, string, string) (bool, error){h.svc.Tell, h.svc.TellInTheirs} {
			if ok, err := tell(bg, tx, q, customer, "A letter", "Words.\n"); err != nil || !ok {
				t.Errorf("tell: %v, %v", ok, err)
			}
		}
		_, err := h.svc.TellOwners(bg, tx, q, nil, "For the staff", "Words.\n")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, e := range h.events {
		if err := h.svc.Subscribers()[0].Handle(bg, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(
		h.svc.Deliver(bg, brands.First, mailer.Email{To: "new@example.org", Subject: "An invitation", Text: "Words.\n"}),
		h.svc.Deliver(bg, brands.First, mailer.Email{To: "new@example.org", From: "Somebody", ReplyTo: "somebody@example.org", Subject: "Who says who it is from", Text: "Words.\n"}),
		h.svc.SendTest(bg, "olive@example.org"),
	); err != nil {
		t.Fatal(err)
	}
	// Without a host whom people know, it is Innkeeper.
	host = suspend.Host{}
	if err := h.svc.Deliver(bg, brands.First, mailer.Email{To: "new@example.org", Subject: "Another invitation", Text: "Words.\n"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range h.relay.Emails() {
		got = append(got, m.To+": "+m.Header.Get("Subject")+" | "+m.Header.Get("From")+" | "+m.Header.Get("Reply-To"))
	}
	want := []string{
		`cleo@example.org: A letter | "Ada Hosting" <panel@example.com> | <hello@ada.example>`,
		`cleo@example.org: A letter | "Ada Hosting" <panel@example.com> | <hello@ada.example>`,
		`olive@example.org: For the staff | "Innkeeper" <panel@example.com> | `,
		`new@example.org: An invitation | "Ada Hosting" <panel@example.com> | <hello@ada.example>`,
		`new@example.org: Who says who it is from | "Somebody" <panel@example.com> | <somebody@example.org>`,
		`olive@example.org: Innkeeper: a test email | "Innkeeper" <panel@example.com> | `,
		`new@example.org: Another invitation | "Innkeeper" <panel@example.com> | `,
	}
	if !slices.Equal(got, want) {
		t.Errorf("emails\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Each has a second form, in which who writes is at the top.
	for i, m := range h.relay.Emails() {
		name := []string{"Ada Hosting", "Ada Hosting", "Innkeeper", "Ada Hosting", "Somebody", "Innkeeper", "Innkeeper"}[i]
		if !strings.Contains(m.HTML, ">"+name+"</td>") || m.Text == "" {
			t.Errorf("email %d looks like\n%s", i, m.HTML)
		}
	}
	if slices.Contains(asked[:3], uuid.Nil) || !slices.Contains(asked, uuid.Nil) {
		t.Errorf("asked who hosts %v", asked)
	}
	for i, end := range []string{
		"You get this email, whichever emails you chose, as an owner of Customer at https://panel.example.com.\n",
		"Sie bekommen diese E-Mail, gleich welche E-Mails Sie gewählt haben, weil Ihnen das Kundenkonto „Customer“ bei https://panel.example.com gehört.\n",
	} {
		if text := h.events[i].Data["text"]; text != "Words.\n\n"+end {
			t.Errorf("text %d: %q", i, text)
		}
	}
}

// TestOfABrand: whatever goes to somebody of a brand comes from it, and leads to its address, whether or
// not whoever wrote it thought of that (ADR-0067, decision 18). The staff's own does not.
func TestOfABrand(t *testing.T) {
	h := newHarness(t)
	h.saveRelay("s3cret")
	customer := uuid.MustParse("00000000-0000-0000-0000-0000000000bb")
	var blue uuid.UUID
	if err := h.st.Pool().QueryRow(bg, `INSERT INTO brands (seller_id, name, host, email, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', 'hello@blue.example', now(), now()) RETURNING id`).Scan(&blue); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, `UPDATE organizations SET brand_id = $1 WHERE id = $2`, blue, customer); err != nil {
		t.Fatal(err)
	}
	h.svc.cfg.Host = func(ctx context.Context, q *db.Queries, of uuid.UUID) (suspend.Host, error) {
		s, err := brands.SellerFor(ctx, q, db.Seller{LegalName: "Ada Hosting", Email: "hello@ada.example"}, of)
		return suspend.Host{Name: cmp.Or(s.TradeName, s.LegalName), Email: s.Email}, err
	}
	const text = "Look here: https://panel.example.com/panel/news.\n"
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		_, err := h.svc.Tell(bg, tx, q, customer, "News", text)
		_, err2 := h.svc.TellOwners(bg, tx, q, nil, "For the staff", text)
		return errors.Join(err, err2)
	}); err != nil {
		t.Fatal(err)
	}
	for _, e := range h.events {
		if err := h.svc.Subscribers()[0].Handle(bg, e); err != nil {
			t.Fatal(err)
		}
	}
	all, err := h.svc.cfg.Brands.All(bg, h.st.Queries())
	if err := errors.Join(err,
		h.svc.Deliver(bg, blue, mailer.Email{To: "new@example.org", Subject: "An invitation", Text: text}),
		h.svc.Deliver(bg, blue, mailer.Email{To: "new@example.org", From: "Ada Hosting", ReplyTo: "tickets@blue.example", Subject: "Forgotten", Text: text}),
		h.svc.Deliver(bg, brands.First, mailer.Email{To: "new@example.org", Subject: "Another invitation", Text: text}),
		h.svc.SendTestOf(bg, brands.Pick(all, blue), "olive@example.org"),
	); err != nil {
		t.Fatal(err)
	}
	// What an email asks for is a button there, also if nobody said so, and leads to the same address.
	for i, want := range []string{
		`href="https://panel.blue.example/panel/news" style="display:inline-block`, `href="https://panel.example.com/panel/news" style="display:inline-block`,
	} {
		if m := h.relay.Emails()[i]; !strings.Contains(m.HTML, want) || !strings.Contains(m.HTML, ">Open it</a>") {
			t.Errorf("email %d looks like\n%s", i, m.HTML)
		}
	}
	var got []string
	for _, m := range h.relay.Emails() {
		at := "nowhere"
		for _, url := range []string{"https://panel.example.com", "https://panel.blue.example"} {
			if strings.Contains(m.Text, url) {
				at = strings.TrimPrefix(at+" "+url, "nowhere ")
			}
		}
		got = append(got, m.To+": "+m.Header.Get("Subject")+" | "+m.Header.Get("From")+" | "+m.Header.Get("Reply-To")+" | "+at)
	}
	want := []string{
		`cleo@example.org: News | "Blue" <panel@example.com> | <hello@blue.example> | https://panel.blue.example`,
		`olive@example.org: For the staff | "Innkeeper" <panel@example.com> |  | https://panel.example.com`,
		`new@example.org: An invitation | "Blue" <panel@example.com> | <hello@blue.example> | https://panel.blue.example`,
		`new@example.org: Forgotten | "Blue" <panel@example.com> | <tickets@blue.example> | https://panel.blue.example`,
		`new@example.org: Another invitation | "Ada Hosting" <panel@example.com> | <hello@ada.example> | https://panel.example.com`,
		`olive@example.org: Blue: a test email | "Blue" <panel@example.com> | <hello@blue.example> | https://panel.blue.example`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("emails\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestSenderOfABrand: a brand can have an address and a relay of its own. What came of its emails says
// nothing of those of the installation.
func TestSenderOfABrand(t *testing.T) {
	h := newHarness(t)
	h.saveRelay("s3cret")
	staff := brands.New(h.svc.cfg.Brands, brands.Config{Now: func() time.Time { return h.now }, Events: &h.events, Domains: noDomains{}, Keyring: h.svc.cfg.Keyring, SendTest: h.svc.SendTestOf})
	var olive uuid.UUID
	if err := h.st.Pool().QueryRow(bg, `SELECT id FROM users WHERE email = 'olive@example.org'`).Scan(&olive); err != nil {
		t.Fatal(err)
	}
	ctx := auth.WithPrincipal(bg, &auth.Principal{UserID: olive, Email: "olive@example.org", Role: auth.RoleOwner})
	made, err := staff.CreateBrand(ctx, &brandv1.CreateBrandRequest{Name: "Blue", Host: "panel.blue.example"})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetBrand().GetId()
	set := func(s *brandv1.Sender, password string) (*brandv1.Sender, error) {
		r, err := staff.SetSender(ctx, &brandv1.SetSenderRequest{Id: id, Sender: s, Password: password})
		return r.GetBrand().GetSender(), err
	}
	test := func() error {
		_, err := staff.SendTest(ctx, &brandv1.SendTestRequest{Id: id})
		return err
	}
	read := func() *brandv1.Sender {
		t.Helper()
		r, err := staff.ListBrands(ctx, &brandv1.ListBrandsRequest{})
		if err != nil || len(r.GetBrands()) != 2 {
			t.Fatal(r, err)
		}
		return r.GetBrands()[1].GetSender()
	}

	// By the relay of the installation, from an address of its own.
	if s, err := set(&brandv1.Sender{Address: "panel@blue.example"}, ""); err != nil || s.GetHost() != "" || s.GetAddress() != "panel@blue.example" {
		t.Fatalf("%v, %v", s, err)
	}
	if err := test(); err != nil {
		t.Fatal(err)
	}
	if got := h.relay.Emails(); len(got) != 1 || got[0].Header.Get("From") != `"Blue" <panel@blue.example>` {
		t.Fatalf("emails %+v", got)
	}
	if !read().GetSentAt().AsTime().Equal(h.now) || h.status().GetSentAt() != nil {
		t.Errorf("it was sent %v; by the installation %v", read().GetSentAt(), h.status().GetSentAt())
	}

	// By one of its own, which has another password than that of the installation.
	other := mailertest.New(t, false)
	h.svc.cfg.Roots = other.Roots
	other.Set(func(r *mailertest.How) { r.User, r.Password = "blue", "h1dden" })
	own := func() *brandv1.Sender {
		return &brandv1.Sender{Address: "panel@blue.example", Host: "127.0.0.1", Port: uint32(other.Port), User: "blue"} //nolint:gosec // a port
	}
	if _, err := set(own(), ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("without a password: %v", err)
	}
	if s, err := set(own(), "h1dden"); err != nil || !s.GetHasPassword() || s.GetSentAt() != nil {
		t.Fatalf("%v, %v", s, err)
	}
	if err := test(); err != nil {
		t.Fatal(err)
	}
	if len(h.relay.Emails()) != 1 || len(other.Emails()) != 1 {
		t.Errorf("%d by the first, %d by its own", len(h.relay.Emails()), len(other.Emails()))
	}
	// The password stays for the same relay, and goes to no other.
	again := own()
	again.Address = "hello@blue.example"
	if s, err := set(again, ""); err != nil || !s.GetHasPassword() {
		t.Errorf("another address: %v, %v", s, err)
	}
	again.Host = "relay.thief.example"
	if _, err := set(again, ""); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "again") {
		t.Errorf("another relay: %v", err)
	}
	var sealed []byte
	if err := h.st.Pool().QueryRow(bg, `SELECT password_sealed FROM brand_senders`).Scan(&sealed); err != nil || strings.Contains(string(sealed), "h1dden") {
		t.Errorf("the password lies open, %v", err)
	}

	// What is wrong is said there, and nobody's address that is refused is.
	other.Set(func(r *mailertest.How) { r.Refuse["RCPT"] = "550 5.1.1 Nobody" })
	if err := test(); err == nil || read().GetProblem() != "" {
		t.Errorf("a refused address: %v, and it says %q", err, read().GetProblem())
	}
	other.Set(func(r *mailertest.How) { delete(r.Refuse, "RCPT"); r.Refuse["MAIL"] = "553 5.7.1 Not yours" })
	if err := test(); err == nil || !strings.Contains(read().GetProblem(), "does not take emails from hello@blue.example") {
		t.Errorf("%v, and it says %q", err, read().GetProblem())
	}
	if s := h.status(); s.GetProblem() != "" {
		t.Errorf("of the installation it says %q", s.GetProblem())
	}

	// And back to that of the installation.
	if s, err := set(&brandv1.Sender{}, ""); err != nil || s != nil {
		t.Errorf("without one: %v, %v", s, err)
	}
	if _, err := staff.SetSender(ctx, &brandv1.SetSenderRequest{Id: brands.First.String(), Sender: &brandv1.Sender{Address: "a@example.com"}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("of the first: %v", err)
	}
	for _, bad := range []*brandv1.Sender{{Address: "nobody"}, {User: "blue"}, {Host: "relay.example.com"}, {Host: "relay.example.com", Address: "a@example.com", Port: 70000}, {Address: "a@example.com\r\nBcc: x@example.com"}} {
		if _, err := set(bad, "x"); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

type noDomains struct{}

func (noDomains) LookAtNames(context.Context, *db.Queries, []string) ([]*hostingv1.NameServer, error) {
	return nil, nil
}
func (noDomains) MayBePanel(context.Context, *db.Queries, string) error { return nil }
func (noDomains) PanelAddresses(context.Context, *db.Queries) ([]netip.Addr, error) {
	return nil, nil
}

func (noDomains) PanelLeads(context.Context, string, []netip.Addr) (bool, []string, string, error) {
	return true, nil, "", nil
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
	if len(got) != 2 || got[0].To != "olive@example.org" || got[1].To != "sam@example.org" || !strings.HasPrefix(got[0].Text, "It failed.\n\nYou get this email as one of those who run Innkeeper at https://panel.example.com. ") || got[0].Header.Get("Subject") != "Backups: alice needs attention" {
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

// TestChoices: what people want to hear about, and whom that concerns
// (ADR-0034, decision 20).
func TestChoices(t *testing.T) {
	h := newHarness(t)
	h.saveRelay("s3cret")
	customer := uuid.MustParse("00000000-0000-0000-0000-0000000000bb")
	as := func(name string) context.Context {
		var id uuid.UUID
		if err := h.st.Pool().QueryRow(bg, "SELECT id FROM users WHERE email LIKE $1", name+"%").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return auth.WithPrincipal(bg, &auth.Principal{UserID: id})
	}
	if _, err := h.st.Pool().Exec(bg, `INSERT INTO users (email, name, webauthn_handle) VALUES ('mia@example.org', 'Mia', '6')`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, `INSERT INTO memberships (user_id, organization_id, role)
		SELECT id, $1::uuid, 'member' FROM users WHERE email LIKE 'mia%' OR email LIKE 'olive%'`, customer); err != nil {
		t.Fatal(err)
	}
	offered := func(name string) string {
		t.Helper()
		res, err := h.svc.ListNoticeChoices(as(name), &noticev1.ListNoticeChoicesRequest{})
		if err != nil || !res.GetEmails() {
			t.Fatalf("%v, %v", res, err)
		}
		var out []string
		for _, p := range res.GetPlaces() {
			at := "host"
			if p.GetCustomerId() != "" {
				at = p.GetCustomerName()
			}
			for _, c := range p.GetChoices() {
				mark := "-"
				if c.GetWanted() {
					mark = "+"
				}
				at += " " + mark + strings.ToLower(strings.TrimPrefix(c.GetKind().String(), "NOTICE_KIND_"))
			}
			out = append(out, at)
		}
		return strings.Join(out, "; ")
	}
	set := func(name, at string, kind noticev1.NoticeKind, wanted bool) error {
		_, err := h.svc.SetNoticeChoice(as(name), &noticev1.SetNoticeChoiceRequest{CustomerId: at, Kind: kind, Wanted: wanted})
		return err
	}
	const sites, backups, servers = noticev1.NoticeKind_NOTICE_KIND_SITES, noticev1.NoticeKind_NOTICE_KIND_BACKUPS, noticev1.NoticeKind_NOTICE_KIND_SERVERS
	for name, want := range map[string]string{
		"olive":  "host +sites +space +limits +mail +backups +servers +updates +reports +billing +tickets_trouble +tickets_billing +tickets_other +tickets_mine; Customer -sites -space -limits -mail -backups",
		"billie": "host +billing +tickets_billing +tickets_other +tickets_mine",
		"cleo":   "Customer +sites +space +limits +mail +backups",
		"mia":    "Customer -sites -space -limits -mail -backups",
	} {
		if got := offered(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	for _, err := range []error{
		set("mia", customer.String(), sites, true), set("cleo", customer.String(), backups, false), set("olive", "", servers, false),
		set("olive", "", servers, true), set("sam", "", servers, false),
	} {
		if err != nil {
			t.Error(err)
		}
	}
	if got := offered("mia") + offered("cleo") + offered("sam"); got != "Customer +sites -space -limits -mail -backupsCustomer +sites +space +limits +mail -backupshost +sites +space +limits +mail +backups -servers +updates +reports +tickets_trouble +tickets_other +tickets_mine" {
		t.Errorf("then %q", got)
	}
	for what, err := range map[string]error{
		"another customer": set("cleo", uuid.NewString(), sites, true), "no ID": set("cleo", "x", sites, true),
		"as staff": set("cleo", "", sites, true), "without emails": set("billie", "", sites, true), "without reports": set("billie", "", noticev1.NoticeKind_NOTICE_KIND_REPORTS, true),
	} {
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", what, err)
		}
	}
	if err := set("cleo", customer.String(), servers, true); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a customer about servers: %v", err)
	}

	// Those are who gets an email.
	send := func(at *uuid.UUID, k Kind) string {
		t.Helper()
		h.events = nil
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
			_, err := h.svc.Send(bg, tx, q, at, k, "S", "T\n")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		had := len(h.relay.Emails())
		for _, e := range h.events {
			if err := h.svc.deliver(bg, e); err != nil {
				t.Fatal(err)
			}
		}
		var out []string
		for _, m := range h.relay.Emails()[had:] {
			name, _, _ := strings.Cut(m.To, "@")
			out = append(out, name)
			if strings.Contains(m.Text, "about the projects of Customer at https://panel.example.com.") != (at != nil) {
				t.Errorf("%s got %q", name, m.Text)
			}
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct {
		at   *uuid.UUID
		kind Kind
		want string
	}{{nil, Servers, "olive"}, {nil, Backups, "olive sam"}, {nil, Reports, "olive sam"}, {&customer, Sites, "cleo mia"}, {&customer, Space, "cleo"}, {&customer, Backups, ""}, {&customer, Reports, ""}} {
		if got := send(c.at, c.kind); got != c.want {
			t.Errorf("about %s: %q, want %q", c.kind, got, c.want)
		}
	}
	// Whoever changed their mind, or left, meanwhile gets none.
	send(&customer, Sites)
	had := len(h.relay.Emails())
	if err := set("mia", customer.String(), sites, false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Pool().Exec(bg, "DELETE FROM memberships WHERE organization_id = $1 AND role = 'owner'", customer); err != nil {
		t.Fatal(err)
	}
	for _, e := range h.events {
		if err := h.svc.deliver(bg, e); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.relay.Emails()[had:]; len(got) != 0 {
		t.Errorf("still sent: %v", got)
	}
	// An event from before an update of Innkeeper goes to the staff.
	p, _ := auth.PrincipalFrom(as("sam"))
	if err := h.svc.deliver(bg, jobs.Event{Subject: p.UserID.String(), Data: map[string]string{"subject": "S", "text": "T"}}); err != nil || len(h.relay.Emails()) != had+1 {
		t.Errorf("an old event: %v", err)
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

// TestReseller: whoever answers the customers of a reseller hears of their tickets, and chooses that
// (ADR-0068, decision 19).
func TestReseller(t *testing.T) {
	h := newHarness(t)
	h.saveRelay("s3cret")
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := h.st.Pool().QueryRow(bg, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	agency := one(`INSERT INTO organizations (name, kind) VALUES ('Agency', 'customer') RETURNING id`)
	plan := one(`INSERT INTO plans (name, created_at, updated_at) VALUES ('Large', now(), now()) RETURNING id`)
	plan = one(`INSERT INTO reseller_plans (name, largest_id, created_at, updated_at) VALUES ('Much', $1, now(), now()) RETURNING id`, plan)
	one(`INSERT INTO resellers (organization_id, plan_id, since) VALUES ($1, $2, now()) RETURNING organization_id`, agency, plan)
	people := map[string]uuid.UUID{}
	for name, role := range map[string]string{"rosa": "owner", "max": "member", "lea": "read_only"} {
		people[name] = one(`INSERT INTO users (email, name, webauthn_handle) VALUES ($1 || '@example.org', $1, $2) RETURNING id`, name, []byte(name))
		one(`INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, $3) RETURNING user_id`, people[name], agency, role)
	}
	as := func(name string) context.Context {
		return auth.WithPrincipal(bg, &auth.Principal{UserID: people[name]})
	}
	for name, want := range map[string]int{"rosa": 9, "max": 9, "lea": 5} {
		res, err := h.svc.ListNoticeChoices(as(name), &noticev1.ListNoticeChoicesRequest{})
		if err != nil || len(res.GetPlaces()) != 1 || len(res.GetPlaces()[0].GetChoices()) != want {
			t.Errorf("%s: %v, %v", name, res, err)
		}
	}
	send := func(to uuid.UUID, k Kind) string {
		t.Helper()
		h.events = nil
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
			_, err := h.svc.SendToReseller(bg, tx, q, agency, to, k, "Carl asks", "Hello\n")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		had := len(h.relay.Emails())
		for _, e := range h.events {
			if err := h.svc.deliver(bg, e); err != nil {
				t.Fatal(err)
			}
		}
		var out []string
		for _, m := range h.relay.Emails()[had:] {
			name, _, _ := strings.Cut(m.To, "@")
			out = append(out, name)
			if !strings.Contains(m.Text, "one of those who look after the customers of Agency") || !strings.Contains(m.Text, "/console/account") {
				t.Errorf("%s got %q", name, m.Text)
			}
		}
		return strings.Join(out, " ")
	}
	if got := send(uuid.Nil, TicketsOther); got != "max rosa" {
		t.Errorf("a ticket is told to %q", got)
	}
	if _, err := h.svc.SetNoticeChoice(as("max"), &noticev1.SetNoticeChoiceRequest{CustomerId: agency.String(), Kind: noticev1.NoticeKind_NOTICE_KIND_TICKETS_OTHER}); err != nil {
		t.Fatal(err)
	}
	if got := send(uuid.Nil, TicketsOther) + ", " + send(people["max"], TicketsMine) + ", " + send(people["lea"], TicketsMine); got != "rosa, max, " {
		t.Errorf("then %q", got)
	}
	_, err := h.svc.SetNoticeChoice(as("lea"), &noticev1.SetNoticeChoiceRequest{CustomerId: agency.String(), Kind: noticev1.NoticeKind_NOTICE_KIND_TICKETS_OTHER, Wanted: true})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("Lea chooses: %v", err)
	}

	// Of their sales, only their owners hear, once there are any (ADR-0069, decision 19).
	billing := func(name string, wanted bool) error {
		_, err := h.svc.SetNoticeChoice(as(name), &noticev1.SetNoticeChoiceRequest{CustomerId: agency.String(), Kind: noticev1.NoticeKind_NOTICE_KIND_BILLING, Wanted: wanted})
		return err
	}
	if got := send(uuid.Nil, Billing); got != "" || connect.CodeOf(billing("rosa", false)) != connect.CodeNotFound {
		t.Errorf("without a firm, sales are told to %q", got)
	}
	one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ('Agency', '{x}', 'Dublin', 'IE', 'EUR', $1, now(), now()) RETURNING id`, agency)
	if got := send(uuid.Nil, Billing); got != "rosa" || connect.CodeOf(billing("max", true)) != connect.CodeNotFound {
		t.Errorf("sales are told to %q", got)
	}
	for name, want := range map[string]int{"rosa": 10, "max": 9} {
		res, err := h.svc.ListNoticeChoices(as(name), &noticev1.ListNoticeChoicesRequest{})
		if err != nil || len(res.GetPlaces()[0].GetChoices()) != want {
			t.Errorf("%s: %v, %v", name, res, err)
		}
	}
	// They have books once they are no reseller any more, too, and money may still come.
	if _, err := h.st.Pool().Exec(bg, `DELETE FROM resellers`); err != nil {
		t.Fatal(err)
	}
	if got := send(uuid.Nil, Billing); got != "rosa" {
		t.Errorf("of a former reseller, sales are told to %q", got)
	}
	if err := billing("rosa", false); err != nil {
		t.Fatal(err)
	}
	if got := send(uuid.Nil, Billing); got != "" {
		t.Errorf("sales are told to %q, who does not want it", got)
	}
}
