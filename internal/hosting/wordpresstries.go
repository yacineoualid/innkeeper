// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/tried"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Updates of WordPress that are tried on a copy first (ADR-0088). Here is how far each try is: the copy is made as any other is, the
// site's server tries the updates in it, and then makes those that were good on the site. All of it is in the database, so that a try
// goes on after a restart. The copy goes by itself, and nobody meets it.

const (
	// trySuffix ends the name of a copy for trying.
	trySuffix = "-try"
	// triesEvery is how often the tries that go on are looked at, and quietEvery how often it is looked whether there is anything to do.
	triesEvery, quietEvery = 3 * time.Second, time.Minute
	// What a state may take. A shop with years of pictures takes hours to copy.
	copyingMost, tryingMost, updatingMost = 4 * time.Hour, 8 * time.Hour, 2 * time.Hour
	// offlineMost is how long a server may be away, or refuse for a reason that passes, before a try is given up.
	offlineMost = 10 * time.Minute
	// maxTriedPages is how many pages somebody can name.
	maxTriedPages = 10
	// keepTries is how long a try that is not the last one is kept.
	keepTries = 90 * 24 * time.Hour
	// The night, when updates are tried by themselves, and the hour from which people hear of it.
	nightBegins, nightEnds, morning = 1, 5, 6
)

// The states and the ends of a try, as the database has them.
const (
	tryCopying  = "copying"
	tryTrying   = "trying"
	tryUpdating = "updating"

	tryUpdated = "updated"
	tryHeld    = "held"
	tryPutBack = "put back"
	tryFailed  = "failed"
	tryStopped = "stopped"
)

type tryingKey struct{}

// trying marks what is written into the audit log for a copy that comes and goes by itself: people read of the try instead.
func trying(ctx context.Context, details map[string]string) map[string]string {
	if ctx.Value(tryingKey{}) != nil {
		details["trying"] = "yes"
	}
	return details
}

func (h wordPressHandler) TryWordPressUpdates(ctx context.Context, req *hostingv1.TryWordPressUpdatesRequest) (*hostingv1.TryWordPressUpdatesResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if !req.GetCore() && len(req.GetPlugins()) == 0 && len(req.GetThemes()) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "choose what to try")
	}
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	// The agent checks the names.
	wanted := &agentv1.WordPressUpdate{Core: req.GetCore(), Plugins: req.GetPlugins(), Themes: req.GetThemes(), Translations: req.GetTranslations()}
	if err := h.beginTry(ctx, st.ID, wanted, tryFor{by: p.UserID, ip: auth.PeerAddr(ctx)}); err != nil {
		return nil, h.s.fail(ctx, "begin to try updates", err)
	}
	h.s.wakeTries()
	return &hostingv1.TryWordPressUpdatesResponse{}, nil
}

// tryFor says who wants updates tried; nobody at night, or to close a hole.
type tryFor struct {
	by   uuid.UUID
	ip   netip.Addr
	hole bool
}

// beginTry has a copy made in which updates are to be tried.
func (h wordPressHandler) beginTry(ctx context.Context, siteID uuid.UUID, wanted *agentv1.WordPressUpdate, of tryFor) error {
	body, err := protojson.Marshal(wanted)
	if err != nil {
		return err
	}
	now := h.s.cfg.Now()
	return h.s.store.TxPgx(context.WithValue(ctx, tryingKey{}, true), func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, siteID)
		if err != nil {
			return err
		}
		if last, err := q.LastWordPressTry(ctx, siteID); err == nil && last.EndedAt == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "updates of this site are being tried already")
		} else if err != nil && !store.IsNotFound(err) {
			return err
		}
		made, err := h.copySite(context.WithValue(ctx, tryingKey{}, true), tx, q, st, newCopy{by: of.by, ip: of.ip, now: now, trying: true})
		if err != nil {
			return err
		}
		who, from := actor(of.by, of.ip)
		if err := q.InsertWordPressTry(ctx, db.InsertWordPressTryParams{
			ID: uuid.New(), SiteID: siteID, CopyID: &made.ID, AskedBy: who, AtNight: who == nil && !of.hole, ForAHole: of.hole, Wanted: body, Now: now,
		}); err != nil {
			return err
		}
		if who == nil {
			return nil // people hear of it once something came of it
		}
		details := wantedDetails(wanted)
		details["name"] = st.Name
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionWordPressTried, ActorUserID: who, ActorIP: from, TargetType: "site", TargetID: siteID.String(), Details: details,
		})
		return err
	})
}

