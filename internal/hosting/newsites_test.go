// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/sellers"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// allBelow is a name server in which all names below some domains lead somewhere.
type allBelow struct {
	leads map[string][]string
	fails error
	asked []string
}

func (a *allBelow) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	a.asked = append(a.asked, host)
	if a.fails != nil {
		return nil, a.fails
	}
	_, below, _ := strings.Cut(host, ".")
	var out []netip.Addr
	for _, ip := range a.leads[below] {
		out = append(out, netip.MustParseAddr(ip))
	}
	if len(out) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return out, nil
}

// siteSpec is a site in its server's desired state.
func (h *harness) siteSpec(id string) *agentv1.SiteSpec {
	h.t.Helper()
	st, err := h.st.Queries().GetSiteForSync(bg, uuid.MustParse(id))
	if err != nil {
		h.t.Fatal(err)
	}
	o, err := h.st.Queries().GetNodeObject(bg, db.GetNodeObjectParams{NodeID: st.NodeID, Kind: site.Kind, ObjectID: st.ID})
	if err != nil {
		h.t.Fatal(err)
	}
	spec := &agentv1.DesiredObject{}
	if err := proto.Unmarshal(o.Spec, spec); err != nil {
		h.t.Fatal(err)
	}
	return spec.GetSite()
}

