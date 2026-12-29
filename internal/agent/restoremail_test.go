// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

const (
	mailNow    = "home/.innkeeper/mail/alice/now-1/Maildir/"
	mailBefore = "snap/mail/"
)

// withMail gives the project two mailboxes. anna's was made again since the backup,
// and bert's is newer than it.
func (b *restoreBed) withMail() *mailRunner {
	b.t.Helper()
	b.objects[post.DomainKind] = []*agentv1.DesiredObject{{Id: "m", Kind: post.DomainKind, Generation: 1, Spec: &agentv1.DesiredObject_MailDomain{MailDomain: &agentv1.MailDomainSpec{
		Account: "alice", Uid: 100000, Name: "example.com",
		Mailboxes: []*agentv1.MailboxSpec{{Id: "now-1", Name: "anna", SizeBytes: 10 << 20}, {Id: "now-2", Name: "bert"}},
	}}}}
	run := &mailRunner{}
	b.mailer = &mailserver.Server{Root: b.root, Run: run, Now: time.Now, Chown: func(context.Context, string, string) error { return nil }}
	b.r.mailbox = b.mailer.Return
	b.file(mailNow+"cur/1.a.h,S=3:2,S", "one", 0o600)
	b.file(mailBefore+"then-1/Maildir/cur/1.a.h,S=3:2,", "one", 0o600)
	b.file(mailBefore+"then-1/Maildir/new/2.b.h,S=3", "two", 0o600)
	b.file(mailBefore+"then-1/Maildir/tmp/9.z.h", "half", 0o600)
	b.file(mailBefore+"then-1/Maildir/.Old.Entw&APw-rfe/cur/3.c.h,S=5:2,Da", "three", 0o600)
	b.file(mailBefore+"then-1/Maildir/subscriptions", "V\t2\n\nOld\tEntw&APw-rfe\n", 0o600)
	b.file(mailBefore+"then-1/own-rules/webmail.sieve", "keep;", 0o600)
	b.file(mailBefore+"then-1/webmail.sqlite", "contacts", 0o600)
	b.file(mailBefore+"then-2/Maildir/cur/4.d.h,S=4:2,", "four", 0o600)
	b.file("snap/config/server.json", fmt.Sprintf(`{"format":1,"uid":%d,"web_gid":%d,"mailboxes":{"then-1":"anna@example.com","then-2":"gone@example.com"}}`, b.uid, b.web), 0o600)
	return run
}

type mailRunner struct{ cmds []string }

// fakeBoxes has what mailboxes have in webmail.
type fakeBoxes map[string]string

func (f fakeBoxes) Save(_, id string, to io.Writer) error {
	if f[id] == "" {
		return fs.ErrNotExist
	}
	_, err := io.WriteString(to, f[id])
	return err
}

func (f fakeBoxes) Restore(acct string, uid uint32, id string, from io.Reader) error {
	b, err := io.ReadAll(from)
	if f[id] == "" {
		f[id] = fmt.Sprintf("%s %d %s", acct, uid, b)
	}
	return err
}

func (r *mailRunner) Run(_ context.Context, _ []string, name string, args ...string) error {
	r.cmds = append(r.cmds, name+" "+strings.Join(args, " "))
	return nil
}

func mailItem(address, folder, to string) *agentv1.RestoreItem {
	return &agentv1.RestoreItem{Item: &agentv1.RestoreItem_Mailbox{Mailbox: &agentv1.RestoreMailbox{Address: address, Folder: folder, To: to}}}
}

