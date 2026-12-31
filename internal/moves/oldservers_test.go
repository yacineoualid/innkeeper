// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
)

const (
	oneKey   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	otherKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGhQvyl9rTY6cBK9KQ5yJjhS1ddL9mXcRkh3E4WnWkqI"
	oneSum   = "SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU"
)

// oldBed is what the made-up agent finds on an old server.
type oldBed struct {
	hostKey string
	// trouble and problem are what goes wrong with every way there.
	trouble agentv1.OldServerTrouble
	problem string
	list    *oldserver.List
	// accounts are what comes when one of them is packed.
	accounts map[string]cpmovetest.Account
	// looks and moves are what the agent does, by their IDs, and results what came of a
	// project's last move; without one, it goes on.
	looks   map[string]string
	moves   map[string]*agentv1.StartMoveRequest
	results map[string]*agentv1.MoveResult
	asked   []*agentv1.StartMoveRequest
	servers []*agentv1.OldServer
	free    uint64
	// slow has looks go on.
	slow      bool
	forgotten []string
	deleted   []string
}

func (b *bed) oldAgent(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	o := &b.old
	switch {
	case req.GetReadDiskSpace() != nil:
		if o.free == 0 {
			return no(agentv1.AgentError_CODE_FAILED, "it does not say")
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadDiskSpace{ReadDiskSpace: &agentv1.ReadDiskSpaceResponse{FreeBytes: o.free, SizeBytes: 100 << 30}}}
	case req.GetMeetOldServer() != nil:
		out := &agentv1.MeetOldServerResponse{Key: "ssh-ed25519 OURS", HostKey: o.hostKey, Software: "OpenSSH_8.0", From: "203.0.113.5"}
		if o.problem != "" {
			out = &agentv1.MeetOldServerResponse{Key: "ssh-ed25519 OURS", Problem: o.problem, Trouble: o.trouble}
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_MeetOldServer{MeetOldServer: out}}
	case req.GetStartOldServerList() != nil:
		o.servers = append(o.servers, req.GetStartOldServerList().GetServer())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartOldServerList{StartOldServerList: &agentv1.StartOldServerListResponse{}}}
	case req.GetReadOldServerList() != nil:
		out := &agentv1.ReadOldServerListResponse{Done: true, Problem: o.problem, Trouble: o.trouble}
		if o.problem == "" {
			out.List = zipped(o.list)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadOldServerList{ReadOldServerList: out}}
	case req.GetForgetOldServer() != nil:
		o.forgotten = append(o.forgotten, req.GetForgetOldServer().GetId())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ForgetOldServer{ForgetOldServer: &agentv1.ForgetOldServerResponse{}}}
	case req.GetDeleteArrival().GetFrom() != nil:
		o.deleted = append(o.deleted, req.GetDeleteArrival().GetFrom().GetUser())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalResponse{}}}
	case req.GetStartLook().GetFrom() != nil:
		q := req.GetStartLook()
		o.servers = append(o.servers, q.GetFrom().GetServer())
		o.looks[q.GetId()] = q.GetFrom().GetUser()
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartLook{StartLook: &agentv1.StartLookResponse{}}}
	case o.looks[req.GetReadLook().GetId()] != "":
		return b.oldLook(o.looks[req.GetReadLook().GetId()], req.GetReadLook().GetContents())
	case req.GetStartMove().GetFrom() != nil:
		q := req.GetStartMove()
		o.asked = append(o.asked, q)
		o.moves[q.GetId()] = q
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartMove{StartMove: &agentv1.StartMoveResponse{}}}
	case o.moves[req.GetReadMove().GetId()] != nil:
		out := &agentv1.ReadMoveResponse{Result: o.results[req.GetReadMove().GetAccount()], At: "files"}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadMove{ReadMove: out}}
	}
	return nil
}

func (b *bed) oldLook(user string, contents bool) *agentv1.AgentResponse {
	out := &agentv1.ReadLookResponse{Done: true}
	a, ok := b.old.accounts[user]
	switch {
	case b.old.slow:
		out.Done, out.At, out.BytesRead = false, "fetching", 5
	case b.old.problem != "":
		out.Problem, out.Trouble = b.old.problem, b.old.trouble
	case !ok:
		out.Problem, out.Trouble = "the old server has no account "+user+" any more", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE
	default:
		var f bytes.Buffer
		if err := a.Write(&f, "x", false); err != nil {
			b.t.Fatal(err)
		}
		r, err := cpmove.Stream(&f)
		if err != nil {
			b.t.Fatal(err)
		}
		m, c, err := r.ReadAll(cpmove.Limits{})
		if err != nil {
			b.t.Fatal(err)
		}
		if out.Manifest = zipped(m); contents {
			out.Contents, out.Manifest = zipped(c), nil
		}
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadLook{ReadLook: out}}
}