func TestNewSites(t *testing.T) {
	h := newHarness(t)
	h.svc.cfg.PanelHost = "panel.host.example"
	h.addNode("main", time.Second, "web")
	h.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "192.0.2.10", "publicIpv6": "2001:db8::10"}}'`)
	names := &allBelow{leads: map[string][]string{}}
	h.svc.cfg.Resolver = names
	addresses, sites, c := siteAddressHandler{h.svc}, siteHandler{h.svc}, h.withCatalog()
	alice := h.mustCreate("alice", "")
	set := func(domain string) (*hostingv1.NewSiteDomain, error) {
		res, err := addresses.SetNewSiteDomain(h.owner, &hostingv1.SetNewSiteDomainRequest{Domain: domain})
		return res.GetDomain(), err
	}
	look := func() *hostingv1.NewSiteDomain {
		t.Helper()
		res, err := addresses.LookAtNewSiteDomain(h.owner, &hostingv1.LookAtNewSiteDomainRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetDomain()
	}
	create := func(name string) *hostingv1.Site {
		t.Helper()
		res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: alice.GetId(), Name: name})
		if err != nil {
			t.Fatal(err)
		}
		h.sync()
		return res.GetSite()
	}

	// Without a domain, a site is at sslip.io, as before.
	old := create("old")
	if old.GetPreviewDomain() != "old-alice.192-0-2-10.sslip.io" {
		t.Errorf("the address is %s", old.GetPreviewDomain())
	}
	if d := h.siteSpec(old.GetId()).GetDomains(); len(d) != 1 || d[0].GetUnlisted() {
		t.Errorf("the server gets %v", d)
	}
	got, err := addresses.GetNewSiteDomain(h.owner, &hostingv1.GetNewSiteDomainRequest{})
	if err != nil || got.GetDomain().GetDomain() != "" {
		t.Errorf("%v, %v", got, err)
	}

	for domain, says := range map[string]string{
		"nothing":                  "enter a full domain",
		"co.uk":                    "anybody can have a name below co.uk",
		"x.sslip.io":               "kept for the sites' previews",
		"panel.host.example":       "ask for the panel's passkeys",
		"sites.panel.host.example": "ask for the panel's passkeys",
		"host.example":             "your panel has a name below host.example",
		strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + "." + strings.Repeat("d", 30) + ".example": "too long",
	} {
		if _, err := set(domain); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", domain, err)
		}
	}

	// It is there, but nothing leads here: new sites are at sslip.io still.
	d, err := set(" *.Sites.Example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if d.GetDomain() != "sites.example.com" || d.GetLeadsHere() || len(d.GetFound()) != 0 || d.GetLookedAt() == nil || d.GetOneCertificate() || len(d.GetRecords()) != 2 ||
		d.GetRecords()[0].GetName() != "*.sites.example.com" || d.GetRecords()[0].GetType() != "A" || d.GetRecords()[0].GetValue() != "192.0.2.10" || d.GetRecords()[1].GetType() != "AAAA" {
		t.Errorf("%v", d)
	}
	if e := h.auditDetails(audit.ActionNewSiteDomain, "installation"); e["domain"] != "sites.example.com" || e["was"] != "" {
		t.Errorf("audit %v", e)
	}
	if p := create("early").GetPreviewDomain(); !strings.HasSuffix(p, ".sslip.io") {
		t.Errorf("a site is at %s, which leads nowhere", p)
	}
	names.leads["sites.example.com"] = []string{"192.0.2.10", "198.51.100.1"}
	if d = look(); d.GetLeadsHere() || strings.Join(d.GetFound(), " ") != "192.0.2.10 198.51.100.1" {
		t.Errorf("half of it leads here: %v", d)
	}
	names.leads["sites.example.com"] = []string{"192.0.2.10"}
	if d = look(); !d.GetLeadsHere() {
		t.Errorf("it does not lead here: %v", d)
	}
	if names.asked[len(names.asked)-1] == names.asked[len(names.asked)-2] {
		t.Error("it asked for the same name again, whose answer is remembered on the way")
	}

	// Name servers that say nothing change nothing.
	names.fails = errors.New("timeout")
	if d = look(); !d.GetLeadsHere() || !strings.Contains(d.GetProblem(), "timeout") {
		t.Errorf("after a look that failed: %v", d)
	}
	names.fails = nil

	first := create("first")
	if !regexp.MustCompile(`^[a-z]+-[a-z]+\.sites\.example\.com$`).MatchString(first.GetPreviewDomain()) {
		t.Errorf("the address is %s", first.GetPreviewDomain())
	}
	if d := h.siteSpec(first.GetId()).GetDomains(); len(d) != 1 || d[0].GetName() != first.GetPreviewDomain() || !d[0].GetUnlisted() {
		t.Errorf("the server gets %v", d)
	}
	// Those that were there keep theirs.
	if got, err := sites.one(bg, uuid.MustParse(alice.GetId()), uuid.MustParse(old.GetId())); err != nil || got.GetPreviewDomain() != old.GetPreviewDomain() {
		t.Errorf("the old site moved to %s, %v", got.GetPreviewDomain(), err)
	}

	// WordPress and container apps learn of it, too, and it stays when a domain comes.
	res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: alice.GetId(), CatalogAppId: "wordpress", Name: "blog", Wordpress: wordPress()})
	if err != nil {
		t.Fatal(err)
	}
	h.sync()
	blog := res.GetSite()
	st, err := h.st.Queries().GetSiteForSync(bg, uuid.MustParse(blog.GetId()))
	if err != nil {
		t.Fatal(err)
	}
	if _, spec := h.installationObject(st.NodeID, h.installationIDs()[0]); spec.GetUrl() != "https://"+blog.GetPreviewDomain() || !strings.HasSuffix(spec.GetUrl(), ".sites.example.com") {
		t.Errorf("WordPress is told that it is at %s, and the site is at %s", spec.GetUrl(), blog.GetPreviewDomain())
	}
	if res, err = c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: alice.GetId(), CatalogAppId: "umami", Name: "stats"}); err != nil || !strings.HasSuffix(res.GetSite().GetPreviewDomain(), ".sites.example.com") {
		t.Errorf("a container app is at %s, %v", res.GetSite().GetPreviewDomain(), err)
	}
	if _, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: first.GetId(), Domain: "alice.example"}); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if d := h.siteSpec(first.GetId()).GetDomains(); len(d) != 2 || d[0].GetUnlisted() || d[1].GetName() != first.GetPreviewDomain() {
		t.Errorf("with a domain, the server gets %v", d)
	}
	if host, err := lockedHost(bg, h.st.Queries(), uuid.MustParse(first.GetId()), first.GetPreviewDomain()); err != nil || host != first.GetPreviewDomain() {
		t.Errorf("it opens at %s, %v", host, err)
	}

	// Nobody chooses such a name, or takes one that a site has or had.
	bert := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Bert"})
	his := h.customer("Berts Bikes")
	made, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "bikes", CustomerId: his})
	if err != nil {
		t.Fatal(err)
	}
	shop, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: made.GetAccount().GetId(), Name: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(ctx context.Context, name string) error {
		_, err := sites.AddDomain(ctx, &hostingv1.AddDomainRequest{SiteId: shop.GetSite().GetId(), Domain: name, BesideOthers: true})
		return err
	}
	for name, says := range map[string]string{
		"paypal.sites.example.com": "made up for new sites", first.GetPreviewDomain(): "made up for new sites", "sites.example.com": "somebody else's here", "example.com": "somebody else's here",
	} {
		if err := add(bert, name); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), says) {
			t.Errorf("a customer took %s: %v", name, err)
		}
	}
	if err := add(h.owner, "paypal.sites.example.com"); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("the staff took a name for new sites: %v", err)
	}
	if _, err := sites.RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: first.GetId()}); err != nil {
		t.Fatal(err)
	}
	if d, err = set("else.example.net"); err != nil || d.GetSites() != 0 {
		t.Errorf("another domain: %v, %v", d, err)
	}
	if err := add(h.owner, first.GetPreviewDomain()); codeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("somebody took the address of a site that is gone: %v", err)
	}

	// A customer's domain cannot be the host's for new sites.
	if err := add(bert, "bikes.example"); err != nil {
		t.Fatal(err)
	}
	for _, domain := range []string{"bikes.example", "sites.bikes.example"} {
		if _, err := set(domain); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "Berts Bikes has bikes.example here") {
			t.Errorf("%s: %v", domain, err)
		}
	}
	if d, err = set(""); err != nil || d.GetDomain() != "" {
		t.Errorf("no domain: %v, %v", d, err)
	}
	if p := create("late").GetPreviewDomain(); !strings.HasSuffix(p, ".sslip.io") {
		t.Errorf("without a domain, a site is at %s", p)
	}
}

