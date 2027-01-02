// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	kindCPU        = planv1.LimitKind_LIMIT_KIND_CPU
	kindMemory     = planv1.LimitKind_LIMIT_KIND_MEMORY
	kindProcesses  = planv1.LimitKind_LIMIT_KIND_PROCESSES
	kindDisk       = planv1.LimitKind_LIMIT_KIND_DISK_SPACE
	kindSites      = planv1.LimitKind_LIMIT_KIND_SITES
	kindDomains    = planv1.LimitKind_LIMIT_KIND_DOMAINS
	kindDatabases  = planv1.LimitKind_LIMIT_KIND_DATABASES
	kindApps       = planv1.LimitKind_LIMIT_KIND_APPS
	kindJobs       = planv1.LimitKind_LIMIT_KIND_JOBS
	kindContainers = planv1.LimitKind_LIMIT_KIND_CONTAINER_APPS
	kindSSH        = planv1.LimitKind_LIMIT_KIND_SSH
	kindMailboxes  = planv1.LimitKind_LIMIT_KIND_MAILBOXES
	kindDiskSpeed  = planv1.LimitKind_LIMIT_KIND_DISK_SPEED
	kindDiskOps    = planv1.LimitKind_LIMIT_KIND_DISK_OPERATIONS
	kindNetwork    = planv1.LimitKind_LIMIT_KIND_NETWORK_SPEED
	kindPHP        = planv1.LimitKind_LIMIT_KIND_PHP_REQUESTS
	kindMail       = planv1.LimitKind_LIMIT_KIND_DIRECT_MAIL
	kindRecipients = planv1.LimitKind_LIMIT_KIND_MAIL_RECIPIENTS
)

func most(k planv1.LimitKind, n uint64) *planv1.Limit { return &planv1.Limit{Kind: k, Most: &n} }

// basic is what a plan must have, with more.
func basic(more ...*planv1.Limit) []*planv1.Limit {
	return append([]*planv1.Limit{most(kindCPU, 100), most(kindMemory, 1<<30), most(kindProcesses, 100)}, more...)
}

func (h *harness) plan(name string, limits ...*planv1.Limit) *planv1.Plan {
	h.t.Helper()
	res, err := h.svc.plans.CreatePlan(h.owner, &planv1.CreatePlanRequest{Name: name, Limits: basic(limits...)})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetPlan()
}

func (h *harness) withPlan(name, plan string) string {
	h.t.Helper()
	res, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: name, PlanId: plan})
	if err != nil {
		h.t.Fatal(err)
	}
	return res.GetAccount().GetId()
}

// limits are a project's: "2 of 5" for each kind that is counted, with "own" for
// its own.
func (h *harness) limits(project string) (*planv1.ProjectLimits, map[planv1.LimitKind]string) {
	h.t.Helper()
	res, err := h.svc.plans.ReadProjectLimits(h.owner, &planv1.ReadProjectLimitsRequest{ProjectId: project})
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[planv1.LimitKind]string{}
	for _, l := range res.GetLimits().GetLimits() {
		text := "any"
		if l.Most != nil {
			text = fmt.Sprint(l.GetMost())
		}
		if l.Used != nil {
			text = fmt.Sprint(l.GetUsed()) + " of " + text
		}
		if l.GetOwn() {
			text += " own"
		}
		out[l.GetKind()] = text
	}
	return res.GetLimits(), out
}

