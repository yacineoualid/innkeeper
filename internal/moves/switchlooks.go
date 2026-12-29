// SPDX-License-Identifier: AGPL-3.0-only

package moves

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	movesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/moves/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// After a switch, the old server leads everybody on for as long as it stands. When it can be
// switched off depends on where the domains lead (ADR-0064, decisions 14 and 23), so somebody
// has to look, from time to time.

const (
	// looksEvery is the time between looks at what is due, lately for how long after a switch
	// an account is looked at often, and often and seldom are how often.
	looksEvery    = time.Minute
	lately        = 48 * time.Hour
	often, seldom = time.Hour, 12 * time.Hour
	// looksAtOnce is how many accounts are looked at in one go, and domainsAtOnce how many of
	// their domains at a time.
	looksAtOnce, domainsAtOnce = 20, 5
	// maxDomainsLooked bounds an account's domains.
	maxDomainsLooked = 100
)

// Watch looks where the domains of switched accounts lead, and writes second letters, until ctx
// ends. It is beside Run, as the DNS may take its time.
func (s *Service) Watch(ctx context.Context) {
	for {
		if err := errors.Join(s.looks(ctx), s.secondLetters(ctx)); err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look where domains lead", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.look:
		case <-time.After(looksEvery):
		}
	}
}

func (s *Service) wakeLooks() {
	select {
	case s.look <- struct{}{}:
	default:
	}
}

func (s *Service) looks(ctx context.Context) error {
	now := s.cfg.Now()
	ids, err := s.store.Queries().SwitchesToLookAt(ctx, db.SwitchesToLookAtParams{Lately: now.Add(-lately), Often: now.Add(-often), Seldom: now.Add(-seldom), Most: looksAtOnce})
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		errs = append(errs, s.lookAt(ctx, id))
	}
	return errors.Join(errs...)
}

// lookAt looks where the domains of an account lead.
func (s *Service) lookAt(ctx context.Context, id uuid.UUID) error {
	q := s.store.Queries()
	r, err := q.GetMove(ctx, id)
	if err != nil {
		return err
	}
	sw, err := q.GetSwitch(ctx, id)
	if err != nil {
		return err
	}
	f, err := s.facts(ctx, q, r.Move)
	if err != nil {
		return err
	}
	z, err := readZones(sw.Zones)
	if err != nil {
		return err
	}
	ends := hosting.Ends{MailHost: f.mailHost, Old: z.Names.Addresses, OldHosts: z.Names.Hosts}
	names := f.domains()
	before := map[string]hosting.DomainLook{}
	if sw.DomainsAt != nil { // otherwise somebody wants to know all of it now
		last, err := readLooks(sw.Domains)
		if err != nil {
			return err
		}
		for _, d := range last {
			before[d.Name] = d
		}
	}
	out, err := s.lookAtAll(ctx, f, names, ends, before)
	if err != nil {
		return err
	}
	b, err := json.Marshal(out)
	if err != nil {
		return err
	}
	what := ""
	switch changes, leaves := elsewhere(f, z, out); {
	case len(changes) > 0:
		what = letterRecords
	case len(leaves) > 0:
		what = letterNameServers
	}
	return q.SwitchDomains(ctx, db.SwitchDomainsParams{MoveID: id, Domains: b, LetterFor: what, Now: s.cfg.Now()})
}

