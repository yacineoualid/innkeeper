// SPDX-License-Identifier: AGPL-3.0-only

package domains

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Where a domain leads, changed later (ADR-0053, decision 21), and how it leaves (decision 29).

const (
	// signedFor is about how long it takes until a signed domain can lead elsewhere: everybody has to
	// forget its key first, and Innkeeper looks once an hour whether they have.
	signedFor = 49 * time.Hour
	// saysLater is when a change took so long that somebody wants to hear that it is done.
	saysLater = time.Hour
	// Once somebody has the code to move a domain, Innkeeper looks whether it has left: often for
	// leavesSoon, and then less often until leavesLast. After that, it is one like the others.
	leavesSoon, leavesLater, leavesLast = 10 * 24 * time.Hour, 6 * time.Hour, 60 * 24 * time.Hour
)

// lead has a domain lead where its owners want it.
func (s *Service) lead(ctx context.Context, d db.Domain, c registrar.Registrar, r db.Registrar) (step, error) {
	servers := d.LeadServers
	if d.LeadProjectID != nil {
		ready, wait, err := s.leadZone(ctx, &d)
		if why := refusal(err); why != "" {
			return s.staysThere(ctx, d, why)
		}
		if err != nil || !ready {
			return wait, err
		}
		if servers, err = s.cfg.Hosting.NameServers(ctx, s.store.Queries(), d.CustomerID); err != nil {
			return step{}, err
		} else if len(servers) == 0 {
			return s.staysThere(ctx, d, "there are no name servers here any more")
		}
	} else if gone, wait, err := s.takeKey(ctx, &d, c, r); err != nil || !gone {
		return wait, err
	}
	switch err := c.SetNameServers(ctx, d.Name, servers); {
	case err == nil:
		return s.leadsThere(ctx, d)
	case errors.Is(err, registrar.ErrRefused), errors.Is(err, registrar.ErrCannot):
		return s.staysThere(ctx, d, because(err))
	default:
		return said(r, err)
	}
}

// leadZone makes the DNS of a domain in the project to which it is to lead, signed, and waits for the
// name servers to have it.
func (s *Service) leadZone(ctx context.Context, d *db.Domain) (ready bool, wait step, err error) {
	q := s.store.Queries()
	if d.ZoneID != nil {
		if at, err := s.cfg.Hosting.ZoneNow(ctx, q, *d.ZoneID); err != nil {
			return false, step{}, err
		} else if at.Gone {
			d.ZoneID = nil
		}
	}
	if d.ZoneID == nil || d.KeyState != keyDue {
		err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			id, made, err := s.cfg.Hosting.RegisteredZone(ctx, tx, q, *d.LeadProjectID, d.Name, nil, s.now())
			if err != nil {
				return err
			}
			if id == nil {
				return errNotTheirZone
			}
			d.ZoneID, d.MadeZone, d.KeyState = id, made || d.MadeZone, keyDue
			return q.DomainHasZone(ctx, db.DomainHasZoneParams{ID: d.ID, ZoneID: id, Made: d.MadeZone, KeyState: keyDue})
		})
		if err != nil {
			return false, step{}, err
		}
	}
	at, err := s.cfg.Hosting.ZoneNow(ctx, q, *d.ZoneID)
	if err != nil || at.Ready || s.now().Sub(*d.LeadSince) >= zoneFor {
		return err == nil, step{}, err
	}
	return false, step{next: zoneLook, problem: at.Problem}, nil
}

