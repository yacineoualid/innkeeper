// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

// taskBed is an agent beside an old server with a real Apache, and a web server of ours.
type taskBed struct {
	*oldBed
	o  *oldTasks
	w  *oldservertest.World
	at *agentv1.OldServer
	n  int
	// away has our web server show somebody else's, broken is a site with an error, and bare a name without a
	// certificate, for which our server tries so long to get one.
	away         bool
	broken, bare string
	gets         time.Duration
}

func newTaskBed(t *testing.T, web oldservertest.Web) *taskBed {
	t.Helper()
	b := &taskBed{}
	answer := func(host, question string) string { return "answer of " + host + " to " + question }
	new := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == edgeapi.HerePath && !b.away:
			_, _ = io.WriteString(w, answer(r.Host, r.URL.Query().Get(edgeapi.HereQuestion)))
		case r.Header.Get(edgeapi.CompareHeader) != "" && r.Host == b.broken:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = io.WriteString(w, "the new server")
		}
	})
	secure, plain := httptest.NewUnstartedServer(new), httptest.NewServer(new)
	secure.TLS = &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) { //nolint:gosec // a test's own
		if h.ServerName == b.bare {
			time.Sleep(b.gets)
			return nil, errors.New("there is no certificate for it")
		}
		return nil, nil
	}}
	secure.StartTLS()
	t.Cleanup(secure.Close)
	t.Cleanup(plain.Close)
	ports := [2]uint16{netip.MustParseAddrPort(secure.Listener.Addr().String()).Port(), netip.MustParseAddrPort(plain.Listener.Addr().String()).Port()}
	web.Port, web.PlainPort = int(ports[0]), int(ports[1])
	b.w = &oldservertest.World{Dir: t.TempDir(), Accounts: []cpmovetest.Account{anna()}, Web: web}
	b.w.Apache(t)
	b.oldBed = newOldBedOf(t, b.w)
	b.w.StartWeb(t)
	b.at = b.connected()
	b.o = newOldTasks(b.oldBed.o)
	b.o.web, b.o.ports, b.o.settle, b.o.patience, b.o.soon = [2]string{portOf(t, b.w.Web.HTTPS), portOf(t, b.w.Web.HTTP)}, ports, 0, 5*time.Second, time.Second
	b.o.ours = func(context.Context) (comparison.Server, func(string) bool, error) {
		return comparison.Server{HTTPS: secure.Listener.Addr().String(), Header: map[string]string{edgeapi.CompareHeader: "1"}, Name: func(string) string { return "example.com" }}, func(h string) bool { return h != b.bare }, nil
	}
	b.o.here = func(_ context.Context, host, question string) (string, error) { return answer(host, question), nil }
	b.o.begin(t.Context())
	return b
}

func portOf(t *testing.T, address string) string {
	t.Helper()
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// do has a task done, and returns what came of it.
func (b *taskBed) do(q *agentv1.StartOldTaskRequest) *agentv1.ReadOldTaskResponse {
	b.t.Helper()
	b.n++
	q.Id = "66666666-7a47-4d0f-9a5e-2f1f0a7d5c" + string("0123456789abcdef"[b.n/16]) + string("0123456789abcdef"[b.n%16])
	q.From, q.Hosts = &agentv1.OldAccount{Server: b.at, User: "anna"}, []string{"example.com", "example.net", "shop.example.com"}
	if resp, _ := b.o.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOldTask{StartOldTask: q}}); resp.GetError() != nil {
		b.t.Fatal(resp.GetError())
	}
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		resp, _ := b.o.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadOldTask{ReadOldTask: &agentv1.ReadOldTaskRequest{Id: q.GetId()}}})
		if got := resp.GetReadOldTask(); got.GetDone() {
			return got
		} else if resp.GetError() != nil {
			b.t.Fatal(resp.GetError())
		}
	}
	b.t.Fatal("the task does not end")
	return nil
}

func pauseOf(d time.Duration) *agentv1.StartOldTaskRequest {
	return &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Pause{Pause: &agentv1.PauseOldAccount{Seconds: uint32(d.Seconds())}}} //nolint:gosec // small
}

