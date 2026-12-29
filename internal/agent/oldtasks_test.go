// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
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
	// away has our web server show somebody else's.
	away bool
}

func newTaskBed(t *testing.T, web oldservertest.Web) *taskBed {
	t.Helper()
	b := &taskBed{}
	answer := func(host, question string) string { return "answer of " + host + " to " + question }
	now := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == edgeapi.HerePath && !b.away {
			_, _ = io.WriteString(w, answer(r.Host, r.URL.Query().Get(edgeapi.HereQuestion)))
			return
		}
		_, _ = io.WriteString(w, "the new server")
	}))
	t.Cleanup(now.Close)
	port := now.Listener.Addr().(*net.TCPAddr).Port //nolint:forcetypeassert // it is TCP
	web.Port = port
	b.w = &oldservertest.World{Dir: t.TempDir(), Accounts: []cpmovetest.Account{anna()}, Web: web}
	b.w.Apache(t)
	b.oldBed = newOldBedOf(t, b.w)
	b.w.StartWeb(t)
	b.at = b.connected()
	b.o = newOldTasks(b.oldBed.o)
	b.o.web, b.o.port, b.o.settle, b.o.patience = [2]string{portOf(t, b.w.Web.HTTPS), portOf(t, b.w.Web.HTTP)}, uint16(port), 0, 5*time.Second //nolint:gosec // a port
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
