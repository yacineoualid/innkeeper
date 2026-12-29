// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// maxMailboxList is how many mailboxes are made at once, each with the hash of its
// password. The panel has a longer list checked as a whole, and made in parts.
const maxMailboxList, maxMailboxCheck = 100, post.MaxNames

// listedMailbox is a line of a list, checked.
type listedMailbox struct {
	name, domain string
	size         int64
	hash, made   string
	from         *source
}

// readListed reads a line. Whether its address is free is looked at later.
func readListed(m *hostingv1.NewMailbox) (listedMailbox, error) {
	var out listedMailbox
	name, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(m.GetAddress())), "@")
	if !ok {
		return out, errors.New("this is not an address such as anna@example.com")
	}
	var err error
	if out.name, err = post.CheckName(name); err != nil {
		return out, err
	}
	out.domain = strings.TrimSuffix(domain, ".")
	if out.size, err = checkSize(m.GetSizeBytes()); err != nil {
		return out, plainError(err)
	}
	if m.GetPassword() != "" {
		if err := post.CheckPassword(m.GetPassword(), out.name+"@"+out.domain); err != nil {
			return out, fmt.Errorf("password: %w", err)
		}
	}
	if m.GetFetchHost() != "" {
		f, err := source{host: m.GetFetchHost(), port: m.GetFetchPort(), user: m.GetFetchUsername(), password: m.GetFetchPassword(), hourly: m.GetFetchHourly()}.checked(out.name + "@" + out.domain)
		if err != nil {
			return out, fmt.Errorf("where to fetch its mail from: %w", err)
		}
		out.from = &f
	}
	return out, nil
}

// plainError is an error's text without its code.
func plainError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return errors.New(ce.Message())
	}
	return err
}

// errListed ends the change of a list that was only checked, or has something wrong.
var errListed = errors.New("nothing is made of the list")

// CreateMailboxes implements hostingv1connect.MailServiceHandler.
func (h mailHandler) CreateMailboxes(ctx context.Context, req *hostingv1.CreateMailboxesRequest) (*hostingv1.CreateMailboxesResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	project, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	most := maxMailboxList
	if req.GetCheck() {
		most = maxMailboxCheck
	}
	if n := len(req.GetMailboxes()); n == 0 || n > most {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("a list has from 1 to %d mailboxes", most))
	}
	out := &hostingv1.CreateMailboxesResponse{}
	list, wrong, seen := make([]listedMailbox, len(req.GetMailboxes())), false, map[string]bool{}
	for i, m := range req.GetMailboxes() {
		r := &hostingv1.NewMailboxResult{Address: strings.TrimSpace(m.GetAddress())}
		out.Results = append(out.Results, r)
		if list[i], err = readListed(m); err != nil {
			r.Problem, wrong = sentenceOf(err.Error()), true
			continue
		}
		r.Address = list[i].name + "@" + list[i].domain
		if seen[r.GetAddress()] {
			r.Problem, wrong = "It is in the list twice.", true
		}
		seen[r.GetAddress()] = true
	}
	really := !req.GetCheck() && !wrong
	if really {
		if err := hashAll(req.GetMailboxes(), list); err != nil {
			return nil, s.fail(ctx, "make passwords", err)
		}
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := lockProject(ctx, q, project)
		if err != nil {
			return err
		}
		if err := plans.Take(ctx, q, a.ID, map[plans.Kind]int{plans.Mailboxes: len(list)}); err != nil {
			return err
		}
		rows, err := q.ListMailDomains(ctx, db.ListMailDomainsParams{AccountID: a.ID})
		if err != nil {
			return err
		}
		domains, changed := map[string]db.MailDomain{}, map[uuid.UUID]int64{}
		for _, r := range rows {
			domains[r.MailDomain.Name] = r.MailDomain
		}
		for i, m := range list {
			r := out.GetResults()[i]
			if r.GetProblem() != "" {
				continue
			}
			d, ok := domains[m.domain]
			if !ok {
				r.Problem, wrong = "The project has no mail for "+m.domain+": add the domain first.", true
				continue
			}
			taken, err := q.MailNameTaken(ctx, db.MailNameTakenParams{DomainID: d.ID, Name: m.name})
			if err != nil {
				return err
			}
			if _, looked := changed[d.ID]; !looked {
				n, err := q.CountMailNames(ctx, d.ID)
				if err != nil {
					return err
				}
				changed[d.ID] = n.Mailboxes
			}
			changed[d.ID]++
			switch {
			case taken.Mailbox:
				r.Problem, wrong = "There is a mailbox of this name already.", true
				continue
			case changed[d.ID] > post.MaxNames:
				r.Problem, wrong = fmt.Sprintf("A domain has at most %d mailboxes.", post.MaxNames), true
				continue
			case !really || wrong:
				continue
			}
			if r.MailboxId, err = h.insertListed(ctx, q, a, d, m, p.UserID, ip, now); err != nil {
				return err
			}
			r.Password = m.made
		}
		if !really || wrong {
			return errListed
		}
		for id := range changed {
			if err := q.TouchMailDomain(ctx, db.TouchMailDomainParams{ID: id, Now: now}); err != nil {
				return err
			}
			if err := s.events.Publish(ctx, tx, jobs.Event{Type: EventMailChanged, Subject: id.String()}); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, errListed) {
		for _, r := range out.GetResults() {
			r.MailboxId, r.Password = "", ""
		}
		return out, nil
	}
	if err != nil {
		return nil, s.fail(ctx, "make mailboxes from a list", err)
	}
	s.wakeFetches()
	return out, nil
}

// hashAll makes the passwords that nobody chose, and the hashes of all, which take a
// while each.
func hashAll(in []*hostingv1.NewMailbox, list []listedMailbox) error {
	var wg sync.WaitGroup
	places := make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))
	errs := make([]error, len(list))
	for i := range list {
		wg.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()
			list[i].hash, list[i].made, errs[i] = password(in[i].GetPassword(), list[i].name+"@"+list[i].domain)
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// insertListed makes one of the mailboxes, and says so in the log.
func (h mailHandler) insertListed(ctx context.Context, q *db.Queries, a db.HostingAccount, d db.MailDomain, m listedMailbox, by uuid.UUID, ip netip.Addr, now time.Time) (string, error) {
	b, err := q.InsertMailbox(ctx, db.InsertMailboxParams{DomainID: d.ID, Name: m.name, SizeBytes: m.size, CreatedBy: &by, Now: now})
	if err != nil {
		return "", err
	}
	if err := q.InsertMailPassword(ctx, db.InsertMailPasswordParams{MailboxID: b.ID, Name: firstPassword, Hash: m.hash, CreatedBy: &by, Now: now}); err != nil {
		return "", err
	}
	address := m.name + "@" + d.Name
	events := []audit.Event{{Action: audit.ActionMailboxCreated, Details: map[string]string{"address": address}}}
	if m.from != nil {
		if err := h.saveFetch(ctx, q, b.ID, *m.from, by, now); err != nil {
			return "", err
		}
		events = append(events, audit.Event{Action: audit.ActionMailFetchStarted, Details: map[string]string{"address": address, "from": m.from.user + " at " + m.from.host}})
	}
	for _, e := range events {
		e.ActorUserID, e.ActorIP, e.TargetType, e.TargetID = &by, &ip, "mailbox", b.ID.String()
		e.Details["domain"], e.Details["project"] = d.Name, a.Name
		if _, err := audit.Append(ctx, q, now, e); err != nil {
			return "", err
		}
	}
	return b.ID.String(), nil
}
