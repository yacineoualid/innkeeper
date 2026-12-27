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
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/zone"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Whose a domain is (ADR-0052, decisions 14 to 17). Many domains lead to a server long after
// their owners left it. Whoever entered such a name next would get its visitors, its certificate
// and its mail. So a customer has to show that it is theirs, with a record in its DNS, if it led
// here before they entered it. If it comes to lead here afterwards, that shows it as well: only
// its owner can do that. The DNS has the last word: a record there takes a domain even from
// somebody for whom it only led here.

const (
	claimWaits  = "waits"
	claimOpen   = "open"
	claimProven = "proven"

	proofRecord = "record"
	proofLed    = "led"
	proofStaff  = "staff"
	// proofRegistered is for a domain that was registered here for them (ADR-0053).
	proofRegistered = "registered"

	// proofLabel is the name of the record below the domain.
	proofLabel = "_innkeeper."

	claimsEvery = time.Minute
	// While a claim is fresh, it is looked at each minute, then for two days every ten, and
	// then every hour.
	claimFresh, claimNewer = time.Hour, 48 * time.Hour
	claimSoon, claimLater  = time.Minute, 10 * time.Minute
	claimRarely            = time.Hour
	// A claim without anything under it is forgotten after claimLeftFor, or after a while longer
	// if it was proven: whoever removes a domain by mistake need not show it again.
	claimLeftFor, claimProvenFor = 7 * 24 * time.Hour, 90 * 24 * time.Hour
	// lookAtDomainAfter is how long it takes at least until a domain is looked at again.
	lookAtDomainAfter = 3 * time.Second
)

// claimName is the name for which somebody shows that a domain is theirs: with example.com goes
// www.example.com, and all below it.
func claimName(domain string) string {
	domain = strings.TrimPrefix(domain, "*.")
	if d, ok := strings.CutPrefix(domain, "www."); ok && strings.Contains(d, ".") && !isPublicSuffix(d) {
		return d
	}
	return domain
}

// upwards is a name with those above it that one owner can have.
func upwards(name string) []string { return append([]string{name}, namesAbove(name)...) }

func proofMessage(c db.DomainClaim) *hostingv1.DomainProof {
	m := &hostingv1.DomainProof{Domain: c.Name, RecordName: proofLabel + c.Name, RecordValue: c.Word}
	if c.LookedAt != nil {
		m.LookedAt = timestamppb.New(*c.LookedAt)
	}
	return m
}

// waiting returns what a customer has to show before something is served under it, by name.
func waiting(ctx context.Context, q *db.Queries, customer *uuid.UUID) (waits, error) {
	if customer == nil {
		return nil, nil
	}
	rows, err := q.WaitingClaims(ctx, *customer)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	out := make(waits, len(rows))
	for _, c := range rows {
		out[c.Name] = c
	}
	return out, nil
}

type waits map[string]db.DomainClaim

// of returns the claim for which a domain waits, or nil. Of several, it is the one with the
// shortest name: whoever shows that shows them all.
func (w waits) of(domain string) *db.DomainClaim {
	if len(w) == 0 {
		return nil
	}
	for _, n := range slices.Backward(upwards(claimName(domain))) {
		if c, ok := w[n]; ok {
			return &c
		}
	}
	return nil
}

func (w waits) proof(domain string) *hostingv1.DomainProof {
	if c := w.of(domain); c != nil {
		return proofMessage(*c)
	}
	return nil
}

// leading is where some names lead: whether one of them does so here, and whether all do.
type leading struct{ any, all bool }

