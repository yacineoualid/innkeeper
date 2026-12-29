// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"

	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Registering (ADR-0053, decisions 16 to 19). Each domain goes one step after the other: its DNS
// here, then the registry, then its site, its key and its lock. Before the registrar is asked, that
// is written down; and before it is asked again, Innkeeper looks whether the domain is there. So a
// lost answer, a restart or a restore costs nobody a second domain.

// How a domain is, as the database has it (migration 00109).
const (
	stateOrdered = "ordered"
	// stateBack is one that cannot be had, and whose money goes back at its turn.
	stateBack   = "back"
	stateAsked  = "asked"
	stateActive = "active"
	stateLost   = "lost"
	stateEnded  = "ended"

	keyNone    = ""
	keyDue     = "due"
	keyThere   = "there"
	keyRefused = "refused"
	// keyLeaving is one that was taken from the registry, and that some may still have.
	keyLeaving = "leaving"
)

const (
	// tendEvery is how often Innkeeper looks whether there is something to do for a domain that
	// nobody spoke of, and tendAtOnce how many domains go on at the same time.
	tendEvery, tendAtOnce = time.Minute, 4
	// zoneLook is how soon the DNS is looked at again, and zoneFor for how long it is waited for.
	// Then the registry is asked all the same: most of them do not look at it.
	zoneLook, zoneFor = 2 * time.Second, 2 * time.Minute
	// askSoon is when a registrar is asked again that did not answer, or where it goes on.
	askSoon, askLater, askRarely = time.Minute, 10 * time.Minute, time.Hour
	// unsureFor is how long a domain may be taken by ourselves although the registrar does not
	// show it yet: a registration whose answer was lost.
	unsureFor = 15 * time.Minute
	// lateAfter is when the staff hear of a domain that somebody waits for.
	lateAfter = 10 * time.Minute
	// A new WordPress moves to its domain once a visitor would see it there: when the name servers
	// know it, and the edge has a certificate. moveLook is how soon Innkeeper looks again, moveLater
	// once that has taken moveSoon, and after moveFor it stays where it is.
	moveLook, moveSoon, moveLater, moveFor = 10 * time.Second, 10 * time.Minute, 5 * time.Minute, 24 * time.Hour
	// maxProblem is how much of a registrar's words is kept.
	maxProblem = 300
)

// Why a domain is lost.
type lostWhy int

const (
	lostTaken lostWhy = iota
	lostPremium
	lostCannot
	// lostGivenUp is for one that the staff gave up.
	lostGivenUp
	// lostNoPlace is for one whose site is not made any more.
	lostNoPlace
	// lostNotMoved is for one that did not come here in time, and lostStays for one that is to stay
	// where it is after all.
	lostNotMoved
	lostStays
)

func (w lostWhy) String() string {
	return map[lostWhy]string{lostTaken: "taken", lostPremium: "premium", lostCannot: "not_given_out", lostGivenUp: "given_up", lostNoPlace: "no_place", lostNotMoved: "not_moved", lostStays: "stays"}[w]
}

// Wake has the domains looked at at once for which somebody just ordered.
func (s *Service) Wake() {
	select {
	case s.woken <- struct{}{}:
	default:
	}
}

func (s *Service) tendAll(ctx context.Context) {
	for {
		wait := tendEvery
		if err := s.Tend(ctx); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look after the domains that were ordered", "error", err)
		} else if next, err := s.store.Queries().NextDomain(ctx); err == nil {
			wait = min(max(next.Sub(s.now()), zoneLook/2), tendEvery)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.woken:
		case <-time.After(wait):
		}
	}
}

