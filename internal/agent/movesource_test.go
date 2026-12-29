// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/oldcopy"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/landing"
)

// hereCopier runs the test's own program, without a cage, on the bed's files.
type hereCopier struct {
	t    *testing.T
	root string
}

func (c hereCopier) home(acct string) string      { return c.root + account.Home(acct) }
func (c hereCopier) image(folder string) string   { return folder }
func (c hereCopier) files(uint32) oldcopy.Program { return c.program(c.t.Context()) }
func (c hereCopier) mail(ctx context.Context, _ uint32, _ string) oldcopy.Program {
	return c.program(ctx)
}

func (c hereCopier) program(ctx context.Context) oldcopy.Program {
	return oldcopy.Program{Cmd: exec.CommandContext(ctx, os.Args[0], oldcopy.Verb, "files"), Stop: func() {}} //nolint:gosec // the test's own
}

func (c hereCopier) tidy(_ context.Context, _ uint32, acct, from string, users []string, settings func(string, []byte)) (oldcopy.Tidied, error) {
	return oldcopy.Tidy(c.home(acct), from, account.Home(acct), func(name string, content []byte) error {
		if slices.ContainsFunc(users, func(u string) bool { return strings.Contains(string(content), u) }) {
			settings(name, content)
		}
		return nil
	})
}

func (c hereCopier) rename(_ context.Context, _ uint32, acct string, r oldcopy.Renaming) error {
	return oldcopy.Rename(c.home(acct), r)
}

// sourceBed is a server with a project, alice, that is held, and an old one with the account
// anna.
type sourceBed struct {
	*moveBed
	old  *oldBed
	at   *agentv1.OldServer
	anna cpmovetest.Account
}

func newSourceBed(t *testing.T, a cpmovetest.Account) *sourceBed {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("there is no rsync")
		}
		t.Skip("there is no rsync")
	}
	b := &sourceBed{moveBed: newMoveBed(t, a), old: newOldBed(t, a), anna: a}
	b.withMail()
	d := b.objects[post.DomainKind][0].GetMailDomain()
	d.Mailboxes = append(d.Mailboxes, &agentv1.MailboxSpec{Id: "now-3", Name: "carl"})
	b.at = b.old.connected()
	b.ready()
	return b
}

// ready has the agent work with the old server.
func (b *sourceBed) ready() {
	b.m.old, b.m.copier, b.m.waitMailbox = b.old.o, hereCopier{b.t, b.root}, 0
	b.m.waits = []time.Duration{0, 0}
	b.m.image = func(box mailserver.Mailbox) (mailImage, error) { return b.mailer.Image(box) }
}

func (b *sourceBed) from() *agentv1.OldAccount {
	return &agentv1.OldAccount{Server: b.at, User: "anna"}
}

func (b *sourceBed) look(id string) *agentv1.ReadLookResponse {
	b.t.Helper()
	resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartLook{StartLook: &agentv1.StartLookRequest{Id: id, From: b.from()}}})
	if resp.GetError() != nil {
		b.t.Fatal(resp.GetError())
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadLook{ReadLook: &agentv1.ReadLookRequest{Id: id}}})
		if resp.GetError() != nil {
			b.t.Fatal(resp.GetError())
		}
		if resp.GetReadLook().GetDone() {
			return resp.GetReadLook()
		}
		if time.Now().After(end) {
			b.t.Fatalf("the look does not end: %v", resp)
		}
	}
}

func (b *sourceBed) ask() *agentv1.StartMoveRequest {
	q := b.moveBed.ask()
	q.Name, q.From = "", b.from()
	q.Mailboxes = []*agentv1.MoveMailbox{{Name: "example.com/info", To: "now-2", Address: "info@example.com", Rules: "vacation \"x\";\n"}, {Name: "example.com/carl", To: "now-3", Address: "carl@example.com"}}
	return q
}