func TestPlans(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web").String()
	p := h.svc.plans
	small := h.plan(" Small \n one ", most(kindDisk, 10<<30), most(kindSites, 1), most(kindDomains, 5), most(kindContainers, 0))
	if small.GetName() != "Small one" || len(small.GetLimits()) != 19 || small.GetProjects() != 0 {
		t.Errorf("plan %v", small)
	}
	if _, err := p.CreatePlan(h.owner, &planv1.CreatePlanRequest{Name: "small ONE", Limits: basic()}); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("a second plan of the name: %v", err)
	}
	for what, limits := range map[string][]*planv1.Limit{
		"no processor":     basic()[1:],
		"memory unlimited": append(basic()[:1], &planv1.Limit{Kind: kindMemory}, basic()[2]),
		"twice":            basic(most(kindSites, 1), most(kindSites, 2)),
		"unknown":          basic(most(99, 1)),
		"no kind":          basic(most(0, 1)),
		"too little":       basic(most(kindDisk, 1)),
		"no disk":          basic(most(kindDisk, 0)),
		"SSH by number":    basic(most(kindSSH, 3)),
		"a slow disk":      basic(most(kindDiskSpeed, 1000)),
		"no PHP":           basic(most(kindPHP, 0)),
	} {
		if _, err := p.CreatePlan(h.owner, &planv1.CreatePlanRequest{Name: "Bad", Limits: limits}); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", what, err)
		}
	}

	big := basic()
	big[1] = most(kindMemory, 4<<30)
	for name, limits := range map[string][]*planv1.Limit{"A big one": big, "Other small": basic()} {
		if _, err := p.CreatePlan(h.owner, &planv1.CreatePlanRequest{Name: name, Limits: limits}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := p.ListPlans(h.owner, &planv1.ListPlansRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, l := range list.GetPlans() {
		order = append(order, l.GetName())
		if l.GetId() != small.GetId() {
			if _, err := p.RemovePlan(h.owner, &planv1.RemovePlanRequest{Id: l.GetId()}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if want := []string{"Other small", "Small one", "A big one"}; !slices.Equal(order, want) {
		t.Errorf("the plans in the order %q, want %q", order, want)
	}

	// A project with the plan has its limits, and its server learns of them.
	shop := h.withPlan("shop", small.GetId())
	h.sync()
	if _, spec := h.object(node, shop); spec.GetLimits().GetMemoryMaxBytes() != 1<<30 || spec.GetLimits().GetDiskMaxBytes() != 10<<30 {
		t.Errorf("the server has %v", spec.GetLimits())
	}
	l, text := h.limits(shop)
	if l.GetPlanName() != "Small one" || text[kindSites] != "0 of 1" || text[kindCPU] != "100" || text[kindJobs] != "0 of any" || text[kindSSH] != "any" {
		t.Errorf("limits %v %v", l.GetPlanName(), text)
	}
	a, err := h.h.get(h.owner, uuid.MustParse(shop))
	if err != nil || a.GetPlanName() != "Small one" || a.GetPlanId() != small.GetId() || a.GetLimits().GetDiskBytes() != 10<<30 {
		t.Errorf("account %v, %v", a, err)
	}

	// Exceptions, here one through the older way of changing limits.
	if _, err := p.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{
		ProjectId: shop, PlanId: small.GetId(), Limits: []*planv1.Limit{most(kindSites, 3), {Kind: kindDomains}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.h.UpdateAccount(h.owner, &hostingv1.UpdateAccountRequest{Id: shop, Limits: &hostingv1.Limits{MemoryBytes: 3 << 30}}); err != nil {
		t.Fatal(err)
	}
	if d := h.auditEvent(audit.ActionAccountUpdated); d["memory_bytes"] != "3221225472" || d["old_memory_bytes"] != "1073741824" || d["plan"] != "Small one" || d["sites"] != "" {
		t.Errorf("audit details %v", d)
	}
	if _, text = h.limits(shop); text[kindSites] != "0 of 3 own" || text[kindDomains] != "0 of any own" || text[kindMemory] != "3221225472 own" || text[kindDisk] != "10737418240" {
		t.Errorf("with exceptions: %v", text)
	}

	// The plan changes, and with it all projects that have it, but for their
	// exceptions. Before, it says who has more than that.
	sites := siteHandler{h.svc}
	for _, name := range []string{"one", "two"} {
		must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: shop, Name: name, Domain: name + ".example", AddWww: true}))
	}
	blog := h.withPlan("blog", small.GetId())
	must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: blog, Name: "blog", Domain: "blog.example"}))
	h.sync()
	next := basic(most(kindSites, 0), most(kindDomains, 0))
	next[0], next[1] = most(kindCPU, 50), most(kindMemory, 512<<20)
	over, err := p.PreviewPlan(h.owner, &planv1.PreviewPlanRequest{Id: small.GetId(), Limits: next})
	if err != nil {
		t.Fatal(err)
	}
	var who []string
	for _, e := range over.GetExcesses() {
		who = append(who, fmt.Sprintf("%s %s %d>%d", e.GetProjectName(), e.GetKind(), e.GetUsed(), e.GetMost()))
	}
	if want := []string{"blog LIMIT_KIND_SITES 1>0", "blog LIMIT_KIND_DOMAINS 1>0"}; !slices.Equal(who, want) {
		t.Errorf("preview %v, want %v", who, want)
	}
	res, err := p.UpdatePlan(h.owner, &planv1.UpdatePlanRequest{Id: small.GetId(), Name: "Tiny", Limits: next})
	if err != nil || res.GetPlan().GetName() != "Tiny" || res.GetPlan().GetProjects() != 2 {
		t.Fatalf("%v, %v", res.GetPlan(), err)
	}
	h.sync()
	for project, memory := range map[string]uint64{shop: 3 << 30, blog: 512 << 20} {
		if _, spec := h.object(node, project); spec.GetLimits().GetMemoryMaxBytes() != memory || spec.GetLimits().GetCpuPercent() != 50 || spec.GetLimits().GetDiskMaxBytes() != 0 {
			t.Errorf("the server has %v, want memory %d", spec.GetLimits(), memory)
		}
	}
	// What is there stays, and nothing can be added.
	if _, text = h.limits(blog); text[kindSites] != "1 of 0" {
		t.Errorf("after the change: %v", text)
	}
	_, err = sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: blog, Name: "more"})
	reached(t, "a site in a full project", err, kindSites, 0)

	// A plan that projects have stays. Removed ones keep what it said.
	if _, err := p.RemovePlan(h.owner, &planv1.RemovePlanRequest{Id: small.GetId()}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a plan with projects was removed: %v", err)
	}
	h.backedUp(blog)
	h.remove(&hostingv1.RemoveAccountRequest{Id: blog, SkipLastBackup: true})
	h.sync()
	if _, err := p.UpdatePlan(h.owner, &planv1.UpdatePlanRequest{Id: small.GetId(), Name: "Tiny", Limits: basic(most(kindSites, 7))}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: shop, Limits: basic(most(kindSites, 9))}); err != nil {
		t.Fatal(err)
	}
	if l, text = h.limits(shop); l.GetPlanId() != "" || text[kindSites] != "2 of 9 own" || text[kindDomains] != "2 of any" {
		t.Errorf("without a plan: %v %v", l.GetPlanName(), text)
	}
	if _, err := p.RemovePlan(h.owner, &planv1.RemovePlanRequest{Id: small.GetId()}); err != nil {
		t.Fatal(err)
	}
	if list, err := p.ListPlans(h.owner, &planv1.ListPlansRequest{}); err != nil || len(list.GetPlans()) != 0 {
		t.Errorf("plans left: %v, %v", list, err)
	}
	if _, err := h.revive(blog); err != nil {
		t.Fatal(err)
	}
	if a, err := h.h.get(h.owner, uuid.MustParse(blog)); err != nil || a.GetPlanId() != "" || a.GetLimits().GetMemoryBytes() != 1<<30 || a.GetLimits().GetCpuPercent() != 100 {
		t.Errorf("the project that came back: %v, %v", a, err)
	}
	if _, text = h.limits(blog); text[kindSites] != "1 of 7 own" {
		t.Errorf("the project that came back may have %v", text)
	}

	if _, err := h.h.CreateAccount(h.owner, &hostingv1.CreateAccountRequest{Name: "late", PlanId: small.GetId()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a project with a plan that is gone: %v", err)
	}
}

