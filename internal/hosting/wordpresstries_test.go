// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// triesTest is a shop whose server a test plays.
type triesTest struct {
	*harness
	wp      wordPressHandler
	project string
	shop    *hostingv1.Site
	// jobs are what the server says of the last job of a site, and started the jobs that it was asked for.
	jobs    map[string]*agentv1.WordPressJob
	started []*agentv1.StartWordPressJobRequest
	has     *agentv1.ReadWordPressResponse
	// refuses has the server say no to new jobs, and away says that it is not connected.
	refuses string
	away    bool
}

func newTriesTest(t *testing.T) *triesTest {
	t.Helper()
	h := &triesTest{harness: newHarness(t), jobs: map[string]*agentv1.WordPressJob{}}
	h.withCatalog()
	h.wp = wordPressHandler{h.svc}
	h.addNode("main", time.Second, "web")
	if err := h.st.Queries().SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	h.project = h.mustCreate("alice", "").GetId()
	made, err := siteHandler{h.svc}.CreateSite(h.owner, &hostingv1.CreateSiteRequest{ProjectId: h.project, Name: "shop", Domain: "shop.example", Kind: hostingv1.SiteKind_SITE_KIND_PHP})
	if err != nil {
		t.Fatal(err)
	}
	h.shop = made.GetSite()
	h.sync()
	h.svc.ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if h.away {
			return nil, nodes.ErrOffline
		}
		switch r := req.GetBody().(type) {
		case *agentv1.AgentRequest_ReadWordpressJob:
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadWordpressJob{ReadWordpressJob: &agentv1.ReadWordPressJobResponse{Job: h.jobs[r.ReadWordpressJob.GetSite()]}}}, nil
		case *agentv1.AgentRequest_StartWordpressJob:
			if h.refuses != "" {
				return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_INVALID, Message: h.refuses}}}, nil
			}
			h.started = append(h.started, r.StartWordpressJob)
			kind := "update"
			if r.StartWordpressJob.GetTry() != nil {
				kind = "try"
			}
			h.jobs[r.StartWordpressJob.GetSite()] = &agentv1.WordPressJob{Kind: kind, State: agentv1.WordPressJob_STATE_RUNNING, StartedAt: timestamppb.New(h.now), Message: "Looking at the pages that matter."}
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartWordpressJob{StartWordpressJob: &agentv1.StartWordPressJobResponse{}}}, nil
		case *agentv1.AgentRequest_ReadWordpress:
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadWordpress{ReadWordpress: h.has}}, nil
		}
		return nil, errors.New("asked for something else")
	}
	return h
}

func (h *triesTest) try(plugins ...string) error {
	_, err := h.wp.TryWordPressUpdates(h.owner, &hostingv1.TryWordPressUpdatesRequest{SiteId: h.shop.GetId(), Core: true, Plugins: plugins, Translations: true})
	return err
}

func (h *triesTest) on() {
	h.t.Helper()
	h.now = h.now.Add(3 * time.Second)
	if _, err := h.svc.tryOn(bg); err != nil {
		h.t.Fatal(err)
	}
	h.sync()
}

func (h *triesTest) last() *hostingv1.WordPressTry {
	h.t.Helper()
	r, err := h.wp.ReadWordPressTry(h.owner, &hostingv1.ReadWordPressTryRequest{SiteId: h.shop.GetId()})
	if err != nil {
		h.t.Fatal(err)
	}
	return r.GetLast()
}

// copied has the server say that the copy is there.
func (h *triesTest) copied() {
	h.t.Helper()
	ids := h.installationIDs()
	if err := h.st.TxPgx(bg, func(tx pgx.Tx, q *db.Queries) error {
		return h.svc.installationFinished(bg, tx, q, ids[len(ids)-1], h.now)
	}); err != nil {
		h.t.Fatal(err)
	}
}