// next is a move with an ID of its own.
func (b *sourceBed) next(q *agentv1.StartMoveRequest, id string) *agentv1.MoveResult {
	b.t.Helper()
	q.Id = id
	if e := b.start(q); e != nil {
		b.t.Fatal(e)
	}
	b.m.step(b.t.Context())
	resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadMove{ReadMove: &agentv1.ReadMoveRequest{Id: id, Account: "alice"}}})
	if resp.GetReadMove().GetResult() == nil {
		b.t.Fatalf("it did not end: %v", resp)
	}
	return resp.GetReadMove().GetResult()
}

const (
	secondID = "22222222-7a47-4d0f-9a5e-2f1f0a7d5c21"
	thirdID  = "33333333-7a47-4d0f-9a5e-2f1f0a7d5c21"
	fourthID = "44444444-7a47-4d0f-9a5e-2f1f0a7d5c21"
)

func TestMoveFromServer(t *testing.T) {
	b := newSourceBed(t, anna())
	b.file("home/alice/.innkeeper/kept", "kept", 0o600)
	b.file("home/alice/public_html/index.html", "the first page", 0o600)
	got := b.look(listOne)
	if got.GetProblem() != "" || got.GetTrouble() != 0 {
		t.Fatalf("the look: %v", got)
	}
	var m cpmove.Manifest
	unpackJSON(t, got.GetManifest(), &m)
	if m.Account.User != "anna" || len(m.Mail.Accounts) != 1 || m.Mail.Accounts[0].Messages != 3 || m.Home.Files < 10 {
		t.Errorf("the look: %+v", m)
	}

	if err := errors.Join(os.Chmod(filepath.Join(b.root, "home/alice"), 0o711), os.Chmod(filepath.Join(b.old.server.World.Dir, "home2/anna"), 0o755)); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	res := b.move(b.ask())
	b.wantMoved(res)
	if fi, err := os.Stat(filepath.Join(b.root, "home/alice")); err != nil || fi.Mode().Perm() != 0o711 {
		t.Errorf("the home's rights: %v, %v", fi.Mode(), err)
	}
	if b.read("home/alice/public_html/index.html") != "none" {
		t.Error("the first page of a new project is still there")
	}
	if res.GetFiles() < 12 || res.GetBytes() == 0 || res.GetRewritten() != 1 {
		t.Errorf("%d files, %d bytes, %d rewritten", res.GetFiles(), res.GetBytes(), res.GetRewritten())
	}
	left := map[string]uint64{}
	for _, l := range res.GetLeft() {
		left[l.GetReason()] = l.GetCount()
	}
	if left[landing.ReasonMail] != 2 || left[landing.ReasonPanel] != 2 || left[landing.ReasonKeys] != 1 || len(left) != 3 {
		t.Errorf("left out: %v", left)
	}
	if d := b.restoreBed.m.foreign["alice_shop"]; !strings.Contains(d, "Guest 3 of anna_shop") || len(res.GetDatabases()) != 2 || res.GetDatabases()[0].GetProblem() != "" || res.GetDatabases()[0].GetSame() {
		t.Errorf("databases: %v; alice_shop got %.100q", res.GetDatabases(), d)
	}
	if p := res.GetPasswords()[0]; p.GetVerifier() == "" || !slices.Equal(p.GetFiles(), []string{"public_html/config.php"}) {
		t.Errorf("anna_shop's password: %v", p)
	}
	if len(b.edge.brought["alice"]) != 2 {
		t.Errorf("%d certificates came along", len(b.edge.brought["alice"]))
	}
	box := res.GetMailboxes()
	if len(box) != 2 || box[0].GetProblem() != "" || box[0].GetMessages() != 3 || box[0].GetNew() != 3 || box[1].GetProblem() != "" || box[1].GetMessages() != 0 {
		t.Errorf("mailboxes: %v", box)
	}
	mail := "home/.innkeeper/mail/alice/now-2/"
	if all, _ := filepath.Glob(b.root + "/" + mail + "Maildir/cur/*"); len(all) != 2 || !strings.Contains(b.read(mail+"own-rules/webmail.sieve"), "vacation") {
		t.Errorf("info's messages: %q", all)
	}
	// What was fetched of it has its databases.
	if _, err := os.Stat(b.m.packedDir(b.from())); err == nil {
		t.Error("the archive is still there")
	}
	if e := b.start(b.ask()); e != nil {
		t.Errorf("the same is asked twice: %v", e)
	}
	q := b.ask()
	q.Id = secondID
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("without a look: %v", e)
	}
}