// reached fails the test unless err says that a project has as much as it may.
func reached(t *testing.T, what string, err error, kind planv1.LimitKind, n uint64) {
	t.Helper()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeResourceExhausted {
		t.Errorf("%s: %v", what, err)
		return
	}
	for _, d := range ce.Details() {
		if v, err := connectproto.UnmarshalErrorDetail(d); err == nil {
			if l, ok := v.(*planv1.LimitReached); ok {
				if l.GetKind() != kind || l.GetMost() != n {
					t.Errorf("%s: it says %v, want %s %d", what, l, kind, n)
				}
				return
			}
		}
	}
	t.Errorf("%s: %v has no detail", what, err)
}

// TestFullProject calls every method that makes something, on a project that
// may have none of it, and then on one that may. A new method that makes
// something must be in here, or among those that take no place.
func TestFullProject(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "control", "web", "dns", "mail-mx", "mail-store", "mail-out")
	h.withCatalog()
	h.withNameServers("ns1.host.example", "ns2.host.example")
	sites, procs, containers, dbs, zones := siteHandler{h.svc}, processHandler{h.svc}, containerHandler{h.svc}, databaseHandler{h.svc}, zoneHandler{h.svc}
	mails := h.withMail()
	keys, terms, cat := sshKeyHandler{h.svc}, terminalHandler{h.svc}, catalogHandler{h.svc}
	process := func(project, name string, kind hostingv1.ProcessKind) error {
		s := &hostingv1.ProcessSettings{Command: "node a.js", Runtime: node22()}
		if kind == hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED {
			s.Schedule = "0 3 * * *"
		}
		_, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{ProjectId: project, Name: name, Kind: kind, Settings: s})
		return err
	}
	wordpress := &hostingv1.WordPressSettings{Title: "Blog", AdminUser: "anna", AdminEmail: "anna@example.com", Language: "en_US"}
	calls := []struct {
		method string
		kind   planv1.LimitKind
		call   func(project string) error
	}{
		{"CreateSite", kindSites, func(p string) error {
			_, err := sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: p, Name: "site"})
			return err
		}},
		{"AddDomain", kindDomains, func(p string) error {
			var site string
			if err := h.st.Pool().QueryRow(bg, `SELECT id FROM sites WHERE account_id = $1 AND name = 'there'`, p).Scan(&site); err != nil {
				t.Fatal(err)
			}
			_, err := sites.AddDomain(h.owner, &hostingv1.AddDomainRequest{SiteId: site, Domain: "x" + p[:8] + ".example"})
			return err
		}},
		{"CreateDatabase", kindDatabases, func(p string) error {
			_, err := dbs.CreateDatabase(h.owner, &hostingv1.CreateDatabaseRequest{ProjectId: p, Engine: mariadb, Name: "data"})
			return err
		}},
		{"CreateProcess", kindApps, func(p string) error { return process(p, "api", hostingv1.ProcessKind_PROCESS_KIND_WEB) }},
		{"CreateProcess", kindApps, func(p string) error { return process(p, "queue", hostingv1.ProcessKind_PROCESS_KIND_WORKER) }},
		{"CreateProcess", kindJobs, func(p string) error { return process(p, "nightly", hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED) }},
		{"CreateContainerApp", kindContainers, func(p string) error {
			_, err := containers.CreateContainerApp(h.owner, &hostingv1.CreateContainerAppRequest{
				ProjectId: p, Name: "shop", File: shopFile, SetVariables: []*hostingv1.VariableInput{secret("DB_PASSWORD", "x"), setting("SITE", "y")},
			})
			return err
		}},
		{"InstallCatalogApp", kindContainers, func(p string) error {
			_, err := cat.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: p, CatalogAppId: "umami", Name: "stats", Domain: "s" + p[:8] + ".example"})
			return err
		}},
		{"InstallCatalogApp", kindDatabases, func(p string) error {
			_, err := cat.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
				ProjectId: p, CatalogAppId: "wordpress", Name: "press", Domain: "p" + p[:8] + ".example", Wordpress: wordpress,
			})
			return err
		}},
		// A copy is a site, and has a database of its own: the site comes first.
		{"CopyWordPress", kindDatabases, func(p string) error {
			var id string
			if err := h.st.Pool().QueryRow(bg, `SELECT id FROM sites WHERE account_id = $1 AND name = 'there'`, p).Scan(&id); err != nil {
				t.Fatal(err)
			}
			h.exec(`UPDATE sites SET kind = 'php', php_version = '8.4' WHERE id = $1`, id)
			_, err := wordPressHandler{h.svc}.CopyWordPress(h.owner, &hostingv1.CopyWordPressRequest{SiteId: id})
			return err
		}},
		{"CreateZone", kindDomains, func(p string) error {
			_, err := zones.CreateZone(h.owner, &hostingv1.CreateZoneRequest{ProjectId: p, Name: "z" + p[:8] + ".example"})
			return err
		}},
		{"AddMailDomain", kindDomains, func(p string) error {
			_, err := mails.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: p, Name: "m" + p[:8] + ".example"})
			return err
		}},
		{"CreateMailbox", kindMailboxes, func(p string) error {
			// The full project has the domain from before its plan.
			var domain string
			if err := h.st.Pool().QueryRow(bg, `INSERT INTO mail_domains (account_id, name, selector, public_key, private_key, created_at, updated_at)
				VALUES ($1, $2, 'ik1', 'p', 'x', now(), now()) RETURNING id`, p, "b"+p[:8]+".example").Scan(&domain); err != nil {
				t.Fatal(err)
			}
			_, err := mails.CreateMailbox(h.owner, &hostingv1.CreateMailboxRequest{DomainId: domain, Name: "anna"})
			return err
		}},
		{"CreateMailboxes", kindMailboxes, func(p string) error {
			_, err := mails.CreateMailboxes(h.owner, &hostingv1.CreateMailboxesRequest{ProjectId: p, Mailboxes: []*hostingv1.NewMailbox{{Address: "bert@b" + p[:8] + ".example"}}})
			return err
		}},
		{"AddSshKey", kindSSH, func(p string) error {
			_, err := keys.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: p, Name: "laptop", PublicKey: newSSHKey(t)})
			return err
		}},
		{"OpenTerminal", kindSSH, func(p string) error {
			ctx, cancel := context.WithTimeout(h.owner, 200*time.Millisecond)
			defer cancel()
			err := terms.open(ctx, &hostingv1.OpenTerminalRequest{ProjectId: p, Cols: 80, Rows: 24}, func(*hostingv1.OpenTerminalResponse) error { return nil })
			if connect.CodeOf(err) == connect.CodeFailedPrecondition && strings.Contains(err.Error(), "not connected") {
				return nil // the server of this test has no agent
			}
			return err
		}},
	}
	free := map[string]string{
		"CreateAccount":      "a project itself",
		"CreateProject":      "a project itself, in one of its customer's places",
		"CreateDatabaseUser": "belongs to databases, and is no use without",
		"AddPathRoute":       "a part of a site",
		"AddRecord":          "a part of a zone",
		"CreateDownload":     "a file on its way",
		"OpenDatabaseTool":   "a way into databases that are there",
		"OpenMailbox":        "a way into a mailbox that is there",
		"OpenLockedSite":     "a way into a site that is there",
		"UpgradeCatalogApp":  "an app that is there, in a newer version",
		"AddCopy":            "a name server elsewhere, which is the host's",
		"AddMailPassword":    "a part of a mailbox",
		"CreateFtpAccount":   "a way to files that are there; fifty for each project, whatever its plan",
	}
	var known []string
	for _, c := range calls {
		known = append(known, c.method)
	}
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			for j := range fd.Services().Get(i).Methods().Len() {
				m := fd.Services().Get(i).Methods().Get(j)
				name := string(m.Name())
				makes := slices.ContainsFunc([]string{"Create", "Add", "Install", "Open", "Upgrade", "Copy", "Clone", "Import"}, func(verb string) bool { return strings.HasPrefix(name, verb) })
				if fd.Package() == "innkeeper.hosting.v1" && makes && !slices.Contains(known, name) && free[name] == "" {
					t.Errorf("%s makes something: what of a project's plan does it take?", m.FullName())
				}
			}
		}
		return true
	})

	nothing := []*planv1.Limit{
		most(kindSites, 1), most(kindDomains, 0), most(kindDatabases, 0), most(kindApps, 0), most(kindJobs, 0), most(kindContainers, 0), most(kindSSH, 0), most(kindMailboxes, 0),
	}
	full := h.withPlan("full", h.plan("Nothing", nothing...).GetId())
	room := h.withPlan("room", h.plan("Anything").GetId())
	for _, p := range []string{full, room} {
		must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: p, Name: "there"}))
	}
	for _, c := range calls {
		n := uint64(0)
		if c.kind == kindSites {
			n = 1
		}
		reached(t, c.method+" in a full project", c.call(full), c.kind, n)
		if err := c.call(room); err != nil {
			t.Errorf("%s in a project with room: %v", c.method, err)
		}
	}
	var made int
	if err := h.st.Pool().QueryRow(bg, `SELECT (SELECT count(*) FROM sites WHERE account_id = $1) + (SELECT count(*) FROM databases WHERE account_id = $1) +
		(SELECT count(*) FROM processes WHERE account_id = $1) + (SELECT count(*) FROM container_apps WHERE account_id = $1) + (SELECT count(*) FROM ssh_keys WHERE account_id = $1)`, full).Scan(&made); err != nil || made != 1 {
		t.Errorf("the full project has %d things, want its one site; %v", made, err)
	}
}