// person is an account like anna, with names of its own.
func person(user, domain string) cpmovetest.Account {
	return cpmovetest.Account{
		User: user, Domain: domain, PHP: "ea-php82", Contact: "x@example.org", Plan: "small", Owner: "root", Home: "/home2/" + user, MySQL8: true,
		Databases: []cpmovetest.Database{{Name: "shop", Password: "secret", Rows: 3}},
	}
}

// newOldBed is a control plane with an old server that has these accounts.
func newOldBed(t *testing.T, accounts ...cpmovetest.Account) (*bed, oldServers, string) {
	t.Helper()
	b := newBed(t)
	b.old = oldBed{hostKey: oneKey, list: &oldserver.List{Panel: "cPanel", Version: "11.130", System: "AlmaLinux 8.10"}, accounts: map[string]cpmovetest.Account{}, looks: map[string]string{}, moves: map[string]*agentv1.StartMoveRequest{}, results: map[string]*agentv1.MoveResult{}}
	for _, a := range accounts {
		b.old.accounts[a.User] = a
		b.old.list.Accounts = append(b.old.list.Accounts, oldserver.Account{User: a.User, Domain: a.Domain, Package: a.Plan, Owner: a.Owner, Bytes: 1 << 30, PHP: []string{"8.2"}, Mail: "maildir"})
	}
	b.old.list.Packages = []oldserver.Package{{Name: "small", DiskMB: 5120, TrafficMB: -1, Addons: 2, Aliases: 1, Subdomains: 3, Mailboxes: 10, MailboxMB: -1, Databases: 4, FTP: -1, MailHour: 100}}
	s := oldServers{b.s}
	res, err := s.ConnectOldServer(b.owner, &movesv1.ConnectOldServerRequest{NodeId: b.node.String(), Host: " Old.example. "})
	if err != nil {
		t.Fatal(err)
	}
	return b, s, res.GetServer().GetId()
}

// confirmed has somebody compare the key, and the list made.
func (b *bed) confirmed(s oldServers, id string) {
	b.t.Helper()
	if _, err := s.ConfirmOldServer(b.owner, &movesv1.ConfirmOldServerRequest{Id: id, Fingerprint: oneSum}); err != nil {
		b.t.Fatal(err)
	}
	b.step()
	b.step()
}