// sitesLead looks up where sites' domains lead. The error says that the DNS did not answer.
func (s *Service) sitesLead(ctx context.Context, names []string) (leading, error) {
	own, err := publicAddresses(ctx, s.store.Queries())
	if err != nil {
		return leading{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, dnsTimeout)
	defer cancel()
	out := leading{all: true}
	for _, n := range names {
		if below, ok := site.AllBelow(n); ok {
			n = "innkeeper-looks." + below
		}
		found, err := s.cfg.Resolver.LookupNetIP(ctx, "ip", n)
		var dnsErr *net.DNSError
		if err != nil && (!errors.As(err, &dnsErr) || !dnsErr.IsNotFound) {
			return leading{}, err
		}
		out.all = out.all && len(found) > 0
		for _, a := range found {
			here := slices.Contains(own, a.Unmap())
			out.any, out.all = out.any || here, out.all && here
		}
	}
	return out, nil
}

// leads looks where names lead for what they are used for.
func (s *Service) leads(ctx context.Context, use string, names []string, node uuid.UUID) (leading, error) {
	if use != domainForMail {
		return s.sitesLead(ctx, names)
	}
	host, _, err := mailServerOf(ctx, s.store.Queries(), node)
	if err != nil {
		return leading{}, err
	}
	out := leading{all: true}
	for _, n := range names {
		here, _, err := s.mailLeads(ctx, n, host)
		if err != nil {
			return leading{}, err
		}
		out.any, out.all = out.any || here, out.all && here
	}
	return out, nil
}

// claim sees whose some domains are before a project gets them, and writes that down. It asks the
// DNS, so it is called before a transaction. The staff look for themselves, and the host's own
// projects need nothing.
func (s *Service) claim(ctx context.Context, project uuid.UUID, use string, domains ...string) error {
	p, _ := auth.PrincipalFrom(ctx)
	if p != nil && p.Can(auth.PermProjectsManage) || len(domains) == 0 {
		return nil
	}
	a, err := s.store.Queries().GetHostingAccount(ctx, project)
	if store.IsNotFound(err) || err == nil && a.CustomerID == nil {
		return nil // whoever adds the domain says that there is no such project
	}
	if err != nil {
		return err
	}
	if ok, _ := s.claims.AllowPerson(*a.CustomerID); !ok {
		return connect.NewError(connect.CodeResourceExhausted, "many domains were entered in a short time: try again in some minutes")
	}
	return s.claimFor(ctx, *a.CustomerID, a.NodeID, use, domains...)
}

func (s *Service) claimFor(ctx context.Context, customer, node uuid.UUID, use string, domains ...string) error {
	byName := map[string][]string{}
	var names []string
	for _, d := range domains {
		n := claimName(d)
		if byName[n] == nil {
			names = append(names, n)
		}
		byName[n] = append(byName[n], d)
	}
	for _, n := range names {
		if _, err := s.lookAtClaim(ctx, customer, node, n, use, byName[n]); err != nil {
			return err
		}
	}
	return nil
}

// lookAtClaim sees whether a name is a customer's, and keeps what it finds. entering are domains
// that they are about to enter for use, or nil if somebody only looks again.
func (s *Service) lookAtClaim(ctx context.Context, customer, node uuid.UUID, name, use string, entering []string) (db.DomainClaim, error) {
	q := s.store.Queries()
	was, err := q.GetClaim(ctx, db.GetClaimParams{CustomerID: customer, Name: name})
	if err != nil && !store.IsNotFound(err) {
		return was, err
	}
	have := err == nil
	if have && was.State == claimProven {
		return was, q.ClaimIsBack(ctx, db.ClaimIsBackParams{CustomerID: customer, Name: name})
	}
	above, err := q.ProvenClaim(ctx, db.ProvenClaimParams{CustomerID: customer, Names: namesAbove(name)})
	if err == nil || !store.IsNotFound(err) {
		return above, err // it goes with that
	}
	next := db.DomainClaim{CustomerID: customer, Name: name, State: claimWaits, UsedFor: use, Word: was.Word}
	if have {
		next.State, next.UsedFor = was.State, was.UsedFor
	} else {
		next.Word = strings.ToLower(rand.Text())
	}
	zoned, err := q.ZoneProves(ctx, db.ZoneProvesParams{CustomerID: customer, Names: upwards(name)})
	if err != nil {
		return was, err
	}
	var found []string
	if zoned {
		next.State, next.Proof = claimProven, proofLed
	} else if found, err = s.cfg.Domains.Texts(ctx, proofLabel+name); err == nil && slices.Contains(found, next.Word) {
		next.State, next.Proof = claimProven, proofRecord
	} else if err := s.whereItLeads(ctx, node, use, have, entering, &next); err != nil {
		s.log.InfoContext(ctx, "could not look where a domain leads", "domain", name, "error", err)
	}
	return next, s.keepClaim(ctx, was, next, found)
}

// whereItLeads says what follows from where a name leads now. If nobody can say, a new one waits,
// and all else stays.
func (s *Service) whereItLeads(ctx context.Context, node uuid.UUID, use string, have bool, entering []string, c *db.DomainClaim) error {
	names, at, err := s.entered(ctx, *c)
	if err != nil {
		return err
	}
	// Without anything under it, such as after somebody else had the domain, it is as good as new.
	if have = have && len(names) > 0; have {
		// If what they entered before leads elsewhere now, nobody left it here by mistake; and if
		// it came here since, its owner did that.
		now, err := s.leads(ctx, c.UsedFor, names, at)
		switch {
		case err != nil:
			return err
		case c.State == claimOpen && now.all:
			c.State, c.Proof = claimProven, proofLed
			return nil
		case c.State == claimWaits && !now.any:
			c.State = claimOpen
		}
	}
	if len(entering) == 0 || have && c.State == claimWaits {
		return nil
	}
	now, err := s.leads(ctx, use, entering, node)
	if err != nil {
		c.State, c.UsedFor = claimWaits, use
		return err
	}
	if now.any {
		c.State, c.UsedFor = claimWaits, use
	} else if !have {
		c.State = claimOpen
	}
	return nil
}

// entered are the names that a customer has under a claim, for what they entered it, and the
// server with their mail.
func (s *Service) entered(ctx context.Context, c db.DomainClaim) (names []string, node uuid.UUID, err error) {
	q := s.store.Queries()
	if c.UsedFor == domainForSite {
		names, err = q.NamesOfClaim(ctx, db.NamesOfClaimParams{CustomerID: c.CustomerID, Name: c.Name})
		return names, node, err
	}
	node, err = q.NodeOfMail(ctx, db.NodeOfMailParams{CustomerID: c.CustomerID, Name: c.Name})
	if store.IsNotFound(err) {
		return nil, node, nil
	}
	return []string{c.Name}, node, err
}

// keepClaim writes down what was found, and has the servers learn of it if something is served
// now that was not, or the other way round.
func (s *Service) keepClaim(ctx context.Context, was, next db.DomainClaim, found []string) error {
	now := s.cfg.Now()
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.SaveClaim(ctx, db.SaveClaimParams{CustomerID: next.CustomerID, Name: next.Name, State: next.State, Proof: next.Proof, UsedFor: next.UsedFor, Word: next.Word, Now: now})
		if err != nil || n == 0 || next.State == was.State {
			return err
		}
		if next.State == claimProven {
			if err := s.proven(ctx, q, next, nil, nil, now); err != nil {
				return err
			}
			if next.Proof == proofRecord {
				if err := q.WeakenClaims(ctx, db.WeakenClaimsParams{Name: next.Name, CustomerID: next.CustomerID, Found: found}); err != nil {
					return err
				}
			}
		}
		if was.State != claimWaits && next.State != claimWaits {
			return nil
		}
		return s.claimChanged(ctx, tx, q, next)
	})
}

