// SPDX-License-Identifier: AGPL-3.0-only

package lately

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	latelyv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/lately/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// world is a host with one customer, who has a project with a site, and somebody of each.
type world struct {
	*testing.T
	st                          *store.Store
	svc                         *Service
	now                         time.Time
	node, customer, project     uuid.UUID
	shop, journal               uuid.UUID
	jonas, anna, tom, lena, bot uuid.UUID
}

func (w *world) exec(sql string, args ...any) {
	w.Helper()
	if _, err := w.st.Pool().Exec(bg, sql, args...); err != nil {
		w.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) person(name string) uuid.UUID {
	w.Helper()
	id := uuid.New()
	w.exec("INSERT INTO users (id, email, name, webauthn_handle) VALUES ($1, $2, $3, $4)", id, strings.ToLower(name)+"@example.com", name, id[:])
	return id
}

func newWorld(t *testing.T) *world {
	w := &world{T: t, st: storetest.New(t), now: time.Date(2026, 12, 30, 9, 11, 0, 0, time.UTC)}
	w.svc = New(w.st, Config{Now: func() time.Time { return w.now }}, slog.New(slog.DiscardHandler))
	w.node, w.customer, w.shop, w.journal = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	q := w.st.Queries()
	if _, err := q.InsertNode(bg, db.InsertNodeParams{ID: w.node, Name: "one", Roles: []string{}, Now: w.now, CertSerial: "one", CertExpiresAt: w.now, Facts: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	w.exec("UPDATE brands SET name = 'Nordlicht Hosting'")
	w.exec("INSERT INTO organizations (id, name, kind) VALUES ($1, 'Annas Tulips', 'customer')", w.customer)
	w.exec("INSERT INTO organizations (name, kind) VALUES ('Nordlicht GmbH', 'host')")
	w.project = w.made("tulips", &w.customer)
	w.exec("INSERT INTO sites (id, account_id, name, kind, created_at, updated_at) VALUES ($1, $3, 'shop', 'static', $4, $4), ($2, $3, 'journal', 'static', $4, $4)", w.shop, w.journal, w.project, w.now)
	w.jonas, w.anna, w.tom, w.lena, w.bot = w.person("Jonas"), w.person("Anna"), w.person("Tom"), w.person("Lena"), w.person("Deploy")
	w.exec("INSERT INTO memberships (user_id, organization_id, role) SELECT $1, id, 'owner' FROM organizations WHERE kind = 'host'", w.jonas)
	w.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $3, 'owner'), ($2, $3, 'member')", w.anna, w.tom, w.customer)
	w.exec("INSERT INTO project_members (account_id, user_id, role, created_at) VALUES ($1, $2, 'member', $3)", w.project, w.lena, w.now)
	w.exec("UPDATE users SET program = true WHERE id = $1", w.bot)
	w.exec("INSERT INTO programs (id, customer_id, may, created_at) VALUES ($1, $2, '{}', $3)", w.bot, w.customer, w.now)
	return w
}

func (w *world) made(name string, customer *uuid.UUID) uuid.UUID {
	w.Helper()
	a, err := w.st.Queries().InsertHostingAccount(bg, db.InsertHostingAccountParams{Name: name, NodeID: w.node, CpuPercent: 100, MemoryBytes: 1 << 30, Processes: 100, Now: w.now})
	if err != nil {
		w.Fatal(err)
	}
	w.exec("UPDATE hosting_accounts SET customer_id = $2 WHERE id = $1", a.ID, customer)
	return a.ID
}

// did writes an entry of the log, so long before now.
func (w *world) did(ago time.Duration, by uuid.UUID, action, kind string, id uuid.UUID, details map[string]string) {
	w.Helper()
	actor := &by
	if by == uuid.Nil {
		actor = nil
	}
	if err := w.st.Tx(bg, func(q *db.Queries) error {
		_, err := audit.Append(bg, q, w.now.Add(-ago), audit.Event{Action: action, ActorUserID: actor, TargetType: kind, TargetID: id.String(), Details: details})
		return err
	}); err != nil {
		w.Fatal(err)
	}
}

func (w *world) as(user uuid.UUID, role string) context.Context {
	return auth.WithPrincipal(bg, &auth.Principal{UserID: user, Role: role})
}

func (w *world) list(ctx context.Context, req *latelyv1.ListLatelyRequest) *latelyv1.ListLatelyResponse {
	w.Helper()
	if req.GetAccountId() == "" {
		req.AccountId = w.project.String()
	}
	out, err := w.svc.ListLately(ctx, req)
	if err != nil {
		w.Fatal(err)
	}
	return out
}

// lines are the entries as somebody reads them.
func lines(out *latelyv1.ListLatelyResponse) string {
	var b strings.Builder
	for _, h := range out.GetHappenings() {
		who := h.GetName()
		if h.GetActor() == latelyv1.LatelyActor_LATELY_ACTOR_YOU {
			who = "You"
		}
		b.WriteString(strings.TrimSpace(who+" "+h.GetWhat()) + "\n")
	}
	return b.String()
}

func want(t *testing.T, what, got, want string) {
	t.Helper()
	if want = strings.TrimSpace(strings.ReplaceAll(want, "\t", "")); strings.TrimSpace(got) != want {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

func TestListLately(t *testing.T) {
	w := newWorld(t)
	const day = 24 * time.Hour
	project := map[string]string{"name": "tulips"}
	w.did(100*day, w.jonas, audit.ActionAccountCreated, "hosting_account", w.project, project) // too long ago
	w.did(7*day, w.jonas, audit.ActionAccountUpdated, "hosting_account", w.project, map[string]string{"plan": "Medium", "disk_bytes": "21474836480", "old_disk_bytes": "10737418240"})
	w.did(7*day-time.Hour, w.anna, audit.ActionPersonInvited, "customer", w.customer, map[string]string{"email": "tom@example.com", "role": "member"})
	w.did(7*day-2*time.Hour, w.jonas, audit.ActionLookBegan, "customer", w.customer, map[string]string{"reason": "Mail does not arrive"})
	w.did(3*day, w.anna, audit.ActionSiteRemoved, "site", w.journal, map[string]string{"name": "journal"})
	w.exec("UPDATE sites SET removed_at = $2 WHERE id = $1", w.journal, w.now.Add(-3*day))
	w.did(3*day-20*time.Minute, w.anna, audit.ActionMailboxCreated, "mailbox", uuid.New(), map[string]string{"address": "orders@tulips.example", "project": "tulips"})
	w.did(day, w.anna, audit.ActionWordPressUpdated, "site", w.shop, map[string]string{"name": "shop", "plugins": "woocommerce, contact-form-7"})
	for i := range 14 {
		w.did(day-time.Hour-time.Duration(i)*time.Minute, w.tom, audit.ActionFileWritten, "hosting_account", w.project, map[string]string{"path": fmt.Sprintf("sites/shop/public/wp-content/themes/tulips/f%d.php", i%7), "project": "tulips"})
		w.did(day-time.Hour-time.Duration(i)*time.Minute-time.Second, w.tom, audit.ActionFileUploaded, "hosting_account", w.project, map[string]string{"path": fmt.Sprintf("sites/shop/public/wp-content/uploads/%d.webp", i%7), "project": "tulips"})
	}
	w.did(2*time.Hour, w.bot, audit.ActionProcessBuild, "process", uuid.New(), map[string]string{"name": "api", "project": "tulips"})
	w.did(time.Hour, w.anna, audit.ActionWordPressSignedIn, "site", w.shop, map[string]string{"name": "shop"})
	w.did(time.Minute, uuid.Nil, audit.ActionDomainTaken, "site", w.shop, map[string]string{"site": "shop", "domain": "a.example"})
	// None of this is for them.
	w.did(time.Minute, w.jonas, audit.ActionInvoiceIssued, "customer", w.customer, nil)
	w.did(time.Minute, w.jonas, audit.ActionLockedSiteOpened, "site", w.shop, map[string]string{"name": "shop"})
	other := uuid.New()
	w.exec("INSERT INTO organizations (id, name, kind) VALUES ($1, 'Somebody else', 'customer')", other)
	theirs := w.made("theirs", &other)
	w.did(time.Minute, w.jonas, audit.ActionAccountUpdated, "hosting_account", theirs, map[string]string{"plan": "Small"})
	w.did(time.Minute, w.jonas, audit.ActionLookBegan, "customer", other, map[string]string{"reason": "a secret of theirs"})

	out := w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})
	want(t, "the owner", lines(out), `
	a.example is no longer with shop
	You signed in to WordPress of shop
	Deploy had api built anew
	Tom changed 14 files of shop
	You updated WooCommerce and Contact Form 7 in shop
	You added the mailbox orders@tulips.example
	You removed the site journal
	Nordlicht Hosting looked at your panel
	You invited tom@example.com
	Nordlicht Hosting gave you more room`)
	h := out.GetHappenings()
	if out.GetNext() != "" || h[2].GetActor() != latelyv1.LatelyActor_LATELY_ACTOR_PROGRAM || h[0].GetActor() != latelyv1.LatelyActor_LATELY_ACTOR_UNSPECIFIED {
		t.Errorf("next %q, %v, %v", out.GetNext(), h[2], h[0])
	}
	if f := h[3]; f.GetBrief() != "changed 14 files" || f.GetMore() != "In sites/shop/public/wp-content" || len(f.GetPaths()) != 14 || f.GetSiteId() != w.shop.String() ||
		f.GetAt().AsTime().Sub(f.GetSince().AsTime()) != 13*time.Minute+time.Second || f.GetKind() != files {
		t.Errorf("files: %v", f)
	}
	if h[4].GetWayBack() != latelyv1.WayBack_WAY_BACK_WORDPRESS || h[4].GetSiteId() != w.shop.String() {
		t.Errorf("an update that can be undone: %v", h[4])
	}
	if b := h[6]; b.GetWayBack() != latelyv1.WayBack_WAY_BACK_SITE || b.GetGoneSiteId() != w.journal.String() || b.GetSiteId() != "" || !b.GetBackUntil().AsTime().Equal(w.now.Add(27*day)) {
		t.Errorf("a site that can come back: %v", b)
	}
	if h[7].GetName() != "Nordlicht Hosting" || strings.Contains(h[7].String(), "Jonas") {
		t.Errorf("a look: %v", h[7])
	}

	// A member reads nothing about people and looks, nor does a guest, nor whoever only looks as the customer.
	for who, ctx := range map[string]context.Context{
		"a member": w.as(w.tom, ""), "a guest": w.as(w.lena, ""),
		"a look": auth.WithPrincipal(bg, &auth.Principal{UserID: w.jonas, Look: &auth.Look{Customer: w.customer}}),
	} {
		got := lines(w.list(ctx, &latelyv1.ListLatelyRequest{}))
		if strings.Contains(got, "invited") || strings.Contains(got, "looked") || !strings.Contains(got, "Anna added the mailbox") || strings.Count(got, "\n") != 8 {
			t.Errorf("%s reads:\n%s", who, got)
		}
	}
	// The staff read it as the customer's owner does.
	if got := lines(w.list(w.as(w.jonas, auth.RoleOwner), &latelyv1.ListLatelyRequest{})); !strings.Contains(got, "Anna invited tom@example.com") || !strings.Contains(got, "You looked at your panel") {
		t.Errorf("the host reads:\n%s", got)
	}

	want(t, "only email", lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{Kind: email})), "You added the mailbox orders@tulips.example")
	// What was before a site broke.
	want(t, "before a moment", lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{Limit: 2, Until: timestamppb.New(w.now.Add(-time.Hour))})), `
	Deploy had api built anew
	Tom changed 14 files of shop`)

	// Who has left keeps their name. Somebody who no longer works for the host never had one here.
	w.exec("DELETE FROM memberships WHERE user_id IN ($1, $2)", w.tom, w.jonas)
	w.did(time.Second, w.anna, audit.ActionPersonRemoved, "customer", w.customer, map[string]string{"person": "tom@example.com", "user": w.tom.String()})
	if got := lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})); !strings.Contains(got, "Tom changed 14 files") || strings.Contains(got, "Jonas") || !strings.Contains(got, "Nordlicht Hosting gave you more room") {
		t.Errorf("after some have left:\n%s", got)
	}
	w.exec("DELETE FROM users WHERE id = $1", w.tom)
	if got := lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})); !strings.Contains(got, "Somebody who is no longer here changed 14 files of shop") {
		t.Errorf("after an account was deleted:\n%s", got)
	}
	out = w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})

	// In pages, it is the same.
	var pages, next string
	for range 20 {
		p := w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{Limit: 3, Before: next})
		if len(p.GetHappenings()) > 3 {
			t.Fatalf("a page of %d", len(p.GetHappenings()))
		}
		if pages += lines(p); p.GetNext() == "" {
			break
		}
		next = p.GetNext()
	}
	if pages != lines(out) {
		t.Errorf("in pages:\n%s", pages)
	}

	for _, req := range []*latelyv1.ListLatelyRequest{{AccountId: "x"}, {AccountId: w.project.String(), Before: "x"}, {AccountId: w.project.String(), Before: "-1"}, {AccountId: w.project.String(), Kind: 77}} {
		if _, err := w.svc.ListLately(w.as(w.anna, ""), req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: %v", req, err)
		}
	}
	if _, err := w.svc.ListLately(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{AccountId: uuid.NewString()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a project that is not there: %v", err)
	}
}

