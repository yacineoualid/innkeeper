// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/ftp"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

func TestFTPAccounts(t *testing.T) {
	h := newHarness(t)
	ftps := ftpHandler{h.svc}
	node := h.addNode("main", time.Second, "control", "web")
	alice, bob := h.mustCreate("alice", ""), h.mustCreate("bob", "")
	h.sync()
	list := func(project string) *hostingv1.ListFtpAccountsResponse {
		t.Helper()
		res, err := ftps.ListFtpAccounts(h.owner, &hostingv1.ListFtpAccountsRequest{ProjectId: project})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if l := list(alice.GetId()); l.GetOn() || len(l.GetAccounts()) != 0 || l.GetConnection().GetHost() != "" || l.GetMost() != ftp.MaxAccounts {
		t.Fatalf("before any: %v", l)
	}

	// One with a password that is made, which is shown once and kept as a hash.
	made, err := ftps.CreateFtpAccount(h.owner, &hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: " Designer ", Folder: "/sites/blog/", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	a := made.GetAccount()
	if a.GetLogin() != "designer@alice" || a.GetFolder() != "sites/blog" || !a.GetReadOnly() || !a.GetHasPassword() || a.GetCreatedBy() != "Olive Owner" || a.GetProblem() != "" || len(made.GetPassword()) < 12 {
		t.Errorf("created %v", made)
	}
	if d := h.auditDetails(audit.ActionFTPAccountCreated, "ftp_account"); d["project"] != "alice" || d["login"] != "designer@alice" || d["folder"] != "/sites/blog" || d["read_only"] != "true" || strings.Contains(fmt.Sprint(d), made.GetPassword()) {
		t.Errorf("audited %v", d)
	}
	spec := func() []*agentv1.FtpAccountSpec {
		t.Helper()
		h.deliver(h.events.take())
		_, s := h.object(node.String(), alice.GetId())
		return s.GetFtpAccounts()
	}
	if s := spec(); len(s) != 1 || s[0].GetId() != a.GetId() || s[0].GetLogin() != "designer@alice" || s[0].GetFolder() != "sites/blog" || !s[0].GetReadOnly() || !ftp.Fits(s[0].GetPasswordHash(), made.GetPassword()) {
		t.Fatalf("the server gets %v", s)
	}

	// With a password of one's own, no password comes back.
	own, err := ftps.CreateFtpAccount(h.owner, &hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "camera", Password: "a-gate-in-the-rain"})
	if err != nil || own.GetPassword() != "" || own.GetAccount().GetFolder() != "" {
		t.Fatalf("with a password of one's own: %v, %v", own, err)
	}
	for name, c := range map[string]struct {
		req  *hostingv1.CreateFtpAccountRequest
		code connect.Code
	}{
		"twice":             {&hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "designer"}, connect.CodeAlreadyExists},
		"no name":           {&hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId()}, connect.CodeInvalidArgument},
		"a whole login":     {&hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "x@bob"}, connect.CodeInvalidArgument},
		"out of the home":   {&hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "x", Folder: "sites/../../bob"}, connect.CodeInvalidArgument},
		"a short password":  {&hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "x", Password: "short"}, connect.CodeInvalidArgument},
		"a project unknown": {&hostingv1.CreateFtpAccountRequest{ProjectId: uuid.NewString(), Name: "x"}, connect.CodeNotFound},
	} {
		if _, err := ftps.CreateFtpAccount(h.owner, c.req); codeOf(err) != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Another project has its own of that name.
	if b, err := ftps.CreateFtpAccount(h.owner, &hostingv1.CreateFtpAccountRequest{ProjectId: bob.GetId(), Name: "designer"}); err != nil || b.GetAccount().GetLogin() != "designer@bob" {
		t.Errorf("in another project: %v, %v", b, err)
	}

	// Another folder, and the right to write. The same again changes nothing.
	_ = spec()
	for range 2 {
		up, err := ftps.UpdateFtpAccount(h.owner, &hostingv1.UpdateFtpAccountRequest{Id: a.GetId(), Folder: "sites"})
		if err != nil || up.GetAccount().GetFolder() != "sites" || up.GetAccount().GetReadOnly() {
			t.Fatalf("changed: %v, %v", up, err)
		}
	}
	if n := h.auditCount(audit.ActionFTPAccountChanged); n != 1 {
		t.Errorf("%d events for one change", n)
	}
	if s := spec(); len(s) != 2 || s[1].GetFolder() != "sites" || s[1].GetReadOnly() || !ftp.Fits(s[1].GetPasswordHash(), made.GetPassword()) {
		t.Errorf("after the change, the server has %v", s)
	}
	again, err := ftps.SetFtpPassword(h.owner, &hostingv1.SetFtpPasswordRequest{Id: a.GetId()})
	if err != nil || again.GetPassword() == "" || again.GetPassword() == made.GetPassword() {
		t.Fatalf("another password: %v, %v", again, err)
	}
	if s := spec(); ftp.Fits(s[1].GetPasswordHash(), made.GetPassword()) || !ftp.Fits(s[1].GetPasswordHash(), again.GetPassword()) {
		t.Error("the old password still fits")
	}

	// One without a password lets nobody in, and does not go to the server.
	h.exec(`UPDATE ftp_accounts SET hash = '' WHERE id = $1`, own.GetAccount().GetId())
	if l := list(alice.GetId()); l.GetAccounts()[0].GetHasPassword() || l.GetAccounts()[0].GetProblem() == "" {
		t.Errorf("without a password: %v", l)
	}
	// Nor does one whose login an older account of another project has.
	h.exec(`INSERT INTO ftp_accounts (account_id, login, folder, read_only, hash, created_at) VALUES ($1, 'Info@old.example', '', false, 'x', $2)`, bob.GetId(), h.now.Add(-time.Hour))
	h.exec(`INSERT INTO ftp_accounts (account_id, login, folder, read_only, hash, created_at) VALUES ($1, 'info@old.example', '', false, 'x', $2)`, alice.GetId(), h.now)
	if l := list(alice.GetId()); !strings.Contains(l.GetAccounts()[2].GetProblem(), "Another project") {
		t.Errorf("a login that another project has: %v", l)
	}
	if l := list(bob.GetId()); l.GetAccounts()[1].GetProblem() != "" {
		t.Errorf("the one that had it first: %v", l)
	}
	if _, err := ftps.RemoveFtpAccount(h.owner, &hostingv1.RemoveFtpAccountRequest{Id: own.GetAccount().GetId()}); err != nil {
		t.Fatal(err)
	}
	if d := h.auditDetails(audit.ActionFTPAccountRemoved, "ftp_account"); d["login"] != "camera@alice" {
		t.Errorf("audited %v", d)
	}
	if s := spec(); len(s) != 1 || s[0].GetLogin() != "designer@alice" {
		t.Errorf("at the end, the server has %v", s)
	}
	for _, id := range []string{own.GetAccount().GetId(), uuid.NewString()} {
		if _, err := ftps.RemoveFtpAccount(h.owner, &hostingv1.RemoveFtpAccountRequest{Id: id}); codeOf(err) != connect.CodeNotFound {
			t.Errorf("one that is gone: %v", err)
		}
	}
	h.exec(`INSERT INTO ftp_accounts (account_id, login, folder, read_only, hash, created_at) SELECT $1, 'n' || n, '', false, 'x', now() FROM generate_series(1, 48) n`, alice.GetId())
	if _, err := ftps.CreateFtpAccount(h.owner, &hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "more"}); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("more than fifty: %v", err)
	}
}

