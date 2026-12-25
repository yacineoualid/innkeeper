// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"hash/fnv"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/visit"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

const (
	// checkEvery is how many minutes lie between two checks of a site that
	// answers: each makes WordPress work for a moment.
	checkEvery = 5
	// maxChecks is how many sites are asked at once.
	maxChecks = 8
)

// siteChecks asks the node's own edge for the first page of each site, as a
// visitor would (ADR-0029, decision 6).
type siteChecks struct {
	objects func(kind string) []*agentv1.DesiredObject
	// certificates returns the hosts that the edge has one for.
	certificates func(ctx context.Context) ([]edgeapi.Certificate, error)
	// ask returns what is wrong with a host's first page, or empty.
	ask func(ctx context.Context, host string) (problem string, err error)

	mu   sync.Mutex
	busy bool
	// bad are the sites whose last check failed.
	bad map[string]bool
}

func newSiteChecks(objects func(kind string) []*agentv1.DesiredObject) *siteChecks {
	return &siteChecks{
		objects: objects, certificates: edgeapi.NewClient(edgeapi.DefaultSocket).Certificates,
		ask: func(ctx context.Context, host string) (string, error) { return visit.Site(ctx, visit.Address, host) },
		bad: map[string]bool{},
	}
}

// check asks the sites whose turn it is in this minute: every fifth minute,
// and each minute while one does not answer or its visitors get errors. It
// returns nothing while an earlier call still runs.
func (c *siteChecks) check(ctx context.Context, now time.Time, failing map[string]bool) []*agentv1.SiteCheck {
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return nil
	}
	c.busy = true
	due := c.due(now, failing)
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.busy = false
		c.mu.Unlock()
	}()
	if len(due) == 0 {
		return nil
	}
	certs, err := c.certificates(ctx)
	if err != nil {
		return nil
	}
	has := make(map[string]bool, len(certs))
	for _, cert := range certs {
		has[cert.Host] = true
	}

	var (
		wg   sync.WaitGroup
		out  []*agentv1.SiteCheck
		slot = make(chan struct{}, maxChecks)
	)
	for id, hosts := range due {
		// The main domain, or the preview while that has no certificate yet.
		host := ""
		for _, h := range hosts {
			if has[h] {
				host = h
				break
			}
		}
		if host == "" {
			continue
		}
		slot <- struct{}{}
		wg.Go(func() {
			defer func() { <-slot }()
			began := time.Now()
			problem, err := c.ask(ctx, host)
			if err != nil || ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			c.bad[id] = problem != ""
			out = append(out, &agentv1.SiteCheck{
				SiteId: id, At: timestamppb.New(now), Took: durationpb.New(time.Since(began)), Problem: problem,
			})
		})
	}
	wg.Wait()
	return out
}

// due returns the sites to ask now, by ID, with the hosts that serve them. The
// caller holds c.mu.
func (c *siteChecks) due(now time.Time, failing map[string]bool) map[string][]string {
	out, there := map[string][]string{}, map[string]bool{}
	held := heldAccounts(c.objects)
	for _, o := range c.objects(site.Kind) {
		s := o.GetSite()
		if o.GetDeleted() || s.GetUnwatched() || len(s.GetLockSha256()) > 0 || held[s.GetAccount()] {
			continue
		}
		id := o.GetId()
		there[id] = true
		h := fnv.New32a()
		_, _ = h.Write([]byte(id))
		if !c.bad[id] && !failing[id] && (now.Unix()/60+int64(h.Sum32()))%checkEvery != 0 {
			continue
		}
		for _, d := range s.GetDomains() {
			if d.GetRedirectTo() == "" {
				out[id] = append(out[id], d.GetName())
			}
		}
	}
	for id := range c.bad {
		if !there[id] {
			delete(c.bad, id)
		}
	}
	return out
}

// failing returns the sites of which half of the visitors or more got errors.
func failing(sites []*agentv1.SiteSample) map[string]bool {
	out := map[string]bool{}
	for _, s := range sites {
		if s.GetFailed() >= 5 && s.GetFailed() >= s.GetAnswered()+s.GetRedirected()+s.GetRefused() {
			out[s.GetSiteId()] = true
		}
	}
	return out
}
