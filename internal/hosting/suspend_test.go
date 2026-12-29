// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestSuspend(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web").String()
	var told []string
	anybody := true
	h.svc.cfg.Tell = func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer uuid.UUID, subject, text string) (bool, error) {
		told = append(told, customer.String()+": "+subject+"\n"+text)
		return anybody, nil
	}
	bakery := h.customer("Annas Bakery")
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "shop", CustomerId: bakery})
	if err != nil {
		t.Fatal(err)
	}
	shop, own := res.GetAccount(), h.mustCreate("own", "")
	h.sync()
	suspend := func(id, reason string, silent bool) (bool, error) {
		res, err := h.h.SuspendAccount(h.owner, &hostingv1.SuspendAccountRequest{Id: id, Reason: reason, Silent: silent})
		return res.GetTold(), err
	}
	resume := func(id string, silent bool) (bool, error) {
		res, err := h.h.ResumeAccount(h.owner, &hostingv1.ResumeAccountRequest{Id: id, Silent: silent})
		return res.GetTold(), err
	}
	is := func(what string, suspended bool, state hostingv1.AccountState) {
		t.Helper()
		if _, spec := h.object(node, shop.GetId()); spec.GetSuspended() != suspended || spec.GetHeld() {
			t.Errorf("%s: the server hears %v", what, spec)
		}
		if a := h.account(shop.GetId()); a.GetState() != state || (a.GetSuspension() != nil) != suspended {
			t.Errorf("%s: %v, %v", what, a.GetState(), a.GetSuspension())
		}
	}
	report := func() {
		t.Helper()
		o, _ := h.object(node, shop.GetId())
		h.report(shop, o.Generation, "ready", "", "")
	}

	for reason, code := range map[string]connect.Code{"": connect.CodeInvalidArgument, " \n ": connect.CodeInvalidArgument, strings.Repeat("ä", 1001): connect.CodeInvalidArgument, "a\x00b": connect.CodeInvalidArgument, "a\xffb": connect.CodeInvalidArgument} {
		if _, err := suspend(shop.GetId(), reason, false); connect.CodeOf(err) != code {
			t.Errorf("because of %.10q: %v", reason, err)
		}
	}
	for id, code := range map[string]connect.Code{"x": connect.CodeInvalidArgument, uuid.NewString(): connect.CodeNotFound} {
		if _, err := suspend(id, "why", false); connect.CodeOf(err) != code {
			t.Errorf("suspend %s: %v", id, err)
		}
		if _, err := resume(id, false); connect.CodeOf(err) != code {
			t.Errorf("resume %s: %v", id, err)
		}
	}

	if ok, err := suspend(shop.GetId(), " Your site sends its visitors to a harmful page.\r\nPlease call us. ", false); err != nil || !ok {
		t.Fatalf("told %v, %v", ok, err)
	}
	h.sync()
	is("asked for", true, hostingv1.AccountState_ACCOUNT_STATE_APPLYING)
	report()
	is("done", true, hostingv1.AccountState_ACCOUNT_STATE_SUSPENDED)
	const reason = "Your site sends its visitors to a harmful page.\nPlease call us."
	if s := h.account(shop.GetId()).GetSuspension(); s.GetReason() != reason || s.GetBy() != "Olive Owner" || !s.GetAt().AsTime().Equal(h.now) {
		t.Errorf("suspended: %v", s)
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], bakery+": Your project shop is suspended\n") || !strings.Contains(told[0], "\n  Your site sends its visitors to a harmful page.\n  Please call us.\n") {
		t.Errorf("told %q", told)
	}
	if d := h.auditEvent(audit.ActionAccountSuspended); d["name"] != "shop" || d["reason"] != reason {
		t.Errorf("audit %v", d)
	}

	// Asked for again, nothing happens; another reason is news.
	if ok, err := suspend(shop.GetId(), reason, false); err != nil || ok || len(h.events.take()) != 0 || len(told) != 1 {
		t.Errorf("the same again: %v, %v, told %d times", ok, err, len(told))
	}
	since := h.now
	h.now = h.now.Add(time.Hour)
	if _, err := suspend(shop.GetId(), "It is mended. We look at it.", false); err != nil || len(told) != 2 || !strings.Contains(told[1], "Your project shop is suspended: news") {
		t.Errorf("another reason: %v, told %q", err, told)
	}
	h.sync()
	report()
	if s := h.account(shop.GetId()).GetSuspension(); s.GetReason() != "It is mended. We look at it." || !s.GetAt().AsTime().Equal(since) {
		t.Errorf("another reason: %v", s)
	}

	// What its people see, and may do.
	a := h.account(shop.GetId())
	if !slices.Contains(a.GetPermissions(), auth.PermHostingManage) {
		t.Errorf("the staff may %v", a.GetPermissions())
	}
	at := h.now
	for _, role := range auth.CustomerRoles() {
		got := permissionsIn(db.ListHostingAccountsRow{CustomerRole: role.ID, SuspendedAt: &at}, &auth.Principal{})
		if slices.Contains(got, auth.PermHostingManage) || slices.Contains(got, auth.PermProjectsMake) || slices.Contains(got, auth.PermPeopleManage) || !slices.Contains(got, auth.PermHostingRead) {
			t.Errorf("as %s one may %v", role.ID, got)
		}
	}

	anybody = false
	if ok, err := resume(shop.GetId(), false); err != nil || ok || len(told) != 3 || !strings.Contains(told[2], ": Your project shop goes on\n") {
		t.Errorf("resume: %v, %v, told %q", ok, err, told)
	}
	h.sync()
	report()
	is("it goes on", false, hostingv1.AccountState_ACCOUNT_STATE_READY)
	h.auditEvent(audit.ActionAccountResumed)
	if _, err := resume(shop.GetId(), false); err != nil || len(h.events.take()) != 0 || len(told) != 3 {
		t.Errorf("resumed twice: %v, told %d times", err, len(told))
	}

	// Nobody is written to if the staff say so, nor about a project of the host's own.
	if _, err := suspend(shop.GetId(), "why", true); err != nil || len(told) != 3 {
		t.Errorf("silently: %v, told %d times", err, len(told))
	}
	if _, err := suspend(own.GetId(), "why", false); err != nil || len(told) != 3 {
		t.Errorf("the host's own: %v, told %d times", err, len(told))
	}

	// A suspended project can be removed, and comes back as it went.
	h.backedUp(shop.GetId())
	if h.remove(&hostingv1.RemoveAccountRequest{Id: shop.GetId()}) {
		t.Fatal("it waits for a last backup without a place for one")
	}
	h.sync()
	if _, err := resume(shop.GetId(), false); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("resume a removed one: %v", err)
	}
	h.confirmAll()
	if _, err := h.revive(shop.GetId()); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if _, spec := h.object(node, shop.GetId()); !spec.GetSuspended() || !spec.GetHeld() {
		t.Errorf("it came back as %v", spec)
	}
}

