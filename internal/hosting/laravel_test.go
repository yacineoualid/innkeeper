// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// TestInstallLaravel installs Laravel into a new site. Once its server says
// that it is there, it gets its queue worker and its scheduler, once.
func TestInstallLaravel(t *testing.T) {
	h := newHarness(t)
	c := h.withCatalog()
	procs := processHandler{h.svc}
	node := h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	both := &hostingv1.LaravelSettings{QueueWorker: true, Scheduler: true}
	install := func(name string, l *hostingv1.LaravelSettings) (*hostingv1.Site, error) {
		res, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
			ProjectId: alice.GetId(), CatalogAppId: "laravel", Name: name, Domain: name + ".example", Laravel: l,
		})
		return res.GetSite(), err
	}
	list := func() []*hostingv1.Process {
		t.Helper()
		res, err := procs.ListProcesses(h.owner, &hostingv1.ListProcessesRequest{ProjectId: alice.GetId()})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetProcesses()
	}
	worker := func(name string) error {
		_, err := procs.CreateProcess(h.owner, &hostingv1.CreateProcessRequest{
			ProjectId: alice.GetId(), Name: name, Kind: hostingv1.ProcessKind_PROCESS_KIND_WORKER,
			Settings: &hostingv1.ProcessSettings{Command: "sleep 1", Runtime: node22()},
		})
		return err
	}
	finish := func(id uuid.UUID) {
		t.Helper()
		if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.installationFinished(bg, tx, q, id, h.now) }); err != nil {
			t.Fatal(err)
		}
		h.sync()
	}

	if _, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
		ProjectId: alice.GetId(), CatalogAppId: "laravel", Name: "shop", Domain: "shop.example", Wordpress: wordPress(),
	}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("WordPress's settings for Laravel: %v", err)
	}
	if _, err := c.InstallCatalogApp(h.owner, &hostingv1.InstallCatalogAppRequest{
		ProjectId: alice.GetId(), CatalogAppId: "wordpress", Name: "shop", Domain: "shop.example", Wordpress: wordPress(), Laravel: both,
	}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("Laravel's settings for WordPress: %v", err)
	}
	// A name that is taken by then is not taken twice.
	if err := worker("shop-queue"); err != nil {
		t.Fatal(err)
	}
	st, err := install("shop", both)
	if err != nil {
		t.Fatal(err)
	}
	if !st.GetLocked() || st.GetKind() != hostingv1.SiteKind_SITE_KIND_PHP || st.GetInstallation().GetAppName() != "Laravel" {
		t.Errorf("the site %v", st)
	}
	h.sync()
	id := h.installationIDs()[0]
	if _, spec := h.installationObject(node, id); spec.GetLaravel() == nil || spec.GetWordpress() != nil || spec.GetUrl() != "https://shop.example" || spec.GetDatabase() != "alice_shop" {
		t.Errorf("%v", spec)
	}
	if n := len(list()); n != 1 {
		t.Errorf("%d processes before the app is there", n)
	}
	finish(id)
	got := map[string]*hostingv1.Process{}
	for _, p := range list() {
		got[p.GetName()] = p
	}
	w, j := got["shop-queue-2"], got["shop-scheduler"]
	if len(got) != 3 || w == nil || j == nil {
		t.Fatalf("processes %v", got)
	}
	if w.GetKind() != hostingv1.ProcessKind_PROCESS_KIND_WORKER || w.GetSettings().GetCommand() != "php artisan queue:work --tries=3 --max-time=3600" ||
		w.GetSettings().GetFolder() != "sites/shop" || w.GetSettings().GetRuntime().GetKind() != hostingv1.RuntimeKind_RUNTIME_KIND_PHP ||
		w.GetSettings().GetRuntime().GetVersion() != st.GetPhpVersion() {
		t.Errorf("the worker %v", w)
	}
	if j.GetKind() != hostingv1.ProcessKind_PROCESS_KIND_SCHEDULED || j.GetSettings().GetSchedule() != "* * * * *" || j.GetSettings().GetTimeZone() != "UTC" ||
		j.GetSettings().GetCommand() != "php artisan schedule:run" {
		t.Errorf("the scheduler %v", j)
	}
	// As people would make them, by the same rules.
	for _, p := range []*hostingv1.Process{w, j} {
		if _, err := procs.UpdateProcess(h.owner, &hostingv1.UpdateProcessRequest{Id: p.GetId(), Settings: p.GetSettings()}); err != nil {
			t.Errorf("%s: its own settings are refused: %v", p.GetName(), err)
		}
	}
	if n := h.auditCount(audit.ActionProcessCreated); n != 3 {
		t.Errorf("%d audit events", n)
	}
	// The event again, and the server again, make no more; nor does the
	// removal of one.
	if _, err := procs.RemoveProcess(h.owner, &hostingv1.RemoveProcessRequest{Id: w.GetId()}); err != nil {
		t.Fatal(err)
	}
	finish(id)
	if err := h.svc.makeLaravelProcesses(bg, jobs.Event{Type: EventInstallationChanged, Subject: id.String()}); err != nil {
		t.Error(err)
	}
	if n := len(list()); n != 2 {
		t.Errorf("%d processes after it was said again", n)
	}

	// Only what was asked for, and nothing for a site that went meanwhile.
	for name, after := range map[string]func(st *hostingv1.Site){
		"plain": func(*hostingv1.Site) {},
		"gone": func(st *hostingv1.Site) {
			if _, err := (siteHandler{h.svc}).RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: st.GetId()}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		before := map[uuid.UUID]bool{}
		for _, id := range h.installationIDs() {
			before[id] = true
		}
		l := both
		if name == "plain" {
			l = nil
		}
		st, err := install(name, l)
		if err != nil {
			t.Fatal(err)
		}
		h.sync()
		for _, id := range h.installationIDs() {
			if before[id] {
				continue
			}
			if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error { return h.svc.installationFinished(bg, tx, q, id, h.now) }); err != nil {
				t.Fatal(err)
			}
		}
		after(st)
		h.sync()
		if n := len(list()); n != 2 {
			t.Errorf("%s: %d processes", name, n)
		}
	}

	// No room for them.
	for n := len(list()); n < process.MaxPerProject-1; n++ {
		if err := worker("w" + strings.Repeat("x", n)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := install("full", both); codeOf(err) != connect.CodeResourceExhausted || !strings.Contains(err.Error(), "without its queue worker") {
		t.Errorf("a full project: %v", err)
	}
	if _, err := install("full", &hostingv1.LaravelSettings{Scheduler: true}); err != nil {
		t.Errorf("room for one: %v", err)
	}
}

func TestFreeProcessName(t *testing.T) {
	h := newHarness(t)
	h.addNode("main", time.Second, "web")
	alice := uuid.MustParse(h.mustCreate("alice", "").GetId())
	for site, want := range map[string]string{
		"shop":                         "shop-scheduler",
		"24h":                          "site-24h-scheduler",
		strings.Repeat("a", 32):        strings.Repeat("a", 22) + "-scheduler",
		"a" + strings.Repeat("-a", 15): "a" + strings.Repeat("-a", 10) + "-scheduler",
	} {
		got, err := freeProcessName(bg, h.st.Queries(), alice, site, "-scheduler")
		if err != nil || got != want || process.CheckName(got) != nil {
			t.Errorf("%s: %q, %v", site, got, err)
		}
	}
}
