// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/sellers"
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
		if domain, err = h.s.checkNewSites(ctx, strings.TrimPrefix(strings.TrimSpace(req.GetDomain()), "*.")); err != nil {
			return nil, err
		}
	}
	of, err := h.whose(ctx, domain)
	if err != nil {
		return nil, h.s.fail(ctx, "look where the domain for new sites leads", err)
	}
	ip, now := auth.PeerAddr(ctx), h.s.cfg.Now()
	err = h.s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.LockDomains(ctx); err != nil {
			return err
		}
		seller, err := sellers.AskedID(ctx, q)
		if err != nil {
			return err
		}
		old, err := q.GetNewSites(ctx, seller)
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		if old.Domain == domain {
			return nil
		}
		if domain == "" {
			_, err = q.DeleteNewSites(ctx, seller)
		} else {
			if err := nobodyElseHas(ctx, q, of, domain); err != nil {
				return err
			}
			if err := noOtherNewSites(ctx, q, seller, domain); err != nil {
				return err
			}
			err = q.SetNewSites(ctx, db.SetNewSitesParams{SellerID: seller, Domain: domain, Now: now})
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

// whose returns the reseller whose new sites a call is about; nil for the host's. The domain of a reseller has to
// lead here already: only whoever has it can do that, and nobody else could have a name below it from then on.
func (h siteAddressHandler) whose(ctx context.Context, domain string) (*uuid.UUID, error) {
	q := h.s.store.Queries()
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, err
	}
	f, err := q.GetSellerByID(ctx, seller)
	if err != nil || f.ResellerID == nil || domain == "" {
		return f.ResellerID, err
	}
	want, err := publicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	leads, found, _, err := h.s.PanelLeads(ctx, "innkeeper-looks-"+strings.ToLower(rand.Text())+"."+domain, want)
	if err != nil || leads {
		return f.ResellerID, err
	}
	all := make([]string, len(want))
	for i, a := range want {
		all[i] = a.String()
	}
	now := "nobody has entered an address for them"
	if len(found) > 0 {
		now = "they lead to " + strings.Join(found, " and ")
	}
	return nil, connect.NewError(connect.CodeFailedPrecondition, "the names below "+domain+" do not lead here yet: "+now+". Enter *."+domain+" with "+strings.Join(all, " and ")+" where the DNS of the domain is, and try again once that is known")
}

// checkNewSites checks a domain below which new sites are to be.
func (s *Service) checkNewSites(ctx context.Context, name string) (string, error) {
	invalid := func(text string) error { return connect.NewError(connect.CodeInvalidArgument, text) }
	d, err := site.CleanDomain(name)
	switch {
	case err != nil:
		return "", invalid(err.Error())
	case len(d) > maxNewSitesDomain:
		return "", invalid("this domain is too long: a name has to fit before it")
	case isPublicSuffix(d):
		return "", invalid("anybody can have a name below " + d + ": enter a domain of yours, such as sites.example.com")
	}
	hosts, err := s.cfg.panelHosts(ctx, s.store.Queries())
	if err != nil {
		return "", err
	}
	if h := atOrBelow(hosts, d); h != "" {
		return "", invalid("a page below " + h + " could have browsers ask for the panel's passkeys: choose another domain")
	}
	if slices.ContainsFunc(hosts, func(h string) bool { return strings.HasSuffix(h, "."+d) }) {
		return "", invalid("your panel has a name below " + d + ": choose another domain, best one that is used for nothing else")
	}
	return d, nil
}

// nobodyElseHas refuses a domain of which a customer has a part: names below it would be
// theirs. What the host has itself is their own to mix, and so is what a reseller has as a customer.
func nobodyElseHas(ctx context.Context, q *db.Queries, reseller *uuid.UUID, domain string) error {
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: domain, Above: namesAbove(domain)})
	if err != nil {
		return err
	}
	for _, b := range beside {
		if idText(b.CustomerID) == idText(reseller) {
			if b.Above {
				return nil // those further up let them in
			}
			continue
		}
		if reseller != nil {
			return connect.NewError(connect.CodeFailedPrecondition, "somebody else has "+domain+", or a part of it, here: choose another domain")
		}
		return connect.NewError(connect.CodeFailedPrecondition, "the customer "+stringOf(b.Customer)+" has "+b.Name+" here: choose another domain")
	}
	return nil
}