// What belongs together is one line, and what does not is not.
func TestTogether(t *testing.T) {
	w := newWorld(t)
	file := func(ago time.Duration, by uuid.UUID, path string) {
		w.did(ago, by, audit.ActionFileWritten, "hosting_account", w.project, map[string]string{"path": path, "project": "tulips"})
	}
	// It is 9:11 in the morning. Those of last night are of another day.
	file(9*time.Hour+30*time.Minute, w.tom, "notes.txt")
	file(9*time.Hour, w.tom, "notes.txt")
	file(5*time.Hour, w.tom, "notes.txt")
	file(5*time.Hour-time.Minute, w.tom, "notes.txt")
	file(5*time.Hour-2*time.Minute, w.lena, "notes.txt")
	file(5*time.Hour-3*time.Minute, w.lena, "sites/shop/public/a.php")
	file(5*time.Hour-4*time.Minute, w.lena, "sites/journal/public/b.php")
	file(5*time.Hour-5*time.Minute, w.lena, "sites/journal/public/deep/c.php")
	for i := range 3 {
		w.did(time.Hour-time.Duration(i)*time.Second, w.tom, audit.ActionMailboxCreated, "mailbox", uuid.New(), map[string]string{"address": fmt.Sprintf("m%d@tulips.example", i), "project": "tulips"})
	}
	out := w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})
	want(t, "together", lines(out), `
	Tom added 3 mailboxes
	Lena changed 2 files of journal
	Lena changed a.php of shop
	Lena changed notes.txt
	Tom changed notes.txt
	Tom changed notes.txt
	Tom changed notes.txt`)
	if h := out.GetHappenings()[1]; h.GetMore() != "In sites/journal/public" {
		t.Errorf("two files: %v", h)
	}
	if h := out.GetHappenings()[4]; h.GetSince() == nil || len(h.GetPaths()) != 1 {
		t.Errorf("one file twice: %v", h)
	}

	// Somebody who writes for hours is one line for each answer, and nothing gets lost.
	w.exec("ALTER TABLE audit_events DISABLE TRIGGER USER")
	w.exec("DELETE FROM audit_events")
	w.exec("ALTER TABLE audit_events ENABLE TRIGGER USER")
	w.exec(`INSERT INTO audit_events (occurred_at, actor_user_id, action, target_type, target_id, details, prev_hash, hash)
SELECT $1::timestamptz + n * interval '1 second', $2, 'hosting.file_written', 'hosting_account', $3::text, jsonb_build_object('path', 'data/' || n), '', decode(md5(n::text), 'hex') FROM generate_series(1, 4500) n`,
		w.now.Add(-3*time.Hour), w.tom, w.project.String())
	total, next := 0, ""
	for range 5 {
		p := w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{Before: next})
		for _, h := range p.GetHappenings() {
			var n int
			if _, err := fmt.Sscanf(h.GetWhat(), "changed %d files", &n); err != nil || len(h.GetPaths()) != 20 {
				t.Fatalf("%v: %v", h, err)
			}
			total += n
		}
		if next = p.GetNext(); next == "" {
			break
		}
	}
	if total != 4500 || next != "" {
		t.Errorf("%d files, next %q", total, next)
	}
}

