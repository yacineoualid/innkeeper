// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1/hostingv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// EventMailChanged is published when a domain's mail changes: the domain itself,
// a mailbox, a password or an address. Its subject is the domain's ID.
const EventMailChanged = "hosting.mail_changed"

var (
	errNoMailDomain = connect.NewError(connect.CodeNotFound, "no domain with mail has this ID, or it was removed")
	errNoMailbox    = connect.NewError(connect.CodeNotFound, "no mailbox has this ID, or it was removed")
	errNoPassword   = connect.NewError(connect.CodeNotFound, "the mailbox has no password with this ID")
	errNoAddress    = connect.NewError(connect.CodeNotFound, "the domain has no address with this ID")
)

// maxMailPasswordName is how long the name of a password may be.
const maxMailPasswordName = 60

// firstPassword is the name of a mailbox's first password if nobody says another.
const firstPassword = "First password"

// How a domain's mail leads here, in the database.
const (
	mailNotYet   = "not_yet"
	mailHere     = "used"
	mailNoLonger = "no_longer"
)

var mailUses = map[string]hostingv1.MailUse{
	mailNotYet: hostingv1.MailUse_MAIL_USE_NOT_YET, mailHere: hostingv1.MailUse_MAIL_USE_USED, mailNoLonger: hostingv1.MailUse_MAIL_USE_NO_LONGER,
}

// mailHandler serves innkeeper.hosting.v1.MailService. Each change is in a
// transaction that has the project and the domain locked, with an audit event and
// EventMailChanged; a job then brings the domain to the project's server.
type mailHandler struct{ s *Service }

var _ hostingv1connect.MailServiceHandler = mailHandler{}

func domainKeyAAD(id uuid.UUID, selector string) []byte {
	return []byte("mail-domain-key/" + id.String() + "/" + selector)
}

func (h mailHandler) ListMail(ctx context.Context, req *hostingv1.ListMailRequest) (*hostingv1.ListMailResponse, error) {
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	q := h.s.store.Queries()
	a, err := q.GetHostingAccount(ctx, project)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return nil, errNoProject
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a project", err)
	}
	out := &hostingv1.ListMailResponse{UsualSizeBytes: post.UsualSize}
	host, why, err := mailServerOf(ctx, q, a.NodeID)
	if err != nil {
		return nil, h.s.fail(ctx, "read a mail server's name", err)
	}
	p, _ := auth.PrincipalFrom(ctx)
	out.Server = host
	if why != "" {
		if out.Why = "Your host has no mail here."; p != nil && p.Can(auth.PermHostingRead) {
			out.Why = why
		}
	}
	var report *agentv1.MailServerReport
	if out.ServerState, out.ServerMessage, report, err = mailServerState(ctx, q, a.NodeID); err != nil {
		return nil, h.s.fail(ctx, "read how a mail server is", err)
	}
	if out.Stopped, err = h.stopped(ctx, q, a, report); err != nil {
		return nil, h.s.fail(ctx, "read which senders are stopped", err)
	}
	if out.LooksForSpam, err = q.LooksForSpam(ctx, a.NodeID); err != nil {
		return nil, h.s.fail(ctx, "read whether a server looks for spam", err)
	}
	if out.Webmail, err = hasWebmail(ctx, q, a.NodeID); err != nil {
		return nil, h.s.fail(ctx, "read a server's roles", err)
	}
	out.MayOpen = out.Webmail && mayOpen(p, a)
	rows, err := q.ListMailDomains(ctx, db.ListMailDomainsParams{AccountID: project})
	if err != nil {
		return nil, h.s.fail(ctx, "list domains with mail", err)
	}
	if err := h.fill(ctx, q, rows, out); err != nil {
		return nil, err
	}
	waits, err := waiting(ctx, q, a.CustomerID)
	if err != nil {
		return nil, h.s.fail(ctx, "read what somebody has to show", err)
	}
	for _, d := range out.GetDomains() {
		d.Proof = waits.proof(d.GetName())
	}
	return out, nil
}