func (b *bed) server(s oldServers, id string) *movesv1.GetOldServerResponse {
	b.t.Helper()
	res, err := s.GetOldServer(b.owner, &movesv1.GetOldServerRequest{Id: id})
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

// states are the accounts with the states of their moves.
func (b *bed) states(s oldServers, id string) string {
	b.t.Helper()
	var out []string
	for _, a := range b.server(s, id).GetAccounts() {
		state := "-"
		if a.GetMove() != nil {
			state = strings.ToLower(strings.TrimPrefix(a.GetMove().GetState().String(), "MOVE_STATE_"))
			if a.GetMove().GetAgain() {
				state += "+"
			}
		}
		out = append(out, a.GetUser()+" "+state)
	}
	return strings.Join(out, ", ")
}

func (b *bed) steps(n int) {
	b.t.Helper()
	for range n {
		b.step()
	}
}

func TestConnectOldServer(t *testing.T) {
	b, s, id := newOldBed(t, person("anna", "anna.example"))
	got := b.server(s, id).GetServer()
	if got.GetHost() != "Old.example" || got.GetPort() != 22 || got.GetFingerprint() != oneSum || got.GetKeyKind() != "ED25519" || got.GetConfirmedAt() != nil || got.GetNodeName() != "main" ||
		got.GetKeyLine() != `restrict,from="203.0.113.5" ssh-ed25519 OURS innkeeper` || got.GetAtOnce() != 2 {
		t.Errorf("%v", got)
	}
	code := func(what string, err error, want connect.Code) {
		t.Helper()
		if connect.CodeOf(err) != want {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err := s.ConnectOldServer(b.owner, &movesv1.ConnectOldServerRequest{NodeId: b.node.String(), Host: "OLD.example"})
	code("the same twice", err, connect.CodeAlreadyExists)
	for _, host := range []string{"", "127.0.0.1", "old example", "-oX=y"} {
		_, err := s.ConnectOldServer(b.owner, &movesv1.ConnectOldServerRequest{NodeId: b.node.String(), Host: host})
		code(host, err, connect.CodeInvalidArgument)
	}
	_, err = s.ConnectOldServer(b.owner, &movesv1.ConnectOldServerRequest{NodeId: uuid.NewString(), Host: "x.example"})
	code("no server of ours", err, connect.CodeNotFound)

	// Nothing goes on before somebody has compared the key.
	_, err = s.LookAtOldServer(b.owner, &movesv1.LookAtOldServerRequest{Id: id})
	code("a look before", err, connect.CodeFailedPrecondition)
	_, err = s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}})
	code("accounts before", err, connect.CodeFailedPrecondition)
	_, err = s.ConfirmOldServer(b.owner, &movesv1.ConfirmOldServerRequest{Id: id, Fingerprint: "SHA256:x"})
	code("another fingerprint", err, connect.CodeFailedPrecondition)
	b.step()
	if len(b.old.servers) != 0 {
		t.Error("the agent went there before")
	}
	b.confirmed(s, id)
	if h := b.old.servers[0].GetHostKey(); h != oneKey {
		t.Errorf("the agent was told of the key %q", h)
	}
	l := b.server(s, id)
	if m := l.GetServer(); m.GetConfirmedAt() == nil || m.GetLooking() || m.GetPanel() != "cPanel 11.130" || m.GetAccounts() != 1 || m.GetLookedAt() == nil {
		t.Errorf("%v", m)
	}
	if len(l.GetAccounts()) != 1 || l.GetAccounts()[0].GetDomain() != "anna.example" || len(l.GetPackages()) != 1 || l.GetPackages()[0].GetMailboxes() != 10 || l.GetPackages()[0].GetAccounts() != 1 {
		t.Errorf("%v", l)
	}

	// Another key answers by now: that has to be compared, too.
	b.old.hostKey = otherKey
	met, err := s.MeetOldServer(b.owner, &movesv1.MeetOldServerRequest{Id: id})
	if err != nil || met.GetServer().GetConfirmedAt() != nil || met.GetServer().GetFingerprint() == oneSum {
		t.Errorf("%v, %v", met, err)
	}
	b.old.hostKey = oneKey
	if _, err := s.MeetOldServer(b.owner, &movesv1.MeetOldServerRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	b.confirmed(s, id)

	// It does not answer. The list of before stays.
	b.old.problem, b.old.trouble = "the old server does not answer", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY
	if _, err := s.LookAtOldServer(b.owner, &movesv1.LookAtOldServerRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	b.steps(2)
	if m := b.server(s, id).GetServer(); m.GetTrouble() != movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY || m.GetProblem() != "The old server does not answer." || m.GetAccounts() != 1 || m.GetConfirmedAt() == nil {
		t.Errorf("%v", m)
	}
	list, err := s.ListOldServers(b.owner, &movesv1.ListOldServersRequest{})
	if err != nil || len(list.GetServers()) != 1 {
		t.Errorf("%v, %v", list, err)
	}

	// One that has never answered can be there, too, and says what is wrong.
	res, err := s.ConnectOldServer(b.owner, &movesv1.ConnectOldServerRequest{NodeId: b.node.String(), Host: "192.0.2.9", Port: 2222})
	if err != nil || res.GetServer().GetTrouble() != movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY || res.GetServer().GetFingerprint() != "" || res.GetServer().GetKeyLine() != "restrict ssh-ed25519 OURS innkeeper" {
		t.Errorf("%v, %v", res, err)
	}
	// Our own server is away: nothing is written down.
	b.off = true
	_, err = s.ConnectOldServer(b.owner, &movesv1.ConnectOldServerRequest{NodeId: b.node.String(), Host: "third.example"})
	code("our own server is away", err, connect.CodeFailedPrecondition)
	if n := b.text(`SELECT count(*)::text FROM old_servers`); n != "2" {
		t.Errorf("%s servers", n)
	}
}

func TestKeyLine(t *testing.T) {
	b, s, id := newOldBed(t)
	for _, c := range []struct{ from, ipv4, want string }{
		{"203.0.113.5", "", `restrict,from="203.0.113.5" K innkeeper`},
		{"203.0.113.5", "203.0.113.99", `restrict,from="203.0.113.5" K innkeeper`},
		{"10.0.0.5", "", `restrict K innkeeper`}, // it may be seen as another one
		{"10.0.0.5", "203.0.113.99", `restrict,from="10.0.0.5,203.0.113.99" K innkeeper`},
		{"100.64.3.2", "", `restrict K innkeeper`},
		{"2001:db8::5", "", `restrict,from="2001:db8::5" K innkeeper`},
		{"", "", `restrict K innkeeper`},
	} {
		r, err := s.row(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		r.OldServer.PublicKey, r.OldServer.FromAddress = "K", c.from
		if got := keyLine(r.OldServer, c.ipv4, ""); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
	_ = b
}

func TestPackages(t *testing.T) {
	x := person("other", "other.example")
	x.Plan = "Large one"
	b, s, id := newOldBed(t, person("anna", "anna.example"), x)
	b.confirmed(s, id)
	_, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna", "other"}})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "which plan the accounts of these packages get: Large one, small") {
		t.Errorf("without plans: %v", err)
	}
	made, err := s.MakePlans(b.owner, &movesv1.MakePlansRequest{Id: id, Packages: []string{"small"}})
	if err != nil || !slices.Equal(made.GetPlanNames(), []string{"small"}) {
		t.Fatalf("%v, %v", made, err)
	}
	if got := b.text(`SELECT string_agg(kind || ' ' || coalesce(most::text, '-'), ', ' ORDER BY kind COLLATE "C") FROM plan_limits`); got != "cpu 100, databases 4, direct_mail 0, disk_space 5368709120, domains 7, mail_recipients 100, mailboxes 10, memory 1073741824, processes 100, sites 6" {
		t.Errorf("the plan's limits: %s", got)
	}
	// Again, it is there already.
	if made, err = s.MakePlans(b.owner, &movesv1.MakePlansRequest{Id: id, Packages: []string{"small"}}); err != nil || len(made.GetPlanNames()) != 0 {
		t.Errorf("%v, %v", made, err)
	}
	// A plan of the same name that has nothing to do with it is not taken. One that somebody
	// gave more memory is.
	b.exec(`UPDATE plan_limits SET most = 7 WHERE kind = 'databases'`)
	if made, err = s.MakePlans(b.owner, &movesv1.MakePlansRequest{Id: id, Packages: []string{"small"}}); err != nil || !slices.Equal(made.GetPlanNames(), []string{"small from Old.example"}) || b.server(s, id).GetPackages()[1].GetPlanName() != "small from Old.example" {
		t.Errorf("%v, %v", made, err)
	}
	b.exec(`UPDATE plan_limits SET most = 2147483648 WHERE kind = 'memory'`)
	if made, err = s.MakePlans(b.owner, &movesv1.MakePlansRequest{Id: id, Packages: []string{"small"}}); err != nil || len(made.GetPlanNames()) != 0 {
		t.Errorf("%v, %v", made, err)
	}
	if _, err := s.MakePlans(b.owner, &movesv1.MakePlansRequest{Id: id, Packages: []string{"Large one"}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a package that nobody knows: %v", err)
	}
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "Large one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "Large one", PlanId: uuid.NewString()}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a plan that is not there: %v", err)
	}
	p := b.server(s, id).GetPackages()
	if len(p) != 2 || !p[0].GetWithoutPlan() || p[1].GetPlanName() != "small from Old.example" || p[1].GetWithoutPlan() {
		t.Errorf("%v", p)
	}
	res, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna", "other", "nobody"}, TimeZone: "Europe/Paris"})
	if err != nil || !slices.Equal(res.GetUsers(), []string{"anna", "other"}) {
		t.Fatalf("%v, %v", res, err)
	}
	if got := b.text(`SELECT string_agg(old_user || ' ' || (choices ? 'planId') || ' ' || (choices->>'timeZone'), ', ' ORDER BY old_user) FROM moves`); got != "anna true Europe/Paris, other false Europe/Paris" {
		t.Errorf("chosen: %s", got)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("twice: %v", err)
	}
}

// TestQueue brings four accounts, two at a time.
func TestQueue(t *testing.T) {
	odd := person("bert", "bert.example")
	odd.Addons = []string{"anna.example"} // anna has it already
	b, s, id := newOldBed(t, person("anna", "anna.example"), odd, person("carl", "carl.example"), person("dora", "dora.example"))
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	b.old.slow = true
	users := []string{"anna", "bert", "carl", "dora"}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: users}); err != nil {
		t.Fatal(err)
	}
	b.steps(3)
	if got := b.states(s, id); got != "anna looking, bert looking, carl waiting, dora waiting" {
		t.Fatalf("at first: %s", got)
	}
	if m := b.server(s, id).GetAccounts()[0].GetMove(); m.GetAt() != "fetching" || m.GetBytesRead() != 5 || m.GetOldServerHost() != "Old.example" {
		t.Errorf("%v", m)
	}
	b.old.slow = false
	b.steps(6)
	// anna is a project by now. bert has something to decide, and carl goes on in its place.
	if got := b.states(s, id); got != "anna moving, bert looked, carl moving, dora waiting" {
		t.Errorf("then: %s", got)
	}
	if got := b.text(`SELECT held || ' ' || arriving FROM hosting_accounts WHERE name = 'anna'`); got != "true true" {
		t.Errorf("anna: %s", got)
	}
	q := b.old.asked[0]
	if q.GetAccount() != "anna" || q.GetName() != "" || q.GetFrom().GetUser() != "anna" || q.GetFrom().GetServer().GetHostKey() != oneKey || q.GetAgain() || len(q.GetDatabases()) != 1 {
		t.Errorf("the agent was asked for %v", q)
	}
	// Only one that waits for somebody says so: whoever counts how far it is would take it for the end.
	counts := func() string {
		var out []string
		for _, c := range b.server(s, id).GetServer().GetCounts() {
			out = append(out, fmt.Sprintf("%s %d", strings.ToLower(strings.TrimPrefix(c.GetState().String(), "MOVE_STATE_")), c.GetAccounts()))
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	if got := counts(); got != "looked 1, moving 2, waiting 1" {
		t.Errorf("counts: %s", got)
	}
	b.exec(`UPDATE moves SET by_itself = true WHERE old_user = 'bert'`)
	if got := b.states(s, id) + "; " + counts(); got != "anna moving, bert looking, carl moving, dora waiting; looking 1, moving 2, waiting 1" {
		t.Errorf("while it goes on by itself: %s", got)
	}
	b.exec(`UPDATE moves SET by_itself = false WHERE old_user = 'bert'`)
	// Somebody decides about bert, as with an archive.
	bert := b.server(s, id).GetAccounts()[1].GetMove()
	list := b.get(bert.GetId(), nil)
	if !list.GetUndecided() || !strings.Contains(lines(list), "MOVE_WORD_DECIDE anna.example") {
		t.Errorf("bert's list:\n%s", lines(list))
	}
	if _, err := b.s.StartMove(b.owner, &movesv1.StartMoveRequest{Id: bert.GetId(), Choices: &movesv1.MoveChoices{LeaveOut: []string{"anna.example"}}}); err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		b.old.results[u] = &agentv1.MoveResult{Files: 3}
	}
	b.steps(8)
	if got := b.states(s, id); got != "anna moved, bert moved, carl moved, dora moved" {
		t.Errorf("at last: %s", got)
	}
	if got := b.text(`SELECT string_agg(name || ' ' || held || ' ' || arriving, ', ' ORDER BY name) FROM hosting_accounts`); got != "anna false true, bert false true, carl false true, dora false true" {
		t.Errorf("projects: %s", got)
	}
	if c := b.server(s, id).GetServer().GetCounts(); len(c) != 1 || c[0].GetState() != movesv1.MoveState_MOVE_STATE_MOVED || c[0].GetAccounts() != 4 {
		t.Errorf("counts: %v", c)
	}
	if got := b.text(`SELECT string_agg(action || ' ' || (details->>'accounts'), ', ') FROM audit_events WHERE action = 'moves.accounts_queued'`); got != "moves.accounts_queued anna, bert, carl, dora" {
		t.Errorf("the audit log: %s", got)
	}
}

// TestFetchChanges does it again until the project is live.
func TestFetchChanges(t *testing.T) {
	b, s, id := newOldBed(t, person("anna", "anna.example"))
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}}); err != nil {
		t.Fatal(err)
	}
	again := func() error {
		_, err := s.FetchChanges(b.owner, &movesv1.FetchChangesRequest{Id: id, Users: []string{"anna"}})
		return err
	}
	if err := again(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("before it is here: %v", err)
	}
	verifier, _ := database.Verifier(database.MariaDB, "secret")
	b.old.results["anna"] = &agentv1.MoveResult{Files: 3, Passwords: []*agentv1.MovedPassword{{User: "anna_shop", Verifier: verifier}}}
	b.steps(6)
	if got := b.states(s, id); got != "anna moved" || b.filled != 1 {
		t.Fatalf("%s, filled %d times", got, b.filled)
	}
	m := b.server(s, id).GetAccounts()[0].GetMove()

	// It breaks off. The project stays as it is, and it is said.
	b.now = b.now.Add(time.Hour)
	b.old.results["anna"] = &agentv1.MoveResult{Problem: "The copying broke off."}
	if err := again(); err != nil {
		t.Fatal(err)
	}
	if got := b.states(s, id); got != "anna waiting+" {
		t.Errorf("queued: %s", got)
	}
	b.steps(6)
	got := b.get(m.GetId(), nil)
	if got.GetMove().GetState() != movesv1.MoveState_MOVE_STATE_MOVED || got.GetMove().GetAgain() || got.GetMove().GetProblem() != "The copying broke off." || got.GetReport().GetFiles() != 3 || !got.GetMove().GetFetchedAt().AsTime().Equal(m.GetFetchedAt().AsTime()) {
		t.Errorf("%v", got)
	}
	// They were not the same. Once the changes are here, they are compared anew, unless somebody has accepted it.
	compared := func(word string, accepted bool) (anew func() bool) {
		b.exec(`INSERT INTO move_comparisons (move_id, state, word, created_at, accepted_at) VALUES ($1, 'compared', $2, now() - interval '1 day', CASE WHEN $3::boolean THEN now() END)
			ON CONFLICT (move_id) DO UPDATE SET state = 'compared', word = $2, created_at = EXCLUDED.created_at, accepted_at = EXCLUDED.accepted_at`, m.GetId(), word, accepted)
		return func() bool {
			return b.text(`SELECT (created_at = (SELECT fetched_at FROM moves WHERE id = move_id))::text FROM move_comparisons`) == "true"
		}
	}
	anew := compared("different", false)
	b.old.results["anna"] = &agentv1.MoveResult{Files: 4, Databases: []*agentv1.MovedDatabase{{Engine: "mariadb", Name: "anna_shop", Same: true}}, Mailboxes: []*agentv1.MovedMailbox{{Address: "x@anna.example", Messages: 9, New: 2}}}
	if err := again(); err != nil {
		t.Fatal(err)
	}
	b.steps(6)
	q := b.old.asked[len(b.old.asked)-1]
	if len(b.old.asked) != 3 || !q.GetAgain() || len(q.GetDatabases()) != 1 || len(q.GetPasswords()) != 0 {
		t.Errorf("the agent was asked %d times, for %v", len(b.old.asked), q)
	}
	got = b.get(m.GetId(), nil)
	if got.GetMove().GetProblem() != "" || got.GetReport().GetFiles() != 3 || got.GetAgainReport().GetFiles() != 4 || !got.GetAgainReport().GetDatabases()[0].GetSame() || got.GetAgainReport().GetMailboxes()[0].GetNewMessages() != 2 || !got.GetMove().GetFetchedAt().AsTime().Equal(b.now) {
		t.Errorf("%v", got)
	}
	if b.filled != 1 {
		t.Errorf("filled %d times", b.filled)
	}
	if !anew() {
		t.Error("they were not compared again")
	}
	for _, c := range []struct {
		word     string
		accepted bool
	}{{"same", false}, {"worse", true}} {
		anew = compared(c.word, c.accepted)
		if err := again(); err != nil {
			t.Fatal(err)
		}
		if b.steps(6); anew() {
			t.Errorf("compared again, though it was %s, accepted %v", c.word, c.accepted)
		}
	}

	// The account is gone over there. The project is not.
	kept := maps.Clone(b.old.accounts)
	delete(b.old.accounts, "anna")
	if err := again(); err != nil {
		t.Fatal(err)
	}
	b.steps(4)
	if got := b.get(m.GetId(), nil).GetMove(); got.GetState() != movesv1.MoveState_MOVE_STATE_MOVED || !strings.Contains(got.GetProblem(), "has no account anna any more") {
		t.Errorf("%v", got)
	}
	b.old.accounts = kept

	// While its changes are fetched, it does not go live; while it waits for that, it does.
	if err := again(); err != nil {
		t.Fatal(err)
	}
	b.old.slow = true
	b.steps(2)
	live := func() error { _, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: m.GetId()}); return err }
	if err := live(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("live while its changes come: %v", err)
	}
	b.old.slow = false
	b.steps(5)
	if err := again(); err != nil {
		t.Fatal(err)
	}
	if err := live(); err != nil {
		t.Fatal(err)
	}
	b.steps(3)
	if got := b.text(`SELECT a.arriving || ' ' || m.state || ' ' || m.again || ' ' || (m.order_sealed IS NULL) FROM hosting_accounts a JOIN moves m ON m.account_id = a.id`); got != "false live false true" {
		t.Errorf("once it is live: %s", got)
	}
	if err := again(); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("once it is live: %v", err)
	}
}

