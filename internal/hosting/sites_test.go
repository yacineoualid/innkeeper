// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/nodes"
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
	// A folder of its own (ADR-0060), from the start or later, and back.
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "old", Folder: "/public_html/shop/ "})
	if err != nil || res.GetSite().GetDocumentRoot() != "/home/alice/public_html/shop" || res.GetSite().GetFolder() != "public_html/shop" {
		t.Fatalf("a site with a folder of its own: %v, %v", res, err)
	}
	for _, c := range [][2]string{{"public_html", "/home/alice/public_html"}, {"sites/old/public", "/home/alice/sites/old/public"}} { // in this order
		in, want := c[0], c[1]
		up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: res.GetSite().GetId(), Kind: hostingv1.SiteKind_SITE_KIND_STATIC, Folder: &in})
		if err != nil || up.GetSite().GetDocumentRoot() != want {
			t.Errorf("folder %q: %v, %v", in, up.GetSite().GetDocumentRoot(), err)
		}
	}
	up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: res.GetSite().GetId(), Kind: hostingv1.SiteKind_SITE_KIND_STATIC})
	if err != nil || up.GetSite().GetFolder() != "" {
		t.Errorf("a change without a folder: %v, %v", up, err)
	}
	for _, bad := range []string{"../bobby", ".ssh", "a b", "x/.git", strings.Repeat("a/", 11) + "a"} {
		if _, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: res.GetSite().GetId(), Kind: hostingv1.SiteKind_SITE_KIND_STATIC, Folder: &bad}); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("folder %q: %v", bad, err)
		}
	}
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: res.GetSite().GetId()}); err != nil {
		t.Fatal(err)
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
	if seen["hosting.site_created"] != 4 || seen["hosting.domain_added"] != 1 || seen["hosting.domain_removed"] != 1 || seen["hosting.site_removed"] != 2 {
		t.Errorf("audit events = %v", seen)
	}
}

// TestSitePlacement: a site goes to its project's server as a site object,
// changes raise its generation, and removal sends a tombstone; its state
// follows what the server reports.
func TestSitePlacement(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "blog", Domain: "example.com", AddWww: true})
	if err != nil {
		t.Fatal(err)
	}
	blog := res.GetSite()
	if blog.GetState() != hostingv1.SiteState_SITE_STATE_WAITING {
		t.Errorf("before the sync job: %v", blog.GetState())
	}
	h.sync()
	object := func() (db.NodeObject, *agentv1.SiteSpec) {
		t.Helper()
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(blog.GetId())})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return row, o.GetSite()
	}
	row, spec := object()
	if row.Generation != 1 || row.Deleted || spec.GetAccount() != "alice" || spec.GetUid() != alice.GetUid() ||
		spec.GetDocumentRoot() != "/home/alice/sites/blog/public" || spec.GetKind() != "static" || len(spec.GetDomains()) != 2 ||
		spec.GetDomains()[1].GetRedirectTo() != "example.com" {
		t.Errorf("placed: generation %d, deleted %v, spec %v", row.Generation, row.Deleted, spec)
	}
	stateOf := func() hostingv1.SiteState {
		t.Helper()
		list, err := sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: alice.GetId()})
		if err != nil || len(list.GetSites()) != 1 {
			t.Fatalf("ListSites = %v, %v", list, err)
		}
		return list.GetSites()[0].GetState()
	}
	if s := stateOf(); s != hostingv1.SiteState_SITE_STATE_APPLYING {
		t.Errorf("placed, not yet applied: %v", s)
	}
	report := func(generation int64, state string) {
		t.Helper()
		if _, err := q.SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: generation, State: state, Now: h.now, NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(blog.GetId()),
		}); err != nil {
			t.Fatal(err)
		}
	}
	report(1, "ready")
	if s := stateOf(); s != hostingv1.SiteState_SITE_STATE_READY {
		t.Errorf("after the server's report: %v", s)
	}

	// A new domain is the next generation.
	if _, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: blog.GetId(), Domain: "example.org"}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if row, spec := object(); row.Generation != 2 || len(spec.GetDomains()) != 3 {
		t.Errorf("after a new domain: generation %d, %v", row.Generation, spec.GetDomains())
	}
	if s := stateOf(); s != hostingv1.SiteState_SITE_STATE_APPLYING {
		t.Errorf("new domain not yet applied: %v", s)
	}

	// Removing the project removes its sites: a tombstone with the last spec.
	if _, err := h.h.RemoveAccount(h.owner, &hostingv1.RemoveAccountRequest{Id: alice.GetId()}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if row, spec := object(); !row.Deleted || row.Generation != 3 || spec.GetName() != "blog" {
		t.Errorf("after the project's removal: deleted %v, generation %d, %v", row.Deleted, row.Generation, spec)
	}
}

