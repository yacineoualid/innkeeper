// SPDX-License-Identifier: AGPL-3.0-only

package oldbilling

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/billing/v1"
	oldbillingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/oldbilling/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// post is an email that went out.
type post struct{ to, subject, text string }

// posts has the harness send emails, which come into the list that it returns.
func (h *harness) posts(relay *bool, refuse *error) *[]post {
	var out []post
	book := brands.NewBook(h.s.store, "https://panel.ada.example", h.s.log)
	h.s.cfg.Brands, h.s.cfg.InvitationURL = book, identity.InvitationURL(book)
	h.s.cfg.Emails = func(context.Context, *db.Queries) (bool, error) { return *relay, nil }
	h.s.cfg.Send = func(_ context.Context, _ uuid.UUID, to, subject, text string) error {
		if *refuse != nil {
			return *refuse
		}
		out = append(out, post{to, subject, text})
		return nil
	}
	return &out
}

func (h *harness) write(r *oldbillingv1.WriteToOldClientsRequest) error {
	h.t.Helper()
	_, err := h.s.WriteToOldClients(h.ctx, r)
	return err
}

// all of the letters that wait go out.
func (h *harness) mail() (n int) {
	h.t.Helper()
	for {
		more, err := h.s.WriteOne(h.t.Context())
		h.ok("write", err)
		if !more {
			return n
		}
		n++
	}
}

