// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// MailDNS is what the service for mail asks the DNS; *net.Resolver is one.
type MailDNS interface {
	post.DNS
	LookupSRV(ctx context.Context, service, proto, name string) (cname string, addrs []*net.SRV, err error)
}

// inTheWay are a zone's own records in place of one that a domain with mail needs:
// one's own come first (ADR-0037, decision 7).
func inTheWay(records []zone.Record, w post.Record, name string) []zone.Record {
	var out []zone.Record
	for _, r := range records {
		hit := false
		switch {
		case r.Type == "NS":
			hit = r.Name == name || strings.HasSuffix(name, "."+r.Name)
		case r.Name != name:
		case r.Type == "CNAME" || w.Purpose == post.Settings || w.Purpose == post.Webmail:
			hit = true
		case w.Purpose == post.SPF:
			hit = r.Type == "TXT" && post.IsSPF(r.Data)
		case w.Purpose == post.DMARC:
			hit = r.Type == "TXT" && post.IsDMARC(r.Data)
		default:
			hit = r.Type == w.Type
		}
		if hit {
			out = append(out, r)
		}
	}
	return out
}

// putZoneMail writes down which records a zone has by itself for the domains with
// mail in it, and reports whether that is something else than before. The caller
// has locked the zone, and brought its sites up to date.
func putZoneMail(ctx context.Context, q *db.Queries, id uuid.UUID, domain string, records []zone.Record) (bool, error) {
	domains, err := q.MailInZone(ctx, id)
	if err != nil {
		return false, err
	}
	have, err := q.ZoneMail(ctx, id)
	if err != nil {
		return false, err
	}
	sites, err := q.ZoneSites(ctx, id)
	if err != nil {
		return false, err
	}
	var want []db.ZoneMailRow
	relay, err := relaySPF(ctx, q)
	if err != nil {
		return false, err
	}
	for _, d := range domains {
		host, _, err := mailServerOf(ctx, q, d.NodeID)
		if err != nil {
			return false, err
		}
		if host == "" {
			continue
		}
		webmail, err := hasWebmail(ctx, q, d.NodeID)
		if err != nil {
			return false, err
		}
		for _, w := range post.Records(d.Name, host, relay, d.Selector, d.PublicKey, d.RefuseFakes, webmail) {
			name, ok := zone.Relative(domain, w.Name)
			if !ok || len(inTheWay(records, w, name)) > 0 || w.Type == "CNAME" && slices.ContainsFunc(sites, func(s db.ZoneSitesRow) bool { return s.Name == w.Name }) {
				continue
			}
			want = append(want, db.ZoneMailRow{Name: name, Type: w.Type, Data: w.Data})
		}
	}
	order := func(a, b db.ZoneMailRow) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Type, b.Type), strings.Compare(a.Data, b.Data))
	}
	slices.SortFunc(want, order)
	slices.SortFunc(have, order) // the database may have another order of letters
	if slices.Equal(have, want) {
		return false, nil
	}
	if err := q.DeleteZoneMail(ctx, id); err != nil {
		return false, err
	}
	for _, w := range want {
		if err := q.InsertZoneMail(ctx, db.InsertZoneMailParams{ZoneID: id, Name: w.Name, Type: w.Type, Data: w.Data}); err != nil {
			return false, err
		}
	}
	return true, nil
}

// putByItself brings all records up to date that a zone has by itself.
func putByItself(ctx context.Context, q *db.Queries, id uuid.UUID, domain string, records []zone.Record) (bool, error) {
	sites, err := putZoneSites(ctx, q, id, domain, records)
	if err != nil {
		return false, err
	}
	mail, err := putZoneMail(ctx, q, id, domain, records)
	return sites || mail, err
}

