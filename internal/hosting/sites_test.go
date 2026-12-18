// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// domainsOf describes a site's domains, such as "example.com*" for the
// primary and "www.example.com>example.com" for an alias that redirects.
func domainsOf(s *hostingv1.Site) []string {
	var out []string
	for _, d := range s.GetDomains() {
		v := d.GetName()
		if d.GetPrimary() {
			v += "*"
		}
		if d.GetRedirectTo() != "" {
			v += ">" + d.GetRedirectTo()
		}
		out = append(out, v)
	}
	return out
}

func TestSites(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	q := h.st.Queries()
	h.addNode("main", time.Second, "web")
	if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{
		Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10", "publicIpv6": "2001:db8::10"}}`), Now: h.now,
	}); err != nil {
		t.Fatal(err)
	}
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bobby", "")

	create := func(project *hostingv1.Account, name, domain string, www bool) (*hostingv1.Site, error) {
		res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
			ProjectId: project.GetId(), Name: name, Domain: domain, AddWww: www,
		})
		return res.GetSite(), err
	}
	blog, err := create(alice, "blog", "Example.com", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := domainsOf(blog); !slices.Equal(got, []string{"example.com*", "www.example.com>example.com"}) {
		t.Errorf("domains = %v", got)
	}
	if blog.GetDocumentRoot() != "/home/alice/sites/blog/public" || blog.GetProjectName() != "alice" ||
		blog.GetState() != hostingv1.SiteState_SITE_STATE_WAITING || blog.GetKind() != hostingv1.SiteKind_SITE_KIND_STATIC {
		t.Errorf("site = %v", blog)
	}
	if len(blog.GetDnsRecords()) != 4 || blog.GetDnsRecords()[0].GetType() != "A" ||
		blog.GetDnsRecords()[0].GetValue() != "203.0.113.10" || blog.GetDnsRecords()[1].GetValue() != "2001:db8::10" {
		t.Errorf("DNS records = %v", blog.GetDnsRecords())
	}

	// Refused: a taken name in the project, a taken domain, bad input.
	for name, tc := range map[string]struct {
		project *hostingv1.Account
		site    string
		domain  string
		code    connect.Code
	}{
		"same name":       {alice, "blog", "", connect.CodeAlreadyExists},
		"taken domain":    {bob, "shop", "www.example.com", connect.CodeAlreadyExists},
		"bad name":        {alice, "My Blog", "", connect.CodeInvalidArgument},
		"bad domain":      {alice, "shop", "not a domain", connect.CodeInvalidArgument},
		"no such project": {&hostingv1.Account{Id: "00000000-0000-0000-0000-000000000001"}, "shop", "", connect.CodeNotFound},
	} {
		if _, err := create(tc.project, tc.site, tc.domain, false); code(err) != tc.code {
			t.Errorf("%s: %v, want %v", name, err, tc.code)
		}
	}
	// The same site name in another project is fine; so is a site without a domain.
	other, err := create(bob, "blog", "", false)
	if err != nil || len(other.GetDomains()) != 0 {
		t.Fatalf("bob's blog = %v, %v", other, err)
	}

	// A second domain: not primary; its www. alias goes to the primary.
	added, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: blog.GetId(), Domain: "example.org", AddWww: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := domainsOf(added.GetSite()); !slices.Equal(got, []string{"example.com*", "example.org", "www.example.com>example.com", "www.example.org>example.com"}) {
		t.Errorf("domains after adding = %v", got)
	}
	// The primary cannot go while another domain stays.
	if _, err := sites.RemoveDomain(h.owner, &hostingv1.RemoveDomainRequest{SiteId: blog.GetId(), Domain: "example.com"}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("removing the primary: %v", err)
	}
	removed, err := sites.RemoveDomain(h.owner, &hostingv1.RemoveDomainRequest{SiteId: blog.GetId(), Domain: "example.org"})
	if err != nil {
		t.Fatal(err)
	}
	if got := domainsOf(removed.GetSite()); !slices.Equal(got, []string{"example.com*", "www.example.com>example.com", "www.example.org>example.com"}) {
		t.Errorf("domains after removing = %v", got)
	}

	// Listing by project.
	list, err := sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: alice.GetId()})
	if err != nil || len(list.GetSites()) != 1 || list.GetSites()[0].GetName() != "blog" {
		t.Errorf("alice's sites = %v, %v", list, err)
	}
	all, err := sites.ListSites(h.owner, &hostingv1.ListSitesRequest{})
	if err != nil || len(all.GetSites()) != 2 {
		t.Errorf("all sites = %v, %v", all, err)
	}

	// Removing the site frees its domains.
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: blog.GetId()}); err != nil {
		t.Fatal(err)
	}
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: blog.GetId()}); code(err) != connect.CodeNotFound {
		t.Errorf("removing it again: %v", err)
	}
	if _, err := create(bob, "shop", "example.com", true); err != nil {
		t.Errorf("a freed domain: %v", err)
	}

	// Each change is in the audit log.
	rows, err := q.ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 50})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, r := range rows {
		if r.TargetType == "site" {
			seen[r.Action]++
		}
	}
	if seen["hosting.site_created"] != 3 || seen["hosting.domain_added"] != 1 || seen["hosting.domain_removed"] != 1 || seen["hosting.site_removed"] != 1 {
		t.Errorf("audit events = %v", seen)
	}
}
