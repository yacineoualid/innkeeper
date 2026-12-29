// SPDX-License-Identifier: AGPL-3.0-only

package resellers

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	resellerv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/reseller/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func (h *harness) stops(id string) string {
	h.t.Helper()
	res, err := h.s.ReadReseller(h.ctx, &resellerv1.ReadResellerRequest{Id: id})
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, s := range res.GetReseller().GetStops() {
		out = append(out, strings.TrimPrefix(s.GetKind().String(), "RESELLER_STOP_KIND_")+": "+s.GetReason()+" "+s.GetBy())
	}
	return strings.Join(out, "; ")
}

// TestStopReseller: each reason is taken away by whoever gave it.
func TestStopReseller(t *testing.T) {
	h := newHarness(t)
	agency := h.reseller("Agency")
	bakery := h.customer("Bakery")
	h.give(agency, bakery)

	_, err := h.s.StopReseller(h.ctx, &resellerv1.StopResellerRequest{Id: agency})
	h.wants("without a reason", err, connect.CodeInvalidArgument, "say why")
	_, err = h.s.StopReseller(h.ctx, &resellerv1.StopResellerRequest{Id: bakery, Reason: "x"})
	h.wants("one that is none", err, connect.CodeNotFound, "no reseller")
	_, err = h.s.LetResellerGoOn(h.ctx, &resellerv1.LetResellerGoOnRequest{Id: agency})
	h.wants("one that is not stopped", err, connect.CodeFailedPrecondition, "you have not stopped")
	for _, why := range []string{"Call us.", "Write to us."} {
		if _, err := h.s.StopReseller(h.ctx, &resellerv1.StopResellerRequest{Id: agency, Reason: why}); err != nil {
			t.Fatal(err)
		}
	}
	set := func(stop Stop, reason string) (free bool) {
		t.Helper()
		if err := h.st.Tx(t.Context(), func(q *db.Queries) (err error) {
			free, err = h.s.SetStopped(t.Context(), q, uuid.MustParse(agency), Because{Stop: stop, Reason: reason}, h.s.cfg.Now())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return free
	}
	if set(StopUnpaid, "Bill 7 is not paid.") {
		t.Error("free with two reasons")
	}
	if got := h.stops(agency); got != "STAFF: Write to us. Olive; UNPAID: Bill 7 is not paid. " {
		t.Errorf("%q", got)
	}
	if free, again := set(StopUnpaid, ""), set(StopUnpaid, ""); free || again || set(StopEnded, "") {
		t.Error("free although the staff have a reason")
	}
	if _, err := h.s.LetResellerGoOn(h.ctx, &resellerv1.LetResellerGoOnRequest{Id: agency}); err != nil || h.stops(agency) != "" {
		t.Errorf("%v, %q", err, h.stops(agency))
	}
	set(StopUnpaid, "Bill 7 is not paid.")
	_, err = h.s.LetResellerGoOn(h.ctx, &resellerv1.LetResellerGoOnRequest{Id: agency})
	h.wants("what is not paid", err, connect.CodeFailedPrecondition, "you have not stopped")
	if !set(StopUnpaid, "") {
		t.Error("not free after the payment")
	}
	if got := h.text(`SELECT string_agg(action || ' ' || (details->>'kind'), ', ' ORDER BY id) FROM audit_events WHERE action IN ('resellers.stopped', 'resellers.goes_on')`); got !=
		"resellers.stopped staff, resellers.stopped staff, resellers.stopped unpaid, resellers.goes_on unpaid, resellers.goes_on staff, resellers.stopped unpaid, resellers.goes_on unpaid" {
		t.Error(got)
	}
}

// TestSuspendBelow: all projects of a reseller's customers stand still, and go on, with one click.
func TestSuspendBelow(t *testing.T) {
	h := newHarness(t)
	suspended := map[uuid.UUID]string{}
	h.s.cfg.Suspend = suspends(h, suspended)
	agency, other := h.reseller("Agency"), h.reseller("Other")
	bakery, cafe, theirs := h.customer("Bakery"), h.customer("Cafe"), h.customer("Theirs")
	node := h.one(`INSERT INTO nodes (id, name, roles, enrolled_at, cert_serial, cert_expires_at, facts) VALUES (gen_random_uuid(), 'n', '{web}', now(), 's', now(), '{}') RETURNING id`)
	project := func(customer, name string) uuid.UUID {
		id := h.one(`INSERT INTO hosting_accounts (name, node_id, cpu_percent, memory_bytes, processes, created_at, updated_at, customer_id) VALUES ($1, $2, 1, 1, 1, now(), now(), $3) RETURNING id`, name, node, customer)
		h.one(`INSERT INTO sites (account_id, name, kind, preview, created_at, updated_at) VALUES ($1, 'main', 'static', $2, now(), now()) RETURNING id`, id, name)
		return uuid.MustParse(fmt.Sprint(id))
	}
	bread, cake, coffee, not := project(bakery, "bread"), project(bakery, "cake"), project(cafe, "coffee"), project(theirs, "not")
	own := project(agency, "own")
	h.give(agency, bakery, cafe)
	h.give(other, theirs)
	read := func() *resellerv1.Reseller {
		t.Helper()
		res, err := h.s.ReadReseller(h.ctx, &resellerv1.ReadResellerRequest{Id: agency})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetReseller()
	}
	if r := read(); r.GetSites() != 3 || r.GetSuspended() != 0 {
		t.Errorf("%v", r)
	}
	_, err := h.s.SuspendTheirProjects(h.ctx, &resellerv1.SuspendTheirProjectsRequest{Id: agency})
	h.wants("without a reason", err, connect.CodeInvalidArgument, "say why")
	res, err := h.s.SuspendTheirProjects(h.ctx, &resellerv1.SuspendTheirProjectsRequest{Id: agency, Reason: "Ask your provider."})
	if err != nil || res.GetReseller().GetSuspended() != 3 || res.GetReseller().GetSites() != 0 {
		t.Fatalf("%v, %v", res, err)
	}
	for id, want := range map[uuid.UUID]string{bread: "Ask your provider.", cake: "Ask your provider.", coffee: "Ask your provider.", not: "", own: ""} {
		if suspended[id] != want {
			t.Errorf("%s: %q, want %q", id, suspended[id], want)
		}
	}
	// Whoever goes to somebody else does not stand still for them any more.
	h.give("", cafe)
	if suspended[coffee] != "" || suspended[bread] == "" {
		t.Errorf("%v", suspended)
	}
	if res, err := h.s.LetTheirProjectsGoOn(h.ctx, &resellerv1.LetTheirProjectsGoOnRequest{Id: agency}); err != nil || res.GetReseller().GetSuspended() != 0 || suspended[bread] != "" || suspended[cake] != "" {
		t.Errorf("%v, %v, %v", res, err, suspended)
	}
	if got := h.text(`SELECT string_agg(action || ' ' || (details->>'projects'), ', ' ORDER BY id) FROM audit_events WHERE action LIKE 'resellers.projects%'`); got != "resellers.projects_suspended 3, resellers.projects_go_on 2" {
		t.Error(got)
	}
	// Nothing to do is nothing to write down.
	if _, err := h.s.LetTheirProjectsGoOn(h.ctx, &resellerv1.LetTheirProjectsGoOnRequest{Id: agency}); err != nil {
		t.Error(err)
	}
}

// TestNothingNew: a stopped reseller makes nothing new, and neither do their customers.
func TestNothingNew(t *testing.T) {
	roles := auth.ResellerPermissions(auth.CustomerOwner, true)
	for _, p := range []string{auth.PermProjectsManage, auth.PermCustomersManage, auth.PermPeopleManage, auth.PermPlansManage, auth.PermBrandsManage, auth.PermHostingManage, auth.PermProjectsMake, auth.PermBackupsTake} {
		if slices.Contains(roles, p) || !slices.Contains(auth.ResellerPermissions(auth.CustomerOwner, false), p) {
			t.Errorf("%s", p)
		}
	}
	for _, p := range []string{auth.PermSupportAnswer, auth.PermProjectsRead, auth.PermCustomersRead} {
		if !slices.Contains(roles, p) {
			t.Errorf("not %s", p)
		}
	}
}

// suspends keeps what is suspended for a reseller, as the service of projects does.
func suspends(h *harness, all map[uuid.UUID]string) func(context.Context, pgx.Tx, *db.Queries, uuid.UUID, suspend.Kind, string, *uuid.UUID, time.Time) (bool, error) {
	return func(ctx context.Context, _ pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error) {
		if kind != suspend.Above {
			h.t.Errorf("suspended for %s", kind)
		}
		all[id] = reason
		if _, err := suspend.Set(ctx, q, id, kind, reason, by, nil, now); err != nil {
			return false, err
		}
		return true, nil
	}
}