// TestLetters: whoever is here is written to when the host wants it, once, with an invitation unless they get in by themselves.
func TestLetters(t *testing.T) {
	h, _, program := one(t, func(host *whmcstest.Host) {
		for n := 2; n <= 5; n++ {
			c := host.Clients[0]
			c.ID, c.First, c.Email = n, "Client"+number(int64(n)), number(int64(n))+"@shoes.example"
			host.Clients = append(host.Clients, c)
		}
		host.Clients[1].Credit = 700
		host.Invoices = []whmcstest.Invoice{
			bill(90, owed, whmcstest.Line{Kind: "Hosting", For: 1, Text: "Small", Amount: 1000, Due: owed}), bill(91, owed.AddDate(0, 1, 9), whmcstest.Line{Text: "Advice", Amount: 700}),
		}
	})
	relay, refuse := false, error(nil)
	sent := h.posts(&relay, &refuse)
	h.exec(`UPDATE old_billings SET answers = '{"everybody": true}'`)
	unwritten := &oldbillingv1.WriteToOldClientsRequest{To: oldbillingv1.OldLetterTo_OLD_LETTER_TO_UNWRITTEN, Note: "  We are closed on Monday.\r\n"}
	h.code("without a relay", h.write(unwritten), connect.CodeFailedPrecondition, "set up an email relay first")
	relay = true
	h.code("before anybody is here", h.write(unwritten), connect.CodeFailedPrecondition, "nobody to write to")
	h.code("nobody", h.write(&oldbillingv1.WriteToOldClientsRequest{}), connect.CodeInvalidArgument, "say to whom you write")
	h.code("some, and all", h.write(&oldbillingv1.WriteToOldClientsRequest{Numbers: []uint64{1}, To: oldbillingv1.OldLetterTo_OLD_LETTER_TO_SILENT}), connect.CodeInvalidArgument, "say to whom you write")

	// The module has made John, who never signed in, and Client3 has a passkey here. Client4 is one of the firm's own, with a card that did not come.
	john := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'John', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	person := func(email string, of uuid.UUID, confirmed bool) uuid.UUID {
		id := h.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at) VALUES ($1::text, 'P', $1::text::bytea, CASE WHEN $2::boolean THEN now() END) RETURNING id`, email, confirmed)
		h.exec(`INSERT INTO memberships (user_id, organization_id, role, created_at) VALUES ($1, $2, 'owner', '2026-01-01')`, id, of)
		return id
	}
	made := person("john@shoes.example", john, false)
	h.exec(`INSERT INTO elsewhere_clients (program_id, number, customer_id, user_id, email, created_at) VALUES ($1, '1', $2, $3, '', now())`, program, john, made)
	third := h.one(`INSERT INTO organizations (name, kind, brand_id, created_at) SELECT 'Third', 'customer', id, now() FROM brands WHERE host IS NULL RETURNING id`)
	knows := person("three@home.example", third, true)
	h.exec(`INSERT INTO passkeys (id, user_id, credential, created_at) VALUES ('k', $1, '{}', now())`, knows)
	h.exec(`UPDATE old_billings SET answers = jsonb_set(answers, '{clients}', $1)`, `{"3": {"customer": "`+third.String()+`"}}`)
	h.comes()
	h.allCame()
	h.exec(`UPDATE old_clients SET card = 'gone' WHERE client = 4`)
	h.exec(`UPDATE buyers SET language = 'de' WHERE name LIKE 'Client5%'`)

	if l := h.day().GetLetters(); l.GetUnwritten() != 5 || l.GetSent()+l.GetWaiting()+l.GetFailed()+l.GetSilent() != 0 || !l.GetCanSend() {
		t.Errorf("before that: %v", l)
	}
	seen, err := h.s.ReadOldLetter(h.ctx, &oldbillingv1.ReadOldLetterRequest{Number: 1, Note: "Hello again."})
	h.ok("look at a letter", err)
	if seen.GetSubject() == "" || !strings.Contains(seen.GetText(), "until 12 January 2027:\n\nhttps://panel.ada.example/invite#token=…\n") || !strings.Contains(seen.GetText(), "Hello again.") || strings.Join(seen.GetTo(), " ") != "john@shoes.example" ||
		h.number(`SELECT count(*) FROM invitations`) != 0 || h.number(`SELECT count(*) FROM users WHERE id = $1`, made) != 1 {
		t.Errorf("a look: %v", seen)
	}
	_, err = h.s.ReadOldLetter(h.ctx, &oldbillingv1.ReadOldLetterRequest{Number: 9})
	h.code("a letter to nobody", err, connect.CodeNotFound, "not here")

	// First one of them, then the rest.
	h.ok("write to one", h.write(&oldbillingv1.WriteToOldClientsRequest{Numbers: []uint64{2}}))
	if l := h.day().GetLetters(); l.GetWaiting() != 1 || l.GetUnwritten() != 4 {
		t.Errorf("one waits: %v", l)
	}
	if n := h.mail(); n != 1 || len(*sent) != 1 || (*sent)[0].to != "2@shoes.example" || !strings.Contains((*sent)[0].text, "You have a credit of €7.00") {
		t.Fatalf("%d letters went out: %v", n, *sent)
	}
	h.ok("write to the rest", h.write(unwritten))
	if n := h.mail(); n != 4 || len(*sent) != 5 {
		t.Fatalf("%d letters went out: %v", n, *sent)
	}
	to := map[string]post{}
	for _, p := range *sent {
		to[p.to] = p
	}
	link := regexp.MustCompile(`https://panel\.ada\.example/invite#token=[A-Za-z0-9_-]{20,}\n`)
	for address, c := range map[string]struct{ has, lacks []string }{
		"john@shoes.example": {[]string{"Hello,", "Still to be paid: €17.00, for 2 invoices.", "\n\nWe are closed on Monday.\n\n"}, []string{"card", "credit"}},
		"three@home.example": {[]string{"Sign in as you do it today:\n\nhttps://panel.ada.example\n"}, []string{"invite", "Still to be paid"}},
		"4@shoes.example":    {[]string{"The card that you had saved did not come along"}, nil},
		"5@shoes.example":    {[]string{"Guten Tag,", "bis 12. Januar 2027"}, []string{"Hello"}},
	} {
		p := to[address]
		if link.MatchString(p.text) == (address == "three@home.example") {
			t.Errorf("%s gets the wrong link:\n%s", address, p.text)
		}
		for _, x := range c.has {
			if !strings.Contains(p.text, x) {
				t.Errorf("%s: it lacks %q:\n%s", address, x, p.text)
			}
		}
		for _, x := range c.lacks {
			if strings.Contains(p.text, x) {
				t.Errorf("%s: it has %q:\n%s", address, x, p.text)
			}
		}
	}
	if n := h.number(`SELECT count(*) FROM invitations WHERE role = 'owner' AND proves AND expires_at = $1 AND revoked_at IS NULL`, h.now.Add(invitedFor)); n != 4 {
		t.Errorf("%d are invited", n)
	}
	// Nobody has the account that the module made, which nobody could use.
	if n := h.number(`SELECT count(*) FROM users WHERE id = $1`, made); n != 0 {
		t.Error("whom the module has made is an owner still")
	}
	h.code("once more", h.write(unwritten), connect.CodeFailedPrecondition, "nobody to write to")
	silent := &oldbillingv1.WriteToOldClientsRequest{To: oldbillingv1.OldLetterTo_OLD_LETTER_TO_SILENT}
	h.code("on the same day", h.write(silent), connect.CodeFailedPrecondition, "nobody to write to")
	if l := h.day().GetLetters(); l.GetSent() != 5 || l.GetSilent() != 4 || l.GetNote() != "We are closed on Monday." {
		t.Errorf("after that: %v", l)
	}

	// Three days later, John has come in. The others are written to again, with a new link; one of them cannot be reached.
	h.now = h.now.Add(silentAfter)
	h.exec(`INSERT INTO passkeys (id, user_id, credential, created_at) VALUES ('j', $1, '{}', now())`, person("john@home.example", john, true))
	*sent = nil
	h.ok("write to those who are silent", h.write(silent))
	h.exec(`UPDATE old_clients SET letter_asked_by = NULL WHERE client = 5`)
	if n := h.mail(); n != 3 || len(*sent) != 2 {
		t.Errorf("%d letters went out: %v", n, *sent)
	}
	if n := h.number(`SELECT count(*) FROM invitations WHERE revoked_at IS NOT NULL`); n != 2 {
		t.Errorf("%d of the old links do not lead anywhere any more", n)
	}
	refuse = &mailer.Error{Reason: "the relay does not know this address"}
	h.ok("write to one", h.write(&oldbillingv1.WriteToOldClientsRequest{Numbers: []uint64{4}}))
	h.mail()
	refuse = errors.New("a fault of ours")
	h.ok("write to one", h.write(&oldbillingv1.WriteToOldClientsRequest{Numbers: []uint64{2}}))
	h.mail()
	what := map[uint64]*oldbillingv1.OldMover{}
	for _, m := range h.movers(oldbillingv1.OldMoverState_OLD_MOVER_STATE_HERE) {
		what[m.GetNumber()] = m
	}
	if m := what[1]; m.GetLetter() != oldbillingv1.OldLetterState_OLD_LETTER_STATE_SENT || !m.GetGetsIn() || strings.Join(m.GetLetterTo(), " ") != "john@shoes.example" || !m.GetLetterAt().AsTime().Equal(h.now.Add(-silentAfter)) {
		t.Errorf("John: %v", m)
	}
	for n, why := range map[uint64]string{2: "Something went wrong. The control plane's log says what.", 4: "The relay does not know this address.", 5: "Whoever asked for this letter is gone: ask again."} {
		if m := what[n]; m.GetLetter() != oldbillingv1.OldLetterState_OLD_LETTER_STATE_FAILED || m.GetLetterProblem() != why || m.GetGetsIn() {
			t.Errorf("client %d: %v", n, m)
		}
	}

	// What is paid is not to be paid any more.
	for number, units := range map[string]int64{"R-90": 1000, "R-91": 700} {
		bill := h.one(`SELECT id FROM invoices WHERE number = $1`, number)
		_, err := h.billing.RecordPayment(h.ctx, &billingv1.RecordPaymentRequest{
			CustomerId: john.String(), InvoiceId: bill.String(), Amount: &salesv1.Money{Units: units, Currency: "EUR"},
			Method: billingv1.PaymentMethod_PAYMENT_METHOD_TRANSFER, ReceivedOn: timestamppb.New(h.now), Key: uuid.NewString(),
		})
		h.ok("pay", err)
	}
	paid, err := h.s.ReadOldLetter(h.ctx, &oldbillingv1.ReadOldLetterRequest{Number: 1})
	if err != nil || strings.Contains(paid.GetText(), "Still to be paid") || !strings.Contains(paid.GetText(), "Sign in as you do it today") {
		t.Errorf("once all is paid: %v, %v", paid, err)
	}

	// It can be stopped. Whoever got one before did so.
	refuse = nil
	h.ok("write to two", h.write(&oldbillingv1.WriteToOldClientsRequest{Numbers: []uint64{3, 5}}))
	_, err = h.s.StopWritingToOldClients(h.ctx, &oldbillingv1.StopWritingToOldClientsRequest{})
	h.ok("stop", err)
	if l := h.day().GetLetters(); h.mail() != 0 || l.GetWaiting() != 0 || l.GetSent() != 3 || l.GetFailed() != 2 {
		t.Errorf("stopped: %v", l)
	}
	// Whoever goes back and comes again is written to anew.
	h.ok("take one back", h.back(4))
	h.now = h.now.Add(time.Hour)
	h.comes(4)
	if l := h.day().GetLetters(); l.GetUnwritten() != 1 {
		t.Errorf("one came again: %v", l)
	}
	h.ok("take back whom we have known before", h.back(3))
	_, err = h.s.ReadOldLetter(h.ctx, &oldbillingv1.ReadOldLetterRequest{Number: 3})
	h.code("a letter to them", err, connect.CodeNotFound, "not here")
}