// Whoever gets a project does not read what its people did before.
func TestAnotherCustomer(t *testing.T) {
	w := newWorld(t)
	w.did(3*time.Hour, w.anna, audit.ActionFileWritten, "hosting_account", w.project, map[string]string{"path": "secret.txt"})
	other, olga := uuid.New(), w.person("Olga")
	w.exec("INSERT INTO organizations (id, name, kind) VALUES ($1, 'Somebody else', 'customer')", other)
	w.exec("INSERT INTO memberships (user_id, organization_id, role) VALUES ($1, $2, 'owner')", olga, other)
	w.exec("UPDATE hosting_accounts SET customer_id = $2 WHERE id = $1", w.project, other)
	w.did(2*time.Hour, w.jonas, audit.ActionProjectMoved, "hosting_account", w.project, map[string]string{"name": "tulips"})
	w.did(time.Hour, olga, audit.ActionFileWritten, "hosting_account", w.project, map[string]string{"path": "new.txt"})
	want(t, "the new customer", lines(w.list(w.as(olga, ""), &latelyv1.ListLatelyRequest{})), `
	You changed new.txt
	Nordlicht Hosting gave you this project`)
	// In a project of the host's own, its people have their names.
	w.exec("UPDATE hosting_accounts SET customer_id = NULL WHERE id = $1", w.project)
	w.did(time.Minute, w.jonas, audit.ActionTerminalOpened, "hosting_account", w.project, nil)
	want(t, "the host's own", lines(w.list(w.as(olga, auth.RoleOwner), &latelyv1.ListLatelyRequest{})), "Jonas opened a terminal")
	// The chain still holds, with what stands beside it.
	if _, err := audit.Verify(bg, w.st.Queries()); err != nil {
		t.Errorf("the log: %v", err)
	}
}

