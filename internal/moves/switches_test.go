// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

// overBed is what an agent does on an old server.
type overBed struct {
	// did is what was done, in its order, with the account's name before it.
	did []string
	// says are the problems of what fails, by the first word of what is done, and trouble goes
	// with them. slow goes on for ever.
	says    map[string]string
	trouble agentv1.OldServerTrouble
	slow    string
	// forgets has the agent start again once.
	forgets bool
	// unled has visitors not get here.
	unled bool
	zones map[string]*oldserver.Zone
	tasks map[string]*agentv1.ReadOldTaskResponse
	last  *agentv1.StartOldTaskRequest
	// written is what is new in every project here; nil for an agent that cannot say.
	written *agentv1.CountWrittenResponse
}

func (o *overBed) records(domain string) string {
	var out []string
	for _, r := range o.zones[domain].Records {
		out = append(out, fmt.Sprintf("%s %d %s %s", r.Name, r.TTL, r.Type, strings.Join(r.Data, " ")))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func (b *bed) taskAgent(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	o := &b.over
	if id := req.GetReadOldTask().GetId(); id != "" {
		got, ok := o.tasks[id]
		if !ok || o.forgets {
			o.forgets = false
			delete(o.tasks, id)
			return no(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know this task")
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadOldTask{ReadOldTask: got}}
	}
	if req.GetCountWritten() != nil && o.written != nil {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_CountWritten{CountWritten: o.written}}
	}
	q := req.GetStartOldTask()
	if q == nil {
		return nil
	}
	out, what := &agentv1.ReadOldTaskResponse{Done: true}, ""
	switch {
	case q.GetReadZones() != nil:
		what = "read"
		z := zoned{Names: oldserver.Names{Addresses: []netip.Addr{netip.MustParseAddr("192.0.2.7")}, Hosts: []string{"old.example"}}}
		for _, d := range q.GetReadZones().GetDomains() {
			if one := o.zones[d]; one != nil {
				z.Zones = append(z.Zones, *one)
			}
		}
		out.Result = zipped(z)
	case q.GetPause() != nil:
		what = fmt.Sprintf("pause %d", q.GetPause().GetSeconds())
		if q.GetPause().GetStill() {
			what = fmt.Sprintf("still %d", q.GetPause().GetSeconds())
		}
		if len(q.GetPause().GetAnswer()) > 0 {
			what += " answers " + strings.Join(q.GetPause().GetAnswer(), ",")
		}
	case q.GetLead() != nil:
		what = "lead " + q.GetLead().GetTo() + " " + strings.Join(q.GetLead().GetMailDomains(), ",")
		led := oldserver.Led{Web: oldserver.LedByPanel, Mail: map[string]string{}}
		for _, d := range q.GetLead().GetMailDomains() {
			led.Mail[d] = ""
		}
		if o.unled {
			led.Web, led.Problems = "", []string{"nobody gets there"}
		}
		out.Result = zipped(led)
	case q.GetFree() != nil:
		what = "free"
		if len(q.GetFree().GetLed()) > 0 {
			what += " led"
		}
	case q.GetChangeZones() != nil:
		what = "records"
		var changes []oldserver.Change
		if err := unpack(q.GetChangeZones().GetChanges(), &changes); err != nil {
			b.t.Fatal(err)
		}
		if o.says["records"] == "" {
			out.Result = zipped(b.changeZones(changes))
		}
	}
	first, _, _ := strings.Cut(what, " ")
	if o.slow == first {
		out.Done = false
	}
	if why := o.says[first]; why != "" {
		out.Problem, out.Trouble, out.Result = why, o.trouble, nil
	}
	o.did, o.tasks[q.GetId()], o.last = append(o.did, q.GetFrom().GetUser()+" "+what), out, q
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartOldTask{StartOldTask: &agentv1.StartOldTaskResponse{}}}
}

// changeZones changes records as the old server does.
func (b *bed) changeZones(changes []oldserver.Change) []string {
	problems := []string{}
	same := func(a, c oldserver.Record) bool {
		return a.Name == c.Name && a.Type == c.Type && a.TTL == c.TTL && slices.Equal(a.Data, c.Data)
	}
	for _, c := range changes {
		z := b.over.zones[c.Zone]
		at := func(r *oldserver.Record) int {
			return slices.IndexFunc(z.Records, func(o oldserver.Record) bool { return r != nil && same(o, *r) })
		}
		switch i := at(c.Before); {
		case c.After != nil && at(c.After) >= 0:
		case i >= 0 && c.After != nil:
			z.Records[i] = *c.After
		case i >= 0:
			z.Records = slices.Delete(z.Records, i, i+1)
		case c.Before == nil:
			z.Records = append(z.Records, *c.After)
		default:
			problems = append(problems, "somebody changed "+c.Before.Name)
		}
	}
	return problems
}

// newSwitchBed is a control plane with these accounts here, and their old server.
func newSwitchBed(t *testing.T, accounts ...cpmovetest.Account) (*bed, oldServers, string, []string) {
	t.Helper()
	b, s, id := newOldBed(t, accounts...)
	b.mails("control,web")
	b.exec(`UPDATE installation SET answers = answers || '{"identity": {"hostname": "host1.host.example", "publicIpv4": "203.0.113.5"}}'`)
	b.over = overBed{says: map[string]string{}, zones: map[string]*oldserver.Zone{}, tasks: map[string]*agentv1.ReadOldTaskResponse{}}
	var users []string
	for _, a := range accounts {
		users = append(users, a.User)
		r := func(name, kind string, data ...string) oldserver.Record {
			return oldserver.Record{Name: name, TTL: 14400, Type: kind, Data: data}
		}
		b.over.zones[a.Domain] = &oldserver.Zone{Name: a.Domain, Serial: 1, Records: []oldserver.Record{
			r(a.Domain, "A", "192.0.2.7"), r("www."+a.Domain, "CNAME", a.Domain+"."), r(a.Domain, "MX", "0", a.Domain+"."), r("cpanel."+a.Domain, "A", "192.0.2.7"), r(a.Domain, "TXT", "v=spf1 ip4:192.0.2.7 ~all"),
			r("default._domainkey."+a.Domain, "TXT", "v=DKIM1; k=rsa; p=x"), // it came along
		}}
	}
	b.confirmed(s, id)
	b.exec(`UPDATE old_servers SET at_once = 5`)
	b.both.found = &comparison.Result{}
	for _, a := range accounts {
		b.both.found.Sites = append(b.both.found.Sites, comparison.Site{Host: a.Domain, Word: comparison.Same, Pages: []comparison.Pair{{Path: "/", Word: comparison.Same, New: comparison.Side{Status: 200}}}})
	}
	moves := b.here(s, id, users...)
	b.reported()
	b.steps(4)
	b.now = b.now.Add(time.Hour)
	return b, s, id, moves
}

// goes has the switches go on for some time, two seconds at a time.
func (b *bed) goes(last time.Duration) {
	b.t.Helper()
	for end := b.now.Add(last); b.now.Before(end); b.now = b.now.Add(2 * time.Second) {
		b.reportedAll()
		b.step()
	}
}

// reportedAll has the server say that it knows all of the projects.
func (b *bed) reportedAll() {
	b.t.Helper()
	b.reported()
	b.exec(`INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, observed_generation, state)
		SELECT $1::uuid, 'mail_domain'::text, id, generation, ''::bytea, 1::bigint, generation, 'ready'::text FROM mail_domains UNION ALL SELECT $1, 'account', id, generation, ''::bytea, 1::bigint, generation, 'ready' FROM hosting_accounts
		ON CONFLICT (node_id, kind, object_id) DO UPDATE SET observed_generation = excluded.observed_generation`, b.node)
}

func (b *bed) over1() string { return strings.Join(b.over.did, "; ") }

func (b *bed) sw(id string) *movesv1.GetSwitchResponse {
	b.t.Helper()
	res, err := switches{b.s}.GetSwitch(b.owner, &movesv1.GetSwitchRequest{Id: id})
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

// project says how the project of an account is: its sites, jobs and mail.
func (b *bed) project(user string) string {
	b.t.Helper()
	return b.text(`SELECT m.state || CASE WHEN a.arriving THEN ' arriving' ELSE '' END || ' closed=' || (SELECT count(*) FROM sites s WHERE s.account_id = a.id AND s.lock_sha256 IS NOT NULL)
		|| ' stopped=' || (SELECT count(*) FROM processes p WHERE p.account_id = a.id AND p.stopped) || ' led=' || array_to_string(a.led_from, ',') || ' mail=' || (SELECT count(*) FROM mail_domains d WHERE d.account_id = a.id AND d.led)
		FROM moves m JOIN hosting_accounts a ON a.id = m.account_id WHERE m.old_user = $1`, user)
}

func (b *bed) want(req *movesv1.SwitchOverRequest) *movesv1.SwitchOverResponse {
	b.t.Helper()
	res, err := switches{b.s}.SwitchOver(b.owner, req)
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

const (
	annasRecords = "anna.example 14400 A 192.0.2.7, anna.example 14400 MX 0 anna.example., anna.example 14400 TXT v=spf1 ip4:192.0.2.7 ~all, cpanel.anna.example 14400 A 192.0.2.7, default._domainkey.anna.example 14400 TXT v=DKIM1; k=rsa; p=x, www.anna.example 14400 CNAME anna.example."
	waitsHere    = "moved arriving closed=2 stopped=2 led= mail=0"
	liveHere     = "live closed=0 stopped=0 led=192.0.2.7 mail=1"
)

func TestSwitchOver(t *testing.T) {
	b, s, _, moves := newSwitchBed(t, busy())
	sws := switches{b.s}
	if got := b.project("anna"); got != waitsHere {
		t.Fatalf("before: %s", got)
	}

	// The records are read, and nothing is changed.
	if _, err := sws.ReadRecords(b.owner, &movesv1.ReadRecordsRequest{Ids: moves}); err != nil {
		t.Fatal(err)
	}
	b.goes(6 * time.Second)
	got := b.sw(moves[0])
	var changes []string
	for _, r := range got.GetRecords() {
		changes = append(changes, r.GetName()+" "+r.GetType()+": "+r.GetBefore()+" -> "+r.GetAfter())
	}
	if want := "anna.example A: 192.0.2.7 -> 203.0.113.5; anna.example TXT: v=spf1 ip4:192.0.2.7 ~all -> v=spf1 ip4:203.0.113.5 ip4:192.0.2.7 ~all"; strings.Join(changes, "; ") != want || b.over1() != "anna read" || got.GetSwitch().GetState() != movesv1.SwitchState_SWITCH_STATE_DONE || got.GetSwitch().GetReadAt() == nil || b.over.records("anna.example") != annasRecords {
		t.Errorf("read: %q, %s, %v", changes, b.over1(), got)
	}
	if len(got.GetObstacles()) != 0 || len(got.GetElsewhere()) != 0 || len(got.GetSites()) != 2 {
		t.Errorf("%v", got)
	}

	// A day before, others are to remember them for a shorter time.
	b.over.did = nil
	if _, err := sws.GetReady(b.owner, &movesv1.GetReadyRequest{Ids: moves}); err != nil {
		t.Fatal(err)
	}
	b.goes(10 * time.Second)
	got = b.sw(moves[0])
	if r := b.over.records("anna.example"); b.over1() != "anna read; anna records" || !strings.Contains(r, "anna.example 300 A 192.0.2.7") || !strings.Contains(r, "cpanel.anna.example 14400 A") ||
		got.GetSwitch().GetNoticedAt().AsTime().Sub(got.GetSwitch().GetReadyAt().AsTime()) != 4*time.Hour || len(got.GetRecords()) != 2 {
		t.Errorf("ready: %s, %s, %v", b.over1(), r, got)
	}

	// The switch. The last copy takes eight minutes, so the pause is made longer meanwhile.
	b.now = b.now.Add(24 * time.Hour)
	b.over.did, b.old.asked = nil, nil
	if res := b.want(&movesv1.SwitchOverRequest{Ids: moves}); len(res.GetIds()) != 1 || len(res.GetHeld()) != 0 {
		t.Fatalf("%v", res)
	}
	b.goes(12 * time.Second)
	if got := b.sw(moves[0]).GetSwitch(); !strings.HasPrefix(b.over1(), "anna read") || got.GetState() != movesv1.SwitchState_SWITCH_STATE_RUNNING {
		t.Errorf("%s, %v", b.over1(), got)
	}
	result := b.old.results["anna"]
	b.old.results["anna"] = nil // it takes a while from now on
	b.goes(30 * time.Second)
	if n := len(b.old.asked); n == 1 { // the first of the two copies
		b.old.results["anna"] = result
		b.goes(8 * time.Second)
		b.old.results["anna"] = nil
	}
	b.goes(8 * time.Minute)
	if got := b.sw(moves[0]).GetSwitch(); got.GetStep() != movesv1.SwitchStep_SWITCH_STEP_LAST_COPY || b.over1() != "anna read; anna pause 600; anna still 600; anna still 600" || b.project("anna") != "moving arriving closed=2 stopped=2 led= mail=0" {
		t.Fatalf("the last copy: %s, %v, %s", b.over1(), got, b.project("anna"))
	}
	b.old.results["anna"] = result
	b.goes(40 * time.Second)
	got = b.sw(moves[0])
	if b.over1() != "anna read; anna pause 600; anna still 600; anna still 600; anna still 3600 answers anna.example; anna lead 203.0.113.5 anna.example; anna records" {
		t.Errorf("it did %s", b.over1())
	}
	if w := got.GetSwitch(); w.GetState() != movesv1.SwitchState_SWITCH_STATE_DONE || w.GetProblem() != "" || len(w.GetNotes()) != 0 || !w.GetHere() || !w.GetLed() || w.GetSwitchedAt() == nil || w.GetPaused().AsDuration() < 8*time.Minute || w.GetPaused().AsDuration() > 10*time.Minute {
		t.Errorf("%v", w)
	}
	if got := b.project("anna"); got != liveHere {
		t.Errorf("after: %s", got)
	}
	if r := b.over.records("anna.example"); !strings.Contains(r, "anna.example 300 A 203.0.113.5") || !strings.Contains(r, "v=spf1 ip4:203.0.113.5 ip4:192.0.2.7 ~all") || !strings.Contains(r, "cpanel.anna.example 14400 A 192.0.2.7") {
		t.Errorf("records: %s", r)
	}
	mail := b.old.asked[len(b.old.asked)-1]
	if len(b.old.asked) != 3 || !mail.GetMailOnly() || !mail.GetAgain() || len(mail.GetMailboxes()) != 2 || len(mail.GetDatabases()) != 0 || mail.GetMailboxes()[0].GetRules() != "" {
		t.Errorf("%d copies, the last mail: %v", len(b.old.asked), mail)
	}
	if n := b.text(`SELECT count(*)::text FROM audit_events WHERE action = 'moves.switched_over'`); n != "1" {
		t.Errorf("%s in the audit log", n)
	}

	// It is live. Nothing is fetched, and it is not switched over again.
	if res := b.want(&movesv1.SwitchOverRequest{Ids: moves}); len(res.GetIds()) != 0 || len(res.GetHeld()) != 1 || !strings.Contains(res.GetHeld()[0].GetWhy(), "live already") {
		t.Errorf("%v", res)
	}
	if _, err := s.FetchChanges(b.owner, &movesv1.FetchChangesRequest{Id: b.text(`SELECT id::text FROM old_servers`), Users: []string{"anna"}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a live project is overwritten: %v", err)
	}
	// The old server leads here: its sites would be compared with themselves.
	if got, err := b.s.CompareMoves(b.owner, &movesv1.CompareMovesRequest{Ids: moves}); err != nil || len(got.GetIds()) != 0 {
		t.Errorf("compared with itself: %v, %v", got, err)
	}

	// Back again.
	b.over.did = nil
	b.exec(`UPDATE sites SET led_at = now()`)
	if _, err := sws.GoBack(b.owner, &movesv1.GoBackRequest{Id: moves[0]}); err != nil {
		t.Fatal(err)
	}
	b.goes(30 * time.Second)
	got = b.sw(moves[0])
	if b.over1() != "anna read; anna free led; anna records" || b.project("anna") != waitsHere || b.over.records("anna.example") != annasRecords || got.GetSwitch().GetHere() || got.GetSwitch().GetBackAt() == nil || got.GetSwitch().GetState() != movesv1.SwitchState_SWITCH_STATE_DONE {
		t.Errorf("back: %s; %s; %s; %v", b.over1(), b.project("anna"), b.over.records("anna.example"), got.GetSwitch())
	}
	// What was written here since is not overwritten by itself.
	if o := got.GetObstacles(); len(o) == 0 || o[0].GetKind() != movesv1.SwitchObstacleKind_SWITCH_OBSTACLE_KIND_WAS_LIVE || !o[0].GetStops() {
		t.Errorf("%v", o)
	}
	server := b.text(`SELECT id::text FROM old_servers`)
	fetch := func(overwrite bool) error {
		_, err := s.FetchChanges(b.owner, &movesv1.FetchChangesRequest{Id: server, Users: []string{"anna"}, Overwrite: overwrite})
		return err
	}
	if err := fetch(false); err == nil || !strings.Contains(err.Error(), "were live here before somebody went back: anna") {
		t.Errorf("%v", err)
	}
	b.exec(`UPDATE old_servers SET nightly = true, night_at = NULL`)
	b.s.cfg.Location = time.UTC
	b.now = time.Date(b.now.Year(), b.now.Month(), b.now.Day()+1, 2, 0, 0, 0, time.UTC)
	b.goes(4 * time.Second)
	if got := b.project("anna"); got != waitsHere {
		t.Errorf("the night fetched it: %s", got)
	}
	if res := b.want(&movesv1.SwitchOverRequest{Ids: moves}); len(res.GetHeld()) != 1 || !strings.Contains(res.GetHeld()[0].GetWhy(), "would be overwritten") {
		t.Errorf("%v", res)
	}
	if err := fetch(true); err != nil {
		t.Error(err)
	}
	b.goes(20 * time.Second)
	b.now = b.now.Add(time.Hour)
	if res := b.want(&movesv1.SwitchOverRequest{Ids: moves, Overwrite: true}); len(res.GetIds()) != 1 {
		t.Errorf("%v", res)
	}
	b.goes(time.Minute)
	if got := b.project("anna"); got != liveHere || !b.sw(moves[0]).GetSwitch().GetHere() {
		t.Errorf("a second time: %s, %v", got, b.sw(moves[0]).GetSwitch())
	}

	// The old server is switched off: nobody comes by way of it any more.
	if _, err := s.ForgetOldServer(b.owner, &movesv1.ForgetOldServerRequest{Id: server}); err != nil {
		t.Fatal(err)
	}
	if got := b.project("anna"); got != "live closed=0 stopped=0 led= mail=0" {
		t.Errorf("forgotten: %s", got)
	}
}

// Whatever goes wrong before the project is open, the old site goes on, with its jobs.
func TestSwitchFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(b *bed)
		says string
		did  string
	}{
		{"the old server is away", func(b *bed) { b.over.says["read"] = "nobody answers" }, "Nobody answers.", "anna read"},
		{"it cannot be paused", func(b *bed) { b.over.says["pause"] = "no Apache" }, "The old site could not be paused. No Apache.", "anna read; anna pause 600; anna free"},
		{"the pause had ended", func(b *bed) { b.over.says["still"] = "the pause on the old server had ended" }, "The pause on the old server had ended.", "anna read; anna pause 600; anna still 3600 answers anna.example; anna free"},
		{"nothing can be fetched", func(b *bed) {
			b.old.results["anna"] = &agentv1.MoveResult{Problem: "the disk is full"}
		}, "What has changed on the old server could not be fetched. The disk is full.", "anna read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _, moves := newSwitchBed(t, busy())
			tc.set(b)
			b.want(&movesv1.SwitchOverRequest{Ids: moves})
			b.goes(time.Minute)
			got := b.sw(moves[0]).GetSwitch()
			if got.GetState() != movesv1.SwitchState_SWITCH_STATE_FAILED || got.GetProblem() != tc.says || b.over1() != tc.did || got.GetHere() || b.project("anna") != waitsHere || b.over.records("anna.example") != annasRecords {
				t.Errorf("%v; %s; %s; %s", got, b.over1(), b.project("anna"), b.over.records("anna.example"))
			}
		})
	}
}

// While the last copy is made, the pause has to hold, and the copy has to be whole.
func TestSwitchLastCopy(t *testing.T) {
	whole := &agentv1.MoveResult{Files: 3, Databases: []*agentv1.MovedDatabase{{Engine: "mariadb", Name: "anna_shop"}, {Engine: "mariadb", Name: "anna_odd", Problem: "it was broken before"}}}
	for _, tc := range []struct {
		name string
		do   func(b *bed)
		says string
	}{
		{"a database does not come", func(b *bed) {
			b.old.results["anna"] = &agentv1.MoveResult{Databases: []*agentv1.MovedDatabase{{Engine: "mariadb", Name: "anna_shop", Failed: 3}, {Engine: "mariadb", Name: "anna_odd", Problem: "it was broken before"}}}
		}, "The last copy is not whole: the database anna_shop did not come as it should."},
		{"the pause had ended meanwhile", func(b *bed) {
			b.over.says["still"] = "the pause on the old server had ended"
			b.goes(4 * time.Minute)
		}, "The pause on the old server had ended."},
		{"nobody could make it longer", func(b *bed) {
			b.over.says["still"], b.over.trouble = "nobody answers", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY
			b.goes(11 * time.Minute)
		}, pauseOver},
		{"our server is off", func(b *bed) {
			b.off = true
			b.goes(11 * time.Minute)
			b.off = false
		}, pauseOver},
		{"somebody cancels it", func(b *bed) {
			if _, err := (switches{b.s}).CancelSwitches(b.owner, &movesv1.CancelSwitchesRequest{Ids: []string{b.text(`SELECT move_id::text FROM switches`)}}); err != nil {
				b.t.Fatal(err)
			}
		}, cancelledText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _, moves := newSwitchBed(t, busy())
			b.old.results["anna"] = whole
			b.want(&movesv1.SwitchOverRequest{Ids: moves})
			for range 60 {
				if b.goes(2 * time.Second); b.sw(moves[0]).GetSwitch().GetStep() == movesv1.SwitchStep_SWITCH_STEP_PAUSE || strings.Contains(b.over1(), "pause") {
					break
				}
			}
			b.old.results["anna"] = nil
			b.goes(10 * time.Second)
			if got := b.sw(moves[0]).GetSwitch(); got.GetStep() != movesv1.SwitchStep_SWITCH_STEP_LAST_COPY {
				t.Fatalf("%v, %s", got, b.over1())
			}
			tc.do(b)
			b.goes(3 * time.Minute)
			got := b.sw(moves[0]).GetSwitch()
			if got.GetState() != movesv1.SwitchState_SWITCH_STATE_FAILED || !strings.HasPrefix(got.GetProblem(), tc.says) || !strings.HasSuffix(b.over1(), "anna free") || got.GetHere() || !strings.Contains(b.project("anna"), "arriving closed=2 stopped=2 led= mail=0") || b.over.records("anna.example") != annasRecords {
				t.Errorf("%v; %s; %s", got, b.over1(), b.project("anna"))
			}
		})
	}
}