func TestListBackupMailboxes(t *testing.T) {
	b := newRestoreBed(t)
	list := func() string {
		resp := b.r.listMail(t.Context(), &agentv1.ListBackupMailboxesRequest{Source: restoreRequest("").GetSource()})
		if resp.GetError() != nil {
			t.Fatal(resp)
		}
		var out []string
		for _, m := range resp.GetListBackupMailboxes().GetMailboxes() {
			s := fmt.Sprintf("%s %d %d:", m.GetAddress(), m.GetMessages(), m.GetBytes())
			for _, f := range m.GetFolders() {
				s += fmt.Sprintf(" %s %d %d", f.GetName(), f.GetMessages(), f.GetBytes())
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	if got := list(); got != "" {
		t.Errorf("a backup without mail has %s", got)
	}
	b.withMail()
	if got := list(); got != "anna@example.com 3 11: INBOX 2 6 Old/Entwürfe 1 5, gone@example.com 1 4: INBOX 1 4" {
		t.Errorf("the backup has %s", got)
	}
}

// left checks that nothing is gathered any more.
func (b *restoreBed) noMailLeft() {
	b.t.Helper()
	b.tidy()
	list, _ := os.ReadDir(b.root + "/home/.innkeeper/mail/alice")
	for _, e := range list {
		if strings.HasPrefix(e.Name(), ".") {
			b.t.Errorf("%s is left", e.Name())
		}
	}
}

func TestRestoreMailbox(t *testing.T) {
	b := newRestoreBed(t)
	run := b.withMail()
	boxes := fakeBoxes{}
	b.r.webmail = boxes
	got := b.restore(restoreRequest("again", mailItem("anna@example.com", "", "now-1")))
	if got.GetProblem() != "" || got.GetMissing() != "" || got.GetMessages() != 2 || got.GetFolder() != "" {
		t.Fatalf("result %v", got)
	}
	for name, want := range map[string]string{
		"cur/1.a.h,S=3:2,S": "one", "cur/1.a.h,S=3:2,": "none", "new/2.b.h,S=3": "two", ".Old.Entw&APw-rfe/cur/3.c.h,S=5:2,D": "three",
		"subscriptions": "V\t2\n\nOld\tEntw&APw-rfe\n", "tmp/9.z.h": "none", "cur/9.z.h": "none",
	} {
		if got := b.read(mailNow + name); got != want {
			t.Errorf("%s is %q", name, got)
		}
	}
	// Its rules and what it had in webmail came with it.
	const box = "home/.innkeeper/mail/alice/now-1/"
	if to, err := os.Readlink(b.root + "/" + box + "own-rules.active"); err != nil || to != "own-rules/webmail.sieve" || b.read(box+to) != "keep;" || boxes["now-1"] != fmt.Sprintf("alice %d contacts", b.uid) {
		t.Errorf("the rules are %q, %v, and webmail has %v", to, err, boxes)
	}
	if got := strings.Join(run.cmds, "\n"); !strings.Contains(got, "-u anna@example.com messages vsize Old/Entwürfe") {
		t.Errorf("Dovecot does not hear of it: %s", got)
	}
	if b.read("home/alice/again") != "none" {
		t.Error("there is a folder for files")
	}
	b.noMailLeft()

	// All of it is there now. Beside other parts, it is as well.
	b.restart()
	b.withMail()
	q := restoreRequest("again", fileItem("notes"), mailItem("anna@example.com", "", "now-1"))
	q.Id = strings.Replace(restoreID, "1", "2", 1)
	if resp := b.r.start(q); resp.GetError() != nil {
		t.Fatal(resp)
	}
	b.r.step(t.Context())
	got = b.r.read(&agentv1.ReadRestoreRequest{Id: q.Id, Account: "alice"}).GetReadRestore().GetResult()
	if got.GetProblem() != "" || got.GetMessages() != 0 || got.GetFolder() != "again" || b.read("home/alice/again/notes") != "before" {
		t.Errorf("the second time: %v", got)
	}
}

func TestRestoreMailFolder(t *testing.T) {
	b := newRestoreBed(t)
	b.withMail()
	if got := b.restore(restoreRequest("again", mailItem("anna@example.com", "Old/Entwürfe", "now-1"))); got.GetProblem() != "" || got.GetMessages() != 1 {
		t.Fatalf("result %v", got)
	}
	if b.read(mailNow+".Old.Entw&APw-rfe/cur/3.c.h,S=5:2,D") != "three" || b.read(mailNow+"new/2.b.h,S=3") != "none" || !strings.Contains(b.read(mailNow+"subscriptions"), "Old\t") {
		t.Error("not this folder alone came back")
	}
	b.noMailLeft()

	b = newRestoreBed(t)
	b.withMail()
	// What was in another mailbox goes where it is asked for.
	if got := b.restore(restoreRequest("again", mailItem("gone@example.com", "INBOX", "now-2"), mailItem("anna@example.com", "INBOX", "now-1"))); got.GetProblem() != "" || got.GetMessages() != 2 {
		t.Fatalf("result %v", got)
	}
	if b.read("home/.innkeeper/mail/alice/now-2/Maildir/cur/4.d.h,S=4:2,") != "four" || b.read(mailNow+"new/2.b.h,S=3") != "two" || b.read(mailNow+".Old.Entw&APw-rfe/cur/3.c.h,S=5:2,D") != "none" {
		t.Error("not the inboxes alone came back")
	}
}

func TestRestoreMailRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		change  func(b *restoreBed)
		item    *agentv1.RestoreItem
		problem string
	}{
		"not in the backup": {nil, mailItem("bert@example.com", "", "now-2"), "bert@example.com: it is not in the backup. Nothing was changed."},
		"no such folder":    {nil, mailItem("anna@example.com", "Sent", "now-1"), "Sent of anna@example.com: it is not in the backup. Nothing was changed."},
		"no room": {func(b *restoreBed) {
			b.file(mailBefore+"then-1/Maildir/cur/5.e.h", strings.Repeat("x", 11<<20), 0o600)
		}, mailItem("anna@example.com", "", "now-1"), "anna@example.com: it has room for 10 MiB, and the messages that it lacks take 12 MiB: make it larger first. Nothing was changed."},
		"a full disk": {func(b *restoreBed) {
			b.r.host.Free = func(string) (uint64, error) { return 1 << 30, nil }
		}, mailItem("anna@example.com", "", "now-1"), "anna@example.com: there is not enough room on the server's disk for the messages. Nothing was changed."},
		"it was cut off": {func(b *restoreBed) {
			n := 0
			b.tick = func() error {
				if n++; n == 3 {
					return errors.New("the bucket is gone")
				}
				return nil
			}
		}, mailItem("anna@example.com", "", "now-1"), "anna@example.com: the bucket is gone. Nothing was changed."},
	} {
		b := newRestoreBed(t)
		b.withMail()
		if tc.change != nil {
			tc.change(b)
		}
		if got := b.restore(restoreRequest("again", tc.item)); got.GetProblem() != tc.problem || got.GetMessages() != 0 {
			t.Errorf("%s: %v", name, got)
		}
		if b.read(mailNow+"new/2.b.h,S=3") != "none" {
			t.Errorf("%s: something came back", name)
		}
		b.noMailLeft()
	}
	b := newRestoreBed(t)
	b.withMail()
	for name, items := range map[string][]*agentv1.RestoreItem{
		"another project's":  {mailItem("anna@example.com", "", "then-1")},
		"twice":              {mailItem("anna@example.com", "", "now-1"), mailItem("gone@example.com", "INBOX", "now-1")},
		"the same folder":    {mailItem("anna@example.com", "INBOX", "now-1"), mailItem("anna@example.com", "INBOX", "now-1")},
		"out of the mailbox": {mailItem("anna@example.com", "", "../now-1")},
	} {
		if resp := b.r.start(restoreRequest("again", items...)); resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", name, resp)
		}
	}
}