func TestFTPServer(t *testing.T) {
	h := newHarness(t)
	ftps := ftpHandler{h.svc}
	node := h.addNode("main", time.Second, "control", "web")
	alice := h.mustCreate("alice", "")
	made, err := ftps.CreateFtpAccount(h.owner, &hostingv1.CreateFtpAccountRequest{ProjectId: alice.GetId(), Name: "camera"})
	if err != nil {
		t.Fatal(err)
	}
	set := func(on bool) error {
		_, err := ftps.SetFtpServer(h.owner, &hostingv1.SetFtpServerRequest{NodeId: node.String(), On: on})
		return err
	}
	get := func() *hostingv1.GetFtpServerResponse {
		t.Helper()
		res, err := ftps.GetFtpServer(h.owner, &hostingv1.GetFtpServerRequest{NodeId: node.String()})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	host := func() string {
		t.Helper()
		var name string
		if err := h.st.Tx(bg, func(q *db.Queries) (err error) { name, err = FTPHost(bg, q, node); return err }); err != nil {
			t.Fatal(err)
		}
		return name
	}
	if err := set(true); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "host name") {
		t.Errorf("for a server without a name: %v", err)
	}
	_ = h.withMail() // which gives it one
	if s := get(); s.GetOn() || s.GetHost() != "host1.host.example" || s.GetAccounts() != 1 || host() != "" {
		t.Errorf("before: %v", s)
	}
	h.events.take()
	for range 2 {
		if err := set(true); err != nil {
			t.Fatal(err)
		}
	}
	if s := get(); !s.GetOn() || !s.GetApplying() || host() != "host1.host.example" {
		t.Errorf("on: %v", s)
	}
	if got := h.events.take(); len(got) != 1 || got[0].Type != EventFTPChanged || got[0].Subject != node.String() {
		t.Errorf("events: %v", got)
	}
	if d := h.auditDetails(audit.ActionFTPServerChanged, "node"); d["on"] != "true" || d["name"] != "main" || h.auditCount(audit.ActionFTPServerChanged) != 1 {
		t.Errorf("audited %v", d)
	}
	row, obj := h.mailObject(node, ftp.ServerKind, node)
	if s := obj.GetFtpServer(); s.GetHost() != "host1.host.example" || s.GetPublicIpv4() != "192.0.2.10" {
		t.Errorf("the server gets %v", s)
	}

	// The server says how it is, and who came when.
	b, err := proto.Marshal(&agentv1.FtpServerReport{WatchedSince: "2026-12-01", Uses: []*agentv1.FtpAccountUse{{Id: made.GetAccount().GetId(), Day: "2026-12-24"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ state, message, want string }{{"ready", "", ""}, {"degraded", "port 21 is taken", "Port 21 is taken."}} {
		if _, err := h.st.Queries().SetNodeObjectStatus(bg, db.SetNodeObjectStatusParams{
			ObservedGeneration: row.Generation, State: c.state, Message: c.message, Report: b, Now: h.now, NodeID: node, Kind: ftp.ServerKind, ObjectID: node,
		}); err != nil {
			t.Fatal(err)
		}
		if s := get(); s.GetApplying() || s.GetProblem() != c.want {
			t.Errorf("%s: %v", c.state, s)
		}
		l, err := ftps.ListFtpAccounts(h.owner, &hostingv1.ListFtpAccountsRequest{ProjectId: alice.GetId()})
		if err != nil || !l.GetOn() || l.GetProblem() != c.want || l.GetWatchedSince() != "2026-12-01" || l.GetAccounts()[0].GetLastUsed() != "2026-12-24" ||
			l.GetConnection().GetHost() != "host1.host.example" || l.GetConnection().GetPort() != 21 || l.GetConnection().GetImplicitPort() != 990 {
			t.Errorf("%s, for the project: %v, %v", c.state, l, err)
		}
	}

	// Another name for the server reaches it. Nothing new changes nothing.
	if err := h.svc.syncAllFTP(bg, jobs.Event{}); err != nil {
		t.Fatal(err)
	}
	if same, _ := h.mailObject(node, ftp.ServerKind, node); same.Generation != row.Generation {
		t.Error("nothing new made another generation")
	}
	h.exec(`UPDATE installation SET answers = jsonb_set(answers, '{identity,hostname}', '"new.host.example"')`)
	if err := h.svc.syncAllFTP(bg, jobs.Event{}); err != nil {
		t.Fatal(err)
	}
	if now, obj := h.mailObject(node, ftp.ServerKind, node); now.Generation != row.Generation+1 || obj.GetFtpServer().GetHost() != "new.host.example" {
		t.Errorf("after another name: %v", obj)
	}

	if err := set(false); err != nil {
		t.Fatal(err)
	}
	if s := get(); s.GetOn() || s.GetAccounts() != 1 || host() != "" {
		t.Errorf("off: %v", s)
	}
	if err := h.svc.syncAllFTP(bg, jobs.Event{}); err != nil || get().GetOn() {
		t.Errorf("off stays off: %v", err)
	}
}

func TestFTPConnections(t *testing.T) {
	h := newHarness(t)
	ftps := ftpHandler{h.svc}
	_ = h.withMail()
	node := h.addNode("main", time.Second, "control", "web")
	alice := h.mustCreate("alice", "")
	var asked []*agentv1.AgentRequest
	var fails error
	h.svc.ask = func(_ context.Context, to uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (*agentv1.AgentResponse, error) {
		if to != node {
			t.Errorf("asked %s", to)
		}
		asked = append(asked, req)
		if fails != nil {
			return nil, fails
		}
		if req.GetEndFtpSession() != nil {
			return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EndFtpSession{EndFtpSession: &agentv1.EndFtpSessionResponse{}}}, nil
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ListFtpSessions{ListFtpSessions: &agentv1.ListFtpSessionsResponse{Sessions: []*agentv1.FtpSession{
			{Id: "s1", Account: "alice", FtpAccountId: "f1", Address: "192.0.2.7", Since: timestamppb.New(h.now), Doing: ftp.Uploads, File: "/a.zip", Bytes: 7},
			{Id: "s2", Account: "alice", FtpAccountId: "f1", Address: "192.0.2.7", Since: timestamppb.New(h.now)},
			{Id: "s3", Account: "bob", FtpAccountId: "f2", Address: "192.0.2.8"},
		}}}}, nil
	}
	list := func() ([]*hostingv1.FtpConnection, error) {
		res, err := ftps.ListFtpConnections(h.owner, &hostingv1.ListFtpConnectionsRequest{ProjectId: alice.GetId()})
		return res.GetConnections(), err
	}
	if got, err := list(); err != nil || len(got) != 0 || len(asked) != 0 {
		t.Errorf("while FTP is off: %v, %v, asked %v", got, err, asked)
	}
	if _, err := ftps.SetFtpServer(h.owner, &hostingv1.SetFtpServerRequest{NodeId: node.String(), On: true}); err != nil {
		t.Fatal(err)
	}
	got, err := list()
	if err != nil || len(got) != 2 || got[0].GetDoing() != hostingv1.FtpDoing_FTP_DOING_UPLOADS || got[0].GetFile() != "/a.zip" || got[0].GetBytes() != 7 || got[1].GetDoing() != 0 || got[1].GetId() != "s2" {
		t.Errorf("connected: %v, %v", got, err)
	}
	if a := asked[0].GetListFtpSessions().GetAccount(); a != "alice" {
		t.Errorf("asked for %q", a)
	}
	if _, err := ftps.EndFtpConnection(h.owner, &hostingv1.EndFtpConnectionRequest{ProjectId: alice.GetId(), ConnectionId: "s1"}); err != nil {
		t.Fatal(err)
	}
	if e := asked[1].GetEndFtpSession(); e.GetAccount() != "alice" || e.GetSessionId() != "s1" {
		t.Errorf("asked to end %v", e)
	}
	if d := h.auditDetails(audit.ActionFTPConnectionEnded, "hosting_account"); d["project"] != "alice" {
		t.Errorf("audited %v", d)
	}
	for _, c := range []struct {
		err  error
		code connect.Code
	}{{nodes.ErrOffline, connect.CodeFailedPrecondition}, {errors.New("odd"), connect.CodeInternal}} {
		fails = c.err
		if _, err := list(); codeOf(err) != c.code {
			t.Errorf("%v became %v", c.err, err)
		}
	}
}
