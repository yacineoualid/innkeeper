// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// ruled reports whether a zone's own records say where a name leads, so that
// Innkeeper adds none: an address, another name, or name servers for the name or
// for one above it.
func ruled(records []zone.Record, name string) bool {
	return slices.ContainsFunc(records, func(r zone.Record) bool {
		switch r.Type {
		case "A", "AAAA", "CNAME":
			return r.Name == name
		case "NS":
			return r.Name == name || strings.HasSuffix(name, "."+r.Name)
		}
		return false
	})
}

// putZoneSites writes down for which sites a zone has records by itself, as its
// own records and the sites' domains are now. It reports whether that is
// something else than before. The caller has locked the zone.
func putZoneSites(ctx context.Context, q *db.Queries, id uuid.UUID, domain string, records []zone.Record) (bool, error) {
	all, err := q.SitesInZone(ctx, id)
	if err != nil {
		return false, err
	}
	var want []db.ZoneSitesRow
	for _, d := range all {
		if name, ok := zone.Relative(domain, d.Name); ok && !ruled(records, name) {
			want = append(want, db.ZoneSitesRow{Name: d.Name, SiteID: d.SiteID})
		}
	}
	have, err := q.ZoneSites(ctx, id)
	if err != nil || slices.Equal(have, want) {
		return false, err
	}
	if err := q.DeleteZoneSites(ctx, id); err != nil {
		return false, err
	}
	for _, w := range want {
		if err := q.InsertZoneSite(ctx, db.InsertZoneSiteParams{ZoneID: id, Name: w.Name, SiteID: w.SiteID}); err != nil {
			return false, err
		}
	}
	return true, nil
}

// refreshZone brings a zone up to date with the sites in it, and has the name
// servers get it if that changed something.
func (s *Service) refreshZone(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) error {
	z, err := q.LockZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := q.GetZoneVersion(ctx, db.GetZoneVersionParams{ZoneID: id, Number: z.Version})
	if err != nil {
		return err
	}
	records, err := readRecords(b)
	if err != nil {
		return err
	}
	changed, err := putZoneSites(ctx, q, id, z.Name, records)
	if err != nil || !changed {
		return err
	}
	now := s.cfg.Now()
	if _, err := q.ZoneOtherwise(ctx, db.ZoneOtherwiseParams{ID: id, Serial: serialAt(now), Now: now}); err != nil {
		return err
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventZoneChanged, Subject: id.String()})
}

func (s *Service) refreshZonesAbove(ctx context.Context, tx pgx.Tx, q *db.Queries, domain string) error {
	above, err := q.ZonesAbove(ctx, domain)
	if err != nil {
		return err
	}
	for _, id := range above {
		if err := s.refreshZone(ctx, tx, q, id); err != nil {
			return err
		}
	}
	return nil
}

// syncZoneSites brings the zones up to date that have, or have to have, records
// for a site that changed, or for a project that did.
func (s *Service) syncZoneSites(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		return nil
	}
	params := db.ZonesOfSitesParams{SiteID: &id}
	if e.Type != EventSiteChanged {
		params = db.ZonesOfSitesParams{AccountID: &id}
	}
	ids, err := s.store.Queries().ZonesOfSites(ctx, params)
	if err != nil {
		return err
	}
	for _, zone := range ids {
		if err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error { return s.refreshZone(ctx, tx, q, zone) }); err != nil {
			return err
		}
	}
	return nil
}

// leadHere are the records that let a name lead to the installation.
func (n nameServers) leadHere(domain, full string) []zone.Record {
	name, ok := zone.Relative(domain, full)
	if !ok {
		return nil
	}
	var out []zone.Record
	for _, a := range n.addresses {
		out = append(out, zone.Record{Name: name, Type: addressType(a), TTL: zone.DefaultTTL, Data: a.String()})
	}
	return out
}

func addressType(a netip.Addr) string {
	if a.Is4() {
		return "A"
	}
	return "AAAA"
}

// leads reports whether a zone's own records let a name lead to one of the
// addresses, also by way of another name in the zone. byItself are the names that
// do so by Innkeeper's records.
func leads(domain, name string, records []zone.Record, addresses []netip.Addr, byItself map[string]bool) bool {
	for range 8 { // more names in a row are nobody's
		if byItself[name] {
			return true
		}
		next, here := "", false
		for _, r := range records {
			if r.Name != name {
				continue
			}
			switch r.Type {
			case "A", "AAAA":
				a, err := netip.ParseAddr(r.Data)
				if err != nil || !slices.Contains(addresses, a) {
					return false
				}
				here = true
			case "CNAME":
				next = strings.TrimSuffix(r.Data, ".")
			}
		}
		if next == "" {
			return here
		}
		var ok bool
		if name, ok = zone.Relative(domain, next); !ok {
			return false
		}
	}
	return false
}

// addSites tells whoever looks at a zone of the records that Innkeeper adds, and
// of the sites that the zone's own records lead elsewhere.
func (h zoneHandler) addSites(ctx context.Context, out *hostingv1.GetZoneResponse, id uuid.UUID, domain string, records []zone.Record, staff bool) error {
	q := h.s.store.Queries()
	about, err := aboutServers(ctx, q)
	if err != nil {
		return err
	}
	all, err := q.SitesInZone(ctx, id)
	if err != nil {
		return err
	}
	rows, err := q.ZoneSites(ctx, id)
	if err != nil {
		return err
	}
	byItself := map[string]bool{}
	for _, r := range rows {
		if name, ok := zone.Relative(domain, r.Name); ok {
			byItself[name] = true
		}
	}
	for _, d := range all {
		name, ok := zone.Relative(domain, d.Name)
		if !ok {
			continue
		}
		site, project := d.Site, d.Project
		if !d.SameOwner && !staff {
			site, project = "", ""
		}
		if byItself[name] {
			for _, r := range about.leadHere(domain, d.Name) {
				out.SiteRecords = append(out.SiteRecords, &hostingv1.SiteRecord{Record: recordMessages([]zone.Record{r})[0], Site: site, Project: project})
			}
		} else if !leads(domain, name, records, about.addresses, byItself) {
			out.Elsewhere = append(out.Elsewhere, &hostingv1.SiteElsewhere{Name: name, Site: site})
		}
	}
	return nil
}
