// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/archives"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/landing"
	"github.com/yacineoualid/innkeeper/internal/migrate/mysqlpass"
)

const moveID = "7c0b1f0e-7a47-4d0f-9a5e-2f1f0a7d5c21"

// anna is a made-up account of a server with MySQL 8, with its home on a second
// disk.
func anna() cpmovetest.Account {
	return cpmovetest.Account{
		User: "anna", Domain: "example.com", Addons: []string{"example.net"}, Subs: []string{"shop"}, PHP: "ea-php82", Home: "/home2/anna", MySQL8: true,
		Contact: "anna@example.org", Plan: "small", Owner: "root", Since: time.Unix(1600000000, 0), Mailboxes: []cpmovetest.Mailbox{{Name: "info", Messages: 2}},
		Databases: []cpmovetest.Database{{Name: "shop", Password: "it's secret", Rows: 3}, {Name: "old", Password: "nowhere", Rows: 1}},
		SSHKeys:   []string{"ssh-ed25519 AAAA anna"}, Jobs: []string{"@daily php /home2/anna/job.php"},
		Files: map[string]string{
			"homedir/.htpasswds/public_html/admin/passwd": "anna:$apr1$x", "homedir/public_html/admin/.htaccess": "AuthUserFile \"/home2/anna/.htpasswds/public_html/admin/passwd\"\n",
			"homedir/public_html/other.php": "$user = 'anna_old'; // its password is elsewhere\n", "homedir/logs/x.gz": "x", "homedir/.cpanel/a": "x",
		},
	}
}

// moveBed is a server with a project, alice, that is held, and the archive of an
// account.
type moveBed struct {
	*restoreBed
	m    *moves
	edge *fakeSiteEdge
}

func newMoveBed(t *testing.T, a cpmovetest.Account) *moveBed {
	t.Helper()
	b := &moveBed{restoreBed: newRestoreBed(t), edge: &fakeSiteEdge{}}
	b.objects[account.Kind][0].GetAccount().Held = true
	b.objects[database.Kind] = []*agentv1.DesiredObject{dbObject("alice", database.MariaDB, "alice_shop"), dbObject("alice", database.MariaDB, "alice_old")}
	b.objects[database.UserKind] = []*agentv1.DesiredObject{userObject(t, func(u *agentv1.DatabaseUserSpec) {
		u.Name, u.Grants = "alice_shop", []*agentv1.DatabaseGrantSpec{{Database: "alice_shop", Preset: "all"}}
	})}
	b.again()
	var archive bytes.Buffer
	if err := a.Write(&archive, "cpmove-anna", true); err != nil {
		t.Fatal(err)
	}
	b.file("var/lib/innkeeper/agent/arrivals/cpmove-anna.tar.gz", archive.String(), 0o600)
	return b
}

// again makes the agent anew, as after a restart of it.
func (b *moveBed) again() {
	b.restart()
	b.r.sites.edge = b.edge
	b.m = newMoves(b.r, newOldServers(b.root+"/var/lib/innkeeper/agent"), b.root+"/var/lib/innkeeper/agent")
	b.m.ctx, b.m.archives.Run = b.t.Context(), archives.Here
	b.m.unpack = func(ctx context.Context, _ uint32, dir string, archive io.Reader) (backup.Unpacked, error) {
		if err := errors.Join(b.tick(), ctx.Err()); err != nil {
			return backup.Unpacked{}, err
		}
		defer syscall.Umask(syscall.Umask(0))
		return backup.UnpackForeign(archive, b.root+dir)
	}
}

func (b *moveBed) ask() *agentv1.StartMoveRequest {
	hash := func(p string) []byte { return []byte(mysqlpass.Make(p, "12345678901234567890")) }
	return &agentv1.StartMoveRequest{
		Id: moveID, Name: "cpmove-anna.tar.gz", Account: "alice", OldHome: "/home2/anna", Certificates: []string{"example.com", "example.net", "gone.example"},
		Databases: []*agentv1.MoveDatabase{
			{Engine: database.MariaDB, Name: "anna_shop", To: "alice_shop"}, {Engine: database.MariaDB, Name: "anna_old", To: "alice_old"},
		},
		Passwords: []*agentv1.MovePassword{{User: "anna_shop", Hash: hash("it's secret")}, {User: "anna_old", Hash: hash("nowhere")}, {User: "anna", Hash: []byte("x")}},
	}
}

func (b *moveBed) start(q *agentv1.StartMoveRequest) *agentv1.AgentError {
	resp, ok := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartMove{StartMove: q}})
	if !ok {
		b.t.Fatal("no answer")
	}
	return resp.GetError()
}