// TestNights fetches changes once a night.
func TestNights(t *testing.T) {
	b, s, id := newOldBed(t, person("anna", "anna.example"))
	b.s.cfg.Location = time.UTC
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna"}}); err != nil {
		t.Fatal(err)
	}
	b.old.results["anna"] = &agentv1.MoveResult{Files: 3}
	b.now = time.Date(2027, 1, 5, 20, 0, 0, 0, time.UTC)
	b.steps(6)
	change := func(paused bool) {
		if _, err := s.ChangeOldServer(b.owner, &movesv1.ChangeOldServerRequest{Id: id, AtOnce: 3, MegabytesPerSecond: 20, Paused: paused, Nightly: true}); err != nil {
			t.Fatal(err)
		}
	}
	change(false)
	b.steps(5)
	if len(b.old.asked) != 1 {
		t.Errorf("in the evening: %d", len(b.old.asked))
	}
	b.now = time.Date(2027, 1, 6, 1, 30, 0, 0, time.UTC)
	b.old.results["anna"] = &agentv1.MoveResult{Problem: "It broke off."}
	b.steps(12)
	if len(b.old.asked) != 2 || !b.old.asked[1].GetAgain() || b.old.asked[1].GetFrom().GetServer().GetBytesPerSecond() != 20_000_000 {
		t.Errorf("at night: %d, %v", len(b.old.asked), b.old.asked)
	}
	b.now = time.Date(2027, 1, 6, 12, 0, 0, 0, time.UTC)
	b.steps(5)
	b.now = time.Date(2027, 1, 7, 2, 0, 0, 0, time.UTC)
	b.steps(12)
	if len(b.old.asked) != 3 {
		t.Errorf("the next night: %d", len(b.old.asked))
	}
	change(true)
	b.now = time.Date(2027, 1, 8, 2, 0, 0, 0, time.UTC)
	b.steps(6)
	if len(b.old.asked) != 3 {
		t.Errorf("while it is paused: %d", len(b.old.asked))
	}
}

