// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/migrate/comparison"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Before people come here, each project is compared with the account that it came from
// (ADR-0064, decisions 1 to 5): once by itself, when the account is here, again when what has
// changed was fetched and they were not the same before, and whenever somebody wants to.

const (
	// comparingAtOnce is how many projects of one server are compared at a time, and
	// comparisonTries how often one is begun if the server is started again in the middle.
	comparingAtOnce, comparisonTries = 3, 3
	// sitesWait is how long a comparison waits for a server to say that its sites are there.
	sitesWait = 15 * time.Minute
	// maxComparedSites is how many sites of a project are compared.
	maxComparedSites = 50
	// comparisonLost is after how long nobody waits for one any more.
	comparisonLost = 3 * time.Hour
)

// The states of a comparison, as the database has them.
const (
	comparing = "comparing"
	compared  = "compared"
)

var comparisonStates = map[string]movesv1.ComparisonState{
	"waiting": movesv1.ComparisonState_COMPARISON_STATE_WAITING, comparing: movesv1.ComparisonState_COMPARISON_STATE_COMPARING,
	compared: movesv1.ComparisonState_COMPARISON_STATE_COMPARED, "failed": movesv1.ComparisonState_COMPARISON_STATE_FAILED,
}

var comparisonWords = map[comparison.Word]movesv1.ComparisonWord{
	comparison.Unknown: movesv1.ComparisonWord_COMPARISON_WORD_UNKNOWN, comparison.Same: movesv1.ComparisonWord_COMPARISON_WORD_SAME,
	comparison.Different: movesv1.ComparisonWord_COMPARISON_WORD_DIFFERENT, comparison.Worse: movesv1.ComparisonWord_COMPARISON_WORD_WORSE,
}

var pageDifferences = map[comparison.Difference]movesv1.PageDifference{
	comparison.NoAnswer: movesv1.PageDifference_PAGE_DIFFERENCE_NO_ANSWER, comparison.PHPMessage: movesv1.PageDifference_PAGE_DIFFERENCE_PHP,
	comparison.PartsMissing: movesv1.PageDifference_PAGE_DIFFERENCE_PARTS, comparison.LessText: movesv1.PageDifference_PAGE_DIFFERENCE_LESS_TEXT,
	comparison.Elsewhere: movesv1.PageDifference_PAGE_DIFFERENCE_TO, comparison.OtherTitle: movesv1.PageDifference_PAGE_DIFFERENCE_TITLE,
	comparison.OtherText: movesv1.PageDifference_PAGE_DIFFERENCE_TEXT, comparison.BetterHere: movesv1.PageDifference_PAGE_DIFFERENCE_BETTER,
}

// CompareMoves implements movesv1connect.MoveServiceHandler.
func (s *Service) CompareMoves(ctx context.Context, req *movesv1.CompareMovesRequest) (*movesv1.CompareMovesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if len(req.GetIds()) == 0 || len(req.GetIds()) > maxListed {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose the accounts to compare, at most 1,000 at once")
	}
	ids := make([]uuid.UUID, len(req.GetIds()))
	for i, raw := range req.GetIds() {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, errNoMove
		}
		ids[i] = id
	}
	out := &movesv1.CompareMovesResponse{}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		began, err := q.QueueComparisons(ctx, db.QueueComparisonsParams{Ids: ids, Now: now})
		if err != nil {
			return err
		}
		for _, id := range began {
			out.Ids = append(out.Ids, id.String())
		}
		if len(began) == 0 {
			return nil
		}
		target := ""
		if len(began) == 1 {
			target = began[0].String()
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionMoveCompared, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "move", TargetID: target, Details: map[string]string{"accounts": strconv.Itoa(len(began))},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "compare projects with their accounts", err)
	}
	s.Wake()
	return out, nil
}

// AcceptComparison implements movesv1connect.MoveServiceHandler.
func (s *Service) AcceptComparison(ctx context.Context, req *movesv1.AcceptComparisonRequest) (*movesv1.AcceptComparisonResponse, error) {
	err := s.change(ctx, req.GetId(), "accept what is worse here", audit.ActionComparisonAccepted, "the account is not here yet", []string{stateMoved, stateWaiting, stateLooking, stateMoving, stateLive},
		func(_ pgx.Tx, q *db.Queries, m db.Move, _ db.HostingAccount, p *auth.Principal, _ netip.Addr, now time.Time) error {
			n, err := q.AcceptComparison(ctx, db.AcceptComparisonParams{MoveID: m.ID, AcceptedBy: &p.UserID, Now: &now})
			if err == nil && n == 0 {
				err = connect.NewError(connect.CodeFailedPrecondition, "there is nothing here that is worse and that nobody has accepted")
			}
			return err
		})
	if err != nil {
		return nil, err
	}
	return &movesv1.AcceptComparisonResponse{}, nil
}

