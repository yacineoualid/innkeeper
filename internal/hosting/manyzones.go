// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whoever has many zones changes the same in several of them (ADR-0068, decision 23): the page lists them
// all, and asks for the same change of each that somebody ticks. So each has its own check of who may do
// that, its own version, and its own way back.

var (
	errNoChange    = connect.NewError(connect.CodeInvalidArgument, "say what is to change")
	errSameAddress = connect.NewError(connect.CodeInvalidArgument, "enter two different addresses of the same kind: both IPv4, or both IPv6")
	errNoWayBack   = connect.NewError(connect.CodeInvalidArgument, "there is no version before this one")
)

// ListAllZones implements the ZoneService.
func (h zoneHandler) ListAllZones(ctx context.Context, req *hostingv1.ListAllZonesRequest) (*hostingv1.ListAllZonesResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	var of *uuid.UUID
	if req.GetResellerId() != "" {
		id, err := uuid.Parse(req.GetResellerId())
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
		}
		of = &id
	}
	q := s.store.Queries()
	var projects []db.ListHostingAccountsRow
	var err error
	if p.Can(auth.PermHostingRead) {
		projects, err = q.ListHostingAccounts(ctx, db.ListHostingAccountsParams{Person: p.UserID, ResellerID: of})
	} else {
		projects, err = projectsSeenBy(ctx, q, p, of)
	}
	if err != nil {
		return nil, s.fail(ctx, "list the projects whose zones somebody sees", err)
	}
	ids, whose := make([]uuid.UUID, len(projects)), map[uuid.UUID]db.ListHostingAccountsRow{}
	for i, a := range projects {
		ids[i], whose[a.ID] = a.ID, a
	}
	rows, err := q.ZonesOfProjects(ctx, ids)
	if err != nil {
		return nil, s.fail(ctx, "list zones", err)
	}
	out := &hostingv1.ListAllZonesResponse{Zones: make([]*hostingv1.ZoneOfProject, len(rows))}
	for i, r := range rows {
		records, err := readRecords(r.Records)
		if err != nil {
			return nil, s.fail(ctx, "read a zone", err)
		}
		a := whose[r.Zone.AccountID]
		out.Zones[i] = &hostingv1.ZoneOfProject{
			Id: r.Zone.ID.String(), Name: r.Zone.Name, Version: uint32(r.Zone.Version), Records: uint32(len(records)), Use: zoneUses[r.Zone.Leads], //nolint:gosec // small and positive
			Addresses: addressesIn(records), ProjectId: a.ID.String(), ProjectName: a.Name, CustomerId: idText(a.CustomerID), CustomerName: stringOf(a.CustomerName),
			CanChange: slices.Contains(permissionsIn(a, p), auth.PermHostingManage),
		}
	}
	return out, nil
}

// addressesIn are where a domain itself leads, IPv4 first.
func addressesIn(records []zone.Record) []string {
	var four, six []string
	for _, r := range records {
		switch {
		case r.Name != zone.Top:
		case r.Type == "A":
			four = append(four, r.Data)
		case r.Type == "AAAA":
			six = append(six, r.Data)
		}
	}
	return append(four, six...)
}

// ChangeRecords implements the ZoneService.
func (h zoneHandler) ChangeRecords(ctx context.Context, req *hostingv1.ChangeRecordsRequest) (*hostingv1.ChangeRecordsResponse, error) {
	out := &hostingv1.ChangeRecordsResponse{}
	of := uint32(0)
	if _, back := req.GetChange().(*hostingv1.ChangeRecordsRequest_TakeBack); back {
		if req.GetTakeBack() < 2 || req.GetTakeBack() > maxVersion {
			return nil, errNoWayBack
		}
		of = req.GetTakeBack() - 1
	}
	change := func(z db.Zone, before []zone.Record) (after []zone.Record, err error) {
		if of > 0 {
			if z.Version != int32(of)+1 { //nolint:gosec // bounded above
				return nil, errZoneMoved
			}
			after, err = h.version(ctx, h.s.store.Queries(), z.ID, int32(of)) //nolint:gosec // bounded above
		} else {
			after, err = afterChange(z.Name, before, req)
		}
		if err != nil {
			return nil, err
		}
		gone, come := apart(before, after)
		out.Gone, out.Come = recordMessages(gone), recordMessages(come)
		return after, nil
	}
	if !req.GetTry() {
		var err error
		out.Zone, err = h.changeRecords(ctx, req.GetZoneId(), of, change)
		if err != nil {
			return nil, err
		}
		return out, nil
	}
	id, err := uuid.Parse(req.GetZoneId())
	if err != nil {
		return nil, errNoZone
	}
	q := h.s.store.Queries()
	z, err := q.GetZone(ctx, id)
	if store.IsNotFound(err) || err == nil && z.RemovedAt != nil {
		return nil, errNoZone
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a zone", err)
	}
	before, err := h.version(ctx, q, id, z.Version)
	if err != nil {
		return nil, err
	}
	if _, err := change(z, before); err != nil {
		return nil, err
	}
	out.Zone, err = h.one(ctx, id)
	return out, err
}

// maxVersion is more than any zone has.
const maxVersion = 1 << 30