func TestLaravelTakesItsPlaces(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	h.withCatalog()
	cat := catalogHandler{h.svc}
	p := h.withPlan("lara", h.plan("No jobs", most(kindJobs, 0), most(kindApps, 1)).GetId())
	install := func(l *hostingv1.LaravelSettings) error {
		_, err := cat.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{ProjectId: p, CatalogAppId: "laravel", Name: "app", Domain: "lara.example", Laravel: l})
		return err
	}
	reached(t, "Laravel with a scheduler", install(&hostingv1.LaravelSettings{QueueWorker: true, Scheduler: true}), kindJobs, 0)
	if err := install(&hostingv1.LaravelSettings{QueueWorker: true}); err != nil {
		t.Errorf("Laravel with a queue worker: %v", err)
	}
}

func TestSSHOfAPlan(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web").String()
	p := h.svc.plans
	with, without := h.plan("With"), h.plan("Without", most(kindSSH, 0))
	project := h.withPlan("shop", with.GetId())
	must[*hostingv1.AddSshKeyResponse](h)(sshKeyHandler{h.svc}.AddSshKey(h.owner, &hostingv1.AddSshKeyRequest{ProjectId: project, Name: "laptop", PublicKey: newSSHKey(t)}))
	h.sync()
	for _, tc := range []struct {
		plan *planv1.Plan
		keys int
	}{{with, 1}, {without, 0}, {with, 1}} {
		if _, err := p.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: project, PlanId: tc.plan.GetId()}); err != nil {
			t.Fatal(err)
		}
		h.sync()
		if _, spec := h.object(node, project); len(spec.GetSshKeys()) != tc.keys {
			t.Errorf("with the plan %s, the server has %d keys, want %d", tc.plan.GetName(), len(spec.GetSshKeys()), tc.keys)
		}
	}
}

