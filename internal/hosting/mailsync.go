// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	nodev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/node/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// mailRoles are the roles that a server with mail has. In P2 one server has them
// all, for its own projects (ADR-0037).
var mailRoles = []string{"mail-mx", "mail-store", "mail-out"}

// mailServerOf returns the name of a server's mail server, or says why it can have
// none.
func mailServerOf(ctx context.Context, q *db.Queries, node uuid.UUID) (host, why string, err error) {
	n, err := q.GetNode(ctx, node)
	if err != nil {
		return "", "", err
	}
	for _, r := range mailRoles {
		if !slices.Contains(n.Roles, r) {
			return "", "the server " + n.Name + " takes no mail: it lacks one of the roles Mail in, Mailboxes and Mail out", nil
		}
	}
	if slices.Contains(n.Roles, "control") {
		if host, err = setup.Hostname(ctx, q); err != nil {
			return "", "", err
		}
	} else {
		facts := &nodev1.NodeFacts{}
		_ = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(n.Facts, facts) // as nodes does
		host = facts.GetHostname()
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !isDomain(host) {
		return "", "the server has no host name of its own, such as host1.example.com, which mail needs: give it one in Settings, under Server identity", nil
	}
	return host, "", nil
}

// hasWebmail reports whether the domains on a server have webmail: its web server runs it
// (ADR-0039).
func hasWebmail(ctx context.Context, q *db.Queries, node uuid.UUID) (bool, error) {
	n, err := q.GetNode(ctx, node)
	return slices.Contains(n.Roles, "web"), err
}

func isDomain(name string) bool {
	clean, err := zone.CheckDomain(name)
	return err == nil && clean == name
}

// MailHost is the name of a server's mail server; empty if none of its projects
// has mail, or it can have none.
func MailHost(ctx context.Context, q *db.Queries, node uuid.UUID) (string, error) {
	domains, err := q.MailDomainsOnNode(ctx, node)
	if err != nil || len(domains) == 0 {
		return "", err
	}
	host, _, err := mailServerOf(ctx, q, node)
	return host, err
}

const (
	// mailLookEvery is how often Innkeeper sees which domains' mail it has to ask
	// about. One that leads elsewhere yet is asked about as often, for the first
	// days, and all others each hour (ADR-0037, decision 6).
	mailLookEvery = time.Minute
	mailLookSoon  = 5 * time.Minute
	mailLookAfter = time.Hour
	mailNewFor    = 7 * 24 * time.Hour
)

// mailLeads says where a domain's mail goes: to the servers of its MX record, the
// first choice first, or without one to the domain's own address.
func (s *Service) mailLeads(ctx context.Context, name, host string) (here bool, servers []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	own, err := publicAddresses(ctx, s.store.Queries())
	if err != nil {
		return false, nil, err
	}
	isOwn := func(server string) (bool, error) {
		if strings.EqualFold(server, host) {
			return true, nil
		}
		found, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", server)
		if err != nil && !post.NotThere(err) {
			return false, err
		}
		return slices.ContainsFunc(found, func(a netip.Addr) bool { return slices.Contains(own, a.Unmap()) }), nil
	}
	list, err := s.cfg.MX.LookupMX(ctx, name)
	if err != nil && !post.NotThere(err) {
		return false, nil, err
	}
	if len(list) == 0 {
		// Then mail goes to the domain's own address (RFC 5321, 5.1).
		here, err := isOwn(name)
		return here, nil, err
	}
	slices.SortStableFunc(list, func(a, b *net.MX) int { return int(a.Pref) - int(b.Pref) })
	for _, m := range list {
		server := strings.ToLower(strings.TrimSuffix(m.Host, "."))
		servers = append(servers, server)
		if m.Pref != list[0].Pref || server == "" || here {
			continue // "." says that the domain takes no mail
		}
		if here, err = isOwn(server); err != nil {
			return false, nil, err
		}
	}
	return here, servers, nil
}

// lookAtMail asks where a domain's mail leads and keeps what the DNS says.
func (s *Service) lookAtMail(ctx context.Context, id uuid.UUID, name, before string) error {
	q := s.store.Queries()
	node, err := q.NodeOfMailDomain(ctx, id)
	if err != nil {
		return err
	}
	host, _, err := mailServerOf(ctx, q, node)
	if err != nil {
		return err
	}
	here, servers, err := s.mailLeads(ctx, name, host)
	if err != nil {
		if ctx.Err() == nil {
			err = errors.Join(err, q.MailDomainLookFailed(ctx, db.MailDomainLookFailedParams{ID: id, Now: s.cfg.Now()}))
		}
		return err
	}
	leads := mailNotYet
	switch {
	case here:
		leads = mailHere
	case before == mailHere || before == mailNoLonger:
		leads = mailNoLonger
	}
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if err := q.MailDomainLookedAt(ctx, db.MailDomainLookedAtParams{ID: id, Leads: leads, FoundServers: nonNil(servers), Now: s.cfg.Now()}); err != nil || leads == before {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventMailChanged, Subject: id.String()})
	})
}