// takeKey takes the key of a domain from the registry, and waits until nobody believes any more that
// its DNS is signed: until then, no name server elsewhere could answer for it. gone says that it is so.
func (s *Service) takeKey(ctx context.Context, d *db.Domain, c registrar.Registrar, r db.Registrar) (gone bool, wait step, err error) {
	q := s.store.Queries()
	if d.KeyState == keyDue || d.KeyState == keyThere {
		if err := c.SetKeys(ctx, d.Name, nil); err != nil && (d.KeyState == keyThere || !errors.Is(err, registrar.ErrCannot)) {
			wait, err := said(r, err)
			return false, wait, err
		}
		if err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
			if d.ZoneID != nil {
				if err := s.cfg.Hosting.LeaveSigning(ctx, tx, q, *d.ZoneID, s.now()); err != nil {
					return err
				}
			}
			return q.SetDomainKey(ctx, db.SetDomainKeyParams{ID: d.ID, KeyState: keyLeaving})
		}); err != nil {
			return false, step{}, err
		}
		d.KeyState = keyLeaving
	}
	if d.KeyState == keyLeaving && d.ZoneID != nil {
		at, err := s.cfg.Hosting.ZoneNow(ctx, q, *d.ZoneID)
		if err != nil {
			return false, step{}, err
		}
		if !at.Gone && at.Signed {
			return false, step{next: askRarely}, nil
		}
	}
	return true, step{}, nil
}

// leadsThere writes down that the registry has the new name servers.
func (s *Service) leadsThere(ctx context.Context, was db.Domain) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.LeadSince == nil || !d.LeadSince.Equal(*was.LeadSince) {
			return err // they want something else by now, and its turn comes
		}
		to, now := wantedTarget(d), s.now()
		if err := q.DomainLeads(ctx, db.DomainLeadsParams{ID: d.ID, ProjectID: d.LeadProjectID, Servers: d.LeadServers, Now: now}); err != nil {
			return err
		}
		name, err := s.targetName(ctx, q, to)
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainLeads, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "to": name}}); err != nil {
			return err
		}
		if now.Sub(*d.LeadSince) < saysLater {
			return nil // they are still looking at the page
		}
		return s.tellOwners(ctx, tx, q, d, func(w words) (string, []string) { return w.leads(d.Name, w.place(to, name)) })
	})
	s.Wake()
	return step{done: true}, err
}

// staysThere is about a change of where a domain leads that cannot be made. It leads where it did,
// and if its key was taken from the registry for that, it goes back there.
func (s *Service) staysThere(ctx context.Context, was db.Domain, why string) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, err := q.LockDomain(ctx, was.ID)
		if err != nil || d.LeadSince == nil || !d.LeadSince.Equal(*was.LeadSince) {
			return err
		}
		now := s.now()
		if err := q.DomainLeads(ctx, db.DomainLeadsParams{ID: d.ID, ProjectID: d.ProjectID, Servers: d.NameServers, Now: now}); err != nil {
			return err
		}
		if d.ProjectID != nil && d.LeadProjectID == nil && s.cfg.Hosting != nil {
			id, made, err := s.cfg.Hosting.RegisteredZone(ctx, tx, q, *d.ProjectID, d.Name, nil, now)
			if err != nil && refusal(err) == "" {
				return err
			}
			if err == nil && id != nil {
				if err := q.DomainHasZone(ctx, db.DomainHasZoneParams{ID: d.ID, ZoneID: id, Made: made || d.MadeZone, KeyState: keyDue}); err != nil {
					return err
				}
			}
		}
		why := strings.TrimSuffix(cut(why), ".")
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainStays, TargetType: "domain", TargetID: d.ID.String(), Details: map[string]string{"domain": d.Name, "why": why}}); err != nil {
			return err
		}
		return s.tellOwners(ctx, tx, q, d, func(w words) (string, []string) { return w.stays(d.Name, why) })
	})
	s.Wake()
	return step{done: true}, err
}

// keyFits compares what the registry has of a domain's key with what its DNS is now, as somebody can
// sign it, turn that off, or remove it. It returns a step only if a registrar keeps it from going on.
func (s *Service) keyFits(ctx context.Context, d *db.Domain, c registrar.Registrar, r db.Registrar) (step, error) {
	if d.KeyState == keyDue || d.KeyState == keyRefused || d.ProjectID == nil {
		return step{}, nil
	}
	at, there := false, d.KeyState == keyThere
	if d.ZoneID != nil {
		now, err := s.cfg.Hosting.ZoneNow(ctx, s.store.Queries(), *d.ZoneID)
		if err != nil {
			return step{}, err
		}
		at = !now.Gone && now.Key != ""
	}
	state := keyDue
	switch {
	case at == there && d.KeyState != keyLeaving:
		return step{}, nil
	case !at:
		if there {
			if err := c.SetKeys(ctx, d.Name, nil); err != nil {
				return said(r, err)
			}
		}
		state = keyNone
	}
	d.KeyState = state
	return step{}, s.store.Queries().SetDomainKey(ctx, db.SetDomainKeyParams{ID: d.ID, KeyState: state})
}

