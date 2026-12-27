// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestNamesAbove(t *testing.T) {
	for name, want := range map[string]string{
		"example.com":                "",
		"shop.example.com":           "example.com",
		"a.b.example.co.uk":          "b.example.co.uk example.co.uk",
		"example.co.uk":              "",
		"anna.github.io":             "",
		"www.anna.github.io":         "anna.github.io",
		"shop.example.internal":      "example.internal",
		"www.xn--mnchen-3ya.example": "xn--mnchen-3ya.example",
	} {
		if got := strings.Join(namesAbove(name), " "); got != want {
			t.Errorf("above %s: %q, want %q", name, got, want)
		}
	}
}

// TestDomainsBeside: a customer gets no name above or below somebody else's,
// and staff can allow it (ADR-0034, decision 14).
func TestDomainsBeside(t *testing.T) {
	h := newHarness(t)
	h.svc.cfg.PanelHost = "panel.host.example"
	h.addNode("main", time.Second, "web")
	sites := siteHandler{h.svc}
	customer := func(name string) string {
		var id uuid.UUID
		if err := h.st.Pool().QueryRow(bg, `INSERT INTO organizations (name, kind, created_at) VALUES ($1, 'customer', now()) RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	site := func(project, of string) string {
		res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: project, CustomerId: of})
		if err != nil {
			t.Fatal(err)
		}
		made, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: res.GetAccount().GetId(), Name: "main"})
		if err != nil {
			t.Fatal(err)
		}
		return made.GetSite().GetId()
	}
	annas, berts := customer("Annas Bakery"), customer("Berts Bikes")
	anna, anna2, bert, host := site("anna", annas), site("anna2", annas), site("bert", berts), site("hosts", "")
	// Whoever is not on the staff; whose project it is was checked before.
	person := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Somebody"})
	add := func(ctx context.Context, site, domain string, beside bool) error {
		_, err := sites.AddDomain(ctx, &hostingv1.AddDomainRequest{SiteId: site, Domain: domain, BesideOthers: beside})
		// Everybody here has shown that their domains are theirs.
		if _, serr := h.st.Pool().Exec(ctx, `UPDATE domain_claims SET state = 'proven', proof = 'record', proven_at = now() WHERE state <> 'proven' AND EXISTS (SELECT 1 FROM site_domains d WHERE d.name LIKE '%' || domain_claims.name)`); serr != nil {
			t.Fatal(serr)
		}
		return err
	}

	const taken, beside = connect.CodeAlreadyExists, connect.CodeFailedPrecondition
	for _, step := range []struct {
		site, domain string
		want         connect.Code
		says         string
	}{
		{anna, "example.com", 0, ""},
		{anna, "www.example.com", 0, ""},
		{anna2, "shop.example.com", 0, ""},
		{bert, "example.com", taken, "already belongs to a site"},
		{bert, "login.example.com", beside, "login.example.com is below example.com, which somebody else has here. Ask your host"},
		{bert, "a.b.example.com", beside, "is below example.com"},
		// Only whole parts of a name count.
		{bert, "myexample.com", 0, ""},
		{bert, "example.com.example.net", 0, ""},
		{anna, "example.net", beside, "somebody else here has a name below example.net"},
		{anna, "co.uk", beside, "anybody can have a name below co.uk"},
		{anna, "github.io", beside, "anybody can have a name below github.io"},
		{anna, "anna.github.io", 0, ""},
		{bert, "bert.github.io", 0, ""},
		{anna, "anna.co.uk", 0, ""},
		{bert, "bert.co.uk", 0, ""},
		// The name above the panel's own is the host's, though no site has it.
		{anna, "host.example", beside, "somebody else here has a name below host.example"},
	} {
		err := add(person, step.site, step.domain, false)
		if (err == nil) != (step.want == 0) || (err != nil && code(err) != step.want) || (err != nil && !strings.Contains(err.Error(), step.says)) {
			t.Errorf("%s: %v, want %v with %q", step.domain, err, step.want, step.says)
		}
		if err != nil && (strings.Contains(err.Error(), "anna") && !strings.Contains(step.domain, "anna") || strings.Contains(err.Error(), "Bakery")) {
			t.Errorf("%s tells who has the other: %v", step.domain, err)
		}
	}

	// It counts for nothing that a customer says it is all right.
	if err := add(person, bert, "login.example.com", true); code(err) != beside {
		t.Errorf("a customer allowed it: %v", err)
	}
	// Staff see whose it is, and can allow it.
	err := add(h.owner, bert, "login.example.com", false)
	var told *hostingv1.DomainBesideOthers
	var ce *connect.Error
	if errors.As(err, &ce) && len(ce.Details()) == 1 {
		if m, derr := connectproto.UnmarshalErrorDetail(ce.Details()[0]); derr == nil {
			told, _ = m.(*hostingv1.DomainBesideOthers)
		}
	}
	if told.GetOther() != "example.com" || told.GetProject() != "anna" || told.GetCustomer() != "Annas Bakery" {
		t.Errorf("staff were told %v (%v)", told, err)
	}
	if err := add(h.owner, bert, "login.example.com", true); err != nil {
		t.Fatal(err)
	}
	// What is below one's own is one's own, also where that is below another's.
	if err := add(person, bert, "de.login.example.com", false); err != nil {
		t.Errorf("below one's own: %v", err)
	}
	if err := add(person, anna, "fr.login.example.com", false); code(err) != beside {
		t.Errorf("below the one let in: %v", err)
	}

	// The host's own projects are somebody else's, for a customer and for staff.
	if err := add(h.owner, host, "host.example", false); err != nil {
		t.Fatal(err)
	}
	if err := add(person, anna, "anna.host.example", false); code(err) != beside {
		t.Errorf("below the host's: %v", err)
	}
	if err := add(h.owner, host, "test.example.com", false); code(err) != beside {
		t.Errorf("the host below a customer's: %v", err)
	}
}

// TestDomainsOfRemovedProjects: they stay their customer's while the project
// can come back.
func TestDomainsOfRemovedProjects(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	sites := siteHandler{h.svc}
	var annas uuid.UUID
	if err := h.st.Pool().QueryRow(bg, `INSERT INTO organizations (name, kind, created_at) VALUES ('Annas Bakery', 'customer', now()) RETURNING id`).Scan(&annas); err != nil {
		t.Fatal(err)
	}
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "anna", CustomerId: annas.String()})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: res.GetAccount().GetId(), Name: "main", Domain: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.MustParse(res.GetAccount().GetId())
	q := h.st.Queries()
	if err := q.KeepSiteDomains(bg, id); err != nil {
		t.Fatal(err)
	}
	if err := q.DeleteSiteDomains(bg, uuid.MustParse(gone.GetSite().GetId())); err != nil {
		t.Fatal(err)
	}
	other := h.mustCreate("other", "")
	create := func(domain string, beside bool) error {
		_, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: other.GetId(), Name: "s" + strings.ReplaceAll(domain, ".", "-"), Domain: domain, BesideOthers: beside})
		return err
	}
	for _, domain := range []string{"example.com", "login.example.com"} {
		if err := create(domain, false); code(err) != connect.CodeFailedPrecondition {
			t.Errorf("%s: %v", domain, err)
		}
	}
	if err := create("example.com", true); err != nil {
		t.Errorf("allowed by staff: %v", err)
	}
	names, err := q.DomainsBeside(bg, db.DomainsBesideParams{Domain: "example.com", Above: []string{}})
	if err != nil || !slices.ContainsFunc(names, func(r db.DomainsBesideRow) bool { return r.Project == "anna" }) {
		t.Errorf("what is kept = %v, %v", names, err)
	}
}

// TestOfCustomer: a server is told which projects are customers', as it keeps these from its own
// network, and with one there, all from each other (ADR-0052, decisions 18 to 20).
func TestOfCustomer(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web").String()
	anna := h.customer("Anna")
	theirs := must[*hostingv1.CreateAccountResponse](h)(h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "anna", CustomerId: anna})).GetAccount().GetId()
	own := h.mustCreate("own", "").GetId()
	h.sync()
	of := func(project string, want bool) {
		t.Helper()
		if _, spec := h.object(node, project); spec.GetOfCustomer() != want {
			t.Errorf("%s: %v, want %v", spec.GetName(), spec.GetOfCustomer(), want)
		}
	}
	of(theirs, true)
	of(own, false)
	// A server that was told less by an older Innkeeper learns of it when it connects. Here, that
	// one of them is a customer's.
	h.exec(`UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2`, anna, own)
	of(own, false)
	generation := func(project string) int64 { o, _ := h.object(node, project); return o.Generation }
	was, others := generation(own), generation(theirs)
	for range 2 {
		if err := h.svc.SyncAccounts(bg, uuid.MustParse(node)); err != nil {
			t.Fatal(err)
		}
	}
	of(own, true)
	if generation(own) != was+1 || generation(theirs) != others {
		t.Errorf("written %d times, and the other one %d times", generation(own)-was, generation(theirs)-others)
	}
	// What an event says later is as new as that.
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, _ *db.Queries) error { return h.svc.ProjectChanged(bg, tx, uuid.MustParse(own)) }); err != nil {
		t.Fatal(err)
	}
	h.sync()
	if a, err := h.st.Queries().GetHostingAccount(bg, uuid.MustParse(own)); err != nil || a.Generation != generation(own) {
		t.Errorf("the project has generation %d, its server %d: %v", a.Generation, generation(own), err)
	}
}