// watchMail looks from time to time where the domains' mail leads, until ctx ends.
func (s *Service) watchMail(ctx context.Context) {
	t := time.NewTicker(mailLookEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.lookAtAllMail(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look where the domains' mail leads", "error", err)
		}
	}
}

func (s *Service) lookAtAllMail(ctx context.Context) error {
	now := s.cfg.Now()
	list, err := s.store.Queries().MailDomainsToLookAt(ctx, db.MailDomainsToLookAtParams{
		Before: now.Add(-mailLookAfter), Soon: now.Add(-mailLookSoon), NewSince: now.Add(-mailNewFor),
	})
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	places := make(chan struct{}, zonesAtOnce)
	for _, d := range list {
		places <- struct{}{}
		wg.Go(func() {
			defer func() { <-places }()
			if err := s.lookAtMail(ctx, d.ID, d.Name, d.Leads); err != nil && ctx.Err() == nil {
				s.log.DebugContext(ctx, "could not ask where a domain's mail leads", "domain", d.Name, "error", err)
			}
		})
	}
	wg.Wait()
	return nil
}

func (h mailHandler) LookAtMailDomain(ctx context.Context, req *hostingv1.LookAtMailDomainRequest) (*hostingv1.LookAtMailDomainResponse, error) {
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	d, err := h.s.store.Queries().GetMailDomain(ctx, id)
	if store.IsNotFound(err) || err == nil && d.RemovedAt != nil {
		return nil, errNoMailDomain
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain with mail", err)
	}
	if d.LookedAt == nil || h.s.cfg.Now().Sub(*d.LookedAt) >= lookAgainAfter {
		if err := h.s.lookAtMail(ctx, id, d.Name, d.Leads); err != nil {
			h.s.log.InfoContext(ctx, "could not look where a domain's mail leads", "domain", d.Name, "error", err)
			return nil, connect.NewError(connect.CodeFailedPrecondition, "the DNS did not say where the mail of "+d.Name+" leads. Try again in a while")
		}
	}
	all, err := h.domain(ctx, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.LookAtMailDomainResponse{Domain: all.GetDomains()[0]}, nil
}

// syncMail brings a domain's mail to its project's server, or takes it from there
// once it is removed.
func (s *Service) syncMail(ctx context.Context, e jobs.Event) error {
	id, ok := parseID(e.Subject)
	if !ok {
		s.log.WarnContext(ctx, "ignored a mail event without an ID", "subject", e.Subject)
		return nil
	}
	q := s.store.Queries()
	node, err := q.NodeOfMailDomain(ctx, id)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.placeMail(ctx, node, id); err != nil {
		return err
	}
	// One that never reached a server is gone at once.
	return q.MarkMailDomainDeleted(ctx, db.MarkMailDomainDeletedParams{ID: id, Now: s.cfg.Now()})
}

// syncMailServers is for what all mail servers know besides: their names, who may
// send, and the relay.
func (s *Service) syncMailServers(ctx context.Context, _ jobs.Event) error {
	list, err := s.store.Queries().ListNodes(ctx, false)
	if err != nil {
		return err
	}
	for _, n := range list {
		if err := s.placeMail(ctx, n.ID); err != nil {
			return err
		}
	}
	return nil
}

// SyncMail brings all mail to a server that connects.
func (s *Service) SyncMail(ctx context.Context, node uuid.UUID) error {
	q := s.store.Queries()
	want, err := q.MailDomainsOnNode(ctx, node)
	if err != nil {
		return err
	}
	have, err := q.MailObjectsOnNode(ctx, node)
	if err != nil {
		return err
	}
	return s.placeMail(ctx, node, slices.Concat(want, have)...)
}

// placeMail brings a server's desired state up to date for its mail server and
// some domains, which it reads under the server's lock.
func (s *Service) placeMail(ctx context.Context, node uuid.UUID, domains ...uuid.UUID) error {
	changed := false
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		removed, err := nodes.LockNode(ctx, q, node)
		if err != nil || removed {
			return err
		}
		spec, err := s.mailServerSpec(ctx, q, node)
		if err != nil {
			return fmt.Errorf("the mail server: %w", err)
		}
		// The server first, as nothing works without.
		if changed, err = s.putObject(ctx, q, node, post.ServerKind, node, 1, spec); err != nil {
			return err
		}
		for _, id := range domains {
			spec, generation, err := s.mailDomainSpec(ctx, q, node, id, spec != nil)
			if err != nil {
				return fmt.Errorf("mail domain %s: %w", id, err)
			}
			put, err := s.putObject(ctx, q, node, post.DomainKind, id, generation, spec)
			if err != nil {
				return err
			}
			changed = changed || put
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("bring mail to server %s: %w", node, err)
	}
	if changed {
		s.nodes.Notify(node)
	}
	return nil
}

// putObject writes an object if it is another one than the server has, or its
// tombstone if want is nil.
func (s *Service) putObject(ctx context.Context, q *db.Queries, node uuid.UUID, kind string, id uuid.UUID, generation int64, want *agentv1.DesiredObject) (bool, error) {
	row, err := q.GetNodeObject(ctx, db.GetNodeObjectParams{NodeID: node, Kind: kind, ObjectID: id})
	if err != nil && !store.IsNotFound(err) {
		return false, err
	}
	have := &agentv1.DesiredObject{}
	placed := err == nil
	if placed {
		if err := proto.Unmarshal(row.Spec, have); err != nil {
			return false, err
		}
	}
	if want == nil {
		if !placed || row.Deleted {
			return false, nil
		}
		return nodes.Put(ctx, q, node, nodes.Object{Kind: kind, ID: id, Generation: max(row.Generation+1, generation), Deleted: true, Spec: have})
	}
	if placed && (row.Deleted || !proto.Equal(have, want)) {
		generation = max(generation, row.Generation+1)
	} else if placed {
		generation = max(generation, row.Generation)
	}
	return nodes.Put(ctx, q, node, nodes.Object{Kind: kind, ID: id, Generation: generation, Spec: want})
}

func mailSealAAD(node uuid.UUID) []byte { return []byte("mail-server-seal/" + node.String()) }

// mailServerSpec is a server's mail server, or nil if none of its projects has
// mail or it can have none.
func (s *Service) mailServerSpec(ctx context.Context, q *db.Queries, node uuid.UUID) (*agentv1.DesiredObject, error) {
	domains, err := q.MailDomainsOnNode(ctx, node)
	if err != nil || len(domains) == 0 {
		return nil, err
	}
	host, why, err := mailServerOf(ctx, q, node)
	if err != nil || why != "" {
		return nil, err
	}
	spec := &agentv1.MailServerSpec{Host: host}
	if spec.Webmail, err = hasWebmail(ctx, q, node); err != nil {
		return nil, err
	}
	if spec.LookForSpam, err = q.LooksForSpam(ctx, node); err != nil {
		return nil, err
	}
	if spec.Contact, err = setup.ACMEEmail(ctx, q); err != nil {
		return nil, err
	}
	m, err := q.GetMailServer(ctx, node)
	if store.IsNotFound(err) {
		seal, serr := containerHandler{s}.seal(rand.Text(), mailSealAAD(node))
		if serr != nil {
			return nil, serr
		}
		m.Seal = seal
		err = q.InsertMailServer(ctx, db.InsertMailServerParams{NodeID: node, Seal: seal, Now: s.cfg.Now()})
	}
	if err != nil {
		return nil, err
	}
	spec.Seal = &agentv1.SealedValue{Sealed: m.Seal, Aad: mailSealAAD(node)}
	relay, err := setup.RelayOfProjects(ctx, q)
	if err != nil {
		return nil, err
	}
	if relay != nil {
		spec.Relay = &agentv1.MailRelay{Host: relay.Host, Port: relay.Port, User: relay.User}
		if len(relay.Password) > 0 {
			spec.Relay.Password = &agentv1.SealedValue{Sealed: relay.Password, Aad: relay.AAD}
		}
	}
	projects, err := q.MailProjectsOnNode(ctx, node)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		most, err := recipientsAnHour(ctx, q, p.ID)
		if err != nil {
			return nil, err
		}
		m := &agentv1.MailProject{Account: p.Name, Uid: uint32(p.Uid), RecipientsAnHour: most} //nolint:gosec // in the range of projects
		if isNew, err := plans.Newcomer(ctx, q, p.ID); err != nil {
			return nil, err
		} else if isNew {
			m.TogetherAnHour = most
		}
		spec.Projects = append(spec.Projects, m)
	}
	if spec.LetGo, err = s.letGo(ctx, q, node); err != nil {
		return nil, err
	}
	return &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_MailServer{MailServer: spec}}, nil
}