// fill adds domains with all that they have to an answer.
func (h mailHandler) fill(ctx context.Context, q *db.Queries, rows []db.ListMailDomainsRow, out *hostingv1.ListMailResponse) error {
	ids, uses := make([]uuid.UUID, len(rows)), map[string]*agentv1.MailboxUse{}
	at := map[uuid.UUID]*timestamppb.Timestamp{}
	watched, used := map[uuid.UUID]string{}, map[string]string{} // since when, and the last days
	for i, r := range rows {
		ids[i] = r.MailDomain.ID
		out.Domains = append(out.Domains, mailDomainMessage(r))
		report := &agentv1.MailDomainReport{}
		if err := proto.Unmarshal(r.Report, report); err != nil {
			return h.s.fail(ctx, "read how much mail there is", err)
		}
		for _, u := range report.GetMailboxes() {
			uses[u.GetId()] = u
			for _, p := range u.GetPasswords() {
				used[u.GetId()+" "+p.GetPassword()] = p.GetDay()
			}
		}
		watched[r.MailDomain.ID] = report.GetWatchedSince()
		at[r.MailDomain.ID] = report.GetCountedAt()
	}
	boxes, err := q.MailboxesOfDomains(ctx, ids)
	if err != nil {
		return h.s.fail(ctx, "list mailboxes", err)
	}
	passwords, err := q.MailPasswordsOfDomains(ctx, ids)
	if err != nil {
		return h.s.fail(ctx, "list mail passwords", err)
	}
	domain := map[uuid.UUID]uuid.UUID{}
	for _, b := range boxes {
		domain[b.ID] = b.DomainID
	}
	of := map[uuid.UUID][]*hostingv1.MailPassword{}
	for _, p := range passwords {
		m := &hostingv1.MailPassword{Id: p.ID.String(), Name: p.Name, CreatedAt: timestamppb.New(p.CreatedAt), LastUsedOn: used[p.MailboxID.String()+" "+post.PasswordKey(p.Hash)]}
		if since := watched[domain[p.MailboxID]]; since != "" && m.GetLastUsedOn() == "" {
			m.UnusedSince = max(since, p.CreatedAt.UTC().Format(time.DateOnly))
		}
		of[p.MailboxID] = append(of[p.MailboxID], m)
	}
	rowsOfFetches, err := q.MailFetchesOfDomains(ctx, ids)
	if err != nil {
		return h.s.fail(ctx, "list the mail that is fetched", err)
	}
	fetches := map[uuid.UUID]*hostingv1.MailFetch{}
	for _, f := range rowsOfFetches {
		fetches[f.MailboxID] = mailFetchMessage(f)
	}
	for _, b := range boxes {
		m := &hostingv1.Mailbox{
			Id: b.ID.String(), DomainId: b.DomainID.String(), Address: b.Name + "@" + b.Domain, SizeBytes: uint64(b.SizeBytes), //nolint:gosec // positive
			Passwords: of[b.ID], CreatedAt: timestamppb.New(b.CreatedAt),
			Filter: &hostingv1.MailFilter{Level: spamLevels[b.SpamLevel], Allow: b.AllowFrom, Block: b.BlockFrom}, Fetch: fetches[b.ID],
		}
		if u := uses[m.GetId()]; u != nil {
			m.UsedBytes, m.Messages, m.CountedAt = u.GetBytes(), u.GetMessages(), at[b.DomainID]
		}
		out.Mailboxes = append(out.Mailboxes, m)
	}
	addresses, err := q.MailAddressesOfDomains(ctx, ids)
	if err != nil {
		return h.s.fail(ctx, "list mail addresses", err)
	}
	for _, a := range addresses {
		out.Addresses = append(out.Addresses, &hostingv1.MailAddress{Id: a.ID.String(), DomainId: a.DomainID.String(), Address: a.Name + "@" + a.Domain, To: a.LeadsTo})
	}
	return nil
}

