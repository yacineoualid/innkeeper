// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// The edge keeps the pages of sites that want it (ADR-0032). When something
// changes behind a site by the agent's hand, it has the edge forget them, so
// that nobody sees the site as it was.

// emptyPages forgets the pages of all sites of an account.
func (s *sites) emptyPages(ctx context.Context, acct string) {
	if s.objects == nil {
		return
	}
	for _, o := range s.objects(site.Kind) {
		spec := o.GetSite()
		if spec.GetAccount() != acct || spec.GetPageCacheSeconds() == 0 || o.GetDeleted() {
			continue
		}
		if err := s.edge.EmptyAccountCache(ctx, spec.GetUid()); err != nil && s.log != nil {
			// They are gone by themselves once their time is over.
			s.log.Warn("cannot empty the page cache", "account", acct, "error", err)
		}
		return
	}
}

// changed forgets a site's pages if it was changed since it was applied last.
// The edge does so itself if the change shows in its routes. A new version of
// PHP does not.
func (s *sites) changed(ctx context.Context, obj *agentv1.DesiredObject) {
	s.mu.Lock()
	was, known := s.applied[obj.GetId()]
	if s.applied == nil {
		s.applied = map[string]int64{}
	}
	s.applied[obj.GetId()] = obj.GetGeneration()
	s.mu.Unlock()
	if !known || was == obj.GetGeneration() || obj.GetSite().GetPageCacheSeconds() == 0 {
		return
	}
	if err := s.edge.EmptyCache(ctx, obj.GetId()); err != nil && s.log != nil {
		s.log.Warn("cannot empty the page cache", "site", obj.GetSite().GetName(), "error", err)
	}
}

// emptyCache answers a person who wants a site's pages forgotten now.
func (s *sites) emptyCache(ctx context.Context, r *agentv1.EmptyPageCacheRequest) *agentv1.AgentResponse {
	found := false
	if s.objects != nil {
		for _, o := range s.objects(site.Kind) {
			found = found || o.GetId() == r.GetSiteId() && !o.GetDeleted()
		}
	}
	if !found {
		return refusal(agentv1.AgentError_CODE_NOT_FOUND, "this server has no such site")
	}
	if err := s.edge.EmptyCache(ctx, r.GetSiteId()); err != nil {
		return refusal(agentv1.AgentError_CODE_FAILED, "the edge did not empty the page cache: "+err.Error())
	}
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_EmptyPageCache{EmptyPageCache: &agentv1.EmptyPageCacheResponse{}}}
}