// TestMoveAgain brings what has changed over there, until the project goes live.
func TestMoveAgain(t *testing.T) {
	b := newSourceBed(t, anna())
	b.look(listOne)
	if res := b.move(b.ask()); res.GetProblem() != "" {
		t.Fatal(res.GetProblem())
	}
	acct := b.objects[account.Kind][0].GetAccount()
	acct.Held = false
	b.look(listTwo)
	q := b.ask()
	q.Id, q.Again = secondID, true
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), "it is live") {
		t.Errorf("into a project that is live: %v", e)
	}
	acct.Arriving = true
	b.objects[site.Kind] = nil

	// There, a file changes, one goes and one comes; a database changes; mail comes. Here,
	// somebody tried something.
	a := b.anna
	a.Databases = slices.Clone(a.Databases)
	a.Databases[0].Rows = 5
	a.Mailboxes = []cpmovetest.Mailbox{{Name: "info", Messages: 4}}
	a.Files["homedir/public_html/new.php"] = "new over there"
	delete(a.Files, "homedir/public_html/other.php")
	b.old.server.World.Accounts = []cpmovetest.Account{a}
	if err := b.old.server.World.Plant(); err != nil {
		t.Fatal(err)
	}
	b.file("home/alice/public_html/tried.php", "x", 0o600)
	b.file("home/alice/public_html/index.php", "changed here", 0o600)
	b.file("home/alice/.local/share/containers/x", "an app's", 0o600)
	b.look(thirdID)
	b.restoreBed.m.calls, b.restoreBed.m.foreign = nil, map[string]string{}
	res := b.next(q, secondID)
	if res.GetProblem() != "" {
		t.Fatal(res.GetProblem())
	}
	for name, want := range map[string]string{
		"public_html/new.php": "new over there", "public_html/other.php": "none", "public_html/tried.php": "none", "public_html/index.php": "example.com", ".local/share/containers/x": "an app's",
		"public_html/admin/.htaccess": "AuthUserFile \"/home/alice/.htpasswds/",
	} {
		if got := b.read("home/alice/" + name); !strings.Contains(got, want) || want == "none" && got != want {
			t.Errorf("%s is %.80q", name, got)
		}
	}
	if d := res.GetDatabases(); len(d) != 2 || d[0].GetName() == d[1].GetName() || !strings.Contains(b.restoreBed.m.foreign["alice_shop"], "Guest 5 of anna_shop") || b.restoreBed.m.foreign["alice_old"] != "" || slices.Contains(b.restoreBed.m.calls, "reset alice_old") {
		t.Errorf("databases: %v, %q", d, b.restoreBed.m.calls)
	}
	for _, d := range res.GetDatabases() {
		if d.GetSame() != (d.GetName() == "alice_old") || d.GetProblem() != "" {
			t.Errorf("a database: %v", d)
		}
	}
	if m := res.GetMailboxes()[0]; m.GetProblem() != "" || m.GetMessages() != 5 || m.GetNew() != 2 {
		t.Errorf("info: %v", m)
	}

	// The old server gives no copy of a database. What is here stays.
	b.look(fourthID)
	dir := filepath.Join(b.old.server.World.Dir, "usr/local/cpanel/made-up/accounts/cpmove-anna/mysql/anna_old.sql")
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	b.look(otherOld)
	b.restoreBed.m.calls = nil
	res = b.next(q, fourthID)
	if res.GetProblem() != "" || slices.Contains(b.restoreBed.m.calls, "reset alice_old") {
		t.Errorf("%v, %q", res, b.restoreBed.m.calls)
	}
	if i := slices.IndexFunc(res.GetDatabases(), func(d *agentv1.MovedDatabase) bool { return d.GetName() == "alice_old" }); res.GetDatabases()[i].GetProblem() != "The old server gave no copy of it, so it is as it was" {
		t.Errorf("databases: %v", res.GetDatabases())
	}

	// Somebody lets visitors in while the databases are loaded: the files stay.
	b.look(secondID)
	b.file("home/alice/public_html/index.php", "live", 0o600)
	b.tick = func() error {
		acct.Arriving = false
		return nil
	}
	a.Databases[1].Rows = 9
	if err := b.old.server.World.Plant(); err != nil {
		t.Fatal(err)
	}
	b.look(moveID)
	res = b.next(q, thirdID)
	if !strings.Contains(res.GetProblem(), "it is live") || b.read("home/alice/public_html/index.php") != "live" {
		t.Errorf("%q, and the page is %q", res.GetProblem(), b.read("home/alice/public_html/index.php"))
	}
}