func mailDomainMessage(r db.ListMailDomainsRow) *hostingv1.MailDomain {
	d := r.MailDomain
	m := &hostingv1.MailDomain{
		Id: d.ID.String(), ProjectId: d.AccountID.String(), Name: d.Name, State: hostingv1.MailState_MAIL_STATE_APPLYING,
		Use: mailUses[d.Leads], FoundServers: d.FoundServers, Rest: d.Rest, CreatedAt: timestamppb.New(d.CreatedAt),
	}
	if d.LookedAt != nil {
		m.LookedAt = timestamppb.New(*d.LookedAt)
	}
	switch {
	case r.State == "failed" || r.State == "degraded":
		m.State, m.Message = hostingv1.MailState_MAIL_STATE_FAILED, r.Message
	case r.Current && r.State == "ready":
		m.State = hostingv1.MailState_MAIL_STATE_READY
	}
	return m
}

// noMailHere says why a server can have no mail. The reason names the server, so it
// is for the staff.
func noMailHere(ctx context.Context, why string) error {
	if p, _ := auth.PrincipalFrom(ctx); p == nil || !p.Can(auth.PermHostingRead) {
		why = "your host has no mail here"
	}
	return connect.NewError(connect.CodeFailedPrecondition, why)
}

// domain reads a single domain with all that it has.
func (h mailHandler) domain(ctx context.Context, id uuid.UUID) (*hostingv1.ListMailResponse, error) {
	q := h.s.store.Queries()
	rows, err := q.ListMailDomains(ctx, db.ListMailDomainsParams{ID: id})
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain with mail", err)
	}
	if len(rows) != 1 {
		return nil, errNoMailDomain
	}
	out := &hostingv1.ListMailResponse{}
	return out, h.fill(ctx, q, rows, out)
}

func (h mailHandler) mailbox(ctx context.Context, domain, id uuid.UUID) (*hostingv1.Mailbox, error) {
	all, err := h.domain(ctx, domain)
	if err != nil {
		return nil, err
	}
	for _, m := range all.GetMailboxes() {
		if m.GetId() == id.String() {
			return m, nil
		}
	}
	return nil, errNoMailbox
}

// mailChange is a change of a domain's mail, with the domain and its project locked.
type mailChange struct {
	q       *db.Queries
	by      uuid.UUID
	now     time.Time
	project db.HostingAccount
	domain  db.MailDomain
}

// change runs a change, writes it down, and has the server get it.
func (h mailHandler) change(ctx context.Context, what string, domain uuid.UUID, do func(mailChange) (audit.Event, error)) error {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		d, a, err := lockMailDomain(ctx, q, domain)
		if err != nil {
			return err
		}
		e, err := do(mailChange{q: q, by: p.UserID, now: now, project: a, domain: d})
		if err != nil {
			return err
		}
		if e.Action == "" {
			return nil // nothing changed
		}
		if err := q.TouchMailDomain(ctx, db.TouchMailDomainParams{ID: domain, Now: now}); err != nil {
			return err
		}
		e.ActorUserID, e.ActorIP = &p.UserID, &ip
		if e.TargetType == "" {
			e.TargetType, e.TargetID = "mail_domain", domain.String()
		}
		if e.Details == nil {
			e.Details = map[string]string{}
		}
		e.Details["domain"], e.Details["project"] = d.Name, a.Name
		if _, err := audit.Append(ctx, q, now, e); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventMailChanged, Subject: domain.String()})
	})
	if err != nil {
		return s.fail(ctx, what, err)
	}
	return nil
}

func lockMailDomain(ctx context.Context, q *db.Queries, id uuid.UUID) (db.MailDomain, db.HostingAccount, error) {
	d, err := q.GetMailDomain(ctx, id)
	if store.IsNotFound(err) || err == nil && d.RemovedAt != nil {
		return d, db.HostingAccount{}, errNoMailDomain
	}
	if err != nil {
		return d, db.HostingAccount{}, err
	}
	a, err := lockProject(ctx, q, d.AccountID)
	if err != nil {
		return d, a, err
	}
	d, err = q.LockMailDomain(ctx, id)
	if store.IsNotFound(err) || err == nil && d.RemovedAt != nil {
		return d, a, errNoMailDomain
	}
	return d, a, err
}

