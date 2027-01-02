// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/runtimes"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/cage"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const wordPressTestUnit = "innkeeper-wordpress-alice-blog.service"

// wordPressTest is a server with the site blog of alice, which has
// WordPress.
type wordPressTest struct {
	*installTest
	*wordPress
	spec *agentv1.SiteSpec
	// says is what the site's code prints, or why it does not run.
	says    string
	saysErr error
	// ran is what ran in the cage.
	ran []cage.Service
	// pages is what the site answers for its home page, in turn; the last
	// one stays.
	pages []homePage
	// jobs is how the service's runs end, in turn, and made whether each
	// makes a copy.
	ends []agentv1.ProcessRun_State
	made bool
	// closedAt is whether the site was closed at each of them.
	closedAt []bool
	started  []cage.Service
}

func newWordPressTest(t *testing.T) *wordPressTest {
	t.Helper()
	h := &wordPressTest{installTest: newInstallTest(t), made: true, pages: []homePage{{Code: 200}}}
	h.wordPress = h.wordpress
	h.spec = &agentv1.SiteSpec{
		Account: "alice", Uid: 100000, Name: "blog", Kind: site.KindPHP, DocumentRoot: "/home/alice/sites/blog/public",
		Php:     &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 256, UploadMaxMib: 64, MaxExecutionSeconds: 60},
		Domains: []*agentv1.SiteDomain{{Name: "blog.example"}, {Name: "www.blog.example", RedirectTo: "blog.example"}, {Name: "blog-alice.203-0-113-10.sslip.io"}},
	}
	h.useDesired(func(kind string) []*agentv1.DesiredObject {
		switch kind {
		case site.Kind:
			if h.spec != nil {
				return []*agentv1.DesiredObject{{Kind: kind, Id: "s1", Spec: &agentv1.DesiredObject_Site{Site: h.spec}}}
			}
		case account.Kind:
			return []*agentv1.DesiredObject{{Kind: kind, Id: "a1", Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "alice", Uid: 100000}}}}
		}
		return nil
	})
	for _, f := range []string{"wp-load.php", "wp-includes/version.php"} {
		h.write(t, h.path("public", f), "<?php")
	}
	for _, f := range []string{runtimes.Bin("php-8.4") + "/php", runtimes.WPCLI} {
		h.write(t, filepath.Join(h.root, f), "")
	}
	h.settle, h.poll = time.Millisecond, time.Millisecond
	h.run = func(_ context.Context, uid uint32, s cage.Service) ([]byte, error) {
		if uid != 100000 {
			t.Errorf("ran as %d", uid)
		}
		h.ran = append(h.ran, s)
		return []byte("Welcome back!\n" + s.Env["WP_MARK"] + "\n" + h.says), h.saysErr // after what the project's profile prints
	}
	h.probe = func(_ context.Context, host string) homePage {
		if host != "blog.example" {
			t.Errorf("asked for %s", host)
		}
		page := h.pages[0]
		if len(h.pages) > 1 {
			h.pages = h.pages[1:]
		}
		return page
	}
	h.units.started = func(unit string) {
		if unit != wordPressTestUnit {
			t.Errorf("started %s", unit)
		}
		h.closedAt = append(h.closedAt, there(h.closed()))
		h.started = append(h.started, h.service())
		if env := h.started[len(h.started)-1].Env; h.made && env["WP_JOB"] != jobUndo {
			h.copy(t, time.Now())
		}
		end := agentv1.ProcessRun_STATE_SUCCEEDED
		if len(h.ends) > 0 {
			end, h.ends = h.ends[0], h.ends[1:]
		}
		run := jobRun{id: "last", state: end, started: time.Now(), ended: time.Now()}
		switch end {
		case agentv1.ProcessRun_STATE_FAILED:
			run.exit = new(int32(1))
		case agentv1.ProcessRun_STATE_UNSPECIFIED: // it was killed
			run.state = agentv1.ProcessRun_STATE_FAILED
		}
		h.units.runs = [][]jobRun{{run}}
		h.units.states[unit] = unitState{Active: "inactive"}
	}
	return h
}

func (h *wordPressTest) closed() string {
	return filepath.Join(h.root, webstack.ClosedFile("alice", "blog"))
}

// service is what the unit's file would run.
func (h *wordPressTest) service() cage.Service {
	f, err := os.Open(filepath.Join(h.root, wordPressDir, "alice-blog.json"))
	if err != nil {
		return cage.Service{}
	}
	defer func() { _ = f.Close() }()
	s, _ := cage.ReadService(f)
	return s
}

