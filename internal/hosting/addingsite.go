// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// What the page needs on which somebody adds a site (ADR-0081): what a typed domain would be, before
// anything is made, and files of their own that go into a new site.

// errOnlyLooked ends a transaction in which nothing was to stay.
var errOnlyLooked = errors.New("only looked")

// LookAtName goes by the rules by which a site gets a domain, and keeps nothing: neither that somebody asked,
// nor what the DNS said.
func (h siteHandler) LookAtName(ctx context.Context, req *hostingv1.LookAtNameRequest) (*hostingv1.LookAtNameResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	res := &hostingv1.LookAtNameResponse{Domain: strings.TrimSpace(req.GetDomain())}
	names, err := newDomains(req.GetDomain(), false, true)
	if err != nil || len(names) == 0 {
		res.Problem = "enter a domain, such as example.com"
		if err != nil {
			res.Problem = textOf(err)
		}
		return res, nil
	}
	// Whoever tries one name after the other could learn which are here. Making sites has a limit for that.
	if ok, _ := s.looks.AllowPerson(p.UserID); !ok {
		return nil, connect.NewError(connect.CodeResourceExhausted, "many domains were looked at in a short time: wait a minute")
	}
	name := names[0].name
	res.Domain = name
	var a db.HostingAccount
	var known, zoned bool // they have shown that it is theirs; its DNS is here, and in use
	err = s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		var err error
		if a, err = q.GetHostingAccount(ctx, id); err != nil {
			return err
		}
		if _, err := h.freeDomain(ctx, q, a, name, false); err != nil {
			if res.Problem = whyRefused(err); res.Problem == "" {
				return err
			}
		}
		if st, err := q.SiteWithDomain(ctx, name); err == nil && st.AccountID == a.ID {
			res.Site, res.Problem = st.Name, name+" is that of your site "+st.Name
		} else if err == nil && res.Problem == "" {
			res.Problem = name + " already belongs to a site"
		} else if err != nil && !store.IsNotFound(err) {
			return err
		}
		if z, err := q.ZoneForNames(ctx, db.ZoneForNamesParams{Name: name, CustomerID: a.CustomerID}); err == nil {
			res.Zone, zoned = z.Name, inUse(z.Leads)
		} else if !store.IsNotFound(err) {
			return err
		}
		if known, err = provenOrHosts(ctx, q, a.CustomerID, name); err != nil {
			return err
		}
		return errOnlyLooked
	})
	if store.IsNotFound(err) {
		return nil, errNoProject
	}
	if !errors.Is(err, errOnlyLooked) {
		return nil, s.fail(ctx, "look at a domain", err)
	}
	if res.GetProblem() != "" {
		return res, nil
	}
	here, err := addressesHere(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the public addresses", err)
	}
	if zoned {
		// Its record comes with the site. Whoever looks for it before gets no for an answer, and the DNS keeps that
		// for a while: then the new site would seem to lead nowhere.
		res.LeadsHere = true
		return res, nil
	}
	c := h.checkDomain(ctx, name, here)
	res.LeadsHere, res.Addresses = c.GetPointsHere(), c.GetAddresses()
	res.ToShow = res.GetLeadsHere() && !known && !p.Can(auth.PermProjectsManage)
	return res, nil
}

// inUse reports whether the internet asks our name servers for a zone, or some of it does.
func inUse(leads string) bool { return leads == "used" || leads == "partly" }

// addressesHere are the public addresses of the server, to which domains lead.
func addressesHere(ctx context.Context, q *db.Queries) (map[netip.Addr]bool, error) {
	ipv4, ipv6, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return nil, err
	}
	out := map[netip.Addr]bool{}
	for _, v := range []string{ipv4, ipv6} {
		if ip, err := netip.ParseAddr(v); err == nil {
			out[ip.Unmap()] = true
		}
	}
	return out, nil
}

const (
	// askAgain is how long lies between two questions to a site that could not be reached, at first, and askMost at
	// most: each asks for a certificate, and who issues those counts what fails.
	askAgain, askMost = 10 * time.Second, 10 * time.Minute
	// askKept is how long is remembered what came of it.
	askKept = time.Hour
	// recordComes is within what time a new site has its record in the zone.
	recordComes = time.Minute
)

// askings are the questions to sites that could not be reached yet.
type askings struct {
	mu   sync.Mutex
	last map[uuid.UUID]asking
}

type asking struct {
	at    time.Time
	host  string
	fails int
	said  string
}