func (h mailHandler) AddMailDomain(ctx context.Context, req *hostingv1.AddMailDomainRequest) (*hostingv1.AddMailDomainResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	name, err := zone.CheckDomain(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "domain: "+err.Error())
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	key, err := post.NewKey(now)
	if err != nil {
		return nil, s.fail(ctx, "make a domain's key", err)
	}
	if err := s.claim(ctx, project, domainForMail, name); err != nil {
		return nil, s.fail(ctx, "see whose a domain is", err)
	}
	id := uuid.New()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, project)
		if err != nil {
			return err
		}
		host, why, err := mailServerOf(ctx, q, a.NodeID)
		switch {
		case err != nil:
			return err
		case why != "":
			return noMailHere(ctx, why)
		case name == strings.ToLower(host):
			return connect.NewError(connect.CodeInvalidArgument, "this is the name of the mail server itself")
		}
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.MailDomains: 1}); err != nil {
			return err
		}
		if _, err := s.mayHaveDomain(ctx, q, a, name, req.GetBesideOthers(), domainForMail); err != nil {
			return err
		}
		if err := s.claimed(ctx, q, a, name, domainForMail, now); err != nil {
			return err
		}
		return h.insertDomain(ctx, tx, q, a, id, name, key, &p.UserID, ip, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "add a domain with mail", err)
	}
	// Where its mail is now, for whoever waits for the page. If the DNS does not
	// answer, it is asked again soon.
	if err := s.lookAtMail(ctx, id, name, ""); err != nil {
		s.log.InfoContext(ctx, "could not look where a domain's mail leads", "domain", name, "error", err)
	}
	all, err := h.domain(ctx, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.AddMailDomainResponse{Domain: all.GetDomains()[0]}, nil
}

// insertDomain adds a domain with mail to a project that is locked. The caller knows
// that the project may have it.
func (h mailHandler) insertDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, id uuid.UUID, name string, key post.Key, by *uuid.UUID, ip netip.Addr, now time.Time) error {
	sealed, err := containerHandler(h).seal(key.Private, domainKeyAAD(id, key.Selector))
	if err != nil {
		return fmt.Errorf("seal a domain's key: %w", err)
	}
	_, err = q.InsertMailDomain(ctx, db.InsertMailDomainParams{
		ID: id, AccountID: a.ID, Name: name, Selector: key.Selector, PublicKey: key.Record, PrivateKey: sealed, CreatedBy: by, Now: now,
	})
	if store.IsUniqueViolation(err) {
		return connect.NewError(connect.CodeAlreadyExists, name+" has mail here already")
	}
	if err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionMailDomainAdded, ActorUserID: by, ActorIP: &ip, TargetType: "mail_domain", TargetID: id.String(),
		Details: map[string]string{"domain": name, "project": a.Name},
	}); err != nil {
		return err
	}
	return h.s.events.Publish(ctx, tx, jobs.Event{Type: EventMailChanged, Subject: id.String()})
}