// A suspended project goes with the others: its customer may pay one day, when the old server is gone. Its sites say here
// that they are not available, so nobody waits for them to answer.
func TestSwitchSuspended(t *testing.T) {
	for name, tc := range map[string]struct {
		before bool
		want   string
	}{"suspended before": {true, "suspended"}, "suspended meanwhile": {false, ""}} {
		t.Run(name, func(t *testing.T) {
			b, _, _, moves := newSwitchBed(t, busy())
			suspend := func() {
				b.exec(`INSERT INTO suspensions (account_id, kind, at, reason) SELECT id, 'staff', now(), 'x' FROM hosting_accounts`)
				b.exec(`UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'x'`)
			}
			if tc.before {
				suspend()
				b.exec(`DELETE FROM move_comparisons`)
			}
			var kinds []string
			for _, o := range b.sw(moves[0]).GetObstacles() {
				kinds = append(kinds, strings.ToLower(strings.TrimPrefix(o.GetKind().String(), "SWITCH_OBSTACLE_KIND_")))
				if o.GetStops() {
					t.Errorf("it stops: %s", o.GetText())
				}
			}
			if got := strings.Join(kinds, " "); got != tc.want {
				t.Errorf("before: %q", got)
			}
			if res := b.want(&movesv1.SwitchOverRequest{Ids: moves}); len(res.GetHeld()) != 0 {
				t.Fatalf("%v", res)
			}
			b.goes(4 * time.Second)
			if !tc.before {
				suspend()
			}
			b.goes(time.Minute)
			got := b.sw(moves[0]).GetSwitch()
			if got.GetState() != movesv1.SwitchState_SWITCH_STATE_DONE || got.GetProblem() != "" || !got.GetHere() || b.project("anna") != liveHere || strings.Contains(b.over1(), "answers") || !strings.Contains(b.over1(), "anna lead 203.0.113.5 anna.example") {
				t.Errorf("%v; %s; %s", got, b.over1(), b.project("anna"))
			}
			b.is("suspended", `SELECT (suspended_at IS NOT NULL)::text FROM hosting_accounts`, "true")
		})
	}
}

