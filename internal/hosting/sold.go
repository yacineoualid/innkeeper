// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Projects that another program sells, such as WHMCS (ADR-0065). The program acts for the host,
// but whoever typed the domain is a stranger. So nobody vouches for that here: it needs the same
// proof as if the customer had entered it in the panel.

// Sold is what a program wants a project for.
type Sold struct {
	Customer, Plan uuid.UUID
	// Domain is what CheckDomain returned; empty for none.
	Domain string
	// By is the program, and IP from where it calls.
	By uuid.UUID
	IP netip.Addr
}

// strangers returns ctx for something that nobody of the staff has looked at.
func strangers(ctx context.Context) context.Context { return auth.WithPrincipal(ctx, nil) }

// ClaimForSite sees whose a domain is before a site of a customer's gets it, and writes that down.
// It asks the DNS, so it is called before the transaction.
func (s *Service) ClaimForSite(ctx context.Context, customer uuid.UUID, domain string) error {
	domains, err := newDomains(domain, true, true)
	if err != nil {
		return nil //nolint:nilerr // the site comes without it, and says why
	}
	return s.claimFor(strangers(ctx), customer, uuid.Nil, domainForSite, namesOf(domains)...)
}

// MakeSold makes a project with an empty PHP site for the domain.
func (s *Service) MakeSold(ctx context.Context, tx pgx.Tx, q *db.Queries, o Sold, now time.Time) (MadeSite, error) {
	out, err := s.makeWithSite(strangers(ctx), tx, q, newProject{plan: &o.Plan, customer: &o.Customer}, Ordered{Domain: o.Domain}, &o.By, &o.IP, now)
	if err != nil {
		return out, err
	}
	s.log.InfoContext(ctx, "a program made a project", "account", out.Project, "site", out.Site, "program", o.By)
	return out, nil
}

// NameSold gives a project's first site the domain, if no site of it has one yet. leftOut says why
// it cannot have it.
func (s *Service) NameSold(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, domain string, now time.Time) (leftOut string, err error) {
	id, err := q.SiteToName(ctx, project)
	if store.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return s.AddOrderedDomain(strangers(ctx), tx, q, id, domain, now)
}

// DomainWaits says what a customer has to do before their site is served under a domain, for
// people; empty for nothing.
func (s *Service) DomainWaits(ctx context.Context, q *db.Queries, customer uuid.UUID, domain string) (string, error) {
	proof, err := s.DomainProof(ctx, q, customer, domain)
	if err != nil || proof == nil {
		return "", err
	}
	return fmt.Sprintf("%s led here before anybody ordered it. Whoever has it shows that with a TXT record in its DNS, with the name %s and the value %s. The site is served then",
		domain, proof.GetRecordName(), proof.GetRecordValue()), nil
}

// SetPlan gives a project another plan, without limits of its own.
func (s *Service) SetPlan(ctx context.Context, tx pgx.Tx, q *db.Queries, project, plan, by uuid.UUID, ip netip.Addr, now time.Time) error {
	return s.plans.Set(ctx, tx, q, by, ip, project, &plan, nil, now)
}

// RemoveSold removes a project, after a last backup if there is a place for backups. Call
// WakeBackups after the transaction.
func (s *Service) RemoveSold(ctx context.Context, tx pgx.Tx, q *db.Queries, id, by uuid.UUID, ip netip.Addr, now time.Time) (waits bool, err error) {
	return s.remove(ctx, tx, q, id, &hostingv1.RemoveAccountRequest{}, by, ip, now)
}
