// SPDX-License-Identifier: AGPL-3.0-only

package leaving

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/mailer"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

type harness struct {
	t      *testing.T
	st     *store.Store
	s      *Service
	now    time.Time
	events []jobs.Event
	sent   []mailer.Email
	gone   []uuid.UUID
	host   uuid.UUID
	node   uuid.UUID
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, st: storetest.New(t), now: time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)}
	h.s = New(h.st, Config{
		PublicURL: "https://panel.example.com", Now: func() time.Time { return h.now },
		Emails:  func(context.Context, *db.Queries) (bool, error) { return true, nil },
		Send:    func(_ context.Context, _ uuid.UUID, m mailer.Email) error { h.sent = append(h.sent, m); return nil },
		Publish: func(_ context.Context, _ pgx.Tx, e jobs.Event) error { h.events = append(h.events, e); return nil },
		RemoveKeys: func(_ context.Context, _ pgx.Tx, _ *db.Queries, keys []uuid.UUID, _ uuid.UUID, _ *netip.Addr) error {
			h.gone = append(h.gone, keys...)
			return nil
		},
	}, slog.New(slog.DiscardHandler))
	h.host = h.one(`SELECT id FROM organizations WHERE kind = 'host' UNION ALL SELECT gen_random_uuid() LIMIT 1`)
	h.exec(`INSERT INTO organizations (id, name, kind, created_at) VALUES ($1, 'Host', 'host', now()) ON CONFLICT DO NOTHING`, h.host)
	h.node = uuid.New()
	h.exec(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES ($1, 'main', '{web}', now(), 's', now(), '{}')`, h.node)
	return h
}

func (h *harness) exec(sql string, args ...any) {
	h.t.Helper()
	if _, err := h.st.Pool().Exec(h.t.Context(), sql, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) one(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) count(sql string, args ...any) (n int) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(h.t.Context(), sql, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// person makes one, who has shown that their address is theirs.
func (h *harness) person(name string) (uuid.UUID, context.Context) {
	h.t.Helper()
	email := strings.ToLower(name) + "@example.org"
	id := h.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at) VALUES ($1, $2, $3, now()) RETURNING id`, email, name, []byte(name))
	h.exec(`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, expires_at, user_agent, ip_address, verified_at) VALUES ($1, $2, now(), now(), now(), 'Firefox', '192.0.2.7', now())`, []byte("secret of "+name), id)
	return id, auth.WithPrincipal(h.t.Context(), &auth.Principal{UserID: id, Email: email, Name: name})
}

func (h *harness) customer(name string, owners ...uuid.UUID) uuid.UUID {
	h.t.Helper()
	id := h.one(`INSERT INTO organizations (name, kind, created_at) VALUES ($1, 'customer', now()) RETURNING id`, name)
	for _, o := range owners {
		h.member(id, o, "owner")
	}
	return id
}

func (h *harness) member(org, user uuid.UUID, role string) {
	h.t.Helper()
	h.exec(`INSERT INTO memberships (user_id, organization_id, role, created_at) VALUES ($1, $2, $3, now())`, user, org, role)
}

func (h *harness) project(name string, customer uuid.UUID) uuid.UUID {
	h.t.Helper()
	return h.one(`INSERT INTO hosting_accounts (id, customer_id, node_id, name, cpu_percent, memory_bytes, processes, disk_bytes, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, $3, 100, 1073741824, 100, 0, now(), now()) RETURNING id`, customer, h.node, name)
}

