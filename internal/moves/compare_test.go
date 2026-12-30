// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
)

// bothBed is what the made-up agent does with comparisons.
type bothBed struct {
	asked []*agentv1.StartComparisonRequest
	// found is what comes of them; without it, they go on.
	found   *comparison.Result
	problem string
	// forgets is one that was started again.
	forgets, busy, old bool
}

func (b *bed) compareAgent(req *agentv1.AgentRequest) *agentv1.AgentResponse {
	o := &b.both
	switch {
	case req.GetStartComparison() != nil:
		switch {
		case o.busy:
			return no(agentv1.AgentError_CODE_BUSY, "many already")
		case o.old:
			return no(agentv1.AgentError_CODE_UNSUPPORTED, "unknown")
		}
		o.asked = append(o.asked, req.GetStartComparison())
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_StartComparison{StartComparison: &agentv1.StartComparisonResponse{}}}
	case req.GetReadComparison() != nil:
		if o.forgets {
			return no(agentv1.AgentError_CODE_NOT_FOUND, "the server does not know it")
		}
		out := &agentv1.ReadComparisonResponse{Sites: 1, Done: o.found != nil || o.problem != "", Problem: o.problem}
		if o.found != nil {
			out.Result = zipped(o.found)
		}
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadComparison{ReadComparison: out}}
	}
	return nil
}

// here brings an account of an old server here, and returns its move.
func (b *bed) here(s oldServers, id string, users ...string) []string {
	b.t.Helper()
	if _, err := s.ChoosePlan(b.owner, &movesv1.ChoosePlanRequest{Id: id, Package: "small"}); err != nil {
		b.t.Fatal(err)
	}
	if _, err := s.BringAccounts(b.owner, &movesv1.BringAccountsRequest{Id: id, Users: users}); err != nil {
		b.t.Fatal(err)
	}
	for _, u := range users {
		b.old.results[u] = &agentv1.MoveResult{Files: 3}
	}
	b.steps(6)
	var out []string
	for _, u := range users {
		out = append(out, b.text(`SELECT id::text FROM moves WHERE old_user = $1 AND state = 'moved'`, u))
	}
	return out
}

// reported has the server say that all sites are there.
func (b *bed) reported() {
	b.t.Helper()
	b.exec(`INSERT INTO node_objects (node_id, kind, object_id, generation, spec, revision, observed_generation, state)
		SELECT $1, 'site', id, generation, '', 1, generation, 'ready' FROM sites
		ON CONFLICT (node_id, kind, object_id) DO UPDATE SET observed_generation = excluded.observed_generation`, b.node)
}