func wantedDetails(u *agentv1.WordPressUpdate) map[string]string {
	return updateDetails(&hostingv1.UpdateWordPressRequest{Core: u.GetCore(), Plugins: u.GetPlugins(), Themes: u.GetThemes(), Translations: u.GetTranslations()})
}

func (h wordPressHandler) StopWordPressTry(ctx context.Context, req *hostingv1.StopWordPressTryRequest) (*hostingv1.StopWordPressTryResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	if n, err := h.s.store.Queries().TakeTurn(ctx, st.ID); err != nil {
		return nil, h.s.fail(ctx, "stop waiting for its turn", err)
	} else if n > 0 {
		return &hostingv1.StopWordPressTryResponse{}, nil // nothing has begun yet
	}
	last, err := h.s.store.Queries().LastWordPressTry(ctx, st.ID)
	switch {
	case store.IsNotFound(err) || err == nil && last.EndedAt != nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, "nothing is being tried")
	case err != nil:
		return nil, h.s.fail(ctx, "stop trying updates", err)
	case last.State == tryUpdating:
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the updates are being made on the site by now: undo them when that is done")
	}
	if err := h.s.endTry(ctx, last.ID, tryStopped, "", p.UserID, auth.PeerAddr(ctx)); err != nil {
		return nil, h.s.fail(ctx, "stop trying updates", err)
	}
	return &hostingv1.StopWordPressTryResponse{}, nil
}

func (h wordPressHandler) SetWordPressCare(ctx context.Context, req *hostingv1.SetWordPressCareRequest) (*hostingv1.SetWordPressCareResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	if st.CopyOf != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "this is a copy: turn it on for the site that it is a copy of")
	}
	pages := []string{}
	for _, raw := range req.GetCare().GetPages() {
		page := strings.TrimSpace(raw)
		if page == "" || slices.Contains(pages, page) {
			continue
		}
		if !strings.HasPrefix(page, "/") || len(page) > 300 || strings.ContainsAny(page, "\"'<>\\# \t\r\n\x00") {
			return nil, connect.NewError(connect.CodeInvalidArgument, "pages: write a path of the site, such as /offers/")
		}
		pages = append(pages, page)
	}
	if len(pages) > maxTriedPages {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("pages: %d are the most", maxTriedPages))
	}
	word := map[bool]string{true: "on", false: "off"}
	ip := auth.PeerAddr(ctx)
	err = h.s.store.Tx(ctx, func(q *db.Queries) error {
		if _, err := q.SetWordPressCare(ctx, db.SetWordPressCareParams{ID: st.ID, AtNight: req.GetCare().GetAtNight(), ClosesHoles: req.GetCare().GetClosesHoles(), Pages: pages}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: audit.ActionWordPressCare, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: st.ID.String(),
			Details: map[string]string{"name": st.Name, "at_night": word[req.GetCare().GetAtNight()], "closes_holes": word[req.GetCare().GetClosesHoles()], "pages": strings.Join(pages, ", ")},
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "change how updates are cared for", err)
	}
	return &hostingv1.SetWordPressCareResponse{}, nil
}

func (h wordPressHandler) ReadWordPressTry(ctx context.Context, req *hostingv1.ReadWordPressTryRequest) (*hostingv1.ReadWordPressTryResponse, error) {
	st, err := h.phpSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	q := h.s.store.Queries()
	host, err := q.GetKnownHoles(ctx)
	if err != nil {
		return nil, h.s.fail(ctx, "read whether the host closes holes", err)
	}
	out := &hostingv1.ReadWordPressTryResponse{Care: &hostingv1.WordPressCare{
		AtNight: st.UpdatesAtNight, Pages: st.PagesToLookAt, ClosesHoles: st.ClosesHoles, ClosesEverywhere: host.ClosesEverywhere,
	}}
	if out.Waits, err = q.WaitsForTurn(ctx, st.ID); err != nil {
		return nil, h.s.fail(ctx, "read whether the site waits for its turn", err)
	}
	last, err := q.LastWordPressTry(ctx, st.ID)
	if store.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the tried updates", err)
	}
	out.Last = tryMessage(last)
	return out, nil
}