// ends has the server say what came of a job.
func (h *triesTest) ends(site string, state agentv1.WordPressJob_State, message string, updates ...*agentv1.WordPressTriedUpdate) {
	j := h.jobs[site]
	j.State, j.Message = state, message
	if len(updates) > 0 {
		j.Tried = &agentv1.WordPressTried{Updates: updates, Pages: []*agentv1.WordPressTriedPage{
			{Path: "/", Title: "Home", MsBefore: 200, MsAfter: 180},
			{Path: "/checkout/", Title: "Checkout", Kind: "pay", MsBefore: 300},
			{Path: "/wp-admin/", Title: "Dashboard", Kind: "inside"},
			{Path: "/old/", Title: "Old", FailedBefore: true},
			{Path: "/contact/", Title: "Contact", MsBefore: 150},
		}}
	}
}

func good(kind, name, title, to string) *agentv1.WordPressTriedUpdate {
	return &agentv1.WordPressTriedUpdate{Kind: kind, Name: name, Title: title, From: "1", To: to, State: "good"}
}

func worse(name, title, to string) *agentv1.WordPressTriedUpdate {
	u := good("plugin", name, title, to)
	u.State, u.Worse = "worse", []*agentv1.WordPressWorsePage{{Path: "/checkout/", Title: "Checkout", Faults: []*agentv1.WordPressFault{{What: "fails", Was: 200, Is: 500}}}}
	return u
}