func (b *moveBed) readMove() *agentv1.ReadMoveResponse {
	b.t.Helper()
	resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadMove{ReadMove: &agentv1.ReadMoveRequest{Id: moveID, Account: "alice"}}})
	if resp.GetError() != nil {
		b.t.Fatal(resp.GetError())
	}
	return resp.GetReadMove()
}

func (b *moveBed) move(q *agentv1.StartMoveRequest) *agentv1.MoveResult {
	b.t.Helper()
	if e := b.start(q); e != nil {
		b.t.Fatal(e)
	}
	if !b.m.step(b.t.Context()) {
		b.t.Fatal("there was no move to do")
	}
	return b.readMove().GetResult()
}

func (b *moveBed) wantMoved(res *agentv1.MoveResult) {
	b.t.Helper()
	if res.GetProblem() != "" {
		b.t.Fatalf("the move failed: %s", res.GetProblem())
	}
	for name, want := range map[string]string{
		"public_html/index.php": "example.com", "example.net/index.php": "example", "public_html/shop/index.php": "shop.example.com",
		"public_html/admin/.htaccess": "AuthUserFile \"/home/alice/.htpasswds/", "public_html/config.php": "/home2/anna/public_html/", // PHP finds it there
		"notes": "none", "sites/press/public/index.php": "none", "mail/example.com/info/subscriptions": "none", "etc/example.com/passwd": "none",
		".ssh/authorized_keys": "none", "logs/x.gz": "none", ".cpanel/a": "none", ".innkeeper/kept": "kept",
	} {
		if got := b.read("home/alice/" + name); !strings.Contains(got, want) || want == "none" && got != want {
			b.t.Errorf("%s is %.80q", name, got)
		}
	}
	if left, _ := filepath.Glob(b.root + "/home/alice/" + backup.RestoreFolder + "*"); len(left) != 0 {
		b.t.Errorf("%q are left", left)
	}
	var st unix.Stat_t
	if err := unix.Stat(b.root+"/home/alice/.htpasswds/public_html/admin/passwd", &st); err != nil || int(st.Gid) != b.web || st.Mode&0o777 != 0o640 {
		b.t.Errorf("the passwords of a folder: group %d, mode %o, %v", st.Gid, st.Mode, err)
	}
}

// TestLookEnds: whoever deletes an archive, or looks into it anew, ends what reads it.
func TestLookEnds(t *testing.T) {
	b := newMoveBed(t, anna())
	began, ended := make(chan struct{}, 2), make(chan struct{}, 2)
	b.m.archives.Run = func(ctx context.Context, _ []archives.View, _ []string, _ *os.File) error {
		began <- struct{}{}
		<-ctx.Done()
		ended <- struct{}{}
		return ctx.Err()
	}
	wait := func(what string, c chan struct{}) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(20 * time.Second):
			t.Fatal(what)
		}
	}
	look := func(id string) {
		t.Helper()
		resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartLook{StartLook: &agentv1.StartLookRequest{Id: id, Name: "cpmove-anna.tar.gz"}}})
		if resp.GetError() != nil {
			t.Fatal(resp.GetError())
		}
		wait("nothing reads", began)
	}
	look(moveID)
	look("11111111-7a47-4d0f-9a5e-2f1f0a7d5c21")
	wait("the first look goes on", ended)
	resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{Name: "cpmove-anna.tar.gz"}}})
	if resp.GetError() != nil {
		t.Fatal(resp.GetError())
	}
	wait("the second look goes on", ended)
}

// newNames are what changes when anna becomes alice.
func newNames() []*agentv1.MoveName {
	verifier, _ := database.Verifier(database.MariaDB, "nowhere")
	return []*agentv1.MoveName{
		{From: "anna_shop", To: "alice_shop"},
		{From: "anna_old", To: "alice_old"},
		{From: "anna_shop", To: "alice_shop", User: true},
		{From: "anna_old", To: "alice_old", User: true, Verifier: verifier},
	}
}

