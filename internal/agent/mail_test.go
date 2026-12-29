// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/agent/spamfilter"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

type fakeMailServer struct {
	has                    mailserver.Settings
	runs, renewed          bool
	fail, trouble          error
	uses                   map[string]mailserver.Use
	emptied, forgotten     []string
	purged, ensured, count int
}

func (f *fakeMailServer) Ensure(_ context.Context, want mailserver.Settings) error {
	f.ensured++
	if f.fail == nil {
		f.has, f.runs = want, true
		return f.trouble
	}
	return f.fail
}

func (f *fakeMailServer) Stop(context.Context) error { f.runs = false; return nil }

func (f *fakeMailServer) Empty(project string) error {
	f.emptied = append(f.emptied, project)
	return nil
}

func (f *fakeMailServer) Purge() error { f.purged++; return nil }

func (f *fakeMailServer) ForgetImages(map[string]map[string]bool, func(string) bool) error {
	return nil
}

func (f *fakeMailServer) Forget(project string) error {
	f.forgotten = append(f.forgotten, project)
	return nil
}

func (f *fakeMailServer) Count(project, box string) (mailserver.Use, error) {
	f.count++
	u, ok := f.uses[project+"/"+box]
	if !ok {
		return u, errors.New("cannot be read")
	}
	return u, nil
}

func (f *fakeMailServer) Renewed(string) bool { return f.renewed }

func (f *fakeMailServer) domains() string {
	var out []string
	for _, d := range f.has.Domains {
		out = append(out, d.Name)
	}
	return strings.Join(out, " ")
}

func mailServerObj(host string) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Id: "node", Kind: post.ServerKind, Spec: &agentv1.DesiredObject_MailServer{MailServer: &agentv1.MailServerSpec{
		Host: host, Contact: "olive@example.net", Seal: &agentv1.SealedValue{Value: "0123456789abcdef"},
		Relay:    &agentv1.MailRelay{Host: "smtp.relay.example", Port: 587, User: "olive", Password: &agentv1.SealedValue{Value: "s3cret"}},
		Projects: []*agentv1.MailProject{{Account: "shop", Uid: 100001, RecipientsAnHour: 90, TogetherAnHour: 100}},
	}}}
}

func mailDomainObj(id, name, project string) *agentv1.DesiredObject {
	return &agentv1.DesiredObject{Id: id, Kind: post.DomainKind, Spec: &agentv1.DesiredObject_MailDomain{MailDomain: &agentv1.MailDomainSpec{
		Name: name, Account: project, Uid: 100001, Receives: true, Selector: "ik1", Key: &agentv1.SealedValue{Value: "PEM"}, Rest: "anna@" + name,
		Mailboxes: []*agentv1.MailboxSpec{{Id: "b1", Name: "anna", SizeBytes: 5, PasswordHashes: []string{"{BLF-CRYPT}x"}}},
		Addresses: []*agentv1.MailAddressSpec{{Name: "info", To: []string{"anna@" + name}}},
	}}}
}