func (h *triesTest) count(sql string) (n int) {
	h.t.Helper()
	if err := h.st.Pool().QueryRow(bg, sql).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// hidden fails the test if anybody can meet the copy.
func (h *triesTest) hidden() {
	h.t.Helper()
	sites, err := siteHandler{h.svc}.ListSites(h.owner, &hostingv1.ListSitesRequest{ProjectId: h.project})
	if err != nil || len(sites.GetSites()) != 1 || len(sites.GetRemoved()) != 0 {
		h.t.Errorf("the sites: %v, %v", sites, err)
	}
	dbs, err := (databaseHandler{h.svc}).ListDatabases(h.owner, &hostingv1.ListDatabasesRequest{ProjectId: h.project})
	if err != nil || len(dbs.GetDatabases()) != 0 || len(dbs.GetUsers()) != 0 {
		h.t.Errorf("the databases: %v, %v", dbs, err)
	}
}

// TestTryUpdates takes updates from the copy to the site: two are good, and one breaks the checkout.
func TestTryUpdates(t *testing.T) {
	h := newTriesTest(t)
	if r, err := h.wp.ReadWordPressTry(h.owner, &hostingv1.ReadWordPressTryRequest{SiteId: h.shop.GetId()}); err != nil || r.GetLast() != nil || r.GetCare().GetAtNight() {
		t.Errorf("before: %v, %v", r, err)
	}
	if _, err := h.wp.SetWordPressCare(h.owner, &hostingv1.SetWordPressCareRequest{SiteId: h.shop.GetId(), Care: &hostingv1.WordPressCare{Pages: []string{" /offers/ ", "", "/offers/"}}}); err != nil {
		t.Fatal(err)
	}
	// The plan has room for the site alone.
	h.exec(`INSERT INTO project_limits (account_id, kind, most) VALUES ($1, 'sites', 1), ($1, 'databases', 1) ON CONFLICT (account_id, kind) DO UPDATE SET most = 1`, h.project)
	if err := h.try("woocommerce", "forms"); err != nil {
		t.Fatal(err)
	}
	if got := codeOf(h.try("forms")); got != connect.CodeFailedPrecondition {
		t.Errorf("a second one at once: %v", got)
	}
	h.sync()
	h.hidden()
	if _, has := h.limits(h.project); has[planv1.LimitKind_LIMIT_KIND_SITES] != "1 of 1 own" || !strings.HasPrefix(has[planv1.LimitKind_LIMIT_KIND_DATABASES], "0 of 1") {
		t.Errorf("the plan counts %v", has)
	}
	if p := h.last(); p.GetState() != hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_COPYING || p.GetAskedBy() == "" || p.GetAtNight() || p.GetEndedAt() != nil {
		t.Errorf("begun: %v", p)
	}
	if d := h.auditDetails(audit.ActionWordPressTried, "site"); d["core"] != "yes" || d["plugins"] != "woocommerce, forms" || d["name"] != "shop" {
		t.Errorf("audit %v", d)
	}
	if d := h.auditDetails(audit.ActionSiteCreated, "site"); d["trying"] != "yes" {
		t.Errorf("the copy's audit %v", d)
	}
	h.on()
	if len(h.started) != 0 {
		t.Fatal("it is tried before the copy is there")
	}

	// The server needs a moment to know that the copy is there.
	h.copied()
	h.refuses = "updates are tried in a copy only, once that is there"
	h.on()
	if p := h.last(); p.GetState() != hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_COPYING {
		t.Errorf("refused once: %v", p)
	}
	h.refuses = ""
	h.on()
	if len(h.started) != 1 || h.started[0].GetSite() != "shop-try" || h.started[0].GetAccount() != "alice" {
		t.Fatalf("started %v", h.started)
	}
	if r := h.started[0].GetTry(); !r.GetUpdate().GetCore() || r.GetUpdate().GetTranslations() || !slices.Equal(r.GetUpdate().GetPlugins(), []string{"woocommerce", "forms"}) || !slices.Equal(r.GetPaths(), []string{"/offers/"}) {
		t.Errorf("to try: %v", r)
	}
	h.on()
	if p := h.last(); p.GetState() != hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_TRYING || p.GetMessage() != "Looking at the pages that matter." {
		t.Errorf("trying: %v", p)
	}
	h.away = true // for a while
	h.on()
	h.away = false

	h.ends("shop-try", agentv1.WordPressJob_STATE_SUCCEEDED, "", good("core", "", "WordPress", "7.2"), worse("woocommerce", "WooCommerce", "11.4"), good("plugin", "forms", "Forms", "6.5"))
	h.on()
	if len(h.started) != 2 || h.started[1].GetSite() != "shop" {
		t.Fatalf("started %v", h.started)
	}
	u := h.started[1].GetUpdate()
	if !u.GetCore() || !u.GetTranslations() || !slices.Equal(u.GetPlugins(), []string{"forms"}) || !slices.Equal(u.GetPages(), []string{"/", "/contact/"}) ||
		len(u.GetTried()) != 2 || u.GetTried()[0].GetKind() != "core" || u.GetTried()[0].GetVersion() != "7.2" || u.GetTried()[1].GetName() != "forms" || u.GetTried()[1].GetVersion() != "6.5" {
		t.Errorf("the site gets %v", u)
	}
	if n := h.count(`SELECT count(*) FROM sites WHERE for_trying AND removed_at IS NULL`); n != 0 {
		t.Error("the copy is still there, and takes the room that the site needs to be kept")
	}
	if d := h.auditDetails(audit.ActionWordPressUpdated, "site"); d["plugins"] != "forms" || d["tried"] != "yes" {
		t.Errorf("audit %v", d)
	}
	if _, err := h.wp.StopWordPressTry(h.owner, &hostingv1.StopWordPressTryRequest{SiteId: h.shop.GetId()}); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "by now") {
		t.Errorf("stopping it too late: %v", err)
	}
	h.on()
	h.ends("shop", agentv1.WordPressJob_STATE_SUCCEEDED, "")
	h.on()
	p := h.last()
	if p.GetState() != hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_ENDED || p.GetOutcome() != hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_UPDATED || p.GetEndedAt() == nil || len(p.GetUpdates()) != 3 || len(p.GetPages()) != 5 {
		t.Fatalf("ended: %v", p)
	}
	if w := p.GetUpdates()[1]; w.GetState() != hostingv1.WordPressTriedState_WORD_PRESS_TRIED_STATE_WORSE || w.GetTo() != "11.4" || w.GetWorse()[0].GetTitle() != "Checkout" ||
		w.GetWorse()[0].GetFaults()[0].GetKind() != hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_FAILS || w.GetWorse()[0].GetFaults()[0].GetIs() != 500 {
		t.Errorf("what was worse: %v", w)
	}
	h.hidden()
	if n := h.count(`SELECT count(*) FROM databases WHERE removed_at IS NULL`); n != 0 {
		t.Errorf("%d databases are left", n)
	}
	// What is over is not told again, and another one can begin.
	h.on()
	if err := h.try("woocommerce"); err != nil {
		t.Error(err)
	}
}