func leadOf(domains ...string) *agentv1.StartOldTaskRequest {
	return &agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Lead{Lead: &agentv1.LeadOldAccount{To: "127.0.0.1", MailDomains: domains}}}
}

var loopback = netip.MustParseAddr("127.0.0.1")

func (b *taskBed) sees() string {
	b.t.Helper()
	_, body, err := b.o.ask(b.t.Context(), loopback, "example.com", "/")
	if err != nil {
		return err.Error()
	}
	return body
}

func TestOldTasks(t *testing.T) {
	b := newTaskBed(t, oldservertest.Web{NoProxy: true})
	cron := filepath.Join(b.w.Dir, "var/spool/cron/anna")
	if err := os.MkdirAll(filepath.Dir(cron), 0o755); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	if err := os.WriteFile(cron, []byte("* * * * * x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	jobs := func() string { c, _ := os.ReadFile(cron); return string(c) } //nolint:gosec // as above

	got := b.do(&agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_ReadZones{ReadZones: &agentv1.ReadOldZones{Domains: []string{"example.com", "shop.example.com", "example.net"}}}})
	var zones OldZones
	if err := unpacked(got.GetResult(), &zones); err != nil || got.GetProblem() != "" || len(zones.Zones) != 2 || len(zones.Names.Addresses) != 3 || zones.Names.Hosts[0] != "old.example" {
		t.Fatalf("%v %v %+v", got.GetProblem(), err, zones)
	}
	r := func(ip string) *oldserver.Record {
		return &oldserver.Record{Name: "example.com", TTL: 300, Type: "A", Data: []string{ip}}
	}
	changes, err := packed([]oldserver.Change{{Zone: "example.com", Before: r("192.0.2.7"), After: r("203.0.113.5")}, {Zone: "example.com", Before: r("192.0.2.99"), After: r("203.0.113.6")}})
	if err != nil {
		t.Fatal(err)
	}
	got = b.do(&agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_ChangeZones{ChangeZones: &agentv1.ChangeOldZones{Changes: changes}}})
	var problems []string
	if err := unpacked(got.GetResult(), &problems); err != nil || got.GetProblem() != "" || len(problems) != 1 || !slices.Contains(b.w.Zone("example.com"), "example.com 300 A 203.0.113.5") {
		t.Errorf("%v %v %q", got.GetProblem(), err, problems)
	}

	if !strings.Contains(b.sees(), "<h1>example.com</h1>") {
		t.Fatalf("there is no old site: %s", b.sees())
	}
	for range 2 {
		if got := b.do(pauseOf(time.Hour)); got.GetProblem() != "" || !strings.Contains(b.sees(), oldserver.PausedMark) || jobs() != "#innkeeper# * * * * * x\n" {
			t.Fatalf("%q, %q, %s", got.GetProblem(), jobs(), b.sees())
		}
	}
	var led oldserver.Led
	got = b.do(leadOf("example.com"))
	if err := unpacked(got.GetResult(), &led); err != nil || got.GetProblem() != "" || led.Web != oldserver.LedByRules || len(led.Mail) != 1 || len(led.Problems) != 0 || b.sees() != "the new server" {
		t.Fatalf("%v %v %+v %s", got.GetProblem(), err, led, b.sees())
	}
	if got := b.do(&agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Free{Free: &agentv1.FreeOldAccount{Led: got.GetResult()}}}); got.GetProblem() != "" || jobs() != "* * * * * x\n" || len(b.w.Redirected()) != 0 {
		t.Errorf("%q %q %v", got.GetProblem(), jobs(), b.w.Redirected())
	}
	if err := b.o.wait(t.Context(), func() error {
		if s := b.sees(); s == "the new server" || strings.Contains(s, oldserver.PausedMark) {
			return context.DeadlineExceeded
		}
		return nil
	}); err != nil {
		t.Errorf("the old site is not back: %s", b.sees())
	}
}