// TestReasonsSideBySide has a project suspended by the staff, for a bill, and as its product
// ended. It goes on once none is left.
func TestReasonsSideBySide(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	told := 0
	h.svc.cfg.Tell = func(context.Context, pgx.Tx, *db.Queries, uuid.UUID, string, string) (bool, error) {
		told++
		return true, nil
	}
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "shop", CustomerId: h.customer("Annas Bakery")})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(res.GetAccount().GetId())
	set := func(kind suspend.Kind, reason string) (changed bool) {
		t.Helper()
		if err := h.st.TxPgx(t.Context(), func(tx pgx.Tx, q *db.Queries) error {
			var err error
			changed, err = h.svc.Suspend(t.Context(), tx, q, id, kind, reason, nil, h.now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return changed
	}
	resume := func() (*hostingv1.ResumeAccountResponse, error) {
		return h.h.ResumeAccount(h.owner, &hostingv1.ResumeAccountRequest{Id: id.String()})
	}
	is := func(what string, kinds ...hostingv1.SuspensionKind) {
		t.Helper()
		var got []hostingv1.SuspensionKind
		s := h.account(id.String()).GetSuspension()
		for _, r := range s.GetReasons() {
			got = append(got, r.GetKind())
		}
		if !slices.Equal(got, kinds) || (s != nil) != (len(kinds) > 0) || s != nil && s.GetReason() != s.GetReasons()[0].GetReason() {
			t.Errorf("%s: %v", what, s)
		}
	}
	const (
		staff  = hostingv1.SuspensionKind_SUSPENSION_KIND_STAFF
		unpaid = hostingv1.SuspensionKind_SUSPENSION_KIND_UNPAID
		ended  = hostingv1.SuspensionKind_SUSPENSION_KIND_ENDED
	)

	first := h.now
	if !set(suspend.Unpaid, "INV-1 is not paid") || set(suspend.Unpaid, "INV-2 is not paid") {
		t.Error("the first reason stops it, and the same again changes nothing")
	}
	is("a bill", unpaid)
	if _, err := resume(); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "give the customer more time") {
		t.Errorf("the staff let it go on: %v", err)
	}
	h.now = h.now.Add(time.Hour)
	if _, err := h.h.SuspendAccount(h.owner, &hostingv1.SuspendAccountRequest{Id: id.String(), Reason: "It sends spam"}); err != nil || told != 1 {
		t.Errorf("suspend it for spam, too: %v, told %d times", err, told)
	}
	if set(suspend.Ended, "It ended") {
		t.Error("it stood still already")
	}
	is("all three", staff, unpaid, ended)
	if s := h.account(id.String()).GetSuspension(); !s.GetAt().AsTime().Equal(first) || s.GetReason() != "It sends spam" || s.GetBy() != "Olive Owner" || s.GetReasons()[1].GetReason() != "INV-1 is not paid" || s.GetReasons()[1].GetBy() != "" {
		t.Errorf("what people see: %v", s)
	}
	// The staff take theirs away, and that of the product. The bill is still not paid, and
	// nobody is told that anything goes on.
	if r, err := resume(); err != nil || !r.GetUnpaid() || r.GetTold() || told != 1 {
		t.Errorf("the staff's reason is gone: %v, %v, told %d times", r, err, told)
	}
	is("the bill is left", unpaid)
	if !set(suspend.Unpaid, "") || set(suspend.Unpaid, "") {
		t.Error("with the payment, it goes on, and only once")
	}
	is("none")

	// While a bill is not paid, its customer makes no other project.
	a, err := h.st.Queries().GetHostingAccount(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	may := func() error { return notTooMany(t.Context(), h.st.Queries(), *a.CustomerID, h.now) }
	if err := may(); err != nil {
		t.Errorf("one more project: %v", err)
	}
	set(suspend.Staff, "It sends spam")
	if err := may(); err != nil {
		t.Errorf("one more while one is suspended for spam: %v", err)
	}
	set(suspend.Unpaid, "INV-3 is not paid")
	if err := may(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("one more while a bill is not paid: %v", err)
	}
}

// TestSuspendedStaysNew: a new customer with whom something was wrong is new for longer, and one
// whom the host knows does not become new (ADR-0052, decision 9).
func TestSuspendedStaysNew(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	known, newer := h.customer("Anna"), h.customer("Mallory")
	h.exec("UPDATE organizations SET new_until = now() + interval '2 days' WHERE id = $1", newer)
	for name, customer := range map[string]string{"bakery": known, "loans": newer} {
		res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, CustomerId: customer})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.h.SuspendAccount(h.owner, &hostingv1.SuspendAccountRequest{Id: res.GetAccount().GetId(), Reason: "It sends spam."}); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]bool{known: false, newer: true} {
		org, err := h.st.Queries().GetCustomer(bg, uuid.MustParse(id))
		if err != nil || (org.NewUntil != nil) != want || want && time.Until(*org.NewUntil) < suspend.NewFor-time.Hour {
			t.Errorf("%s is new until %v, %v", org.Name, org.NewUntil, err)
		}
	}
}