// The last copy is there, and our server has yet to open the project for us again, such as
// because it installs a version of PHP.
func TestSwitchWaitsForSites(t *testing.T) {
	b, _, _, moves := newSwitchBed(t, busy())
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	step := func() movesv1.SwitchStep { return b.sw(moves[0]).GetSwitch().GetStep() }
	for range 60 {
		if b.goes(2 * time.Second); step() == movesv1.SwitchStep_SWITCH_STEP_LAST_COPY {
			break
		}
	}
	b.exec(`UPDATE node_objects SET state = 'degraded', reason = 'Restoring' WHERE kind = 'site'`)
	b.goes(4 * time.Minute)
	if step() != movesv1.SwitchStep_SWITCH_STEP_CHECK || strings.Contains(b.over1(), "answer") {
		t.Fatalf("%v, %s", step(), b.over1())
	}
	b.exec(`UPDATE node_objects SET reason = 'Suspended' WHERE kind = 'site'`) // and nobody has suspended it
	b.goes(time.Minute)
	if step() != movesv1.SwitchStep_SWITCH_STEP_CHECK || strings.Contains(b.over1(), "answer") {
		t.Fatalf("a site that is said to be suspended: %v, %s", step(), b.over1())
	}
	b.exec(`UPDATE node_objects SET state = 'ready', reason = '' WHERE kind = 'site'`)
	b.goes(time.Minute)
	if got := b.sw(moves[0]).GetSwitch(); !got.GetHere() || got.GetState() != movesv1.SwitchState_SWITCH_STATE_DONE {
		t.Errorf("%v, %s", got, b.over1())
	}
}