// noOtherNewSites refuses a domain that is at, below or above the one for the new sites of another
// seller: each has names of its own.
func noOtherNewSites(ctx context.Context, q *db.Queries, seller uuid.UUID, domain string) error {
	all, err := q.AllNewSites(ctx)
	if err != nil {
		return err
	}
	for _, row := range all {
		if n := row.NewSite; n.SellerID != seller && (n.Domain == domain || strings.HasSuffix(domain, "."+n.Domain) || strings.HasSuffix(n.Domain, "."+domain)) {
			return connect.NewError(connect.CodeFailedPrecondition, "this domain is taken here for other new sites: choose another domain")
		}
	}
	return nil
}

// keptForNewSites refuses a name below a domain for new sites, or one that Innkeeper made up
// for a site before. Customers cannot have the domain itself either, nor one above it.
func keptForNewSites(ctx context.Context, q *db.Queries, a db.HostingAccount, name string) error {
	all, err := q.AllNewSites(ctx)
	if err != nil {
		return err
	}
	for _, n := range all {
		d := n.NewSite.Domain
		if strings.HasSuffix(name, "."+d) {
			return connect.NewError(connect.CodeFailedPrecondition, "names below "+d+" are made up for new sites: choose another domain")
		}
		if a.CustomerID != nil && idText(a.CustomerID) != idText(n.ResellerID) && (name == d || strings.HasSuffix(d, "."+strings.TrimPrefix(name, "*."))) {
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

// newPreview makes up the address of a new site, below the domain of whoever sells to its customer. It is
// empty as long as they have none that leads here: then a site is at sslip.io, and not below that of
// another firm. The caller is in a transaction.
func newPreview(ctx context.Context, q *db.Queries, customer *uuid.UUID) (string, error) {
	seller, err := q.SellerOfBrand(ctx, brands.First) // of what the host has itself
	if customer != nil {
		seller, err = q.SellerOfCustomer(ctx, *customer)
	}
	if err != nil {
		return "", err
	}
	n, err := q.GetNewSites(ctx, seller.ID)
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
	seller, err := sellers.AskedID(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read who sells", err)
	}
	n, err := q.GetNewSites(ctx, seller)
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
	if out.OneCertificate, err = q.NewSitesHaveZone(ctx, seller); err != nil {
		return nil, h.s.fail(ctx, "look for the zone of the domain for new sites", err)
	}
	count, err := q.CountPreviews(ctx, n.Domain)
	if err != nil {
		return nil, h.s.fail(ctx, "count the sites below the domain for new sites", err)
	}
	out.Sites = uint32(count) //nolint:gosec // a count
	return out, nil
}

// lookAtNewSites sees where the names below each domain for new sites lead.
func (s *Service) lookAtNewSites(ctx context.Context) error {
	q := s.store.Queries()
	all, err := q.AllNewSites(ctx)
	if err != nil || len(all) == 0 {
		return err
	}
	want, err := publicAddresses(ctx, q)
	if err != nil {
		return err
	}
	var failed []error
	for _, n := range all {
		failed = append(failed, s.lookAtOne(ctx, n.NewSite, want))
	}
	return errors.Join(failed...)
}

// lookAtOne is that for one of them. A look that fails changes nothing: name servers are silent for a
// moment now and then.
func (s *Service) lookAtOne(ctx context.Context, n db.NewSite, want []netip.Addr) error {
	p := db.NewSitesLookedAtParams{SellerID: n.SellerID, Domain: n.Domain, LeadsHere: n.LeadsHere, Found: []string{}, Now: s.cfg.Now()}
	// A name that nobody has asked for: one that was not there is remembered on the way.
	leads, found, problem, err := s.PanelLeads(ctx, "innkeeper-looks-"+strings.ToLower(rand.Text())+"."+n.Domain, want)
	if err != nil {
		return err
	}
	if p.Problem = problem; problem == "" {
		p.LeadsHere, p.Found = leads, found
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if same, err := q.NewSitesLookedAt(ctx, p); err != nil || same == 0 || p.LeadsHere == n.LeadsHere {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventNewSitesChanged})
	})
}

// PanelLeads looks where a name leads: whether to nothing but the wanted addresses, and which were
// found. The problem is why nobody knows, such as a name server that is silent for a moment.
func (s *Service) PanelLeads(ctx context.Context, host string, want []netip.Addr) (leads bool, found []string, problem string, err error) {
	ask, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	got, err := s.cfg.Resolver.LookupNetIP(ask, "ip", host)
	found = []string{}
	var dns *net.DNSError
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		return false, found, "", nil
	case err != nil:
		if ctx.Err() != nil {
			return false, found, "", ctx.Err()
		}
		return false, found, "the lookup failed: " + err.Error(), nil
	}
	leads = len(got) > 0
	for _, a := range got {
		found = append(found, a.Unmap().String())
		if !slices.Contains(want, a.Unmap()) {
			leads = false
		}
	}
	slices.Sort(found)
	return leads, found, "", nil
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