func TestNewDomainsAnHour(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	project := h.withPlan("shop", h.plan("Any").GetId())
	sites := siteHandler{h.svc}
	customer := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, Name: "Anna"})
	site := must[*hostingv1.CreateSiteResponse](h)(sites.CreateSite(customer, &hostingv1.CreateSiteRequest{ProjectId: project, Name: "site", Domain: "d0.example"})).GetSite().GetId()
	add := func(ctx context.Context, n int) error {
		_, err := sites.AddDomain(ctx, &hostingv1.AddDomainRequest{SiteId: site, Domain: fmt.Sprintf("d%d.example", n)})
		return err
	}
	for n := 1; n < 20; n++ {
		if err := add(customer, n); err != nil {
			t.Fatalf("domain %d: %v", n, err)
		}
		h.now = h.now.Add(time.Minute)
	}
	// Removing some makes no room: each had its certificate.
	must[*hostingv1.RemoveDomainResponse](h)(sites.RemoveDomain(customer, &hostingv1.RemoveDomainRequest{SiteId: site, Domain: "d5.example"}))
	if err := add(customer, 20); connect.CodeOf(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "within an hour") {
		t.Errorf("the 21st domain within an hour: %v", err)
	}
	if err := add(h.owner, 21); err != nil {
		t.Errorf("a domain that the staff adds: %v", err)
	}
	h.now = h.now.Add(42 * time.Minute)
	if err := add(customer, 22); err != nil {
		t.Errorf("a domain an hour later: %v", err)
	}
}

