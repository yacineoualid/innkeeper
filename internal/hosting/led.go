// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// LeadFrom has a project know that an old server, with these addresses, leads its visitors on to
// it, and the mail of some of its domains, or that nobody does any longer (ADR-0064, decisions 18
// to 20). From then on its sites believe that server who their visitors are, and these domains
// take mail even if their DNS leads elsewhere.
func (s *Service) LeadFrom(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, from []netip.Addr, mail []string) error {
	addresses := make([]netip.Addr, 0, len(from))
	for _, a := range from {
		if a = a.Unmap().WithZone(""); !edgeapi.Leads(a) {
			return fmt.Errorf("%s is not the address of an old server", a)
		}
		addresses = append(addresses, a)
	}
	slices.SortFunc(addresses, netip.Addr.Compare)
	addresses = slices.Compact(addresses)
	if len(addresses) > edgeapi.MaxVia {
		return errors.New("the old server has too many addresses")
	}
	if len(addresses) == 0 {
		mail = nil // from nowhere
	}
	now := s.cfg.Now()
	n, err := q.SetLedFrom(ctx, db.SetLedFromParams{ID: project, LedFrom: addresses, Now: now})
	if err != nil || n == 0 {
		return err // it is so already
	}
	sites, err := q.PlaceSitesAgain(ctx, db.PlaceSitesAgainParams{AccountID: project, Now: now})
	if err != nil {
		return err
	}
	domains, err := q.PlaceMailDomainsAgain(ctx, db.PlaceMailDomainsAgainParams{AccountID: project, Led: append([]string{}, mail...), Now: now})
	if err != nil {
		return err
	}
	for kind, ids := range map[string][]uuid.UUID{EventSiteChanged: sites, EventMailChanged: domains} {
		for _, id := range ids {
			if err := s.events.Publish(ctx, tx, jobs.Event{Type: kind, Subject: id.String()}); err != nil {
				return err
			}
		}
	}
	return nil
}