// The names are right again each time that the files come.
func TestSourceNames(t *testing.T) {
	b := newSourceBed(t, anna())
	b.look(listTwo)
	q := b.ask()
	q.Names = newNames()
	config := func(what string) {
		t.Helper()
		if got := b.read("home/alice/public_html/config.php"); !strings.Contains(got, "'DB_NAME', 'alice_shop'") || strings.Contains(got, "anna_shop") {
			t.Errorf("%s, config.php is %s", what, got)
		}
	}
	res := b.move(q)
	if res.GetProblem() != "" || len(res.GetNames()) != 1 || res.GetNames()[0].GetCount() != 1 {
		t.Fatal(res)
	}
	config("at first")
	acct := b.objects[account.Kind][0].GetAccount()
	acct.Held, acct.Arriving = false, true
	b.objects[site.Kind] = nil
	b.look(thirdID)
	// The control plane knows the password by now.
	verifier, _ := database.Verifier(database.MariaDB, "it's secret")
	q.Again, q.Passwords, q.Names[2].Verifier = true, nil, verifier
	if res := b.next(q, secondID); res.GetProblem() != "" || len(res.GetNames()) != 1 || len(res.GetPasswords()) != 0 {
		t.Fatal(res)
	}
	config("the second time")
}

// Mail that came to the old server in the last minutes comes into a project that is live
// already, and touches nothing else (ADR-0064).
func TestMoveMailOnly(t *testing.T) {
	b := newSourceBed(t, anna())
	b.look(listOne)
	if res := b.move(b.ask()); res.GetProblem() != "" {
		t.Fatal(res.GetProblem())
	}
	acct := b.objects[account.Kind][0].GetAccount()
	q := &agentv1.StartMoveRequest{Id: secondID, Account: "alice", From: b.from(), Again: true, MailOnly: true, Mailboxes: []*agentv1.MoveMailbox{{Name: "example.com/info", To: "now-2", Address: "info@example.com"}, {Name: "example.com/carl", To: "now-3", Address: "carl@example.com"}}}
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("into a project that is held: %v", e)
	}
	acct.Held = false
	b.file("home/alice/public_html/index.php", "live", 0o600)
	a := b.anna
	a.Mailboxes = []cpmovetest.Mailbox{{Name: "info", Messages: 4}}
	a.Files["homedir/public_html/index.php"] = "old"
	b.old.server.World.Accounts = []cpmovetest.Account{a}
	if err := b.old.server.World.Plant(); err != nil {
		t.Fatal(err)
	}
	b.restoreBed.m.calls = nil
	res := b.next(q, secondID)
	if m := res.GetMailboxes(); res.GetProblem() != "" || len(m) != 2 || m[0].GetProblem() != "" || m[0].GetMessages() != 5 || m[0].GetNew() != 2 || m[1].GetProblem() != "" {
		t.Errorf("%v", res)
	}
	if b.read("home/alice/public_html/index.php") != "live" || len(b.restoreBed.m.calls) != 0 || res.GetFiles() != 0 {
		t.Errorf("more than mail came: %q, %v", b.restoreBed.m.calls, res)
	}
	for name, change := range map[string]func(*agentv1.StartMoveRequest){
		"a first time":   func(q *agentv1.StartMoveRequest) { q.Again = false },
		"databases, too": func(q *agentv1.StartMoveRequest) { q.Databases = b.ask().GetDatabases() },
		"an old home":    func(q *agentv1.StartMoveRequest) { q.OldHome = "/home2/anna" },
	} {
		bad := &agentv1.StartMoveRequest{Id: thirdID, Account: "alice", From: b.from(), Again: true, MailOnly: true}
		change(bad)
		if e := b.start(bad); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", name, e)
		}
	}
}