// What was in the log before the update that has this is told as well, and the chain still holds.
func TestFromBefore(t *testing.T) {
	w := newWorld(t)
	w.did(3*time.Hour, w.anna, audit.ActionPersonInvited, "customer", w.customer, map[string]string{"email": "tom@example.com", "role": "member"})
	w.did(2*time.Hour, w.anna, audit.ActionMailboxCreated, "mailbox", uuid.New(), map[string]string{"address": "orders@tulips.example", "project": "tulips"})
	w.did(time.Hour, w.anna, audit.ActionSiteLocked, "site", w.shop, map[string]string{"name": "shop"})
	w.did(time.Hour, w.jonas, audit.ActionInvoiceIssued, "invoice", uuid.New(), nil)
	before := lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{}))
	if strings.Count(before, "\n") != 3 {
		t.Fatalf("told:\n%s", before)
	}
	w.exec("ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_change")
	w.exec("UPDATE audit_events SET project_id = NULL, customer_id = NULL")
	w.exec("ALTER TABLE audit_events ENABLE TRIGGER audit_events_no_change")
	if got := lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})); got != "" {
		t.Fatalf("still told:\n%s", got)
	}
	file, err := os.ReadFile("../store/migrations/00169_whose_events.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, part, _ := strings.Cut(string(file), "ALTER TABLE audit_events DISABLE TRIGGER")
	part, _, ok := strings.Cut(part, "CREATE INDEX")
	if !ok {
		t.Fatal("the migration is not as this test knows it")
	}
	w.exec("ALTER TABLE audit_events DISABLE TRIGGER" + part)
	if got := lines(w.list(w.as(w.anna, ""), &latelyv1.ListLatelyRequest{})); got != before {
		t.Errorf("after the update:\n%s", got)
	}
	if _, err := audit.Verify(bg, w.st.Queries()); err != nil {
		t.Errorf("the log: %v", err)
	}
	if _, err := w.st.Pool().Exec(bg, "UPDATE audit_events SET project_id = NULL"); err == nil {
		t.Error("the log can be changed after the update")
	}
}