// proven writes down that a domain is a customer's, with all names below it.
func (s *Service) proven(ctx context.Context, q *db.Queries, c db.DomainClaim, by *uuid.UUID, ip *netip.Addr, now time.Time) error {
	if err := q.ProveBelow(ctx, db.ProveBelowParams{CustomerID: c.CustomerID, Name: c.Name, Proof: c.Proof, Now: now}); err != nil {
		return err
	}
	_, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionDomainProven, ActorUserID: by, ActorIP: ip, TargetType: "customer", TargetID: c.CustomerID.String(), Details: map[string]string{"domain": c.Name, "by": c.Proof},
	})
	return err
}

// claimChanged has the servers learn of what is under a claim.
func (s *Service) claimChanged(ctx context.Context, tx pgx.Tx, q *db.Queries, c db.DomainClaim) error {
	rows, err := q.UnderClaim(ctx, db.UnderClaimParams{CustomerID: c.CustomerID, Name: c.Name})
	if err != nil {
		return err
	}
	for _, r := range rows {
		e := jobs.Event{Type: EventMailChanged, Subject: r.ID.String()}
		if r.Kind == domainForSite {
			e.Type = EventSiteChanged
			if err := q.TouchSite(ctx, db.TouchSiteParams{ID: r.ID, Now: s.cfg.Now()}); err != nil {
				return err
			}
		}
		if err := s.events.Publish(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}

// claimed makes sure, in the transaction that gives a project a domain, that there is a claim for
// it: the staff say with it that it is right, and what nobody has looked at waits.
func (s *Service) claimed(ctx context.Context, q *db.Queries, a db.HostingAccount, domain, use string, now time.Time) error {
	if a.CustomerID == nil {
		return nil
	}
	name := claimName(domain)
	if _, err := q.ProvenClaim(ctx, db.ProvenClaimParams{CustomerID: *a.CustomerID, Names: upwards(name)}); err == nil || !store.IsNotFound(err) {
		return err
	}
	c := db.DomainClaim{CustomerID: *a.CustomerID, Name: name, State: claimWaits, UsedFor: use, Word: strings.ToLower(rand.Text())}
	p, _ := auth.PrincipalFrom(ctx)
	if p == nil || !p.Can(auth.PermProjectsManage) {
		if _, err := q.GetClaim(ctx, db.GetClaimParams{CustomerID: c.CustomerID, Name: name}); err == nil || !store.IsNotFound(err) {
			return err
		}
	} else {
		c.State, c.Proof = claimProven, proofStaff
	}
	if _, err := q.SaveClaim(ctx, db.SaveClaimParams{CustomerID: c.CustomerID, Name: c.Name, State: c.State, Proof: c.Proof, UsedFor: c.UsedFor, Word: c.Word, Now: now}); err != nil {
		return err
	}
	if c.State == claimProven {
		return q.ProveBelow(ctx, db.ProveBelowParams{CustomerID: c.CustomerID, Name: c.Name, Proof: c.Proof, Now: now})
	}
	return nil
}

// holds says how sure it is that somebody else has a name that stands beside a domain.
func holds(ctx context.Context, q *db.Queries, customer uuid.UUID, name string) (sure bool, err error) {
	names := upwards(claimName(name))
	if zoned, err := q.ZoneProves(ctx, db.ZoneProvesParams{CustomerID: customer, Names: names}); err != nil || zoned {
		return true, err
	}
	c, err := q.ProvenClaim(ctx, db.ProvenClaimParams{CustomerID: customer, Names: names})
	if err == nil {
		return c.Proof != proofLed, nil
	}
	if !store.IsNotFound(err) {
		return true, err
	}
	_, err = q.GetClaim(ctx, db.GetClaimParams{CustomerID: customer, Name: names[0]})
	if store.IsNotFound(err) {
		return true, nil // nothing is known against it
	}
	return err != nil, err
}

// errOthersEntered says to somebody how they get a domain that somebody else has entered and never
// showed to be theirs.
func errOthersEntered(domain string, c db.DomainClaim) error {
	m := proofMessage(c)
	err := connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf(
		"somebody else has entered %s here, and never showed that it is theirs. If it is yours, add a TXT record to its DNS with the name %s and the value %s, and then try again", domain, m.GetRecordName(), m.GetRecordValue()))
	if detail, derr := connectproto.NewErrorDetail(m); derr == nil {
		return err.WithDetail(detail)
	}
	return err
}

// Why somebody loses a domain that they entered, as they read it.
const (
	takenByRecord   = "Somebody else has shown with a record in its DNS that it is theirs, and has it now."
	takenByRegistry = "Nobody had registered it, as the registry says, and somebody else has done so now."
)

// takeDomain takes a domain, with its www., from the site of somebody who never showed that it is
// theirs, and writes to them why.
func (s *Service) takeDomain(ctx context.Context, tx pgx.Tx, q *db.Queries, domain, why string, now time.Time) error {
	st, err := q.SiteOfDomain(ctx, domain)
	if store.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	gone, err := q.TakeSiteDomains(ctx, db.TakeSiteDomainsParams{SiteID: st.ID, Names: []string{domain, claimName(domain), "www." + claimName(domain)}})
	if err != nil {
		return err
	}
	if err := q.PromoteSiteDomain(ctx, st.ID); err != nil {
		return err
	}
	if err := q.RedirectToPrimary(ctx, db.RedirectToPrimaryParams{SiteID: st.ID, Gone: gone}); err != nil {
		return err
	}
	if err := q.DropAliases(ctx, db.DropAliasesParams{SiteID: st.ID, Gone: gone}); err != nil {
		return err
	}
	domain = claimName(domain)
	if err := q.TouchSite(ctx, db.TouchSiteParams{ID: st.ID, Now: now}); err != nil {
		return err
	}
	if _, err := audit.Append(ctx, q, now, audit.Event{
		Action: audit.ActionDomainTaken, TargetType: "site", TargetID: st.ID.String(), Details: map[string]string{"domain": domain, "site": st.Name, "project": st.Project},
	}); err != nil {
		return err
	}
	if st.CustomerID != nil {
		if err := q.UnproveClaims(ctx, db.UnproveClaimsParams{CustomerID: *st.CustomerID, Name: domain}); err != nil {
			return err
		}
		// They may have names below it on other sites, and mail.
		if err := s.claimChanged(ctx, tx, q, db.DomainClaim{CustomerID: *st.CustomerID, Name: domain}); err != nil {
			return err
		}
	}
	if st.CustomerID != nil && s.cfg.Tell != nil {
		if _, err := s.cfg.Tell(ctx, tx, q, *st.CustomerID, domain+" is not in your project "+st.Project+" any more",
			fmt.Sprintf("Your site %s in the project %s had the domain %s. %s\n\nIf the domain is yours, look at who can change its DNS, and tell your host.\n", st.Name, st.Project, domain, why)); err != nil {
			return err
		}
	}
	return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: st.ID.String()})
}