// The last copy is worth something only if nobody could write over there meanwhile, and the
// old site ends only if the new one works.
func TestOldTasksPauseHolds(t *testing.T) {
	b := newTaskBed(t, oldservertest.Web{})
	b.o.patience = time.Second
	still := func(answer ...string) string {
		q := pauseOf(time.Hour)
		q.GetPause().Still, q.GetPause().Answer = true, answer
		return b.do(q).GetProblem()
	}
	cron := filepath.Join(b.w.Dir, "var/spool/cron/anna")
	if err := errors.Join(os.MkdirAll(filepath.Dir(cron), 0o755), os.WriteFile(cron, []byte("#innkeeper# * * * * * x\n"), 0o600)); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	if got := still(); !strings.Contains(got, "the pause on the old server had ended") {
		t.Errorf("without a pause: %q", got)
	}
	if c, _ := os.ReadFile(cron); string(c) != "* * * * * x\n" || strings.Contains(b.sees(), oldserver.PausedMark) { //nolint:gosec // as above
		t.Errorf("the account does not go on: %q", c)
	}
	if got := b.do(pauseOf(time.Hour)); got.GetProblem() != "" {
		t.Fatal(got.GetProblem())
	}
	if got := still("example.com", "example.net"); got != "" {
		t.Error(got)
	}
	b.broken = "example.net"
	if got := still("example.com", "example.net"); got != "example.net has an error on this server: it answers with 502." {
		t.Errorf("%q", got)
	}
	if !strings.Contains(b.sees(), oldserver.PausedMark) {
		t.Error("the pause is over")
	}
}

// If visitors do not get here, the old site stays closed: its project is open here already.
func TestOldTasksLeadNowhere(t *testing.T) {
	b := newTaskBed(t, oldservertest.Web{OldPanel: true})
	b.away, b.o.patience = true, time.Second
	if got := b.do(pauseOf(time.Minute)); got.GetProblem() != "" {
		t.Fatal(got.GetProblem())
	}
	var led oldserver.Led
	got := b.do(leadOf("example.com"))
	if err := unpacked(got.GetResult(), &led); err != nil || got.GetProblem() != "" || led.Web != "" || len(led.Mail) != 0 || len(led.Problems) != 2 || !strings.Contains(led.Problems[0], "the old server does not lead visitors of example.com to this one") {
		t.Fatalf("%v %v %q", got.GetProblem(), err, led.Problems)
	}
	if err := b.o.wait(t.Context(), func() error { return b.o.paused(t.Context(), loopback, []string{"example.com"}) }); err != nil {
		t.Error(err)
	}
}

