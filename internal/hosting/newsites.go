// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventNewSitesChanged is published when the domain for new sites leads here from now on, or
// does not any more.
const EventNewSitesChanged = "hosting.new_sites_changed"

const (
	// newSitesLookEvery is how often Innkeeper looks where the domain for new sites leads.
	newSitesLookEvery = 10 * time.Minute
	// maxNewSitesDomain leaves room for a made-up name before it.
	maxNewSitesDomain = 200
)

// siteAddressHandler serves innkeeper.hosting.v1.SiteAddressService.
type siteAddressHandler struct{ s *Service }

var _ hostingv1connect.SiteAddressServiceHandler = siteAddressHandler{}

// GetNewSiteDomain implements the SiteAddressService.
func (h siteAddressHandler) GetNewSiteDomain(ctx context.Context, _ *hostingv1.GetNewSiteDomainRequest) (*hostingv1.GetNewSiteDomainResponse, error) {
	m, err := h.read(ctx)
	return &hostingv1.GetNewSiteDomainResponse{Domain: m}, err
}

// LookAtNewSiteDomain implements the SiteAddressService.
func (h siteAddressHandler) LookAtNewSiteDomain(ctx context.Context, _ *hostingv1.LookAtNewSiteDomainRequest) (*hostingv1.LookAtNewSiteDomainResponse, error) {
	if err := h.s.lookAtNewSites(ctx); err != nil {
		return nil, h.s.fail(ctx, "look where the domain for new sites leads", err)
	}
	m, err := h.read(ctx)
	return &hostingv1.LookAtNewSiteDomainResponse{Domain: m}, err
}

// SetNewSiteDomain implements the SiteAddressService.
func (h siteAddressHandler) SetNewSiteDomain(ctx context.Context, req *hostingv1.SetNewSiteDomainRequest) (*hostingv1.SetNewSiteDomainResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	domain := ""
	if strings.TrimSpace(req.GetDomain()) != "" {
		var err error
		if domain, err = h.s.checkNewSites(strings.TrimPrefix(strings.TrimSpace(req.GetDomain()), "*.")); err != nil {
			return nil, err
		}
	}
	ip, now := auth.PeerAddr(ctx), h.s.cfg.Now()
	err := h.s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockDomains(ctx); err != nil {
			return err
		}
		old, err := q.GetNewSites(ctx)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if old.Domain == domain {
			return nil
		}
		if domain == "" {
			_, err = q.DeleteNewSites(ctx)
		} else {
			if err := nobodyElseHas(ctx, q, domain); err != nil {
				return err
			}
			err = q.SetNewSites(ctx, db.SetNewSitesParams{Domain: domain, Now: now})
		}
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionNewSiteDomain, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "installation",
			Details: map[string]string{"domain": domain, "was": old.Domain},
		}); err != nil {
			return err
		}
		return h.s.events.Publish(ctx, tx, jobs.Event{Type: EventNewSitesChanged})
	})
	if err != nil {
		return nil, h.s.fail(ctx, "change the domain for new sites", err)
	}
	if err := h.s.lookAtNewSites(ctx); err != nil {
		return nil, h.s.fail(ctx, "look where the domain for new sites leads", err)
	}
	m, err := h.read(ctx)
	return &hostingv1.SetNewSiteDomainResponse{Domain: m}, err
}

// checkNewSites checks a domain below which new sites are to be.
func (s *Service) checkNewSites(name string) (string, error) {
	invalid := func(text string) error { return connect.NewError(connect.CodeInvalidArgument, text) }
	d, err := site.CleanDomain(name)
	switch {
	case err != nil:
		return "", invalid(err.Error())
	case len(d) > maxNewSitesDomain:
		return "", invalid("this domain is too long: a name has to fit before it")
	case isPublicSuffix(d):
		return "", invalid("anybody can have a name below " + d + ": enter a domain of yours, such as sites.example.com")
	case s.cfg.panels(d):
		return "", invalid("a page below " + s.cfg.PanelHost + " could have browsers ask for the panel's passkeys: choose another domain")
	case strings.HasSuffix(s.cfg.PanelHost, "."+d):
		return "", invalid("your panel has a name below " + d + ": choose another domain, best one that is used for nothing else")
	}
	return d, nil
}

// nobodyElseHas refuses a domain of which a customer has a part: names below it would be
// theirs. What the host has itself is their own to mix.
func nobodyElseHas(ctx context.Context, q *db.Queries, domain string) error {
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: domain, Above: namesAbove(domain)})
	if err != nil {
		return err
	}
	for _, b := range beside {
		if b.CustomerID == nil {
			if b.Above {
				return nil // those further up let the host in
			}
			continue
		}
		return connect.NewError(connect.CodeFailedPrecondition, "the customer "+stringOf(b.Customer)+" has "+b.Name+" here: choose another domain")
	}
	return nil
}