// TestNamesInSettings: names change in files that have a user with its password, and in no
// others.
func TestNamesInSettings(t *testing.T) {
	native := func(p string) string {
		v, err := database.Verifier(database.MariaDB, p)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	j := &moveJob{res: &agentv1.MoveResult{}, q: &agentv1.StartMoveRequest{
		Passwords: []*agentv1.MovePassword{{User: "anna_shop", Hash: []byte(mysqlpass.Make("it's secret", "12345678901234567890"))}},
		Names: []*agentv1.MoveName{
			{From: "anna_shop", To: "alice_shop"},
			{From: "anna_blog", To: "alice_blog"},
			{From: "anna_same", To: "alice_same"},
			{From: "anna_shop", To: "alice_shop", User: true},
			{From: "anna_blog", To: "alice_blog", User: true, Verifier: native("b l o g")},
			{From: "anna_same", To: "alice_same", User: true, Verifier: native("anna_same")},
			{From: "anna_lost", To: "alice_lost", User: true},
			{From: "stats", To: "stats", User: true, Verifier: native("s")},
		},
	}}
	j.wantPasswords()
	for i, c := range []struct{ name, in, want string }{
		{"a.php", "$u = 'anna_shop'; $p = 'wrong'; $d = 'anna_blog';", ""},
		{"b.php", `$u = 'anna_shop'; $p = 'it\'s secret'; $d = 'anna_blog'; $x = 'anna_shop2';`, `$u = 'alice_shop'; $p = 'it\'s secret'; $d = 'alice_blog'; $x = 'anna_shop2';`},
		{"c.env", "DB_USERNAME=anna_blog\nDB_PASSWORD=\"b l o g\"\nDB_DATABASE=anna_blog\n", "DB_USERNAME=alice_blog\nDB_PASSWORD=\"b l o g\"\nDB_DATABASE=alice_blog\n"},
		{"d.php", "// anna_blog and anna_shop, by hand", ""},
		// The password would change with the name.
		{"e.php", "$u = 'anna_same'; $p = 'anna_same';", ""},
		{"f.php", "'anna_lost', 'anything'", ""},
		// A second file with a password that was found before.
		{"g.php", `['user' => "anna_shop", 'pass' => "it's secret", 'db' => "anna_shop"]`, `['user' => "alice_shop", 'pass' => "it's secret", 'db' => "alice_shop"]`},
		// A user that keeps its name, with a database that does not.
		{"h.ini", "user = stats\npass = s\ndb = anna_blog\n", "user = stats\npass = s\ndb = alice_blog\n"},
	} {
		if c.want == "" {
			c.want = c.in
		}
		if got := j.settings(c.name, []byte(c.in)); string(got) != c.want {
			t.Errorf("%d: %s became %s", i, c.in, got)
		}
	}
	names := map[string]string{}
	for _, n := range j.res.GetNames() {
		names[n.GetFrom()] = fmt.Sprint(n.GetCount(), n.GetFiles())
	}
	if want := map[string]string{"anna_shop": "2 [b.php g.php]", "anna_blog": "3 [b.php c.env h.ini]"}; !maps.Equal(names, want) {
		t.Errorf("%v", names)
	}
	if p := j.res.GetPasswords(); len(p) != 1 || p[0].GetVerifier() != native("it's secret") || !slices.Equal(p[0].GetFiles(), []string{"b.php"}) {
		t.Errorf("%v", p)
	}
	// Where no name changes, nothing does, and known passwords are not looked for.
	j = &moveJob{res: &agentv1.MoveResult{}, q: &agentv1.StartMoveRequest{Names: []*agentv1.MoveName{{From: "stats", To: "stats", User: true, Verifier: native("s")}}}}
	j.wantPasswords()
	if got := j.settings("h.ini", []byte("user = stats\npass = s\n")); string(got) != "user = stats\npass = s\n" || len(j.wanted) != 0 {
		t.Errorf("%s, with %d wanted", got, len(j.wanted))
	}
}

// TestMoveNames: a site finds its database under the new name.
func TestMoveNames(t *testing.T) {
	b := newMoveBed(t, anna())
	b.file("home/alice/.innkeeper/kept", "kept", 0o600)
	q := b.ask()
	q.Names = newNames()
	res := b.move(q)
	b.wantMoved(res)
	if got := b.read("home/alice/public_html/config.php"); !strings.Contains(got, "'DB_NAME', 'alice_shop'") || strings.Contains(got, "anna_shop") {
		t.Errorf("config.php is %s", got)
	}
	if got := b.read("home/alice/public_html/other.php"); !strings.Contains(got, "anna_old") {
		t.Errorf("other.php, which has no password, is %s", got)
	}
	if n := res.GetNames(); len(n) != 1 || n[0].GetFrom() != "anna_shop" || n[0].GetCount() != 1 || !slices.Equal(n[0].GetFiles(), []string{"public_html/config.php"}) {
		t.Errorf("%v", n)
	}
}

// TestMove brings an account in, and says what came of each part.
func TestMove(t *testing.T) {
	b := newMoveBed(t, anna())
	b.file("home/alice/.innkeeper/kept", "kept", 0o600)
	res := b.move(b.ask())
	b.wantMoved(res)
	if res.GetFiles() < 12 || res.GetBytes() == 0 || res.GetRewritten() != 1 {
		t.Errorf("%d files, %d bytes, %d rewritten", res.GetFiles(), res.GetBytes(), res.GetRewritten())
	}
	left := map[string]uint64{}
	for _, l := range res.GetLeft() {
		left[l.GetReason()] = l.GetCount()
	}
	if left[landing.ReasonMail] != 2 || left[landing.ReasonPanel] != 2 || left[landing.ReasonKeys] != 1 {
		t.Errorf("left out: %v", left)
	}
	if len(res.GetDatabases()) != 2 || res.GetDatabases()[0].GetProblem() != "" || res.GetDatabases()[0].GetTables() != 1 {
		t.Errorf("databases: %v", res.GetDatabases())
	}
	if d := b.restoreBed.m.foreign["alice_shop"]; !strings.Contains(d, "Guest 3 of anna_shop") {
		t.Errorf("alice_shop got %.100q", d)
	}
	// With the database that was there before, its users' rights went.
	calls := b.restoreBed.m.calls
	if at := slices.Index(calls, "apply user alice_shop"); at < slices.Index(calls, "reset alice_shop") || b.restoreBed.m.user.Grants["alice_shop"] != "all" {
		t.Errorf("a user has no rights after a move: %q", calls)
	}
	p := map[string]*agentv1.MovedPassword{}
	for _, x := range res.GetPasswords() {
		p[x.GetUser()] = x
	}
	verifier, _ := database.Verifier(database.MariaDB, "it's secret")
	if x := p["anna_shop"]; x.GetVerifier() != verifier || !slices.Equal(x.GetFiles(), []string{"public_html/config.php"}) {
		t.Errorf("anna_shop: %v", x)
	}
	if x := p["anna_old"]; x.GetVerifier() != "" || !slices.Equal(x.GetFiles(), []string{"public_html/other.php"}) {
		t.Errorf("anna_old: %v", x)
	}
	if x := p["anna"]; x == nil || x.GetVerifier() != "" {
		t.Errorf("anna: %v", x)
	}
	if len(b.edge.brought["alice"]) != 2 || !strings.Contains(b.edge.brought["alice"][0], "PRIVATE KEY") {
		t.Errorf("%d certificates came along", len(b.edge.brought["alice"]))
	}
	if c := res.GetCertificates(); len(c) != 3 || c[0].GetProblem() != "" || c[2].GetProblem() == "" {
		t.Errorf("certificates: %v", c)
	}
	if b.m.goesOn("alice") || b.r.goesOn("alice") || b.r.goesOnAnywhere() {
		t.Error("the move still goes on")
	}
	if _, err := os.Stat(b.m.dir("alice", restoreRequestFile)); err == nil {
		t.Error("the hashes of passwords are still on the disk")
	}

	// Once more, over what is there, and after a restart of the agent.
	b.file("home/alice/public_html/from-the-first-try", "x", 0o600)
	q := b.ask()
	q.Id = "11111111-7a47-4d0f-9a5e-2f1f0a7d5c21"
	b.again()
	if e := b.start(q); e != nil {
		t.Fatal(e)
	}
	b.m.step(t.Context())
	if b.read("home/alice/public_html/from-the-first-try") != "none" || !strings.Contains(b.read("home/alice/public_html/index.php"), "example.com") {
		t.Error("the second try did not begin anew")
	}

	// It is forgotten with its project.
	if err := b.m.removeAccount(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.m.dir("alice")); err == nil || len(b.edge.brought) != 0 {
		t.Error("something of it is left")
	}
}

// TestMoveMail fills mailboxes: with what is a message, its number and its folder, and
// nothing else.
func TestMoveMail(t *testing.T) {
	a := anna()
	box := "homedir/mail/example.com/info/"
	a.Files["homedir/mail/cur/9.own.source,S=4:2,"] = "mine"
	a.Files["homedir/mail/dovecot-uidlist"] = "3 V7 N10 Gx\n9 :9.own.source,S=4\n"
	a.Files["homedir/mail/example.com/other/cur/8.x.source,S=4:2,S"] = "lost"
	a.Files[box+"dovecot.index"], a.Files[box+"maildirsize"], a.Files[box+"cur/.hidden"] = "x", "x", "x"
	a.Files[box+"tmp/half"] = "x"
	a.Files[box+"dovecot-keywords"] = "0 Important\n"
	name := a.Message("info", 0)
	a.Same = map[string]string{
		box + ".Archive/cur/7.copy.source,S=9:2,S":  name,
		box + ".Archive/cur/6.lost.source,S=9:2,S":  "homedir/mail/example.com/other/cur/8.x.source,S=4:2,S",
		"homedir/mail/.Copies/cur/5.copy.source:2,": name,
	}
	b := newMoveBed(t, a)
	b.withMail()
	d := b.objects[post.DomainKind][0].GetMailDomain()
	d.Mailboxes = append(d.Mailboxes, &agentv1.MailboxSpec{Id: "now-3", Name: "carl"})
	b.m.waitMailbox = 0
	old := "home/.innkeeper/mail/alice/now-2/Maildir/cur/1.before.h:2,S"
	b.file(old, "of a first try", 0o600)
	b.file("home/.innkeeper/mail/alice/now-2/own-rules/webmail.sieve", "discard;", 0o600)
	q := b.ask()
	q.Mailboxes = []*agentv1.MoveMailbox{
		{Name: "example.com/info", To: "now-2", Address: "info@example.com", Rules: "vacation \"x\";\n"},
		{Name: ".", To: "now-1", Address: "anna@example.com"},
		{Name: "example.com/gone", To: "now-9", Address: "gone@example.com"},
		{To: "now-3", Address: "carl@example.com", Rules: "keep;\n"},
	}
	res := b.move(q)
	if res.GetProblem() != "" || len(res.GetMailboxes()) != 4 {
		t.Fatalf("%v", res)
	}
	info, own, gone, carl := res.GetMailboxes()[0], res.GetMailboxes()[1], res.GetMailboxes()[2], res.GetMailboxes()[3]
	if info.GetMessages() != 4 || info.GetBytes() == 0 || !strings.Contains(info.GetProblem(), "Not all of its messages could be brought here: a message is the same as one that does not come along.") {
		t.Errorf("info: %v", info)
	}
	if own.GetMessages() != 2 || own.GetProblem() != "" || carl.GetProblem() != "" {
		t.Errorf("the account's own: %v, and carl's %v", own, carl)
	}
	if gone.GetMessages() != 0 || !strings.Contains(gone.GetProblem(), "the mailbox is not on this server.") {
		t.Errorf("gone: %v", gone)
	}
	in := "home/.innkeeper/mail/alice/now-2/"
	for name, want := range map[string]string{
		in + "Maildir/" + strings.TrimPrefix(name, box): "Hello info.", in + "Maildir/.Archive/cur/7.copy.source,S=9:2,S": "Hello info.", in + "Maildir/dovecot-uidlist": "3 V1700000000",
		in + "Maildir/dovecot-keywords": "Important", in + "Maildir/subscriptions": "Trash",
		in + "Maildir/dovecot.index": "none", in + "Maildir/maildirsize": "none", in + "Maildir/tmp/half": "none", in + "Maildir/cur/.hidden": "none",
		old: "none", in + "own-rules/webmail.sieve": "vacation",
		"home/.innkeeper/mail/alice/now-1/Maildir/cur/9.own.source,S=4:2,":            "mine",
		"home/.innkeeper/mail/alice/now-1/Maildir/dovecot-uidlist":                    "3 V7",
		"home/.innkeeper/mail/alice/now-1/Maildir/.Copies/cur/5.copy.source:2,":       "Hello info.",
		"home/.innkeeper/mail/alice/now-3/own-rules/webmail.sieve":                    "keep;",
		"home/alice/mail/example.com/other/cur/8.x.source,S=4:2,S":                    "none",
		"home/.innkeeper/mail/alice/now-2/Maildir/.Archive/cur/6.lost.source,S=9:2,S": "none",
	} {
		if got := b.read(name); !strings.Contains(got, want) || want == "none" && got != want {
			t.Errorf("%s is %.60q, not %q", name, got, want)
		}
	}
	if left, _ := filepath.Glob(b.root + "/home/.innkeeper/mail/alice/.restore-*"); len(left) != 0 {
		t.Errorf("%q are left", left)
	}

	// Once more: nothing is there twice.
	q.Id = "11111111-7a47-4d0f-9a5e-2f1f0a7d5c21"
	if e := b.start(q); e != nil {
		t.Fatal(e)
	}
	b.m.step(t.Context())
	if got, _ := filepath.Glob(b.root + "/" + in + "Maildir/cur/*"); len(got) != 2 {
		t.Errorf("after a second try: %q", got)
	}
}

// TestMoveGoesOn begins anew after the agent was cut short.
func TestMoveGoesOn(t *testing.T) {
	b := newMoveBed(t, anna())
	b.file("home/alice/.innkeeper/kept", "kept", 0o600)
	if e := b.start(b.ask()); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	b.tick = func() error { cancel(); return nil }
	b.m.step(ctx)
	if r := b.readMove(); r.GetResult() != nil || !b.m.goesOn("alice") || !b.r.goesOn("alice") {
		t.Fatalf("it ended: %v", r)
	}
	b.tick = func() error { return nil }
	b.again()
	if r := b.readMove(); r.GetAt() != "waiting" {
		t.Errorf("it is at %q", r.GetAt())
	}
	if resp := b.r.start(restoreRequest("x", fileItem("notes"))); resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a restore began meanwhile: %v", resp)
	}
	b.m.step(t.Context())
	b.wantMoved(b.readMove().GetResult())
}

