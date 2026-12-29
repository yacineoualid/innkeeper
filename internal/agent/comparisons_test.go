// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/mailserver"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
)

const comparisonID = "55555555-7a47-4d0f-9a5e-2f1f0a7d5c21"

// compareBed is an agent beside an old server, both with a web server.
type compareBed struct {
	*oldBed
	c *comparisons
}

func newCompareBed(t *testing.T, old, now http.HandlerFunc) *compareBed {
	t.Helper()
	b := &compareBed{oldBed: newOldBed(t, anna())}
	there, here := httptest.NewServer(old), httptest.NewTLSServer(now)
	t.Cleanup(there.Close)
	t.Cleanup(here.Close)
	_, port, err := net.SplitHostPort(there.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b.c = newComparisons(b.o)
	b.c.edge, b.c.web, b.c.private = here.Listener.Addr().String(), [2]string{"1", port}, true
	b.c.certificates = func(context.Context) ([]edgeapi.Certificate, error) {
		return []edgeapi.Certificate{{Host: "*.host.example"}, {Host: "panel.example"}, {Host: "example.com"}}, nil
	}
	b.c.count = func(project, box string) (mailserver.Use, error) {
		if project != "alice" {
			t.Errorf("project %s", project)
		}
		return map[string]mailserver.Use{"info": {Messages: 3}, "own": {Messages: 1}}[box], nil
	}
	b.c.begin(t.Context())
	return b
}

func (b *compareBed) compare(q *agentv1.StartComparisonRequest) (*agentv1.ReadComparisonResponse, *agentv1.AgentError) {
	b.t.Helper()
	q.Id = comparisonID
	resp, _ := b.c.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartComparison{StartComparison: q}})
	if resp.GetError() != nil {
		return nil, resp.GetError()
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		resp, _ := b.c.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadComparison{ReadComparison: &agentv1.ReadComparisonRequest{Id: comparisonID}}})
		if resp.GetError() != nil {
			return nil, resp.GetError()
		}
		if got := resp.GetReadComparison(); got.GetDone() {
			return got, nil
		}
	}
	b.t.Fatal("the comparison does not end")
	return nil, nil
}

func resultOf(t *testing.T, got *agentv1.ReadComparisonResponse) comparison.Result {
	t.Helper()
	z, err := gzip.NewReader(bytes.NewReader(got.GetResult()))
	if err != nil {
		t.Fatal(err)
	}
	var r comparison.Result
	if err := json.NewDecoder(z).Decode(&r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestComparisons(t *testing.T) {
	page := []byte("<title>Tea</title><p>" + strings.Repeat("We sell tea. ", 20) + "</p>")
	b := newCompareBed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(edgeapi.CompareHeader) != "" {
			t.Error("the old server is told that we compare")
		}
		_, _ = w.Write(page)
	}, func(w http.ResponseWriter, r *http.Request) {
		if name := r.TLS.ServerName; r.Header.Get(edgeapi.CompareHeader) == "" || name != map[string]string{"example.com": "example.com", "example.net": "panel.example"}[r.Host] {
			t.Errorf("%s was greeted as %q", r.Host, name)
		}
		if r.Host == "example.net" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(page)
	})
	q := &agentv1.StartComparisonRequest{
		Account: "alice", From: &agentv1.OldAccount{Server: b.connected(), User: "anna"}, Sites: []*agentv1.ComparisonSite{{Host: "example.com", Names: []string{"example.com", "www.example.com"}}, {Host: "example.net"}},
		Mailboxes: []*agentv1.MoveMailbox{{To: "info", Address: "info@example.com"}, {To: "own", Address: "anna@example.com"}},
	}
	got, e := b.compare(q)
	if e != nil || got.GetProblem() != "" || got.GetSites() != 2 {
		t.Fatalf("%v %v", got, e)
	}
	r := resultOf(t, got)
	if len(r.Sites) != 2 || r.Sites[0].Word != comparison.Same || r.Sites[0].NoCertificate || r.Sites[1].Word != comparison.Worse || !r.Sites[1].NoCertificate || r.Word() != comparison.Worse {
		t.Errorf("%+v", r.Sites)
	}
	if len(r.Mailboxes) != 2 || r.Mailboxes[0].Old != 3 || r.Mailboxes[0].New != 3 || r.Mailboxes[1].New != 1 || r.MailProblem != "" {
		t.Errorf("%+v %s", r.Mailboxes, r.MailProblem)
	}
	for _, c := range b.server.Commands() {
		if !strings.Contains(c, "getent") && !strings.Contains(c, "'find'") {
			t.Errorf("it ran %s", c)
		}
	}
}

// An account that came with an archive has the address that is in there.
func TestComparisonsOfArchives(t *testing.T) {
	b := newCompareBed(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<p>old")) }, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<p>new")) })
	q := func(at string) *agentv1.StartComparisonRequest {
		return &agentv1.StartComparisonRequest{Account: "alice", OldAddress: at, Sites: []*agentv1.ComparisonSite{{Host: "example.com"}}}
	}
	got, e := b.compare(q("127.0.0.1"))
	if e != nil || got.GetProblem() != "" {
		t.Fatalf("%v %v", got, e)
	}
	if r := resultOf(t, got); r.Word() != comparison.Different || len(r.Mailboxes) != 0 {
		t.Errorf("%+v", r)
	}
	b.c.private = false
	for _, at := range []string{"", "127.0.0.1", "10.0.0.7", "169.254.169.254", "100.64.0.1", "::1", "example.com"} {
		if _, e := b.compare(q(at)); e.GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%q is asked", at)
		}
	}
	bad := q("127.0.0.1")
	bad.Sites[0].Host = "example.com/x"
	if _, e := b.compare(bad); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Error("a host that is none is asked for")
	}
}