func (h *harness) leaving(ctx context.Context) *identityv1.ReadLeavingResponse {
	h.t.Helper()
	res, err := h.s.ReadLeaving(ctx, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return res
}

func (h *harness) delete(ctx context.Context, email string) error {
	_, err := h.s.DeleteAccount(ctx, &identityv1.DeleteAccountRequest{Email: email})
	return err
}

// TestDeleteAccount: somebody deletes their account once nothing stands in the way. What is only
// theirs goes, and what others need stays.
func TestDeleteAccount(t *testing.T) {
	h := newHarness(t)
	anna, as := h.person("Anna")
	bert, _ := h.person("Bert")
	shop, team := h.customer("Tulips", anna), h.customer("Team", anna, bert)
	h.member(shop, bert, "member")
	project, others := h.project("tulips", shop), h.project("team", team)
	key := h.one(`INSERT INTO ssh_keys (id, account_id, name, type, public_key, fingerprint, created_by, created_at) VALUES (gen_random_uuid(), $1, 'laptop', 'ssh-ed25519', 'x', 'SHA256:x', $2, now()) RETURNING id`, others, anna)
	h.exec(`INSERT INTO invitations (organization_id, email, role, token_hash, created_at, expires_at) VALUES ($1, 'anna@example.org', 'member', 'x', now(), now())`, team)

	box := h.one(`INSERT INTO support_mailboxes (address, topic, host, port, username, password_sealed, trial, visited_at, created_at) VALUES ('help@ada.example', 'other', 'h', 995, 'u', '', '', now(), now()) RETURNING id`)
	ticket := func(number string, customer *uuid.UUID) {
		id := h.one(`INSERT INTO tickets (number, thread, customer_id, asked_by, topic, subject, since, language, created_at, changed_at) VALUES ($1, $1, $2, $3, 'other', 's', now(), 'en', now(), now()) RETURNING id`, number, customer, anna)
		h.exec(`INSERT INTO ticket_messages (ticket_id, kind, user_id, name, body, at) VALUES ($1, 'customer', $2, 'Anna', 't', now())`, id, anna)
		// And by email, where it was not sure that it is her.
		message := h.one(`INSERT INTO ticket_messages (ticket_id, kind, name, sender, sure, hidden, body, at) VALUES ($1, 'customer', 'Anna M.', 'anna@example.org', false, true, 't', now()) RETURNING id`, id)
		email := h.one(`INSERT INTO support_emails (mailbox_id, uid, outcome, came_at) VALUES ($1, $2, 'taken', now()) RETURNING id`, box, number)
		h.exec(`INSERT INTO support_email_texts (email_id, ticket_id, message_id, sender, name, subject, begins, sure, size, came_at) VALUES ($1, $2, $3, 'anna@example.org', 'Anna M.', 's', 't', false, 1, now())`, email, id, message)
		h.exec(`INSERT INTO ticket_writers (ticket_id, email, name, added_at) VALUES ($1, 'anna@example.org', 'Anna M.', now()), ($1, 'x@example.org', 'X', now())`, id)
		h.exec(`INSERT INTO ticket_files (user_id, message_id, name, size, state, content, created_at) VALUES ($1, $2, 'sent', 1, 'clean', 'x', now()), ($1, NULL, 'not sent', 1, 'clean', 'x', now())`, anna, message)
	}
	ticket("tulips", &shop)
	ticket("team", &team)
	ticket("nobody's", nil)

	is := h.leaving(as)
	if len(is.GetCloses()) != 1 || is.GetCloses()[0].GetName() != "Tulips" || is.GetCloses()[0].GetOthers() != 1 || is.GetStaff() || !slices.Equal(is.GetSshKeys(), []string{"laptop in team"}) {
		t.Errorf("what ends: %v", is)
	}
	if w := is.GetInTheWay(); len(w) != 1 || w[0].GetKind() != identityv1.InTheWayKind_IN_THE_WAY_KIND_PROJECTS || !slices.Equal(w[0].GetNames(), []string{"tulips"}) || w[0].GetCustomerId() != shop.String() {
		t.Errorf("in the way: %v", w)
	}
	if err := h.delete(as, "anna@example.org"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("with a project: %v", err)
	}
	h.exec(`UPDATE hosting_accounts SET removed_at = now(), kept_until = now() + interval '7 days' WHERE id = $1`, project)
	for _, wrong := range []string{"", "anna", "bert@example.org"} {
		if err := h.delete(as, wrong); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("typed %q: %v", wrong, err)
		}
	}
	if len(h.events) != 0 || h.count(`SELECT count(*) FROM users`) != 2 {
		t.Fatal("something is gone")
	}
	if err := h.delete(as, " Anna@Example.org "); err != nil {
		t.Fatal(err)
	}
	for what, n := range map[string][2]int{
		"their row":                    {h.count(`SELECT count(*) FROM users WHERE id = $1 OR email LIKE 'anna%'`, anna), 0},
		"their sessions":               {h.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, anna), 0},
		"invitations to them":          {h.count(`SELECT count(*) FROM invitations`), 0},
		"the customer that was theirs": {h.count(`SELECT count(*) FROM organizations WHERE id = $1`, shop), 0},
		"tickets that others read":     {h.count(`SELECT count(*) FROM tickets WHERE number = 'team' AND asked_by IS NULL`), 1},
		"tickets":                      {h.count(`SELECT count(*) FROM tickets`), 1},
		"their name in them":           {h.count(`SELECT count(*) FROM ticket_messages WHERE name <> '' OR sender <> ''`), 0},
		"their emails to the support":  {h.count(`SELECT count(*) FROM support_email_texts`), 0},
		"files that they did not send": {h.count(`SELECT count(*) FROM ticket_files WHERE name = 'not sent'`), 0},
		"files that others read":       {h.count(`SELECT count(*) FROM ticket_files WHERE name = 'sent' AND user_id IS NULL`), 1},
		"who gets the answers":         {h.count(`SELECT count(*) FROM ticket_writers`), 1},
		"the other one":                {h.count(`SELECT count(*) FROM memberships WHERE organization_id = $1`, team), 1},
		"its project":                  {h.count(`SELECT count(*) FROM hosting_accounts WHERE customer_id = $1`, team), 1},
		"the removed project":          {h.count(`SELECT count(*) FROM hosting_accounts WHERE id = $1 AND customer_id IS NULL`, project), 1},
		"in the log by their number":   {h.count(`SELECT count(*) FROM audit_events WHERE action = 'account.deleted' AND actor_user_id = $1`, anna), 1},
		"in the log by their name":     {h.count(`SELECT count(*) FROM audit_events WHERE details::text ILIKE '%anna%' OR details::text ILIKE '%tulips%'`), 0},
	} {
		if n[0] != n[1] {
			t.Errorf("%s: %d, want %d", what, n[0], n[1])
		}
	}
	if !slices.Equal(h.gone, []uuid.UUID{key}) {
		t.Errorf("keys that went: %v", h.gone)
	}
	if len(h.events) != 1 {
		t.Fatalf("events %v", h.events)
	}
	if err := h.s.Subscribers()[0].Handle(t.Context(), h.events[0]); err != nil || len(h.sent) != 1 || h.sent[0].To != "anna@example.org" || !strings.Contains(h.sent[0].Text, "Your account at https://panel.example.com is deleted") {
		t.Errorf("written %+v, %v", h.sent, err)
	}
}

