// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/filterlist"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
)

// rulesOf reads what the edge does before a site sees a request, and checks it again: it
// goes into the edge's table and Apache's settings.
func rulesOf(spec *agentv1.SiteSpec) (*siterules.Rules, error) {
	m := spec.GetRules()
	if m == nil {
		return nil, nil
	}
	r := &siterules.Rules{Pages: siterules.Pages{NotFound: m.GetNotFoundPage(), Forbidden: m.GetForbiddenPage(), Broken: m.GetBrokenPage()}}
	for _, d := range m.GetRedirects() {
		r.Redirects = append(r.Redirects, siterules.Redirect{From: d.GetFrom(), To: d.GetTo(), ForNow: d.GetForNow()})
	}
	for _, a := range m.GetAccess() {
		n := siterules.Access{Path: a.GetPath(), Kind: siterules.Kind(a.GetKind()), Networks: a.GetNetworks()}
		for _, u := range a.GetUsers() {
			n.Users = append(n.Users, siterules.User{Name: u.GetName(), Hash: u.GetPasswordHash()})
		}
		r.Access = append(r.Access, n)
	}
	for _, h := range m.GetHeaders() {
		r.Headers = append(r.Headers, siterules.Header{Name: h.GetName(), Value: h.GetValue()})
	}
	r.Filter.Mode = siterules.Mode(m.GetFilter())
	for _, e := range m.GetFilterExceptions() {
		r.Filter.Exceptions = append(r.Filter.Exceptions, siterules.Exception{Rule: e.GetRule(), Path: e.GetPath()})
	}
	return r, r.Clean()
}

// edgeRules are a site's rules for the edge, which finds the pages for errors below the
// site's root.
func (s *sites) edgeRules(id string, spec *agentv1.SiteSpec, home, root string) *edgeapi.Rules {
	r, err := rulesOf(spec) // siteOf checked it
	if err != nil || r.IsZero() {
		return nil
	}
	out := &edgeapi.Rules{Rules: *r, Home: home, Root: root}
	if r.Filter.Mode != "" {
		out.Site, out.Project = id, spec.GetAccount()
		out.WordPress = spec.GetKind() == site.KindPHP && isWordPress(filepath.Join(s.root, home), root)
	}
	return out
}

// isWordPress reports whether there is a WordPress in a folder below a home.
func isWordPress(home, folder string) bool {
	root, err := os.OpenRoot(home)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	for _, name := range []string{"wp-load.php", "wp-includes/version.php"} {
		if fi, err := root.Lstat(path.Join(folder, name)); err != nil || !fi.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// filterSocket is what systemd starts ik-filter with. It is on while a site has the filter.
const filterSocket, filterService = "innkeeper-filter.socket", "innkeeper-filter.service"

// ensureFilter turns the filter on or off for the node's sites. Those without it do not
// need it, so a failure is theirs alone who want it.
func (s *sites) ensureFilter(ctx context.Context) error {
	if s.systemctl == nil || s.objects == nil {
		return nil
	}
	wanted := false
	for _, o := range s.objects(site.Kind) {
		if spec, bad := siteOf(o); bad == nil && !o.GetDeleted() {
			wanted = wanted || spec.GetRules().GetFilter() != ""
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.filterIs != nil && *s.filterIs == wanted {
		return nil
	}
	args := []string{"disable", "--now", filterSocket, filterService}
	if wanted {
		args = []string{"enable", "--now", filterSocket}
	}
	if err := s.systemctl(ctx, args...); err != nil {
		return err
	}
	s.filterIs = &wanted
	return nil
}

// lookForWordPress tells the edge if WordPress came to a site with the filter, or left it.
func (s *sites) lookForWordPress(ctx context.Context) {
	if s.objects == nil || !slices.ContainsFunc(s.objects(site.Kind), func(o *agentv1.DesiredObject) bool {
		return !o.GetDeleted() && o.GetSite().GetRules().GetFilter() != "" && o.GetSite().GetKind() == site.KindPHP
	}) {
		return
	}
	if r := s.publish(ctx); r != nil && s.log != nil {
		s.log.Warn("the edge's table", "problem", r.Message)
	}
}

// forgetAttacks removes the list of a site that is gone.
func (s *sites) forgetAttacks(id string) error {
	root, err := os.OpenRoot(filepath.Join(s.root, filterlist.Dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := root.Remove(id + ".json"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// readAttacks answers what looked like an attack on a site.
func (s *sites) readAttacks(r *agentv1.ReadSiteAttacksRequest) *agentv1.AgentResponse {
	found := false
	if s.objects != nil {
		for _, o := range s.objects(site.Kind) {
			found = found || o.GetId() == r.GetSiteId() && !o.GetDeleted()
		}
	}
	if !found {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "this server has no such site")
	}
	list, err := filterlist.Read(filepath.Join(s.root, filterlist.Dir), r.GetSiteId(), time.Now())
	if err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the list of attacks cannot be read: "+oneLine(err))
	}
	out := &agentv1.ReadSiteAttacksResponse{}
	for _, e := range list {
		a := &agentv1.SiteAttack{At: timestamppb.New(e.At), From: e.From, Method: e.Method, Path: e.Path, Refused: e.Refused, Times: upTo32(uint64(e.Times))} //nolint:gosec // checked by Read
		for _, f := range e.Found {
			a.Signs = append(a.Signs, &agentv1.SiteAttackSign{Rule: upTo32(uint64(max(0, f.Rule))), Where: f.Where}) //nolint:gosec // not negative
		}
		out.Attacks = append(out.Attacks, a)
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_ReadSiteAttacks{ReadSiteAttacks: out}}
}
