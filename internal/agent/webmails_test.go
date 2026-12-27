// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/webmail"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

type fakeWebmail struct {
	asked [][]webmail.Project
	err   error
}

func (f *fakeWebmail) Ensure(_ context.Context, projects []webmail.Project) error {
	f.asked = append(f.asked, projects)
	return f.err
}

// TestWebmails: which projects have webmail, at which names, and what happens to them.
func TestWebmails(t *testing.T) {
	edge, web, mail := &fakeSiteEdge{}, &fakeWeb{}, &fakeWebmail{}
	s := &sites{edge: edge, web: web, webmail: mail}
	node := mailServerObj("host1.example.net")
	node.GetMailServer().Webmail = true
	one, two := mailDomainObj("d1", "example.com", "alice"), mailDomainObj("d2", "example.org", "alice")
	one.GetMailDomain().Uid, two.GetMailDomain().Uid = 100000, 100000
	alice := heldAlice(100000, false)
	taken := siteObject("bob", "shop", 100001, false, &agentv1.SiteDomain{Name: "webmail.example.org"})
	desired := map[string][]*agentv1.DesiredObject{account.Kind: {alice}, site.Kind: {taken}, post.ServerKind: {node}, post.DomainKind: {one, two}}
	s.useDesired(func(kind string) []*agentv1.DesiredObject { return desired[kind] })
	hosts := func() string {
		var out []string
		for _, r := range edge.routes {
			if r.Webmail {
				out = append(out, r.Host)
			}
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	if r := s.serveMail(t.Context()); r != nil {
		t.Fatalf("%+v", r)
	}
	// A site of one's own at such a name comes first.
	if hosts() != "webmail.example.com" || len(web.webmail) != 1 || web.webmail[0].Account != "alice" || !slices.Equal(web.webmail[0].Hosts, []string{"webmail.example.com"}) || !slices.Contains(web.versions[0], site.DefaultPHPVersion) {
		t.Errorf("the edge has %q, and Apache %+v with PHP %v", hosts(), web.webmail, web.versions)
	}
	if p := mail.asked[0]; len(p) != 1 || p[0].Account != "alice" || p[0].UID != 100000 || fmt.Sprint(p[0].Boxes) != "map[anna@example.com:b1 anna@example.org:b1]" {
		t.Errorf("installed for %+v", p)
	}
	desired[site.Kind] = nil
	if s.serveMail(t.Context()); hosts() != "webmail.example.com webmail.example.org" {
		t.Errorf("without the site, the edge has %q", hosts())
	}

	// While a project is put back, its webmail does not run, and its files stay.
	alice.GetAccount().Held = true
	if s.serveMail(t.Context()); hosts() != "" || len(web.webmail) != 0 || len(mail.asked[len(mail.asked)-1]) != 1 {
		t.Errorf("held: %q, %+v, %+v", hosts(), web.webmail, mail.asked)
	}
	alice.GetAccount().Held = false
	alice.GetAccount().Suspended = true
	if s.serveMail(t.Context()); hosts() != "" || len(web.webmail) != 0 || !slices.ContainsFunc(edge.routes, func(r edgeapi.Route) bool { return r.Host == "webmail.example.com" && r.Suspended && r.Lock != "" }) {
		t.Errorf("suspended: %q, %+v, %+v", hosts(), web.webmail, edge.routes)
	}
	alice.GetAccount().Suspended = false

	// If it cannot be installed, mail and sites work, and it is said.
	mail.err = errors.New("no such release")
	if r := s.serveMail(t.Context()); r == nil || r.State != agentv1.ObjectState_OBJECT_STATE_DEGRADED || !strings.Contains(r.Message, "no such release") || len(web.webmail) != 0 {
		t.Errorf("not installed: %+v", r)
	}
	if err := s.syncWeb(t.Context()); err != nil {
		t.Errorf("the sites fail with it: %v", err)
	}
	mail.err = nil

	// Without the server's web role there is none, and what people have in it stays.
	before := len(mail.asked)
	node.GetMailServer().Webmail = false
	if r := s.serveMail(t.Context()); r != nil || hosts() != "" || len(mail.asked) != before {
		t.Errorf("turned off: %+v, %q, asked %d times", r, hosts(), len(mail.asked)-before)
	}
	// It goes with the last domain.
	one.Deleted, two.Deleted, node.Deleted = true, true, true
	if s.serveMail(t.Context()); len(mail.asked) != before+1 || len(mail.asked[before]) != 0 {
		t.Errorf("after the last domain: %+v", mail.asked[before:])
	}
	edge.err = edgeapi.ErrNotRunning
	if r := s.serveMail(t.Context()); r != nil {
		t.Errorf("without an edge: %+v", r)
	}
}

type fakeOpener struct {
	open   map[string]string
	closed []string
	err    error
}

func (f *fakeOpener) Open(_ context.Context, address string, until time.Time) (id, password string, err error) {
	f.open[address] = until.UTC().Format(time.RFC3339)
	return "o1", "s3cret", f.err
}

func (f *fakeOpener) Close(_ context.Context, id string) error {
	f.closed = append(f.closed, id)
	return nil
}

func (f *fakeOpener) Ticket(account string, uid uint32, user, password string, now time.Time) (ticket string, expires time.Time, err error) {
	return fmt.Sprintf("%s %d %s %s", account, uid, user, password), now.Add(time.Minute), f.err
}

func (f *fakeOpener) Sweep(time.Time) { f.closed = append(f.closed, "swept") }

func TestOpenMailbox(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	f := &fakeOpener{open: map[string]string{}}
	m := &mail{now: func() time.Time { return now }, opener: f, tickets: f}
	node, one := mailServerObj("host1.example.net"), mailDomainObj("d1", "example.com", "shop")
	m.useDesired(func(kind string) []*agentv1.DesiredObject {
		return map[string][]*agentv1.DesiredObject{post.ServerKind: {node}, post.DomainKind: {one}}[kind]
	})
	open := func(account, box string) *agentv1.AgentResponse {
		t.Helper()
		resp, ok := m.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_OpenMailbox{OpenMailbox: &agentv1.OpenMailboxRequest{Account: account, MailboxId: box}}})
		if !ok {
			t.Fatal("it does not answer")
		}
		return resp
	}
	if e := open("shop", "b1").GetError(); !strings.Contains(e.GetMessage(), "has no webmail") {
		t.Errorf("without webmail: %v", e)
	}
	node.GetMailServer().Webmail = true
	r := open("shop", "b1").GetOpenMailbox()
	if r.GetId() != "o1" || r.GetTicket() != "shop 100001 anna@example.com s3cret" || r.GetSessionExpiresAt().AsTime() != now.Add(8*time.Hour) || f.open["anna@example.com"] != "2026-12-26T11:00:00Z" {
		t.Errorf("opened %v, %v", r, f.open)
	}
	for _, q := range [][2]string{{"blog", "b1"}, {"shop", "b2"}, {"shop", ""}} {
		if e := open(q[0], q[1]).GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
			t.Errorf("%q: %v", q, e)
		}
	}
	if _, ok := m.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CloseMailbox{CloseMailbox: &agentv1.CloseMailboxRequest{Id: "o1"}}}); !ok || !slices.Equal(f.closed, []string{"o1"}) {
		t.Errorf("closed %q", f.closed)
	}
	if m.sweepOpened(bg); !slices.Equal(f.closed, []string{"o1", "", "swept"}) {
		t.Errorf("swept %q", f.closed)
	}
}