// TestDeleteOneAccount: what is known only by an email address goes with an account if somebody has
// shown that the address is theirs, and has no other account with it.
func TestDeleteOneAccount(t *testing.T) {
	h := newHarness(t)
	brand := h.one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`)
	_, anna := h.person("Anna")
	there := h.one(`INSERT INTO users (email, name, webauthn_handle, email_confirmed_at, brand_id) VALUES ('anna@example.org', 'Anna', 'there', now(), $1) RETURNING id`, brand)
	liar := h.one(`INSERT INTO users (email, name, webauthn_handle) VALUES ('anna@example.org', 'Mallory', 'liar') RETURNING id`)
	ticket := h.one(`INSERT INTO tickets (number, thread, topic, subject, since, language, created_at, changed_at) VALUES ('t', 't', 'other', 's', now(), 'en', now(), now()) RETURNING id`)
	h.exec(`INSERT INTO ticket_messages (ticket_id, kind, name, sender, sure, body, at) VALUES ($1, 'customer', 'Anna M.', 'anna@example.org', true, 't', now())`, ticket)
	h.exec(`INSERT INTO ticket_writers (ticket_id, email, name, added_at) VALUES ($1, 'anna@example.org', 'Anna M.', now())`, ticket)
	left := func() int {
		return h.count(`SELECT (SELECT count(*) FROM ticket_writers) + (SELECT count(*) FROM ticket_messages WHERE sender <> '' AND name <> '')`)
	}
	as := func(id uuid.UUID) context.Context {
		return auth.WithPrincipal(t.Context(), &auth.Principal{UserID: id, Email: "anna@example.org", Name: "Anna"})
	}
	for _, step := range []struct {
		what string
		ctx  context.Context
		want int
	}{
		{"somebody who only says that it is theirs", as(liar), 2},
		{"one of two accounts", anna, 2},
		{"the last one", as(there), 0},
	} {
		if err := h.delete(step.ctx, "anna@example.org"); err != nil || left() != step.want {
			t.Errorf("%s: %v, %d are left, want %d", step.what, err, left(), step.want)
		}
	}
}

// TestInTheWay has each thing that keeps somebody from deleting their account.
func TestInTheWay(t *testing.T) {
	h := newHarness(t)
	olive, as := h.person("Olive")
	h.member(h.host, olive, "owner")
	if is := h.leaving(as); !is.GetStaff() || len(is.GetInTheWay()) != 1 || is.GetInTheWay()[0].GetKind() != identityv1.InTheWayKind_IN_THE_WAY_KIND_HOST {
		t.Errorf("the last owner of the host: %v", is)
	}
	if err := h.delete(as, "olive@example.org"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("the last owner of the host: %v", err)
	}
	sam, _ := h.person("Sam")
	h.member(h.host, sam, "owner")
	if is := h.leaving(as); !is.GetStaff() || len(is.GetInTheWay()) != 0 {
		t.Errorf("one of two owners of the host: %v", is)
	}

	shop := h.customer("Tulips", olive)
	kinds := func() (out []string) {
		for _, w := range h.leaving(as).GetInTheWay() {
			out = append(out, strings.TrimPrefix(w.GetKind().String(), "IN_THE_WAY_KIND_")+" "+strings.Join(w.GetNames(), ","))
		}
		return out
	}
	h.one(`UPDATE sellers SET (legal_name, trade_name, address_lines, city, country, email, currency, created_at, updated_at) = ROW('Ada', 'Ada', '{x}', 'Berlin', 'DE', 'hello@ada.example', 'EUR', now(), now()) RETURNING id`)
	product := h.one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'other', 'Help', 'on_sale', now(), now()) RETURNING id`)
	price := h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'month', 500, 0, true, now()) RETURNING id`, product)
	h.exec(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now())`, shop, product, price)
	h.exec(`INSERT INTO orders (seller_id, number, state, customer_id, product_id, price_id, buyer, language, currency, gross, facts, agreed, real, again, created_at, looked_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'A-1', 'open', $1, $2, $3, '{}', 'en', 'EUR', 500, '{}', '[]', true, true, now(), now())`, shop, product, price)
	if got := kinds(); !slices.Equal(got, []string{"PRODUCTS Help", "ORDERS A-1"}) {
		t.Errorf("in the way: %v", got)
	}
	h.exec(`UPDATE subscriptions SET ended_at = now()`)
	h.exec(`DELETE FROM orders`)
	h.exec(`WITH m AS (INSERT INTO ledger_movements (seller_id, key, kind, customer_id, happened_at, created_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'x', 'received', $1, now(), now()) RETURNING id)
		INSERT INTO ledger_entries (movement_id, account, customer_id, currency, amount) SELECT m.id, v.account, v.customer, 'EUR', v.amount FROM m, (VALUES ('credit', $1::uuid, -100), ('bank', NULL, 100)) v (account, customer, amount)`, shop)
	if got := kinds(); !slices.Equal(got, []string{"BILLS "}) {
		t.Errorf("in the way: %v", got)
	}
	if err := h.delete(as, "olive@example.org"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("with money that is theirs: %v", err)
	}
}