// Tend goes one step further with each domain whose turn it is. One that fails does not keep the
// others from it.
func (s *Service) Tend(ctx context.Context) error {
	q := s.store.Queries()
	if err := form.Open(ctx, q); errors.Is(err, form.ErrClosed) {
		return nil
	} else if err != nil {
		return err
	}
	// After a restore, bills and money wait until somebody looked at them, and so do domains.
	if held, err := heldAfterRestore(ctx, q); err != nil || held {
		return err
	}
	ids, err := q.DomainsToTend(ctx, s.now())
	if err != nil {
		return err
	}
	others, err := q.DomainsWithOtherKeys(ctx)
	if err != nil {
		return err
	}
	renew, untold := s.compare(ctx)
	for _, id := range append(others, renew...) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	moves, err := q.DomainsToMoveTo(ctx, s.now())
	if err != nil {
		return err
	}
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		failed []error
		slots  = make(chan struct{}, tendAtOnce)
	)
	do := func(id uuid.UUID, what func() error) {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if err := what(); err != nil {
				mu.Lock()
				defer mu.Unlock()
				failed = append(failed, fmt.Errorf("the domain %s: %w", id, err))
			}
		})
	}
	for _, id := range ids {
		do(id, func() error { return s.one(ctx, id) })
	}
	for _, d := range moves {
		do(d.ID, func() error { return s.moveSite(ctx, d) })
	}
	wg.Wait()
	return errors.Join(append(failed, untold)...)
}

// step is what came of a step: when to go on, and what keeps the domain.
type step struct {
	// next is in how long to go on; zero for when there is nothing to do.
	next    time.Duration
	problem string
	// stuck says that somebody of the staff has to do something.
	stuck bool
	// again says that the registrar did for certain nothing of what it was asked for.
	again bool
	// done says that the domain is written down already, and that this changes nothing.
	done bool
}

func (s *Service) one(ctx context.Context, id uuid.UUID) error {
	d, err := s.store.Queries().GetDomain(ctx, id)
	if err != nil || d.State == stateLost || d.State == stateEnded {
		return err
	}
	var got step
	switch d.State {
	case stateActive:
		got, err = s.finish(ctx, d)
	case stateOut:
		got, err = s.isOut(ctx, d)
	case stateBack:
		got, err = s.goesBack(ctx, d)
	default:
		got, err = s.register(ctx, d)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		got = step{next: askLater, problem: "something went wrong in Innkeeper; the control plane's log says what"}
	}
	if got.done {
		return err
	}
	return errors.Join(err, s.waits(ctx, id, got))
}

// waits writes down what keeps a domain and when to go on, and has the staff hear of it once.
func (s *Service) waits(ctx context.Context, id uuid.UUID, got step) error {
	return s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, id)
		if err != nil || d.State == stateLost || d.State == stateEnded {
			return err
		}
		if got.next == 0 {
			// What somebody asked for meanwhile has its turn, too.
			if got.next = s.leaves(d).next; d.LeadSince != nil {
				got.next = zoneLook
			}
		}
		now := s.now()
		p := db.DomainWaitsParams{ID: id, State: d.State, Problem: cut(got.problem), Stuck: got.stuck && got.problem != ""}
		if got.again && d.State == stateAsked {
			p.State = stateOrdered
		}
		if got.next > 0 {
			at := now.Add(got.next)
			p.NextAt = &at
		}
		if err := q.DomainWaits(ctx, p); err != nil {
			return err
		}
		// One that moves here takes days, and what keeps it is said to its owners.
		late := d.ReadyAt == nil && !d.Brought && now.Sub(d.BeganAt) >= lateAfter
		if p.NextAt == nil || d.ToldAt != nil || !p.Stuck && !late || s.cfg.Tell == nil {
			return nil
		}
		if err := q.DomainTold(ctx, db.DomainToldParams{ID: id, Now: now}); err != nil {
			return err
		}
		subject, what, then := "A customer waits for the domain "+d.Name, "is not registered yet", "Innkeeper goes on trying. "
		if d.RegisteredAt != nil {
			what = "is registered, and not all of it is done"
		}
		what = "was ordered on " + d.CreatedAt.UTC().Format("2 January 2006 at 15:04 UTC") + ", and " + what
		if d.ReadyAt != nil {
			subject, what = "Innkeeper cannot go on with the domain "+d.Name, "is with your registrar"
			if d.EndsAt != nil {
				what = "is registered until " + d.EndsAt.UTC().Format(longDay)
			}
			if d.State == stateOut {
				what = "ran out"
			}
		}
		if p.Stuck {
			then = "Somebody has to see to that. Innkeeper tries it again from time to time, and at once if you say so. "
		}
		_, err = s.cfg.Tell(ctx, tx, q, subject, fmt.Sprintf("%s %s. This keeps it: %s.\n\n%sYou find it here: %s/console/sales/domains\n", d.Name, what, cmp.Or(p.Problem, "the registrar does not say"), then, s.cfg.PublicURL))
		return err
	})
}

