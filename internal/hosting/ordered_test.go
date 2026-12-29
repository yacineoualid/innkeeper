// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/installation"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ordering is a harness with something on sale, at a domain for new sites.
type ordering struct {
	*harness
	node           uuid.UUID
	names          *allBelow
	product, price uuid.UUID
}

func newOrdering(t *testing.T) *ordering {
	t.Helper()
	h := &ordering{harness: newHarness(t), names: &allBelow{leads: map[string][]string{}}}
	h.withCatalog()
	h.svc.cfg.Resolver = h.names
	h.node = h.addNode("main", time.Second, "web")
	h.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "192.0.2.10"}}'`)
	h.exec(`INSERT INTO new_sites (seller_id, domain, leads_here, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'sites.example.com', true, now())`)
	plan := h.plan("Small", most(kindSites, 1)).GetId()
	h.product = h.id(`INSERT INTO products (seller_id, kind, name, shelf, plan_id, created_at, updated_at) VALUES ((SELECT seller_id FROM brands WHERE host IS NULL), 'hosting', 'Small hosting', 'on_sale', $1, now(), now()) RETURNING id`, plan)
	h.price = h.id(`INSERT INTO product_prices (product_id, currency, period, amount, tax_included, created_at) VALUES ($1, 'EUR', 'month', 500, true, now()) RETURNING id`, h.product)
	return h
}

func (h *ordering) id(sql string, args ...any) (id uuid.UUID) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(bg, sql, args...).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// ordered is a customer who has just paid for hosting.
func (h *ordering) ordered(name string) Ordered {
	h.t.Helper()
	customer := uuid.MustParse(h.customer(name))
	return Ordered{
		Customer: customer, WordPress: true, Title: "My website", Email: "anna@example.com", Language: "en", Country: "GB",
		Subscription: h.id(`INSERT INTO subscriptions (customer_id, product_id, price_id, started_at) VALUES ($1, $2, $3, now()) RETURNING id`, customer, h.product, h.price),
	}
}

func (h *ordering) make(o Ordered) (out MadeSite, err error) {
	h.t.Helper()
	err = h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) (err error) {
		out, err = h.svc.MakeOrdered(bg, tx, q, o, h.now)
		return err
	})
	h.sync()
	return out, err
}

func (h *ordering) must(o Ordered) MadeSite {
	h.t.Helper()
	made, err := h.make(o)
	if err != nil {
		h.t.Fatal(err)
	}
	return made
}