func TestCompare(t *testing.T) {
	b, s, id := newOldBed(t, busy(), person("bert", "bert.example"))
	b.mails("web")
	b.confirmed(s, id)
	b.exec(`UPDATE old_servers SET at_once = 5`)
	ids := b.here(s, id, "anna")
	move := ids[0]
	get := func() *movesv1.GetMoveResponse { return b.get(move, nil) }

	// The first one begins by itself, once the server says that the sites are there.
	if c := get().GetMove().GetComparison(); c.GetState() != movesv1.ComparisonState_COMPARISON_STATE_WAITING || len(b.both.asked) != 0 {
		t.Fatalf("%v, %d", c, len(b.both.asked))
	}
	b.reported()
	b.both.busy = true
	b.steps(2)
	if c := get().GetMove().GetComparison(); c.GetState() != movesv1.ComparisonState_COMPARISON_STATE_WAITING {
		t.Fatalf("the server had no time: %v", c)
	}
	b.both.busy = false
	b.step()
	if len(b.both.asked) != 1 {
		t.Fatalf("asked %d times", len(b.both.asked))
	}
	q := b.both.asked[0]
	var sites []string
	for _, s := range q.GetSites() {
		sites = append(sites, s.GetHost()+"("+strings.Join(s.GetNames(), " ")+")")
	}
	if q.GetAccount() != "anna" || q.GetOldAddress() != "192.0.2.7" || q.GetFrom().GetUser() != "anna" || q.GetFrom().GetServer().GetHost() != "Old.example" ||
		!strings.Contains(strings.Join(sites, ", "), "anna.example(anna.example www.anna.example)") || len(q.GetMailboxes()) == 0 || !strings.Contains(q.GetMailboxes()[0].GetAddress(), "@") {
		t.Errorf("asked for %v", q)
	}
	b.step()
	if c := get().GetMove().GetComparison(); c.GetState() != movesv1.ComparisonState_COMPARISON_STATE_COMPARING || c.GetSitesDone() != 1 || int(c.GetSites()) != len(q.GetSites()) || c.GetEndedAt() != nil {
		t.Errorf("%v", c)
	}

	// The server was started again: it begins anew.
	b.both.forgets = true
	b.step()
	b.both.forgets = false
	b.step()
	if len(b.both.asked) != 2 || b.both.asked[1].GetId() == q.GetId() {
		t.Errorf("asked %d times", len(b.both.asked))
	}
	b.both.found = &comparison.Result{
		Sites: []comparison.Site{
			{Host: "example.com", Word: comparison.Same, Pages: []comparison.Pair{{Path: "/", Word: comparison.Same, Old: comparison.Side{Status: 200, Title: "Anna"}, New: comparison.Side{Status: 200, Title: "Anna"}}}},
			{Host: "example.net", Word: comparison.Worse, NoCertificate: true, Pages: []comparison.Pair{{
				Path: "/", Word: comparison.Worse, What: []comparison.Difference{comparison.PHPMessage, comparison.PartsMissing}, Old: comparison.Side{Status: 200, Words: 12},
				New: comparison.Side{Status: 200, PHP: []string{"Fatal error: x in /a on line 3"}, Only: []string{"one"}}, Missing: []string{"/a.png"}, MissingMore: 3,
			}}},
		},
		Mailboxes: []comparison.Mailbox{{Address: "info@example.com", Old: 3, New: 2}},
	}
	b.step()
	r := get()
	c := r.GetMove().GetComparison()
	if c.GetState() != movesv1.ComparisonState_COMPARISON_STATE_COMPARED || c.GetWord() != movesv1.ComparisonWord_COMPARISON_WORD_WORSE || c.GetEndedAt() == nil || c.GetAcceptedAt() != nil {
		t.Fatalf("%v", c)
	}
	if len(r.GetComparedSites()) != 2 || len(r.GetComparedMailboxes()) != 1 || r.GetComparedMailboxes()[0].GetOldMessages() != 3 {
		t.Fatalf("%v", r)
	}
	if p := r.GetComparedSites()[1]; !p.GetNoCertificate() || p.GetPages()[0].GetMissingMore() != 3 || len(p.GetPages()[0].GetDifferences()) != 2 || p.GetPages()[0].GetDifferences()[0] != movesv1.PageDifference_PAGE_DIFFERENCE_PHP ||
		p.GetPages()[0].GetHere().GetPhp()[0] != "Fatal error: x in /a on line 3" || p.GetPages()[0].GetOld().GetWords() != 12 {
		t.Errorf("%v", p)
	}
	// The lists have the word.
	if a := b.server(s, id).GetAccounts(); a[0].GetMove().GetComparison().GetWord() != movesv1.ComparisonWord_COMPARISON_WORD_WORSE || a[1].GetMove() != nil {
		t.Errorf("%v", a)
	}

	// Somebody says that it is all right. That holds until the next one.
	if _, err := b.s.AcceptComparison(b.owner, &movesv1.AcceptComparisonRequest{Id: move}); err != nil {
		t.Fatal(err)
	}
	if c := get().GetMove().GetComparison(); c.GetAcceptedAt() == nil || c.GetAcceptedBy() != "Olive Owner" {
		t.Errorf("%v", c)
	}
	if _, err := b.s.AcceptComparison(b.owner, &movesv1.AcceptComparisonRequest{Id: move}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("accepted twice: %v", err)
	}
	compare := func(ids ...string) []string {
		t.Helper()
		res, err := b.s.CompareMoves(b.owner, &movesv1.CompareMovesRequest{Ids: ids})
		if err != nil {
			t.Fatal(err)
		}
		return res.GetIds()
	}
	if got := compare(move); len(got) != 1 {
		t.Errorf("queued %v", got)
	}
	if got := compare(move); len(got) != 0 {
		t.Errorf("queued again while it waits: %v", got)
	}
	if c := get().GetMove().GetComparison(); c.GetState() != movesv1.ComparisonState_COMPARISON_STATE_WAITING || c.GetWord() != movesv1.ComparisonWord_COMPARISON_WORD_WORSE || c.GetAcceptedAt() == nil {
		t.Errorf("what was found before is gone: %v", c)
	}
	b.both.found = &comparison.Result{Sites: []comparison.Site{{Host: "example.com", Word: comparison.Same}}}
	b.steps(2)
	if c := get().GetMove().GetComparison(); c.GetWord() != movesv1.ComparisonWord_COMPARISON_WORD_SAME || c.GetAcceptedAt() != nil {
		t.Errorf("%v", c)
	}
	if got := b.text(`SELECT string_agg(action, ' ' ORDER BY id) FROM audit_events WHERE action IN ('moves.compared', 'moves.comparison_accepted')`); got != "moves.comparison_accepted moves.compared" {
		t.Errorf("events: %s", got)
	}

	// What goes wrong is said.
	for _, c := range []struct {
		what, want string
		do         func()
	}{
		{"the old server is away", "The old server does not answer.", func() { b.both.problem = "The old server does not answer." }},
		{"an old agent", oldAgent, func() { b.both.problem, b.both.old = "", true }},
	} {
		c.do()
		compare(move)
		b.steps(2)
		if got := get().GetMove().GetComparison(); got.GetState() != movesv1.ComparisonState_COMPARISON_STATE_FAILED || got.GetProblem() != c.want || got.GetWord() != movesv1.ComparisonWord_COMPARISON_WORD_SAME {
			t.Errorf("%s: %v", c.what, got)
		}
	}
	b.both = bothBed{forgets: true}
	compare(move)
	b.steps(8)
	if got := get().GetMove().GetComparison(); got.GetState() != movesv1.ComparisonState_COMPARISON_STATE_FAILED || len(b.both.asked) != comparisonTries {
		t.Errorf("%v after %d tries", got, len(b.both.asked))
	}
}

