// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"net/netip"
	"strings"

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
	var known bool // they have shown that it is theirs, or its DNS is here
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
			res.Zone = z.Name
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
	ipv4, ipv6, err := setup.PublicAddresses(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the public addresses", err)
	}
	here := map[netip.Addr]bool{}
	for _, v := range []string{ipv4, ipv6} {
		if ip, err := netip.ParseAddr(v); err == nil {
			here[ip.Unmap()] = true
		}
	}
	c := h.checkDomain(ctx, name, here)
	res.LeadsHere, res.Addresses = c.GetPointsHere(), c.GetAddresses()
	res.ToShow = res.GetLeadsHere() && !known && !p.Can(auth.PermProjectsManage)
	return res, nil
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
