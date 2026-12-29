// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/netip"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"

	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What the brands have to know of the domains here (ADR-0067, brands.Domains).

// MayBePanel refuses a name for a brand's panel that stands in somebody's way, or that others can
// have names below: a page there could have browsers ask for the panel's passkeys. The caller has
// locked the domains.
func (s *Service) MayBePanel(ctx context.Context, q *db.Queries, host string) error {
	invalid := func(text string) error { return connect.NewError(connect.CodeInvalidArgument, text) }
	if isPublicSuffix(host) {
		return invalid("anybody can have a name below " + host + ": enter one of a domain of yours, such as panel.example.net")
	}
	hosts, err := s.cfg.panelHosts(ctx, q)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		if h != host && (strings.HasSuffix(host, "."+h) || strings.HasSuffix(h, "."+host)) {
			return invalid("it is too close to " + h + ", another address of the panel: neither can be below the other")
		}
	}
	// The addresses that sites get below sslip.io have the site's name and the project's, with a hyphen
	// between.
	if first, rest, _ := strings.Cut(host, "."); strings.HasSuffix("."+rest, "."+site.PreviewZone) && strings.Contains(first, "-") {
		return invalid("names with a hyphen below " + site.PreviewZone + " are those of sites: choose one without a hyphen before the first dot")
	}
	n, err := q.GetNewSites(ctx)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	if d := n.Domain; d != "" && (host == d || strings.HasSuffix(host, "."+d) || strings.HasSuffix(d, "."+host)) {
		return invalid("names below " + d + " are made up for new sites: choose another")
	}
	if taken, err := q.HostTaken(ctx, host); err != nil {
		return err
	} else if taken {
		return connect.NewError(connect.CodeFailedPrecondition, host+" belongs to a site here")
	}
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: host, Above: []string{}})
	if err != nil {
		return err
	}
	for _, b := range beside {
		return connect.NewError(connect.CodeFailedPrecondition, "the project "+b.Project+" has "+b.Name+": choose a name that nobody has, with nothing below it")
	}
	return nil
}

// PanelAddresses are those of the server that serves the panel.
func (s *Service) PanelAddresses(ctx context.Context, q *db.Queries) ([]netip.Addr, error) {
	return publicAddresses(ctx, q)
}

// LookAtNames says to which of the name servers here each name has to lead, and whether it does: those
// that are to be the names of a brand.
func (s *Service) LookAtNames(ctx context.Context, q *db.Queries, names []string) ([]*hostingv1.NameServer, error) {
	about, err := aboutServers(ctx, q)
	if err != nil {
		return nil, err
	}
	if len(about.names) == 0 || len(about.servers) == 0 {
		return nil, errNoNameServers
	}
	brand := uuid.New() // of nobody yet
	about.of[brand] = names
	about = about.forBrand(brand)
	out := make([]*hostingv1.NameServer, len(names))
	var wg sync.WaitGroup
	for i, name := range about.names {
		m := &hostingv1.NameServer{Name: name}
		addresses, server := about.at(i)
		m.Addresses = addressTexts(addresses)
		if server != nil {
			m.NodeId, m.NodeName = server.id.String(), server.name
		}
		out[i] = m
		wg.Go(func() { s.lookAtName(ctx, m) })
	}
	wg.Wait()
	return out, nil
}