// The sites of a suspended account are closed over there already, and cPanel shows its own page, whatever we say. Once
// the account goes on there, nobody may get to the old site.
func TestOldTasksSuspended(t *testing.T) {
	b := newTaskBed(t, oldservertest.Web{})
	b.o.patience = time.Second
	is := func(suspended bool) {
		t.Helper()
		b.w.Accounts[0].Suspended = suspended
		if err := b.w.Plant(); err != nil {
			t.Fatal(err)
		}
		b.w.StartWeb(t)
	}
	awaits := func(what string) {
		t.Helper()
		if err := b.o.wait(t.Context(), func() error {
			if !strings.Contains(b.sees(), what) {
				return context.DeadlineExceeded
			}
			return nil
		}); err != nil {
			t.Fatalf("visitors see %s, not %q", b.sees(), what)
		}
	}
	cron := filepath.Join(b.w.Dir, "var/spool/cron/anna")
	if err := errors.Join(os.MkdirAll(filepath.Dir(cron), 0o755), os.WriteFile(cron, []byte("* * * * * x\n"), 0o600)); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	is(true)
	awaits("suspended")
	rules := func() int {
		all, _ := filepath.Glob(filepath.Join(b.w.Dir, "etc/apache2/conf.d/userdata/*/2_4/*/*"))
		return len(all)
	}
	for _, still := range []bool{false, true} {
		q := pauseOf(time.Hour)
		q.GetPause().Still = still
		if got := b.do(q); got.GetProblem() != "" || rules() != 0 {
			t.Fatalf("%q, %d rules", got.GetProblem(), rules())
		}
	}
	if c, _ := os.ReadFile(cron); string(c) != "#innkeeper# * * * * * x\n" { //nolint:gosec // as above
		t.Errorf("its jobs: %q", c)
	}
	b.broken = "example.net"
	q := pauseOf(time.Hour)
	q.GetPause().Answer = []string{"example.net"}
	if got := b.do(q); got.GetProblem() != "example.net has an error on this server: it answers with 502." {
		t.Errorf("%q", got.GetProblem())
	}
	var led oldserver.Led
	got := b.do(leadOf("example.com"))
	if err := unpacked(got.GetResult(), &led); err != nil || got.GetProblem() != "" || led.Web != oldserver.LedByRules || len(led.Mail) != 1 || len(led.Problems) != 1 || !strings.Contains(led.Problems[0], "suspended") {
		t.Fatalf("%v %v %+v", got.GetProblem(), err, led)
	}
	awaits("suspended")
	is(false)
	awaits("the new server")
	if got := b.do(&agentv1.StartOldTaskRequest{Task: &agentv1.StartOldTaskRequest_Free{Free: &agentv1.FreeOldAccount{Led: got.GetResult()}}}); got.GetProblem() != "" || rules() != 0 {
		t.Errorf("%q, %d rules", got.GetProblem(), rules())
	}
	awaits("<h1>example.com</h1>")

	b.w.Accounts[0].User = "bert"
	if err := b.w.Plant(); err != nil {
		t.Fatal(err)
	}
	for _, q := range []*agentv1.StartOldTaskRequest{pauseOf(time.Hour), leadOf("example.com")} {
		if got := b.do(q); got.GetProblem() != "the old server has no account anna any more." {
			t.Errorf("%q", got.GetProblem())
		}
	}
}

// A name without a certificate here gets one once somebody asks for it. Its account's other sites do not wait for that.
func TestOldTasksWithoutCertificate(t *testing.T) {
	for name, web := range map[string]oldservertest.Web{"by the panel": {}, "by rules": {OldPanel: true}, "while it tries": {}} {
		t.Run(name, func(t *testing.T) {
			b := newTaskBed(t, web)
			b.bare, b.o.patience = "shop.example.com", time.Second
			if name == "while it tries" {
				b.gets = 3 * time.Second
			}
			if got := b.do(pauseOf(time.Minute)); got.GetProblem() != "" {
				t.Fatal(got.GetProblem())
			}
			var led oldserver.Led
			got := b.do(leadOf())
			if err := unpacked(got.GetResult(), &led); err != nil || got.GetProblem() != "" || led.Web == "" || len(led.Problems) != 1 || !strings.HasPrefix(led.Problems[0], "There is no certificate here yet for shop.example.com. ") {
				t.Fatalf("%v %v %+v", got.GetProblem(), err, led)
			}
			if b.sees() != "the new server" {
				t.Errorf("visitors see %s", b.sees())
			}
		})
	}
}

// TestOldTasksThere: whoever comes with encryption may have to wait, but nobody may get to the old site.
func TestOldTasksThere(t *testing.T) {
	const led, old = "led", "<h1>the old site</h1>"
	for name, tc := range map[string]struct {
		has           bool // our server has a certificate for the name
		status        int  // of the old server, with encryption; 0 for no answer
		secure, plain string
		want          string
	}{
		"both":                             {true, 200, led, led, ""},
		"both, with a new certificate":     {false, 200, led, led, ""},
		"no certificate here":              {false, 500, "Proxy Error", led, "without"},
		"none, and we still try":           {false, 0, "", led, "without"},
		"an error, with a certificate":     {true, 500, "Proxy Error", led, "error"},
		"the old site, with encryption":    {false, 404, old, led, "error"},
		"its own page, with encryption":    {false, 200, old, led, "error"},
		"the page of a pause":              {false, 503, oldserver.PausedMark, led, "error"},
		"an error, and nothing without it": {false, 502, "Proxy Error", old, "error"},
		"no answer, and nothing without":   {false, 0, "", old, "error"},
	} {
		t.Run(name, func(t *testing.T) {
			serve := func(status int, body string) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					if status == 0 {
						<-r.Context().Done()
						panic(http.ErrAbortHandler) // whoever returns here answers after all, and that may still arrive
					}
					w.WriteHeader(status)
					_, _ = io.WriteString(w, body)
				}
			}
			secure, plain := httptest.NewTLSServer(serve(tc.status, tc.secure)), httptest.NewServer(serve(200, tc.plain))
			defer secure.Close()
			defer plain.Close()
			o := &oldTasks{web: [2]string{portOf(t, secure.Listener.Addr().String()), portOf(t, plain.Listener.Addr().String())}, soon: 200 * time.Millisecond, here: func(context.Context, string, string) (string, error) { return led, nil }}
			o.ours = func(context.Context) (comparison.Server, func(string) bool, error) {
				return comparison.Server{}, func(string) bool { return tc.has }, nil
			}
			without, err := o.there(t.Context(), loopback, []string{"example.com"})
			if got := map[bool]string{true: "error"}[err != nil] + map[bool]string{true: "without"}[len(without) > 0]; got != tc.want {
				t.Errorf("%q: %v, %v", got, without, err)
			}
		})
	}
}

