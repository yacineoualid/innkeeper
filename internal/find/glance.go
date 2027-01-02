// SPDX-License-Identifier: AGPL-3.0-only

package find

import (
	"context"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	findv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/sales/form"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// GlanceAtCustomers implements the FindService.
func (s *Service) GlanceAtCustomers(ctx context.Context, req *findv1.GlanceAtCustomersRequest) (*findv1.GlanceAtCustomersResponse, error) {
	out, err := s.glance(ctx, req.GetResellerId())
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return out, nil
}

func (s *Service) glance(ctx context.Context, resellerID string) (*findv1.GlanceAtCustomersResponse, error) {
	q := s.store.Queries()
	w, err := s.whoseOf(ctx, q, resellerID)
	if err != nil {
		return nil, err
	}
	if !w.sees(auth.PermCustomersRead) {
		return nil, errNotRole
	}
	rows, err := q.GlanceAtCustomers(ctx, db.GlanceAtCustomersParams{Everywhere: w.everywhere, ResellerID: w.reseller})
	if err != nil {
		return nil, err
	}
	out, by := &findv1.GlanceAtCustomersResponse{}, map[uuid.UUID]*findv1.CustomerGlance{}
	for _, r := range rows {
		g := &findv1.CustomerGlance{
			CustomerId: r.ID.String(), Plans: r.Plans, Domains: count(r.Domains), Projects: count(r.Projects), Sites: count(r.Sites),
			Suspended: count(r.Suspended), SuspendedSince: stamp(r.SuspendedSince), Down: count(r.Down), DownSince: stamp(r.DownSince),
		}
		if w.sees(auth.PermSupportRead) {
			g.Waiting, g.WaitingSince = count(r.Waiting), stamp(r.WaitingSince)
		}
		out.Customers, by[r.ID] = append(out.Customers, g), g
	}
	if !w.sees(auth.PermSalesRead) || len(w.sellers) == 0 {
		return out, nil
	}
	monthly, err := s.cfg.Monthly(ctx, q, w.sellers)
	if err != nil {
		return nil, err
	}
	for customer, pays := range monthly {
		// Whoever has bought here and is with a reseller by now is in the reseller's list, and not in that of the host.
		if g := by[customer]; g != nil {
			g.Monthly = pays
		}
	}
	debts, err := q.GlanceAtDebts(ctx, w.sellers)
	if err != nil {
		return nil, err
	}
	today := s.cfg.Now().UTC().Truncate(24 * time.Hour)
	for _, d := range debts {
		g := by[d.CustomerID]
		if g == nil {
			continue
		}
		g.Owed = append(g.Owed, form.Message(d.Owed, d.Currency))
		if d.DueOn.Before(today) && (g.LateSince == nil || d.DueOn.Before(g.LateSince.AsTime())) {
			g.LateSince = timestamppb.New(d.DueOn)
		}
	}
	return out, nil
}

func count(n int32) uint32 { return uint32(max(n, 0)) } //nolint:gosec // not negative

// stamp is when something began, or nothing if it did not: the query says 1970 then.
func stamp(at time.Time) *timestamppb.Timestamp {
	if at.Unix() == 0 {
		return nil
	}
	return timestamppb.New(at)
}
