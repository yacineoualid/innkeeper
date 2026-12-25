// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"connectrpc.com/connect/v2"

	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
	"github.com/yacineoualid/innkeeper/internal/jobs"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// A closed site (ADR-0027, decision 4) has a key, which lets in the browsers
// that have it. The panel gives it to a new tab; the server has its hash.

// siteLockAAD binds a sealed key to its site.
func siteLockAAD(id uuid.UUID) []byte { return []byte("site-lock:" + id.String()) }

// lock closes a site with a new key. The caller holds the project's lock.
func (h siteHandler) lock(ctx context.Context, q *db.Queries, id uuid.UUID, now time.Time) error {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails
	key := base64.RawURLEncoding.EncodeToString(raw)
	sealed, err := containerHandler(h).seal(key, siteLockAAD(id))
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(key))
	return q.SetSiteLock(ctx, db.SetSiteLockParams{ID: id, LockKeySealed: sealed, LockSha256: sum[:], Now: now})
}

func (h siteHandler) SetSiteLock(ctx context.Context, req *hostingv1.SetSiteLockRequest) (*hostingv1.SetSiteLockResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var account uuid.UUID
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		account = st.AccountID
		if req.GetLocked() == (st.LockSha256 != nil) {
			return nil
		}
		action := audit.ActionSiteLocked
		if req.GetLocked() {
			err = h.lock(ctx, q, id, now)
		} else {
			action = audit.ActionSiteUnlocked
			err = q.SetSiteLock(ctx, db.SetSiteLockParams{ID: id, Now: now})
		}
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, now, audit.Event{
			Action: action, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name},
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, tx, jobs.Event{Type: EventSiteChanged, Subject: id.String()})
	})
	if err != nil {
		return nil, s.fail(ctx, "close or open a site", err)
	}
	m, err := h.one(ctx, account, id)
	if err != nil {
		return nil, err
	}
	return &hostingv1.SetSiteLockResponse{Site: m}, nil
}

func (h siteHandler) OpenLockedSite(ctx context.Context, req *hostingv1.OpenLockedSiteRequest) (*hostingv1.OpenLockedSiteResponse, error) {
	s := h.s
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetSiteId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the site ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	res := &hostingv1.OpenLockedSiteResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		st, err := lockSite(ctx, q, id)
		if err != nil {
			return err
		}
		if st.LockKeySealed == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "the site is open to everyone already")
		}
		host, err := lockedHost(ctx, q, id, req.GetDomain())
		if err != nil {
			return err
		}
		if s.cfg.Keyring == nil {
			return connect.NewError(connect.CodeFailedPrecondition, "this control plane has no key-encryption key to open secrets with")
		}
		key, err := s.cfg.Keyring.Open(st.LockKeySealed, siteLockAAD(id))
		if err != nil {
			return err
		}
		res.Url, res.Key = "https://"+host+edgeapi.OpenPath, string(key)
		if res.Path, err = s.setupPath(ctx, q, st.ContainerAppID); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionLockedSiteOpened, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "site", TargetID: id.String(), Details: map[string]string{"name": st.Name, "domain": host},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "let a browser in to a closed site", err)
	}
	return res, nil
}

// lockedHost is the domain of a site to let a browser in to: the one that
// was asked for, if it serves the site, or else its primary or its preview.
func lockedHost(ctx context.Context, q *db.Queries, id uuid.UUID, asked string) (string, error) {
	st, err := q.GetSiteForSync(ctx, id)
	if err != nil {
		return "", err
	}
	domains, err := q.ListSiteDomains(ctx, []uuid.UUID{id}) // the primary first
	if err != nil {
		return "", err
	}
	ipv4, _, err := setup.PublicAddresses(ctx, q)
	if err != nil {
		return "", err
	}
	var hosts []string
	for _, d := range domains {
		if d.RedirectTo == nil {
			hosts = append(hosts, d.Name)
		}
	}
	if preview := site.PreviewDomain(st.Name, st.AccountName, ipv4); preview != "" {
		hosts = append(hosts, preview)
	}
	switch {
	case len(hosts) == 0:
		return "", connect.NewError(connect.CodeFailedPrecondition, "the site has no address yet: add a domain to it")
	case asked == "":
		return hosts[0], nil
	case !slices.Contains(hosts, strings.ToLower(asked)):
		return "", connect.NewError(connect.CodeInvalidArgument, "the domain does not serve this site")
	}
	return strings.ToLower(asked), nil
}

// setupPath is where a new app of the catalogue is set up; "/" for any
// other site.
func (s *Service) setupPath(ctx context.Context, q *db.Queries, app *uuid.UUID) (string, error) {
	if app == nil {
		return "/", nil
	}
	row, err := q.GetContainerApp(ctx, *app)
	if err != nil {
		return "", err
	}
	if row.CatalogApp != nil {
		if a, ok := s.cfg.Catalog.Find(*row.CatalogApp); ok && a.Setup.Path != "" {
			return a.Setup.Path, nil
		}
	}
	return "/", nil
}
