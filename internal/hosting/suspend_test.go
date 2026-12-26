// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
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
