// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailfetch"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
)

type fakeImage struct {
	mu        sync.Mutex // two fetches go on at once
	size      uint64
	brought   mailserver.Brought
	fail      error
	forgotten bool
	from      string
}

func (f *fakeImage) Folder() string { return "/image" }
func (f *fakeImage) Bring(_ context.Context, size uint64) (mailserver.Brought, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size = size
	return f.brought, f.fail
}
func (f *fakeImage) Forget() error { f.forgotten = true; return nil }
func (f *fakeImage) Close() error  { return nil }

func (f *fakeImage) From(source string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.from = source
	return nil
}

func TestFetches(t *testing.T) {
	image := &fakeImage{brought: mailserver.Brought{Messages: 3, Bytes: 17, There: 5, Same: true}}
	domains := []*agentv1.DesiredObject{mailDomainObj("d1", "example.org", "shop"), mailDomainObj("d2", "example.com", "blog"), mailDomainObj("d3", "example.net", "third")}
	for n, id := range []string{"b1", "b2", "b3"} {
		domains[n].GetMailDomain().Mailboxes = []*agentv1.MailboxSpec{{Id: id, Name: "anna", SizeBytes: 700}, {Id: id + "-bert", Name: "bert"}}
	}
	held := &agentv1.DesiredObject{Kind: account.Kind, Spec: &agentv1.DesiredObject_Account{Account: &agentv1.AccountSpec{Name: "third", Held: true}}}
	var tasks []mailfetch.Task
	goOn, came := make(chan error), make(chan uint64)
	f := &fetches{
		log: slog.New(slog.NewTextHandler(t.Output(), nil)), sweep: func(context.Context) error { return nil },
		image: func(box mailserver.Mailbox) (mailImage, error) {
			if box.Project != "shop" && box.Project != "blog" || box.Address == "" {
				t.Errorf("asked for %+v", box)
			}
			return image, nil
		},
		objects: func(kind string) []*agentv1.DesiredObject {
			switch kind {
			case post.DomainKind:
				return domains
			case account.Kind:
				return []*agentv1.DesiredObject{held}
			}
			return nil
		},
	}
	f.fetch = func(ctx context.Context, task mailfetch.Task, dir string, uid uint32, read func(uint64)) error {
		image.mu.Lock()
		tasks = append(tasks, task)
		image.mu.Unlock()
		if dir != "/image" || uid != 900000001 {
			t.Errorf("into %s as %d", dir, uid)
		}
		for {
			select {
			case n := <-came:
				read(n)
				came <- 0
			case err := <-goOn:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	id := func(n int) string { return fmt.Sprintf("7c0b1f0e-7a47-4d0f-9a5e-2f1f0a7d5c%02d", n) }
	start := func(n int, change func(*agentv1.StartFetchRequest)) *agentv1.AgentError {
		q := &agentv1.StartFetchRequest{Id: id(n), Account: "shop", Mailbox: "b1", Host: "old.example", Port: 993, User: "anna", Password: "secret"}
		if change != nil {
			change(q)
		}
		resp, ok := f.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartFetch{StartFetch: q}})
		if !ok {
			t.Fatal("no answer")
		}
		return resp.GetError()
	}
	read := func(n int) *agentv1.ReadFetchResponse {
		resp, _ := f.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadFetch{ReadFetch: &agentv1.ReadFetchRequest{Id: id(n)}}})
		return resp.GetReadFetch()
	}
	ended := func(n int) *agentv1.FetchResult {
		t.Helper()
		for range 500 {
			if r := read(n).GetResult(); r != nil {
				return r
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("it does not end")
		return nil
	}
	busy := func(what string, e *agentv1.AgentError, says string) {
		t.Helper()
		if e.GetCode() != agentv1.AgentError_CODE_BUSY || !strings.Contains(e.GetMessage(), says) {
			t.Errorf("%s: %v", what, e)
		}
	}
	busy("before the agent has begun", start(1, nil), "starting")
	f.begin(t.Context())
	for says, change := range map[string]func(*agentv1.StartFetchRequest){
		"ID is not valid": func(q *agentv1.StartFetchRequest) { q.Id = "x" }, "the port has to be": func(q *agentv1.StartFetchRequest) { q.Port = 25 },
		"server's name": func(q *agentv1.StartFetchRequest) { q.Host = "a b" }, "the password": func(q *agentv1.StartFetchRequest) { q.Password = "a\nb" },
	} {
		if e := start(1, change); e.GetCode() != agentv1.AgentError_CODE_INVALID || !strings.Contains(e.GetMessage(), says) {
			t.Errorf("%s: %v", says, e)
		}
	}
	busy("a mailbox that is not there", start(1, func(q *agentv1.StartFetchRequest) { q.Mailbox = "b2" }), "not on the server yet")
	busy("a project that is filled", start(1, func(q *agentv1.StartFetchRequest) { q.Account, q.Mailbox = "third", "b3" }), "being filled")
	if e := start(1, nil); e != nil {
		t.Fatal(e)
	}
	if e := start(1, nil); e != nil {
		t.Errorf("asked twice: %v", e)
	}
	busy("another of the project", start(2, func(q *agentv1.StartFetchRequest) { q.Mailbox = "b1-bert" }), "another mailbox of the project")
	came <- 4711
	<-came
	if r := read(1); r.GetAt() != "fetching" || r.GetBytes() != 4711 || r.GetResult() != nil || !f.goesOn("b1") || f.goesOn("b2") {
		t.Errorf("%v", r)
	}
	if e := start(3, func(q *agentv1.StartFetchRequest) { q.Account, q.Mailbox = "blog", "b2" }); e != nil {
		t.Errorf("a second project: %v", e)
	}
	held.GetAccount().Held = false
	busy("a third project", start(4, func(q *agentv1.StartFetchRequest) { q.Account, q.Mailbox = "third", "b3" }), "other projects")
	goOn <- nil
	goOn <- nil
	if r := ended(1); r.GetProblem() != "" || r.GetMessages() != 3 || r.GetBytes() != 17 || r.GetThere() != 5 || !r.GetSame() {
		t.Errorf("%v", r)
	}
	ended(3)
	if image.size != 700 || fmt.Sprint(tasks[0]) != "{old.example 993 anna secret []}" {
		t.Errorf("size %d, %+v", image.size, tasks)
	}

	// What goes wrong.
	if e := start(5, nil); e != nil {
		t.Fatal(e)
	}
	goOn <- errors.New("old.example does not take the password")
	if r := ended(5); r.GetProblem() != "old.example does not take the password." {
		t.Errorf("%v", r)
	}
	image.brought, image.fail = mailserver.Brought{There: 9}, mailserver.SmallError{Has: 1 << 20, Needs: 5 << 20}
	if e := start(6, nil); e != nil {
		t.Fatal(e)
	}
	goOn <- nil
	if r := ended(6); r.GetThere() != 9 || !strings.Contains(r.GetProblem(), "make it larger") {
		t.Errorf("%v", r)
	}

	// Somebody ends it.
	if e := start(7, nil); e != nil {
		t.Fatal(e)
	}
	resp, _ := f.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_EndFetch{EndFetch: &agentv1.EndFetchRequest{Account: "shop", Mailbox: "b1", Forget: true}}})
	if resp.GetEndFetch() == nil || ended(7).GetProblem() != "It was ended." || !image.forgotten {
		t.Errorf("%v", resp)
	}
	if resp, _ := f.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadFetch{ReadFetch: &agentv1.ReadFetchRequest{Id: id(99)}}}); resp.GetError().GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("%v", resp)
	}

	// Somebody enters something else while it goes on.
	image.brought, image.fail = mailserver.Brought{}, nil
	if e := start(8, nil); e != nil {
		t.Fatal(e)
	}
	other := func(q *agentv1.StartFetchRequest) { q.Host, q.User = "other.example", "a.miller" }
	busy("another order", start(9, other), "is being ended")
	if r := ended(8); r.GetProblem() != "It was ended." {
		t.Errorf("%v", r)
	}
	if e := start(9, other); e != nil {
		t.Fatal(e)
	}
	goOn <- nil
	if ended(9); image.from != "a.miller at other.example" {
		t.Errorf("the image is of %q", image.from)
	}
	if b := f.boxes(); len(b) != 3 || !b["shop"]["b1"] || !b["blog"]["b2-bert"] {
		t.Errorf("%v", b)
	}
}