var (
	tryStates = map[string]hostingv1.WordPressTryState{
		tryCopying: hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_COPYING, tryTrying: hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_TRYING,
		tryUpdating: hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_UPDATING, "ended": hostingv1.WordPressTryState_WORD_PRESS_TRY_STATE_ENDED,
	}
	tryOutcomes = map[string]hostingv1.WordPressTryOutcome{
		tryUpdated: hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_UPDATED, tryHeld: hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_HELD,
		tryPutBack: hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_PUT_BACK, tryFailed: hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_FAILED,
		tryStopped: hostingv1.WordPressTryOutcome_WORD_PRESS_TRY_OUTCOME_STOPPED,
	}
	triedKinds = map[string]hostingv1.WordPressTriedKind{
		"core": hostingv1.WordPressTriedKind_WORD_PRESS_TRIED_KIND_CORE, "plugin": hostingv1.WordPressTriedKind_WORD_PRESS_TRIED_KIND_PLUGIN, "theme": hostingv1.WordPressTriedKind_WORD_PRESS_TRIED_KIND_THEME,
	}
	triedStates = map[string]hostingv1.WordPressTriedState{
		"waiting": hostingv1.WordPressTriedState_WORD_PRESS_TRIED_STATE_WAITING, tried.Good: hostingv1.WordPressTriedState_WORD_PRESS_TRIED_STATE_GOOD,
		tried.IsWorse: hostingv1.WordPressTriedState_WORD_PRESS_TRIED_STATE_WORSE, tried.Failed: hostingv1.WordPressTriedState_WORD_PRESS_TRIED_STATE_FAILED,
	}
	faultKinds = map[string]hostingv1.WordPressFaultKind{
		"fails": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_FAILS, "leads": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_LEADS, "says": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_SAYS,
		"raw": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_RAW, "fields": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_FIELDS, "pays": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_PAYS,
		"parts": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_PARTS, "words": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_WORDS, "title": hostingv1.WordPressFaultKind_WORD_PRESS_FAULT_KIND_TITLE,
	}
)

func wantedOf(raw []byte) *agentv1.WordPressUpdate {
	out := &agentv1.WordPressUpdate{}
	_ = (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, out) // it was written here
	return out
}

func tryMessage(t db.LastWordPressTryRow) *hostingv1.WordPressTry {
	out := &hostingv1.WordPressTry{
		State: tryStates[t.State], Outcome: tryOutcomes[t.Outcome], Message: t.Message, AtNight: t.AtNight, AskedBy: t.AskedByName,
		StartedAt: timestamppb.New(t.StartedAt), Settled: t.Settled,
	}
	if t.EndedAt != nil {
		out.EndedAt = timestamppb.New(*t.EndedAt)
	}
	all := tried.Of(t.Tried)
	for _, u := range all.GetUpdates() {
		m := &hostingv1.WordPressTriedUpdate{Kind: triedKinds[u.GetKind()], Name: u.GetName(), Title: u.GetTitle(), From: u.GetFrom(), To: u.GetTo(), State: triedStates[u.GetState()], Problem: u.GetProblem()}
		for _, w := range u.GetWorse() {
			page := &hostingv1.WordPressWorsePage{Path: w.GetPath(), Title: w.GetTitle()}
			for _, f := range w.GetFaults() {
				page.Faults = append(page.Faults, &hostingv1.WordPressFault{Kind: faultKinds[f.GetWhat()], Names: f.GetNames(), Was: f.GetWas(), Is: f.GetIs()})
			}
			m.Worse = append(m.Worse, page)
		}
		out.Updates = append(out.Updates, m)
	}
	for _, p := range all.GetPages() {
		out.Pages = append(out.Pages, &hostingv1.WordPressTriedPage{Path: p.GetPath(), Title: p.GetTitle(), MsBefore: p.GetMsBefore(), MsAfter: p.GetMsAfter(), FailedBefore: p.GetFailedBefore()})
	}
	return out
}