// Once the project is open, there is one truth. What does not work then is tried again, by
// itself and by somebody.
func TestSwitchLeads(t *testing.T) {
	b, _, _, moves := newSwitchBed(t, busy())
	b.over.says["lead"], b.over.trouble = "nobody answers", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	b.goes(4 * time.Minute)
	if got := b.sw(moves[0]).GetSwitch(); got.GetStep() != movesv1.SwitchStep_SWITCH_STEP_LEAD || !got.GetHere() || b.project("anna") != liveHere || strings.Count(b.over1(), "anna lead") < 3 || strings.Contains(b.over1(), "free") {
		t.Fatalf("%v, %s, %s", got, b.over1(), b.project("anna"))
	}
	// Nobody can cancel that any more.
	if res, err := (switches{b.s}).CancelSwitches(b.owner, &movesv1.CancelSwitchesRequest{Ids: moves}); err != nil || len(res.GetIds()) != 0 {
		t.Errorf("%v, %v", res, err)
	}
	// It answers again, and does not lead visitors on. The records lead here all the same.
	delete(b.over.says, "lead")
	b.over.unled = true
	b.goes(2 * time.Minute)
	got := b.sw(moves[0]).GetSwitch()
	if got.GetState() != movesv1.SwitchState_SWITCH_STATE_FAILED || got.GetProblem() != notLed || !slices.Equal(got.GetNotes(), []string{"Nobody gets there."}) || got.GetLed() || got.GetPaused() != nil || !strings.Contains(b.over.records("anna.example"), "A 203.0.113.5") {
		t.Errorf("%v, %s", got, b.over.records("anna.example"))
	}
	b.over.unled, b.over.did = false, nil
	if _, err := (switches{b.s}).LeadAgain(b.owner, &movesv1.LeadAgainRequest{Id: moves[0]}); err != nil {
		t.Fatal(err)
	}
	b.goes(20 * time.Second)
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_DONE || !got.GetLed() || len(got.GetNotes()) != 0 || got.GetPaused().AsDuration() < 3*time.Minute || b.over1() != "anna read; anna lead 203.0.113.5 anna.example" {
		t.Errorf("%v, %s", got, b.over1())
	}

	// Going back begins only if the old server can be reached.
	b.over.says["read"] = "nobody answers"
	if _, err := (switches{b.s}).GoBack(b.owner, &movesv1.GoBackRequest{Id: moves[0]}); err != nil {
		t.Fatal(err)
	}
	b.goes(20 * time.Second)
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_FAILED || !got.GetHere() || b.project("anna") != liveHere {
		t.Errorf("%v, %s", got, b.project("anna"))
	}
	// If it breaks off in the middle, the rest is done when it answers.
	delete(b.over.says, "read")
	b.over.says["free"] = "nobody answers"
	if _, err := (switches{b.s}).GoBack(b.owner, &movesv1.GoBackRequest{Id: moves[0]}); err != nil {
		t.Fatal(err)
	}
	b.goes(3 * time.Minute)
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_RUNNING || b.project("anna") != waitsHere {
		t.Errorf("%v, %s", got, b.project("anna"))
	}
	delete(b.over.says, "free")
	b.goes(2 * time.Minute)
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_DONE || got.GetHere() || b.over.records("anna.example") != annasRecords {
		t.Errorf("%v, %s", got, b.over.records("anna.example"))
	}
}