// TestMoveFromServerBreaksOff goes on where it was.
func TestMoveFromServerBreaksOff(t *testing.T) {
	a := anna()
	a.Files["homedir/public_html/big.bin"] = strings.Repeat("0123456789abcdef", 1<<16)
	b := newSourceBed(t, a)
	b.look(listOne)
	var once sync.Once
	b.old.server.Refuse(func(c string) bool {
		if strings.Contains(c, "'rsync'") {
			once.Do(func() {
				time.AfterFunc(20*time.Millisecond, b.old.server.Cut)
			})
		}
		return false
	})
	if res := b.move(b.ask()); res.GetProblem() != "" || !strings.HasPrefix(b.read("home/alice/public_html/big.bin"), "0123456789") {
		t.Errorf("%v", res)
	}

	// The old server is away for longer.
	b.look(listTwo)
	b.old.server.Refuse(func(c string) bool {
		if strings.Contains(c, "'rsync'") {
			go b.old.server.Cut()
			time.Sleep(20 * time.Millisecond)
		}
		return false
	})
	res := b.next(b.ask(), secondID)
	if !strings.Contains(res.GetProblem(), "the files could not be copied: ") {
		t.Errorf("%v", res)
	}
	if _, err := os.Stat(b.m.packedDir(b.from())); err != nil {
		t.Error("what was packed is gone, and the next try needs it")
	}
	b.old.server.Refuse(nil)
	if res := b.next(b.ask(), thirdID); res.GetProblem() != "" {
		t.Errorf("%v", res)
	}
}

// TestLooksAtServer says what goes wrong, and ends what somebody gives up.
func TestLooksAtServer(t *testing.T) {
	b := newSourceBed(t, anna())
	if got := func() *agentv1.ReadLookResponse {
		q := b.from()
		q.User = "bert"
		resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartLook{StartLook: &agentv1.StartLookRequest{Id: listTwo, From: q}}})
		if resp.GetError() != nil {
			t.Fatal(resp.GetError())
		}
		for {
			resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadLook{ReadLook: &agentv1.ReadLookRequest{Id: listTwo}}})
			if resp.GetReadLook().GetDone() {
				return resp.GetReadLook()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}(); !strings.Contains(got.GetProblem(), "has no account bert any more") || got.GetTrouble() != agentv1.OldServerTrouble_OLD_SERVER_TROUBLE_ELSE {
		t.Errorf("an account that is gone: %v", got)
	}

	began := make(chan struct{})
	var once sync.Once
	b.old.server.Refuse(func(c string) bool {
		if strings.Contains(c, "pkgacct") {
			once.Do(func() { close(began) })
			time.Sleep(200 * time.Millisecond)
		}
		return false
	})
	startLook := func(id string) *agentv1.AgentError {
		resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartLook{StartLook: &agentv1.StartLookRequest{Id: id, From: b.from()}}})
		return resp.GetError()
	}
	if e := startLook(listOne); e != nil {
		t.Fatal(e)
	}
	<-began
	if e := startLook(secondID); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("packed twice at once: %v", e)
	}
	resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadLook{ReadLook: &agentv1.ReadLookRequest{Id: listOne}}})
	if at := resp.GetReadLook().GetAt(); at != "packing" {
		t.Errorf("it is at %q", at)
	}
	resp, _ = b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{From: b.from()}}})
	if resp.GetError() != nil {
		t.Fatal(resp.GetError())
	}
	for {
		resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadLook{ReadLook: &agentv1.ReadLookRequest{Id: listOne}}})
		if resp.GetReadLook().GetDone() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, dir := range []string{b.old.o.folder(oldID), filepath.Join(b.old.server.World.Dir, "home2")} {
		left, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		for _, l := range left {
			if l.Name() != "anna" || dir == b.old.o.folder(oldID) {
				t.Errorf("left in %s: %s", dir, l.Name())
			}
		}
	}

	// What makes no sense is refused.
	for what, from := range map[string]*agentv1.OldAccount{
		"no server": {User: "anna"}, "no user": {Server: b.at}, "a path": {Server: b.at, User: "../x"}, "root": {Server: b.at, User: "root"},
		"a server that nobody compared": {Server: &agentv1.OldServer{Id: oldID, Host: "old.example", Port: 22}, User: "anna"},
	} {
		for _, req := range []*agentv1.AgentRequest{
			{Body: &agentv1.AgentRequest_StartLook{StartLook: &agentv1.StartLookRequest{Id: thirdID, From: from}}},
			{Body: &agentv1.AgentRequest_StartMove{StartMove: &agentv1.StartMoveRequest{Id: thirdID, Account: "alice", From: from}}},
			{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{From: from}}},
		} {
			if resp, _ := b.m.answer(req); resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
				t.Errorf("%s: %v", what, resp)
			}
		}
	}
	if e := b.start(&agentv1.StartMoveRequest{Id: thirdID, Account: "alice", Name: "cpmove-anna.tar.gz", Again: true}); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("an archive again: %v", e)
	}
}