func (h *wordPressTest) copyFolder(site string) string {
	return filepath.Join(h.root, "home/alice", copiesFolder, site, "copy")
}

func (h *wordPressTest) copy(t *testing.T, at time.Time) {
	t.Helper()
	h.write(t, filepath.Join(h.copyFolder("blog"), "database.sql"), "")
	if err := os.Chtimes(h.copyFolder("blog"), at, at); err != nil {
		t.Fatal(err)
	}
}

func (h *wordPressTest) ask(t *testing.T, body any) *agentv1.AgentResponse {
	t.Helper()
	req := &agentv1.AgentRequest{}
	switch b := body.(type) {
	case *agentv1.ReadWordPressRequest:
		b.Account, b.Site = "alice", "blog"
		req.Body = &agentv1.AgentRequest_ReadWordpress{ReadWordpress: b}
	case *agentv1.SignInWordPressRequest:
		b.Account, b.Site = "alice", "blog"
		req.Body = &agentv1.AgentRequest_SignInWordpress{SignInWordpress: b}
	case *agentv1.StartWordPressJobRequest:
		b.Account, b.Site = "alice", "blog"
		req.Body = &agentv1.AgentRequest_StartWordpressJob{StartWordpressJob: b}
	case *agentv1.ReadWordPressJobRequest:
		b.Account, b.Site = "alice", "blog"
		req.Body = &agentv1.AgentRequest_ReadWordpressJob{ReadWordpressJob: b}
	}
	resp, ok := h.installations.answer(bg, req)
	if !ok {
		t.Fatalf("no answer to %v", req)
	}
	return resp
}

func updateAll() *agentv1.StartWordPressJobRequest {
	return &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{
		Core: true, Plugins: []string{"akismet", "hello-dolly"}, Translations: true,
	}}}
}

func undoLast() *agentv1.StartWordPressJobRequest {
	return &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Undo{Undo: &agentv1.WordPressUndo{}}}
}

// begin starts a job and takes it to its end.
func (h *wordPressTest) begin(t *testing.T, r *agentv1.StartWordPressJobRequest) *agentv1.ReadWordPressJobResponse {
	t.Helper()
	if e := h.ask(t, r).GetError(); e != nil {
		t.Fatalf("not started: %v", e)
	}
	return h.goOn(t)
}

func (h *wordPressTest) goOn(t *testing.T) *agentv1.ReadWordPressJobResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(bg, 10*time.Second)
	defer cancel()
	h.mu.Lock()
	st := h.job("alice-blog")
	h.mu.Unlock()
	h.drive(ctx, st)
	if ctx.Err() != nil {
		t.Fatal("the job does not end")
	}
	return h.ask(t, &agentv1.ReadWordPressJobRequest{}).GetReadWordpressJob()
}

func TestWordPressRead(t *testing.T) {
	h := newWordPressTest(t)
	h.says = `{"version":"7.1","new_version":"7.2","home":"https://blog.example","site_url":"https://blog.example/wp","error":"","translations":true,
		"plugins":[{"name":"akismet","title":"<b>Akismet</b>\n","version":"1","new_version":"2","active":true},{"name":"-x y","title":"","version":"1","new_version":"2","active":false}],
		"themes":[{"name":"twentytwenty","title":"Twenty\u202eTwenty\u0007","version":"3","new_version":"","active":true}],
		"administrators":[{"login":"ada","display_name":"Ada"},{"login":"a\u0000b","display_name":"No"}]}`
	got := h.ask(t, &agentv1.ReadWordPressRequest{Refresh: true}).GetReadWordpress()
	want := &agentv1.ReadWordPressResponse{
		Version: "7.1", NewVersion: "7.2", Home: "https://blog.example", SiteUrl: "https://blog.example/wp", Translations: true,
		Plugins: []*agentv1.WordPressExtension{
			{Name: "akismet", Title: "<b>Akismet</b>", Version: "1", NewVersion: "2", Active: true},
			{Name: "-x y", Title: "-x y", Version: "1"}, // a name that no command line gets
		},
		Themes:         []*agentv1.WordPressExtension{{Name: "twentytwenty", Title: "TwentyTwenty", Version: "3", Active: true}},
		Administrators: []*agentv1.WordPressAdministrator{{Login: "ada", DisplayName: "Ada"}},
	}
	if !proto.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	s := h.ran[0]
	if s.Folder != "/home/alice/sites/blog/public" || s.Env["WP_ROOT"] != s.Folder || s.Command != wordPressReader || s.Env["WP_REFRESH"] != "yes" || s.Env["WP_CLI"] != runtimes.WPCLI ||
		!strings.HasPrefix(s.Env["PATH"], "/opt/innkeeper/runtimes/php-8.4/bin:") {
		t.Errorf("ran %+v", s)
	}
}