// wakeTries has the tries looked at now.
func (s *Service) wakeTries() {
	select {
	case s.triesWake <- struct{}{}:
	default:
	}
}

// watchTries takes the tries on, until ctx ends. At night, it begins some by itself, and tells people of them in the morning.
func (s *Service) watchTries(ctx context.Context) {
	quiet := time.Time{}
	for {
		open, err := s.tryOn(ctx)
		if err = errors.Join(err, s.takeTurns(ctx)); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not go on with trying updates", "error", err)
		}
		if now := s.cfg.Now(); now.Sub(quiet) >= quietEvery {
			quiet = now
			for what, do := range map[string]func(context.Context) error{
				"take away copies that are left over": s.dropLeftCopies, "try updates at night": s.tryAtNight, "tell of the night's updates": s.tellOfNight,
				"close known holes": s.closeHoles, "tell of holes that were closed": s.tellOfClosed,
			} {
				if err := do(ctx); err != nil && ctx.Err() == nil {
					s.log.WarnContext(ctx, "could not "+what, "error", err)
				}
			}
		}
		wait := quietEvery
		if open > 0 {
			wait = triesEvery
		}
		select {
		case <-ctx.Done():
			return
		case <-s.triesWake:
		case <-time.After(wait):
		}
	}
}

// tryOn takes each try that goes on one step further, and says how many there are.
func (s *Service) tryOn(ctx context.Context) (int, error) {
	open, err := s.store.Queries().OpenWordPressTries(ctx)
	if err != nil {
		return 0, err
	}
	errs := make([]error, len(open))
	places := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, t := range open {
		wg.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			if err := s.stepTry(ctx, t); err != nil {
				errs[i] = fmt.Errorf("%s/%s: %w", t.AccountName, t.SiteName, err)
			}
		})
	}
	wg.Wait()
	return len(open), errors.Join(errs...)
}

// stepTry does what can be done now for a try.
func (s *Service) stepTry(ctx context.Context, t db.OpenWordPressTriesRow) error {
	end := func(outcome, message string) error {
		return s.endTry(ctx, t.ID, outcome, message, uuid.Nil, netip.Addr{})
	}
	age := s.cfg.Now().Sub(t.Since)
	switch {
	case t.SiteRemovedAt != nil || t.ProjectRests:
		return end(tryStopped, "")
	case t.State != tryUpdating && (t.CopyID == nil || t.CopyRemovedAt != nil || t.CopyName == nil):
		return end(tryFailed, "The copy is gone.")
	}
	switch t.State {
	case tryCopying:
		switch {
		case t.CopiedAt != nil:
			return s.beginTrying(ctx, t, s.cfg.Now().Sub(*t.CopiedAt))
		case t.CopyState == "failed":
			return end(tryFailed, cmp.Or(t.CopyMessage, "The copy could not be made."))
		case age > copyingMost:
			return end(tryFailed, "The copy took too long.")
		}
		return s.noteTry(ctx, t, tryCopying, t.CopyMessage, nil)
	case tryTrying:
		job, err := s.wordPressJob(ctx, t.NodeID, t.AccountName, *t.CopyName)
		switch {
		case err != nil:
			return s.mayPass(ctx, t, err, age > tryingMost)
		case job.GetKind() != "try":
			return end(tryFailed, "The server does not know of it any more.")
		case job.GetState() == agentv1.WordPressJob_STATE_RUNNING && age > tryingMost:
			return end(tryFailed, "It took too long.")
		case job.GetState() == agentv1.WordPressJob_STATE_RUNNING:
			return s.noteTry(ctx, t, tryTrying, job.GetMessage(), job.GetTried())
		case job.GetState() != agentv1.WordPressJob_STATE_SUCCEEDED:
			if err := s.noteTry(ctx, t, tryTrying, "", job.GetTried()); err != nil {
				return err
			}
			return end(tryFailed, job.GetMessage())
		}
		return s.makeTried(ctx, t, job.GetTried(), age)
	case tryUpdating:
		job, err := s.wordPressJob(ctx, t.NodeID, t.AccountName, t.SiteName)
		switch {
		case err != nil:
			return s.mayPass(ctx, t, err, age > updatingMost)
		case job.GetState() == agentv1.WordPressJob_STATE_RUNNING && age <= updatingMost:
			return nil
		case job.GetKind() != "update" || job.GetStartedAt().AsTime().Before(t.Since.Add(-time.Minute)):
			return end(tryFailed, "The server does not know of it any more.")
		case job.GetState() == agentv1.WordPressJob_STATE_SUCCEEDED:
			if err := end(tryUpdated, job.GetMessage()); err != nil {
				return err
			}
			// What was closed is gone from all lists at once.
			_, err := s.readParts(ctx, t.SiteID)
			return err
		case job.GetState() == agentv1.WordPressJob_STATE_PUT_BACK:
			return end(tryPutBack, job.GetMessage())
		}
		return end(tryFailed, cmp.Or(job.GetMessage(), "It took too long."))
	}
	return nil
}

