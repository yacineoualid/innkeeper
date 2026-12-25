// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"strconv"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// How long a site's pages can be kept (ADR-0032, decision 3).
const (
	minCacheSeconds = 10
	maxCacheSeconds = 3600
)

// SetSiteCache turns a site's page cache on, for a time, or off.
func (h siteHandler) SetSiteCache(ctx context.Context, req *hostingv1.SetSiteCacheRequest) (*hostingv1.SetSiteCacheResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	seconds := req.GetSeconds()
	if seconds != 0 && (seconds < minCacheSeconds || seconds > maxCacheSeconds) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "keep pages for 10 seconds to an hour, or not at all")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		account = st.AccountID
		if seconds != 0 && st.Kind == site.KindStatic {
			return connect.NewError(connect.CodeFailedPrecondition, "the edge serves a static site's files itself, so there is nothing to keep")
		}
		if int64(seconds) == int64(st.CacheSeconds) {
			return nil
		}
		if err := q.SetSiteCache(ctx, db.SetSiteCacheParams{ID: id, Seconds: int32(seconds), Now: now}); err != nil { //nolint:gosec // at most 3600
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionSiteCacheChanged, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "site", TargetID: id.String(),
			Details: map[string]string{"name": st.Name, "seconds": strconv.FormatUint(uint64(seconds), 10)},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a site's page cache", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetSiteCacheResponse{Site: m}, nil
}

// EmptySiteCache has a site's server forget its pages.
func (h siteHandler) EmptySiteCache(ctx context.Context, req *hostingv1.EmptySiteCacheRequest) (*hostingv1.EmptySiteCacheResponse, error) {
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
	if st.CacheSeconds == 0 || st.Kind == site.KindStatic {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the site has no page cache")
	}
	resp, err := h.s.nodes.Ask(ctx, st.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_EmptyPageCache{
		EmptyPageCache: &agentv1.EmptyPageCacheRequest{SiteId: id.String()},
	}}, 0)
	if err := h.s.askError(ctx, "ask the server to empty the page cache", resp, err); err != nil {
		return nil, err
	}
	return &hostingv1.EmptySiteCacheResponse{}, nil
}