func TestWordPressReadProblems(t *testing.T) {
	h := newWordPressTest(t)
	for what, f := range map[string]func(){
		"not JSON":  func() { h.says, h.saysErr = "PHP Warning: oh", nil },
		"no answer": func() { h.says, h.saysErr = "", errors.New("it did not answer within 45 seconds") },
	} {
		f()
		if got := h.ask(t, &agentv1.ReadWordPressRequest{}).GetReadWordpress(); !strings.HasPrefix(got.GetError(), "The site did not say what it runs: ") {
			t.Errorf("%s: %v", what, got)
		}
	}

	// One site of a project at a time, and a few on the server.
	done, _ := h.wordPress.begin("alice")
	if e := h.ask(t, &agentv1.ReadWordPressRequest{}).GetError(); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a second read: %v", e)
	}
	done()
	for _, a := range []string{"bob", "carol", "dave", "erin"} {
		if _, ok := h.wordPress.begin(a); !ok {
			t.Errorf("%s must wait", a)
		}
	}
	if e := h.ask(t, &agentv1.ReadWordPressRequest{}).GetError(); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a fifth read: %v", e)
	}

	// Links lead nowhere: the site's PHP would not follow them either.
	if err := os.Remove(h.path("public", "wp-load.php")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("wp-includes/version.php", h.path("public", "wp-load.php")); err != nil {
		t.Fatal(err)
	}
	if got := h.ask(t, &agentv1.ReadWordPressRequest{}).GetReadWordpress(); !got.GetAbsent() {
		t.Errorf("no WordPress: %v", got)
	}
	if e := h.ask(t, updateAll()).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("an update of none: %v", e)
	}
	h.spec.Kind = site.KindStatic
	if e := h.ask(t, &agentv1.ReadWordPressRequest{}).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("a static site: %v", e)
	}
}

// TestWordPressTools: what reads WordPress is installed beside the request.
func TestWordPressTools(t *testing.T) {
	h := newWordPressTest(t)
	if err := os.Remove(filepath.Join(h.root, runtimes.WPCLI)); err != nil {
		t.Fatal(err)
	}
	tried := make(chan struct{})
	h.wpCLI = func(context.Context) error { tried <- struct{}{}; return errors.New("no network") }
	read := func() *agentv1.AgentResponse { return h.ask(t, &agentv1.ReadWordPressRequest{}) }
	if got := read().GetReadWordpress(); !got.GetPreparing() {
		t.Errorf("%v", got)
	}
	if e := h.ask(t, updateAll()).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "getting ready") {
		t.Errorf("an update: %v", e)
	}
	<-tried
	wait := func(ok func(*agentv1.AgentResponse) bool) {
		t.Helper()
		for range 500 {
			if ok(read()) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("it did not come to that")
	}
	wait(func(r *agentv1.AgentResponse) bool { return strings.Contains(r.GetError().GetMessage(), "no network") })
	if got := read().GetReadWordpress(); !got.GetPreparing() { // and tries again
		t.Errorf("%v", got)
	}
	h.write(t, filepath.Join(h.root, runtimes.WPCLI), "")
	<-tried
	h.says = `{"version":"7.2"}`
	wait(func(r *agentv1.AgentResponse) bool { return r.GetReadWordpress().GetVersion() == "7.2" })
}