// wordPressJob asks a server for the last job of a site's WordPress.
func (s *Service) wordPressJob(ctx context.Context, node uuid.UUID, account, name string) (*agentv1.WordPressJob, error) {
	resp, err := s.ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadWordpressJob{
		ReadWordpressJob: &agentv1.ReadWordPressJobRequest{Account: account, Site: name},
	}}, 0)
	if err := s.askError(ctx, "ask the server for WordPress's last change", resp, err); err != nil {
		return nil, err
	}
	return resp.GetReadWordpressJob().GetJob(), nil
}

// mayPass leaves a try as it is while its server is away or refuses, and gives it up after a while.
func (s *Service) mayPass(ctx context.Context, t db.OpenWordPressTriesRow, err error, over bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if over {
		return s.endTry(ctx, t.ID, tryFailed, saysOf(err), uuid.Nil, netip.Addr{})
	}
	s.log.DebugContext(ctx, "trying updates waits for the server", "site", t.SiteName, "error", err)
	return nil
}

// saysOf is what an error says to people.
func saysOf(err error) string {
	var e *connect.Error
	text := err.Error()
	if errors.As(err, &e) {
		text = e.Message()
	}
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:] + "."
}

// noteTry keeps how far a try is, if that is new.
func (s *Service) noteTry(ctx context.Context, t db.OpenWordPressTriesRow, state, message string, got *agentv1.WordPressTried) error {
	var raw []byte
	if got != nil {
		var err error
		if raw, err = protojson.Marshal(got); err != nil {
			return err
		}
	}
	if state == t.State && message == t.Message && raw == nil {
		return nil
	}
	return s.store.Queries().SetWordPressTry(ctx, db.SetWordPressTryParams{ID: t.ID, State: state, Message: message, Tried: raw, Now: s.cfg.Now()})
}

// startWordPressJob has a server begin a job of a site's WordPress.
func (s *Service) startWordPressJob(ctx context.Context, node uuid.UUID, job *agentv1.StartWordPressJobRequest) error {
	resp, err := s.ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartWordpressJob{StartWordpressJob: job}}, 0)
	return s.askError(ctx, "ask the server to change WordPress", resp, err)
}

// beginTrying has the server try the updates in the copy, which is there for so long. The server may not know yet that it is.
func (s *Service) beginTrying(ctx context.Context, t db.OpenWordPressTriesRow, there time.Duration) error {
	pages, err := s.store.Queries().PagesToLookAt(ctx, t.SiteID)
	if err != nil {
		return err
	}
	wanted := wantedOf(t.Wanted)
	wanted.Translations = false
	err = s.startWordPressJob(ctx, t.NodeID, &agentv1.StartWordPressJobRequest{
		Account: t.AccountName, Site: *t.CopyName, Job: &agentv1.StartWordPressJobRequest_Try{Try: &agentv1.WordPressTry{Update: wanted, Paths: pages}},
	})
	if err != nil {
		if job, readErr := s.wordPressJob(ctx, t.NodeID, t.AccountName, *t.CopyName); readErr != nil || job.GetKind() != "try" {
			return s.mayPass(ctx, t, err, there > offlineMost)
		} // it was begun before, and nobody has noted it
	}
	return s.noteTry(ctx, t, tryTrying, "", nil)
}