func cut(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) > maxProblem {
		text = strings.ToValidUTF8(text[:maxProblem], "") + "…"
	}
	return text
}

// account is the client for a domain, or a step with a problem that says why there is none.
func (s *Service) account(ctx context.Context, d db.Domain) (registrar.Registrar, db.Registrar, step, error) {
	r, err := s.store.Queries().RegistrarOfDomain(ctx, d.RegistrarID)
	if err != nil {
		return nil, r, step{}, err
	}
	if r.DisconnectedAt != nil {
		return nil, r, step{next: askRarely, stuck: true, problem: "the account at " + names[r.Kind] + " with which it was ordered is not connected any more. Connect it again"}, nil
	}
	c, err := s.registrarOf(r)
	return c, r, step{}, err
}

// register makes the DNS of a domain, and then registers it.
func (s *Service) register(ctx context.Context, d db.Domain) (step, error) {
	q := s.store.Queries()
	sub, err := q.GetSubscription(ctx, d.SubscriptionID)
	if err != nil {
		return step{}, err
	}
	if sub.EndedAt != nil {
		return s.unwanted(ctx, d)
	}
	if d.Needs != "" {
		return s.waitsForThem(ctx, d)
	}
	servers := d.NameServers
	if d.ProjectID != nil {
		ready, wait, err := s.itsZone(ctx, &d)
		if err != nil || !ready {
			return wait, err
		}
		if servers, err = s.cfg.Hosting.NameServers(ctx, q, d.CustomerID); err != nil {
			return step{}, err
		} else if len(servers) == 0 {
			return step{next: askLater, stuck: true, problem: "this installation has no name servers any more: their names are entered in Settings, under Server identity"}, nil
		}
	}
	c, r, wait, err := s.account(ctx, d)
	if wait.problem != "" || err != nil {
		return wait, err
	}
	if d.Brought {
		return s.bring(ctx, d, c, r, servers)
	}
	return s.order(ctx, d, c, r, servers)
}

// itsZone makes the DNS of a domain in its project, and waits for the name servers to have it.
func (s *Service) itsZone(ctx context.Context, d *db.Domain) (ready bool, wait step, err error) {
	if d.ZoneID == nil {
		err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error { return s.makeZone(ctx, tx, q, d) })
		if why := refusal(err); why != "" {
			return false, step{next: askLater, stuck: true, problem: why}, nil
		}
		if err != nil || d.ZoneID == nil {
			// Somebody else has its DNS here without the domain. That goes once this one is registered.
			return err == nil, step{}, err
		}
	}
	at, err := s.cfg.Hosting.ZoneNow(ctx, s.store.Queries(), *d.ZoneID)
	if err != nil || at.Ready || at.Gone || s.now().Sub(d.BeganAt) >= zoneFor {
		return err == nil, step{}, err
	}
	return false, step{next: zoneLook, problem: at.Problem}, nil
}

func (s *Service) makeZone(ctx context.Context, tx pgx.Tx, q *db.Queries, d *db.Domain) error {
	id, made, err := s.cfg.Hosting.RegisteredZone(ctx, tx, q, *d.ProjectID, d.Name, d.Records, s.now())
	if err != nil || id == nil {
		return err
	}
	d.ZoneID, d.MadeZone, d.KeyState = id, made, keyDue
	return q.DomainHasZone(ctx, db.DomainHasZoneParams{ID: d.ID, ZoneID: id, Made: made, KeyState: keyDue})
}

