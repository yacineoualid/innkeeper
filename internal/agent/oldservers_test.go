// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

const (
	oldID    = "5f3c1f0e-3a43-4d38-9d0f-2d0b63b6a001"
	otherOld = "5f3c1f0e-3a43-4d38-9d0f-2d0b63b6a002"
	listOne  = "5f3c1f0e-3a43-4d38-9d0f-2d0b63b6a011"
	listTwo  = "5f3c1f0e-3a43-4d38-9d0f-2d0b63b6a012"
)

// oldBed is an agent beside a made-up old server.
type oldBed struct {
	t      *testing.T
	o      *oldServers
	server *oldservertest.Server
}

func newOldBed(t *testing.T, accounts ...cpmovetest.Account) *oldBed {
	t.Helper()
	return newOldBedOf(t, &oldservertest.World{Dir: t.TempDir(), Accounts: accounts})
}

func newOldBedOf(t *testing.T, w *oldservertest.World) *oldBed {
	t.Helper()
	if err := w.Plant(); err != nil {
		t.Fatal(err)
	}
	b := &oldBed{t: t, o: newOldServers(t.TempDir()), server: oldservertest.Serve(t, w)}
	b.o.log = slog.New(slog.NewTextHandler(t.Output(), nil))
	b.o.reach = b.server.Reacher()
	b.o.reach.Log = b.o.log
	return b
}

func (b *oldBed) ask(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	b.t.Helper()
	resp, ok := b.o.answer(b.t.Context(), req)
	if !ok {
		b.t.Fatalf("nobody answers %v", req)
	}
	return resp
}

func (b *oldBed) meet(s *agentv1.OldServer) *agentv1.AgentResponse {
	b.t.Helper()
	return b.ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_MeetOldServer{MeetOldServer: &agentv1.MeetOldServerRequest{Server: s}}})
}

// connected is the old server once somebody has compared its key, and let ours in.
func (b *oldBed) connected() *agentv1.OldServer {
	b.t.Helper()
	s := &agentv1.OldServer{Id: oldID, Host: "old.example", Port: 22}
	met := b.meet(s).GetMeetOldServer()
	if met.GetProblem() != "" {
		b.t.Fatal(met.GetProblem())
	}
	b.server.Let(b.t, met.GetKey())
	s.HostKey = met.GetHostKey()
	return s
}

func (b *oldBed) start(id string, s *agentv1.OldServer) *agentv1.AgentError {
	b.t.Helper()
	return b.ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOldServerList{StartOldServerList: &agentv1.StartOldServerListRequest{Id: id, Server: s}}}).GetError()
}

func (b *oldBed) read(id string) *agentv1.AgentResponse {
	b.t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		resp := b.ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadOldServerList{ReadOldServerList: &agentv1.ReadOldServerListRequest{Id: id}}})
		if resp.GetError() != nil || resp.GetReadOldServerList().GetDone() {
			return resp
		}
		if time.Now().After(end) {
			b.t.Fatal("the list does not end")
		}
	}
}

func (b *oldBed) forget(id string) *agentv1.AgentError {
	b.t.Helper()
	return b.ask(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ForgetOldServer{ForgetOldServer: &agentv1.ForgetOldServerRequest{Id: id}}}).GetError()
}

func TestOldServers(t *testing.T) {
	b := newOldBed(t, anna())
	s := &agentv1.OldServer{Id: oldID, Host: "old.example", Port: 22}
	met := b.meet(s).GetMeetOldServer()
	if met.GetProblem() != "" || !strings.HasPrefix(met.GetHostKey(), "ssh-ed25519 ") || !strings.HasPrefix(met.GetKey(), "ssh-ed25519 ") || met.GetFrom() != "127.0.0.1" || met.GetSoftware() != "OpenSSH_8.0" {
		t.Fatalf("met %v", met)
	}
	if again := b.meet(s).GetMeetOldServer(); again.GetKey() != met.GetKey() {
		t.Error("the key is another one each time")
	}
	if other := b.meet(&agentv1.OldServer{Id: otherOld, Host: "old.example", Port: 22}).GetMeetOldServer(); other.GetKey() == met.GetKey() {
		t.Error("two old servers have one key")
	}
	// Only root reads the key.
	for name, mode := range map[string]os.FileMode{"": 0o700 | os.ModeDir, oldID + ".key": 0o600} {
		if fi, err := os.Stat(filepath.Join(b.o.dir, name)); err != nil || fi.Mode() != mode {
			t.Errorf("%q: %v, %v", name, fi.Mode(), err)
		}
	}

	s.HostKey = met.GetHostKey()
	if e := b.start(listOne, s); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("before the agent has started: %v", e)
	}
	b.o.begin(t.Context())
	// Nobody has put the line there yet.
	if e := b.start(listOne, s); e != nil {
		t.Fatal(e)
	}
	if e := b.start(listOne, s); e != nil {
		t.Errorf("asked twice: %v", e)
	}
	if got := b.read(listOne).GetReadOldServerList(); got.GetTrouble() != agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NOT_LET_IN || got.GetProblem() != "the old server does not let us in." || len(got.GetList()) != 0 {
		t.Errorf("without the line: %v", got)
	}
	b.server.Let(t, met.GetKey())
	if e := b.start(listTwo, s); e != nil {
		t.Fatal(e)
	}
	got := b.read(listTwo).GetReadOldServerList()
	if got.GetProblem() != "" || got.GetTrouble() != 0 {
		t.Fatalf("listed %v", got)
	}
	var l oldserver.List
	unpackJSON(t, got.GetList(), &l)
	if len(l.Accounts) != 1 || l.Accounts[0].User != "anna" || l.Accounts[0].Bytes == 0 || len(l.Notes) > 0 {
		t.Errorf("listed %+v", l)
	}

	// Another server answers by now.
	b.server.NewHostKey(t, ssh.KeyAlgoED25519)
	if e := b.start(otherOld, s); e != nil {
		t.Fatal(e)
	}
	if got := b.read(otherOld).GetReadOldServerList(); got.GetTrouble() != agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_OTHER {
		t.Errorf("another host key: %v", got)
	}

	// Forgotten, it has no key any more, and nothing is known of it.
	if e := b.forget(oldID); e != nil {
		t.Fatal(e)
	}
	if e := b.forget(oldID); e != nil {
		t.Errorf("forgotten twice: %v", e)
	}
	if e := b.read(listTwo).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("a list of a server that is forgotten: %v", e)
	}
	if left, err := os.ReadDir(b.o.dir); err != nil || len(left) != 1 || left[0].Name() != otherOld+".key" {
		t.Errorf("left: %v, %v", left, err)
	}
	if e := b.start(listOne, s); e != nil {
		t.Fatal(e)
	}
	if got := b.read(listOne).GetReadOldServerList(); got.GetTrouble() != agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_NOT_LET_IN {
		t.Errorf("without a key: %v", got)
	}
	if next := b.meet(s).GetMeetOldServer(); next.GetKey() == met.GetKey() || next.GetKey() == "" {
		t.Error("the key came back")
	}
}