// makeTried makes the updates on the site that were good in the copy. That one goes first, as the site is kept before, which needs room.
func (s *Service) makeTried(ctx context.Context, t db.OpenWordPressTriesRow, got *agentv1.WordPressTried, age time.Duration) error {
	if err := s.noteTry(ctx, t, tryTrying, "", got); err != nil {
		return err
	}
	wanted := wantedOf(t.Wanted)
	u := &agentv1.WordPressUpdate{Translations: wanted.GetTranslations()}
	worse := false
	for _, x := range got.GetUpdates() {
		if worse = worse || x.GetState() == tried.IsWorse; x.GetState() != tried.Good {
			continue
		}
		switch x.GetKind() {
		case "core":
			u.Core = true
		case "plugin":
			u.Plugins = append(u.Plugins, x.GetName())
		case "theme":
			u.Themes = append(u.Themes, x.GetName())
		}
		u.Tried = append(u.Tried, &agentv1.WordPressVersion{Kind: x.GetKind(), Name: x.GetName(), Version: x.GetTo()})
	}
	if len(u.GetTried()) == 0 {
		if worse {
			return s.endTry(ctx, t.ID, tryHeld, "", uuid.Nil, netip.Addr{})
		}
		problem := "None of the updates could be made."
		if all := got.GetUpdates(); len(all) == 1 && all[0].GetProblem() != "" {
			problem = all[0].GetProblem()
		}
		return s.endTry(ctx, t.ID, tryFailed, problem, uuid.Nil, netip.Addr{})
	}
	for _, p := range got.GetPages() {
		// A page for the administrators, and the way to pay, which needs something in the basket, say nothing to a stranger.
		if p.GetKind() == "" && !p.GetFailedBefore() {
			u.Pages = append(u.Pages, p.GetPath())
		}
	}
	err := s.startWordPressJob(ctx, t.NodeID, &agentv1.StartWordPressJobRequest{
		Account: t.AccountName, Site: t.SiteName, Job: &agentv1.StartWordPressJobRequest_Update{Update: u},
	})
	if err != nil {
		return s.mayPass(ctx, t, err, age > tryingMost)
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.SetWordPressTry(ctx, db.SetWordPressTryParams{ID: t.ID, State: tryUpdating, Now: now}); err != nil {
			return err
		}
		details := wantedDetails(u)
		details["name"], details["tried"] = t.SiteName, "yes"
		_, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionWordPressUpdated, ActorUserID: t.AskedBy, TargetType: "site", TargetID: t.SiteID.String(), Details: details,
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.dropCopy(ctx, *t.CopyID, uuid.Nil, netip.Addr{})
}

// endTry ends a try, and takes its copy away.
func (s *Service) endTry(ctx context.Context, id uuid.UUID, outcome, message string, by uuid.UUID, ip netip.Addr) error {
	now := s.cfg.Now()
	t, err := s.store.Queries().EndWordPressTry(ctx, db.EndWordPressTryParams{ID: id, Outcome: outcome, Message: message, Now: now})
	if store.IsNotFound(err) {
		return nil // somebody was faster
	}
	if err != nil {
		return err
	}
	if t.CopyID == nil {
		return nil
	}
	return s.dropCopy(ctx, *t.CopyID, by, ip)
}

// dropCopy removes a copy that was made for trying, with its database.
func (s *Service) dropCopy(ctx context.Context, copyID, by uuid.UUID, ip netip.Addr) error {
	ctx = context.WithValue(ctx, tryingKey{}, true)
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, copyID)
		if err != nil {
			return err
		}
		if !st.ForTrying {
			return errors.New("the copy is not one for trying")
		}
		return siteHandler{s}.remove(ctx, tx, q, copyID, by, ip, s.cfg.Now())
	})
	if errors.Is(err, errNoSite) {
		return nil
	}
	return err
}