// leaves says when to look again whether a domain has left whose owners have the code for that.
func (s *Service) leaves(d db.Domain) step {
	if d.CodeReadAt == nil {
		return step{}
	}
	switch since := s.now().Sub(*d.CodeReadAt); {
	case since < leavesSoon:
		return step{next: askRarely}
	case since < leavesLast:
		return step{next: leavesLater}
	}
	return step{}
}

// left ends what a customer has of a domain that is with another registrar now.
func (s *Service) left(ctx context.Context, id uuid.UUID) (step, error) {
	err := s.tx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		seen, err := q.GetDomain(ctx, id)
		if err != nil {
			return err
		}
		if _, err := q.LockCustomer(ctx, seen.CustomerID); err != nil && !store.IsNotFound(err) {
			return err
		}
		d, err := q.LockDomain(ctx, id)
		if err != nil || d.State != stateActive {
			return err
		}
		now := s.now()
		if err := q.DomainLeft(ctx, db.DomainLeftParams{ID: id, Now: now}); err != nil {
			return err
		}
		if err := s.cfg.EndContract(ctx, tx, q, d.CustomerID, d.SubscriptionID, s.lastYear(d), func(language string) string { return wordsIn(language).movedAway(d.Name) }); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{Action: audit.ActionDomainLeft, TargetType: "domain", TargetID: id.String(), Details: map[string]string{"domain": d.Name}}); err != nil {
			return err
		}
		return s.tellOwners(ctx, tx, q, d, func(w words) (string, []string) { return w.gone(d.Name, d.ProjectID != nil) })
	})
	return step{done: true}, err
}

// lastYear is a day in the last year for which a domain is registered, whether that has begun or not.
func (s *Service) lastYear(d db.Domain) time.Time {
	now := s.now()
	if d.EndsAt == nil || d.EndsAt.Add(-aYearOn).Before(now) {
		return now
	}
	return d.EndsAt.Add(-aYearOn)
}

// target is where a domain leads: to a project, or to name servers.
type target struct {
	project *uuid.UUID
	servers []string
}

func wantedTarget(d db.Domain) target  { return target{d.LeadProjectID, d.LeadServers} }
func presentTarget(d db.Domain) target { return target{d.ProjectID, d.NameServers} }

func (t target) is(o target) bool {
	if t.project == nil || o.project == nil {
		return t.project == o.project && slices.Equal(slices.Sorted(slices.Values(t.servers)), slices.Sorted(slices.Values(o.servers)))
	}
	return *t.project == *o.project
}

// targetName is what people call it: the name of the project, or the name servers.
func (s *Service) targetName(ctx context.Context, q *db.Queries, t target) (string, error) {
	if t.project == nil {
		return strings.Join(t.servers, ", "), nil
	}
	a, err := q.GetHostingAccount(ctx, *t.project)
	return a.Name, err
}

// tellOwners writes to all owners of a domain. say returns the subject, and the paragraphs.
func (s *Service) tellOwners(ctx context.Context, tx pgx.Tx, q *db.Queries, d db.Domain, say func(w words) (string, []string)) error {
	if s.cfg.ToCustomer == nil {
		return nil
	}
	language, err := s.cfg.LanguageOf(ctx, q, d.CustomerID)
	if err != nil {
		return err
	}
	w := wordsIn(language)
	subject, all := say(w)
	_, err = s.cfg.ToCustomer(ctx, tx, q, d.CustomerID, subject, paragraphs(append(all, w.look(s.cfg.PublicURL))...))
	return err
}