// TestQueueWaits when the old server is away, or has another key, or there is no room.
func TestQueueWaits(t *testing.T) {
	b, s, id := newOldBed(t, person("anna", "anna.example"), person("bert", "bert.example"))
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	b.old.free = 6<<30 + 100<<20 // five of them are the server's
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna", "bert"}}); err != nil {
		t.Fatal(err)
	}
	b.step()
	if got := b.server(s, id).GetServer(); b.states(s, id) != "anna looking, bert waiting" || !got.GetPaused() || got.GetTrouble() != movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_NO_ROOM || !strings.Contains(got.GetProblem(), "There is no room for bert: with what is on its way, 2048 MB are needed, and 1124 MB are free for projects.") {
		t.Errorf("%s, %v", b.states(s, id), got)
	}
	// anna goes on. But the old server is away.
	b.old.problem, b.old.trouble = "the old server does not answer on port 22", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY
	b.step()
	if b.states(s, id) != "anna waiting, bert waiting" {
		t.Errorf("away: %s", b.states(s, id))
	}
	b.old.free = 50 << 30
	resume := func() {
		t.Helper()
		if _, err := s.ChangeOldServer(b.owner, &movesv1.ChangeOldServerRequest{Id: id, AtOnce: 1}); err != nil {
			t.Fatal(err)
		}
	}
	resume()
	b.steps(4)
	looks := len(b.old.looks)
	b.steps(5)
	if got := b.server(s, id).GetServer(); b.states(s, id) != "anna waiting, bert waiting" || got.GetPaused() || got.GetTrouble() != movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_AWAY || len(b.old.looks) != looks {
		t.Errorf("%s, %v; %d looks, then %d", b.states(s, id), got, looks, len(b.old.looks))
	}
	b.now = b.now.Add(6 * time.Minute)
	b.old.problem, b.old.trouble = "the server that answers has another key than the one that was compared", agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER
	b.steps(4)
	b.now = b.now.Add(time.Hour)
	b.steps(4)
	if got := b.server(s, id).GetServer(); b.states(s, id) != "anna waiting, bert waiting" || !got.GetPaused() || got.GetTrouble() != movesv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER {
		t.Errorf("another key: %s, %v", b.states(s, id), got)
	}
	b.old.problem, b.old.trouble = "", 0
	resume()
	b.old.results["anna"], b.old.results["bert"] = &agentv1.MoveResult{Files: 1}, &agentv1.MoveResult{Problem: "The disk is full."}
	b.steps(16)
	if got := b.states(s, id); got != "anna moved, bert failed" {
		t.Errorf("at last: %s", got)
	}
	if got := b.server(s, id).GetServer(); got.GetProblem() != "" {
		t.Errorf("%v", got)
	}

	// Tried again, bert is packed anew, and fills the project that is there.
	bert := b.server(s, id).GetAccounts()[1].GetMove()
	if _, err := b.s.TryAgain(b.owner, &movesv1.TryAgainRequest{Id: bert.GetId()}); err != nil {
		t.Fatal(err)
	}
	b.old.results["bert"] = &agentv1.MoveResult{Files: 1}
	b.steps(6)
	if got := b.states(s, id); got != "anna moved, bert moved" || b.text(`SELECT count(*)::text FROM hosting_accounts`) != "2" || b.old.asked[len(b.old.asked)-1].GetAgain() {
		t.Errorf("tried again: %s", got)
	}
}