// A whole project gets the numbers of its messages, too, and what is newer than the
// backup does not keep it closed.
func TestRestoreMailOfAWholeProject(t *testing.T) {
	b := newRestoreBed(t)
	b.withMail()
	b.file(mailBefore+"then-1/Maildir/dovecot-uidlist", "3 V1 N9", 0o600)
	if err := os.RemoveAll(path.Join(b.root, mailNow)); err != nil {
		t.Fatal(err)
	}
	b.objects["account"][0].GetAccount().Held = true
	q := restoreRequest("", mailItem("anna@example.com", "", "now-1"), mailItem("bert@example.com", "", "now-2"))
	q.Whole = true
	got := b.restore(q)
	if got.GetProblem() != "" || got.GetMissing() != "" || got.GetMessages() != 3 {
		t.Fatalf("result %v", got)
	}
	if b.read(mailNow+"dovecot-uidlist") != "3 V1 N9" || b.read(mailNow+".Old.Entw&APw-rfe/cur/3.c.h,S=5:2,Da") != "three" || b.read("home/alice/notes") != "before" {
		t.Error("not all came back")
	}
	b.noMailLeft()

	// Without a mail server, the rest comes back.
	b = newRestoreBed(t)
	b.withMail()
	b.r.mailbox = nil
	b.objects["account"][0].GetAccount().Held = true
	if got := b.restore(q); got.GetProblem() != "The mail of anna@example.com could not be put back: this agent has no mail server." || b.read("home/alice/notes") != "before" {
		t.Errorf("without a mail server: %v", got)
	}
}

// TestKeepWebmail: before a backup, what people have in webmail is beside their messages.
func TestKeepWebmail(t *testing.T) {
	b := newRestoreBed(t)
	b.withMail()
	b.r.webmail = fakeBoxes{"now-1": "anna's contacts"}
	b.file("home/.innkeeper/mail/alice/now-2/webmail.sqlite", "of long ago", 0o600)
	b.r.keepWebmail("alice", 100000, map[string]string{"now-1": "anna@example.com", "now-2": "bert@example.com"})
	if got := b.read("home/.innkeeper/mail/alice/now-1/webmail.sqlite"); got != "anna's contacts" {
		t.Errorf("anna's is %q", got)
	}
	if got := b.read("home/.innkeeper/mail/alice/now-2/webmail.sqlite"); got != "none" {
		t.Errorf("bert's is %q, who never opened webmail", got)
	}
}