// TestTryEnds is how a try ends otherwise.
func TestTryEnds(t *testing.T) {
	const (
		held    = hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_HELD
		failed  = hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_FAILED
		stopped = hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_STOPPED
		back    = hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_PUT_BACK
	)
	trying := func(h *triesTest) { h.copied(); h.on() }
	for name, tc := range map[string]struct {
		does    func(h *triesTest)
		want    hostingv1.WordPressTryOutcome
		message string
		jobs    int
	}{
		"all is worse": {func(h *triesTest) {
			trying(h)
			h.ends("shop-try", agentv1.WordPressJob_STATE_SUCCEEDED, "", worse("woocommerce", "WooCommerce", "11.4"))
		}, held, "", 1},
		"nothing could be made": {func(h *triesTest) {
			trying(h)
			u := good("plugin", "woocommerce", "WooCommerce", "11.4")
			u.State, u.Problem = "failed", "There is not enough room for a copy: it takes 900 MiB, and 100 MiB are free."
			h.ends("shop-try", agentv1.WordPressJob_STATE_SUCCEEDED, "", u)
		}, failed, "not enough room", 1},
		"the site was broken before": {func(h *triesTest) {
			trying(h)
			h.ends("shop-try", agentv1.WordPressJob_STATE_FAILED, "None of the site's pages works, so nobody can say whether an update makes it worse.")
		}, failed, "None of the site's pages works", 1},
		"the live site goes back": {func(h *triesTest) {
			trying(h)
			h.ends("shop-try", agentv1.WordPressJob_STATE_SUCCEEDED, "", good("plugin", "woocommerce", "WooCommerce", "11.4"))
			h.on()
			h.ends("shop", agentv1.WordPressJob_STATE_PUT_BACK, "The page /contact/ answered 500 Internal Server Error.")
		}, back, "/contact/", 2},
		"the server forgot": {func(h *triesTest) { trying(h); delete(h.jobs, "shop-try") }, failed, "does not know of it", 1},
		"the server is away for long": {func(h *triesTest) {
			trying(h)
			h.away = true
			h.on()
			h.now = h.now.Add(tryingMost)
		}, failed, "not connected", 1},
		"the server never takes it": {func(h *triesTest) {
			h.refuses = "the site has no WordPress"
			trying(h)
			h.now = h.now.Add(offlineMost)
		}, failed, "The site has no WordPress.", 0},
		"the copy cannot be made": {func(h *triesTest) {
			h.exec(`UPDATE node_objects o SET state = 'failed', message = 'There is no room.', observed_generation = i.generation FROM app_installations i WHERE o.object_id = i.id`)
		}, failed, "There is no room.", 0},
		"somebody stops it": {func(h *triesTest) {
			trying(h)
			if _, err := h.wp.StopWordPressTry(h.owner, &hostingv1.StopWordPressTryRequest{SiteId: h.shop.GetId()}); err != nil {
				h.t.Fatal(err)
			}
		}, stopped, "", 1},
		"somebody removes the site": {func(h *triesTest) {
			trying(h)
			if _, err := (siteHandler{h.svc}).RemoveSite(h.owner, &hostingv1.RemoveSiteRequest{Id: h.shop.GetId()}); err != nil {
				h.t.Fatal(err)
			}
		}, stopped, "", 1},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTriesTest(t)
			if err := h.try("woocommerce"); err != nil {
				t.Fatal(err)
			}
			h.sync()
			tc.does(h)
			h.on()
			last, err := h.st.Queries().LastWordPressTry(bg, uuid.MustParse(h.shop.GetId()))
			if err != nil {
				t.Fatal(err)
			}
			if p := tryMessage(last); p.GetOutcome() != tc.want || !strings.Contains(p.GetMessage(), tc.message) || tc.message == "" && p.GetMessage() != "" {
				t.Errorf("%v", p)
			}
			if len(h.started) != tc.jobs {
				t.Errorf("%d jobs", len(h.started))
			}
			if n := h.count(`SELECT count(*) FROM sites WHERE for_trying AND removed_at IS NULL`) + h.count(`SELECT count(*) FROM databases WHERE removed_at IS NULL`); n != 0 {
				t.Errorf("%d things of the copy are left", n)
			}
		})
	}
}

