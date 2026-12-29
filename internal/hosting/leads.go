// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"

	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Where a domain of a moved account leads, as the internet sees it (ADR-0064, decisions 6 and
// 14): to this server, to the old one, or to a third.

// Place is where something leads.
type Place string

// The places. Unknown is for a DNS that does not answer.
const (
	PlaceUnknown Place = ""
	PlaceHere    Place = "here"
	PlaceOld     Place = "old"
	PlaceElse    Place = "else"
	PlaceNone    Place = "none"
)

// Ends are what tells the two servers of a move apart.
type Ends struct {
	// Here are this server's addresses, and MailHost its mail server's name.
	Here     []netip.Addr
	MailHost string
	// Old and OldHosts are what the old server is known by.
	Old      []netip.Addr
	OldHosts []string
	// All says that the records of a domain are looked for although it has the old server's
	// name servers: whoever has it changes them there.
	All bool
}

func (e Ends) of(addresses []netip.Addr) Place {
	in := func(list []netip.Addr) bool {
		return slices.ContainsFunc(addresses, func(a netip.Addr) bool { return slices.Contains(list, a.Unmap()) })
	}
	switch {
	case len(addresses) == 0:
		return PlaceNone
	case in(e.Old): // some still get there
		return PlaceOld
	case in(e.Here):
		return PlaceHere
	}
	return PlaceElse
}

// Found is a record that a domain has at its name servers.
type Found struct {
	Name, Type string
	TTL        int64
	Data       []string
}

// DomainLook is where a domain leads.
type DomainLook struct {
	Name string
	// Servers says whose name servers it has, and NameServers names them.
	Servers     Place
	NameServers []string `json:",omitempty"`
	Web, Mail   Place
	// Found are its records, if its name servers are a third party's, and FoundAt is when
	// they were looked for: that takes some hundred questions, so it is not done each time.
	Found   []Found `json:",omitempty"`
	FoundAt time.Time
}

// findAgain is after how long the records of a domain are looked for again.
const findAgain = 12 * time.Hour

// LookAtDomain looks where a domain leads. hosts are names of sites in it, and mail says that it
// has mail here. before is what was found the last time, or empty to look at all of it anew.
func (s *Service) LookAtDomain(ctx context.Context, name string, hosts []string, mail bool, e Ends, before DomainLook) DomainLook {
	ctx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	out := DomainLook{Name: name}
	resolve := func(name string) ([]netip.Addr, error) {
		ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
		defer cancel()
		got, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", name)
		if absent(err) {
			return nil, nil
		}
		for i, a := range got {
			got[i] = a.Unmap()
		}
		return got, err
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		if got, err := resolve(name); err == nil {
			out.Web = e.of(got)
		}
	})
	if mail {
		wg.Go(func() { out.Mail = s.mailPlace(ctx, name, e, resolve) })
	}
	wg.Go(func() { out.Servers, out.NameServers = s.serversOf(ctx, name, e, resolve) })
	wg.Wait()
	if out.Servers != PlaceElse && (out.Servers != PlaceOld || !e.All) {
		return out
	}
	now := s.cfg.Now()
	if out.Found, out.FoundAt = before.Found, before.FoundAt; now.Sub(before.FoundAt) < findAgain {
		return out
	}
	if found, ok := s.foundAt(ctx, name, hosts); ok {
		out.Found, out.FoundAt = found, now
	}
	return out
}

// foundAt asks a domain's name servers for its records.
func (s *Service) foundAt(ctx context.Context, name string, hosts []string) ([]Found, bool) {
	select {
	case s.finds <- struct{}{}:
		defer func() { <-s.finds }()
	case <-ctx.Done():
		return nil, false
	}
	// A subdomain is found in its domain, and its records by their whole names.
	own, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		own = name
	}
	var names []string
	for _, h := range append([]string{name, "www." + name}, hosts...) {
		if rel, ok := zone.Relative(own, h); ok && !slices.Contains(names, rel) {
			names = append(names, rel)
		}
	}
	got, err := s.cfg.Domains.Find(ctx, own, names)
	if err != nil && len(got.Records) == 0 {
		return nil, false
	}
	var out []Found
	for _, r := range got.Records {
		f := Found{Name: zone.Full(own, r.Name), Type: r.Type, TTL: int64(r.TTL), Data: []string{r.Data}}
		if f.Name != name && !strings.HasSuffix(f.Name, "."+name) {
			continue
		}
		if r.Type == "MX" {
			f.Data = strings.Fields(r.Data)
		}
		out = append(out, f)
	}
	return out, true
}