func TestWordPressSignIn(t *testing.T) {
	h := newWordPressTest(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return now }
	h.says = "https://blog.example\n"
	got := h.ask(t, &agentv1.SignInWordPressRequest{Login: "ada lovelace"}).GetSignInWordpress()
	if !regexp.MustCompile(`^[A-Z2-7]{43}$`).MatchString(got.GetTicket()) || got.GetSiteUrl() != "https://blog.example" || !got.GetExpiresAt().AsTime().Equal(now.Add(time.Minute)) {
		t.Fatalf("%v", got)
	}
	env := h.ran[0].Env
	sum := sha256.Sum256([]byte(got.GetTicket()))
	var body map[string]any
	if err := json.Unmarshal([]byte(env["WP_TICKET_BODY"]), &body); err != nil {
		t.Fatal(err)
	}
	if env["WP_TICKET_NAME"] != hex.EncodeToString(sum[:]) || env["WP_LOGIN"] != "ada lovelace" || body["login"] != "ada lovelace" ||
		body["root"] != "/home/alice/sites/blog/public" || body["expires"] != float64(now.Unix()+60) {
		t.Errorf("%v, %v", env, body)
	}
	// The project may read what runs as it, but nothing there is the ticket.
	if b, _ := json.Marshal(h.ran[0]); strings.Contains(string(b), got.GetTicket()) {
		t.Error("the ticket itself is in the service")
	}
	if again := h.ask(t, &agentv1.SignInWordPressRequest{Login: "ada"}).GetSignInWordpress(); again.GetTicket() == got.GetTicket() {
		t.Error("the same ticket twice")
	}
	for _, login := range []string{"", "--user=1", "a\nb", strings.Repeat("a", 61)} {
		if e := h.ask(t, &agentv1.SignInWordPressRequest{Login: login}).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%q: %v", login, e)
		}
	}
	h.saysErr = exitError(3)
	if e := h.ask(t, &agentv1.SignInWordPressRequest{Login: "mallory"}).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND || !strings.Contains(e.GetMessage(), "mallory") {
		t.Errorf("nobody: %v", e)
	}
	h.saysErr = exitError(255)
	if e := h.ask(t, &agentv1.SignInWordPressRequest{Login: "ada"}).GetError(); e.GetCode() != agentv1.AgentError_CODE_FAILED {
		t.Errorf("a broken site: %v", e)
	}
}

type exitError int

func (e exitError) Error() string { return "exit status" }
func (e exitError) ExitCode() int { return int(e) }

func TestWordPressUpdate(t *testing.T) {
	h := newWordPressTest(t)
	h.units.journal = []string{"Updating WordPress.", "", "Done: WordPress 7.2.\x07"}
	if got := h.ask(t, &agentv1.ReadWordPressJobRequest{}).GetReadWordpressJob(); got.GetJob() != nil || got.GetCopyMadeAt() != nil {
		t.Errorf("before: %v", got)
	}
	if e := h.ask(t, updateAll()).GetError(); e != nil {
		t.Fatal(e)
	}
	// It goes on: nothing else may happen to the site meanwhile.
	if got := h.ask(t, &agentv1.ReadWordPressJobRequest{}).GetReadWordpressJob().GetJob(); got.GetState() != agentv1.WordPressJob_STATE_RUNNING || got.GetEndedAt() != nil {
		t.Errorf("begun: %v", got)
	}
	for what, r := range map[string]any{
		"another update": updateAll(), "a read": &agentv1.ReadWordPressRequest{}, "a sign-in": &agentv1.SignInWordPressRequest{Login: "ada"},
	} {
		if e := h.ask(t, r).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "being changed") {
			t.Errorf("%s: %v", what, e)
		}
	}
	got := h.goOn(t)
	j := got.GetJob()
	if j.GetKind() != "update" || j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED || j.GetEndedAt() == nil || j.GetMessage() != "" || got.GetCopyMadeAt() == nil ||
		!slices.Equal(j.GetLines(), []string{"Updating WordPress.", "Done: WordPress 7.2."}) {
		t.Errorf("%v", got)
	}
	if len(h.started) != 1 || h.closedAt[0] {
		t.Fatalf("%d runs, closed %v", len(h.started), h.closedAt)
	}
	s := h.started[0]
	if s.Command != wordPressChanger || s.Folder != "/home/alice/sites/blog/public" || s.Env["WP_ROOT"] != s.Folder || s.Env["WP_JOB"] != "update" || s.Env["WP_CORE"] != "yes" ||
		s.Env["WP_PLUGINS"] != "akismet hello-dolly" || s.Env["WP_THEMES"] != "" || s.Env["WP_TRANSLATIONS"] != "yes" || s.Env["WP_SITE"] != "blog" {
		t.Errorf("ran %+v", s.Env)
	}
	unit, err := os.ReadFile(filepath.Join(h.root, unitDir, wordPressTestUnit))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"Type=oneshot", "User=alice", "Slice=user-100000.slice", "StandardInput=file:/etc/innkeeper/wordpress/alice-blog.json", "NoNewPrivileges=yes", "TimeoutStartSec=3600"} {
		if !strings.Contains(string(unit), line+"\n") {
			t.Errorf("the unit has no %s", line)
		}
	}
	if strings.Contains(string(unit), "akismet") || strings.Contains(string(unit), "RemainAfterExit") {
		t.Errorf("the unit:\n%s", unit)
	}
}

