// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

func suspendedAlice(uid uint32, suspended bool) *agentv1.DesiredObject {
	o := heldAlice(uid, false)
	o.GetAccount().Suspended = suspended
	return o
}

// TestSuspendedAccount: what runs as an account ends once it is suspended, and nobody
// signs in as it. All of it is looked at again then, and once it goes on.
func TestSuspendedAccount(t *testing.T) {
	a, _, sd, _ := testAccounts(t)
	kills := a.processes.(*fakeProcesses)
	alice := suspendedAlice(100000, false)
	alice.GetAccount().SshKeys = []*agentv1.SshKey{testKey(t, "laptop")}
	objects := map[string][]*agentv1.DesiredObject{
		account.Kind:    {alice},
		site.Kind:       {siteObject("alice", "blog", 100000, false), siteObject("bob", "shop", 100001, false)},
		process.Kind:    {{Id: "p", Spec: &agentv1.DesiredObject_Process{Process: &agentv1.ProcessSpec{Account: "alice"}}}},
		post.DomainKind: {mailDomainObj("d1", "example.com", "alice"), mailDomainObj("d2", "example.org", "bob")},
	}
	a.useDesired(func(kind string) []*agentv1.DesiredObject { return objects[kind] })
	var closed []string
	a.closePHP = func(_ context.Context, name string) error {
		closed = append(closed, fmt.Sprintf("%s, and %d were stopped", name, len(sd.stopped)))
		return nil
	}
	var again []string
	a.useRequeue(func(kind, id string) { again = append(again, kind+" "+id) })
	looked := func() string {
		slices.Sort(again)
		out := strings.Join(again, ", ")
		again = nil
		return out
	}
	keys := func() int {
		body, _ := os.ReadFile(a.ssh.keysFile("alice"))
		return strings.Count(string(body), "ssh-ed25519")
	}
	apply := func(want agentv1.ObjectState) Result {
		t.Helper()
		r := a.Apply(t.Context(), alice)
		if (r.State == agentv1.ObjectState_OBJECT_STATE_FAILED) != (want == agentv1.ObjectState_OBJECT_STATE_FAILED) {
			t.Fatalf("Apply = %+v, want %v", r, want)
		}
		return r
	}
	const fine, bad = agentv1.ObjectState_OBJECT_STATE_READY, agentv1.ObjectState_OBJECT_STATE_FAILED
	apply(fine)
	if keys() != 1 || looked() != "" || len(sd.stopped)+len(kills.killed) != 0 {
		t.Fatalf("at first: %d keys, stopped %v, killed %v", keys(), sd.stopped, kills.killed)
	}

	alice.GetAccount().Suspended = true
	const all = "mail_domain d1, process p, site blog"
	// What does not end is tried again.
	sd.stopFail = errors.New("systemd is busy")
	if r := apply(bad); r.Reason != "SystemdStop" || !strings.Contains(r.Message, "something of it still runs: systemd is busy") || keys() != 0 {
		t.Errorf("busy: %+v, %d keys", r, keys())
	}
	kills.fail = errors.New("one is stuck")
	if r := apply(bad); r.Reason != "ProcessesLeft" {
		t.Errorf("stuck: %+v", r)
	}
	looked()
	apply(fine)
	if got := looked(); got != all || len(kills.killed) != 1 || kills.killed[0] != 100000 || sd.stopped[len(sd.stopped)-1] != "user-100000.slice" {
		t.Errorf("suspended: looked at %q, stopped %v, killed %v", got, sd.stopped, kills.killed)
	}
	// The sockets close first: whoever visits a site would start its PHP again.
	// The first try stopped nothing, and the second the slice.
	if want := []string{"alice, and 0 were stopped", "alice, and 0 were stopped", "alice, and 1 were stopped"}; !slices.Equal(closed, want) {
		t.Errorf("sockets closed: %q", closed)
	}
	// The staff's own terminal in it stays, whatever else changes.
	apply(fine)
	if looked() != "" || len(kills.killed) != 1 {
		t.Errorf("ended again: %v", kills.killed)
	}

	alice.GetAccount().Suspended = false
	apply(fine)
	if got := looked(); got != all || keys() != 1 || len(kills.killed) != 1 {
		t.Errorf("it goes on: looked at %q, %d keys, killed %v", got, keys(), kills.killed)
	}

	// One that came suspended from another server rested before as well, and its sites say what for.
	alice.GetAccount().Held = true
	apply(fine)
	looked()
	alice.GetAccount().Held, alice.GetAccount().Suspended = false, true
	apply(fine)
	if got := looked(); got != all {
		t.Errorf("its data is there: looked at %q", got)
	}
}