// A pause that does not hold is taken back at once.
func TestOldTasksPauseFails(t *testing.T) {
	b := newTaskBed(t, oldservertest.Web{})
	b.o.patience = time.Second
	b.server.Refuse(func(command string) bool {
		return strings.Contains(command, "crontab") && strings.Contains(command, "-l")
	})
	if got := b.do(pauseOf(time.Minute)); !strings.Contains(got.GetProblem(), "crontab failed on the old server") {
		t.Errorf("%q", got.GetProblem())
	}
	if left, _ := filepath.Glob(filepath.Join(b.w.Dir, "etc/apache2/conf.d/userdata/*/2_4/*/*")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
	b.server.Refuse(nil)
	// Apache says that it reads the rules, and does not.
	stopped := false
	b.server.Refuse(func(command string) bool { stopped = stopped || strings.Contains(command, "tee"); return false })
	b.o.web = [2]string{"1", "1"}
	if got := b.do(pauseOf(time.Minute)); !strings.Contains(got.GetProblem(), "example.com does not answer on the old server") || !stopped {
		t.Errorf("%q", got.GetProblem())
	}
	if left, _ := filepath.Glob(filepath.Join(b.w.Dir, "etc/apache2/conf.d/userdata/*/2_4/*/*")); len(left) > 0 {
		t.Errorf("left: %v", left)
	}
}

func TestOldTasksRefused(t *testing.T) {
	b := newOldBed(t, anna())
	at := b.connected()
	o := newOldTasks(b.o)
	o.begin(t.Context())
	for name, q := range map[string]*agentv1.StartOldTaskRequest{
		"nothing to do":           {Id: secondID, From: &agentv1.OldAccount{Server: at, User: "anna"}},
		"root":                    {Id: secondID, From: &agentv1.OldAccount{Server: at, User: "root"}, Task: pauseOf(time.Hour).GetTask()},
		"a short pause":           {Id: secondID, From: &agentv1.OldAccount{Server: at, User: "anna"}, Task: pauseOf(time.Second).GetTask()},
		"a strange host":          {Id: secondID, From: &agentv1.OldAccount{Server: at, User: "anna"}, Hosts: []string{"a.example/x"}, Task: pauseOf(time.Hour).GetTask()},
		"no ID":                   {From: &agentv1.OldAccount{Server: at, User: "anna"}, Task: pauseOf(time.Hour).GetTask()},
		"nobody compared the key": {Id: secondID, From: &agentv1.OldAccount{Server: &agentv1.OldServer{Id: oldID, Host: "old.example", Port: 22}, User: "anna"}, Task: pauseOf(time.Hour).GetTask()},
	} {
		if resp, _ := o.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOldTask{StartOldTask: q}}); resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", name, resp)
		}
	}
	if resp, _ := o.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadOldTask{ReadOldTask: &agentv1.ReadOldTaskRequest{Id: secondID}}}); resp.GetError().GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("%v", resp)
	}
}
