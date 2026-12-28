// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What a domain needs that a customer has with another registrar and moves here (ADR-0053, decision
// 28). Its DNS is made here before it comes, with the records that it has, so its site and its mail go
// on.

// MayBring is MayRegister for a domain that somebody has already. Whether that is this customer shows
// its code, later. So one that leads here without being theirs here stays where it is: its DNS in their
// project would answer for whoever has it.
func (s *Service) MayBring(ctx context.Context, customer, project, site uuid.UUID, name string) error {
	if err := s.MayRegister(ctx, customer, project, site, name); err != nil {
		return err
	}
	z, err := s.store.Queries().ZoneNamed(ctx, name)
	if err == nil && z.AccountID == project {
		return nil
	}
	if err != nil && !store.IsNotFound(err) {
		return err
	}
	return s.mayLeadFor(ctx, &customer, name)
}

// LeadsNow says which name servers a domain has now, whether they are the installation's, and whether
// its registry says that it is signed.
func (s *Service) LeadsNow(ctx context.Context, name string) (servers []string, here, signed bool, err error) {
	d, own, err := s.delegation(ctx, s.store.Queries(), name)
	return d.Servers, own > 0, len(d.Signers) > 0, err
}

// HasZone says in which project of a customer the DNS of a domain is. Nil for none, or if it is somebody
// else's.
func (s *Service) HasZone(ctx context.Context, customer uuid.UUID, name string) (*uuid.UUID, error) {
	q := s.store.Queries()
	z, err := q.ZoneNamed(ctx, name)
	if store.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a, err := q.GetHostingAccount(ctx, z.AccountID)
	if store.IsNotFound(err) || err == nil && !sameOwner(a.CustomerID, &customer) {
		return nil, nil
	}
	return &z.AccountID, err
}

// RecordsToBring checks the records of a domain that are to go along, for RegisteredZone.
func (s *Service) RecordsToBring(name string, in []*hostingv1.Record) ([]byte, error) {
	records, err := checkRecords(name, in)
	if err != nil {
		return nil, err
	}
	return storeRecords(records)
}

// SiteTakesOver is about the DNS of a domain that has arrived, and that a site here has now. Until then
// visitors were led to where the site was, by the records that came along. Those go in one step with
// which the ones of the site here come. What somebody changed meanwhile stays.
func (s *Service) SiteTakesOver(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, brought []byte) error {
	z, a, err := lockZone(ctx, q, id)
	if isRefusal(err) {
		return nil // somebody removed it, or nothing in the project can be changed now
	}
	if err != nil {
		return err
	}
	stored, err := q.GetZoneVersion(ctx, db.GetZoneVersionParams{ZoneID: id, Number: z.Version})
	if err != nil {
		return err
	}
	records, err := readRecords(stored)
	if err != nil {
		return err
	}
	old, err := readRecords(brought)
	if err != nil {
		return err
	}
	left := slices.DeleteFunc(slices.Clone(records), func(r zone.Record) bool {
		leads := r.Type == "A" || r.Type == "AAAA" || r.Type == "CNAME"
		return leads && (r.Name == zone.Top || r.Name == "www") && slices.Contains(old, r)
	})
	if len(left) == len(records) {
		return nil
	}
	return s.saveVersion(ctx, tx, q, z, left, 0, len(records)-len(left), pgtype.Int4{}, nil, nil, map[string]string{"name": z.Name, "project": a.Name})
}