// order registers a domain with the registrar, unless it is there already.
func (s *Service) order(ctx context.Context, d db.Domain, c registrar.Registrar, r db.Registrar, servers []string) (step, error) {
	at, err := c.Look(ctx, d.Name)
	switch {
	case err == nil && at.State == registrar.StateActive:
		return s.registered(ctx, d)
	case err == nil && at.State == registrar.StateMoving:
		return s.goesOn(d, at), nil
	case err == nil && at.State == registrar.StateFailed && d.AskedAt != nil:
		// It is asked for once more, once somebody has read why.
		if d.State == stateAsked {
			return step{next: askRarely, stuck: true, again: true, problem: "the registry did not register it: " + cmp.Or(at.Why, "it does not say why")}, nil
		}
	case err != nil && !errors.Is(err, registrar.ErrGone):
		return said(r, err)
	}
	holder := &domainv1.Holder{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(d.Holder, holder); err != nil {
		return step{}, err
	}
	language, err := s.cfg.LanguageOf(ctx, s.store.Queries(), d.CustomerID)
	if err != nil {
		return step{}, err
	}
	before := d.AskedAt
	if err := s.writtenDown(ctx, d.ID); err != nil {
		return step{}, err
	}
	at, err = c.Register(ctx, registrar.Order{Name: d.Name, Holder: holderFor(holder, language), NameServers: servers})
	switch {
	case err == nil && at.State == registrar.StateActive:
		return s.registered(ctx, d)
	case err == nil:
		return s.goesOn(d, at), nil
	case errors.Is(err, registrar.ErrTaken) && before != nil && s.now().Sub(*before) < unsureFor:
		// Perhaps it was us, and the answer was lost.
		return step{next: askSoon}, nil
	case errors.Is(err, registrar.ErrTaken):
		return s.lose(ctx, d.ID, lostTaken, nil)
	case errors.Is(err, registrar.ErrPremium):
		return s.lose(ctx, d.ID, lostPremium, nil)
	case errors.Is(err, registrar.ErrCannot):
		return s.lose(ctx, d.ID, lostCannot, nil)
	}
	return said(r, err)
}

// writtenDown notes that the registrar is about to be asked, before it is.
func (s *Service) writtenDown(ctx context.Context, id uuid.UUID) error {
	now := s.now()
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		if _, err := q.LockDomain(ctx, id); err != nil {
			return err
		}
		return q.DomainAsked(ctx, db.DomainAskedParams{ID: id, Now: now, NextAt: now.Add(askSoon)})
	})
}

// goesOn is about a domain that the registry has not given out yet.
func (s *Service) goesOn(d db.Domain, at registrar.Domain) step {
	out := step{next: askSoon, problem: "it goes on at the registry"}
	if at.Waits == registrar.WaitsHolder {
		out.problem = "the holder has to say yes to an email of the registrar"
	}
	switch waited := s.now().Sub(d.BeganAt); {
	case waited > 24*time.Hour:
		out.next = askRarely
	case waited > lateAfter:
		out.next = askLater
	}
	return out
}

// said is what follows from an error of a registrar that says nothing of the domain itself.
func said(r db.Registrar, err error) (step, error) {
	name := names[r.Kind]
	switch {
	case errors.Is(err, registrar.ErrLater):
		return step{next: askSoon, problem: name + " does not answer"}, nil
	case errors.Is(err, registrar.ErrMoney):
		return step{next: askLater, stuck: true, again: true, problem: "there is not enough money in your account at " + name + ". Put some in"}, nil
	case errors.Is(err, registrar.ErrKey), errors.Is(err, registrar.ErrAddress):
		return step{next: askLater, stuck: true, again: true, problem: ownProblem(r.Kind, err)}, nil
	case errors.Is(err, registrar.ErrRefused):
		return step{next: askRarely, stuck: true, again: true, problem: name + " refused it: " + because(err)}, nil
	}
	return step{}, err
}

// refusal is what an error says to people, or empty if it is a fault.
func refusal(err error) string {
	var refused *connect.Error
	if !errors.As(err, &refused) {
		return ""
	}
	return strings.TrimSuffix(refused.Message(), ".")
}

// registered writes down that a domain is there.
func (s *Service) registered(ctx context.Context, d db.Domain) (step, error) {
	now := s.now()
	err := s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, d.ID)
		if err != nil || d.State != stateOrdered && d.State != stateAsked {
			return err
		}
		sub, err := q.GetSubscription(ctx, d.SubscriptionID)
		if err != nil {
			return err
		}
		if err := q.DomainRegistered(ctx, db.DomainRegisteredParams{ID: d.ID, Leads: d.Brought && sub.EndedAt == nil, Now: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainRegistered, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name}})
		return err
	})
	s.Wake()
	return step{done: true}, err
}

