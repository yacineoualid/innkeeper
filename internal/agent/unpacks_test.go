// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/unpack"
)

type unpackTest struct {
	*unpacks
	t    *testing.T
	args []string
	// says has what the helper prints. It ends once it is closed.
	says chan string
	err  error
	time atomic.Int64
}

func newUnpackTest(t *testing.T, objects ...*agentv1.DesiredObject) *unpackTest {
	t.Helper()
	h := &unpackTest{t: t, unpacks: newUnpacks(nil, slog.New(slog.DiscardHandler)), says: make(chan string)}
	h.objects = func(kind string) []*agentv1.DesiredObject {
		return slices.DeleteFunc(slices.Clone(objects), func(o *agentv1.DesiredObject) bool { return o.GetKind() != kind })
	}
	h.now = func() time.Time { return time.Unix(h.time.Load(), 0) }
	h.run = func(ctx context.Context, _ uint32, args []string, out io.Writer) error {
		h.args = args
		for {
			select {
			case s, ok := <-h.says:
				if !ok {
					return h.err
				}
				_, _ = io.WriteString(out, s+"\n")
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return h
}

func (h *unpackTest) say(p unpack.Progress) {
	b, err := json.Marshal(p)
	if err != nil {
		h.t.Fatal(err)
	}
	h.says <- string(b)
}

func (h *unpackTest) begin(change func(*agentv1.StartUnpackRequest)) *agentv1.AgentError {
	h.t.Helper()
	q := &agentv1.StartUnpackRequest{Account: "alice", Uid: 100000, Site: "blog", File: "/home/alice/my files.zip"}
	if change != nil {
		change(q)
	}
	resp, ok := h.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartUnpack{StartUnpack: q}})
	if !ok || (resp.GetStartUnpack() == nil) == (resp.GetError() == nil) {
		h.t.Fatalf("it answers %v, %v", resp, ok)
	}
	return resp.GetError()
}

func (h *unpackTest) progress(acct string) *agentv1.UnpackProgress {
	h.t.Helper()
	resp, ok := h.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadUnpack{ReadUnpack: &agentv1.ReadUnpackRequest{Account: acct, Site: "blog"}}})
	if !ok || resp.GetReadUnpack() == nil {
		h.t.Fatalf("it answers %v, %v", resp, ok)
	}
	return resp.GetReadUnpack().GetProgress()
}

func (h *unpackTest) until(what string, ok func(*agentv1.UnpackProgress) bool) *agentv1.UnpackProgress {
	h.t.Helper()
	for range 2000 {
		if p := h.progress("alice"); ok(p) {
			return p
		}
		time.Sleep(time.Millisecond)
	}
	h.t.Fatalf("not %s: %v", what, h.progress("alice"))
	return nil
}

func isOver(p *agentv1.UnpackProgress) bool {
	return p.GetState() != agentv1.UnpackProgress_STATE_RUNNING
}

func TestUnpack(t *testing.T) {
	h := newUnpackTest(t, siteObject("alice", "blog", 100000, false))
	if p := h.progress("alice"); p != nil {
		t.Errorf("before anything, it says %v", p)
	}
	if e := h.begin(nil); e != nil {
		t.Fatal(e)
	}
	h.say(unpack.Progress{Files: 1, AllFiles: 3, Bytes: 10, AllBytes: 99})
	p := h.until("on its way", func(p *agentv1.UnpackProgress) bool { return p.GetFiles() == 1 })
	if p.GetState() != agentv1.UnpackProgress_STATE_RUNNING || p.GetAllFiles() != 3 || p.GetBytes() != 10 || p.GetAllBytes() != 99 {
		t.Errorf("it says %v", p)
	}
	if e := h.begin(nil); e.GetCode() != agentv1.AgentError_CODE_BUSY {
		t.Errorf("a second one for the site: %v", e)
	}
	if h.progress("bob") != nil {
		t.Error("another project learns of it")
	}
	h.say(unpack.Progress{Files: 3, AllFiles: 3, Bytes: 99, AllBytes: 99, Done: true, FirstPage: "index.php", LeftOut: []string{"../x"}, Left: 1, Beside: []string{"vendor"}})
	close(h.says)
	p = h.until("at its end", isOver)
	want := &agentv1.UnpackProgress{
		State: agentv1.UnpackProgress_STATE_DONE, Files: 3, AllFiles: 3, Bytes: 99, AllBytes: 99, FirstPage: "index.php",
		LeftOut: []string{"../x"}, LeftOutCount: 1, Beside: []string{"vendor"},
	}
	if !proto.Equal(p, want) {
		t.Errorf("it says %v, want %v", p, want)
	}
	if len(h.args) != 9 || h.args[0] != unpack.Verb || h.args[2] != "/home/alice/my files.zip" || h.args[4] != "/home/alice/sites/blog/public" ||
		len(h.args[6]) != 64 || h.args[8] != "/home/alice/sites/blog" {
		t.Errorf("it is called with %q", h.args)
	}
	// Its end is known for an hour, and is forgotten when the next one begins.
	h.time.Add(int64(2 * unpackKept / time.Second))
	h.says = make(chan string)
	if e := h.begin(nil); e != nil {
		t.Fatal(e)
	}
	if p := h.progress("alice"); isOver(p) {
		t.Errorf("the new one says %v", p)
	}
	close(h.says)
	h.until("at its end", isOver)
}