func (h mailHandler) SetRest(ctx context.Context, req *hostingv1.SetRestRequest) (*hostingv1.SetRestResponse, error) {
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	to := ""
	if req.GetTo() != "" {
		if to, err = post.CheckAddress(req.GetTo()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
	}
	err = h.change(ctx, "say who gets the rest of a domain's mail", id, func(c mailChange) (audit.Event, error) {
		if to == c.domain.Rest {
			return audit.Event{}, nil
		}
		if to != "" {
			if err := goesRound(ctx, c.q, "", c.domain.Name, []string{to}); err != nil {
				return audit.Event{}, err
			}
			// The rest of the domain must not lead to what is the rest itself.
			if name, domain, _ := strings.Cut(strings.ToLower(to), "@"); domain == c.domain.Name {
				taken, err := c.q.MailNameTaken(ctx, db.MailNameTakenParams{DomainID: id, Name: name})
				if err != nil {
					return audit.Event{}, err
				}
				if !taken.Mailbox && !taken.Address {
					return audit.Event{}, connect.NewError(connect.CodeInvalidArgument, "there is no mailbox and no address "+to)
				}
			}
		}
		return audit.Event{Action: audit.ActionMailDomainChanged, Details: map[string]string{"rest": cmp.Or(to, "refused")}},
			c.q.SetMailRest(ctx, db.SetMailRestParams{ID: id, Rest: to, Now: c.now})
	})
	if err != nil {
		return nil, err
	}
	all, err := h.domain(ctx, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetRestResponse{Domain: all.GetDomains()[0]}, nil
}

func (h mailHandler) RemoveMailDomain(ctx context.Context, req *hostingv1.RemoveMailDomainRequest) (*hostingv1.RemoveMailDomainResponse, error) {
	id, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	err = h.change(ctx, "remove a domain with mail", id, func(c mailChange) (audit.Event, error) {
		_, err := c.q.RemoveMailDomain(ctx, db.RemoveMailDomainParams{ID: id, Now: c.now})
		return audit.Event{Action: audit.ActionMailDomainRemoved}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveMailDomainResponse{}, nil
}

// checkSize returns a mailbox's size as it is kept.
func checkSize(size uint64) (int64, error) {
	if size == 0 {
		size = post.UsualSize
	}
	if size < post.MinSize || size > post.MaxSize {
		return 0, connect.NewError(connect.CodeInvalidArgument, "a mailbox has from 10 MiB to 1 TiB")
	}
	return int64(size), nil //nolint:gosec // bounded above
}

// password checks one that somebody chose, or makes one, and returns its hash.
func password(chosen, address string) (hash, made string, err error) {
	if chosen == "" {
		made = post.NewPassword()
		chosen = made
	} else if err := post.CheckPassword(chosen, address); err != nil {
		return "", "", connect.NewError(connect.CodeInvalidArgument, "password: "+err.Error())
	}
	hash, err = post.HashPassword(chosen)
	return hash, made, err
}

func passwordName(name, usual string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name = cmp.Or(name, usual); name == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, "say what the password is for, such as \"Anna's phone\"")
	}
	if utf8.RuneCountInString(name) > maxMailPasswordName || !utf8.ValidString(name) {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("the name of a password has at most %d characters", maxMailPasswordName))
	}
	return name, nil
}

// nameTaken says why a domain cannot have a mailbox of a name. An address of that name
// may be there: its copies then go to others (ADR-0061, decision 5).
func nameTaken(ctx context.Context, c mailChange, name string) error {
	taken, err := c.q.MailNameTaken(ctx, db.MailNameTakenParams{DomainID: c.domain.ID, Name: name})
	if err == nil && taken.Mailbox {
		err = connect.NewError(connect.CodeAlreadyExists, "there is a mailbox "+name+"@"+c.domain.Name+" already")
	}
	return err
}

func (h mailHandler) CreateMailbox(ctx context.Context, req *hostingv1.CreateMailboxRequest) (*hostingv1.CreateMailboxResponse, error) {
	domain, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	name, err := post.CheckName(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	size, err := checkSize(req.GetSizeBytes())
	if err != nil {
		return nil, err
	}
	called, err := passwordName(req.GetPasswordName(), firstPassword)
	if err != nil {
		return nil, err
	}
	d, err := h.s.store.Queries().GetMailDomain(ctx, domain)
	if store.IsNotFound(err) {
		return nil, errNoMailDomain
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain with mail", err)
	}
	hash, made, err := password(req.GetPassword(), name+"@"+d.Name)
	if err != nil {
		return nil, h.s.fail(ctx, "make a password", err)
	}
	var id uuid.UUID
	err = h.change(ctx, "create a mailbox", domain, func(c mailChange) (audit.Event, error) {
		if err := plans.Take(ctx, c.q, c.project.ID, map[plans.Kind]int{plans.Mailboxes: 1}); err != nil {
			return audit.Event{}, err
		}
		if err := nameTaken(ctx, c, name); err != nil {
			return audit.Event{}, err
		}
		n, err := c.q.CountMailNames(ctx, domain)
		if err != nil {
			return audit.Event{}, err
		}
		if n.Mailboxes >= post.MaxNames {
			return audit.Event{}, connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("a domain has at most %d mailboxes", post.MaxNames))
		}
		b, err := c.q.InsertMailbox(ctx, db.InsertMailboxParams{DomainID: domain, Name: name, SizeBytes: size, CreatedBy: &c.by, Now: c.now})
		if err != nil {
			return audit.Event{}, err
		}
		id = b.ID
		if err := c.q.InsertMailPassword(ctx, db.InsertMailPasswordParams{MailboxID: b.ID, Name: called, Hash: hash, CreatedBy: &c.by, Now: c.now}); err != nil {
			return audit.Event{}, err
		}
		return audit.Event{Action: audit.ActionMailboxCreated, TargetType: "mailbox", TargetID: b.ID.String(), Details: map[string]string{"address": name + "@" + c.domain.Name}}, nil
	})
	if err != nil {
		return nil, err
	}
	m, err := h.mailbox(ctx, domain, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateMailboxResponse{Mailbox: m, Password: made}, nil
}

// changeMailbox is change for one of a domain's mailboxes.
func (h mailHandler) changeMailbox(ctx context.Context, what, mailbox string, do func(mailChange, db.Mailbox) (audit.Event, error)) (*hostingv1.Mailbox, error) {
	id, err := uuid.Parse(mailbox)
	if err != nil {
		return nil, errNoMailbox
	}
	b, err := h.s.store.Queries().GetMailbox(ctx, id)
	if store.IsNotFound(err) {
		return nil, errNoMailbox
	}
	if err != nil {
		return nil, h.s.fail(ctx, what, err)
	}
	gone := false
	err = h.change(ctx, what, b.DomainID, func(c mailChange) (audit.Event, error) {
		b, err := c.q.GetMailbox(ctx, id)
		if store.IsNotFound(err) {
			return audit.Event{}, errNoMailbox
		}
		if err != nil {
			return audit.Event{}, err
		}
		e, err := do(c, b)
		if e.Action != "" {
			e.TargetType, e.TargetID = "mailbox", id.String()
			if e.Details == nil {
				e.Details = map[string]string{}
			}
			e.Details["address"] = b.Name + "@" + c.domain.Name
			gone = e.Action == audit.ActionMailboxRemoved
		}
		return e, err
	})
	if err != nil || gone {
		return nil, err
	}
	return h.mailbox(ctx, b.DomainID, id)
}

func (h mailHandler) UpdateMailbox(ctx context.Context, req *hostingv1.UpdateMailboxRequest) (*hostingv1.UpdateMailboxResponse, error) {
	size, err := checkSize(req.GetSizeBytes())
	if err != nil {
		return nil, err
	}
	m, err := h.changeMailbox(ctx, "change a mailbox", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		if b.SizeBytes == size {
			return audit.Event{}, nil
		}
		return audit.Event{Action: audit.ActionMailboxChanged, Details: map[string]string{"size_bytes": fmt.Sprint(size)}},
			c.q.SetMailboxSize(ctx, db.SetMailboxSizeParams{ID: b.ID, SizeBytes: size})
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.UpdateMailboxResponse{Mailbox: m}, nil
}

// How strict a mailbox is with spam, in the database.
var spamLevels = map[string]hostingv1.SpamLevel{
	"off": hostingv1.SpamLevel_SPAM_LEVEL_OFF, "careful": hostingv1.SpamLevel_SPAM_LEVEL_CAREFUL,
	"normal": hostingv1.SpamLevel_SPAM_LEVEL_NORMAL, "strict": hostingv1.SpamLevel_SPAM_LEVEL_STRICT,
}

// senderList checks a mailbox's list of senders.
func senderList(what string, in []string) ([]string, error) {
	out := []string{}
	for _, e := range in {
		c, err := post.CheckSender(e)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	if len(out) > post.MaxSenders {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("at most %d senders %s", post.MaxSenders, what))
	}
	slices.Sort(out)
	return out, nil
}

func (h mailHandler) SetMailboxFilter(ctx context.Context, req *hostingv1.SetMailboxFilterRequest) (*hostingv1.SetMailboxFilterResponse, error) {
	level := ""
	for name, l := range spamLevels {
		if l == req.GetFilter().GetLevel() {
			level = name
		}
	}
	if level == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "say how strict the mailbox is with spam")
	}
	allow, err := senderList("whose mail always comes in", req.GetFilter().GetAllow())
	if err != nil {
		return nil, err
	}
	block, err := senderList("whose mail never comes in", req.GetFilter().GetBlock())
	if err != nil {
		return nil, err
	}
	for _, e := range allow {
		if slices.Contains(block, e) {
			return nil, connect.NewError(connect.CodeInvalidArgument, e+" is in both lists")
		}
	}
	m, err := h.changeMailbox(ctx, "change how a mailbox is sorted", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		if b.SpamLevel == level && slices.Equal(b.AllowFrom, allow) && slices.Equal(b.BlockFrom, block) {
			return audit.Event{}, nil
		}
		return audit.Event{Action: audit.ActionMailboxChanged, Details: map[string]string{
				"spam": level, "always_from": fmt.Sprint(len(allow)), "never_from": fmt.Sprint(len(block)),
			}},
			c.q.SetMailboxFilter(ctx, db.SetMailboxFilterParams{ID: b.ID, SpamLevel: level, AllowFrom: allow, BlockFrom: block})
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetMailboxFilterResponse{Mailbox: m}, nil
}

func (h mailHandler) RemoveMailbox(ctx context.Context, req *hostingv1.RemoveMailboxRequest) (*hostingv1.RemoveMailboxResponse, error) {
	_, err := h.changeMailbox(ctx, "remove a mailbox", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		return audit.Event{Action: audit.ActionMailboxRemoved}, c.q.DeleteMailbox(ctx, b.ID)
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveMailboxResponse{}, nil
}

func (h mailHandler) AddMailPassword(ctx context.Context, req *hostingv1.AddMailPasswordRequest) (*hostingv1.AddMailPasswordResponse, error) {
	called, err := passwordName(req.GetName(), "")
	if err != nil {
		return nil, err
	}
	var made string
	m, err := h.changeMailbox(ctx, "add a mail password", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		n, err := c.q.CountMailPasswords(ctx, b.ID)
		if err != nil {
			return audit.Event{}, err
		}
		if n >= post.MaxPasswords {
			return audit.Event{}, connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("a mailbox has at most %d passwords: remove one that nobody uses any more", post.MaxPasswords))
		}
		hash, own, err := password(req.GetPassword(), b.Name+"@"+c.domain.Name)
		if err != nil {
			return audit.Event{}, err
		}
		made = own
		return audit.Event{Action: audit.ActionMailPasswordAdded, Details: map[string]string{"name": called}},
			c.q.InsertMailPassword(ctx, db.InsertMailPasswordParams{MailboxID: b.ID, Name: called, Hash: hash, CreatedBy: &c.by, Now: c.now})
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.AddMailPasswordResponse{Mailbox: m, Password: made}, nil
}

func (h mailHandler) RemoveMailPassword(ctx context.Context, req *hostingv1.RemoveMailPasswordRequest) (*hostingv1.RemoveMailPasswordResponse, error) {
	id, err := uuid.Parse(req.GetPasswordId())
	if err != nil {
		return nil, errNoPassword
	}
	m, err := h.changeMailbox(ctx, "remove a mail password", req.GetMailboxId(), func(c mailChange, b db.Mailbox) (audit.Event, error) {
		name, err := c.q.DeleteMailPassword(ctx, db.DeleteMailPasswordParams{ID: id, MailboxID: b.ID})
		if store.IsNotFound(err) {
			return audit.Event{}, errNoPassword
		}
		return audit.Event{Action: audit.ActionMailPasswordRemoved, Details: map[string]string{"name": name}}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveMailPasswordResponse{Mailbox: m}, nil
}

// maxTurns is how many addresses in a row are followed.
const maxTurns = 20

// goesRound refuses targets that lead back to the address from which they come,
// over any number of addresses here.
func goesRound(ctx context.Context, q *db.Queries, name, domain string, to []string) error {
	seen, next := map[string]bool{}, to
	for range maxTurns {
		var then []string
		for _, t := range next {
			low := strings.ToLower(t)
			n, d, _ := strings.Cut(low, "@")
			if at, _, plus := strings.Cut(n, "+"); plus && at != "" {
				n = at
			}
			if name != "" && n == name && d == domain {
				return connect.NewError(connect.CodeInvalidArgument, name+"@"+domain+" would lead back to itself")
			}
			if seen[n+"@"+d] {
				continue
			}
			seen[n+"@"+d] = true
			more, err := q.MailLeadsTo(ctx, db.MailLeadsToParams{Domain: d, Name: n})
			if err != nil {
				return err
			}
			for _, m := range more {
				then = append(then, m...)
			}
		}
		if len(then) == 0 {
			return nil
		}
		next = then
	}
	return connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("this leads over more than %d addresses in a row", maxTurns))
}

func (h mailHandler) SaveMailAddress(ctx context.Context, req *hostingv1.SaveMailAddressRequest) (*hostingv1.SaveMailAddressResponse, error) {
	domain, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	name, err := post.CheckName(req.GetName())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "name: "+err.Error())
	}
	var to []string
	for _, t := range req.GetTo() {
		a, err := post.CheckAddress(t)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		if !slices.ContainsFunc(to, func(o string) bool { return strings.EqualFold(o, a) }) {
			to = append(to, a)
		}
	}
	if len(to) == 0 || len(to) > post.MaxTargets {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("enter where it leads: from 1 to %d addresses", post.MaxTargets))
	}
	var saved db.MailAddress
	err = h.change(ctx, "save a mail address", domain, func(c mailChange) (audit.Event, error) {
		taken, err := c.q.MailNameTaken(ctx, db.MailNameTakenParams{DomainID: domain, Name: name})
		if err != nil {
			return audit.Event{}, err
		}
		if taken.Mailbox {
			// It keeps its mail without being asked to.
			to = slices.DeleteFunc(to, func(a string) bool { return strings.EqualFold(a, name+"@"+c.domain.Name) })
			if len(to) == 0 {
				return audit.Event{}, connect.NewError(connect.CodeInvalidArgument, "the mailbox gets its mail anyway: enter who else is to have a copy")
			}
		}
		if err := goesRound(ctx, c.q, name, c.domain.Name, to); err != nil {
			return audit.Event{}, err
		}
		n, err := c.q.CountMailNames(ctx, domain)
		if err != nil {
			return audit.Event{}, err
		}
		if !taken.Address && n.Addresses >= post.MaxNames {
			return audit.Event{}, connect.NewError(connect.CodeResourceExhausted, fmt.Sprintf("a domain has at most %d addresses that lead to others", post.MaxNames))
		}
		saved, err = c.q.SaveMailAddress(ctx, db.SaveMailAddressParams{DomainID: domain, Name: name, LeadsTo: to, CreatedBy: &c.by, Now: c.now})
		return audit.Event{Action: audit.ActionMailAddressSaved, Details: map[string]string{"address": name + "@" + c.domain.Name, "to": strings.Join(to, ", ")}}, err
	})
	if err != nil {
		return nil, err
	}
	d, err := h.s.store.Queries().GetMailDomain(ctx, domain)
	if err != nil {
		return nil, h.s.fail(ctx, "read a domain with mail", err)
	}
	return &hostingv1.SaveMailAddressResponse{Address: &hostingv1.MailAddress{Id: saved.ID.String(), DomainId: domain.String(), Address: name + "@" + d.Name, To: saved.LeadsTo}}, nil
}

func (h mailHandler) RemoveMailAddress(ctx context.Context, req *hostingv1.RemoveMailAddressRequest) (*hostingv1.RemoveMailAddressResponse, error) {
	domain, err := uuid.Parse(req.GetDomainId())
	if err != nil {
		return nil, errNoMailDomain
	}
	id, err := uuid.Parse(req.GetAddressId())
	if err != nil {
		return nil, errNoAddress
	}
	err = h.change(ctx, "remove a mail address", domain, func(c mailChange) (audit.Event, error) {
		name, err := c.q.DeleteMailAddress(ctx, db.DeleteMailAddressParams{ID: id, DomainID: domain})
		if store.IsNotFound(err) {
			return audit.Event{}, errNoAddress
		}
		return audit.Event{Action: audit.ActionMailAddressRemoved, Details: map[string]string{"address": name + "@" + c.domain.Name}}, err
	})
	if err != nil {
		return nil, err
	}
	return &hostingv1.RemoveMailAddressResponse{}, nil
}

// clampSize keeps a size from the database in the contract's range.
func clampSize(n int64) uint64 { return uint64(min(max(n, 0), math.MaxInt64)) } //nolint:gosec // not negative