// finish does what is left for a domain that is registered.
func (s *Service) finish(ctx context.Context, d db.Domain) (step, error) {
	c, r, wait, err := s.account(ctx, d)
	if wait.problem != "" || err != nil {
		return wait, err
	}
	at, err := c.Look(ctx, d.Name)
	// Some registrars go on listing those that have left, as ended before their time.
	if gone := errors.Is(err, registrar.ErrGone) || err == nil && at.State == registrar.StateEnded && at.Ends.After(s.now()); gone && d.CodeReadAt != nil {
		return s.left(ctx, d.ID)
	}
	if d.EndsAt != nil && !d.EndsAt.After(s.now()) && errors.Is(err, registrar.ErrGone) {
		return s.runsOut(ctx, d, *d.EndsAt, time.Time{}, false)
	}
	if errors.Is(err, registrar.ErrGone) {
		return step{next: askRarely, stuck: true, problem: "it is not in your account at " + names[r.Kind] + " any more"}, nil
	}
	if err != nil {
		return said(r, err)
	}
	if at.State == registrar.StateEnded || !at.Ends.IsZero() && !at.Ends.Add(outLeeway).After(s.now()) {
		ran := at.Ends
		if ran.IsZero() {
			ran = s.now()
		}
		return s.runsOut(ctx, d, ran, at.RestoreBy, true)
	}
	if err := s.looked(ctx, d.ID, at); err != nil {
		return step{}, err
	}
	back, now := s.goesBackIn(d)
	if now {
		return s.givesBack(ctx, d, at, c, r)
	}
	if d.ReadyAt == nil {
		if d, err = s.isReady(ctx, d.ID); err != nil {
			return step{}, err
		}
	}
	year, err := s.renewing(ctx, d, at, c, r)
	if err != nil {
		return step{}, err
	}
	rest, err := s.rest(ctx, d, at, c, r)
	return back.and(year.and(rest)), err
}

// and is what follows from two things that are done for a domain at one time.
func (a step) and(b step) step {
	switch {
	case a.next == 0 || b.done:
		return b // if it is written down already, the next turn comes at once
	case b.next == 0:
		return a
	case b.stuck && !a.stuck, a.problem == "":
		a.problem, a.stuck = b.problem, b.stuck
	}
	a.next = min(a.next, b.next)
	return a
}

// rest is all that is done for a domain besides renewing it: it leads where it is to lead, and has its
// key and its lock.
func (s *Service) rest(ctx context.Context, d db.Domain, at registrar.Domain, c registrar.Registrar, r db.Registrar) (step, error) {
	if d.LeadSince != nil {
		return s.lead(ctx, d, c, r)
	}
	wait, err := s.keyFits(ctx, &d, c, r)
	if err == nil && wait.next == 0 && d.KeyState == keyDue {
		wait, err = s.bringKey(ctx, d, c, r)
	}
	if err != nil {
		return wait, err
	}
	// Its key may have to wait for a name server that is away. Its lock does not.
	if !at.Locked && at.Lockable && d.UnlockedAt == nil {
		switch err := c.SetLock(ctx, d.Name, true); {
		case errors.Is(err, registrar.ErrLater):
			later, err := said(r, err)
			return wait.and(later), err
		case err != nil:
			s.log.WarnContext(ctx, "a new domain could not be locked", "domain", d.ID, "error", err)
		default:
			at.Locked = true
			if err := s.looked(ctx, d.ID, at); err != nil {
				return step{}, err
			}
		}
	}
	return wait, nil
}

// looked keeps what the registrar says of a domain.
func (s *Service) looked(ctx context.Context, id uuid.UUID, at registrar.Domain) error {
	return s.tx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		// As it is now: it may be renewed while somebody looks at it.
		d, err := q.LockDomain(ctx, id)
		if err != nil {
			return err
		}
		p := db.DomainLookedParams{ID: id, Noticed: notice(d, at), Locked: at.Locked, Lockable: at.Lockable, Proof: string(at.Proof), HolderEmail: at.HolderEmail, Now: s.now()}
		if !at.Ends.IsZero() {
			p.EndsAt = &at.Ends
		}
		if !at.ProofBy.IsZero() {
			p.ProofBy = &at.ProofBy
		}
		return q.DomainLooked(ctx, p)
	})
}