// TestMovesAtOnce: accounts of running servers come at once, and archives one by one.
func TestMovesAtOnce(t *testing.T) {
	b := newMoveBed(t, anna())
	b.m.load()
	for n, from := range map[string]bool{"a1": true, "a2": true, "a3": true, "a4": true, "a5": true, "a6": true, "b1": false, "b2": false, "c": true} {
		b.m.states[n] = &moveState{ID: n, From: from, Ended: n == "c"}
	}
	var on []*moving
	var mu sync.Mutex
	var wg sync.WaitGroup
	contexts := map[string]context.Context{}
	begin := func() {
		b.m.begin(t.Context(), &wg, func(ctx context.Context, g *moving) {
			mu.Lock()
			defer mu.Unlock()
			on = append(on, g)
			contexts[g.acct] = ctx
		})
		wg.Wait()
		slices.SortFunc(on, func(a, b *moving) int { return strings.Compare(a.acct, b.acct) })
	}
	begin()
	names := func() string {
		var out []string
		for _, g := range on {
			out = append(out, g.acct)
		}
		return strings.Join(out, " ")
	}
	if names() != "a1 a2 a3 a4 a5 b1" {
		t.Errorf("at once: %s", names())
	}
	for _, g := range []*moving{on[1], on[5]} {
		g.cancel()
		g.st.Ended = true
		delete(b.m.going, g.acct)
	}
	for acct, ctx := range contexts {
		if (ctx.Err() != nil) != (acct == "a2" || acct == "b1") {
			t.Errorf("%s: %v, when others end", acct, ctx.Err())
		}
	}
	on = nil
	begin()
	if names() != "a6 b2" {
		t.Errorf("then: %s", names())
	}
}

func TestDumpHash(t *testing.T) {
	sum := func(parts ...string) string {
		h := &dumpHash{h: sha256.New()}
		for _, p := range parts {
			_, _ = io.WriteString(h, p)
		}
		return h.sum()
	}
	long := strings.Repeat("INSERT INTO x;\n", 200)
	one := sum(long + "-- Dump completed on 2026-12-28  3:15:01\n")
	if one != sum(long[:700], long[700:]+"-- Dump com", "pleted on 2026-12-29  3:15:01\n") {
		t.Error("the same dump of another day is another one")
	}
	if one == sum(long+"INSERT INTO y;\n-- Dump completed on 2026-12-28  3:15:01\n") || one != sum(long[:len(long)-1]) || sum("a") == sum("b") {
		t.Error("another dump is the same")
	}
}
