// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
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
	// sureAfter is how many good answers in a row it takes for a site to be
	// asked that seldom: as many as end an alert.
	sureAfter = 2
	// maxAtStart is how many sites more are asked in each of the first minutes,
	// when nothing is known of any: the agent may have been started anew while
	// people wait to hear that a site works again.
	maxAtStart = 30
	// maxChecks is how many sites are asked at once.
	maxChecks = 8
	// faceEvery is how often it is read how a site can be shown small, and faceAgain how long after it did not work.
	faceEvery, faceAgain = 24 * time.Hour, time.Hour
	// maxFaces is how many sites are read in a minute: when the agent starts, it knows nothing of any.
	maxFaces = 20
)

// siteChecks asks the node's own edge for the first page of each site, as a
// visitor would (ADR-0029, decision 6).
type siteChecks struct {
	objects func(kind string) []*agentv1.DesiredObject
	// certificates returns the hosts that the edge has one for.
	certificates func(ctx context.Context) ([]edgeapi.Certificate, error)
	// ask returns what is wrong with a host's first page, or empty.
	ask func(ctx context.Context, host string) (problem string, err error)
	// look reads how a host can be shown small. It follows its first page to the site's own hosts alone.
	look func(ctx context.Context, host string, own func(string) bool) (*visit.Face, error)
	// wordpress reports whether WordPress is in a site's folder.
	wordpress func(root string) bool

	mu   sync.Mutex
	busy bool
	// good is how many of the last answers of a site were good, in a row. It
	// has only sites that answered since the agent started.
	good map[string]int
	// looked is when a site was read, and in which generation of its settings.
	looked map[string]looked
	// began is when the first sites were asked.
	began time.Time
}

func newSiteChecks(objects func(kind string) []*agentv1.DesiredObject) *siteChecks {
	return &siteChecks{
		objects: objects, certificates: edgeapi.NewClient(edgeapi.DefaultSocket).Certificates,
		ask: func(ctx context.Context, host string) (string, error) { return visit.Site(ctx, visit.Address, host) },
		look: func(ctx context.Context, host string, own func(string) bool) (*visit.Face, error) {
			return visit.Look(ctx, visit.Address, host, own)
		},
		wordpress: func(root string) bool {
			_, err := os.Lstat(filepath.Join(root, "wp-includes", "version.php"))
			return err == nil
		},
		good: map[string]int{}, looked: map[string]looked{},
	}
}

// looked is when a site was last read, as it was then set up, and by which host.
type looked struct {
	next       time.Time
	generation int64
	host       string
}

// reads reports whether it is time to read how a site can be shown small, and notes that it is done. The caller holds
// c.mu.
func (c *siteChecks) reads(id, host string, generation int64, now time.Time) bool {
	l, ok := c.looked[id]
	if ok && l.generation == generation && l.host == host && now.Before(l.next) {
		return false
	}
	c.looked[id] = looked{next: now.Add(faceEvery), generation: generation, host: host}
	return true
}

// face reads how a site can be shown small. If that does not work, it is tried again in an hour.
func (c *siteChecks) face(ctx context.Context, id, host string, is siteNow, now time.Time) *agentv1.SiteFace {
	f, err := c.look(ctx, host, func(h string) bool { return slices.Contains(is.hosts, h) })
	if err != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		l := c.looked[id]
		l.next = now.Add(faceAgain)
		c.looked[id] = l
		return nil
	}
	return &agentv1.SiteFace{Page: f.Page, Framed: f.Framed, Image: f.Image, Icon: f.Icon, Color: f.Color, Wordpress: is.root != "" && c.wordpress(is.root)}
}