// comparisons puts how moves compare with their accounts into them.
func (s *Service) comparisons(ctx context.Context, moves ...*movesv1.Move) error {
	ids := make([]uuid.UUID, 0, len(moves))
	for _, m := range moves {
		if id, err := uuid.Parse(m.GetId()); err == nil {
			ids = append(ids, id)
		}
	}
	rows, err := s.store.Queries().ListComparisons(ctx, ids)
	if err != nil {
		return err
	}
	of := map[string]*movesv1.Comparison{}
	for _, r := range rows {
		of[r.MoveID.String()] = &movesv1.Comparison{
			State: comparisonStates[r.State], Problem: r.Problem, Sites: uint32(r.Sites), SitesDone: uint32(r.SitesDone), //nolint:gosec // never negative
			Word: comparisonWords[comparison.Word(r.Word)], EndedAt: timeOf(r.EndedAt), AcceptedAt: timeOf(r.AcceptedAt), AcceptedBy: r.AcceptedBy,
		}
	}
	for _, m := range moves {
		m.Comparison = of[m.GetId()]
	}
	return nil
}

// found adds what the last comparison found.
func (s *Service) found(ctx context.Context, move uuid.UUID, out *movesv1.GetMoveResponse) error {
	b, err := s.store.Queries().ComparisonResult(ctx, move)
	if store.IsNotFound(err) || err == nil && b == nil {
		return nil
	}
	if err != nil {
		return err
	}
	var r comparison.Result
	if err := unpack(b, &r); err != nil {
		return fmt.Errorf("read a comparison: %w", err)
	}
	side := func(p comparison.Side) *movesv1.PageSide {
		return &movesv1.PageSide{Status: uint32(max(p.Status, 0)), Problem: p.Problem, To: p.To, Title: p.Title, Words: uint32(max(p.Words, 0)), Only: p.Only, Php: p.PHP} //nolint:gosec // small
	}
	for _, s := range r.Sites {
		m := &movesv1.ComparedSite{Host: s.Host, Word: comparisonWords[s.Word], NoCertificate: s.NoCertificate}
		for _, p := range s.Pages {
			page := &movesv1.ComparedPage{Path: p.Path, Word: comparisonWords[p.Word], Old: side(p.Old), Here: side(p.New), Missing: p.Missing, MissingMore: uint32(max(p.MissingMore, 0))} //nolint:gosec // small
			for _, d := range p.What {
				page.Differences = append(page.Differences, pageDifferences[d])
			}
			m.Pages = append(m.Pages, page)
		}
		out.ComparedSites = append(out.ComparedSites, m)
	}
	for _, m := range r.Mailboxes {
		out.ComparedMailboxes = append(out.ComparedMailboxes, &movesv1.ComparedMailbox{Address: m.Address, OldMessages: uint64(max(m.Old, 0)), Messages: uint64(max(m.New, 0)), Problem: m.Problem}) //nolint:gosec // not negative
	}
	out.MailProblem = r.MailProblem
	return nil
}

// stepComparisons asks for what is new of comparisons, and begins those whose turn it is.
// It reports whether any goes on.
func (s *Service) stepComparisons(ctx context.Context) (bool, error) {
	open, err := s.store.Queries().OpenComparisons(ctx)
	if err != nil {
		return false, err
	}
	var errs []error
	busy := map[uuid.UUID]int{}
	// Those that go on come first.
	slices.SortStableFunc(open, func(a, b db.OpenComparisonsRow) int {
		return strings.Compare(a.MoveComparison.State, b.MoveComparison.State) // comparing, waiting
	})
	for _, r := range open {
		c, node := r.MoveComparison, r.Move.NodeID
		if c.State == comparing {
			busy[node]++
			errs = append(errs, s.readComparison(ctx, c, node))
			continue
		}
		if r.Suspended {
			errs = append(errs, s.store.Queries().FailComparison(ctx, db.FailComparisonParams{MoveID: c.MoveID, Attempt: c.Attempt, Problem: closedHere}))
			continue
		}
		if busy[node] >= comparingAtOnce || r.SitesToCome > 0 && s.cfg.Now().Sub(c.CreatedAt) < sitesWait {
			continue
		}
		busy[node]++
		errs = append(errs, s.startComparison(ctx, r))
	}
	return len(open) > 0, errors.Join(errs...)
}

const closedHere = "The project is suspended, so its sites are closed here. Compare them once it goes on."