func (h *ordering) state(m MadeSite) OrderedState {
	h.t.Helper()
	st, err := h.svc.OrderedState(bg, h.st.Queries(), m.Site)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// says has the server say how one of its objects is.
func (h *ordering) says(kind string, id uuid.UUID, state, message string) {
	h.t.Helper()
	h.exec(`UPDATE node_objects SET observed_generation = generation, state = $3, message = $4 WHERE kind = $1 AND object_id = $2`, kind, id, state, message)
}

func (h *ordering) site(m MadeSite) *hostingv1.Site {
	h.t.Helper()
	st, err := siteHandler{h.svc}.one(bg, m.Project, m.Site)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

// TestMakeOrdered: an order makes a project in the place of what was ordered, with WordPress at
// a made-up address, and says how far it is.
func TestMakeOrdered(t *testing.T) {
	h := newOrdering(t)
	anna := h.ordered("Anna")
	made := h.must(anna)
	st, a := h.site(made), h.account(made.Project.String())
	if a.GetCustomerId() != anna.Customer.String() || a.GetPlanName() != "Small" || !regexp.MustCompile(`^[a-z]{6,16}$`).MatchString(a.GetName()) {
		t.Errorf("the project %v", a)
	}
	if st.GetName() != "website" || st.GetKind() != hostingv1.SiteKind_SITE_KIND_PHP || !st.GetLocked() || !strings.HasSuffix(st.GetPreviewDomain(), ".sites.example.com") || len(st.GetDomains()) != 0 {
		t.Errorf("the site %v", st)
	}
	id := h.installationIDs()[0]
	_, spec := h.installationObject(h.node, id)
	if w := spec.GetWordpress(); w.GetLanguage() != "en_GB" || w.GetTitle() != "My website" || w.GetAdminUser() != a.GetName() || w.GetAdminEmail() != "anna@example.com" || spec.GetUrl() != "https://"+st.GetPreviewDomain() {
		t.Errorf("WordPress gets %v", spec)
	}
	// Nobody made it: an order did.
	for _, action := range []string{audit.ActionAccountCreated, audit.ActionSiteCreated, audit.ActionDatabaseCreated} {
		var by *uuid.UUID
		if err := h.st.Pool().QueryRow(bg, `SELECT actor_user_id FROM audit_events WHERE action = $1`, action).Scan(&by); err != nil || by != nil {
			t.Errorf("%s: by %v, %v", action, by, err)
		}
	}

	// Step by step, as the server says.
	want := func(step OrderedStep, problem string, failed bool) OrderedState {
		t.Helper()
		got := h.state(made)
		if got.Step != step || got.Problem != problem || (got.Failed != nil) != failed || got.Gone || got.Address != "https://"+st.GetPreviewDomain() || got.Project != a.GetName() {
			t.Errorf("it is %+v, want step %d with %q", got, step, problem)
		}
		return got
	}
	want(StepProject, "", false)
	h.says(account.Kind, made.Project, "failed", "the disk is full")
	want(StepProject, "the disk is full", false)
	h.says(account.Kind, made.Project, "degraded", "quotas are off")
	want(StepSite, "", false)
	h.says(site.Kind, made.Site, "ready", "")
	want(StepApp, "", false)
	h.says(installation.Kind, id, "progressing", "")
	want(StepApp, "", false)
	h.says(installation.Kind, id, "failed", "wordpress.org does not answer")
	if err := h.svc.RetryOrdered(bg, want(StepApp, "wordpress.org does not answer", true), h.now); err != nil {
		t.Fatal(err)
	}
	h.sync()
	want(StepApp, "", false) // it begins again
	h.says(installation.Kind, id, "ready", "")
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.installationFinished(bg, tx, q, id, h.now) }); err != nil {
		t.Fatal(err)
	}
	h.sync()
	// The site opens to visitors, which its server has to hear of first.
	want(StepSite, "", false)
	h.says(site.Kind, made.Site, "ready", "")
	want(StepAnswer, "", false)

	// The place is taken, and an order for it needs nothing more.
	if _, err := h.make(anna); !errors.Is(err, ErrNoPlace) {
		t.Errorf("a second project in the place: %v", err)
	}
	berta := h.ordered("Berta")
	h.exec(`UPDATE subscriptions SET ended_at = now() WHERE id = $1`, berta.Subscription)
	if _, err := h.make(berta); !errors.Is(err, ErrNoPlace) {
		t.Errorf("a project for what has ended: %v", err)
	}
	h.exec(`UPDATE sites SET removed_at = now() WHERE id = $1`, made.Site)
	if got := h.state(made); !got.Gone {
		t.Errorf("a removed site is %+v", got)
	}
	if got := h.state(MadeSite{Site: uuid.New()}); !got.Gone {
		t.Errorf("a site that never was is %+v", got)
	}
}