func TestWordPressUpdateRefusals(t *testing.T) {
	h := newWordPressTest(t)
	many := make([]string, maxExtensions+1)
	for i := range many {
		many[i] = "x"
	}
	for what, r := range map[string]*agentv1.StartWordPressJobRequest{
		"nothing":             {Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{}}},
		"an option":           {Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{Plugins: []string{"--all"}}}},
		"two in one":          {Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{Themes: []string{"a b"}}}},
		"a path":              {Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{Plugins: []string{"../x"}}}},
		"an address":          {Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{Plugins: []string{"https://evil.example/x.zip"}}}},
		"too many":            {Job: &agentv1.StartWordPressJobRequest_Update{Update: &agentv1.WordPressUpdate{Plugins: many}}},
		"no job":              {},
		"nothing to turn off": {Job: &agentv1.StartWordPressJobRequest_TurnOff{TurnOff: &agentv1.WordPressTurnOff{}}},
		"an option as one":    {Job: &agentv1.StartWordPressJobRequest_TurnOff{TurnOff: &agentv1.WordPressTurnOff{Plugins: []string{"--all"}}}},
		"two words as one":    {Job: &agentv1.StartWordPressJobRequest_TurnOff{TurnOff: &agentv1.WordPressTurnOff{Plugins: []string{"a b"}}}},
		"another host":        {Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: "https://evil.example"}}},
		"an alias":            {Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: "https://www.blog.example"}}},
		"no HTTPS":            {Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: "http://blog.example"}}},
		"with a path":         {Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: "https://blog.example/x"}}},
		"with a user's name":  {Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: "https://x@blog.example"}}},
	} {
		if e := h.ask(t, r).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", what, e)
		}
	}
	if e := h.ask(t, undoLast()).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("an undo without a copy: %v", e)
	}
	if h.busy("alice-blog") || len(h.started) != 0 {
		t.Error("something started")
	}
}

func TestWordPressMove(t *testing.T) {
	h := newWordPressTest(t)
	got := h.begin(t, &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_Move{Move: &agentv1.WordPressMove{Url: "https://blog.example"}}})
	if j := got.GetJob(); j.GetKind() != "move" || j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED || h.started[0].Env["WP_JOB"] != "move" || h.started[0].Env["WP_URL"] != "https://blog.example" {
		t.Errorf("%v, %v", got, h.started[0].Env)
	}
}

// TestTurnOff turns plugins off, as one does with a hole that no update closes.
func TestTurnOff(t *testing.T) {
	h := newWordPressTest(t)
	got := h.begin(t, &agentv1.StartWordPressJobRequest{Job: &agentv1.StartWordPressJobRequest_TurnOff{TurnOff: &agentv1.WordPressTurnOff{Plugins: []string{"slides-pro", "forms"}}}})
	if j := got.GetJob(); j.GetKind() != "off" || j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED || h.started[0].Env["WP_JOB"] != "off" || h.started[0].Env["WP_PLUGINS"] != "slides-pro forms" {
		t.Errorf("turned off: %v, %v", j, h.started[0].Env)
	}
}

