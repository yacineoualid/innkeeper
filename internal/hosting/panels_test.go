// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestPanelsOfBrands: no site gets the address of a brand's panel, or a name below it, and no brand gets
// a name that is somebody's here, or below which somebody has one: a page there could have browsers
// ask for the panel's passkeys (ADR-0067).
func TestPanelsOfBrands(t *testing.T) {
	h := newHarness(t)
	h.svc.cfg.PanelHost = "panel.host.example"
	h.addNode("main", time.Second, "web")
	h.svc.cfg.Resolver = &allBelow{}
	h.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "192.0.2.10"}}'`)
	q := h.st.Queries()
	sites := siteHandler{h.svc}
	alice := h.mustCreate("alice", "")
	made, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "main"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(domain string) error {
		_, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: made.GetSite().GetId(), Domain: domain, BesideOthers: true})
		return err
	}
	for _, d := range []string{"taken.example", "x.beside.example"} {
		if err := add(d); err != nil {
			t.Fatal(err)
		}
	}
	addresses := siteAddressHandler{h.svc}
	if _, err := addresses.SetNewSiteDomain(h.owner, &hostingv1.SetNewSiteDomainRequest{Domain: "sites.example.org"}); err != nil {
		t.Fatal(err)
	}

	for host, says := range map[string]string{
		"panel.blue.example":              "",
		"panel.taken.example":             "", // nobody can do anything to it from above
		"co.uk":                           "anybody can have a name below co.uk",
		"x.panel.host.example":            "too close to panel.host.example",
		"host.example":                    "too close to panel.host.example",
		"taken.example":                   "belongs to a site here",
		"beside.example":                  "the project alice has x.beside.example",
		"panel.sites.example.org":         "made up for new sites",
		"sites.example.org":               "made up for new sites",
		"example.org":                     "made up for new sites",
		made.GetSite().GetPreviewDomain(): "are those of sites",
		"panel2.192-0-2-10.sslip.io":      "",
	} {
		if err := h.svc.MayBePanel(bg, q, host); (err == nil) != (says == "") || err != nil && !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want %q", host, err, says)
		}
	}

	var brand uuid.UUID
	first, err := q.SellerOfBrand(bg, brands.First)
	if err != nil {
		t.Fatal(err)
	}
	if brand, err = q.InsertBrand(bg, db.InsertBrandParams{SellerID: first.ID, Name: "Blue", Host: "panel.blue.example", Now: h.now}); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"panel.blue.example", "www.panel.blue.example", "x.panel.blue.example"} {
		if err := add(d); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "panel.blue.example") {
			t.Errorf("a site at %s: %v", d, err)
		}
		if _, err := h.svc.CheckDomain(bg, q, d); err == nil {
			t.Errorf("a new site at %s", d)
		}
	}
	for d, says := range map[string]string{"sites.panel.blue.example": "a page below panel.blue.example", "blue.example": "your panel has a name below blue.example"} {
		if _, err := addresses.SetNewSiteDomain(h.owner, &hostingv1.SetNewSiteDomainRequest{Domain: d}); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("new sites below %s: %v", d, err)
		}
	}
	for host, says := range map[string]string{"x.panel.blue.example": "too close to panel.blue.example", "blue.example": "too close to panel.blue.example", "panel.blue.example": "", "my.blue.example": ""} {
		if err := h.svc.MayBePanel(bg, q, host); (err == nil) != (says == "") || err != nil && !strings.Contains(err.Error(), says) {
			t.Errorf("another brand at %s: %v, want %q", host, err, says)
		}
	}
	// The domain above may well be a customer's.
	if err := add("blue.example"); err != nil {
		t.Error(err)
	}
	h.exec(`UPDATE brands SET removed_at = now() WHERE id = $1`, brand)
	if err := add("panel.blue.example"); err != nil {
		t.Errorf("once the brand is gone: %v", err)
	}

	want, err := h.svc.PanelAddresses(bg, q)
	if err != nil || !slices.Equal(want, []netip.Addr{netip.MustParseAddr("192.0.2.10")}) {
		t.Fatalf("%v, %v", want, err)
	}
	names := &allBelow{leads: map[string][]string{"here.example": {"192.0.2.10"}, "both.example": {"192.0.2.10", "198.51.100.7"}}}
	h.svc.cfg.Resolver = names
	for host, leads := range map[string]bool{"panel.here.example": true, "panel.both.example": false, "panel.none.example": false} {
		if got, found, problem, err := h.svc.PanelLeads(bg, host, want); got != leads || problem != "" || err != nil || (len(found) > 0) != (host != "panel.none.example") {
			t.Errorf("%s: %v, %q, %q, %v", host, got, found, problem, err)
		}
	}
	names.fails = errors.New("nobody answers")
	if _, _, problem, err := h.svc.PanelLeads(bg, "panel.here.example", want); err != nil || !strings.Contains(problem, "nobody answers") {
		t.Errorf("%q, %v", problem, err)
	}
}