// keptForNewSites refuses a name below the domain for new sites, or one that Innkeeper made up
// for a site before. Customers cannot have the domain itself either, nor one above it.
func keptForNewSites(ctx context.Context, q *db.Queries, a db.HostingAccount, name string) error {
	n, err := q.GetNewSites(ctx)
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	if d := n.Domain; d != "" {
		if strings.HasSuffix(name, "."+d) {
			return connect.NewError(connect.CodeFailedPrecondition, "names below "+d+" are made up for new sites: choose another domain")
		}
		if a.CustomerID != nil && (name == d || strings.HasSuffix(d, "."+strings.TrimPrefix(name, "*."))) {
			return connect.NewError(connect.CodeFailedPrecondition, name+" is somebody else's here. Ask your host if it is yours")
		}
	}
	taken, err := q.PreviewTaken(ctx, name)
	if err != nil {
		return err
	}
	if taken {
		return connect.NewError(connect.CodeAlreadyExists, name+" already belongs to a site")
	}
	return nil
}

// newPreview makes up the address of a new site. It is empty as long as there is no domain
// for them that leads here: then a site is at sslip.io. The caller is in a transaction.
func newPreview(ctx context.Context, q *db.Queries) (string, error) {
	n, err := q.GetNewSites(ctx)
	if store.IsNotFound(err) || err == nil && !n.LeadsHere {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if err := q.LockDomains(ctx); err != nil {
		return "", err
	}
	for try := range 50 {
		kind, thing := site.MadeUp(try > 2)
		name := kind + "-" + thing + "." + n.Domain
		if taken, err := q.HostTaken(ctx, name); err != nil {
			return "", err
		} else if !taken {
			return name, nil
		}
	}
	return "", errors.New("no name is left for a new site")
}

// previewOf is the address that a site keeps whatever domains it gets: the one that was made
// up for it, or one at sslip.io.
func previewOf(madeUp, siteName, accountName, ipv4 string) string {
	if madeUp != "" {
		return madeUp
	}
	return site.PreviewDomain(siteName, accountName, ipv4)
}

func (h siteAddressHandler) read(ctx context.Context) (*hostingv1.NewSiteDomain, error) {
	q := h.s.store.Queries()
	out := &hostingv1.NewSiteDomain{}
	n, err := q.GetNewSites(ctx)
	if store.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the domain for new sites", err)
	}
	out.Domain, out.LeadsHere, out.Found, out.Problem = n.Domain, n.LeadsHere, n.Found, n.Problem
	if n.LookedAt != nil {
		out.LookedAt = timestamppb.New(*n.LookedAt)
	}
	addresses, err := publicAddresses(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the public addresses", err)
	}
	for _, a := range addresses {
		out.Records = append(out.Records, &hostingv1.DnsRecord{Name: "*." + n.Domain, Type: addressType(a), Value: a.String()})
	}
	if out.OneCertificate, err = q.NewSitesHaveZone(ctx); err != nil {
		return nil, h.s.fail(ctx, "look for the zone of the domain for new sites", err)
	}
	count, err := q.CountPreviews(ctx, n.Domain)
	if err != nil {
		return nil, h.s.fail(ctx, "count the sites below the domain for new sites", err)
	}
	out.Sites = uint32(count) //nolint:gosec // a count
	return out, nil
}

// lookAtNewSites sees where the names below the domain for new sites lead. A look that fails
// changes nothing: name servers are silent for a moment now and then.
func (s *Service) lookAtNewSites(ctx context.Context) error {
	q := s.store.Queries()
	n, err := q.GetNewSites(ctx)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	want, err := publicAddresses(ctx, q)
	if err != nil {
		return err
	}
	// A name that nobody has asked for: one that was not there is remembered on the way.
	ask, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	found, err := s.cfg.Resolver.LookupNetIP(ask, "ip", "innkeeper-looks-"+strings.ToLower(rand.Text())+"."+n.Domain)
	p := db.NewSitesLookedAtParams{Domain: n.Domain, LeadsHere: n.LeadsHere, Found: []string{}, Now: s.cfg.Now()}
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		p.LeadsHere = false
	case err != nil:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.Problem = "the lookup failed: " + err.Error()
	default:
		p.LeadsHere = len(found) > 0
		for _, a := range found {
			p.Found = append(p.Found, a.Unmap().String())
			if !slices.Contains(want, a.Unmap()) {
				p.LeadsHere = false
			}
		}
		slices.Sort(p.Found)
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if same, err := q.NewSitesLookedAt(ctx, p); err != nil || same == 0 || p.LeadsHere == n.LeadsHere {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventNewSitesChanged})
	})
}

// watchNewSites looks every now and then, until ctx ends.
func (s *Service) watchNewSites(ctx context.Context) {
	t := time.NewTicker(newSitesLookEvery)
	defer t.Stop()
	for {
		if err := s.lookAtNewSites(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look where the domain for new sites leads", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
