// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Passwords of a site's rules (ADR-0040, decision 4). bcrypt reads no more than 72 bytes.
const (
	minRulePassword = 8
	maxRulePassword = 72
	// maxNewPasswords is how many one request may bring: each takes a moment to hash.
	maxNewPasswords = 40
)

var accessKinds = map[hostingv1.SiteAccessKind]siterules.Kind{
	hostingv1.SiteAccessKind_SITE_ACCESS_KIND_PASSWORD: siterules.Password, hostingv1.SiteAccessKind_SITE_ACCESS_KIND_EVERYBODY: siterules.Everybody,
	hostingv1.SiteAccessKind_SITE_ACCESS_KIND_ONLY_FROM: siterules.OnlyFrom, hostingv1.SiteAccessKind_SITE_ACCESS_KIND_NEVER_FROM: siterules.NeverFrom,
}

var filterModes = map[hostingv1.SiteFilterMode]siterules.Mode{
	hostingv1.SiteFilterMode_SITE_FILTER_MODE_UNSPECIFIED: "", hostingv1.SiteFilterMode_SITE_FILTER_MODE_TELL: siterules.Tell, hostingv1.SiteFilterMode_SITE_FILTER_MODE_REFUSE: siterules.Refuse,
}

// GetSiteRules returns what the edge does before a site sees a request.
func (h siteHandler) GetSiteRules(ctx context.Context, req *hostingv1.GetSiteRulesRequest) (*hostingv1.GetSiteRulesResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	st, err := h.s.store.Queries().GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || err == nil && st.RemovedAt != nil {
		return nil, errNoSite
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the site", err)
	}
	rules, err := readRules(st.Rules)
	if err != nil {
		return nil, h.s.fail(ctx, "read the site's rules", err)
	}
	return &hostingv1.GetSiteRulesResponse{Rules: rulesMessage(rules), Version: uint64(st.RulesVersion)}, nil //nolint:gosec // it only grows
}