// TestMoveFails says why, and leaves nothing half-way.
func TestMoveFails(t *testing.T) {
	for name, c := range map[string]struct {
		break_ func(b *moveBed, q *agentv1.StartMoveRequest)
		want   string
	}{
		"a full disk": {func(b *moveBed, _ *agentv1.StartMoveRequest) {
			b.tick = func() error { return errors.New("write a: no space left on device") }
		}, "No space left|no space left"},
		"too large": {func(_ *moveBed, q *agentv1.StartMoveRequest) { q.Bytes = 1 << 60 }, "has room for"},
		"an archive that is cut": {func(b *moveBed, _ *agentv1.StartMoveRequest) {
			body := b.read("var/lib/innkeeper/agent/arrivals/cpmove-anna.tar.gz")
			b.file("var/lib/innkeeper/agent/arrivals/cpmove-anna.tar.gz", body[:len(body)/2], 0o600)
		}, "unexpected EOF"},
		"an archive that is gone": {func(b *moveBed, _ *agentv1.StartMoveRequest) {
			if err := os.Rename(b.m.folder+"/cpmove-anna.tar.gz", b.m.folder+"/x"); err != nil {
				b.t.Fatal(err)
			}
		}, "is not in"},
		"no longer held": {func(b *moveBed, _ *agentv1.StartMoveRequest) { b.objects[account.Kind][0].GetAccount().Held = false }, "no longer held"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newMoveBed(t, anna())
			q := b.ask()
			q.Bytes = 0
			if name == "too large" {
				c.break_(b, q)
			}
			if e := b.start(q); e != nil {
				t.Fatal(e)
			}
			if name != "too large" {
				c.break_(b, q)
			}
			b.m.step(t.Context())
			res := b.readMove().GetResult()
			ok := false
			for w := range strings.SplitSeq(c.want, "|") {
				ok = ok || strings.Contains(res.GetProblem(), w)
			}
			if !ok {
				t.Errorf("the problem is %q", res.GetProblem())
			}
			if left, _ := filepath.Glob(b.root + "/home/alice/" + backup.RestoreFolder + "*"); len(left) != 0 {
				t.Errorf("%q are left", left)
			}
			if name != "no longer held" && name != "an archive that is gone" && b.read("home/alice/public_html/index.php") != "none" {
				t.Error("half of the files are in their places")
			}
		})
	}
}