// absent reports whether an error only says that there is no such name.
func absent(err error) bool {
	var no *net.DNSError
	return errors.As(err, &no) && no.IsNotFound
}

func (s *Service) mailPlace(ctx context.Context, name string, e Ends, resolve func(string) ([]netip.Addr, error)) Place {
	ctx, cancel := context.WithTimeout(ctx, 2*dnsTimeout)
	defer cancel()
	mx, err := s.cfg.MX.LookupMX(ctx, name)
	if err != nil && !absent(err) {
		return PlaceUnknown
	}
	if len(mx) == 0 {
		// Without a record, mail goes to where the domain itself leads.
		got, err := resolve(name)
		if err != nil {
			return PlaceUnknown
		}
		return e.of(got)
	}
	place := PlaceElse
	for _, r := range mx {
		host := strings.ToLower(strings.TrimSuffix(r.Host, "."))
		if slices.Contains(e.OldHosts, host) {
			return PlaceOld
		}
		at := PlaceHere
		if host != e.MailHost {
			got, err := resolve(host)
			if err != nil {
				continue
			}
			at = e.of(got)
		}
		switch at {
		case PlaceOld:
			return PlaceOld
		case PlaceHere:
			place = PlaceHere
		}
	}
	return place
}

// serversOf says whose name servers a domain has, as the registry says.
func (s *Service) serversOf(ctx context.Context, name string, e Ends, resolve func(string) ([]netip.Addr, error)) (Place, []string) {
	own, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		own = name
	}
	by, err := readOwnServers(ctx, s.store.Queries())
	if err != nil && !errors.Is(err, errNoNameServers) {
		return PlaceUnknown, nil
	}
	d, err := s.cfg.Domains.Delegation(ctx, own)
	if err != nil {
		return PlaceUnknown, nil
	}
	if len(d.Servers) == 0 {
		return PlaceNone, nil
	}
	place := PlaceElse
	for _, server := range d.Servers {
		if s.own(ctx, by, server) {
			if place != PlaceOld {
				place = PlaceHere
			}
			continue
		}
		if slices.Contains(e.OldHosts, server) {
			place = PlaceOld
			continue
		}
		if got, err := resolve(server); err == nil && e.of(got) == PlaceOld {
			place = PlaceOld
		}
	}
	return place, d.Servers
}

// NameServersOf are the names of the installation's name servers, as whoever has a project knows them;
// none if it has none.
func NameServersOf(ctx context.Context, q *db.Queries, project uuid.UUID) ([]string, error) {
	about, err := aboutServers(ctx, q)
	if err != nil || len(about.names) == 0 {
		return nil, err
	}
	brand, err := q.BrandOfProject(ctx, project)
	return about.forBrand(brand).all(), err
}

// MailKeys are the records with the keys that sign the mail of a project's domains, by the
// domain, and what an SPF record needs besides our address.
func MailKeys(ctx context.Context, q *db.Queries, project uuid.UUID) (keys map[string]zone.Record, senders []string, err error) {
	rows, err := q.MailDomainKeys(ctx, project)
	if err != nil {
		return nil, nil, err
	}
	keys = map[string]zone.Record{}
	for _, d := range rows {
		for _, r := range post.Records(d.Name, "x", nil, d.Selector, d.PublicKey, false, false) {
			if r.Purpose == post.DKIM {
				keys[d.Name] = zone.Record{Name: r.Name, Type: r.Type, Data: r.Data}
			}
		}
	}
	senders, err = relaySPF(ctx, q)
	return keys, senders, err
}