// An agent that starts anew forgets what it was asked, and is asked again.
func TestSwitchAgentRestarts(t *testing.T) {
	b, _, _, moves := newSwitchBed(t, busy())
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	for range 40 {
		b.over.forgets = len(b.over.did)%2 == 1
		b.goes(4 * time.Second)
	}
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_DONE || b.project("anna") != liveHere {
		t.Errorf("%v, %s, %s", got, b.project("anna"), b.over1())
	}
}

// Many go one after the other, at their time. After three that did not work, the others wait
// for a person.
func TestSwitchMany(t *testing.T) {
	var people []cpmovetest.Account
	for _, n := range []string{"anna", "bert", "carl", "dora", "emil"} {
		people = append(people, person(n, n+".example"))
	}
	b, _, server, moves := newSwitchBed(t, people...)
	sws := switches{b.s}
	at := timestamppb.New(b.now.Add(2 * time.Hour))
	for _, bad := range []*movesv1.SwitchOverRequest{{}, {Ids: []string{"x"}}, {Ids: moves, NotBefore: timestamppb.New(b.now.Add(-time.Hour))}, {Ids: moves, NotBefore: timestamppb.New(b.now.Add(100 * 24 * time.Hour))}} {
		if _, err := sws.SwitchOver(b.owner, bad); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	if res := b.want(&movesv1.SwitchOverRequest{Ids: moves, NotBefore: at}); len(res.GetIds()) != 5 {
		t.Fatalf("%v", res)
	}
	// Reading the records does not take it back.
	if _, err := sws.ReadRecords(b.owner, &movesv1.ReadRecordsRequest{Ids: moves}); err != nil {
		t.Fatal(err)
	}
	b.goes(10 * time.Second)
	if w := b.sw(moves[0]).GetSwitch(); len(b.over.did) != 0 || w.GetState() != movesv1.SwitchState_SWITCH_STATE_WAITING || !w.GetNotBefore().AsTime().Equal(at.AsTime()) {
		t.Fatalf("%s, %v", b.over1(), w)
	}
	if res, err := sws.CancelSwitches(b.owner, &movesv1.CancelSwitchesRequest{Ids: moves[4:]}); err != nil || len(res.GetIds()) != 1 {
		t.Errorf("%v, %v", res, err)
	}
	b.now = at.AsTime()
	b.exec(`UPDATE old_servers SET at_once = 2`)
	b.goes(4 * time.Second)
	if strings.Contains(b.over1(), "carl") || !strings.Contains(b.over1(), "anna") || !strings.Contains(b.over1(), "bert") {
		t.Errorf("two at once: %s", b.over1())
	}
	b.goes(4 * time.Minute)
	for i, n := range []string{"anna", "bert", "carl", "dora"} {
		if got := b.project(n); !strings.HasPrefix(got, "live closed=0") || !b.sw(moves[i]).GetSwitch().GetHere() {
			t.Errorf("%s: %s, %v", n, got, b.sw(moves[i]).GetSwitch())
		}
	}
	var order []string
	for _, d := range b.over.did {
		if u, _, _ := strings.Cut(d, " "); !slices.Contains(order, u) {
			order = append(order, u)
		}
	}
	if !slices.Equal(order, []string{"anna", "bert", "carl", "dora"}) {
		t.Errorf("their order: %q", order)
	}
	if got := b.project("emil"); !strings.HasPrefix(got, "moved arriving") {
		t.Errorf("the one that was cancelled: %s", got)
	}
	if server == "" {
		t.Error("no server")
	}
}

func TestSwitchesAreHeld(t *testing.T) {
	var people []cpmovetest.Account
	for _, n := range []string{"anna", "bert", "carl", "dora"} {
		people = append(people, person(n, n+".example"))
	}
	b, s, server, moves := newSwitchBed(t, people...)
	b.exec(`UPDATE old_servers SET at_once = 1`)
	b.over.says["pause"] = "no Apache"
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	b.goes(5 * time.Minute)
	if strings.Contains(b.over1(), "dora") || !strings.Contains(b.over1(), "carl free") || !b.server(s, server).GetServer().GetSwitchesHeld() || b.sw(moves[3]).GetSwitch().GetState() != movesv1.SwitchState_SWITCH_STATE_WAITING {
		t.Errorf("%s, %v", b.over1(), b.sw(moves[3]).GetSwitch())
	}
	delete(b.over.says, "pause")
	if _, err := (switches{b.s}).GoOnWithSwitches(b.owner, &movesv1.GoOnWithSwitchesRequest{OldServerId: server}); err != nil {
		t.Fatal(err)
	}
	b.goes(time.Minute)
	if !b.sw(moves[3]).GetSwitch().GetHere() || b.server(s, server).GetServer().GetSwitchesHeld() {
		t.Errorf("%v", b.sw(moves[3]).GetSwitch())
	}
	if _, err := (switches{b.s}).GoOnWithSwitches(b.owner, &movesv1.GoOnWithSwitchesRequest{OldServerId: server}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("nothing waits: %v", err)
	}
}

// After Innkeeper was put back from a backup, it does not know how far a switch had come.
func TestSwitchesAfterRestore(t *testing.T) {
	b, _, _, moves := newSwitchBed(t, busy())
	b.over.slow = "pause"
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	b.goes(20 * time.Second)
	if err := b.st.Queries().HoldMoves(t.Context()); err != nil {
		t.Fatal(err)
	}
	n := len(b.over.did)
	b.goes(20 * time.Second)
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_FAILED || !strings.Contains(got.GetProblem(), "put back from a backup") || len(b.over.did) != n {
		t.Errorf("%v, %s", got, b.over1())
	}
}

func TestSwitchObstacles(t *testing.T) {
	b, _, server, moves := newSwitchBed(t, busy())
	kinds := func() string {
		var out []string
		for _, o := range b.sw(moves[0]).GetObstacles() {
			k := strings.ToLower(strings.TrimPrefix(o.GetKind().String(), "SWITCH_OBSTACLE_KIND_"))
			if o.GetStops() {
				k += "!"
			}
			if out = append(out, k); o.GetText() == "" || strings.Contains(o.GetText(), "%!") {
				b.t.Errorf("%s says %q", k, o.GetText())
			}
		}
		return strings.Join(out, " ")
	}
	if got := kinds(); got != "" {
		t.Errorf("at first: %s", got)
	}
	b.exec(`UPDATE move_comparisons SET word = 'worse'`)
	b.exec(`UPDATE installation SET answers = '{}'`)
	b.exec(`UPDATE hosting_accounts SET suspended_at = now(), suspended_for = 'x'`)
	b.now = b.now.Add(4 * 24 * time.Hour)
	if got := kinds(); got != "suspended no_address! worse! long_ago" {
		t.Errorf("then: %s", got)
	}
	if res := b.want(&movesv1.SwitchOverRequest{Ids: moves}); len(res.GetIds()) != 0 || len(res.GetHeld()) != 1 || strings.Count(res.GetHeld()[0].GetWhy(), ".") < 2 || strings.Contains(res.GetHeld()[0].GetWhy(), "suspended") {
		t.Errorf("%v", res)
	}
	b.exec(`DELETE FROM move_comparisons`)
	b.exec(`UPDATE hosting_accounts SET suspended_at = NULL, suspended_for = ''`)
	b.exec(`UPDATE installation SET answers = '{"identity": {"publicIpv4": "203.0.113.5"}}'`)
	b.exec(`UPDATE moves SET again_result = '{"databases": [{"name": "anna_shop", "problem": "x"}]}'`)
	if got := kinds(); got != "not_compared not_fetched long_ago" {
		t.Errorf("last: %s", got)
	}

	// While it is switched over, nothing else is done with it.
	b.over.slow = "pause"
	b.want(&movesv1.SwitchOverRequest{Ids: moves})
	b.goes(time.Minute)
	for name, err := range map[string]error{
		"go live": func() error { _, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: moves[0]}); return err }(),
		"give up": func() error { _, err := b.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: moves[0]}); return err }(),
		"go back": func() error {
			_, err := (switches{b.s}).GoBack(b.owner, &movesv1.GoBackRequest{Id: moves[0]})
			return err
		}(),
		"forget it": func() error {
			_, err := (oldServers{b.s}).ForgetOldServer(b.owner, &movesv1.ForgetOldServerRequest{Id: server})
			return err
		}(),
		"get ready ": func() error {
			_, err := (switches{b.s}).GetReady(b.owner, &movesv1.GetReadyRequest{Ids: moves})
			return err
		}(),
	} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "being switched over") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What our server never answers ends some time, and the old site goes on.
	b.goes(25 * time.Minute)
	if got := b.sw(moves[0]).GetSwitch(); got.GetState() != movesv1.SwitchState_SWITCH_STATE_FAILED || !strings.HasSuffix(b.over1(), "anna free") {
		t.Errorf("%v, %s", got, b.over1())
	}
}