// brokenEngine fails to load one database.
type brokenEngine struct{ *tickingEngine }

func (e brokenEngine) LoadForeign(ctx context.Context, name string, from io.Reader, as *syscall.Credential) (dump.Foreign, error) {
	if name == "alice_shop" {
		_, _ = io.CopyN(io.Discard, from, 10) // and leaves the rest
		return dump.Foreign{Expected: 3, Tables: 1, Failed: 2, Errors: []string{"Error 1050: x"}}, errors.New("MariaDB went away while it was loaded")
	}
	return e.tickingEngine.LoadForeign(ctx, name, from, as)
}

// TestMoveDatabases goes on after a database that cannot be loaded, that is not
// here, or that is not in the archive.
// TestMoveTries ends the search for a password, however many files name its user.
func TestMoveTries(t *testing.T) {
	h, err := mysqlpass.ParseHash(mysqlpass.Make("nowhere", "12345678901234567890"))
	if err != nil {
		t.Fatal(err)
	}
	w := &wantedPassword{user: "anna_old", hash: h, found: &agentv1.MovedPassword{User: "anna_old"}, tried: map[string]bool{}}
	j := &moveJob{wanted: []*wantedPassword{w}}
	file := func(n int) []byte {
		var b strings.Builder
		b.WriteString("$user = 'anna_old';\n")
		for i := range 100 {
			fmt.Fprintf(&b, "$a%d = 'text-%d-%d';\n", i, n, i)
		}
		return []byte(b.String())
	}
	j.settings("a.php", file(0))
	first := j.tries
	if first < 100 || first != len(w.tried) {
		t.Errorf("%d tries of %d texts", first, len(w.tried))
	}
	j.settings("b.php", file(0))
	if j.tries != first {
		t.Errorf("the same texts were tried again: %d and %d tries", first, j.tries)
	}
	for i := range maxTries {
		w.tried[fmt.Sprint("other ", i)] = true
	}
	j.settings("c.php", file(1))
	if j.tries != first || len(w.found.GetFiles()) != 3 {
		t.Errorf("%d and %d tries, and the files %q", first, j.tries, w.found.GetFiles())
	}
	// Another user has tries of its own, until all are used up.
	w.tried, j.tries = map[string]bool{}, maxAllTries
	if j.settings("d.php", file(2)); j.tries != maxAllTries {
		t.Errorf("%d tries", j.tries)
	}
}

