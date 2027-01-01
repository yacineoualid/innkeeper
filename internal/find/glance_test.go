// SPDX-License-Identifier: AGPL-3.0-only

package find

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	findv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// seen is what somebody sees of each customer, by name.
func (n *town) seen(ctx context.Context, reseller string) map[string]string {
	n.Helper()
	out := map[string]string{}
	r, err := n.svc.GlanceAtCustomers(ctx, &findv1.GlanceAtCustomersRequest{ResellerId: reseller})
	if err != nil {
		n.Fatal(err)
	}
	names := map[string]string{n.tulips.String(): "tulips", n.bikes.String(): "bikes", n.agency.String(): "agency", n.quinces.String(): "quinces"}
	for _, g := range r.GetCustomers() {
		says := []string{fmt.Sprintf("%v %d domains %d projects %d sites", g.GetPlans(), g.GetDomains(), g.GetProjects(), g.GetSites())}
		add := func(n uint32, what string, since interface{ AsTime() time.Time }, set bool) {
			if n > 0 || set {
				says = append(says, fmt.Sprintf("%d %s since %s", n, what, since.AsTime().Format("2 Jan 15:04")))
			}
		}
		add(g.GetSuspended(), "suspended", g.GetSuspendedSince(), g.GetSuspendedSince() != nil)
		add(g.GetDown(), "down", g.GetDownSince(), g.GetDownSince() != nil)
		add(g.GetWaiting(), "waiting", g.GetWaitingSince(), g.GetWaitingSince() != nil)
		for _, m := range g.GetMonthly() {
			says = append(says, fmt.Sprintf("pays %d %s", m.GetUnits(), m.GetCurrency()))
		}
		for _, m := range g.GetOwed() {
			says = append(says, fmt.Sprintf("owes %d %s", m.GetUnits(), m.GetCurrency()))
		}
		if at := g.GetLateSince(); at != nil {
			says = append(says, "late since "+at.AsTime().Format("2 Jan"))
		}
		out[names[g.GetCustomerId()]] = strings.Join(says, ", ")
	}
	return out
}

// TestGlance has everybody look at all customers, and read only what they may.
func TestGlance(t *testing.T) {
	n := newTown(t)
	n.svc.cfg.Monthly = func(_ context.Context, _ *db.Queries, firms []uuid.UUID) (map[uuid.UUID][]*salesv1.Money, error) {
		out := map[uuid.UUID][]*salesv1.Money{}
		for _, f := range firms {
			switch f {
			case n.host:
				out[n.bikes] = []*salesv1.Money{form.Message(1200, "EUR")}
				out[n.quinces] = []*salesv1.Money{form.Message(1, "EUR")} // the host does not see it
			case n.firm:
				out[n.quinces] = []*salesv1.Money{form.Message(700, "EUR")}
			}
		}
		return out, nil
	}
	n.exec("INSERT INTO plans (name, created_at, updated_at) VALUES ('Medium', now(), now())")
	n.exec("UPDATE hosting_accounts SET plan_id = (SELECT id FROM plans WHERE name = 'Medium') WHERE customer_id = $1", n.bikes)
	n.exec("UPDATE hosting_accounts SET suspended_at = $2, suspended_for = 'x' WHERE id = $1", n.bikeSecond, n.now.Add(-time.Hour))
	n.exec(`INSERT INTO alerts (kind, subject, node_id, site_id, grave, summary, began_at, ended_at)
		SELECT 'site', x.subject, $1, s.id, true, '', $2::timestamptz - x.ago, x.ended FROM sites s, (VALUES ('tulip-tree.example', interval '40 minutes', NULL::timestamptz), ('www.tulip-tree.example', interval '30 minutes', NULL), ('old.example', interval '9 days', now())) x(subject, ago, ended) WHERE s.name = 'tulip-site'`, n.node, n.now)
	// An older bill is not paid, and what it owes is late since then. Nobody owes what was taken back, or a draft.
	n.bill(n.host, n.bikes, "BIKE-0", "2026-12-01", 500)
	n.exec("INSERT INTO invoices (seller_id, customer_id, kind, currency, net, tax, gross, language, created_at, updated_at) VALUES ($1, $2, 'invoice', 'EUR', 9, 0, 9, 'en', now(), now())", n.host, n.tulips)

	tulips, bikes := "[] 2 domains 1 projects 1 sites, 1 down since 31 Dec 08:31", "[Medium] 1 domains 2 projects 2 sites, 1 suspended since 31 Dec 08:11"
	waits := map[string]string{"tulips": ", 1 waiting since 31 Dec 08:02", "bikes": ", 1 waiting since 31 Dec 08:41"}
	money := ", pays 1200 EUR, owes 2400 EUR, late since 15 Dec"
	for _, c := range []struct {
		who            string
		ctx            context.Context
		tickets, money bool
	}{{"the owner", n.owner, true, true}, {"a system administrator", n.admin, true, false}, {"billing", n.billing, true, true}, {"support", n.support, true, false}, {"an auditor", n.au, false, true}} {
		want := map[string]string{"tulips": tulips, "bikes": bikes, "agency": "[] 0 domains 0 projects 0 sites", "quinces": "[] 0 domains 1 projects 1 sites"}
		if c.tickets {
			want["tulips"], want["bikes"] = want["tulips"]+waits["tulips"], want["bikes"]+waits["bikes"]
		}
		if c.money {
			want["bikes"] += money
			want["quinces"] += ", pays 1 EUR"
		}
		got := n.seen(c.ctx, "")
		for name, w := range want {
			if got[name] != w {
				t.Errorf("%s reads of %s\n  %s\nand not\n  %s", c.who, name, got[name], w)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s sees %d customers", c.who, len(got))
		}
	}
	// A reseller sees their own customers, what these asked them, and what these pay them.
	if got := n.seen(n.rita, n.agency.String()); len(got) != 1 || got["quinces"] != "[] 0 domains 1 projects 1 sites, 1 waiting since 31 Dec 08:51, pays 700 EUR, owes 1900 EUR, late since 15 Nov" {
		t.Errorf("a reseller sees %v", got)
	}
	for who, ctx := range map[string]context.Context{"a customer": n.anna, "another reseller's": n.bert, "nobody": n.nobody} {
		if _, err := n.svc.GlanceAtCustomers(ctx, &findv1.GlanceAtCustomersRequest{}); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s sees all: %v", who, err)
		}
		if _, err := n.svc.GlanceAtCustomers(ctx, &findv1.GlanceAtCustomersRequest{ResellerId: n.agency.String()}); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s sees a reseller's: %v", who, err)
		}
	}
}