// TestTryRefusals is what cannot be tried.
func TestTryRefusals(t *testing.T) {
	h := newTriesTest(t)
	if _, err := h.wp.TryWordPressUpdates(h.owner, &hostingv1.TryWordPressUpdatesRequest{SiteId: h.shop.GetId(), Translations: true}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("translations alone: %v", err)
	}
	if _, err := h.wp.StopWordPressTry(h.owner, &hostingv1.StopWordPressTryRequest{SiteId: h.shop.GetId()}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("stopping nothing: %v", err)
	}
	for _, page := range []string{"offers", "https://evil.example/", "/a b", "/a\nb", "/<script>"} {
		if _, err := h.wp.SetWordPressCare(h.owner, &hostingv1.SetWordPressCareRequest{SiteId: h.shop.GetId(), Care: &hostingv1.WordPressCare{Pages: []string{page}}}); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("the page %q: %v", page, err)
		}
	}
	c, err := h.wp.CopyWordPress(h.owner, &hostingv1.CopyWordPressRequest{SiteId: h.shop.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.wp.TryWordPressUpdates(h.owner, &hostingv1.TryWordPressUpdatesRequest{SiteId: c.GetSite().GetId(), Core: true}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("in a copy: %v", err)
	}
	if _, err := h.wp.SetWordPressCare(h.owner, &hostingv1.SetWordPressCareRequest{SiteId: c.GetSite().GetId(), Care: &hostingv1.WordPressCare{AtNight: true}}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a copy at night: %v", err)
	}
}

// TestTryAtNight has updates tried while everybody sleeps, and told in the morning.
func TestTryAtNight(t *testing.T) {
	h := newTriesTest(t)
	h.svc.cfg.Location, h.svc.cfg.PanelURL = time.UTC, "https://panel.example"
	var news []string
	h.svc.cfg.News = func(_ context.Context, _ pgx.Tx, _ *db.Queries, customer *uuid.UUID, subject, text string) (bool, error) {
		if customer != nil {
			t.Errorf("told the customer %v", customer)
		}
		news = append(news, subject+"\n"+text)
		return true, nil
	}
	at := func(hour int) { h.now = time.Date(h.now.Year(), h.now.Month(), h.now.Day(), hour, 30, 0, 0, time.UTC) }
	round := func() {
		t.Helper()
		for _, do := range []func(context.Context) error{h.svc.dropLeftCopies, h.svc.tryAtNight, h.svc.tellOfNight} {
			if err := do(bg); err != nil {
				t.Fatal(err)
			}
		}
		h.sync()
	}
	tries := func() int { return h.count(`SELECT count(*) FROM wordpress_tries`) }
	h.has = &agentv1.ReadWordPressResponse{Version: "7.2", Translations: true, Plugins: []*agentv1.WordPressExtension{{Name: "woocommerce", Version: "11.2", NewVersion: "11.4"}, {Name: "forms", Version: "6", NewVersion: "6.5"}, {Name: "seo", Version: "3"}}}
	at(2)
	h.now = h.now.AddDate(0, 0, 1)
	round()
	if tries() != 0 {
		t.Fatal("nobody has turned it on")
	}
	if _, err := h.wp.SetWordPressCare(h.owner, &hostingv1.SetWordPressCareRequest{SiteId: h.shop.GetId(), Care: &hostingv1.WordPressCare{AtNight: true}}); err != nil {
		t.Fatal(err)
	}
	at(12)
	round()
	if tries() != 0 {
		t.Fatal("it is noon")
	}
	at(2)
	round()
	round() // once in a night
	if tries() != 1 {
		t.Fatalf("%d tries", tries())
	}
	if p := h.last(); !p.GetAtNight() || p.GetAskedBy() != "" {
		t.Errorf("%v", p)
	}
	if n := h.auditCount(audit.ActionWordPressTried); n != 0 {
		t.Errorf("%d entries that somebody has tried something", n)
	}
	h.copied()
	h.on()
	if u := h.started[0].GetTry().GetUpdate(); u.GetCore() || !slices.Equal(u.GetPlugins(), []string{"woocommerce", "forms"}) {
		t.Errorf("tried %v", u)
	}
	h.ends("shop-try", agentv1.WordPressJob_STATE_SUCCEEDED, "", worse("woocommerce", "WooCommerce", "11.4"), good("plugin", "forms", "Forms", "6.5"))
	h.on()
	h.ends("shop", agentv1.WordPressJob_STATE_SUCCEEDED, "")
	h.on()
	round()
	if len(news) != 0 {
		t.Error("somebody is woken up")
	}
	at(6)
	round()
	round()
	if len(news) != 1 || !strings.HasPrefix(news[0], "WordPress updates last night: one site updated\n") || !strings.Contains(news[0], "shop (alice)\nUpdated: Forms 1 to 6.5\n") ||
		!strings.Contains(news[0], "Not made: WooCommerce 11.4. With it, the page Checkout answers with the error 500.\nhttps://panel.example/panel/projects/"+h.project+"/sites/shop\n") {
		t.Errorf("the news: %q", news)
	}

	// The next night, the version that made it worse is left alone, until there is another.
	h.now = h.now.AddDate(0, 0, 1)
	at(3)
	h.has.Plugins[1].NewVersion = ""
	round()
	if tries() != 1 {
		t.Error("the same version is tried again")
	}
	h.now = h.now.AddDate(0, 0, 1)
	h.has.Plugins[0].NewVersion = "11.4.1"
	round()
	if tries() != 2 {
		t.Error("the new version is not tried")
	}
	// A site whose own code does not run is left alone, and one whose server is away keeps nobody waiting.
	h.now = h.now.AddDate(0, 0, 1)
	if err := h.svc.endTry(bg, h.one(`SELECT id FROM wordpress_tries WHERE ended_at IS NULL`), tryStopped, "", uuid.Nil, netip.Addr{}); err != nil {
		t.Fatal(err)
	}
	h.has.Error = "PHP Fatal error"
	round()
	h.now = h.now.AddDate(0, 0, 1)
	h.away = true
	if err := h.svc.tryAtNight(bg); err == nil {
		t.Error("a server that is away is no error")
	}
	if err := h.svc.tryAtNight(bg); err != nil || tries() != 2 {
		t.Errorf("it is asked again at once: %v", err)
	}
}

// TestLeftCopies: a copy whose try has ended goes.
func TestLeftCopies(t *testing.T) {
	h := newTriesTest(t)
	if err := h.try("woocommerce"); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.dropLeftCopies(bg); err != nil || h.count(`SELECT count(*) FROM sites WHERE for_trying AND removed_at IS NULL`) != 1 {
		t.Fatalf("one that is being made is gone: %v", err)
	}
	h.exec(`UPDATE wordpress_tries SET state = 'ended', outcome = 'failed', ended_at = now()`)
	if err := h.svc.dropLeftCopies(bg); err != nil || h.count(`SELECT count(*) FROM sites WHERE for_trying AND removed_at IS NULL`) != 0 {
		t.Errorf("it stays: %v", err)
	}
}