// TestSuspendedSites: they say that they are not available, and PHP does not run.
func TestSuspendedSites(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "home/alice"), 0o750); err != nil {
		t.Fatal(err)
	}
	users := newFakeUsers(root)
	users.groups[account.WebGroup] = Group{Name: account.WebGroup, GID: 990}
	edge, web := &fakeSiteEdge{}, &fakeWeb{}
	s := &sites{edge: edge, web: web, users: users, root: root, fchown: func(int, int, int) error { return nil }}
	blog := siteObject("alice", "blog", 100000, false, &agentv1.SiteDomain{Name: "example.com"}, &agentv1.SiteDomain{Name: "www.example.com", RedirectTo: "example.com"})
	blog.GetSite().Kind, blog.GetSite().Php = site.KindPHP, &agentv1.PhpSpec{Version: "8.4", MemoryLimitMib: 128, UploadMaxMib: 8, MaxExecutionSeconds: 30}
	other := siteObject("bob", "shop", 100001, false, &agentv1.SiteDomain{Name: "example.org"})
	alice := suspendedAlice(100000, true)
	alice.GetAccount().Panel = "panel.blue.example"
	s.useDesired(func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{account.Kind: {alice}, site.Kind: {blog, other}}[kind]
	})
	if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Suspended" || r.Message != "the project is suspended" {
		t.Errorf("Apply = %+v", r)
	}
	if len(web.synced[0]) != 0 {
		t.Errorf("Apache serves %v", web.synced[0])
	}
	for _, r := range edge.routes {
		want := r.Host == "example.com"
		if r.Suspended != want || (r.Lock == strings.Repeat("0", 64)) != want {
			t.Errorf("%s: suspended %t, locked with %q", r.Host, r.Suspended, r.Lock)
		}
		// Whoever has something to report finds the panel that its customer knows.
		if (r.Panel == "panel.blue.example") != want {
			t.Errorf("%s leads to the panel %q", r.Host, r.Panel)
		}
	}
	alice.GetAccount().Suspended = false
	if r := s.Apply(t.Context(), blog); r.State != agentv1.ObjectState_OBJECT_STATE_READY || len(web.synced[1]) != 1 || edge.routes[0].Suspended || edge.routes[0].Lock != "" {
		t.Errorf("once it goes on: %+v, %+v", r, edge.routes)
	}
}

func TestSuspendedProcess(t *testing.T) {
	p := newProcessTest(t)
	obj := processObject("api", process.KindWeb, 20000, false)
	alice := suspendedAlice(obj.GetProcess().GetUid(), true)
	alice.GetAccount().Name = obj.GetProcess().GetAccount()
	p.p.useDesired(func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{account.Kind: {alice}, process.Kind: {obj}}[kind]
	})
	if r := p.p.Apply(t.Context(), obj); r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || r.Reason != "Suspended" || !p.p.live()[obj.GetId()].GetStopped() {
		t.Errorf("Apply = %+v", r)
	}
	// While its data comes back besides, that is what it waits for first.
	alice.GetAccount().Held = true
	if r := p.p.Apply(t.Context(), obj); r.Reason != "Restoring" {
		t.Errorf("held as well: %+v", r)
	}
}

// TestSuspendedRequests: nothing of the project runs, and it can be looked into, backed
// up, and mended from a backup.
func TestSuspendedRequests(t *testing.T) {
	alice := suspendedAlice(100000, true)
	r := newRequests(nil)
	r.objects = func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{account.Kind: {alice}}[kind]
	}
	refused := func(req *agentv1.AgentRequest) bool {
		e := r.run(context.Background(), req).GetError()
		return e.GetCode() == agentv1.AgentError_CODE_INVALID && strings.Contains(e.GetMessage(), "suspended")
	}
	for _, req := range []*agentv1.AgentRequest{
		{Body: &agentv1.AgentRequest_RunProcess{RunProcess: &agentv1.RunProcessRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_BuildProcess{BuildProcess: &agentv1.BuildProcessRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_RestartContainerApp{RestartContainerApp: &agentv1.RestartContainerAppRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_StartWordpressJob{StartWordpressJob: &agentv1.StartWordPressJobRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_StartUnpack{StartUnpack: &agentv1.StartUnpackRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_OpenMailbox{OpenMailbox: &agentv1.OpenMailboxRequest{Account: "alice"}}},
	} {
		if !refused(req) {
			t.Errorf("taken: %v", req)
		}
	}
	for _, req := range []*agentv1.AgentRequest{
		{Body: &agentv1.AgentRequest_OpenTerminal{OpenTerminal: &agentv1.OpenTerminalRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_File{File: &agentv1.FileRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_OpenDatabaseTool{OpenDatabaseTool: &agentv1.OpenDatabaseToolRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_StartBackup{StartBackup: &agentv1.StartBackupRequest{Account: "alice"}}},
		{Body: &agentv1.AgentRequest_StartRestore{StartRestore: &agentv1.StartRestoreRequest{Source: &agentv1.BackupSource{Account: "alice"}}}},
	} {
		if got := r.run(context.Background(), req).GetError().GetCode(); got != agentv1.AgentError_CODE_UNSUPPORTED { // which nobody answers here
			t.Errorf("%v: %v", req, got)
		}
	}
}