// TestWordPressPutBack: a site that an update breaks comes back by itself.
func TestWordPressPutBack(t *testing.T) {
	const (
		ok     = agentv1.ProcessRun_STATE_SUCCEEDED
		failed = agentv1.ProcessRun_STATE_FAILED
		cut    = agentv1.ProcessRun_STATE_STOPPED
		killed = agentv1.ProcessRun_STATE_UNSPECIFIED
	)
	works, broken := homePage{Code: 200}, homePage{Code: 500}
	for _, tt := range []struct {
		what  string
		pages []homePage
		ends  []agentv1.ProcessRun_State
		// oldCopy has a copy of before, and the job makes none.
		oldCopy bool
		// whole is whether WordPress is whole after an undo that failed.
		whole   bool
		state   agentv1.WordPressJob_State
		message string
		runs    int
		closed  bool
		bring   bool
	}{
		{
			what: "it breaks the site", pages: []homePage{works, broken}, state: agentv1.WordPressJob_STATE_PUT_BACK,
			message: "The site answered 500 Internal Server Error.", runs: 2,
		},
		{
			what: "an empty page", pages: []homePage{works, {Code: 200, Empty: true}}, state: agentv1.WordPressJob_STATE_PUT_BACK,
			message: "The site answered with an empty page.", runs: 2,
		},
		{
			what: "a slow moment", pages: []homePage{works, {Problem: "the site did not answer within 30 seconds"}, broken, works},
			state: agentv1.WordPressJob_STATE_SUCCEEDED, runs: 1,
		},
		{
			what: "it did not work before", pages: []homePage{broken}, state: agentv1.WordPressJob_STATE_SUCCEEDED,
			message: "Asked for its home page, the site answered 500 Internal Server Error.", runs: 1,
		},
		{
			what: "it asks for a password", pages: []homePage{{Code: 401}}, state: agentv1.WordPressJob_STATE_SUCCEEDED, runs: 1,
		},
		{
			what: "half of it fails, and the site works", pages: []homePage{works}, ends: []agentv1.ProcessRun_State{failed},
			state: agentv1.WordPressJob_STATE_FAILED, message: "Not everything could be updated.", runs: 1,
		},
		{
			what: "half of it fails, and breaks the site", pages: []homePage{works, broken}, ends: []agentv1.ProcessRun_State{failed, ok},
			state: agentv1.WordPressJob_STATE_PUT_BACK, message: "The site answered 500 Internal Server Error. Not everything could be updated.", runs: 2,
		},
		{
			what: "half of it came from a copy, and the site works", pages: []homePage{works}, ends: []agentv1.ProcessRun_State{failed, ok}, bring: true,
			state: agentv1.WordPressJob_STATE_PUT_BACK, message: "Not everything could be updated.", runs: 2,
		},
		{
			what: "nothing came from a copy", pages: []homePage{works}, ends: []agentv1.ProcessRun_State{failed}, bring: true, oldCopy: true,
			state: agentv1.WordPressJob_STATE_FAILED, message: "Not everything could be updated.", runs: 1,
		},
		{
			what: "it breaks before there is a copy", pages: []homePage{works, broken}, ends: []agentv1.ProcessRun_State{failed}, oldCopy: true,
			state:   agentv1.WordPressJob_STATE_FAILED,
			message: "Not everything could be updated. Asked for its home page, the site answered 500 Internal Server Error.", runs: 1,
		},
		{
			what: "putting it back is cut short, and killed", pages: []homePage{works, broken}, ends: []agentv1.ProcessRun_State{ok, cut, killed, ok},
			state: agentv1.WordPressJob_STATE_PUT_BACK, message: "The site answered 500 Internal Server Error.", runs: 4,
		},
		{
			what: "putting it back is always killed", pages: []homePage{works, broken}, ends: []agentv1.ProcessRun_State{ok, killed, killed, killed, ok},
			state: agentv1.WordPressJob_STATE_FAILED, runs: 4, closed: true,
			message: "The site answered 500 Internal Server Error. The copy could not be put back: It was cut short, as by a restart of the server. Visitors cannot see the site until it can: undo again.",
		},
		{
			what: "the update is killed, and the site works", pages: []homePage{works}, ends: []agentv1.ProcessRun_State{killed},
			state: agentv1.WordPressJob_STATE_FAILED, message: "It was cut short, as by a restart of the server.", runs: 1,
		},
		{
			what: "it cannot be put back", pages: []homePage{works, broken}, ends: []agentv1.ProcessRun_State{ok, failed},
			state: agentv1.WordPressJob_STATE_FAILED, runs: 2, closed: true,
			message: "The site answered 500 Internal Server Error. The copy could not be put back: Not everything could be updated. Visitors cannot see the site until it can: undo again.",
		},
		{
			what: "it cannot be put back, and is whole", pages: []homePage{works, broken}, ends: []agentv1.ProcessRun_State{ok, failed}, whole: true,
			state: agentv1.WordPressJob_STATE_FAILED, runs: 2,
			message: "The site answered 500 Internal Server Error. The copy could not be put back: Not everything could be updated.",
		},
	} {
		t.Run(tt.what, func(t *testing.T) {
			h := newWordPressTest(t)
			h.pages, h.ends, h.made = tt.pages, tt.ends, !tt.oldCopy
			h.units.journal = []string{"Not everything could be updated."}
			if tt.oldCopy {
				h.copy(t, time.Now().Add(-time.Hour))
			}
			if !tt.whole {
				h.saysErr = exitError(1)
			}
			if e := h.ask(t, updateAll()).GetError(); e != nil {
				t.Fatal(e)
			}
			if tt.bring {
				h.mu.Lock()
				h.job("alice-blog").Kind = jobBring
				h.mu.Unlock()
			}
			j := h.goOn(t).GetJob()
			if j.GetState() != tt.state || j.GetMessage() != tt.message {
				t.Errorf("%v: %q", j.GetState(), j.GetMessage())
			}
			if len(h.started) != tt.runs {
				t.Errorf("%d runs", len(h.started))
			}
			for i, s := range h.started {
				if undo := i > 0; h.closedAt[i] != undo || (s.Env["WP_JOB"] == jobUndo) != undo {
					t.Errorf("run %d: %s, closed %v", i, s.Env["WP_JOB"], h.closedAt[i])
				}
			}
			if there(h.closed()) != tt.closed {
				t.Errorf("closed: %v", !tt.closed)
			}
		})
	}
}