// watchClaims looks at the domains of which nobody knows whose they are, until ctx ends.
func (s *Service) watchClaims(ctx context.Context) {
	t := time.NewTicker(claimsEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.lookAtClaims(ctx); err != nil && ctx.Err() == nil {
			s.log.WarnContext(ctx, "could not look whose some domains are", "error", err)
		}
	}
}

func (s *Service) lookAtClaims(ctx context.Context) error {
	q, now := s.store.Queries(), s.cfg.Now()
	list, err := q.ClaimsToLookAt(ctx, db.ClaimsToLookAtParams{
		Fresh: now.Add(-claimFresh), Newer: now.Add(-claimNewer), Soon: now.Add(-claimSoon + claimsEvery/2), Later: now.Add(-claimLater), Rarely: now.Add(-claimRarely),
	})
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	places := make(chan struct{}, zonesAtOnce)
	for _, c := range list {
		places <- struct{}{}
		wg.Go(func() {
			defer func() { <-places }()
			if err := s.lookAgain(ctx, c); err != nil && ctx.Err() == nil {
				s.log.WarnContext(ctx, "could not look whose a domain is", "domain", c.Name, "error", err)
			}
		})
	}
	wg.Wait()
	return errors.Join(
		q.MarkLeftClaims(ctx, db.MarkLeftClaimsParams{Now: now, Before: now.Add(-claimFresh)}),
		q.DeleteLeftClaims(ctx, db.DeleteLeftClaimsParams{Before: now.Add(-claimLeftFor), ProvenBefore: now.Add(-claimProvenFor)}),
	)
}

