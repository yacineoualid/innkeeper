// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whoever brought their site changes their DNS themselves, wherever that is. They read what is
// and what it has to be (ADR-0066, decision 6), as others do in a letter after a switch.

const (
	// seenFor is for how long an answer of the DNS is shown again, and seenAtLeast that for
	// somebody who has just changed something.
	seenFor, seenAtLeast = 10 * time.Minute, time.Minute
	maxSeen              = 1000
)

// seenDomains are the last answers, by their moves. Nothing is lost with them.
type seenDomains struct {
	mu   sync.Mutex
	last map[uuid.UUID]*movesv1.ListBroughtDomainsResponse
}

func (s *seenDomains) get(id uuid.UUID, since time.Time) *movesv1.ListBroughtDomainsResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.last[id]; got != nil && got.GetLookedAt().AsTime().After(since) {
		return got
	}
	return nil
}

func (s *seenDomains) put(id uuid.UUID, got *movesv1.ListBroughtDomainsResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil || len(s.last) >= maxSeen {
		s.last = map[uuid.UUID]*movesv1.ListBroughtDomainsResponse{}
	}
	s.last[id] = got
}

// ListBroughtDomains implements movesv1connect.BringServiceHandler.
func (s bringing) ListBroughtDomains(ctx context.Context, req *movesv1.ListBroughtDomainsRequest) (*movesv1.ListBroughtDomainsResponse, error) {
	c, err := s.caller(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	q := s.store.Queries()
	_, m, err := brought(ctx, q, c.project)
	if err == nil && (m == nil || m.AccountID == nil || m.GivingUp) {
		err = errNoBrought
	}
	if err != nil {
		return nil, s.fail(ctx, "read what a customer brought", err)
	}
	lately := seenFor
	if req.GetAgain() {
		lately = seenAtLeast
	}
	if got := s.seen.get(m.ID, c.now.Add(-lately)); got != nil {
		return got, nil
	}
	out, err := s.broughtDomains(ctx, q, *m)
	if err != nil {
		return nil, s.fail(ctx, "look where the domains lead that a customer brought", err)
	}
	s.seen.put(m.ID, out)
	return out, nil
}

func (s bringing) broughtDomains(ctx context.Context, q *db.Queries, m db.Move) (*movesv1.ListBroughtDomainsResponse, error) {
	f, err := s.facts(ctx, q, m)
	if err != nil {
		return nil, err
	}
	// Those that somebody registered, and that the project has.
	names := slices.DeleteFunc(f.domains(), func(d string) bool { return !slices.Contains(f.hosts, d) && !slices.Contains(f.mail, d) })
	old := oldserver.Names{}
	old.Addresses, old.Hosts = s.cfg.Projects.OldEnds(ctx, m.NodeID, names)
	looks, err := s.lookAtAll(ctx, f, names, hosting.Ends{MailHost: f.mailHost, Old: old.Addresses, OldHosts: old.Hosts, All: true}, nil)
	if err != nil {
		return nil, err
	}
	out := &movesv1.ListBroughtDomainsResponse{LookedAt: timestamppb.New(s.cfg.Now())}
	if out.OurNameServers, err = hosting.NameServersOf(ctx, q, *m.AccountID); err != nil {
		return nil, err
	}
	var zones []string
	if len(out.GetOurNameServers()) > 0 {
		if zones, err = q.ZonesHere(ctx, db.ZonesHereParams{AccountID: *m.AccountID, Names: names}); err != nil {
			return nil, err
		}
	}
	z := zoned{Names: old}
	for _, d := range looks {
		one := &movesv1.BroughtDomain{
			Name: d.Name, Web: places[d.Web], HasMail: slices.Contains(f.mail, d.Name), Mail: places[d.Mail], Servers: places[d.Servers], NameServers: d.NameServers, ZoneHere: slices.Contains(zones, d.Name),
		}
		if d.Servers != hosting.PlaceHere {
			for _, c := range changesIn(f, z, d) {
				r := &movesv1.BroughtRecord{}
				if c.Before != nil {
					r.Type, r.Name, r.Before = c.Before.Type, c.Before.Name, dataOf(c.Before)
				}
				if c.After != nil {
					r.Type, r.Name, r.After = c.After.Type, c.After.Name, dataOf(c.After)
				}
				one.Records = append(one.Records, r)
			}
		}
		out.Domains = append(out.Domains, one)
	}
	return out, nil
}