// mailRecordsOf are the records that a zone has by itself for mail.
func mailRecordsOf(ctx context.Context, q *db.Queries, id uuid.UUID) ([]zone.Record, error) {
	rows, err := q.ZoneMail(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]zone.Record, len(rows))
	for i, r := range rows {
		out[i] = zone.Record{Name: r.Name, Type: r.Type, TTL: zone.DefaultTTL, Data: r.Data}
	}
	zone.Sort(out)
	return out, nil
}

// syncMailZones brings the zones up to date that have, or have to have, records for
// a domain whose mail changed, or for all if the server got another name.
func (s *Service) syncMailZones(ctx context.Context, e jobs.Event) error {
	q := s.store.Queries()
	var ids []uuid.UUID
	if e.Type == EventMailChanged {
		id, ok := parseID(e.Subject)
		if !ok {
			return nil
		}
		d, err := q.GetMailDomain(ctx, id)
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if ids, err = q.ZonesAt(ctx, d.Name); err != nil {
			return err
		}
	} else {
		var err error
		if ids, err = q.ZonesWithMail(ctx); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error { return s.refreshZone(ctx, tx, q, id) }); err != nil {
			return err
		}
	}
	return nil
}

// relaySPF is what an SPF record needs for the relay by which the projects' mail goes
// out; nothing if it goes straight to others.
func relaySPF(ctx context.Context, q *db.Queries) ([]string, error) {
	r, err := setup.RelayOfProjects(ctx, q)
	if err != nil || r == nil {
		return nil, err
	}
	return r.SPF, nil
}

// mailRecordsWithin is for how long the DNS may take for all of a domain's records.
const mailRecordsWithin = 15 * time.Second

func (h mailHandler) ListMailRecords(ctx context.Context, req *hostingv1.ListMailRecordsRequest) (*hostingv1.ListMailRecordsResponse, error) {
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	q := h.s.store.Queries()
	d, err := q.GetMailDomain(ctx, id)
	if store.IsNotFound(err) || err == nil && d.RemovedAt != nil {
		return nil, errNoMailDomain
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain with mail", err)
	}
	node, err := q.NodeOfMailDomain(ctx, id)
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain's server", err)
	}
	host, why, err := mailServerOf(ctx, q, node)
	if err != nil {
		return nil, h.s.fail(ctx, "read a mail server's name", err)
	}
	if host == "" {
		return nil, noMailHere(ctx, why)
	}
	relay, err := relaySPF(ctx, q)
	if err != nil {
		return nil, h.s.fail(ctx, "read the relay's settings", err)
	}
	webmail, err := hasWebmail(ctx, q, node)
	if err != nil {
		return nil, h.s.fail(ctx, "read a server's roles", err)
	}
	out := &hostingv1.ListMailRecordsResponse{}
	wanted := post.Records(d.Name, host, relay, d.Selector, d.PublicKey, d.RefuseFakes, webmail)
	for _, w := range wanted {
		out.Records = append(out.Records, &hostingv1.MailRecord{Purpose: hostingv1.MailRecordPurpose(w.Purpose), Name: w.Name, Type: w.Type, Data: w.Data}) //nolint:gosec // a few
	}
	z, err := q.ZoneOfMail(ctx, id)
	if err != nil && !store.IsNotFound(err) {
		return nil, h.s.fail(ctx, "read a domain's zone", err)
	}
	if err == nil {
		out.Zone, out.ZoneUsed = z.Zone.Name, z.Zone.Leads == leadsHere || z.Zone.Leads == leadsPartly
		if err := h.inZone(ctx, q, z.Zone, post.Senders(host, relay), wanted, out.Records); err != nil {
			return nil, h.s.fail(ctx, "read a zone's records", err)
		}
	}
	h.lookUp(ctx, d.Name, host, relay, wanted, out.Records)
	return out, nil
}