// TestSuspendedOfABrand: the page of a suspended site leads to the panel that its customer knows, also
// once that is another (ADR-0067, decision 21).
func TestSuspendedOfABrand(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web").String()
	var blue uuid.UUID
	if err := h.st.Pool().QueryRow(bg, `INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'Blue', 'panel.blue.example', now(), now()) RETURNING id`).Scan(&blue); err != nil {
		t.Fatal(err)
	}
	bakery := h.customer("Annas Bakery")
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "shop", CustomerId: bakery})
	if err != nil {
		t.Fatal(err)
	}
	shop, own := res.GetAccount(), h.mustCreate("own", "")
	h.sync()
	is := func(what, want string) {
		t.Helper()
		h.sync()
		if _, spec := h.object(node, shop.GetId()); spec.GetPanel() != want {
			t.Errorf("%s: it leads to %q, want %q", what, spec.GetPanel(), want)
		}
		if _, spec := h.object(node, own.GetId()); spec.GetPanel() != "" {
			t.Errorf("%s: the host's own leads to %q", what, spec.GetPanel())
		}
	}
	moves := func(typ string, of uuid.UUID) {
		t.Helper()
		if err := h.svc.syncSuspended(bg, jobs.Event{Type: typ, Subject: of.String()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{shop.GetId(), own.GetId()} {
		if _, err := h.h.SuspendAccount(h.owner, &hostingv1.SuspendAccountRequest{Id: id, Reason: "It sends spam."}); err != nil {
			t.Fatal(err)
		}
	}
	is("of the first", "")
	h.exec(`UPDATE organizations SET brand_id = $1 WHERE id = $2`, blue, bakery)
	moves(brands.EventCustomer, uuid.MustParse(bakery))
	is("its customer is with the brand now", "panel.blue.example")
	h.exec(`UPDATE brands SET host = 'my.blue.example' WHERE id = $1`, blue)
	moves(brands.EventChanged, blue)
	is("the brand has another address", "my.blue.example")
	if _, err := h.h.ResumeAccount(h.owner, &hostingv1.ResumeAccountRequest{Id: shop.GetId()}); err != nil {
		t.Fatal(err)
	}
	is("it goes on", "")
}

// TestSuspendedForAWarning: whoever decides about a warning of a bank does so in one place, and
// a project does not get stuck once that is done (ADR-0052, decision 13).
func TestSuspendedForAWarning(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	mallory := h.customer("Mallory")
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "loans", CustomerId: mallory})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(res.GetAccount().GetId())
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		_, err := h.svc.Suspend(bg, tx, q, id, suspend.Fraud, "The bank says so.", nil, time.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	h.exec(`WITH s AS (UPDATE sellers SET (legal_name, address_lines, city, country, currency, created_at, updated_at) = ROW('Ada', '{A street}', 'Berlin', 'DE', 'EUR', now(), now()) RETURNING id),
		i AS (INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) SELECT id, $1, 'invoice', 'EUR', 1, 0, 1, 'en', now(), now() FROM s RETURNING id),
		p AS (INSERT INTO payment_services (id, seller_id, service, account_id, account_name, country, real, public_key, key_sealed, key_hint, missing, checked_at, connected_at) SELECT gen_random_uuid(), id, 'stripe', 'a', 'Ada', 'DE', true, 'p', 'k', 'h', '{}', now(), now() FROM s RETURNING id),
		a AS (INSERT INTO payment_attempts (service_id, invoice_id, customer_id, currency, amount, real, created_at, looked_at) SELECT p.id, i.id, $1, 'EUR', 1, true, now(), now() FROM p, i RETURNING id)
		INSERT INTO fraud_warnings (attempt_id, reason, taken, stopped, heard_at) SELECT id, 'misc', false, true, now() FROM a`, mallory)
	resume := func() error {
		_, err := h.h.ResumeAccount(h.owner, &hostingv1.ResumeAccountRequest{Id: id.String()})
		return err
	}
	if err := resume(); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Decide about that first") {
		t.Errorf("before anybody decided: %v", err)
	}
	if a := h.account(id.String()); len(a.GetSuspension().GetReasons()) != 1 || a.GetSuspension().GetReasons()[0].GetKind() != hostingv1.SuspensionKind_SUSPENSION_KIND_FRAUD {
		t.Errorf("suspended for %v", a.GetSuspension())
	}
	h.exec(`UPDATE fraud_warnings SET state = 'gave_back', decided_at = now()`)
	if err := resume(); err != nil {
		t.Errorf("once it is decided: %v", err)
	}
	if a := h.account(id.String()); a.GetSuspension() != nil {
		t.Errorf("still suspended for %v", a.GetSuspension())
	}
}