// wait returns what came of the last question, if it is too soon for another.
func (a *askings) wait(id uuid.UUID, host string, now time.Time) (said string, wait bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l, ok := a.last[id]
	if !ok || l.host != host {
		return "", false
	}
	return l.said, now.Before(l.at.Add(min(askMost, askAgain<<min(l.fails-1, 10))))
}

func (a *askings) keep(id uuid.UUID, host, said string, reached bool, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.last == nil {
		a.last = map[uuid.UUID]asking{}
	}
	for k, l := range a.last {
		if now.Sub(l.at) > askKept {
			delete(a.last, k)
		}
	}
	l := a.last[id]
	if delete(a.last, id); reached {
		return
	}
	if l.host != host {
		l.fails = 0
	}
	a.last[id] = asking{at: now, host: host, fails: l.fails + 1, said: said}
}

// AskSite asks nobody whose domain leads elsewhere: a certificate cannot be had for it then, and each try counts.
func (h siteHandler) AskSite(ctx context.Context, req *hostingv1.AskSiteRequest) (*hostingv1.AskSiteResponse, error) {
	s, q := h.s, h.s.store.Queries()
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	st, err := q.GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || (err == nil && st.RemovedAt != nil) {
		return nil, errNoSite
	}
	if err != nil {
		return nil, s.fail(ctx, "read the site", err)
	}
	address, err := addressNow(ctx, q, id)
	if err != nil {
		return nil, s.fail(ctx, "read the site's address", err)
	}
	res := &hostingv1.AskSiteResponse{Host: strings.TrimPrefix(address, "https://")}
	if res.GetHost() == "" {
		return res, nil
	}
	if res.LeadsHere, res.Addresses, err = h.leadsHere(ctx, q, id, res.GetHost()); err != nil {
		return nil, s.fail(ctx, "look where a site's domain leads", err)
	}
	if !res.GetLeadsHere() {
		return res, nil
	}
	said, wait := s.askings.wait(id, res.GetHost(), s.cfg.Now())
	if wait {
		res.Problem = said
		return res, nil
	}
	resp, err := s.ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_VisitSite{VisitSite: &agentv1.VisitSiteRequest{Host: res.GetHost()}}}, visitTimeout)
	if err := s.askError(ctx, "ask a site for its first page", resp, err); err != nil {
		return nil, err
	}
	res.Problem = resp.GetVisitSite().GetProblem()
	// Whatever it answered, there was a certificate for it.
	res.Reached = res.GetProblem() == "" || strings.HasPrefix(res.GetProblem(), "it answered ")
	s.askings.keep(id, res.GetHost(), res.GetProblem(), res.GetReached(), s.cfg.Now())
	return res, nil
}

// leadsHere reports whether the main address of a site leads to this server, or where it leads instead.
func (h siteHandler) leadsHere(ctx context.Context, q *db.Queries, id uuid.UUID, host string) (bool, []string, error) {
	domains, err := q.ListSiteDomains(ctx, []uuid.UUID{id})
	if err != nil {
		return false, nil, err
	}
	n := slices.IndexFunc(domains, func(d db.SiteDomain) bool { return d.Name == host })
	if n < 0 {
		return true, nil, nil // its preview
	}
	zones, err := q.DomainsWithZone(ctx, []uuid.UUID{id})
	if err != nil {
		return false, nil, err
	}
	for _, z := range zones {
		if z.Name != host || !inUse(z.Leads) {
			continue
		}
		if z.ByItself {
			served, err := q.ZoneIsServed(ctx, z.ZoneID)
			return served, nil, err
		}
		if h.s.cfg.Now().Sub(domains[n].CreatedAt) < recordComes {
			return false, nil, nil
		}
		// A record of the zone's own says where it leads.
	}
	here, err := addressesHere(ctx, q)
	if err != nil {
		return false, nil, err
	}
	c := h.checkDomain(ctx, host, here)
	return c.GetPointsHere(), c.GetAddresses(), nil
}

// provenOrHosts reports whether nobody has to show whose a domain is, as it is the host's own project, or as they
// did already.
func provenOrHosts(ctx context.Context, q *db.Queries, customer *uuid.UUID, name string) (bool, error) {
	if customer == nil {
		return true, nil
	}
	names := upwards(claimName(name))
	if zoned, err := q.ZoneProves(ctx, db.ZoneProvesParams{CustomerID: *customer, Names: names}); err != nil || zoned {
		return zoned, err
	}
	_, err := q.ProvenClaim(ctx, db.ProvenClaimParams{CustomerID: *customer, Names: names})
	if err == nil || !store.IsNotFound(err) {
		return err == nil, err
	}
	// When they entered it before, it led elsewhere: then they do not have to show it either.
	c, err := q.GetClaim(ctx, db.GetClaimParams{CustomerID: *customer, Name: names[0]})
	if store.IsNotFound(err) {
		return false, nil
	}
	return err == nil && c.State == claimOpen, err
}