func TestOldServersRefuse(t *testing.T) {
	b := newOldBed(t)
	b.o.begin(t.Context())
	for what, s := range map[string]*agentv1.OldServer{
		"no ID": {Host: "old.example", Port: 22}, "a path": {Id: "../../node", Host: "old.example", Port: 22}, "no host": {Id: oldID, Port: 22}, "no port": {Id: oldID, Host: "old.example"},
		"this server": {Id: oldID, Host: "127.0.0.1", Port: 22}, "an option": {Id: oldID, Host: "-oX=y", Port: 22},
	} {
		if e := b.meet(s).GetError(); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: met: %v", what, e)
		}
		s.HostKey = "x"
		if e := b.start(listOne, s); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: listed: %v", what, e)
		}
	}
	if e := b.start(listOne, &agentv1.OldServer{Id: oldID, Host: "old.example", Port: 22}); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("a server that nobody compared: %v", e)
	}
	if e := b.forget("../../node"); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("forgotten by a path: %v", e)
	}
	if _, err := os.Stat(b.o.dir); err == nil {
		t.Error("something was written")
	}
}

// slowPanel takes until it is ended, and tells of accounts with more domains than an
// answer has room for.
type slowPanel struct {
	oldserver.Panel
	goOn chan struct{}
}

func (p slowPanel) List(ctx context.Context, _ oldserver.Runner) (*oldserver.List, error) {
	select {
	case <-p.goOn:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	l := &oldserver.List{}
	x := uint32(1)
	for range 2000 {
		a := oldserver.Account{User: "a"}
		for range 50 {
			var name strings.Builder
			for range 6 {
				x = x*1664525 + 1013904223
				name.WriteString(string(rune('a'+x>>24%26)) + string(rune('a'+x>>16%26)) + string(rune('a'+x>>8%26)))
			}
			a.Domains = append(a.Domains, name.String())
		}
		l.Accounts = append(l.Accounts, a)
	}
	return l, nil
}

func TestOldServerLists(t *testing.T) {
	b := newOldBed(t)
	b.o.begin(t.Context())
	p := slowPanel{goOn: make(chan struct{})}
	b.o.panel = p
	s := b.connected()
	if e := b.start(listOne, s); e != nil {
		t.Fatal(e)
	}
	if e := b.start(listTwo, s); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("two at once: %v", e)
	}
	close(p.goOn)
	got := b.read(listOne).GetReadOldServerList()
	if got.GetProblem() != "" || len(got.GetList()) > maxPacked {
		t.Fatalf("%q, %d bytes", got.GetProblem(), len(got.GetList()))
	}
	var l oldserver.List
	unpackJSON(t, got.GetList(), &l)
	if len(l.Accounts) != 2000 || l.Accounts[7].Domains != nil || len(l.Notes) != 1 {
		t.Errorf("%d accounts, notes %q", len(l.Accounts), l.Notes)
	}
	// One that goes on ends when the server is forgotten.
	began, ended := make(chan struct{}), make(chan struct{})
	b.o.panel = endedPanel{began: began, ended: ended}
	if e := b.start(listTwo, s); e != nil {
		t.Fatal(e)
	}
	<-began
	if e := b.forget(oldID); e != nil {
		t.Fatal(e)
	}
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Error("it goes on")
	}
}

type endedPanel struct {
	oldserver.Panel
	began, ended chan struct{}
}

func (p endedPanel) List(ctx context.Context, _ oldserver.Runner) (*oldserver.List, error) {
	defer close(p.ended)
	close(p.began)
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestPace holds all that comes from one server to one speed.
func TestPace(t *testing.T) {
	b := newOldBed(t)
	s := &agentv1.OldServer{Id: oldID, BytesPerSecond: 1_000_000}
	p := b.o.pace(s)
	if b.o.pace(s) != p || b.o.pace(&agentv1.OldServer{Id: otherOld}) == p {
		t.Error("each connection has a pace of its own, or two servers have one")
	}
	b.o.pace(s)
	began := time.Now()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				p.came(10_000)
			}
		})
	}
	wg.Wait()
	if took := time.Since(began); took < 180*time.Millisecond || took > 5*time.Second {
		t.Errorf("200 KB at 1 MB a second took %v", took)
	}
	s.BytesPerSecond = 0
	b.o.pace(s)
	began = time.Now()
	p.came(1 << 30)
	if took := time.Since(began); took > time.Second {
		t.Errorf("without a limit, it took %v", took)
	}
}