// TestMyData: everybody gets what is kept about them, and nothing of others.
func TestMyData(t *testing.T) {
	h := newHarness(t)
	anna, as := h.person("Anna")
	bert, asBert := h.person("Bert")
	tulips, bikes := h.customer("Tulips", anna), h.customer("Bikes", bert)
	report := func(email string) {
		h.exec(`INSERT INTO reports (number, received_at, kind, addresses, not_here, why, name, email, language) VALUES ($1, now(), 'other', '{}', '{}', $2, '', $1, 'en')`, email, "a report of "+email)
	}
	report("anna@example.org")
	report("bert@example.org")
	// Each has a domain, and Anna is the holder of one that a friend has.
	h.one(`UPDATE sellers SET (legal_name, trade_name, address_lines, city, country, email, currency, created_at, updated_at) = ROW('Ada', 'Ada', '{x}', 'Berlin', 'DE', 'hello@ada.example', 'EUR', now(), now()) RETURNING id`)
	product := h.one(`INSERT INTO products (seller_id, kind, name, shelf, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'domain', '.example', 'on_sale', now(), now()) RETURNING id`)
	price := h.one(`INSERT INTO product_prices (product_id, currency, period, amount, setup, tax_included, created_at) VALUES ($1, 'EUR', 'year', 900, 0, true, now()) RETURNING id`, product)
	registrar := h.one(`INSERT INTO registrars (seller_id, kind, account_id, trial, username, secret_sealed, currency, balance, checked_at, connected_at) SELECT id, 'openprovider', '1', false, 'x', 'x', 'EUR', 0, now(), now() FROM sellers RETURNING id`)
	has := func(customer uuid.UUID, name, holder string) {
		sub := h.one(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, customer, product, price)
		h.exec(`INSERT INTO domains (name, customer_id, subscription_id, registrar_id, holder, name_servers, created_at, began_at) VALUES ($1, $2, $3, $4, jsonb_build_object('email', $5::text, 'phone', '+49 30 1234567'), '{ns1.x.example,ns2.x.example}', now(), now())`, name, customer, sub, registrar, holder)
	}
	has(tulips, "tulips.example", "Anna@example.org")
	has(bikes, "bikes.example", "bert@example.org")
	has(bikes, "roses.example", "anna@example.org")
	// Anna has asked, and somebody of the staff has noted something that nobody gets.
	ticket := h.one(`INSERT INTO tickets (number, thread, customer_id, asked_by, topic, subject, since, language, created_at, changed_at) VALUES ('T-1', 'x', $1, $2, 'other', 'By Anna', now(), 'en', now(), now()) RETURNING id`, tulips, anna)
	h.exec(`INSERT INTO ticket_messages (ticket_id, kind, name, user_id, body, at) VALUES ($1, 'customer', 'Anna', $2, 'My question', now()), ($1, 'note', 'Ben', NULL, 'about bert', now()), ($1, 'staff', 'Ben', NULL, 'Our answer', now())`, ticket, anna)
	h.exec(`INSERT INTO ticket_messages (ticket_id, kind, name, sender, sure, hidden, body, at) VALUES ($1, 'customer', 'Mallory', 'm@evil.example', false, true, 'not for her', now())`, ticket)
	// She works for the host as well, and had a model draft an answer to somebody. What they wrote is not hers.
	h.exec(`INSERT INTO ai_questions (id, conversation_id, user_id, kind, at, provider, model, about, ticket_id, exchange) VALUES
		(gen_random_uuid(), gen_random_uuid(), $1, 'draft', now(), 1, 'large', 'For Bert', $2, '[{"kind": "question", "text": "Bert wrote this"}]'),
		(gen_random_uuid(), gen_random_uuid(), $1, 'question', now() + interval '1 second', 1, 'large', 'Why is it slow?', NULL, '[{"kind": "question", "text": "Why is it slow?"}]')`, anna, ticket)
	// She has asked something for a friend's customer, too, and it was joined into another ticket there.
	club := h.customer("Club")
	h.member(club, anna, "member")
	whole := h.one(`INSERT INTO tickets (number, thread, customer_id, topic, subject, since, language, created_at, changed_at) VALUES ('T-2', 'y', $1, 'other', 'All of it', now(), 'en', now(), now()) RETURNING id`, club)
	h.exec(`INSERT INTO tickets (number, thread, customer_id, asked_by, topic, subject, state, since, language, created_at, changed_at, joined_into) VALUES ('T-3', 'z', $1, $2, 'other', 'Joined', 'closed', now(), 'en', now(), now(), $3)`, club, anna, whole)
	h.exec(`INSERT INTO tickets (number, thread, customer_id, topic, subject, since, language, created_at, changed_at) VALUES ('T-4', 'a', $1, 'other', 'Of others', now(), 'en', now(), now())`, club)
	// Each came from another billing program, with a bill.
	h.exec(`INSERT INTO old_moves (seller_id) SELECT id FROM sellers`)
	for n, customer := range []uuid.UUID{tulips, bikes} {
		h.exec(`INSERT INTO old_clients (seller_id, client, state, asked_at, brand_id, customer_id, came_at) SELECT s.id, $1, 'here', now(), b.id, $2, now() FROM sellers s, brands b WHERE b.host IS NULL`, n+1, customer)
		h.exec(`INSERT INTO old_bills (seller_id, id, client, number, issued_on, status, currency, net, tax, total, credit, lines) SELECT id, $1, $1, $2, now(), 'Paid', 'EUR', 100000, 19000, 119000, 0, '[]' FROM sellers`, n+1, fmt.Sprintf("R-%d", n+1))
	}
	read := func(ctx context.Context) (string, map[string][]map[string]any) {
		t.Helper()
		res, err := h.s.ReadMyData(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Kept map[string][]map[string]any `json:"kept_about_you"`
		}
		if err := json.Unmarshal([]byte(res.GetFile()), &got); err != nil {
			t.Fatal(err)
		}
		return res.GetFile(), got.Kept
	}
	file, kept := read(as)
	if kept["account"][0]["email"] != "anna@example.org" || kept["sessions"][0]["ip_address"] != "192.0.2.7" || kept["roles"][0]["in"] != "Tulips" || kept["customers"][0]["name"] != "Tulips" || len(kept["reports"]) != 1 || len(kept["tickets"]) != 2 || kept["tickets"][1]["subject"] != "All of it" || len(kept["tickets"][0]["messages"].([]any)) != 2 || len(kept["what_you_wrote_in_tickets"]) != 1 ||
		len(kept["questions_to_an_ai"]) != 2 || kept["questions_to_an_ai"][0]["kind"] != "draft" || kept["questions_to_an_ai"][1]["about"] != "Why is it slow?" ||
		len(kept["bills_from_before"]) != 1 || kept["bills_from_before"][0]["number"] != "R-1" || kept["bills_from_before"][0]["total"] != 11.9 ||
		len(kept["domains"]) != 2 || kept["domains"][0]["name"] != "roses.example" || kept["domains"][1]["name"] != "tulips.example" {
		t.Errorf("Anna gets\n%s", file)
	}
	if strings.Contains(strings.ToLower(file), "bert") || strings.Contains(file, "Bikes") || strings.Contains(strings.ReplaceAll(file, `"tokens_`, ""), "token") {
		t.Errorf("Anna gets\n%s", file)
	}
	// Anybody can enter anybody's address: it says nothing until they have shown that it is theirs.
	h.exec(`UPDATE users SET email_confirmed_at = NULL WHERE id = $1`, bert)
	if file, kept := read(asBert); len(kept["reports"]) != 0 || len(kept["account"]) != 1 {
		t.Errorf("Bert, whose address may be somebody else's, gets\n%s", file)
	}
}