func TestFairShare(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "web").String()
	p := h.svc.plans
	limits := func(project string) *agentv1.AccountLimits {
		t.Helper()
		h.sync()
		_, spec := h.object(node, project)
		return spec.GetLimits()
	}
	// A plan that says nothing of mail does not let projects send any by
	// themselves, and new connections are limited with every plan.
	quiet, open := h.plan("Quiet"), h.plan("Open",
		&planv1.Limit{Kind: kindMail}, most(kindDiskSpeed, 50e6), most(kindDiskOps, 1000), most(kindNetwork, 100e6), most(kindPHP, 10))
	project := h.withPlan("shop", quiet.GetId())
	if l := limits(project); !l.GetNoDirectMail() || !l.GetFewNewConnections() || l.GetDiskBytesPerSecond() != 0 || l.GetPhpRequests() != 0 {
		t.Errorf("with a plan that says little: %v", l)
	}
	if _, err := p.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: project, PlanId: open.GetId(), Limits: []*planv1.Limit{most(kindNetwork, 5e6)}}); err != nil {
		t.Fatal(err)
	}
	if l := limits(project); l.GetNoDirectMail() || !l.GetFewNewConnections() || l.GetDiskBytesPerSecond() != 50e6 || l.GetDiskOperationsPerSecond() != 1000 ||
		l.GetNetworkBitsPerSecond() != 5e6 || l.GetPhpRequests() != 10 {
		t.Errorf("with a plan that says all: %v", l)
	}
	// Without a plan it is as its own limits say, and free otherwise.
	if _, err := p.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: project, Limits: basic(most(kindDiskSpeed, 9e6))}); err != nil {
		t.Fatal(err)
	}
	if l := limits(project); l.GetNoDirectMail() || l.GetFewNewConnections() || l.GetDiskBytesPerSecond() != 9e6 || l.GetNetworkBitsPerSecond() != 0 {
		t.Errorf("without a plan: %v", l)
	}
}