// A server that looked at the sites last while their data was still to come has not opened
// them for us yet.
func TestCompareWaits(t *testing.T) {
	b, s, id := newOldBed(t, person("bert", "bert.example"))
	b.confirmed(s, id)
	b.both.found = &comparison.Result{}
	b.here(s, id, "bert")
	b.reported()
	b.exec(`UPDATE node_objects SET state = 'degraded', reason = 'Restoring' WHERE kind = 'site'`)
	b.steps(6)
	state := func() string { return b.text(`SELECT state FROM move_comparisons`) }
	if got := state(); got != "waiting" {
		t.Errorf("while its data is to come: %s", got)
	}
	// Nobody has suspended the project, so whatever says that of its site is from before.
	b.exec(`UPDATE node_objects SET reason = 'Suspended' WHERE kind = 'site'`)
	b.steps(6)
	if got := state(); got != "waiting" {
		t.Errorf("a site that is said to be suspended: %s", got)
	}
	b.exec(`UPDATE node_objects SET state = 'ready', reason = '' WHERE kind = 'site'`)
	b.steps(6)
	if got := state(); got != "compared" {
		t.Errorf("then: %s", got)
	}
}

// The sites of a suspended project are closed here on purpose, which is no fault of the move.
func TestCompareSuspended(t *testing.T) {
	carl := person("carl", "carl.example")
	carl.Suspended = true
	b, s, id := newOldBed(t, person("bert", "bert.example"), carl)
	b.confirmed(s, id)
	b.both.found = &comparison.Result{}
	ids := b.here(s, id, "bert", "carl")
	b.reported()
	b.steps(6)
	state := func(id string) string {
		return b.text(`SELECT state || ' ' || problem FROM move_comparisons WHERE move_id::text = $1`, id)
	}
	if got := state(ids[0]); got != "compared " {
		t.Errorf("one that runs: %q", got)
	}
	if got := state(ids[1]); got != "failed "+closedHere || len(b.both.asked) != 1 {
		t.Errorf("a suspended one: %q, asked %d times", got, len(b.both.asked))
	}
	b.exec(`UPDATE hosting_accounts SET suspended_at = NULL, suspended_for = '', suspended_by = NULL`)
	if _, err := b.s.CompareMoves(b.owner, &movesv1.CompareMovesRequest{Ids: ids[1:]}); err != nil {
		t.Fatal(err)
	}
	b.steps(6)
	if got := state(ids[1]); got != "compared " {
		t.Errorf("once it goes on: %q", got)
	}
}

// Three at a time, and one that is not here is not compared.
func TestCompareMany(t *testing.T) {
	b, s, id := newOldBed(t, person("anna", "anna.example"), person("bert", "bert.example"), person("carl", "carl.example"), person("dora", "dora.example"), person("emil", "emil.example"))
	b.confirmed(s, id)
	b.exec(`UPDATE old_servers SET at_once = 5`)
	ids := b.here(s, id, "anna", "bert", "carl", "dora")
	b.reported()
	b.steps(2)
	if len(b.both.asked) != comparingAtOnce {
		t.Errorf("%d at once", len(b.both.asked))
	}
	b.both.found = &comparison.Result{Sites: []comparison.Site{{Host: "x.example", Word: comparison.Different}}}
	b.steps(3)
	if got := b.text(`SELECT string_agg(DISTINCT state || ' ' || word, ', ') FROM move_comparisons`); got != "compared different" || len(b.both.asked) != 4 {
		t.Errorf("%s, asked %d times", got, len(b.both.asked))
	}
	b.exec(`UPDATE hosting_accounts SET removed_at = now() WHERE name = 'bert'`)
	res, err := b.s.CompareMoves(b.owner, &movesv1.CompareMovesRequest{Ids: ids})
	if err != nil || len(res.GetIds()) != 3 {
		t.Errorf("%v %v", res, err)
	}
	// A server that never says that its sites are there does not hold it up for ever.
	b.exec(`UPDATE sites SET generation = generation + 1`)
	n := len(b.both.asked)
	b.step()
	if len(b.both.asked) != n {
		t.Error("compared before the sites are there")
	}
	b.now = b.now.Add(sitesWait + time.Minute)
	b.step()
	if len(b.both.asked) != n+3 {
		t.Errorf("asked %d times more", len(b.both.asked)-n)
	}
	for _, bad := range [][]string{nil, {"x"}} {
		if _, err := b.s.CompareMoves(b.owner, &movesv1.CompareMovesRequest{Ids: bad}); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}