type fakeResolver map[string][]netip.Addr

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := f[host]; ok {
		return a, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// TestPreviewsCertificatesAndDNS: a site's preview name from the server's
// public address, served with its domains; each domain's certificate from
// the edge's report; and where each domain points.
func TestPreviewsCertificatesAndDNS(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web", "edge")
	if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{
		Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10", "publicIpv6": "2001:db8::10"}}`), Now: h.now,
	}); err != nil {
		t.Fatal(err)
	}
	alice := h.mustCreate("alice", "")
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "blog", Domain: "example.com", AddWww: true})
	if err != nil {
		t.Fatal(err)
	}
	blog := res.GetSite()
	if blog.GetPreviewDomain() != "blog-alice.203-0-113-10.sslip.io" {
		t.Errorf("preview = %q", blog.GetPreviewDomain())
	}
	h.sync()
	row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(blog.GetId())})
	if err != nil {
		t.Fatal(err)
	}
	o := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(row.Spec, o); err != nil {
		t.Fatal(err)
	}
	if ds := o.GetSite().GetDomains(); len(ds) != 3 || ds[2].GetName() != "blog-alice.203-0-113-10.sslip.io" || ds[2].GetRedirectTo() != "" {
		t.Errorf("served domains = %v", ds)
	}

	// The edge reported a certificate for example.com.
	notAfter := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	report, _ := proto.Marshal(&agentv1.EdgeReport{Certificates: []*nodev1.EdgeCertificate{
		{Host: "example.com", Issuer: "R11", NotAfter: timestamppb.New(notAfter)}, {Host: "*.example.net", Issuer: "R12", NotAfter: timestamppb.New(notAfter)},
	}})
	h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('shop.example.net', $1, false, now())`, blog.GetId())
	h.svcPutEdge(t, node, report)
	list, err := sites.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: alice.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list.GetSites()[0].GetDomains() {
		switch d.GetName() {
		case "example.com":
			if !d.GetCertificateNotAfter().AsTime().Equal(notAfter) || d.GetCertificateIssuer() != "R11" {
				t.Errorf("example.com's certificate = %v %q", d.GetCertificateNotAfter(), d.GetCertificateIssuer())
			}
		case "shop.example.net": // the one for all names beside it
			if d.GetCertificateIssuer() != "R12" {
				t.Errorf("shop.example.net's certificate = %v %q", d.GetCertificateNotAfter(), d.GetCertificateIssuer())
			}
		default:
			if d.GetCertificateNotAfter() != nil {
				t.Errorf("%s has a certificate", d.GetName())
			}
		}
	}

	// Where the domains point.
	h.svc.cfg.Resolver = fakeResolver{
		"example.com":     {netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("2001:db8::10")},
		"www.example.com": {netip.MustParseAddr("198.51.100.7")},
	}
	checks, err := sites.CheckDomains(h.owner, &hostingv1.CheckDomainsRequest{SiteId: blog.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*hostingv1.DomainCheck{}
	for _, c := range checks.GetChecks() {
		got[c.GetName()] = c
	}
	if c := got["example.com"]; !c.GetPointsHere() || len(c.GetAddresses()) != 2 {
		t.Errorf("example.com = %v", c)
	}
	if c := got["www.example.com"]; c.GetPointsHere() || c.GetAddresses()[0] != "198.51.100.7" {
		t.Errorf("www.example.com = %v", c)
	}
	if _, err := sites.CheckDomains(h.owner, &hostingv1.CheckDomainsRequest{SiteId: uuid.NewString()}); code(err) != connect.CodeNotFound {
		t.Errorf("no such site: %v", err)
	}
}

// svcPutEdge records an edge object with a report on node, as the node
// service does when the agent reports.
func (h *harness) svcPutEdge(t *testing.T, node uuid.UUID, report []byte) {
	t.Helper()
	err := h.st.Tx(bg, func(q *db.Queries) error {
		if _, err := nodes.LockNode(bg, q, node); err != nil {
			return err
		}
		_, err := nodes.Put(bg, q, node, nodes.Object{
			Kind: edgeapi.Kind, ID: node, Generation: 1,
			Spec: &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_Edge{Edge: &agentv1.EdgeSpec{}}},
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
		ObservedGeneration: 1, State: "ready", Report: report, Now: h.now, NodeID: node, Kind: edgeapi.Kind, ObjectID: node,
	}); err != nil {
		t.Fatal(err)
	}
}

// TestPHPSites: a PHP site gets the default version and settings, its
// server gets them in the spec, and UpdateSite changes the version, the
// settings and the kind, checked (ADR-0021).
func TestPHPSites(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: alice.GetId(), Name: "blog", Domain: "example.com", Kind: hostingv1.SiteKind_SITE_KIND_PHP,
	})
	if err != nil {
		t.Fatal(err)
	}
	blog := res.GetSite()
	ps := blog.GetPhpSettings()
	if blog.GetKind() != hostingv1.SiteKind_SITE_KIND_PHP || blog.GetPhpVersion() != site.DefaultPHPVersion ||
		ps.GetMemoryLimitMib() != 256 || ps.GetUploadMaxMib() != 64 || ps.GetMaxExecutionSeconds() != 60 || ps.GetDisplayErrors() {
		t.Errorf("new PHP site: %v", blog)
	}
	spec := func() *agentv1.SiteSpec {
		t.Helper()
		h.sync()
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(blog.GetId())})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return o.GetSite()
	}
	if s := spec(); s.GetKind() != "php" || s.GetPhp().GetVersion() != site.DefaultPHPVersion || s.GetPhp().GetMemoryLimitMib() != 256 {
		t.Errorf("spec: %v", s)
	}

	// Another version and settings.
	up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{
		Id: blog.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_PHP, PhpVersion: "8.3",
		PhpSettings: &hostingv1.PhpSettings{MemoryLimitMib: 512, UploadMaxMib: 128, MaxExecutionSeconds: 120, DisplayErrors: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if up.GetSite().GetPhpVersion() != "8.3" || up.GetSite().GetPhpSettings().GetMemoryLimitMib() != 512 {
		t.Errorf("updated: %v", up.GetSite())
	}
	if s := spec(); s.GetPhp().GetVersion() != "8.3" || s.GetPhp().GetUploadMaxMib() != 128 || !s.GetPhp().GetDisplayErrors() {
		t.Errorf("updated spec: %v", s)
	}

	// Checked: a version not offered, settings out of range, a kind unknown.
	for _, bad := range []*hostingv1.UpdateSiteRequest{
		{Id: blog.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_PHP, PhpVersion: "5.6"},
		{Id: blog.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_PHP, PhpSettings: &hostingv1.PhpSettings{MemoryLimitMib: 8, UploadMaxMib: 64, MaxExecutionSeconds: 60}},
		{Id: blog.GetId(), Kind: hostingv1.SiteKind(99)},
	} {
		if _, err := sites.UpdateSite(h.owner, bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("UpdateSite(%v) = %v, want invalid argument", bad, err)
		}
	}
	if _, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: alice.GetId(), Name: "old", Kind: hostingv1.SiteKind_SITE_KIND_PHP, PhpVersion: "5.6",
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("CreateSite with PHP 5.6 = %v", err)
	}

	// Static again: the server gets a static spec, and the PHP version and
	// settings are kept for later.
	up, err = sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: blog.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_STATIC})
	if err != nil {
		t.Fatal(err)
	}
	if up.GetSite().GetKind() != hostingv1.SiteKind_SITE_KIND_STATIC || up.GetSite().GetPhpVersion() != "8.3" {
		t.Errorf("static again: %v", up.GetSite())
	}
	if s := spec(); s.GetKind() != "static" || s.GetPhp() != nil {
		t.Errorf("static spec: %v", s)
	}
	back, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: blog.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil || back.GetSite().GetPhpVersion() != "8.3" || back.GetSite().GetPhpSettings().GetMemoryLimitMib() != 512 {
		t.Errorf("PHP again = %v, %v; want 8.3 and 512 MiB kept", back.GetSite(), err)
	}

	// Each change is in the audit log.
	n, err := h.st.Pool().Exec(bg, "SELECT 1 FROM audit_events WHERE action = $1", audit.ActionSiteUpdated)
	if err != nil || n.RowsAffected() != 3 {
		t.Errorf("audit rows for site changes: %v, %v; want 3", n.RowsAffected(), err)
	}

	versions, err := sites.ListPhpVersions(h.owner, &hostingv1.ListPhpVersionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	defaults := 0
	for _, v := range versions.GetVersions() {
		if v.GetIsDefault() {
			defaults++
		}
		if v.GetVersion() == "7.4" && v.GetSecuritySupported() {
			t.Error("7.4 is marked as supported")
		}
	}
	if len(versions.GetVersions()) != len(site.PHPVersions) || defaults != 1 {
		t.Errorf("ListPhpVersions = %v", versions)
	}
}

// TestReadSiteLogChecks: what ReadSiteLog refuses before it asks the server,
// and a server that is not connected (ADR-0022). The route over a real
// stream is tested in internal/agent.
func TestReadSiteLogChecks(t *testing.T) {
	h := newHarness(t)
	sites := siteHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	static, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	php, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "blog", Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		req  *hostingv1.ReadSiteLogRequest
		code connect.Code
	}{
		{&hostingv1.ReadSiteLogRequest{SiteId: static.GetSite().GetId(), Log: hostingv1.SiteLog_SITE_LOG_ACCESS}, connect.CodeFailedPrecondition},
		{&hostingv1.ReadSiteLogRequest{SiteId: php.GetSite().GetId()}, connect.CodeInvalidArgument},
		{&hostingv1.ReadSiteLogRequest{SiteId: php.GetSite().GetId(), Log: hostingv1.SiteLog_SITE_LOG_ERROR, Lines: 1001}, connect.CodeInvalidArgument},
		{&hostingv1.ReadSiteLogRequest{SiteId: uuid.NewString(), Log: hostingv1.SiteLog_SITE_LOG_ERROR}, connect.CodeNotFound},
		// The test's server has no stream open.
		{&hostingv1.ReadSiteLogRequest{SiteId: php.GetSite().GetId(), Log: hostingv1.SiteLog_SITE_LOG_ERROR}, connect.CodeFailedPrecondition},
	} {
		if _, err := sites.ReadSiteLog(h.owner, tc.req); connect.CodeOf(err) != tc.code {
			t.Errorf("ReadSiteLog(%v) = %v, want %v", tc.req, err, tc.code)
		}
	}
	for code, want := range map[agentv1.AgentError_Code]connect.Code{
		agentv1.AgentError_CODE_UNSUPPORTED: connect.CodeUnimplemented,
		agentv1.AgentError_CODE_NOT_FOUND:   connect.CodeNotFound,
		agentv1.AgentError_CODE_INVALID:     connect.CodeInvalidArgument,
		agentv1.AgentError_CODE_BUSY:        connect.CodeResourceExhausted,
		agentv1.AgentError_CODE_FAILED:      connect.CodeInternal,
	} {
		if got := connect.CodeOf(agentError(&agentv1.AgentError{Code: code, Message: "m"})); got != want {
			t.Errorf("agentError(%v) = %v, want %v", code, got, want)
		}
	}
}

// TestAppSitesAndPathRoutes: an App site and path routes send requests to
// a web app of the same project, and reach the server with its port
// (ADR-0025, decision 4); a web app that a site uses cannot be removed.
func TestAppSitesAndPathRoutes(t *testing.T) {
	h := newHarness(t)
	sites, procs := siteHandler{h.svc}, processHandler{h.svc}
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	bob := h.mustCreate("bobby", "")
	h.sync()
	newProcess := func(project *hostingv1.Account, name string, kind hostingv1.ProcessKind) *hostingv1.Process {
		t.Helper()
		res, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
			ProjectId: project.GetId(), Name: name, Kind: kind,
			Settings: &hostingv1.ProcessSettings{Command: "node server.js", Runtime: node22()},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetProcess()
	}
	api := newProcess(alice, "api", hostingv1.ProcessKind_PROCESS_KIND_WEB)
	queue := newProcess(alice, "queue", hostingv1.ProcessKind_PROCESS_KIND_WORKER)
	bobs := newProcess(bob, "site", hostingv1.ProcessKind_PROCESS_KIND_WEB)
	app := hostingv1.SiteKind_SITE_KIND_APP

	// An App site.
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{
		ProjectId: alice.GetId(), Name: "shop", Domain: "shop.example", Kind: app, AppProcessId: api.GetId(),
	})
	if err != nil {
		t.Fatal(err)
	}
	shop := res.GetSite()
	if shop.GetKind() != app || shop.GetAppName() != "api" || shop.GetAppProcessId() != api.GetId() {
		t.Errorf("shop = %v", shop)
	}
	if d := h.auditDetails(audit.ActionSiteCreated, "site"); d["kind"] != "app" || d["app"] != "api" {
		t.Errorf("audit %v", d)
	}
	for name, tc := range map[string]struct {
		app  string
		code connect.Code
	}{
		"no app":                 {"", connect.CodeInvalidArgument},
		"a worker":               {queue.GetId(), connect.CodeInvalidArgument},
		"another project's app":  {bobs.GetId(), connect.CodeNotFound},
		"not an ID":              {"api", connect.CodeInvalidArgument},
		"an app that is not one": {uuid.NewString(), connect.CodeNotFound},
	} {
		_, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "other", Kind: app, AppProcessId: tc.app})
		if code(err) != tc.code {
			t.Errorf("%s: %v, want %v", name, err, tc.code)
		}
	}

	// Path routes on a static site.
	res, err = sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: "blog", Domain: "blog.example"})
	if err != nil {
		t.Fatal(err)
	}
	blog := res.GetSite()
	added, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: blog.GetId(), Prefix: "/api", ProcessId: api.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if r := added.GetSite().GetPathRoutes(); len(r) != 1 || r[0].GetPrefix() != "/api" || r[0].GetProcessName() != "api" {
		t.Errorf("path routes %v", r)
	}
	if d := h.auditDetails(audit.ActionPathRouteAdded, "site"); d["site"] != "blog" || d["prefix"] != "/api" || d["app"] != "api" {
		t.Errorf("audit %v", d)
	}
	for name, tc := range map[string]struct {
		prefix, app string
		code        connect.Code
	}{
		"a trailing slash":      {"/api/", api.GetId(), connect.CodeInvalidArgument},
		"the root":              {"/", api.GetId(), connect.CodeInvalidArgument},
		"a worker":              {"/queue", queue.GetId(), connect.CodeInvalidArgument},
		"another project's app": {"/bob", bobs.GetId(), connect.CodeNotFound},
		"the same prefix":       {"/api", api.GetId(), connect.CodeAlreadyExists},
	} {
		_, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: blog.GetId(), Prefix: tc.prefix, ProcessId: tc.app})
		if code(err) != tc.code {
			t.Errorf("%s: %v, want %v", name, err, tc.code)
		}
	}
	for i := 1; i < site.MaxPathRoutes; i++ {
		if _, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: blog.GetId(), Prefix: fmt.Sprintf("/p%d", i), ProcessId: api.GetId()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sites.AddPathRoute(h.owner, &hostingv1.AddPathRouteRequest{SiteId: blog.GetId(), Prefix: "/one-more", ProcessId: api.GetId()}); code(err) != connect.CodeResourceExhausted {
		t.Errorf("past the limit: %v", err)
	}

	// The server gets the apps' ports.
	h.sync()
	spec := func(id string) *agentv1.SiteSpec {
		t.Helper()
		row, err := q.GetNodeObject(bg, db.GetNodeObjectParams{NodeID: node, Kind: site.Kind, ObjectID: uuid.MustParse(id)})
		if err != nil {
			t.Fatal(err)
		}
		o := &agentv1.DesiredObject{}
		if err := proto.Unmarshal(row.Spec, o); err != nil {
			t.Fatal(err)
		}
		return o.GetSite()
	}
	if sp := spec(shop.GetId()); sp.GetKind() != "app" || sp.GetAppPort() != api.GetPort() || len(sp.GetPathRoutes()) != 0 {
		t.Errorf("shop's spec %v", sp)
	}
	if sp := spec(blog.GetId()); sp.GetKind() != "static" || sp.GetAppPort() != 0 || len(sp.GetPathRoutes()) != site.MaxPathRoutes ||
		sp.GetPathRoutes()[0].GetPrefix() != "/api" || sp.GetPathRoutes()[0].GetPort() != api.GetPort() {
		t.Errorf("blog's spec %v", sp)
	}

	// A web app that sites use stays until they no longer do.
	_, err = procs.RemoveProcess(h.owner, &hostingv1.RemoveProcessRequest{Id: api.GetId()})
	if code(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "blog, shop") {
		t.Errorf("removing a used app: %v", err)
	}
	// Turned static, shop lets its app go; turned back, it needs one.
	up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: shop.GetId(), Kind: hostingv1.SiteKind_SITE_KIND_STATIC})
	if err != nil || up.GetSite().GetAppProcessId() != "" {
		t.Fatalf("static shop %v, %v", up, err)
	}
	if _, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: shop.GetId(), Kind: app}); code(err) != connect.CodeInvalidArgument {
		t.Errorf("App without an app: %v", err)
	}
	if up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: shop.GetId(), Kind: app, AppProcessId: api.GetId()}); err != nil || up.GetSite().GetAppName() != "api" {
		t.Errorf("App again: %v, %v", up, err)
	}
	if up, err := sites.UpdateSite(h.owner, &hostingv1.UpdateSiteRequest{Id: shop.GetId(), Kind: app}); err != nil || up.GetSite().GetAppName() != "api" {
		t.Errorf("App, keeping its app: %v, %v", up, err)
	}
	if _, err := sites.RemovePathRoute(h.owner, &hostingv1.RemovePathRouteRequest{SiteId: blog.GetId(), Prefix: "/nothing"}); code(err) != connect.CodeNotFound {
		t.Errorf("removing no route: %v", err)
	}
	if _, err := sites.RemovePathRoute(h.owner, &hostingv1.RemovePathRouteRequest{SiteId: blog.GetId(), Prefix: "/api"}); err != nil {
		t.Fatal(err)
	}
	if d := h.auditDetails(audit.ActionPathRouteRemoved, "site"); d["prefix"] != "/api" {
		t.Errorf("audit %v", d)
	}
	// Removing the sites frees the app.
	for _, s := range []*hostingv1.Site{shop, blog} {
		if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: s.GetId()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := procs.RemoveProcess(h.owner, &hostingv1.RemoveProcessRequest{Id: api.GetId()}); err != nil {
		t.Errorf("removing a free app: %v", err)
	}
}