// TestNewCustomersSendLess: whatever the plan says, and until they are not new any more
// (ADR-0052, decision 10).
func TestNewCustomersSendLess(t *testing.T) {
	h := newHarness(t)
	node := h.addNode("main", time.Second, "control", "web", "mail-mx", "mail-store", "mail-out").String()
	mailer := h.withMail()
	open := h.plan("Open", &planv1.Limit{Kind: kindMail}, most(kindRecipients, 500))
	project := h.withPlan("shop", open.GetId())
	anna := h.customer("Anna")
	if _, err := h.st.Pool().Exec(bg, "UPDATE hosting_accounts SET customer_id = $1 WHERE id = $2", anna, project); err != nil {
		t.Fatal(err)
	}
	if _, err := mailer.AddMailDomain(h.owner, &hostingv1.AddMailDomainRequest{ProjectId: project, Name: "example.com"}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	set := func(until *time.Time) {
		t.Helper()
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
			if err := q.SetCustomerNew(bg, db.SetCustomerNewParams{ID: uuid.MustParse(anna), Until: until}); err != nil {
				return err
			}
			if err := plans.Apply(bg, q, uuid.MustParse(project), time.Now()); err != nil {
				return err
			}
			return h.svc.ProjectChanged(bg, tx, uuid.MustParse(project))
		}); err != nil {
			t.Fatal(err)
		}
		h.sync()
	}
	mail := func() *agentv1.MailProject {
		t.Helper()
		spec, err := h.svc.mailServerSpec(bg, h.st.Queries(), uuid.MustParse(node))
		if err != nil || len(spec.GetMailServer().GetProjects()) != 1 {
			t.Fatalf("%v, %v", spec, err)
		}
		return spec.GetMailServer().GetProjects()[0]
	}
	check := func(what string, closely bool, hourly, together uint32, page string) {
		t.Helper()
		_, spec := h.object(node, project)
		if spec.GetClosely() != closely || spec.GetLimits().GetNoDirectMail() != closely {
			t.Errorf("%s: %v", what, spec)
		}
		if m := mail(); m.GetRecipientsAnHour() != hourly || m.GetTogetherAnHour() != together {
			t.Errorf("%s: %v", what, m)
		}
		l, texts := h.limits(project)
		if texts[kindRecipients] != page || (l.GetNewUntil() != nil) != closely || closely && !l.GetNewUntil().AsTime().Equal(until) {
			t.Errorf("%s: the page says %q, new until %v", what, texts[kindRecipients], l.GetNewUntil())
		}
	}
	h.sync()
	check("one whom the host knows", false, 500, 0, "500")
	set(&until)
	check("a new one", true, 100, 100, "100")
	l, _ := h.limits(project)
	for _, l := range l.GetLimits() {
		want := l.GetKind() == kindRecipients || l.GetKind() == kindMail
		if l.GetLess() != want || l.GetKind() == kindRecipients && l.GetLater() != 500 || l.GetKind() == kindMail && l.Later != nil {
			t.Errorf("what is less: %v", l)
		}
	}
	set(nil)
	check("known again", false, 500, 0, "500")

	// A plan with less stays as it is.
	less := h.plan("Less", most(kindRecipients, 20))
	if _, err := h.svc.plans.SetProjectLimits(h.owner, &planv1.SetProjectLimitsRequest{ProjectId: project, PlanId: less.GetId()}); err != nil {
		t.Fatal(err)
	}
	set(&until)
	if m := mail(); m.GetRecipientsAnHour() != 20 || m.GetTogetherAnHour() != 20 {
		t.Errorf("a small plan: %v", m)
	}
}