func (s *Service) startComparison(ctx context.Context, r db.OpenComparisonsRow) error {
	q, c, m := s.store.Queries(), r.MoveComparison, r.Move
	fail := func(why string) error {
		return q.FailComparison(ctx, db.FailComparisonParams{MoveID: m.ID, Attempt: c.Attempt, Problem: why})
	}
	if c.Tries >= comparisonTries {
		return fail("The server was started again each time before it was done.")
	}
	manifest := &cpmove.Manifest{}
	if err := unpack(m.Manifest, manifest); err != nil {
		return errors.Join(err, fail("What the archive had cannot be read any more."))
	}
	ask := &agentv1.StartComparisonRequest{Id: uuid.NewString(), Account: r.ProjectName, OldAddress: manifest.Account.IP}
	from, err := s.oldAccount(ctx, m)
	if err != nil {
		return err
	}
	ask.From = from
	if m.BroughtID != nil {
		// Whoever wrote the archive could have us go anywhere.
		at, here, err := s.cfg.Projects.LeadsTo(ctx, m.NodeID, m.Domain)
		switch {
		case err != nil:
			return errors.Join(err, fail("The DNS did not say where the domain leads."))
		case here:
			return fail("The domain leads here already, so there is no old site to compare with.")
		}
		i := slices.IndexFunc(at, netip.Addr.Is4)
		if i < 0 {
			return fail("The domain leads nowhere, so there is no old site to compare with.")
		}
		ask.OldAddress = at[i].String()
	}
	names, err := q.ComparedSites(ctx, m.Sites)
	if err != nil {
		return err
	}
	var last uuid.UUID
	for _, n := range names {
		if strings.HasPrefix(n.Domain, "*.") {
			continue
		}
		if n.ID != last {
			if last = n.ID; len(ask.GetSites()) == maxComparedSites {
				break
			}
			ask.Sites = append(ask.Sites, &agentv1.ComparisonSite{Host: n.Domain})
		}
		one := ask.Sites[len(ask.GetSites())-1]
		one.Names = append(one.Names, n.Domain)
	}
	if from != nil && m.AccountID != nil {
		boxes, err := q.ProjectMailboxes(ctx, *m.AccountID)
		if err != nil {
			return err
		}
		for _, b := range boxes {
			ask.Mailboxes = append(ask.Mailboxes, &agentv1.MoveMailbox{To: b.ID.String(), Address: b.Address})
		}
	}
	if len(ask.GetSites()) == 0 && len(ask.GetMailboxes()) == 0 {
		return fail("There are no sites and no mailboxes to compare.")
	}
	resp, said := s.ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartComparison{StartComparison: ask}})
	switch {
	case resp == nil || said.GetCode() == agentv1.AgentError_CODE_BUSY:
		return nil // later
	case said.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
		return fail(oldAgent)
	case said != nil:
		return fail(sentence(said.GetMessage()))
	}
	now := s.cfg.Now()
	id, err := uuid.Parse(ask.GetId())
	if err != nil {
		return err
	}
	return q.BeginComparison(ctx, db.BeginComparisonParams{MoveID: m.ID, Attempt: id, Sites: int32(len(ask.GetSites())), Now: &now}) //nolint:gosec // at most 50
}

func (s *Service) readComparison(ctx context.Context, c db.MoveComparison, node uuid.UUID) error {
	q, now := s.store.Queries(), s.cfg.Now()
	fail := func(why string) error {
		return q.FailComparison(ctx, db.FailComparisonParams{MoveID: c.MoveID, Attempt: c.Attempt, Problem: why})
	}
	resp, said := s.ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadComparison{ReadComparison: &agentv1.ReadComparisonRequest{Id: c.Attempt.String()}}})
	switch {
	case said.GetCode() == agentv1.AgentError_CODE_NOT_FOUND:
		return q.ComparisonAgain(ctx, db.ComparisonAgainParams{MoveID: c.MoveID, Attempt: c.Attempt})
	case resp == nil || said != nil:
		if c.AskedAt != nil && now.Sub(*c.AskedAt) > comparisonLost {
			return fail("The server has not answered for a long time.")
		}
		return nil
	}
	got := resp.GetReadComparison()
	switch {
	case !got.GetDone():
		return q.SetComparisonProgress(ctx, db.SetComparisonProgressParams{MoveID: c.MoveID, Attempt: c.Attempt, SitesDone: int32(min(got.GetSites(), maxComparedSites))}) //nolint:gosec // bounded
	case got.GetProblem() != "":
		return fail(got.GetProblem())
	}
	var r comparison.Result
	if err := unpack(got.GetResult(), &r); err != nil {
		return errors.Join(err, fail("What the server found cannot be read."))
	}
	return q.FinishComparison(ctx, db.FinishComparisonParams{MoveID: c.MoveID, Attempt: c.Attempt, Word: string(r.Word()), Result: got.GetResult(), Now: &now})
}