// TestLetterAboutCards: the letter names the card that came along, and asks for one only if there is none.
func TestLetterAboutCards(t *testing.T) {
	h, _, _ := one(t, nil)
	relay, refuse := true, error(nil)
	sent := h.posts(&relay, &refuse)
	h.comes(1)
	h.allCame()
	customer := h.one(`SELECT customer_id FROM old_clients`)
	seller := h.one(`SELECT id FROM sellers LIMIT 1`)
	service := h.one(`INSERT INTO payment_services (seller_id, service, account_id, real, public_key, key_sealed, key_hint, checked_at, connected_at) VALUES ($1, 'stripe', 'a', true, 'p', 'k', 'k', now(), now()) RETURNING id`, seller)
	way := h.one(`INSERT INTO ways_to_pay (service_id, customer_id, way_id, kind, brand, last4, agreed_text, agreed_at, agreed_on) VALUES ($1, $2, 'pm_1', 'card', 'visa', '4242', 'Yes', now(), '2026-01-01') RETURNING id`, service, customer)
	text := func() string {
		r, err := h.s.ReadOldLetter(h.ctx, &oldbillingv1.ReadOldLetterRequest{Number: 1})
		h.ok("look at a letter", err)
		return r.GetText()
	}
	h.exec(`UPDATE old_clients SET card = 'kept', way_id = $1`, way)
	if got := text(); !strings.Contains(got, "Your Visa card ending in 4242 came along.") {
		t.Errorf("with a card: %s", got)
	}
	h.exec(`UPDATE old_clients SET card = 'taken', way_id = NULL`)
	if got := text(); strings.Contains(got, "card") {
		t.Errorf("with another one: %s", got)
	}
	h.exec(`UPDATE ways_to_pay SET removed_at = now()`)
	if got := text(); !strings.Contains(got, "did not come along") {
		t.Errorf("with none any more: %s", got)
	}
	h.exec(`UPDATE old_clients SET card = 'kept', way_id = $1`, way)
	if got := text(); strings.Contains(got, "came along") {
		t.Errorf("with one that they have removed: %s", got)
	}

	// Whoever is written to while the control plane stops is written to when it starts again.
	h.ok("write", h.write(&oldbillingv1.WriteToOldClientsRequest{Numbers: []uint64{1}}))
	ctx, stop := context.WithCancel(t.Context())
	send := h.s.cfg.Send
	h.s.cfg.Send = func(context.Context, uuid.UUID, string, string, string) error { stop(); return ctx.Err() }
	if more, err := h.s.WriteOne(ctx); more || !errors.Is(err, context.Canceled) {
		t.Errorf("while it stops: %v, %v", more, err)
	}
	h.s.cfg.Send = send
	if n := h.mail(); n != 1 || len(*sent) != 1 {
		t.Errorf("%d letters went out when it started again", n)
	}
}