func TestMoveDatabases(t *testing.T) {
	b := newMoveBed(t, anna())
	b.r.databases.engines[database.MariaDB] = brokenEngine{b.r.databases.engines[database.MariaDB].(*tickingEngine)} //nolint:forcetypeassert // it is
	q := b.ask()
	q.Databases = append(q.Databases, &agentv1.MoveDatabase{Engine: database.MariaDB, Name: "anna_none", To: "alice_none"}, &agentv1.MoveDatabase{Engine: database.PostgreSQL, Name: "anna_pg", To: "alice_pg"})
	b.objects[database.Kind] = append(b.objects[database.Kind], dbObject("alice", database.MariaDB, "alice_lost"))
	q.Databases = append(q.Databases, &agentv1.MoveDatabase{Engine: database.MariaDB, Name: "anna_lost", To: "alice_lost"})
	res := b.move(q)
	if res.GetProblem() != "" || !strings.Contains(b.read("home/alice/public_html/index.php"), "example.com") {
		t.Fatalf("the files did not come: %s", res.GetProblem())
	}
	got := map[string]*agentv1.MovedDatabase{}
	for _, d := range res.GetDatabases() {
		got[d.GetName()] = d
	}
	for name, want := range map[string]string{
		"alice_shop": "went away", "alice_old": "", "alice_none": "is not on this server", "alice_pg": "does not run", "alice_lost": "has no copy",
	} {
		if p := got[name].GetProblem(); !strings.Contains(p, want) || want == "" && p != "" {
			t.Errorf("%s: %q", name, p)
		}
	}
	if d := got["alice_shop"]; d.GetExpectedTables() != 3 || d.GetTables() != 1 || d.GetFailed() != 2 || len(d.GetErrors()) != 1 {
		t.Errorf("alice_shop: %v", d)
	}
}