func TestMail(t *testing.T) {
	server := &fakeMailServer{uses: map[string]mailserver.Use{"shop/b1": {Bytes: 70, Messages: 2}}}
	m := &mail{server: server, log: slog.New(slog.DiscardHandler), now: time.Now, uses: map[string]*agentv1.MailDomainReport{}}
	var desired []*agentv1.DesiredObject
	var again []string
	m.useDesired(func(kind string) (out []*agentv1.DesiredObject) {
		for _, o := range desired {
			if o.GetKind() == kind {
				out = append(out, o)
			}
		}
		return out
	})
	m.useRequeue(func(kind, id string) { again = append(again, kind+" "+id) })
	expect := func(what string, r Result, want agentv1.ObjectState, says string) {
		t.Helper()
		if r.State != want || !strings.Contains(r.Message, says) {
			t.Errorf("%s: %+v, want %v with %q", what, r, want, says)
		}
	}
	const isReady, isFailed, isDeleted, isDegraded = agentv1.ObjectState_OBJECT_STATE_READY, agentv1.ObjectState_OBJECT_STATE_FAILED, agentv1.ObjectState_OBJECT_STATE_DELETED, agentv1.ObjectState_OBJECT_STATE_DEGRADED

	one, two, node := mailDomainObj("d1", "example.org", "shop"), mailDomainObj("d2", "example.com", "shop"), mailServerObj("host1.example.net")
	desired = []*agentv1.DesiredObject{one}
	expect("a domain without a mail server", m.Apply(bg, one), isFailed, "no mail server yet")
	desired = []*agentv1.DesiredObject{node, one, two}
	expect("the mail server", m.Apply(bg, node), isReady, "")
	if s := server.has; server.domains() != "example.com example.org" || s.Host != "host1.example.net" || string(s.Seal) != "0123456789abcdef" || s.Relay == nil || *s.Relay != (mailserver.Relay{Host: "smtp.relay.example", Port: 587, User: "olive", Password: "s3cret"}) || !slices.Equal(s.Projects, []maild.Project{{Name: "shop", UID: 100001, Hourly: 90, Together: 100}}) {
		t.Errorf("the mail server got %+v", s)
	}
	if d := server.has.Domains[0]; d.Account != "shop" || d.UID != 100001 || !d.Receives || d.Key != "PEM" || d.Rest != "anna@example.com" || d.Boxes[0].Passwords[0] != "{BLF-CRYPT}x" || d.Forwards[0].To[0] != "anna@example.com" {
		t.Errorf("a domain is %+v", d)
	}
	r := m.Apply(bg, one)
	expect("a domain", r, isReady, "")
	if u := r.MailDomain.GetMailboxes(); len(u) != 1 || u[0].GetId() != "b1" || u[0].GetBytes() != 70 || u[0].GetMessages() != 2 || r.MailDomain.GetCountedAt() == nil {
		t.Errorf("reported %v", r.MailDomain)
	}
	counted := server.count
	if m.Apply(bg, one); server.count != counted {
		t.Error("counted again at once")
	}

	server.trouble = mailserver.NoCertificateError{Host: "host1.example.net"}
	expect("the mail server without a certificate", m.Apply(bg, node), isDegraded, "there is no certificate for host1.example.net yet")
	expect("a domain without a certificate", m.Apply(bg, one), isReady, "")
	filter := &fakeFilter{}
	m.look = newLookout(filter, m.log)
	node.GetMailServer().LookForSpam = true
	expect("without either", m.Apply(bg, node), isDegraded, "the certificate comes by itself. The spam filter is being set up.")
	server.trouble = nil
	r = m.Apply(bg, node)
	expect("while the filter is set up", r, isDegraded, "Until it runs, mail comes in unlooked at.")
	if !server.has.Look || r.MailServer == nil {
		t.Errorf("the mail server does not know that mail is looked at: %+v", r)
	}
	if _, known := m.mayBeListedAs(); known {
		t.Error("the lists are asked before the filter's resolver is there")
	}
	expect("a domain meanwhile", m.Apply(bg, one), isReady, "")
	m.look.once(bg)
	expect("once it runs", m.Apply(bg, node), isReady, "")
	if host, known := m.mayBeListedAs(); !known || host != "" {
		t.Errorf("by a relay, the lists are asked about %q, %v", host, known)
	}
	server.fail = errors.New("port 25 is taken")
	expect("a mail server that does not start", m.Apply(bg, one), isFailed, "port 25 is taken")
	server.fail = nil

	// One that is wrong is left out, and holds up nobody else.
	wrong := mailDomainObj("d3", "example.net", "shop")
	wrong.GetMailDomain().Mailboxes[0].Id = "../x"
	desired = append(desired, wrong)
	expect("a wrong one", m.Apply(bg, wrong), isFailed, "is not a mailbox's ID")
	expect("a good one beside it", m.Apply(bg, one), isReady, "")
	if server.domains() != "example.com example.org" {
		t.Errorf("the mail server has %s", server.domains())
	}
	for _, bad := range []*agentv1.DesiredObject{{Kind: post.ServerKind}, {Kind: post.DomainKind}, mailServerObj(""), mailServerObj("a b.example"), mailDomainObj("x", "Example.com", "shop")} {
		expect("nonsense", m.Apply(bg, bad), isFailed, "")
	}

	// The background counts, and takes certificates over.
	m.countAll()
	if len(again) != 1 || again[0] != "mail_domain d2" { // which was never reported
		t.Errorf("after the first count: %v", again)
	}
	again, server.uses["shop/b1"] = nil, mailserver.Use{Bytes: 90, Messages: 3}
	m.countAll()
	m.renew()
	if strings.Join(again, ", ") != "mail_domain d1, mail_domain d2" {
		t.Errorf("after new mail: %v", again)
	}
	again, server.renewed = nil, true
	m.countAll()
	m.renew()
	if strings.Join(again, ", ") != "mail_server node" {
		t.Errorf("after a new certificate: %v", again)
	}

	// Away.
	two.Deleted = true
	expect("a domain goes", m.Delete(bg, two), isDeleted, "")
	if server.domains() != "example.org" || len(server.emptied) != 0 {
		t.Errorf("left %s, emptied %v", server.domains(), server.emptied)
	}
	one.Deleted, node.Deleted, wrong.Deleted = true, true, true
	expect("the last domain goes", m.Delete(bg, one), isDeleted, "")
	expect("the mail server goes", m.Delete(bg, node), isDeleted, "")
	if server.runs || strings.Join(server.emptied, " ") != "shop" {
		t.Errorf("runs: %v, emptied %v", server.runs, server.emptied)
	}
}