// TestLimitsReached: what a project's page and the staff's list say of its limits.
func TestLimitsReached(t *testing.T) {
	h := newHarness(t)
	h.now = time.Date(2026, 12, 10, 12, 30, 20, 0, time.UTC)
	h.addNode("main", time.Second, "web")
	shop, blog := h.withPlan("shop", h.plan("Small").GetId()), h.withPlan("blog", h.plan("Other").GetId())
	site := must[*hostingv1.CreateSiteResponse](h)(siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: shop, Name: "one"})).GetSite().GetId()
	sample := func(minutes int, before time.Duration, slowed time.Duration, ended, refused, visitors, connections int, sent int64) {
		t.Helper()
		at := h.now.Add(-before).Truncate(time.Duration(minutes) * time.Minute)
		if _, err := h.st.Pool().Exec(bg, `INSERT INTO project_samples (account_id, minutes, at, seconds, cpu, memory, processes, disk_read, disk_written,
				slowed, programs_ended, programs_refused, visitors_refused, connections_full, connections_refused, network_sent)
			VALUES ($1, $2, $3, $4, $5, 5000, 7, 0, 0, $6, $7, $8, $9, $6, $10, $11)`,
			shop, minutes, at, minutes*60, minutes*60*500, slowed.Milliseconds(), ended, refused, visitors, connections, sent); err != nil {
			t.Fatal(err)
		}
		if _, err := h.st.Pool().Exec(bg, `INSERT INTO site_samples (site_id, minutes, at, seconds, answered, redirected, refused, failed, sent, time1, time2, time3, time4, time5, time6, time7, time8)
			VALUES ($1, $2, $3, $4, 0, 0, 0, 0, $5, 0, 0, 0, 0, 0, 0, 0, 0)`, site, minutes, at, minutes*60, sent*10); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	sample(1, time.Minute, 30*time.Second, 0, 0, 0, 0, 1)
	sample(1, 40*time.Minute, 0, 1, 0, 0, 0, 2)
	sample(60, 40*time.Minute, time.Hour, 99, 99, 99, 99, 99) // this hour is made of its minutes
	sample(60, 3*time.Hour, 4*time.Minute, 0, 0, 0, 0, 4)
	sample(60, 2*day, time.Minute, 0, 5, 6, 8, 8)
	sample(60, 8*day, time.Hour, 50, 50, 50, 50, 16)
	sample(60, 11*day, time.Hour, 50, 50, 50, 50, 32) // last month

	l, text := h.limits(shop)
	r := l.GetReached()
	if r.GetSlowed().AsDuration() != 5*time.Minute+30*time.Second || r.GetProgramsEnded() != 1 || r.GetProgramsRefused() != 5 || r.GetVisitorsRefused() != 6 ||
		r.GetConnectionsFull().AsDuration() != 5*time.Minute+30*time.Second || r.GetConnectionsRefused() != 8 {
		t.Errorf("reached %v", r)
	}
	if m := l.GetMonth(); m.GetProgramsBytes() != 31 || m.GetSitesBytes() != 310 || m.GetSince().AsTime().Format(time.DateOnly) != "2026-12-01" {
		t.Errorf("the month's traffic %v", m)
	}
	if text[kindCPU] != "50 of 100" || text[kindMemory] != "5000 of 1073741824" || text[kindProcesses] != "7 of 100" {
		t.Errorf("in use: %v", text)
	}
	if l, text := h.limits(blog); text[kindCPU] != "100" || l.GetReached().GetVisitorsRefused() != 0 || l.GetMonth().GetSitesBytes() != 0 {
		t.Errorf("a project that did nothing: %v, %v", l, text)
	}

	list, err := h.h.ListAccounts(h.owner, &hostingv1.ListAccountsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list.GetAccounts() {
		var want []planv1.LimitKind
		if a.GetName() == "shop" {
			// Slowed down for less than ten minutes is not worth a word.
			want = []planv1.LimitKind{kindMemory}
		}
		if !slices.Equal(a.GetReached(), want) {
			t.Errorf("%s reached %v, want %v", a.GetName(), a.GetReached(), want)
		}
	}
	sample(60, 5*time.Hour, 20*time.Minute, 0, 1, 1, 1, 0)
	if list, err = h.h.ListAccounts(h.owner, &hostingv1.ListAccountsRequest{}); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.GetAccounts(), func(a *hostingv1.Account) bool { return a.GetName() == "shop" })
	if got := list.GetAccounts()[i].GetReached(); len(got) != 5 {
		t.Errorf("reached %v, want all five", got)
	}
}