// SetSiteRules replaces them.
func (h siteHandler) SetSiteRules(ctx context.Context, req *hostingv1.SetSiteRulesRequest) (*hostingv1.SetSiteRulesResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	rules, err := newRules(req.GetRules())
	if err != nil {
		return nil, err
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var version uint64
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		version = uint64(st.RulesVersion) //nolint:gosec // it only grows
		if req.GetVersion() != version {
			return connect.NewError(connect.CodeAborted, "somebody else changed the rules in the meantime: load the page again")
		}
		old, err := readRules(st.Rules)
		if err != nil {
			return err
		}
		keepPasswords(rules, old)
		if err := rules.Clean(); err != nil {
			return connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
		if rules.Equal(old) {
			return nil
		}
		b, err := json.Marshal(rules)
		if err != nil {
			return err
		}
		version++
		if err := q.SetSiteRules(ctx, db.SetSiteRulesParams{ID: id, Rules: b, Now: now}); err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteRulesChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: id.String(),
			Details: map[string]string{
				"name": st.Name, "redirects": strconv.Itoa(len(rules.Redirects)), "access": strconv.Itoa(len(rules.Access)), "headers": strconv.Itoa(len(rules.Headers)),
				"filter": cmp.Or(string(rules.Filter.Mode), "off"),
			},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a site's rules", err)
	}
	return &hostingv1.SetSiteRulesResponse{Rules: rulesMessage(rules), Version: version}, nil
}

func readRules(b []byte) (*siterules.Rules, error) {
	r := &siterules.Rules{}
	if len(b) == 0 {
		return r, nil
	}
	return r, json.Unmarshal(b, r)
}

// newRules reads what somebody asks for, with new passwords hashed. A user without one
// has no hash yet.
func newRules(m *hostingv1.SiteRules) (*siterules.Rules, error) {
	out, passwords := &siterules.Rules{}, 0
	for _, r := range m.GetRedirects() {
		out.Redirects = append(out.Redirects, siterules.Redirect{From: r.GetFrom(), To: r.GetTo(), ForNow: r.GetForNow()})
	}
	for _, a := range m.GetAccess() {
		n := siterules.Access{Path: a.GetPath(), Kind: accessKinds[a.GetKind()], Networks: a.GetNetworks()}
		for _, u := range a.GetUsers() {
			hash := ""
			if pw := u.GetPassword(); pw != "" {
				if len(pw) < minRulePassword || len(pw) > maxRulePassword {
					return nil, connect.NewError(connect.CodeInvalidArgument, "the password of "+strconv.Quote(u.GetName())+" needs 8 to 72 characters")
				}
				if passwords++; passwords > maxNewPasswords {
					return nil, connect.NewError(connect.CodeInvalidArgument, "these are too many new passwords at once")
				}
				b, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
				if err != nil {
					return nil, connect.NewError(connect.CodeInvalidArgument, "the password of "+strconv.Quote(u.GetName())+" cannot be used")
				}
				hash = string(b)
			}
			n.Users = append(n.Users, siterules.User{Name: u.GetName(), Hash: hash})
		}
		out.Access = append(out.Access, n)
	}
	for _, x := range m.GetHeaders() {
		out.Headers = append(out.Headers, siterules.Header{Name: x.GetName(), Value: x.GetValue()})
	}
	out.Filter.Mode = filterModes[m.GetFilter().GetMode()]
	for _, e := range m.GetFilter().GetExceptions() {
		out.Filter.Exceptions = append(out.Filter.Exceptions, siterules.Exception{Rule: e.GetRule(), Path: e.GetPath()})
	}
	p := m.GetErrorPages()
	out.Pages = siterules.Pages{NotFound: p.GetNotFound(), Forbidden: p.GetForbidden(), Broken: p.GetBroken()}
	return out, nil
}

// keepPasswords gives users without a new password the one that they had at the same path.
func keepPasswords(rules, old *siterules.Rules) {
	type key struct{ path, name string }
	had := map[key]string{}
	for _, a := range old.Access {
		for _, u := range a.Users {
			had[key{a.Path, u.Name}] = u.Hash
		}
	}
	for i := range rules.Access {
		a := &rules.Access[i]
		for j := range a.Users {
			if u := &a.Users[j]; u.Hash == "" {
				u.Hash = had[key{a.Path, u.Name}]
			}
		}
	}
}

func rulesMessage(r *siterules.Rules) *hostingv1.SiteRules {
	out := &hostingv1.SiteRules{ErrorPages: &hostingv1.SiteErrorPages{NotFound: r.Pages.NotFound, Forbidden: r.Pages.Forbidden, Broken: r.Pages.Broken}}
	for _, d := range r.Redirects {
		out.Redirects = append(out.Redirects, &hostingv1.SiteRedirect{From: d.From, To: d.To, ForNow: d.ForNow})
	}
	for _, a := range r.Access {
		m := &hostingv1.SiteAccess{Path: a.Path, Networks: a.Networks}
		for k, v := range accessKinds {
			if v == a.Kind {
				m.Kind = k
			}
		}
		for _, u := range a.Users {
			m.Users = append(m.Users, &hostingv1.SiteAccessUser{Name: u.Name})
		}
		out.Access = append(out.Access, m)
	}
	for _, h := range r.Headers {
		out.Headers = append(out.Headers, &hostingv1.SiteHeader{Name: h.Name, Value: h.Value})
	}
	out.Filter = &hostingv1.SiteFilter{}
	for k, v := range filterModes {
		if v == r.Filter.Mode {
			out.Filter.Mode = k
		}
	}
	for _, e := range r.Filter.Exceptions {
		out.Filter.Exceptions = append(out.Filter.Exceptions, &hostingv1.SiteFilterException{Rule: e.Rule, Path: e.Path})
	}
	return out
}

// rulesSpec is what a site's server gets; nil for a site without rules.
func rulesSpec(b []byte) (*agentv1.SiteRulesSpec, error) {
	r, err := readRules(b)
	if err != nil {
		return nil, errors.Join(errors.New("the site's rules cannot be read"), err)
	}
	if r.IsZero() {
		return nil, nil
	}
	out := &agentv1.SiteRulesSpec{NotFoundPage: r.Pages.NotFound, ForbiddenPage: r.Pages.Forbidden, BrokenPage: r.Pages.Broken, Filter: string(r.Filter.Mode)}
	for _, d := range r.Redirects {
		out.Redirects = append(out.Redirects, &agentv1.SiteRedirectSpec{From: d.From, To: d.To, ForNow: d.ForNow})
	}
	for _, a := range r.Access {
		m := &agentv1.SiteAccessSpec{Path: a.Path, Kind: string(a.Kind), Networks: a.Networks}
		for _, u := range a.Users {
			m.Users = append(m.Users, &agentv1.SiteAccessUserSpec{Name: u.Name, PasswordHash: u.Hash})
		}
		out.Access = append(out.Access, m)
	}
	for _, h := range r.Headers {
		out.Headers = append(out.Headers, &agentv1.SiteHeaderSpec{Name: h.Name, Value: h.Value})
	}
	for _, e := range r.Filter.Exceptions {
		out.FilterExceptions = append(out.FilterExceptions, &agentv1.SiteFilterExceptionSpec{Rule: e.Rule, Path: e.Path})
	}
	return out, nil
}

// ListSiteAttacks asks a site's server what looked like an attack.
func (h siteHandler) ListSiteAttacks(ctx context.Context, req *hostingv1.ListSiteAttacksRequest) (*hostingv1.ListSiteAttacksResponse, error) {
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	st, err := h.s.store.Queries().GetSiteForSync(ctx, id)
	if store.IsNotFound(err) || err == nil && st.RemovedAt != nil {
		return nil, errNoSite
	}
	if err != nil {
		return nil, h.s.fail(ctx, "read the site", err)
	}
	resp, err := h.s.ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadSiteAttacks{ReadSiteAttacks: &agentv1.ReadSiteAttacksRequest{SiteId: id.String()}}}, 0)
	if err := h.s.askError(ctx, "ask the server for attacks", resp, err); err != nil {
		return nil, err
	}
	out := &hostingv1.ListSiteAttacksResponse{}
	for _, a := range resp.GetReadSiteAttacks().GetAttacks() {
		m := &hostingv1.SiteAttack{At: a.GetAt(), From: a.GetFrom(), Method: a.GetMethod(), Path: a.GetPath(), Refused: a.GetRefused(), Times: a.GetTimes()}
		for _, s := range a.GetSigns() {
			m.Signs = append(m.Signs, &hostingv1.SiteAttackSign{Rule: s.GetRule(), Where: s.GetWhere()})
		}
		out.Attacks = append(out.Attacks, m)
	}
	return out, nil
}