func TestMoveRefuses(t *testing.T) {
	b := newMoveBed(t, anna())
	for name, change := range map[string]func(q *agentv1.StartMoveRequest){
		"an ID":            func(q *agentv1.StartMoveRequest) { q.Id = "x" },
		"another project":  func(q *agentv1.StartMoveRequest) { q.Account = "bobby" },
		"an old home":      func(q *agentv1.StartMoveRequest) { q.OldHome = "/etc" },
		"a way out":        func(q *agentv1.StartMoveRequest) { q.Name = "../x" },
		"a hidden file":    func(q *agentv1.StartMoveRequest) { q.Name = ".x" },
		"no archive":       func(q *agentv1.StartMoveRequest) { q.Name = "x" },
		"others' database": func(q *agentv1.StartMoveRequest) { q.Databases[0].To = "bobby_shop" },
		"twice":            func(q *agentv1.StartMoveRequest) { q.Databases[0].To = "alice_old" },
		"an engine":        func(q *agentv1.StartMoveRequest) { q.Databases[0].Engine = "oracle" },
	} {
		q := b.ask()
		change(q)
		if e := b.start(q); e == nil {
			t.Errorf("%s was taken", name)
		}
	}
	// The control plane may ask before the project has come here.
	early := b.ask()
	early.Account, early.Databases = "carla", nil
	if e := b.start(early); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a project that the server does not know yet: %v", e)
	}
	b.objects[account.Kind][0].GetAccount().Held = false
	if e := b.start(b.ask()); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("a project that runs was filled: %v", e)
	}
	b.objects[account.Kind][0].GetAccount().Held = true
	if err := errors.Join(os.Symlink("/etc", b.m.folder+"/link"), unix.Mkfifo(b.m.folder+"/pipe", 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"link", "pipe"} {
		q := b.ask()
		q.Name = n
		if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
			t.Errorf("a %s was taken: %v", n, e)
		}
	}
	if e := b.start(b.ask()); e != nil {
		t.Fatal(e)
	}
	if e := b.start(b.ask()); e != nil {
		t.Errorf("asked again: %v", e)
	}
	q := b.ask()
	q.Id = "11111111-7a47-4d0f-9a5e-2f1f0a7d5c21"
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("two at once: %v", e)
	}
	resp := b.m.deleteArrival("cpmove-anna.tar.gz")
	if resp.GetError().GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("an archive went while it was needed: %v", resp)
	}
}

