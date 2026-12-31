// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// countingResolver counts what it is asked, and does not answer for one name.
type countingResolver struct {
	fakeResolver
	mu    *sync.Mutex
	asked map[string]int
}

func (c countingResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.asked[host]++; host == "silent.example" {
		return nil, errors.New("no answer")
	}
	return c.fakeResolver.LookupNetIP(ctx, network, host)
}

func TestLeadElsewhere(t *testing.T) {
	h := newHarness(t)
	q := h.st.Queries()
	node := h.addNode("main", time.Second, "web", "edge")
	alice, bob := uuid.MustParse(h.mustCreate("alice", "").GetId()), uuid.MustParse(h.mustCreate("bob", "").GetId())
	add := func(project uuid.UUID, site, domain string, age time.Duration) {
		t.Helper()
		h.exec(`WITH s AS (INSERT INTO sites (account_id, name, kind, created_at, updated_at) VALUES ($1, $2, 'static', now(), now()) RETURNING id)
			INSERT INTO site_domains (name, site_id, is_primary, created_at) SELECT $3, id, true, $4 FROM s`, project, site, domain, h.now.Add(-age))
	}
	add(alice, "here", "here.example", 2*time.Hour)
	add(alice, "nowhere", "nowhere.example", 3*time.Hour)
	add(alice, "other", "other.example", 4*time.Hour)
	add(alice, "silent", "silent.example", 4*time.Hour)
	add(alice, "visited", "visited.example", 4*time.Hour)
	add(alice, "fresh", "fresh.example", 10*time.Minute)
	add(alice, "old", "old.example", 60*24*time.Hour)
	add(bob, "bob", "bob.example", 4*time.Hour)
	resolver := countingResolver{fakeResolver{"here.example": {netip.MustParseAddr("203.0.113.10")}, "other.example": {netip.MustParseAddr("198.51.100.7")}}, &sync.Mutex{}, map[string]int{}}
	h.svc.cfg.Resolver = resolver
	report, _ := proto.Marshal(&agentv1.EdgeReport{Certificates: []*nodev1.EdgeCertificate{{Host: "visited.example", NotAfter: timestamppb.New(h.now.Add(time.Hour))}}})
	h.svcPutEdge(t, node, report)
	look := func() map[string]Elsewhere {
		t.Helper()
		list, err := h.svc.LeadElsewhere(bg, []uuid.UUID{alice})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Elsewhere{}
		for _, e := range list {
			out[e.Name] = e
		}
		return out
	}
	// Without the server's address, nobody can say where it should lead.
	if got := look(); len(got) != 0 {
		t.Errorf("without an address: %v", got)
	}
	if err := q.SaveSetupAnswers(bg, db.SaveSetupAnswersParams{Answers: []byte(`{"identity": {"publicIpv4": "203.0.113.10"}}`), Now: h.now}); err != nil {
		t.Fatal(err)
	}
	got := look()
	if len(got) != 2 || len(got["nowhere.example"].To) != 0 || got["other.example"].To[0] != "198.51.100.7" || got["other.example"].Project != alice || !got["other.example"].Since.Equal(h.now.Add(-4*time.Hour)) {
		t.Errorf("what leads elsewhere: %v", got)
	}
	// What the DNS said holds for some minutes, and what it did not say is asked again.
	look()
	if resolver.asked["other.example"] != 1 || resolver.asked["silent.example"] != 2 || resolver.asked["visited.example"]+resolver.asked["fresh.example"]+resolver.asked["old.example"]+resolver.asked["bob.example"] != 0 {
		t.Errorf("the DNS was asked %v", resolver.asked)
	}
	resolver.fakeResolver["other.example"] = resolver.fakeResolver["here.example"]
	h.now = h.now.Add(ledFor)
	if got := look(); len(got) != 1 {
		t.Errorf("after the change: %v", got)
	}
}