func TestForgetOldServer(t *testing.T) {
	b, s, id := newOldBed(t, person("anna", "anna.example"), person("bert", "bert.example"), person("carl", "carl.example"))
	b.confirmed(s, id)
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeOldServer(b.owner, &movesv1.ChangeOldServerRequest{Id: id, AtOnce: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: []string{"anna", "bert"}}); err != nil {
		t.Fatal(err)
	}
	b.step()
	forget := func() error {
		_, err := s.ForgetOldServer(b.owner, &movesv1.ForgetOldServerRequest{Id: id})
		return err
	}
	if err := forget(); connect.CodeOf(err) != connect.CodeFailedPrecondition || len(b.old.forgotten) != 0 {
		t.Errorf("while anna comes: %v", err)
	}
	// Somebody gives bert up, who waits.
	bert := b.server(s, id).GetAccounts()[1].GetMove()
	if _, err := b.s.GiveUp(b.owner, &movesv1.GiveUpRequest{Id: bert.GetId()}); err != nil {
		t.Fatal(err)
	}
	b.old.results["anna"] = &agentv1.MoveResult{Files: 1}
	b.steps(6)
	if got := b.states(s, id); got != "anna moved, bert -, carl -" || !slices.Equal(b.old.deleted, []string{"bert"}) {
		t.Errorf("%s, deleted %v", got, b.old.deleted)
	}
	if _, err := s.FetchChanges(b.owner, &movesv1.FetchChangesRequest{Id: id, Users: []string{"anna"}}); err != nil {
		t.Fatal(err)
	}
	b.off = true
	if err := forget(); connect.CodeOf(err) != connect.CodeFailedPrecondition || b.text(`SELECT count(*)::text FROM old_servers`) != "1" {
		t.Errorf("while our server is away, its key stays, and it is in the list: %v", err)
	}
	b.off = false
	if err := forget(); err != nil {
		t.Fatal(err)
	}
	if got := b.text(`SELECT m.state || ' ' || m.again || ' ' || a.arriving || ' ' || (m.old_server_id IS NULL) FROM moves m JOIN hosting_accounts a ON a.id = m.account_id`); got != "moved false false true" || !slices.Equal(b.old.forgotten, []string{id}) {
		t.Errorf("once it is forgotten: %s", got)
	}
	// The project can go live all the same.
	m := b.text(`SELECT id::text FROM moves`)
	if got := b.get(m, nil).GetMove(); got.GetOldServerId() != "" || got.GetState() != movesv1.MoveState_MOVE_STATE_MOVED {
		t.Errorf("%v", got)
	}
	if _, err := b.s.GoLive(b.owner, &movesv1.GoLiveRequest{Id: m}); err != nil {
		t.Fatal(err)
	}
	if err := forget(); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("forgotten twice: %v", err)
	}
}