// TestOrderedDomain: a domain that leads here already is there from the start, and another one
// comes once the site is ready.
func TestOrderedDomain(t *testing.T) {
	h := newOrdering(t)
	h.svc.cfg.PanelHost = "panel.host.example"
	for name, want := range map[string]string{" WWW.Annas-Bakery.de. ": "annas-bakery.de", "shop.example.co.uk": "shop.example.co.uk", "de": "", "co.uk": "", "x y.de": "", "panel.host.example": "", "*.annas.de": "", "a.sslip.io": ""} {
		if got, err := h.svc.CheckDomain(t.Context(), h.st.Queries(), name); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", name, got, err)
		}
	}
	h.names.leads["de"] = []string{"192.0.2.10"}
	anna := h.ordered("Anna")
	leadsHere := func(what, domain string, want bool) {
		t.Helper()
		if got, err := h.svc.LeadsHere(bg, anna.Customer, domain); err != nil || got != want {
			t.Errorf("%s, %s leads here: %v, %v", what, domain, got, err)
		}
	}
	// It led here before she ordered, so she has to show that it is hers.
	leadsHere("nobody knows whose", "annas-bakery.de", false)
	leadsHere("elsewhere", "annas-bakery.fr", false)
	proof, err := h.svc.DomainProof(bg, h.st.Queries(), anna.Customer, "annas-bakery.de")
	if err != nil || proof.GetRecordName() != "_innkeeper.annas-bakery.de" || len(proof.GetRecordValue()) < 20 {
		t.Fatalf("she has to show %v, %v", proof, err)
	}
	if none, err := h.svc.DomainProof(bg, h.st.Queries(), anna.Customer, "annas-bakery.fr"); err != nil || none != nil {
		t.Errorf("for one that led elsewhere, she has to show %v, %v", none, err)
	}
	h.svc.cfg.Domains = registry{"_innkeeper.annas-bakery.de TXT": {"v=else", proof.GetRecordValue()}}
	leadsHere("with the record", "annas-bakery.de", true)

	anna.Domain, anna.Language, anna.Country = "annas-bakery.de", "de", "AT"
	made := h.must(anna)
	if got := h.account(made.Project.String()).GetName(); got != "annasbakery" {
		t.Errorf("the project is %s", got)
	}
	if got := domainsOf(h.site(made)); !slices.Equal(got, []string{"annas-bakery.de*", "www.annas-bakery.de>annas-bakery.de"}) || made.LeftOut != "" {
		t.Errorf("the domains are %v, %q", got, made.LeftOut)
	}
	if _, spec := h.installationObject(h.node, h.installationIDs()[0]); spec.GetUrl() != "https://annas-bakery.de" || spec.GetWordpress().GetLanguage() != "de_AT" {
		t.Errorf("WordPress gets %v", spec)
	}

	// Somebody else's domain does not keep the site from being made.
	berta := h.ordered("Berta")
	berta.Domain, berta.WordPress = "annas-bakery.de", false
	second := h.must(berta)
	if got := h.site(second); len(got.GetDomains()) != 0 || second.LeftOut != "annas-bakery.de already belongs to a site" || got.GetLocked() || got.GetInstallation() != nil {
		t.Errorf("the site %v, left out: %q", got, second.LeftOut)
	}
	if got := h.account(second.Project.String()).GetName(); got != "annasbakery2" {
		t.Errorf("the project is %s", got)
	}
	add := func(m MadeSite, domain string) string {
		t.Helper()
		var leftOut string
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) (err error) {
			leftOut, err = h.svc.AddOrderedDomain(bg, tx, q, m.Site, domain, h.now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		h.sync()
		return leftOut
	}
	if why := add(second, "shop.annas-bakery.de"); !strings.Contains(why, "somebody else") {
		t.Errorf("a name below somebody else's: %q", why)
	}
	// The shop looks at it before.
	if here, err := h.svc.LeadsHere(bg, berta.Customer, "berta.example"); err != nil || here {
		t.Errorf("hers leads here: %v, %v", here, err)
	}
	if why := add(second, "berta.example"); why != "" {
		t.Errorf("their own domain: %q", why)
	}
	if got := domainsOf(h.site(second)); !slices.Equal(got, []string{"berta.example*", "www.berta.example>berta.example"}) {
		t.Errorf("the domains are %v", got)
	}
	if d := h.siteSpec(second.Site.String()).GetDomains(); len(d) != 3 {
		t.Errorf("the server gets %v", d)
	}
	// If somebody added one meanwhile, that is the one.
	if why := add(second, "other.example"); why != "" || len(h.site(second).GetDomains()) != 2 {
		t.Errorf("a second domain: %q, %v", why, h.site(second).GetDomains())
	}
}

