// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"golang.org/x/net/publicsuffix"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// mayHaveDomain says whether a project may have a domain beside those of
// others (ADR-0034, decision 14). A customer cannot take login.example.com
// where somebody else has example.com: with a wildcard in its DNS, visitors
// and a certificate would go to the wrong one. Nor can they take the name
// above somebody else's, or one that a removed project gets back when it comes
// back. Staff can allow it, as the host gives names below its own to
// customers.
//
// On a server without customers all projects are the host's own, and nothing
// is refused here. The transaction holds the lock of all domains afterwards,
// so two customers cannot both be first.
//
// use says what it is to be: a site's domain, a zone (ADR-0036, decision 11), or
// one with mail (ADR-0037, decision 5). All count alike, and one who has it for
// the one may have it for the other.
//
// Whoever has shown with a record in its DNS that a domain is theirs need not mind what others
// have entered who did not (ADR-0052, decision 16). If a site of theirs has the very name, take
// says that it has to be taken from it.
func (s *Service) mayHaveDomain(ctx context.Context, q *db.Queries, a db.HostingAccount, domain string, besideOthers bool, use string) (take bool, err error) {
	if err := keptForNewSites(ctx, q, a, domain); err != nil {
		return false, err
	}
	p, _ := auth.PrincipalFrom(ctx)
	staff := p != nil && p.Can(auth.PermProjectsManage)
	if besideOthers && staff {
		return false, nil
	}
	refuse := func(why string, d *hostingv1.DomainBesideOthers) error {
		if !staff {
			return connect.NewError(connect.CodeFailedPrecondition, why+". Ask your host if it is yours")
		}
		err := connect.NewError(connect.CodeFailedPrecondition, why)
		detail, derr := connectproto.NewErrorDetail(d)
		if derr != nil {
			return err
		}
		return err.WithDetail(detail)
	}
	if a.CustomerID != nil {
		if isPublicSuffix(domain) {
			return false, refuse("anybody can have a name below "+domain+", so it cannot be a project's", &hostingv1.DomainBesideOthers{Domain: domain})
		}
		if host := s.cfg.PanelHost; host != "" && strings.HasSuffix(host, "."+domain) {
			return false, refuse("somebody else here has a name below "+domain, &hostingv1.DomainBesideOthers{Domain: domain, Other: host})
		}
	}
	if err := q.LockDomains(ctx); err != nil {
		return false, err
	}
	beside, err := q.DomainsBeside(ctx, db.DomainsBesideParams{Domain: domain, Above: namesAbove(domain)})
	if err != nil {
		return false, err
	}
	mine, err := claimIn(ctx, q, a.CustomerID, domain)
	if err != nil {
		return false, err
	}
	same := func(b db.DomainsBesideRow) bool { return b.Name == domain && !b.Removed && b.Kind == use }
	if i := slices.IndexFunc(beside, same); i >= 0 {
		b := beside[i]
		if mine == nil || use != domainForSite || sameOwner(a.CustomerID, b.CustomerID) || b.CustomerID == nil {
			return false, nil // adding it says that it is taken
		}
		if sure, err := holds(ctx, q, *b.CustomerID, b.Name); err != nil || sure {
			return false, err
		}
		if !strong(mine.Proof) {
			return false, errOthersEntered(domain, *mine)
		}
		take = true
	}
	// Where the nearest name above is one's own, those further up do not matter:
	// it was let in below them.
	below := false
	for _, b := range beside {
		switch {
		case b.Above && below:
			continue
		case sameOwner(a.CustomerID, b.CustomerID):
			below = below || b.Above
			continue
		case mine != nil && !b.Removed && b.CustomerID != nil:
			if sure, err := holds(ctx, q, *b.CustomerID, b.Name); err != nil {
				return false, err
			} else if !sure && strong(mine.Proof) {
				continue
			} else if !sure && !staff {
				return false, errOthersEntered(domain, *mine)
			}
		}
		why := "somebody else here has a name below " + domain
		switch {
		case b.Above:
			why = domain + " is below " + b.Name + ", which somebody else has here"
		case b.Name == domain && !b.Removed:
			why = domain + " is somebody else's here"
		case b.Name == domain:
			why = domain + " belongs to somebody else's project here, which was removed and can come back"
		}
		return false, refuse(why, &hostingv1.DomainBesideOthers{Domain: domain, Other: b.Name, Project: b.Project, Customer: stringOf(b.Customer)})
	}
	return take, nil
}

// claimIn is what is known of a customer's right to a domain. Nil for the host's own projects, and
// if nothing is.
func claimIn(ctx context.Context, q *db.Queries, customer *uuid.UUID, domain string) (*db.DomainClaim, error) {
	if customer == nil {
		return nil, nil //nolint:nilnil // nothing is known
	}
	names := upwards(claimName(domain))
	c, err := q.ProvenClaim(ctx, db.ProvenClaimParams{CustomerID: *customer, Names: names})
	if store.IsNotFound(err) {
		c, err = q.GetClaim(ctx, db.GetClaimParams{CustomerID: *customer, Name: names[0]})
	}
	if store.IsNotFound(err) {
		return nil, nil //nolint:nilnil // as above
	}
	return &c, err
}

// What a domain is for, as the query DomainsBeside has it.
const (
	domainForSite = "site"
	domainForZone = "zone"
	domainForMail = "mail"
)

// sameOwner compares the customers of two projects; none is the host.
func sameOwner(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// namesAbove lists the names above a domain that one owner can have, the
// nearest first: a.b.example.co.uk is below b.example.co.uk and example.co.uk.
func namesAbove(domain string) []string {
	above := []string{}
	for {
		_, rest, ok := strings.Cut(domain, ".")
		if !ok || isPublicSuffix(rest) {
			return above
		}
		above = append(above, rest)
		domain = rest
	}
}

// isPublicSuffix reports whether anybody can have a name below this one, as
// with com, co.uk and github.io (publicsuffix.org).
func isPublicSuffix(domain string) bool {
	suffix, _ := publicsuffix.PublicSuffix(domain)
	return suffix == domain
}

// strong reports whether a proof takes a domain from those who never showed that it is theirs:
// their record is in its DNS, or it was registered here for them.
func strong(proof string) bool { return proof == proofRecord || proof == proofRegistered }