func TestOldNotes(t *testing.T) {
	texts := func(a oldserver.Account, name bool, taken ...string) string {
		here := map[string]bool{}
		for _, d := range taken {
			here[d] = true
		}
		var out []string
		for _, n := range notes(a, name, here) {
			out = append(out, strings.ToLower(strings.TrimPrefix(n.GetKind().String(), "OLD_ACCOUNT_NOTE_KIND_"))+": "+n.GetText())
		}
		return strings.Join(out, "\n")
	}
	for _, c := range []struct {
		a     oldserver.Account
		name  bool
		taken []string
		want  string
	}{
		{a: oldserver.Account{User: "anna", Domain: "a.example", Owner: "root", PHP: []string{"8.2"}, Mail: "maildir"}},
		{a: oldserver.Account{User: "an_na", Domain: "a.example"}, want: "decide: A project cannot be called an_na: it needs another name."},
		{a: oldserver.Account{User: "anna", Domain: "a.example", Domains: []string{"b.example", "c.example"}}, name: true, taken: []string{"a.example", "c.example"}, want: "decide: There is a project called anna already: it needs another name.\ndecide: a.example and 1 more of its domains are here already."},
		{a: oldserver.Account{User: "anna", Domain: "a.example", PHP: []string{"5.6", "8.2"}, Mail: "mdbox", Elsewhere: []string{"mail-7"}, Owner: "reese", Suspended: true}, want: "know: It has sites with PHP 5.6, which is not here. The list says what they get.\n" +
			"know: Its mail is kept in another way (mdbox): the mailboxes come empty. Fetch their mail with their passwords.\nknow: A part of it, such as its mail, is on another server of cPanel's: mail-7.\nknow: It belongs to the reseller reese.\nknow: It is suspended, and will be so here. If its customer may come back, let it go on there before you switch it over: until then, cPanel has other passwords for its databases."},
	} {
		if got := texts(c.a, c.name, c.taken...); got != c.want {
			t.Errorf("%+v:\n%s", c.a, got)
		}
	}
}