// TestMyDataHasEveryTable follows the foreign keys from people and customers: what is kept about
// them must be in what they get, or have a reason here why it is not.
func TestMyDataHasEveryTable(t *testing.T) {
	st := storetest.New(t)
	rows, err := st.Pool().Query(t.Context(), `SELECT DISTINCT c.conrelid::regclass::text FROM pg_constraint c WHERE c.contype = 'f' AND c.confrelid IN ('users'::regclass, 'organizations'::regclass, 'memberships'::regclass) ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	sql, err := os.ReadFile("../store/queries/leaving.sql")
	if err != nil {
		t.Fatal(err)
	}
	query, _, _ := strings.Cut(string(sql), "-- name: OwnedAlone")
	why := map[string][]string{
		"what the project has, which comes along with it, and only says who made it": {
			"accepted_files", "app_installations", "backups", "container_app_variables", "container_apps", "database_users", "databases", "environment_variables", "ftp_accounts", "hosting_accounts",
			"mail_addresses", "mail_domains", "mail_passwords", "mailboxes", "processes", "registry_logins", "restores", "sites", "suspensions", "wordpress_tries", "zone_keys", "zone_versions", "zones", "ended_projects",
		},
		"the host's own, which only says who of the staff did it": {
			"advice_put_away", "hooks", "join_tokens", "mail_let_go", "name_server_copies", "payment_services", "price_changes", "recovery_key", "registrars", "term_versions", "unwelcome", "update_runs", "vouchers", "left_out", "customer_places", "moves", "move_comparisons", "switches", "old_servers", "elsewhere_services", "bring_settings", "reseller_stops", "late_resellers", "old_billings", "old_words", "old_moves", "old_clients", "old_cards",
		},
		"who gets the answers in a ticket, and what the staff have begun to answer, or a model for them: the ticket itself is there":     {"ticket_people", "ticket_drafts", "ai_drafts"},
		"a note for whoever looks after them, as those in tickets, which the host reads first and then gives to whoever asks (ADR-0083)": {"customer_notes"},
		"buttons for an hour, from questions that are there":                                                                             {"ai_proposals"},
		"what they do not want to be reminded of for some days":                                                                          {"needs_put_away"},
		"over within hours": {"database_tool_sessions", "mailbox_openings", "webauthn_ceremonies", "recovery_tokens", "keep_links", "sign_in_links"},
		"where the mail of a project's mailbox comes from, with a password for 14 days, and over 30 days after that": {"mail_fetches"},
		"an archive that they uploaded, which is deleted within weeks: what came of it is in the project":            {"brought_archives"},
		"about a bill or a payment that is there already": {
			"bank_entries", "billing_problems", "fraud_warnings", "gateway_refunds", "late_bills", "ledger_entries", "ledger_movements", "lost_payments", "notices", "payers", "price_offers",
		},
	}
	n := 0
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			t.Fatal(err)
		}
		n++
		there := regexp.MustCompile(`FROM (\(SELECT \* FROM )?` + table + `( t| e)?\b`).MatchString(query)
		for reason, tables := range why {
			if slices.Contains(tables, table) {
				if there {
					t.Errorf("%s is in it, and also left out as %s", table, reason)
				}
				there = true
			}
		}
		if !there {
			t.Errorf("nobody gets what %s has about them", table)
		}
	}
	if n < 50 {
		t.Errorf("only %d tables", n)
	}
}