type fakeFilter struct {
	mu             sync.Mutex
	runs           bool
	fail           error
	learned        spamfilter.Knowledge
	ensured, stops int
}

func (f *fakeFilter) Ensure(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensured++
	f.runs = f.fail == nil
	return f.fail
}

func (f *fakeFilter) Stop(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.runs = false
	return nil
}

func (f *fakeFilter) Learned(context.Context) (spamfilter.Knowledge, error) { return f.learned, nil }

func TestLookout(t *testing.T) {
	f := &fakeFilter{fail: errors.New("no such package"), learned: spamfilter.Knowledge{Spam: 3, Good: 4}}
	l := newLookout(f, slog.New(slog.DiscardHandler))
	news := 0
	l.changed = func() { news++ }
	if !l.once(bg) || f.ensured+f.stops != 0 || !l.beginning() {
		t.Error("it does something before anybody said what is wanted")
	}
	if says, _ := l.set(true); says != notLooking || !l.beginning() {
		t.Errorf("at first: %q", says)
	}
	if l.once(bg) || news != 1 {
		t.Errorf("a failure is told %d times", news)
	}
	if l.beginning() {
		t.Error("one that cannot be set up is awaited for ever")
	}
	if says, _ := l.set(true); !strings.Contains(says, "Nobody looks for spam in mail that comes in: no such package") {
		t.Errorf("once it failed: %q", says)
	}
	if l.once(bg); news != 1 {
		t.Error("the same failure is told again")
	}
	f.fail = nil
	if !l.once(bg) || news != 2 {
		t.Errorf("that it runs is told %d times", news-1)
	}
	if says, r := l.set(true); says != "" || r.GetLearnedSpam() != 3 || r.GetLearnedGood() != 4 {
		t.Errorf("once it runs: %q %v", says, r)
	}
	if l.once(bg); news != 2 {
		t.Error("nothing new is told")
	}
	f.learned.Good++
	if l.once(bg); news != 3 {
		t.Error("what it learned is not told")
	}
	if says, _ := l.set(false); says != "" || l.beginning() {
		t.Errorf("turned off: %q", says)
	}
	if l.once(bg); f.runs || f.stops != 1 || news != 3 {
		t.Errorf("it is not off: %+v", f)
	}
}

// TestMailPasswordUsed reports a password that is used on another day, once.
func TestMailPasswordUsed(t *testing.T) {
	one := mailDomainObj("d1", "example.org", "shop")
	m := &mail{server: &fakeMailServer{uses: map[string]mailserver.Use{"shop/b1": {Messages: 2}}}, log: slog.New(slog.DiscardHandler), now: time.Now, uses: map[string]*agentv1.MailDomainReport{}}
	m.useDesired(func(string) []*agentv1.DesiredObject { return []*agentv1.DesiredObject{one} })
	var again []string
	m.useRequeue(func(kind, id string) { again = append(again, kind+" "+id) })
	m.used = newUsedPasswords(filepath.Join(t.TempDir(), "used"))
	m.used.passwords = m.passwordsOf
	m.countAll()
	again = nil
	m.used.read(`stats: {"event":"auth_passdb_request_finished","fields":{"user":"anna@example.org","passdb_name":"innkeeper-1"}}`)
	m.countAll()
	m.countAll()
	if strings.Join(again, ", ") != "mail_domain d1" {
		t.Errorf("reported again: %q", again)
	}
	if d := m.report(one); d.GetWatchedSince() == "" || len(d.GetMailboxes()[0].GetPasswords()) != 1 || d.GetMailboxes()[0].GetPasswords()[0].GetPassword() != post.PasswordKey("{BLF-CRYPT}x") {
		t.Errorf("reported %v", d)
	}
}