// TestSuspendForTheLaw: whoever is suspended for the law or for the terms hears why (ADR-0052,
// decision 24), and reads it in the panel.
func TestSuspendForTheLaw(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	var told []string
	h.svc.cfg.Tell = func(_ context.Context, _ pgx.Tx, _ *db.Queries, _ uuid.UUID, subject, text string) (bool, error) {
		told = append(told, subject+"\n"+text)
		return true, nil
	}
	h.svc.cfg.Host = func(context.Context, *db.Queries, uuid.UUID) (suspend.Host, error) {
		return suspend.Host{Name: "Ada Hosting", Email: "help@ada.example", Language: "de"}, nil
	}
	shop := must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "shop", CustomerId: h.customer("Anna")})).GetAccount().GetId()
	h.sync()
	req := &hostingv1.SuspendAccountRequest{Id: shop, Reason: "Eine Seite fragt nach Passwörtern.", Silent: true, Grounds: &hostingv1.SuspensionGrounds{
		Ground: hostingv1.SuspensionGround_SUSPENSION_GROUND_LAW, Basis: "§ 202c StGB", Because: "Sie sammelt Passwörter.", Found: hostingv1.SuspensionFound_SUSPENSION_FOUND_PROGRAM,
	}}
	if _, err := h.h.SuspendAccount(h.owner, req); connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "has to hear of it") {
		t.Errorf("silently: %v", err)
	}
	req.Silent = false
	if res, err := h.h.SuspendAccount(h.owner, req); err != nil || !res.GetTold() || len(told) != 1 || !strings.Contains(told[0], "Ada Hosting hat Ihr Projekt shop gesperrt.") || !strings.Contains(told[0], "Das verstößt gegen das Gesetz: § 202c StGB") || !strings.Contains(told[0], "help@ada.example") {
		t.Errorf("told %q, %v", told, err)
	}
	if g := h.account(shop).GetSuspension().GetReasons()[0].GetGrounds(); g.GetBasis() != "§ 202c StGB" || g.GetFound() != hostingv1.SuspensionFound_SUSPENSION_FOUND_PROGRAM {
		t.Errorf("the panel has %v", g)
	}
	if d := h.auditEvent(audit.ActionAccountSuspended); d["ground"] != "law" || d["basis"] != "§ 202c StGB" {
		t.Errorf("audit %v", d)
	}
	// Another law is news, with the same words about what happened.
	req.Grounds.Basis = "§ 263 StGB"
	if _, err := h.h.SuspendAccount(h.owner, req); err != nil || len(told) != 2 || !strings.Contains(told[1], "Neues dazu") {
		t.Errorf("another law: %q, %v", told, err)
	}
	if _, err := h.h.ResumeAccount(h.owner, &hostingv1.ResumeAccountRequest{Id: shop}); err != nil || len(told) != 3 || !strings.HasPrefix(told[2], "Ihr Projekt shop läuft weiter") {
		t.Errorf("it goes on: %q, %v", told, err)
	}
	storetest.Happened(t, h.st, "customer.created project.created project.suspended project.resumed")
}