// lookAtAll looks where some domains lead, some of them at a time. before is what was found the
// last time.
func (s *Service) lookAtAll(ctx context.Context, f facts, names []string, ends hosting.Ends, before map[string]hosting.DomainLook) ([]hosting.DomainLook, error) {
	if f.v4.IsValid() {
		ends.Here = append(ends.Here, f.v4)
	}
	if f.v6.IsValid() {
		ends.Here = append(ends.Here, f.v6)
	}
	out := make([]hosting.DomainLook, len(names))
	slots := make(chan struct{}, domainsAtOnce)
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			out[i] = s.cfg.Projects.LookAtDomain(ctx, n, f.hosts, slices.Contains(f.mail, n), ends, before[n])
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

// domains are those of an account that somebody registered, or could have.
func (f facts) domains() []string {
	var out []string
	for _, d := range f.manifest.Domains {
		if d.Kind != cpmove.DomainSub && !strings.HasPrefix(d.Name, "*.") && len(out) < maxDomainsLooked {
			out = append(out, d.Name)
		}
	}
	return out
}

func readLooks(b []byte) ([]hosting.DomainLook, error) {
	if len(b) == 0 {
		return nil, nil
	}
	var out []hosting.DomainLook
	return out, json.Unmarshal(b, &out)
}

var places = map[hosting.Place]movesv1.DomainPlace{
	hosting.PlaceHere: movesv1.DomainPlace_DOMAIN_PLACE_HERE, hosting.PlaceOld: movesv1.DomainPlace_DOMAIN_PLACE_OLD,
	hosting.PlaceElse: movesv1.DomainPlace_DOMAIN_PLACE_ELSE, hosting.PlaceNone: movesv1.DomainPlace_DOMAIN_PLACE_NONE,
}

func domainMessages(all []hosting.DomainLook, mail []string) []*movesv1.SwitchDomain {
	var out []*movesv1.SwitchDomain
	for _, d := range all {
		out = append(out, &movesv1.SwitchDomain{
			Name: d.Name, Servers: places[d.Servers], NameServers: d.NameServers, Web: places[d.Web], HasMail: slices.Contains(mail, d.Name), Mail: places[d.Mail],
		})
	}
	return out
}

// LookAgain implements movesv1connect.SwitchServiceHandler.
func (s switches) LookAgain(ctx context.Context, req *movesv1.LookAgainRequest) (*movesv1.LookAgainResponse, error) {
	ids, err := moveIDs(req.GetIds())
	if err != nil {
		return nil, err
	}
	again, err := s.store.Queries().LookAgainAtDomains(ctx, ids)
	if err != nil {
		return nil, s.fail(ctx, "look again where domains lead", err)
	}
	s.wakeLooks()
	return &movesv1.LookAgainResponse{Ids: texts(again)}, nil
}

// need says who still needs an old server.
func (s *Service) need(ctx context.Context, q *db.Queries, server uuid.UUID) (*movesv1.OldServerNeed, error) {
	n, err := q.WhoNeedsOldServer(ctx, &server)
	if err != nil {
		return nil, err
	}
	out := &movesv1.OldServerNeed{Accounts: uint32(n.NotLive), Led: uint32(n.Led)} //nolint:gosec // counts
	last, err := q.LastLedVisitor(ctx, &server)
	if err != nil && !store.IsNotFound(err) {
		return nil, err
	}
	out.LedAt = timeOf(last)
	rows, err := q.DomainsOfOldServer(ctx, server)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		switch {
		case r.LetterAt != nil:
		case r.LetterFor == letterRecords:
			out.UntoldRecords = append(out.UntoldRecords, r.MoveID.String())
		case r.LetterFor == letterNameServers:
			out.UntoldNameServers = append(out.UntoldNameServers, r.MoveID.String())
		}
		all, err := readLooks(r.Domains)
		if err != nil {
			return nil, err
		}
		for _, d := range all {
			out.Domains++
			if d.Servers == hosting.PlaceOld {
				out.OnItsNameServers++
			}
			if d.Web == hosting.PlaceOld || d.Mail == hosting.PlaceOld {
				out.LeadingThere++
			}
		}
	}
	return out, nil
}

// CountWritten implements movesv1connect.SwitchServiceHandler.
func (s switches) CountWritten(ctx context.Context, req *movesv1.CountWrittenRequest) (*movesv1.CountWrittenResponse, error) {
	r, err := s.row(ctx, req.GetId())
	if err != nil {
		return nil, err
	}
	q, m := s.store.Queries(), r.Move
	sw, err := q.GetSwitch(ctx, m.ID)
	if err != nil && !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read a switch", err)
	}
	if !sw.Here || sw.SwitchedAt == nil || m.AccountID == nil || r.ProjectRemoved {
		return nil, precondition("the account was not switched over")
	}
	boxes, err := q.ProjectMailboxes(ctx, *m.AccountID)
	if err != nil {
		return nil, s.fail(ctx, "list the mailboxes of a project", err)
	}
	ask := &agentv1.CountWrittenRequest{Account: r.ProjectName, SinceUnix: sw.SwitchedAt.Unix()}
	for _, b := range boxes {
		ask.Mailboxes = append(ask.Mailboxes, b.ID.String())
	}
	resp, err := s.cfg.Ask(ctx, m.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CountWritten{CountWritten: ask}}, 0)
	if err := answered(resp, err); err != nil {
		return nil, s.fail(ctx, "count what was written into a project", err)
	}
	got := resp.GetCountWritten()
	out := &movesv1.CountWrittenResponse{Since: timestamppb.New(*sw.SwitchedAt), Files: got.GetFiles(), Examples: got.GetExamples(), Databases: got.GetDatabases()}
	for i, b := range boxes {
		if i < len(got.GetMessages()) && got.GetMessages()[i] > 0 {
			out.Mailboxes = append(out.Mailboxes, &movesv1.WrittenMailbox{Address: b.Address, Messages: got.GetMessages()[i]})
		}
	}
	return out, nil
}

// elsewhere are the changes that somebody else has to make in the DNS of an account's domains,
// by the domain, and the domains that have to leave the old server's name servers.
func elsewhere(f facts, z zoned, looks []hosting.DomainLook) (changes map[string][]oldserver.Change, leaves []string) {
	changes = map[string][]oldserver.Change{}
	for _, d := range looks {
		switch d.Servers {
		case hosting.PlaceHere:
			continue
		case hosting.PlaceOld:
			leaves = append(leaves, d.Name)
			continue
		}
		if c := changesIn(f, z, d); len(c) > 0 {
			changes[d.Name] = c
		}
	}
	return changes, leaves
}

// changesIn are those in the DNS of one domain, by the records that were found.
func changesIn(f facts, z zoned, d hosting.DomainLook) []oldserver.Change {
	zone := oldserver.Zone{Name: d.Name}
	for _, r := range d.Found {
		zone.Records = append(zone.Records, oldserver.Record{Name: r.Name, Type: r.Type, TTL: r.TTL, Data: r.Data})
	}
	// The keys of its mail are looked for by nobody here: they are only named if its mail
	// comes here.
	return zone.Changes(f.target(z.Names, z.mailHere(f)))
}