// whyRefused is why somebody cannot have something, and empty for all that is no such refusal.
func whyRefused(err error) string {
	switch connect.CodeOf(err) {
	case connect.CodeFailedPrecondition, connect.CodeInvalidArgument, connect.CodeAlreadyExists:
		return textOf(err)
	default:
		return ""
	}
}

func textOf(err error) string {
	var c *connect.Error
	if errors.As(err, &c) {
		return c.Message()
	}
	return err.Error()
}

// fileSite is a site whose files somebody brings.
func (h fileHandler) fileSite(ctx context.Context, siteID string) (db.GetSiteForSyncRow, fileTarget, error) {
	var none db.GetSiteForSyncRow
	id, err := uuid.Parse(siteID)
	if err != nil {
		return none, fileTarget{}, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	st, err := h.s.store.Queries().GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || (err == nil && st.RemovedAt != nil) {
		return none, fileTarget{}, errNoSite
	}
	if err != nil {
		return none, fileTarget{}, h.s.fail(ctx, "read the site", err)
	}
	t, err := h.target(ctx, st.AccountID.String())
	return st, t, err
}

func (h fileHandler) UnpackIntoSite(ctx context.Context, req *hostingv1.UnpackIntoSiteRequest) (*hostingv1.UnpackIntoSiteResponse, error) {
	st, t, err := h.fileSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	if st.Kind == site.KindApp {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "an app answers for this site, so it has no files of its own")
	}
	file, _, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, t.a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartUnpack{StartUnpack: &agentv1.StartUnpackRequest{
		Account: t.a.Name, Uid: uint32(t.a.Uid), Site: st.Name, File: file, //nolint:gosec // from the reserved range
	}}}, fileTimeout)
	if err := h.s.askError(ctx, "unpack a file into the site", resp, err); err != nil {
		return nil, err
	}
	ip := auth.PeerAddr(ctx)
	err = h.s.store.Tx(context.WithoutCancel(ctx), func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, h.s.cfg.Now(), audit.Event{
			Action: audit.ActionSiteFilled, ActorUserID: &t.user, ActorIP: &ip, TargetType: "site", TargetID: st.ID.String(),
			Details: map[string]string{"name": st.Name, "project": t.a.Name},
		})
		return err
	})
	if err != nil {
		return nil, h.s.fail(ctx, "record that a site was filled", err)
	}
	return &hostingv1.UnpackIntoSiteResponse{}, nil
}

func (h fileHandler) ReadUnpacking(ctx context.Context, req *hostingv1.ReadUnpackingRequest) (*hostingv1.ReadUnpackingResponse, error) {
	st, t, err := h.fileSite(ctx, req.GetSiteId())
	if err != nil {
		return nil, err
	}
	resp, err := h.s.ask(ctx, t.a.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadUnpack{ReadUnpack: &agentv1.ReadUnpackRequest{
		Account: t.a.Name, Site: st.Name,
	}}}, fileTimeout)
	if err := h.s.askError(ctx, "read how far the unpacking is", resp, err); err != nil {
		return nil, err
	}
	u := resp.GetReadUnpack().GetProgress()
	if u == nil {
		return &hostingv1.ReadUnpackingResponse{}, nil
	}
	return &hostingv1.ReadUnpackingResponse{Unpacking: &hostingv1.Unpacking{
		State: map[agentv1.UnpackProgress_State]hostingv1.UnpackingState{
			agentv1.UnpackProgress_STATE_RUNNING: hostingv1.UnpackingState_UNPACKING_STATE_RUNNING,
			agentv1.UnpackProgress_STATE_DONE:    hostingv1.UnpackingState_UNPACKING_STATE_DONE,
			agentv1.UnpackProgress_STATE_FAILED:  hostingv1.UnpackingState_UNPACKING_STATE_FAILED,
		}[u.GetState()],
		Files: u.GetFiles(), AllFiles: u.GetAllFiles(), Bytes: u.GetBytes(), AllBytes: u.GetAllBytes(), Problem: u.GetProblem(),
		FirstPage: u.GetFirstPage(), LeftOut: u.GetLeftOut(), LeftOutCount: u.GetLeftOutCount(), Beside: u.GetBeside(),
	}}, nil
}