// dropLeftCopies takes away the copies whose try has ended, as when the control plane restarted in between, and forgets old tries.
func (s *Service) dropLeftCopies(ctx context.Context) error {
	left, err := s.store.Queries().CopiesLeftFromTrying(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range left {
		errs = append(errs, s.dropCopy(ctx, id, uuid.Nil, netip.Addr{}))
	}
	return errors.Join(append(errs, s.store.Queries().DeleteOldWordPressTries(ctx, s.cfg.Now().Add(-keepTries)))...)
}

// tryAtNight begins to try updates of the sites that want it, one after the other on each server.
func (s *Service) tryAtNight(ctx context.Context) error {
	now := s.cfg.Now().In(s.location())
	if h := now.Hour(); h < nightBegins || h >= nightEnds {
		return nil
	}
	sites, err := s.store.Queries().SitesToTryAtNight(ctx, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	if err != nil {
		return err
	}
	var errs []error
	for _, t := range sites {
		if err := s.trySiteAtNight(ctx, t.ID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) location() *time.Location { return cmp.Or(s.cfg.Location, time.Local) }

func (s *Service) trySiteAtNight(ctx context.Context, id uuid.UUID) error {
	// First of all, so that one that cannot be asked does not keep the others waiting.
	if err := s.store.Queries().SetNightLookedAt(ctx, db.SetNightLookedAtParams{ID: id, Now: s.cfg.Now()}); err != nil {
		return err
	}
	return s.tryAll(ctx, id, tryFor{}, newerThan)
}

// tryAll reads a site's WordPress and begins to try what choose takes of its updates; nil is for nothing. It is given the versions
// that are known to make the site worse.
func (s *Service) tryAll(ctx context.Context, id uuid.UUID, of tryFor, choose func(got *agentv1.ReadWordPressResponse, known map[string]string) *agentv1.WordPressUpdate) error {
	h, q := wordPressHandler{s}, s.store.Queries()
	got, err := s.readParts(ctx, id)
	if err != nil || got == nil {
		return err
	}
	if got.GetError() != "" {
		return nil // a site whose own code does not run is not updated behind its people's back
	}
	known := map[string]string{}
	if last, err := q.LastWordPressTry(ctx, id); err == nil {
		for _, u := range tried.Of(last.Tried).GetUpdates() {
			if u.GetState() == tried.IsWorse || u.GetState() == tried.Failed {
				known[u.GetKind()+" "+u.GetName()] = u.GetTo()
			}
		}
	} else if !store.IsNotFound(err) {
		return err
	}
	wanted := choose(got, known)
	if wanted == nil {
		return nil
	}
	err = h.beginTry(ctx, id, wanted, of)
	s.wakeTries()
	return err
}

// readParts asks a site's server for its WordPress as it is now, and keeps what it is made of; nil if there is none.
func (s *Service) readParts(ctx context.Context, id uuid.UUID) (*agentv1.ReadWordPressResponse, error) {
	st, err := wordPressHandler{s}.phpSite(ctx, id.String())
	if err != nil {
		return nil, err
	}
	resp, err := s.ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadWordpress{
		ReadWordpress: &agentv1.ReadWordPressRequest{Account: st.AccountName, Site: st.Name, Refresh: true},
	}}, nodes.MaxRequestTimeout)
	if err := s.askError(ctx, "ask the server for the site's WordPress", resp, err); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", st.AccountName, st.Name, err)
	}
	got := resp.GetReadWordpress()
	if got.GetAbsent() || got.GetPreparing() {
		return nil, nil
	}
	return got, s.takeParts(ctx, id, s.cfg.Now(), fromAnswer(got))
}

// newerThan is what a WordPress can be updated to, without the versions that are known to make it worse; nil for nothing.
func newerThan(got *agentv1.ReadWordPressResponse, known map[string]string) *agentv1.WordPressUpdate {
	u := &agentv1.WordPressUpdate{Translations: got.GetTranslations()}
	u.Core = got.GetNewVersion() != "" && known["core "] != got.GetNewVersion()
	for _, p := range got.GetPlugins() {
		if p.GetNewVersion() != "" && known["plugin "+p.GetName()] != p.GetNewVersion() {
			u.Plugins = append(u.Plugins, p.GetName())
		}
	}
	for _, t := range got.GetThemes() {
		if t.GetNewVersion() != "" && known["theme "+t.GetName()] != t.GetNewVersion() {
			u.Themes = append(u.Themes, t.GetName())
		}
	}
	if !u.GetCore() && len(u.GetPlugins()) == 0 && len(u.GetThemes()) == 0 {
		return nil
	}
	return u
}