func (s *Service) lookAgain(ctx context.Context, c db.DomainClaim) error {
	_, err := s.lookAtClaim(ctx, c.CustomerID, uuid.Nil, c.Name, c.UsedFor, nil)
	return err
}

// claimOf reads the claim of a project's customer for a domain that the project has.
func (s *Service) claimOf(ctx context.Context, project, domain string) (db.DomainClaim, error) {
	id, err := uuid.Parse(project)
	if err != nil {
		return db.DomainClaim{}, errNoProject
	}
	name, err := zone.CheckDomain(strings.TrimPrefix(domain, "*."))
	if err != nil {
		return db.DomainClaim{}, connect.NewError(connect.CodeInvalidArgument, "domain: "+err.Error())
	}
	q := s.store.Queries()
	a, err := q.GetHostingAccount(ctx, id)
	if store.IsNotFound(err) {
		return db.DomainClaim{}, errNoProject
	}
	if err != nil {
		return db.DomainClaim{}, err
	}
	if a.CustomerID != nil {
		w, err := waiting(ctx, q, a.CustomerID)
		if err != nil {
			return db.DomainClaim{}, err
		}
		if c := w.of(name); c != nil {
			return *c, nil
		}
		c, err := q.ProvenClaim(ctx, db.ProvenClaimParams{CustomerID: *a.CustomerID, Names: upwards(claimName(name))})
		if err == nil || !store.IsNotFound(err) {
			return c, err
		}
	}
	return db.DomainClaim{}, errNothingToShow
}

