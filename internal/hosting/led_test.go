// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// An old server that leads visitors and mail on to a project is known to its sites and its
// domains, and to those of no other project (ADR-0064).
func TestLeadFrom(t *testing.T) {
	h := newHarness(t)
	main := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out")
	shop, other := h.mustCreate("shop", main.String()).GetId(), h.mustCreate("other", main.String()).GetId()
	mail := h.withMail()
	h.svc.cfg.MX.(mailRecords)["shop.example MX"] = "10 mx.old.example." //nolint:forcetypeassert // set in withMail
	type both struct{ site, domain string }
	made := func(project, name string) both {
		t.Helper()
		s, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "site", Domain: name})
		if err != nil {
			t.Fatal(err)
		}
		d, err := mail.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return both{s.GetSite().GetId(), d.GetDomain().GetId()}
	}
	led, notLed := made(shop, "shop.example"), made(other, "other.example")
	h.sync()
	lead := func(from ...string) error {
		var a []netip.Addr
		for _, f := range from {
			a = append(a, netip.MustParseAddr(f))
		}
		return h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
			return h.svc.LeadFrom(bg, tx, q, uuid.MustParse(shop), a, []string{"shop.example"})
		})
	}
	check := func(when string, of both, want []string) {
		t.Helper()
		if got := h.siteSpec(of.site).GetLedFrom(); !slices.Equal(got, want) {
			t.Errorf("%s, the site knows %v", when, got)
		}
		_, obj := h.mailObject(main, post.DomainKind, uuid.MustParse(of.domain))
		if d := obj.GetMailDomain(); !slices.Equal(d.GetLedFrom(), want) || d.GetReceives() != (len(want) > 0) {
			t.Errorf("%s, the domain knows %v, and takes mail: %t", when, d.GetLedFrom(), d.GetReceives())
		}
	}
	check("before", led, nil)
	if err := lead("203.0.113.8", "::ffff:203.0.113.7", "203.0.113.8"); err != nil {
		t.Fatal(err)
	}
	h.sync()
	check("led", led, []string{"203.0.113.7", "203.0.113.8"})
	check("led, of the other project", notLed, nil)
	if err := lead("203.0.113.7", "203.0.113.8"); err != nil || len(h.events.take()) != 0 {
		t.Errorf("the same again changes something, %v", err)
	}
	if err := lead("127.0.0.1"); err == nil {
		t.Error("this server itself leads here")
	}
	if err := lead(); err != nil {
		t.Fatal(err)
	}
	h.sync()
	check("after", led, nil)
}