// TestUnpackRefused has requests that the control plane never sends, and sites into which nothing is unpacked.
func TestUnpackRefused(t *testing.T) {
	app := siteObject("alice", "app", 100000, false)
	app.GetSite().Kind, app.GetSite().AppPort = site.KindApp, 20001
	h := newUnpackTest(t, siteObject("alice", "blog", 100000, false), siteObject("bob", "shop", 100001, false), siteObject("alice", "old", 100000, true), app)
	for name, c := range map[string]struct {
		change func(*agentv1.StartUnpackRequest)
		code   agentv1.AgentError_Code
	}{
		"another project's site": {func(q *agentv1.StartUnpackRequest) { q.Site = "shop" }, agentv1.AgentError_CODE_NOT_FOUND},
		"another UID":            {func(q *agentv1.StartUnpackRequest) { q.Uid = 100001 }, agentv1.AgentError_CODE_NOT_FOUND},
		"a site that goes":       {func(q *agentv1.StartUnpackRequest) { q.Site = "old" }, agentv1.AgentError_CODE_NOT_FOUND},
		"an app's site":          {func(q *agentv1.StartUnpackRequest) { q.Site = "app" }, agentv1.AgentError_CODE_INVALID},
		"root":                   {func(q *agentv1.StartUnpackRequest) { q.Account, q.Uid = "root", 0 }, agentv1.AgentError_CODE_INVALID},
		"another's file":         {func(q *agentv1.StartUnpackRequest) { q.File = "/home/bob/x.zip" }, agentv1.AgentError_CODE_INVALID},
		"a way out":              {func(q *agentv1.StartUnpackRequest) { q.File = "/home/alice/../bob/x.zip" }, agentv1.AgentError_CODE_INVALID},
		"no path from the root":  {func(q *agentv1.StartUnpackRequest) { q.File = "x.zip" }, agentv1.AgentError_CODE_INVALID},
	} {
		if e := h.begin(c.change); e.GetCode() != c.code {
			t.Errorf("%s: %v, want %v", name, e, c.code)
		}
	}
	if h.args != nil {
		t.Errorf("it ran %q", h.args)
	}
}

// TestUnpackElsewhere: beside a folder that somebody chose, nothing is put.
func TestUnpackElsewhere(t *testing.T) {
	o := siteObject("alice", "blog", 100000, false)
	o.GetSite().DocumentRoot = "/home/alice/laravel/public"
	h := newUnpackTest(t, o)
	if e := h.begin(nil); e != nil {
		t.Fatal(e)
	}
	close(h.says)
	h.until("at its end", isOver)
	if slices.Contains(h.args, "-beside") || !slices.Contains(h.args, "/home/alice/laravel/public") {
		t.Errorf("it is called with %q", h.args)
	}
}

// TestUnpackFails: the helper runs as the project, so what it says is not to be trusted, and it may be stopped.
func TestUnpackFails(t *testing.T) {
	h := newUnpackTest(t, siteObject("alice", "blog", 100000, false))
	if e := h.begin(nil); e != nil {
		t.Fatal(e)
	}
	h.says <- "no JSON"
	h.say(unpack.Progress{Files: -4, AllFiles: 1 << 40, Bytes: -1, FirstPage: strings.Repeat("ü", 4000), LeftOut: slices.Repeat([]string{strings.Repeat("x", 999)}, 40)})
	p := h.until("on its way", func(p *agentv1.UnpackProgress) bool { return p.GetFirstPage() != "" })
	if p.GetFiles() != 0 || p.GetAllFiles() != 1<<30 || p.GetBytes() != 0 || len([]rune(p.GetFirstPage())) != 200 || len(p.GetLeftOut()) != 20 || len(p.GetLeftOut()[0]) != 200 {
		t.Errorf("it says %v", p)
	}
	h.err = errors.New("killed")
	close(h.says)
	if p := h.until("at its end", isOver); p.GetState() != agentv1.UnpackProgress_STATE_FAILED || !strings.HasPrefix(p.GetProblem(), "It stopped before") {
		t.Errorf("it says %v", p)
	}

	h.says, h.err = make(chan string), nil
	if e := h.begin(nil); e != nil {
		t.Fatal(e)
	}
	h.say(unpack.Progress{Problem: "This is no ZIP file."})
	close(h.says)
	if p := h.until("at its end", isOver); p.GetState() != agentv1.UnpackProgress_STATE_FAILED || p.GetProblem() != "This is no ZIP file." {
		t.Errorf("it says %v", p)
	}

	// A line without an end does not keep the agent's memory, nor the project's turn.
	h.says = make(chan string)
	if e := h.begin(nil); e != nil {
		t.Fatal(e)
	}
	h.says <- strings.Repeat("x", 2*maxUnpackLine)
	close(h.says)
	if p := h.until("at its end", isOver); p.GetState() != agentv1.UnpackProgress_STATE_FAILED {
		t.Errorf("it says %v", p)
	}
}