var errNothingToShow = connect.NewError(connect.CodeFailedPrecondition, "nobody has to show anything for this domain")

func (h siteHandler) LookAtDomain(ctx context.Context, req *hostingv1.LookAtDomainRequest) (*hostingv1.LookAtDomainResponse, error) {
	s := h.s
	c, err := s.claimOf(ctx, req.GetProjectId(), req.GetDomain())
	if err != nil {
		return nil, s.fail(ctx, "read whose a domain is", err)
	}
	asked := s.cfg.Now()
	read := func() (err error) {
		c, err = s.store.Queries().GetClaim(ctx, db.GetClaimParams{CustomerID: c.CustomerID, Name: c.Name})
		return err
	}
	if c.State == claimWaits && c.LookedAt != nil {
		// Whoever asks again at once has entered the record meanwhile, so the last answer is no
		// answer to them.
		if soon := c.LookedAt.Add(lookAtDomainAfter).Sub(asked); soon > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(min(soon, lookAtDomainAfter)):
			}
			if err := read(); err != nil {
				return nil, s.fail(ctx, "read whose a domain is", err)
			}
		}
	}
	// Somebody else may have asked for the same one, and had it looked at since.
	if c.State == claimWaits && (c.LookedAt == nil || !c.LookedAt.After(asked)) {
		if err := s.lookAgain(ctx, c); err != nil {
			return nil, s.fail(ctx, "look whose a domain is", err)
		}
		if err := read(); err != nil {
			return nil, s.fail(ctx, "read whose a domain is", err)
		}
	}
	return &hostingv1.LookAtDomainResponse{Proven: c.State != claimWaits}, nil
}

func (h siteHandler) ConfirmDomain(ctx context.Context, req *hostingv1.ConfirmDomainRequest) (*hostingv1.ConfirmDomainResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	c, err := s.claimOf(ctx, req.GetProjectId(), req.GetDomain())
	if err != nil {
		return nil, s.fail(ctx, "read whose a domain is", err)
	}
	if c.State == claimProven {
		return &hostingv1.ConfirmDomainResponse{}, nil
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	c.State, c.Proof = claimProven, proofStaff
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.SaveClaim(ctx, db.SaveClaimParams{CustomerID: c.CustomerID, Name: c.Name, State: c.State, Proof: c.Proof, UsedFor: c.UsedFor, Word: c.Word, Now: now})
		if err != nil || n == 0 {
			return err
		}
		if err := s.proven(ctx, q, c, &p.UserID, &ip, now); err != nil {
			return err
		}
		return s.claimChanged(ctx, tx, q, c)
	})
	if err != nil {
		return nil, s.fail(ctx, "say whose a domain is", err)
	}
	return &hostingv1.ConfirmDomainResponse{}, nil
}