func TestArrivals(t *testing.T) {
	b := newMoveBed(t, anna())
	b.file("var/lib/innkeeper/agent/arrivals/big.tar.gz.part00002", "bb", 0o600)
	b.file("var/lib/innkeeper/agent/arrivals/big.tar.gz.part00001", "a", 0o600)
	b.file("var/lib/innkeeper/agent/arrivals/.hidden", "a", 0o600)
	b.file("var/lib/innkeeper/agent/arrivals/anna/version", "a", 0o600)
	if err := os.Symlink("/etc", b.m.folder+"/link"); err != nil {
		t.Fatal(err)
	}
	list := func() []*agentv1.Arrival { return b.m.list().GetListArrivals().GetArrivals() }
	all := list()
	if len(all) != 3 || all[0].GetName() != "anna" || !all[0].GetFolder() || all[1].GetName() != "big.tar.gz.part00001" || all[1].GetParts() != 2 || all[1].GetBytes() != 3 ||
		all[2].GetName() != "cpmove-anna.tar.gz" || all[2].GetBytes() == 0 || all[2].GetParts() != 0 {
		t.Errorf("there are %v", all)
	}
	for _, n := range []string{"big.tar.gz.part00001", "anna"} {
		if e := b.m.deleteArrival(n).GetError(); e != nil {
			t.Error(e)
		}
	}
	if all := list(); len(all) != 1 {
		t.Errorf("there are %v", all)
	}
	for _, n := range []string{"..", ".hidden", "link", "../../../etc", ""} {
		if e := b.m.deleteArrival(n).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
			t.Errorf("%q: %v", n, e)
		}
	}
	if fi, err := os.Stat(b.m.folder); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the folder: %v, %v", fi, err)
	}
}

func unpackJSON(t *testing.T, b []byte, v any) {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(z).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestLook(t *testing.T) {
	b := newMoveBed(t, anna())
	b.file("var/lib/innkeeper/agent/arrivals/not.tar", strings.Repeat("no archive ", 200), 0o600)
	look := func(id, name string, contents bool) *agentv1.ReadLookResponse {
		t.Helper()
		if e := b.m.startLook(&agentv1.StartLookRequest{Id: id, Name: name}).GetError(); e != nil {
			t.Fatal(e)
		}
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
			r := b.m.readLook(&agentv1.ReadLookRequest{Id: id, Contents: contents}).GetReadLook()
			if r.GetDone() {
				return r
			}
			if time.Now().After(end) {
				t.Fatal("the look does not end")
			}
		}
	}
	r := look(moveID, "cpmove-anna.tar.gz", false)
	var m cpmove.Manifest
	unpackJSON(t, r.GetManifest(), &m)
	if r.GetProblem() != "" || m.Account.User != "anna" || m.Account.HomePath != "/home2/anna" || len(r.GetContents()) != 0 || r.GetBytes() == 0 {
		t.Errorf("%s, %+v", r.GetProblem(), m.Account)
	}
	var c cpmove.Contents
	unpackJSON(t, look(moveID, "cpmove-anna.tar.gz", true).GetContents(), &c)
	if len(c.Logins) != 3 || !strings.Contains(c.Cron, "job.php") || c.SSHKeys == "" || len(c.Zones) != 2 {
		t.Errorf("%+v", c)
	}
	for _, l := range c.Logins {
		if l.Name != "anna_shop" {
			continue
		}
		if h, err := mysqlpass.ParseHash(string(l.Secret)); err != nil || !h.Is("it's secret") {
			t.Errorf("the hash of MySQL 8 did not come through: %q, %v", l.Secret, err)
		}
	}
	if r := look("11111111-7a47-4d0f-9a5e-2f1f0a7d5c21", "not.tar", false); r.GetProblem() == "" || len(r.GetManifest()) != 0 {
		t.Errorf("no archive: %v", r)
	}
	if e := b.m.readLook(&agentv1.ReadLookRequest{Id: "x"}).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Error(e)
	}
	if e := b.m.startLook(&agentv1.StartLookRequest{Id: moveID[:35] + "9", Name: "../x"}).GetError(); e == nil {
		t.Error("a way out was taken")
	}
}

// TestNotMadeYet: the control plane knows of a project before the agent has made it, and asks again.
func TestNotMadeYet(t *testing.T) {
	b := newMoveBed(t, anna())
	home := b.root + "/home/alice"
	if err := os.Rename(home, home+".later"); err != nil {
		t.Fatal(err)
	}
	whole := restoreRequest("")
	whole.Whole = true
	early := func() []*agentv1.AgentError {
		return []*agentv1.AgentError{b.start(b.ask()), b.r.start(whole).GetError()}
	}
	for n, e := range early() {
		if e.GetCode() != agentv1.AgentError_CODE_BUSY || e.GetMessage() != notMade {
			t.Errorf("%d: %v", n, e)
		}
	}
	if err := os.WriteFile(home, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if e := b.start(b.ask()); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("with a file in its place: %v", e)
	}
	if err := errors.Join(os.Remove(home), os.Rename(home+".later", home)); err != nil {
		t.Fatal(err)
	}
	// It has a home, and its limits are yet to come.
	made := false
	b.r.settled = func(acct string) bool { return made && acct == "alice" }
	for n, e := range early() {
		if e.GetCode() != agentv1.AgentError_CODE_BUSY || e.GetMessage() != notMade {
			t.Errorf("%d, without its limits: %v", n, e)
		}
	}
	made = true
	if res := b.move(b.ask()); res.GetProblem() != "" {
		t.Errorf("once it is there: %v", res)
	}
}