// afterChange are a zone's records after a change.
func afterChange(domain string, before []zone.Record, req *hostingv1.ChangeRecordsRequest) ([]zone.Record, error) {
	switch c := req.GetChange().(type) {
	case *hostingv1.ChangeRecordsRequest_Address:
		return readdressed(domain, before, c.Address)
	case *hostingv1.ChangeRecordsRequest_Set:
		return withRecord(domain, before, c.Set, true)
	case *hostingv1.ChangeRecordsRequest_Add:
		return withRecord(domain, before, c.Add, false)
	case *hostingv1.ChangeRecordsRequest_Remove:
		after, _, err := withoutRecords(domain, before, c.Remove.GetName(), c.Remove.GetType(), c.Remove.GetData())
		return after, err
	}
	return nil, errNoChange
}

// readdressed puts an address in the place of another one: where names lead, and in the texts that say who
// may send mail.
func readdressed(domain string, before []zone.Record, in *hostingv1.NewAddress) ([]zone.Record, error) {
	from, err := netip.ParseAddr(strings.TrimSpace(in.GetFrom()))
	to, terr := netip.ParseAddr(strings.TrimSpace(in.GetTo()))
	if err != nil || terr != nil || from.Zone() != "" || to.Zone() != "" {
		return nil, errSameAddress
	}
	if from, to = from.Unmap(), to.Unmap(); from == to || from.Is4() != to.Is4() {
		return nil, errSameAddress
	}
	out := make([]*hostingv1.Record, 0, len(before))
	had := map[[3]string]bool{}
	for _, r := range before {
		switch {
		case r.Type == "A" || r.Type == "AAAA":
			if a, err := netip.ParseAddr(r.Data); err == nil && a == from {
				r.Data = to.String()
			}
		case zone.IsSPF(r):
			r.Data = respelled(r.Data, from, to)
		}
		// The new address can be there already, beside the old one.
		if key := [3]string{r.Name, r.Type, r.Data}; !had[key] {
			had[key] = true
			out = append(out, &hostingv1.Record{Name: r.Name, Type: r.Type, Ttl: r.TTL, Data: r.Data})
		}
	}
	return checkRecords(domain, out)
}

// respelled is a text that says who may send mail for a domain, with one address in the place of another.
func respelled(text string, from, to netip.Addr) string {
	kind := "ip4:"
	if from.Is6() {
		kind = "ip6:"
	}
	words := strings.Split(text, " ")
	var out []string
	for _, w := range words {
		sign, rest := "", w
		if w != "" && strings.ContainsRune("+-~?", rune(w[0])) {
			sign, rest = w[:1], w[1:]
		}
		if len(rest) > len(kind) && strings.EqualFold(rest[:len(kind)], kind) {
			// One address alone, and not a network in which it is.
			if a, err := netip.ParseAddr(rest[len(kind):]); err == nil && a == from {
				w = sign + kind + to.String()
			}
			if slices.Contains(out, w) {
				continue
			}
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// withRecord are records with one more, or with only that one of its name and type. It is checked by itself
// first: what is wrong with it is said of it, and not of the 40th.
func withRecord(domain string, before []zone.Record, in *hostingv1.Record, only bool) ([]zone.Record, error) {
	if _, err := oneName(domain, in.GetName()); err != nil {
		return nil, err
	}
	one, err := checkRecords(domain, []*hostingv1.Record{in})
	if err != nil {
		return nil, err
	}
	all := make([]*hostingv1.Record, 0, len(before)+1)
	for _, r := range before {
		if r.Name == one[0].Name && r.Type == one[0].Type {
			if in.GetTtl() == 0 {
				one[0].TTL = r.TTL
			}
			if only || r.Data == one[0].Data {
				continue // it is there, and only for how long others remember it can be new
			}
		}
		all = append(all, &hostingv1.Record{Name: r.Name, Type: r.Type, Ttl: r.TTL, Data: r.Data})
	}
	return checkRecords(domain, append(all, &hostingv1.Record{Name: one[0].Name, Type: one[0].Type, Ttl: one[0].TTL, Data: one[0].Data}))
}

// withoutRecords are records without those of a name and a type, or without the one of them that has this
// data. It returns how many went.
func withoutRecords(domain string, before []zone.Record, name, kind, data string) (after []zone.Record, removed uint32, err error) {
	if name == "" || kind == "" {
		return nil, 0, connect.NewError(connect.CodeInvalidArgument, "say of which name and type: the domain itself is @")
	}
	wanted := zone.Record{Type: strings.ToUpper(strings.TrimSpace(kind))}
	if wanted.Name, err = oneName(domain, name); err != nil {
		return nil, 0, err
	}
	if data != "" {
		one, err := checkRecords(domain, []*hostingv1.Record{{Name: name, Type: kind, Data: data}})
		if err != nil {
			return nil, 0, err
		}
		wanted.Data = one[0].Data
	}
	for _, r := range before {
		if r.Name == wanted.Name && r.Type == wanted.Type && (wanted.Data == "" || r.Data == wanted.Data) {
			removed++
			continue
		}
		after = append(after, r)
	}
	return after, removed, nil
}

// apart returns the records that are only in one of two versions, as difference counts them.
func apart(before, after []zone.Record) (gone, come []zone.Record) {
	for _, r := range before {
		if !slices.Contains(after, r) {
			gone = append(gone, r)
		}
	}
	for _, r := range after {
		if !slices.Contains(before, r) {
			come = append(come, r)
		}
	}
	return gone, come
}
