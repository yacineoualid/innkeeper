// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// newFrom and newUntil are between which ages a site is one whose domain should lead here by now, and
	// may not: before that, somebody is about to do it, and after that they know.
	newFrom, newUntil = time.Hour, 30 * 24 * time.Hour
	// ledFor is how long what the DNS said is believed.
	ledFor = 5 * time.Minute
	// ledWithin is how long somebody waits for the DNS. What it does not say in time is not told.
	ledWithin = 2 * time.Second
)

// Elsewhere is the domain of a new site that does not lead here, as the internet sees it.
type Elsewhere struct {
	Project uuid.UUID
	// Site is the site's name, and Name the domain.
	Site, Name string
	Since      time.Time
	// To are the addresses to which it leads; none if it has none.
	To []string
}

// ledTo is what the DNS said of a name. known is false if it did not answer.
type ledTo struct {
	at          time.Time
	known, here bool
	to          []string
}

type ledNames struct {
	mu    sync.Mutex
	names map[string]ledTo
}

// LeadElsewhere returns the main domains of new sites in some projects that do not lead here. A site has a
// certificate once visitors get here by its name, so the DNS is asked only about those without one.
func (s *Service) LeadElsewhere(ctx context.Context, projects []uuid.UUID) ([]Elsewhere, error) {
	q, now := s.store.Queries(), s.cfg.Now()
	rows, err := q.NewSitesWithoutCertificate(ctx, db.NewSitesWithoutCertificateParams{Projects: projects, Since: now.Add(-newUntil), Before: now.Add(-newFrom)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	certificates, err := edgeCertificates(ctx, q)
	if err != nil {
		return nil, err
	}
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	want := map[netip.Addr]bool{}
	for _, a := range []string{ipv4, ipv6} {
		if ip, err := netip.ParseAddr(a); err == nil {
			want[ip.Unmap()] = true
		}
	}
	if len(want) == 0 {
		return nil, nil // nobody could say where it should lead
	}
	ctx, cancel := context.WithTimeout(ctx, ledWithin)
	defer cancel()
	found := make([]ledTo, len(rows))
	var wg sync.WaitGroup
	for i, r := range rows {
		has := certificates[r.NodeID]
		if _, below := site.AllBelow(r.Name); below || has[r.Name] != nil || has[edgeapi.Above(r.Name)] != nil {
			continue
		}
		wg.Go(func() { found[i] = s.leadsTo(ctx, r.Name, want, now) })
	}
	wg.Wait()
	var out []Elsewhere
	for i, r := range rows {
		if found[i].known && !found[i].here {
			out = append(out, Elsewhere{Project: r.AccountID, Site: r.Site, Name: r.Name, Since: r.CreatedAt, To: found[i].to})
		}
	}
	return out, nil
}

// leadsTo asks the DNS for a name, unless it did so a moment ago.
func (s *Service) leadsTo(ctx context.Context, name string, want map[netip.Addr]bool, now time.Time) ledTo {
	s.led.mu.Lock()
	l, ok := s.led.names[name]
	s.led.mu.Unlock()
	if ok && now.Sub(l.at) < ledFor {
		return l
	}
	c := siteHandler{s}.checkDomain(ctx, name, want)
	l = ledTo{at: now, known: !strings.HasPrefix(c.GetProblem(), lookupFailed), here: c.GetPointsHere(), to: c.GetAddresses()}
	s.led.mu.Lock()
	defer s.led.mu.Unlock()
	for n, old := range s.led.names {
		if now.Sub(old.at) >= ledFor {
			delete(s.led.names, n)
		}
	}
	if s.led.names == nil {
		s.led.names = map[string]ledTo{}
	}
	if l.known {
		s.led.names[name] = l
	}
	return l
}