// TestNewSitesCertificate: if the DNS of the domain is here, the edge gets one certificate for
// all names below it, before the first site is there.
func TestNewSitesCertificate(t *testing.T) {
	h := newHarness(t)
	node, second := h.addNode("main", time.Second, "control", "web", "dns"), h.addNode("mail", time.Second, "mail")
	h.withNameServers("ns1.host.example")
	h.svc.cfg.Resolver = &allBelow{leads: map[string][]string{"sites.example.com": {"192.0.2.10", "2001:db8::10"}}}
	project := h.mustCreate("host", node.String()).GetId()
	wildcards := func(node uuid.UUID) string {
		t.Helper()
		rows, err := h.st.Queries().WildcardsOnNode(bg, node)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, " ")
	}
	res, err := siteAddressHandler{h.svc}.SetNewSiteDomain(h.owner, &hostingv1.SetNewSiteDomainRequest{Domain: "sites.example.com"})
	if err != nil || !res.GetDomain().GetLeadsHere() || res.GetDomain().GetOneCertificate() {
		t.Fatalf("%v, %v", res, err)
	}
	if got := wildcards(node); got != "" {
		t.Errorf("without its DNS here, the edge gets %s", got)
	}
	z, err := zoneHandler{h.svc}.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: project, Name: "example.com", Records: []*hostingv1.Record{record("*.sites", "A", "192.0.2.10")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := wildcards(node); got != "" {
		t.Errorf("before the domain leads to our name servers, the edge gets %s", got)
	}
	h.exec(`UPDATE zones SET leads = 'used' WHERE id = $1`, z.GetZone().GetId())
	if got := wildcards(node); got != "*.sites.example.com" {
		t.Errorf("the edge gets %q", got)
	}
	if got := wildcards(second); got != "" {
		t.Errorf("a server without sites gets %s", got)
	}
	// A site of the host's with the same name beside it is no second one.
	st, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "www", Domain: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO site_domains (name, site_id, is_primary, created_at) VALUES ('*.sites.example.com', $1, false, now()), ('*.a.example.com', $1, false, now())`, st.GetSite().GetId())
	if got := wildcards(node); got != "*.a.example.com *.sites.example.com" {
		t.Errorf("the edge gets %q", got)
	}
	got, err := siteAddressHandler{h.svc}.GetNewSiteDomain(h.owner, &hostingv1.GetNewSiteDomainRequest{})
	if err != nil || !got.GetDomain().GetOneCertificate() {
		t.Errorf("%v, %v", got, err)
	}
	// Somebody else's DNS says nothing about the host's sites.
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, h.customer("Berts Bikes"), project)
	h.exec(`DELETE FROM site_domains WHERE name LIKE '*%'`)
	if got := wildcards(node); got != "" {
		t.Errorf("with a customer's DNS, the edge gets %s", got)
	}
}

// TestNewSitesOfTwoFirms: the sites of each firm's customers are below its own domain, and never below that of
// the other one, whose name is in it (ADR-0069).
func TestNewSitesOfTwoFirms(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	h.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "192.0.2.10"}}'`)
	h.svc.cfg.Resolver = &allBelow{leads: map[string][]string{"sites.red.example": {"192.0.2.10"}, "sites.blue.example": {"192.0.2.10"}}}
	addresses, sites := siteAddressHandler{h.svc}, siteHandler{h.svc}
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := h.st.Pool().QueryRow(bg, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	blue := one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, created_at, updated_at) VALUES ('Blue', '{x}', 'Dublin', 'IE', 'EUR', now(), now()) RETURNING id`)
	brand := one(`INSERT INTO brands (seller_id, name, host, created_at, updated_at) VALUES ($1, 'Blue', 'panel.blue.example', now(), now()) RETURNING id`, blue)
	set := func(ctx context.Context, domain string) error {
		_, err := addresses.SetNewSiteDomain(ctx, &hostingv1.SetNewSiteDomainRequest{Domain: domain})
		return err
	}
	theirs := sellers.Ask(h.owner, blue)
	if err := set(h.owner, "sites.red.example"); err != nil {
		t.Fatal(err)
	}
	of := h.mustCreate("ofblue", "")
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, one(`INSERT INTO organizations (name, kind, brand_id) VALUES ('Anna', 'customer', $1) RETURNING id`, brand), of.GetId())
	mine := h.mustCreate("ofred", "")
	at := func(project, name, below string) {
		t.Helper()
		res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: project, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.GetSite().GetPreviewDomain(); !strings.HasSuffix(got, below) {
			t.Errorf("the site %s is at %s, and not below %s", name, got, below)
		}
	}
	at(mine.GetId(), "first", ".sites.red.example")
	at(of.GetId(), "first", ".sslip.io") // as long as Blue has no domain for them
	for _, d := range []string{"sites.red.example", "x.sites.red.example", "red.example"} {
		if err := set(theirs, d); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "taken here for other new sites") {
			t.Errorf("%s for the second firm: %v", d, err)
		}
	}
	if err := set(theirs, "sites.blue.example"); err != nil {
		t.Fatal(err)
	}
	at(mine.GetId(), "second", ".sites.red.example")
	at(of.GetId(), "second", ".sites.blue.example")
	for ctx, want := range map[context.Context]string{h.owner: "sites.red.example", theirs: "sites.blue.example"} {
		got, err := addresses.GetNewSiteDomain(ctx, &hostingv1.GetNewSiteDomainRequest{})
		if err != nil || got.GetDomain().GetDomain() != want || !got.GetDomain().GetLeadsHere() {
			t.Errorf("%v, %v, want %s", got, err, want)
		}
	}
	// One of them gives its domain up, and the other one keeps its own.
	if err := set(theirs, ""); err != nil {
		t.Fatal(err)
	}
	at(of.GetId(), "third", ".sslip.io")
	at(mine.GetId(), "third", ".sites.red.example")
}

// TestNewSitesOfAReseller: they have a domain of their own for them, which leads here already, and nobody else has
// a part of it (ADR-0069, decision 17).
func TestNewSitesOfAReseller(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web")
	h.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "192.0.2.10"}}'`)
	names := &allBelow{leads: map[string][]string{"sites.hosts.example": {"192.0.2.10"}, "sites.berts.example": {"192.0.2.10"}}}
	h.svc.cfg.Resolver = names
	addresses, sites := siteAddressHandler{h.svc}, siteHandler{h.svc}
	one := func(sql string, args ...any) (id uuid.UUID) {
		t.Helper()
		if err := h.st.Pool().QueryRow(bg, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	rosa := h.customer("Rosa")
	h.exec(`INSERT INTO resellers (organization_id, since) VALUES ($1, now())`, rosa)
	firm := one(`INSERT INTO sellers (legal_name, address_lines, city, country, currency, reseller_id, created_at, updated_at) VALUES ('Rosa', '{x}', 'Dublin', 'IE', 'EUR', $1, now(), now()) RETURNING id`, rosa)
	brand := one(`INSERT INTO brands (seller_id, name, host, reseller_id, created_at, updated_at) VALUES ($1, 'Rosa', 'panel.rosa.example', $2, now(), now()) RETURNING id`, firm, rosa)
	ctx := sellers.Ask(h.owner, firm)
	set := func(domain string) error {
		_, err := addresses.SetNewSiteDomain(ctx, &hostingv1.SetNewSiteDomainRequest{Domain: domain})
		return err
	}
	// Rosa has a website, and so do the host and Bert.
	of := func(project, domain string, customer any) string {
		a := h.mustCreate(project, "")
		h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, customer, a.GetId())
		if domain != "" {
			site := one(`INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, 'www', 'static', now(), now()) RETURNING id`, a.GetId())
			h.exec(`INSERT INTO site_domains (site_id, name, is_primary, created_at) VALUES ($1, $2, true, now())`, site, domain)
		}
		return a.GetId()
	}
	hers := of("rosas", "rosa.example", rosa)
	of("ours", "hosts.example", nil)
	of("berts", "berts.example", h.customer("Bert"))
	anna := of("annas", "", one(`INSERT INTO organizations (name, kind, brand_id, reseller_id) VALUES ('Anna', 'customer', $1, $2) RETURNING id`, brand, rosa))

	for _, d := range []string{"sites.hosts.example", "sites.berts.example"} {
		if err := set(d); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "somebody else has "+d) || strings.Contains(err.Error(), "Bert ") {
			t.Errorf("%s for the reseller: %v", d, err)
		}
	}
	if err := set("sites.rosa.example"); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "do not lead here yet") || !strings.Contains(err.Error(), "Enter *.sites.rosa.example with 192.0.2.10") {
		t.Errorf("a domain that leads nowhere: %v", err)
	}
	names.leads["sites.rosa.example"] = []string{"192.0.2.10"}
	if err := set("sites.rosa.example"); err != nil {
		t.Fatal(err)
	}
	res, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: anna, Name: "first"})
	if err != nil || !strings.HasSuffix(res.GetSite().GetPreviewDomain(), ".sites.rosa.example") {
		t.Errorf("a site of her customer is at %s, %v", res.GetSite().GetPreviewDomain(), err)
	}
	// Her own project can have what stands above, and nobody else what is hers.
	if _, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: hers, Name: "status", Domain: "sites.rosa.example"}); err != nil {
		t.Errorf("her own site at her domain: %v", err)
	}
	if _, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: anna, Name: "second", Domain: "x.sites.rosa.example"}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a site of a customer below her domain: %v", err)
	}
	// If the DNS of her domain is in her project here, all of them have one certificate.
	wildcards := func() (n int) {
		t.Helper()
		rows, err := h.st.Queries().WildcardsOnNode(t.Context(), node)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if wildcards() != 0 {
		t.Error("there is a certificate for all without the DNS")
	}
	h.exec(`INSERT INTO zones (account_id, name, serial, leads, created_at, updated_at) VALUES ($1, 'rosa.example', 1, 'used', now(), now())`, hers)
	if n := wildcards(); n != 1 {
		t.Errorf("with the DNS in her project, there are %d certificates for all", n)
	}
	h.exec(`UPDATE zones SET account_id = $1`, anna)
	if n := wildcards(); n != 0 {
		t.Error("with the DNS in a customer's project, there is a certificate for all")
	}
}