// isReady gives a domain to whoever ordered it: it is theirs here, their site gets it, and they
// have an email that says so.
func (s *Service) isReady(ctx context.Context, id uuid.UUID) (d db.Domain, err error) {
	err = s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if d, err = q.LockDomain(ctx, id); err != nil || d.ReadyAt != nil {
			return err
		}
		sub, err := q.GetSubscription(ctx, d.SubscriptionID)
		if err != nil {
			return err
		}
		now, leftOut, over := s.now(), "", sub.EndedAt != nil
		if s.cfg.Hosting != nil && !over {
			if err := s.cfg.Hosting.DomainRegistered(ctx, tx, q, d.CustomerID, d.Name, now); err != nil {
				return err
			}
			if d.ProjectID != nil && d.ZoneID == nil {
				if err := s.makeZone(ctx, tx, q, &d); err != nil && refusal(err) == "" {
					return err
				}
			}
			if d.SiteID != nil {
				if leftOut, err = s.cfg.Hosting.AddRegisteredDomain(ctx, tx, q, *d.SiteID, d.Name, now); err != nil {
					return err
				}
				if leftOut == "" && d.ZoneID != nil && d.Records != nil {
					if err := s.cfg.Hosting.SiteTakesOver(ctx, tx, q, *d.ZoneID, d.Records); err != nil {
						return err
					}
				}
			}
		}
		if err := q.DomainReady(ctx, db.DomainReadyParams{ID: id, LeftOut: leftOut, Now: now}); err != nil {
			return err
		}
		if d.Brought && d.EndsAt != nil && !over {
			ends := d.EndsAt.UTC()
			if err := q.BroughtYear(ctx, db.BroughtYearParams{ID: d.SubscriptionID, Last: ends.AddDate(0, 0, -1), Anchor: int16(ends.Day())}); err != nil { //nolint:gosec // a day of the month
				return err
			}
		}
		d.LeftOut = leftOut
		language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
		if err != nil {
			return err
		}
		subject, text := readyLetter(language, d, over, s.cfg.PublicURL)
		_, err = s.cfg.ToCustomer(ctx, tx, q, d.CustomerID, subject, text)
		return err
	})
	return d, err
}

// moveSite has a new WordPress move to the domain that was registered for it. Until then it is at
// the address that Innkeeper gave it, and nobody has to do anything if this does not work: the
// panel offers the same.
func (s *Service) moveSite(ctx context.Context, d db.Domain) error {
	over, waited := d.SiteID == nil || d.LeftOut != "" || s.cfg.Hosting == nil, s.now().Sub(*d.ReadyAt)
	if !over {
		var err error
		if over, err = s.cfg.Hosting.MoveToRegistered(ctx, *d.SiteID, d.Name); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.InfoContext(ctx, "a WordPress does not move to its new domain yet", "domain", d.ID, "problem", err)
		}
	}
	p := db.MoveToDomainAtParams{ID: d.ID}
	if !over && waited < moveFor {
		next := s.now().Add(moveLook)
		if waited >= moveSoon {
			next = s.now().Add(moveLater)
		}
		p.MoveAt = &next
	}
	return s.store.Queries().MoveToDomainAt(ctx, p)
}

// bringKey has the registry learn with which key the domain's DNS is signed. If the registrar does
// not take it, the DNS is not signed: nobody would look at the signatures. If it has to wait, the
// step says for how long.
func (s *Service) bringKey(ctx context.Context, d db.Domain, c registrar.Registrar, r db.Registrar) (step, error) {
	q := s.store.Queries()
	set := func(state string) error {
		return q.SetDomainKey(ctx, db.SetDomainKeyParams{ID: d.ID, KeyState: state})
	}
	if d.ZoneID == nil {
		return step{}, set(keyNone)
	}
	at, err := s.cfg.Hosting.ZoneNow(ctx, q, *d.ZoneID)
	switch {
	case err != nil:
		return step{}, err
	case at.Gone || at.Key == "":
		return step{}, set(keyNone) // somebody removed it, or turned that off
	case !at.Ready:
		// With a key at the registry that a name server does not have, nobody would find it.
		return step{next: askSoon, problem: at.Problem}, nil
	}
	key, err := keyOf(d.Name, at.Key)
	if err != nil {
		return step{}, err
	}
	err = c.SetKeys(ctx, d.Name, []registrar.Key{key})
	switch {
	case err == nil:
		return step{}, set(keyThere)
	case errors.Is(err, registrar.ErrCannot), errors.Is(err, registrar.ErrRefused):
		s.log.InfoContext(ctx, "a registrar did not take the key of a domain", "registrar", r.Kind, "problem", kindOf(err))
		return step{}, s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			if err := q.SetDomainKey(ctx, db.SetDomainKeyParams{ID: d.ID, KeyState: keyRefused}); err != nil {
				return err
			}
			return s.cfg.Hosting.UnsignRegistered(ctx, tx, q, *d.ZoneID, s.now())
		})
	}
	return said(r, err)
}