// inZone says which of the records a zone here has by itself, and which of its own
// are in their place.
func (h mailHandler) inZone(ctx context.Context, q *db.Queries, z db.Zone, senders []string, wanted []post.Record, out []*hostingv1.MailRecord) error {
	records, err := zoneHandler(h).version(ctx, q, z.ID, z.Version)
	if err != nil {
		return err
	}
	itself, err := q.ZoneMail(ctx, z.ID)
	if err != nil {
		return err
	}
	for i, w := range wanted {
		name, ok := zone.Relative(z.Name, w.Name)
		if !ok {
			continue
		}
		out[i].ByItself = slices.Contains(itself, db.ZoneMailRow{Name: name, Type: w.Type, Data: w.Data})
		for _, r := range inTheWay(records, w, name) {
			out[i].InTheWay = append(out[i].InTheWay, r.Type+" "+r.Data)
			if w.Purpose == post.SPF && r.Type == "TXT" {
				out[i].Data = post.AddSPF(r.Data, senders)
			}
		}
	}
	return nil
}

// lookUp asks the DNS what others find.
func (h mailHandler) lookUp(ctx context.Context, domain, host string, relay []string, wanted []post.Record, out []*hostingv1.MailRecord) {
	ctx, cancel := context.WithTimeout(ctx, mailRecordsWithin)
	defer cancel()
	own, err := publicAddresses(ctx, h.s.store.Queries())
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	for i, w := range wanted {
		wg.Go(func() {
			state, found, err := h.find(ctx, domain, host, relay, w, own)
			if err != nil {
				h.s.log.DebugContext(ctx, "could not look for a record of a domain with mail", "name", w.Name, "error", err)
				return
			}
			out[i].State, out[i].Found = state, found
			if w.Purpose == post.SPF && out[i].InTheWay == nil && len(found) == 1 {
				out[i].Data = post.AddSPF(found[0], post.Senders(host, relay))
			}
		})
	}
	wg.Wait()
}

const (
	recordThere   = hostingv1.MailRecordState_MAIL_RECORD_STATE_THERE
	recordMissing = hostingv1.MailRecordState_MAIL_RECORD_STATE_MISSING
	recordOther   = hostingv1.MailRecordState_MAIL_RECORD_STATE_OTHER
)

// find looks for a record, and says what others find in its place.
func (h mailHandler) find(ctx context.Context, domain, host string, relay []string, w post.Record, own []netip.Addr) (state hostingv1.MailRecordState, found []string, err error) {
	dns := h.s.cfg.MX
	answer := func(ok bool, found []string, err error) (hostingv1.MailRecordState, []string, error) {
		switch {
		case err != nil && !post.NotThere(err):
			return 0, nil, err
		case ok:
			return recordThere, found, nil
		case len(found) == 0:
			return recordMissing, nil, nil
		}
		return recordOther, found, nil
	}
	texts := func(is func(string) bool) ([]string, error) {
		all, err := dns.LookupTXT(ctx, w.Name)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(slices.Clone(all), func(t string) bool { return !is(t) }), nil
	}
	switch w.Purpose {
	case post.MX:
		here, servers, err := h.s.mailLeads(ctx, domain, host)
		return answer(here && len(servers) > 0, servers, err)
	case post.SPF:
		found, err := texts(post.IsSPF)
		if err != nil || len(found) != 1 {
			return answer(false, found, err)
		}
		if len(relay) > 0 {
			// The relay's addresses are its provider's business.
			return answer(post.HasSenders(found[0], relay), found, nil)
		}
		// Mail goes out over IPv4 (ADR-0037, decision 19).
		for _, a := range own {
			if !a.Is4() {
				continue
			}
			ok, err := post.MaySend(ctx, dns, domain, a)
			if ctx.Err() != nil {
				return answer(false, nil, ctx.Err())
			}
			// One that others cannot use is another one.
			return answer(ok && err == nil, found, nil)
		}
		return answer(true, found, nil)
	case post.DKIM:
		found, err := texts(func(string) bool { return true })
		same := func(t string) bool { return strings.ReplaceAll(t, " ", "") == strings.ReplaceAll(w.Data, " ", "") }
		return answer(slices.ContainsFunc(found, same), found, err)
	case post.DMARC:
		found, err := texts(post.IsDMARC)
		return answer(len(found) == 1 && (!post.Refuses(w.Data) || post.Refuses(found[0])), found, err)
	case post.TLSReports:
		found, err := texts(post.IsTLSReports)
		return answer(len(found) == 1, found, err)
	case post.Settings, post.Webmail:
		addresses, err := h.s.cfg.Resolver.LookupNetIP(ctx, "ip", w.Name)
		ok := false
		for _, a := range addresses {
			found = append(found, a.Unmap().String())
			ok = ok || slices.Contains(own, a.Unmap())
		}
		return answer(ok, found, err)
	}
	f := strings.Fields(w.Data) // of the SRV record: 0 1 993 host1.example.net.
	labels := strings.SplitN(w.Name, ".", 3)
	_, list, err := dns.LookupSRV(ctx, strings.TrimPrefix(labels[0], "_"), strings.TrimPrefix(labels[1], "_"), labels[2])
	ok := false
	for _, r := range list {
		port := strconv.Itoa(int(r.Port))
		found = append(found, strings.TrimSuffix(r.Target, ".")+", port "+port)
		ok = ok || port == f[2] && strings.EqualFold(r.Target, f[3])
	}
	return answer(ok, found, err)
}