// mailDomainSpec is a domain as its server gets it, or nil if it is not to have it.
func (s *Service) mailDomainSpec(ctx context.Context, q *db.Queries, node, id uuid.UUID, served bool) (*agentv1.DesiredObject, int64, error) {
	d, err := q.GetMailDomain(ctx, id)
	if store.IsNotFound(err) {
		return nil, 0, nil
	}
	if err != nil || d.RemovedAt != nil || !served {
		return nil, d.Generation, err
	}
	a, err := q.GetHostingAccount(ctx, d.AccountID)
	if err != nil || a.RemovedAt != nil || a.NodeID != node {
		return nil, d.Generation, err
	}
	if waits, err := waiting(ctx, q, a.CustomerID); err != nil || waits.of(d.Name) != nil {
		return nil, d.Generation, err // nobody has shown that it is theirs
	}
	spec := &agentv1.MailDomainSpec{
		Name: d.Name, Account: a.Name, Uid: uint32(a.Uid), Receives: d.Leads == mailHere, Rest: d.Rest, //nolint:gosec // in the range of projects
		Selector: d.Selector, Key: &agentv1.SealedValue{Sealed: d.PrivateKey, Aad: domainKeyAAD(d.ID, d.Selector)},
	}
	one := []uuid.UUID{id}
	boxes, err := q.MailboxesOfDomains(ctx, one)
	if err != nil {
		return nil, 0, err
	}
	passwords, err := q.MailPasswordsOfDomains(ctx, one)
	if err != nil {
		return nil, 0, err
	}
	hashes := map[uuid.UUID][]string{}
	for _, p := range passwords {
		hashes[p.MailboxID] = append(hashes[p.MailboxID], p.Hash)
	}
	for _, b := range boxes {
		spec.Mailboxes = append(spec.Mailboxes, &agentv1.MailboxSpec{
			Id: b.ID.String(), Name: b.Name, SizeBytes: clampSize(b.SizeBytes), PasswordHashes: hashes[b.ID],
			JunkFrom: post.JunkFrom[b.SpamLevel], Allow: b.AllowFrom, Block: b.BlockFrom,
		})
	}
	addresses, err := q.MailAddressesOfDomains(ctx, one)
	if err != nil {
		return nil, 0, err
	}
	for _, x := range addresses {
		spec.Addresses = append(spec.Addresses, &agentv1.MailAddressSpec{Name: x.Name, To: x.LeadsTo})
	}
	return &agentv1.DesiredObject{Spec: &agentv1.DesiredObject_MailDomain{MailDomain: spec}}, d.Generation, nil
}

func (s *Service) mailDomainDeleted(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	return q.MarkMailDomainDeleted(ctx, db.MarkMailDomainDeletedParams{ID: id, Now: now})
}