// keyOf is a key as registrars get it, made of the data of its DNSKEY record.
func keyOf(name, public string) (registrar.Key, error) {
	parts := strings.Fields(public)
	if len(parts) < 4 {
		return registrar.Key{}, errors.New("the key of a zone cannot be read")
	}
	var n [3]int
	for i := range n {
		var err error
		if n[i], err = strconv.Atoi(parts[i]); err != nil {
			return registrar.Key{}, fmt.Errorf("read the key of a zone: %w", err)
		}
	}
	ds, err := zone.SignerOf(name, public)
	if err != nil {
		return registrar.Key{}, err
	}
	return registrar.Key{Flags: n[0], Protocol: n[1], Algorithm: n[2], PublicKey: strings.Join(parts[3:], ""), Tag: int(ds.Tag), Digest: ds.Digest}, nil
}

// over is about a domain whose contract ended before anybody asked for it.
func (s *Service) over(ctx context.Context, d db.Domain) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, d.ID)
		if err != nil || d.State != stateOrdered && d.State != stateAsked {
			return err
		}
		return s.forgotten(ctx, tx, q, d)
	})
	return step{done: true}, err
}

// goesBack is about a domain that somebody ordered with their hosting, and that they cannot have.
func (s *Service) goesBack(ctx context.Context, d db.Domain) (step, error) {
	why := lostTaken
	if _, err := s.store.Queries().LivingDomain(ctx, d.Name); store.IsNotFound(err) {
		why = lostNoPlace
	} else if err != nil {
		return step{}, err
	}
	return s.lose(ctx, d.ID, why, nil)
}

// forgotten writes down that a domain is lost, and takes its DNS away.
func (s *Service) forgotten(ctx context.Context, tx pgx.Tx, q *db.Queries, d db.Domain) error {
	now := s.now()
	if err := q.DomainOver(ctx, db.DomainOverParams{ID: d.ID, State: stateLost, Now: now}); err != nil {
		return err
	}
	if d.ZoneID == nil || !d.MadeZone {
		return nil
	}
	return s.cfg.Hosting.DropRegisteredZone(ctx, tx, q, *d.ZoneID, now)
}

// lose ends the order of a domain that cannot be had. All money for it goes back, and the customer
// hears of it. by is who gave it up, or nil.
func (s *Service) lose(ctx context.Context, id uuid.UUID, why lostWhy, by *form.Caller) (step, error) {
	var back *uuid.UUID
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		back = nil
		// The customer first, as wherever something of theirs changes.
		seen, err := q.GetDomain(ctx, id)
		if err != nil {
			return err
		}
		if _, err := q.LockCustomer(ctx, seen.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		d, err := q.LockDomain(ctx, id)
		if err != nil || d.State != stateOrdered && d.State != stateAsked && d.State != stateBack {
			return err
		}
		if err := s.forgotten(ctx, tx, q, d); err != nil {
			return err
		}
		unmade, err := s.cfg.TakeBack(ctx, tx, q, d.CustomerID, d.SubscriptionID, func(language string) string { return lostReason(language, d) })
		if err != nil {
			return err
		}
		event := audit.Event{Action: audit.ActionDomainLost, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "why": why.String()}}
		if by != nil {
			event.ActorUserID, event.ActorIP = &by.User, &by.IP
		}
		if _, err := audit.Append(ctx, q, s.now(), event); err != nil || unmade == nil {
			return err
		}
		back = &unmade.ID
		language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
		if err != nil {
			return err
		}
		subject, text := lostLetter(language, d, why, unmade.Money, s.cfg.PublicURL)
		_, err = s.cfg.ToCustomer(ctx, tx, q, d.CustomerID, subject, text)
		return err
	})
	if err != nil || back == nil {
		return step{done: true}, err
	}
	return step{done: true}, s.cfg.SendBack(ctx, *back)
}