func TestWordPressUndo(t *testing.T) {
	h := newWordPressTest(t)
	h.copy(t, time.Now().Add(-time.Hour))
	got := h.begin(t, undoLast())
	if j := got.GetJob(); j.GetKind() != "undo" || j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED || j.GetMessage() != "" || !slices.Equal(h.closedAt, []bool{true}) || there(h.closed()) {
		t.Errorf("%v, closed %v", got, h.closedAt)
	}

	// One that fails leaves the site closed: without its tables, WordPress
	// would offer its installer to anyone. When it is whole again, by hand
	// too, reading it opens it.
	h.ends, h.saysErr = []agentv1.ProcessRun_State{agentv1.ProcessRun_STATE_FAILED}, exitError(1)
	if j := h.begin(t, undoLast()).GetJob(); j.GetState() != agentv1.WordPressJob_STATE_FAILED || !there(h.closed()) {
		t.Errorf("%v", j)
	}
	h.ask(t, &agentv1.ReadWordPressRequest{})
	if !there(h.closed()) {
		t.Error("open while it is not whole")
	}
	h.saysErr, h.says = nil, `{"version":"7.1"}`
	h.ask(t, &agentv1.ReadWordPressRequest{})
	if there(h.closed()) {
		t.Error("closed while it is whole")
	}
}