func (h mailHandler) ChangeMailRecords(ctx context.Context, req *hostingv1.ChangeMailRecordsRequest) (*hostingv1.ChangeMailRecordsResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	ip := auth.PeerAddr(ctx)
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, a, err := lockMailDomain(ctx, q, id)
		if err != nil {
			return err
		}
		host, why, err := mailServerOf(ctx, q, a.NodeID)
		if err != nil {
			return err
		}
		if host == "" {
			return noMailHere(ctx, why)
		}
		row, err := q.ZoneOfMail(ctx, id)
		if store.IsNotFound(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "the DNS of "+d.Name+" is not here: change the records at its provider")
		}
		if err != nil {
			return err
		}
		if row.Zone.AccountID != a.ID && !p.Can(auth.PermHostingManage) {
			// Of another project of the same customer, or the host's.
			return connect.NewError(connect.CodeFailedPrecondition, "the DNS of "+d.Name+" belongs to another project: change the records there")
		}
		z, zoneProject, err := lockZone(ctx, q, row.Zone.ID)
		if err != nil {
			return err
		}
		before, err := zoneHandler(h).version(ctx, q, z.ID, z.Version)
		if err != nil {
			return err
		}
		relay, err := relaySPF(ctx, q)
		if err != nil {
			return err
		}
		after := slices.Clone(before)
		// Webmail's record has nothing to change.
		for _, w := range post.Records(d.Name, host, relay, d.Selector, d.PublicKey, d.RefuseFakes, false) {
			name, _ := zone.Relative(z.Name, w.Name)
			switch {
			case w.Purpose == post.MX && req.GetMx():
				after = slices.DeleteFunc(after, func(r zone.Record) bool { return r.Type == "MX" && r.Name == name })
			case w.Purpose == post.SPF && req.GetSpf():
				for i, r := range after {
					if r.Type == "TXT" && r.Name == name && post.IsSPF(r.Data) {
						after[i].Data = post.AddSPF(r.Data, post.Senders(host, relay))
					}
				}
			}
		}
		added, removed := difference(before, after)
		if added+removed == 0 {
			return nil
		}
		return s.saveVersion(ctx, tx, q, z, after, added, removed, pgtype.Int4{}, &p.UserID, &ip,
			map[string]string{"name": z.Name, "project": zoneProject.Name, "for": "the mail of " + d.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a domain's records for its mail", err)
	}
	return &hostingv1.ChangeMailRecordsResponse{}, nil
}
