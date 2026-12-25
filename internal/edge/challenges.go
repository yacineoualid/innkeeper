// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/certmagic"
	"github.com/libdns/libdns"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

func init() {
	caddy.RegisterModule(new(Records))
}

// challenges are the DNS records that prove to the certificate authority that a
// domain is the server's, for certificates of all names below it, for as long
// as the authority wants to see them (ADR-0036, decision 9).
type challenges struct {
	mu   sync.Mutex
	want []edgeapi.Challenge
}

func (c *challenges) add(w edgeapi.Challenge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.want, w) {
		c.want = append(c.want, w)
	}
}

func (c *challenges) remove(w edgeapi.Challenge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.want = slices.DeleteFunc(c.want, func(o edgeapi.Challenge) bool { return o == w })
}

func (c *challenges) list() []edgeapi.Challenge {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := slices.Clone(c.want)
	slices.SortFunc(out, func(a, b edgeapi.Challenge) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Value, b.Value))
	})
	return out
}

// Records is Caddy's DNS provider for the edge. It writes to no name server
// itself: it says which records are wanted, the agent takes that to the control
// plane, and this one puts them into the zone of all name servers. Caddy waits
// until every one of them shows the record before it asks the authority to look.
type Records struct {
	app *App
}

// CaddyModule returns the Caddy module information.
func (Records) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{ID: "dns.providers.innkeeper", New: func() caddy.Module { return new(Records) }}
}

// Provision finds the app.
func (p *Records) Provision(ctx caddy.Context) error {
	var err error
	p.app, err = app(ctx)
	return err
}

func challengeOf(zone string, rec libdns.Record) edgeapi.Challenge {
	rr := rec.RR()
	return edgeapi.Challenge{Name: normalise(libdns.AbsoluteName(rr.Name, zone)), Value: rr.Data}
}

// AppendRecords implements libdns.RecordAppender.
func (p *Records) AppendRecords(_ context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	for _, r := range recs {
		p.app.sh.challenges.add(challengeOf(zone, r))
	}
	return recs, nil
}

// DeleteRecords implements libdns.RecordDeleter.
func (p *Records) DeleteRecords(_ context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	for _, r := range recs {
		p.app.sh.challenges.remove(challengeOf(zone, r))
	}
	return recs, nil
}

// Interface guards.
var (
	_ caddy.Provisioner     = (*Records)(nil)
	_ certmagic.DNSProvider = (*Records)(nil)
)