// TestWordPressRestart: an agent that restarts goes on with a job, and does
// not start it twice.
func TestWordPressRestart(t *testing.T) {
	h := newWordPressTest(t)
	ended := h.units.started
	ctx, cancel := context.WithTimeout(bg, time.Minute)
	defer cancel()
	h.units.started = func(unit string) {
		ended(unit)
		h.units.runs[0][0].state = agentv1.ProcessRun_STATE_RUNNING
		h.units.states[unit] = unitState{Active: "activating"}
		time.AfterFunc(50*time.Millisecond, cancel) // while it runs
	}
	if e := h.ask(t, updateAll()).GetError(); e != nil {
		t.Fatal(e)
	}
	h.drive(ctx, h.job("alice-blog"))
	if len(h.started) != 1 {
		t.Fatalf("%d runs", len(h.started))
	}
	restarted := newWordPress(h.procs)
	restarted.objects, restarted.probe, restarted.run = h.objects, h.probe, h.run
	restarted.settle, restarted.poll = time.Millisecond, time.Millisecond
	h.wordPress, h.wordpress = restarted, restarted
	if !h.busy("alice-blog") {
		t.Fatal("the job is forgotten")
	}
	h.units.runs[0][0].state = agentv1.ProcessRun_STATE_SUCCEEDED
	ctx, stop := context.WithCancel(bg)
	over := make(chan struct{})
	go func() { restarted.background(ctx); close(over) }()
	for i := 0; h.busy("alice-blog"); i++ {
		if i > 1000 {
			t.Fatal("the job does not end")
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	<-over
	if j := h.ask(t, &agentv1.ReadWordPressJobRequest{}).GetReadWordpressJob().GetJob(); j.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED || len(h.started) != 1 {
		t.Errorf("%v after %d runs", j, len(h.started))
	}
}

// TestWordPressLost: after a restart of a server whose journal keeps
// nothing, a job is over, and never runs again on what it left.
func TestWordPressLost(t *testing.T) {
	h := newWordPressTest(t)
	h.units.started = func(string) { h.started = append(h.started, cage.Service{}) }
	j := h.begin(t, updateAll()).GetJob()
	if j.GetState() != agentv1.WordPressJob_STATE_FAILED || !strings.Contains(j.GetMessage(), "cut short") || len(h.started) != 1 {
		t.Errorf("%v after %d runs", j, len(h.started))
	}
}

func TestWordPressSiteRemoved(t *testing.T) {
	h := newWordPressTest(t)
	h.begin(t, updateAll())
	h.write(t, h.closed(), "")
	h.units.take()
	if err := h.forget(bg, h.spec); err != nil {
		t.Fatal(err)
	}
	if calls := h.units.take(); !slices.Contains(calls, "stop "+wordPressTestUnit) || calls[len(calls)-1] != "daemon-reload" {
		t.Errorf("calls %q", calls)
	}
	for _, f := range []string{h.closed(), filepath.Join(h.root, unitDir, wordPressTestUnit), filepath.Join(h.root, wordPressDir, "alice-blog.json"), h.stateFile("alice-blog")} {
		if there(f) {
			t.Errorf("%s stays", f)
		}
	}
	if !there(h.copyFolder("blog")) {
		t.Error("the copy went with the site")
	}
	h.units.take()
	if err := h.forget(bg, h.spec); err != nil || len(h.units.take()) != 0 {
		t.Errorf("again: %v", err)
	}
}

// TestWordPressRemovedMeanwhile: removing a site ends its undo, which is
// not tried again.
func TestWordPressRemovedMeanwhile(t *testing.T) {
	h := newWordPressTest(t)
	h.copy(t, time.Now())
	started := h.units.started
	h.units.started = func(unit string) {
		started(unit)
		if err := os.Remove(filepath.Join(h.root, unitDir, wordPressTestUnit)); err != nil {
			t.Error(err)
		}
		h.units.runs[0][0].state = agentv1.ProcessRun_STATE_STOPPED // as forget has it
		delete(h.jobs, "alice-blog")
	}
	if e := h.ask(t, undoLast()).GetError(); e != nil {
		t.Fatal(e)
	}
	if err := os.Remove(h.stateFile("alice-blog")); err != nil { // kept when it was asked for
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(bg, 5*time.Second)
	defer cancel()
	h.drive(ctx, h.job("alice-blog"))
	if ctx.Err() != nil || len(h.started) != 1 {
		t.Errorf("%d runs, %v", len(h.started), ctx.Err())
	}
	for _, f := range []string{h.closed(), filepath.Join(h.root, unitDir, wordPressTestUnit)} {
		if there(f) {
			t.Errorf("%s is back", f)
		}
	}
}

func TestWordPressSweep(t *testing.T) {
	h := newWordPressTest(t)
	day := 24 * time.Hour
	ages := map[string]time.Duration{"blog": 8 * day, "shop": 6 * day, "gone": 8 * day, "half": 0}
	for name, age := range ages {
		h.write(t, filepath.Join(h.copyFolder(name), "files/index.php"), "<?php")
		at := time.Now().Add(-age)
		if err := os.Chtimes(h.copyFolder(name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	// A copy that was never whole, from long ago.
	half := filepath.Dir(h.copyFolder("half"))
	if err := os.Rename(h.copyFolder("half"), filepath.Join(half, "new")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(half, time.Now().Add(-8*day), time.Now().Add(-8*day)); err != nil {
		t.Fatal(err)
	}
	// A project cannot have the agent remove what is not its own.
	outside := filepath.Join(h.root, "outside/copy")
	h.write(t, filepath.Join(outside, "x"), "")
	if err := os.Chtimes(outside, time.Now().Add(-8*day), time.Now().Add(-8*day)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Dir(h.copyFolder("evil"))); err != nil {
		t.Fatal(err)
	}
	h.jobs = map[string]*wordPressState{"alice-blog": {Account: "alice", Site: "blog", Phase: phaseBack}}
	h.sweep()
	if !there(h.copyFolder("blog")) {
		t.Error("the copy went while it was being put back")
	}
	h.jobs = nil
	h.sweep()
	for name, stays := range map[string]bool{"blog": false, "gone": false, "half": false, "shop": true} {
		if there(filepath.Dir(h.copyFolder(name))) != stays {
			t.Errorf("%s stays: %v", name, !stays)
		}
	}
	if !there(outside + "/x") {
		t.Error("it removed what is outside the home")
	}
	// Something that is no folder must not hold the agent up.
	if err := os.RemoveAll(filepath.Join(h.root, "home/alice/.innkeeper")); err != nil {
		t.Fatal(err)
	}
	h.write(t, filepath.Join(h.root, "home/alice/.innkeeper"), "")
	if err := h.sweepAccount("alice"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file: %v", err)
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"a\r\nb\tc":             "a b c",
		"\x1b[31mred\x1b[0m":    "[31mred[0m",
		"over\u202eride \xff":   "override",
		strings.Repeat("é", 12): strings.Repeat("é", 10) + "…",
		"<script>":              "<script>",
	} {
		if got := clean(in, 10); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