func TestOrderedNames(t *testing.T) {
	for domain, want := range map[string]string{
		"": "", "annas-bakery.de": "annasbakery", "www.annas-bakery.co.uk": "annasbakery", "shop.example.com": "example", "1a-hosting.de": "ahosting", "x.de": "", "123.de": "",
		"xn--bckerei-5wa.de": "", "a-very-long-name-of-a-firm.example": "averylongnameofa",
	} {
		if got := nameLike(domain); got != want {
			t.Errorf("%s: %q, want %q", domain, got, want)
		}
	}
	h := newOrdering(t)
	for _, tc := range []struct{ domain, want string }{{"averylongnameofa.example", "^averylongnameofa$"}, {"averylongnameofa.example", "^averylongnameof2$"}, {"root.example", "^root2$"}, {"", "^[a-z]{6,16}$"}} {
		got, err := orderedName(bg, h.st.Queries(), tc.domain)
		if err != nil || !regexp.MustCompile(tc.want).MatchString(got) {
			t.Errorf("%s: %q, %v, want %s", tc.domain, got, err, tc.want)
		}
		h.mustCreate(got, "")
	}
	small, none := plans.Limits{}, uint64(0)
	if s, w := PlanAllows(small); !s || !w {
		t.Error("without limits, there is no site")
	}
	if s, w := PlanAllows(plans.Limits{plans.Databases: &none}); !s || w {
		t.Error("without databases, there is a WordPress")
	}
	if s, w := PlanAllows(plans.Limits{plans.Sites: &none}); s || w {
		t.Error("without sites, there is one")
	}
}

// TestAskServers: a server says whether a site answers, and whether it is ready for new ones.
func TestAskServers(t *testing.T) {
	h := newOrdering(t)
	second := h.addNode("second", time.Second, "web")
	h.addNode("asleep", time.Hour, "web")
	made := h.must(h.ordered("Anna"))
	answers := map[uuid.UUID]*agentv1.PrepareForSitesResponse{h.node: {}, second: {Ready: true}}
	var visited []string
	var problem error
	h.svc.ask = func(_ context.Context, node uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if problem != nil {
			return nil, problem
		}
		if v := req.GetVisitSite(); v != nil {
			visited = append(visited, v.GetHost())
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_VisitSite{VisitSite: &agentv1.VisitSiteResponse{Problem: "it answered 502"}}}, nil
		}
		if req.GetPrepareForSites().GetPhpVersion() != site.DefaultPHPVersion || answers[node] == nil {
			t.Errorf("asked %s for %v", node, req)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_PrepareForSites{PrepareForSites: answers[node]}}, nil
	}
	st := h.state(made)
	if got, err := h.svc.SiteAnswers(bg, st, st.Address); err != nil || got != "it answered 502" || visited[0] != strings.TrimPrefix(st.Address, "https://") {
		t.Errorf("%q, %v, visited %v", got, err, visited)
	}
	want := func(what string) {
		t.Helper()
		if got, err := h.svc.PrepareForSites(bg); err != nil || !strings.HasPrefix(got, what) || what == "" && got != "" {
			t.Errorf("%q, %v, want %q", got, err, what)
		}
	}
	want("PHP, MariaDB and the tool")
	answers[h.node].Problem = "MariaDB: no room."
	want("What new sites need could not be installed: MariaDB: no room. It is tried again.")
	answers[h.node] = &agentv1.PrepareForSitesResponse{Ready: true}
	want("")
	problem = nodes.ErrOffline
	want("")
	problem = errors.New("it broke")
	if _, err := h.svc.PrepareForSites(bg); err == nil {
		t.Error("a fault is no answer")
	}
	if _, err := h.svc.SiteAnswers(bg, st, st.Address); err == nil {
		t.Error("a fault is no answer")
	}
}