// check asks the sites whose turn it is in this minute: every fifth minute, and
// each minute from when one does not answer until it has twice, or while its
// visitors get errors. It returns nothing while an earlier call still runs.
func (c *siteChecks) check(ctx context.Context, now time.Time, failing map[string]bool) []*agentv1.SiteCheck {
	c.mu.Lock()
	if c.busy {
		c.mu.Unlock()
		return nil
	}
	c.busy = true
	if c.began.IsZero() {
		c.began = now
	}
	due, early := c.due(now, failing)
	specs := map[string]siteNow{}
	for id := range due {
		specs[id] = siteNow{}
	}
	for _, o := range c.objects(site.Kind) {
		if _, ok := specs[o.GetId()]; ok {
			specs[o.GetId()] = nowOf(o)
		}
	}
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
	has := edgeapi.HaveCertificate(certs)

	var (
		wg    sync.WaitGroup
		out   []*agentv1.SiteCheck
		slot  = make(chan struct{}, maxChecks)
		more  = 0
		looks = 0
	)
	for id, hosts := range due {
		// The main domain, or the preview while that has no certificate yet.
		host := ""
		for _, h := range hosts {
			if has(h) {
				host = h
				break
			}
		}
		if host == "" {
			continue
		}
		if early[id] {
			if more == maxAtStart {
				continue
			}
			more++
		}
		slot <- struct{}{}
		wg.Go(func() {
			defer func() { <-slot }()
			began := time.Now()
			problem, err := c.ask(ctx, host)
			if err != nil || ctx.Err() != nil {
				return
			}
			got := &agentv1.SiteCheck{SiteId: id, At: timestamppb.New(now), Took: durationpb.New(time.Since(began)), Problem: problem}
			c.mu.Lock()
			read := false
			if problem == "" {
				c.good[id]++
				if looks < maxFaces {
					read = c.reads(id, host, specs[id].generation, now)
				}
				if read {
					looks++
				}
			} else {
				c.good[id] = 0
			}
			c.mu.Unlock()
			if read {
				got.Face = c.face(ctx, id, host, specs[id], now)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			out = append(out, got)
		})
	}
	wg.Wait()
	return out
}

// due returns the sites to ask now, by ID, with the hosts that serve them; early
// are those whose turn it is not, but of which nothing is known yet. The caller
// holds c.mu.
func (c *siteChecks) due(now time.Time, failing map[string]bool) (out map[string][]string, early map[string]bool) {
	out, early = map[string][]string{}, map[string]bool{}
	there, starting := map[string]bool{}, now.Sub(c.began) < checkEvery*time.Minute
	held := restingAccounts(c.objects)
	for _, o := range c.objects(site.Kind) {
		s := o.GetSite()
		if o.GetDeleted() || s.GetUnwatched() || len(s.GetLockSha256()) > 0 || held[s.GetAccount()] {
			continue
		}
		id := o.GetId()
		there[id] = true
		h := fnv.New32a()
		_, _ = h.Write([]byte(id))
		if n, known := c.good[id]; (!known || n >= sureAfter) && !failing[id] && (now.Unix()/60+int64(h.Sum32()))%checkEvery != 0 {
			if known || !starting {
				continue
			}
			early[id] = true
		}
		for _, d := range s.GetDomains() {
			if _, below := site.AllBelow(d.GetName()); !below && d.GetRedirectTo() == "" {
				out[id] = append(out[id], d.GetName())
			}
		}
	}
	for id := range c.good {
		if !there[id] {
			delete(c.good, id)
			delete(c.looked, id)
		}
	}
	return out, early
}

// siteNow is a site as it is set up now: in which generation, and at which hosts.
type siteNow struct {
	generation int64
	hosts      []string
	// root is the folder of a PHP site.
	root string
}

func nowOf(o *agentv1.DesiredObject) siteNow {
	out := siteNow{generation: o.GetGeneration()}
	if s := o.GetSite(); s.GetPhp() != nil {
		out.root = s.GetDocumentRoot()
	}
	for _, d := range o.GetSite().GetDomains() {
		if _, below := site.AllBelow(d.GetName()); !below && d.GetRedirectTo() == "" {
			out.hosts = append(out.hosts, d.GetName())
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