// TestWhoReads: with no owner who gets in, the letter goes where WHMCS has written to, and otherwise to who gets the bills.
func TestWhoReads(t *testing.T) {
	h, _, _ := one(t, nil)
	relay, refuse := true, error(nil)
	h.posts(&relay, &refuse)
	h.comes(1)
	h.allCame()
	to := func() string {
		r, err := h.s.ReadOldLetter(h.ctx, &oldbillingv1.ReadOldLetterRequest{Number: 1})
		if err != nil {
			return err.Error()
		}
		return strings.Join(r.GetTo(), " ")
	}
	h.exec(`UPDATE buyers SET email = 'bills@shoes.example'`)
	if got := to(); got != "john@shoes.example" {
		t.Errorf("with the database: %s", got)
	}
	h.exec(`DELETE FROM old_billings`)
	if got := to(); got != "bills@shoes.example" {
		t.Errorf("without it: %s", got)
	}
	h.exec(`UPDATE buyers SET email = ''`)
	if got := to(); !strings.Contains(got, "nobody knows an email address of theirs") {
		t.Errorf("with nothing: %s", got)
	}
	customer := h.one(`SELECT customer_id FROM old_clients`)
	id := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('owner@shoes.example', 'P', 'x') RETURNING id`)
	h.exec(`INSERT INTO memberships (user_id, organization_id, role, created_at) VALUES ($1, $2, 'owner', now())`, id, customer)
	if got := to(); got != "owner@shoes.example" {
		t.Errorf("with an owner: %s", got)
	}
}
