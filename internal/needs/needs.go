// SPDX-License-Identifier: AGPL-3.0-only

// Package needs says what waits for somebody (ADR-0076): only what that person can settle, and what is worth
// it today. Nothing of it is kept. It is worked out from what the other parts of Innkeeper know, whenever
// somebody looks, so a thing is gone as soon as it is settled, whoever did that. All that is kept is what
// somebody has put away for later, and that is theirs alone.
package needs

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	advicev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	domainv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/domain/v1"
	needv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/need/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/need/v1/needv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/domains"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	now   = needv1.NeedUrgency_NEED_URGENCY_NOW
	today = needv1.NeedUrgency_NEED_URGENCY_TODAY
	soon  = needv1.NeedUrgency_NEED_URGENCY_SOON

	// longest is how long something can be put away, and longestNow how long if it harms somebody. Both
	// have some minutes more than what the page offers, for a clock that is wrong.
	longest    = 8 * 24 * time.Hour
	longestNow = time.Hour + 5*time.Minute
	// few is how many of a kind are named one by one. If there are more, one entry stands for them.
	few = 3
)

// Config is what the needs are worked out from, besides the database.
type Config struct {
	Now func() time.Time
	// Advice is what presses about Innkeeper and its servers, and Backups the projects without a good one.
	Advice  func(ctx context.Context) ([]*advicev1.Advice, error)
	Backups func(ctx context.Context) ([]*backupv1.BackupProblem, error)
	// FillingUp is what is full within two weeks if it goes on as it did, and LowMoney the registrars at
	// which there is too little for what has to be renewed.
	FillingUp func(ctx context.Context) ([]monitor.Filling, error)
	LowMoney  func(ctx context.Context) ([]domains.Low, error)
	// AdviceIn is what presses in some projects, and Elsewhere the domains of their new sites that do not
	// lead here.
	AdviceIn  func(ctx context.Context, projects []uuid.UUID) ([]*advicev1.Advice, error)
	Elsewhere func(ctx context.Context, projects []uuid.UUID) ([]hosting.Elsewhere, error)
	// OwnDomains are those that a customer has through the host, and Terms the texts to which it is asked
	// to agree, by name.
	OwnDomains func(ctx context.Context, req *domainv1.ListOwnDomainsRequest) (*domainv1.ListOwnDomainsResponse, error)
	Terms      func(ctx context.Context, customer uuid.UUID) ([]string, error)
}

// Service serves innkeeper.need.v1.NeedService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ needv1connect.NeedServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to a server.
func (s *Service) Register(server *connect.Server) {
	needv1connect.RegisterNeedServiceHandler(server, s)
}

// need is something that waits.
type need struct {
	// id names it for whoever puts it away: it stays the same while the thing is the same.
	id      string
	kind    needv1.OpenNeedKind
	urgency needv1.NeedUrgency
	title   string
	why     string
	action  string
	link    string
	// count is how many things it stands for; none is one.
	count int
	// size is how much of it there is, for whoever put it away: if it grows, it comes back.
	size int64
	// since is when it began, and until by when it has to be done, or when it happens.
	since, until time.Time
}

// viewer is whoever looks, and for whom.
type viewer struct {
	user uuid.UUID
	can  func(permission string) bool
	// reseller is the one about whose customers it is; nil for the host's.
	reseller *uuid.UUID
	// theirs is set for whoever is not on the staff, and asks about what is their own.
	theirs *theirs
}

// source is something that knows what waits. The permission is the one that it takes to settle it, and
// not the one to see it: whoever can only look is needed nowhere.
type source struct {
	permission string
	look       func(ctx context.Context, q *db.Queries, of *uuid.UUID) ([]need, error)
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// viewerOf says who looks, and refuses whoever names a reseller without being one of its people.
func (s *Service) viewerOf(ctx context.Context, resellerID string) (viewer, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return viewer{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if resellerID == "" && p.Role == "" {
		t, err := s.theirsOf(ctx, s.store.Queries(), p)
		return viewer{user: p.UserID, theirs: t}, err
	}
	if resellerID == "" {
		return viewer{user: p.UserID, can: p.Can}, nil
	}
	refused := connect.NewError(connect.CodePermissionDenied, "you are not one of this reseller's people")
	id, err := uuid.Parse(resellerID)
	if err != nil || p.Look != nil {
		return viewer{}, refused
	}
	in, err := s.store.Queries().CustomersOf(ctx, p.UserID)
	if err != nil {
		return viewer{}, err
	}
	for _, c := range in {
		if grants := auth.ResellerGrants(c.Role, c.Reseller, c.Stopped, c.FirmID != uuid.Nil); c.ID == id && len(grants) > 0 {
			return viewer{user: p.UserID, reseller: &id, can: func(permission string) bool { return slices.Contains(grants, permission) }}, nil
		}
	}
	return viewer{}, refused
}

// workOut returns all that waits for somebody, in no order.
func (s *Service) workOut(ctx context.Context, v viewer) ([]need, error) {
	q := s.store.Queries()
	if v.theirs != nil {
		out, err := s.customers(ctx, q, v.theirs)
		return once(out), err
	}
	sources := s.host()
	if v.reseller != nil {
		sources = s.resellers()
	}
	var out []need
	for _, from := range sources {
		if !v.can(from.permission) {
			continue
		}
		list, err := from.look(ctx, q, v.reseller)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return once(out), nil
}

// once has each thing stand there once: a disk that is nearly full can fill up besides. What presses more
// stays, and is told when it happens.
func once(list []need) []need {
	at := map[string]int{}
	var out []need
	for _, n := range list {
		i, ok := at[n.id]
		if !ok {
			at[n.id] = len(out)
			out = append(out, n)
			continue
		}
		more, less := out[i], n
		if n.urgency < more.urgency {
			more, less = n, more
		}
		if more.until.IsZero() {
			more.until = less.until
		}
		out[i] = more
	}
	return out
}

// ListNeeds returns what waits for whoever asks.
func (s *Service) ListNeeds(ctx context.Context, req *needv1.ListNeedsRequest) (*needv1.ListNeedsResponse, error) {
	v, err := s.viewerOf(ctx, req.GetResellerId())
	if err != nil {
		return nil, s.fail(ctx, "see who asks what waits", err)
	}
	list, err := s.workOut(ctx, v)
	if err != nil {
		return nil, s.fail(ctx, "work out what waits for somebody", err)
	}
	var rows []db.ListNeedsPutAwayRow
	// Whoever looks as a customer has put nothing away there.
	if v.theirs == nil || v.theirs.asks {
		if rows, err = s.store.Queries().ListNeedsPutAway(ctx, db.ListNeedsPutAwayParams{UserID: v.user, Now: s.cfg.Now()}); err != nil {
			return nil, s.fail(ctx, "read what somebody has put away", err)
		}
	}
	away := map[string]time.Time{}
	for _, r := range rows {
		away[r.Need] = r.Until
	}
	for _, r := range rows {
		i := slices.IndexFunc(list, func(n need) bool { return n.id == r.Need })
		if i >= 0 && (int32(list[i].urgency) < r.Urgency || list[i].size > r.Size) {
			delete(away, r.Need)
		}
	}
	slices.SortStableFunc(list, func(a, b need) int {
		_, x := away[a.id]
		_, y := away[b.id]
		return cmp.Or(b2i(x)-b2i(y), inOrder(a, b))
	})
	out := &needv1.ListNeedsResponse{Needs: make([]*needv1.OpenNeed, len(list))}
	for i, n := range list {
		out.Needs[i] = &needv1.OpenNeed{
			Id: n.id, Kind: n.kind, Urgency: n.urgency, Title: n.title, Why: n.why, Action: n.action, Link: n.link,
			Count: uint32(max(n.count, 1)), Since: stamp(n.since), Until: stamp(n.until), AwayUntil: stamp(away[n.id]), //nolint:gosec // it is a number of things that wait
		}
	}
	return out, nil
}

// inOrder is the order of the list: what presses most, and of that what waits longest. What is still to
// come is in the order in which it comes.
func inOrder(a, b need) int {
	if a.urgency != b.urgency {
		return cmp.Compare(a.urgency, b.urgency)
	}
	if a.urgency == soon {
		return cmp.Or(late(a.until, b.until), cmp.Compare(a.title, b.title))
	}
	return cmp.Or(cmp.Compare(weight(a), weight(b)), late(a.since, b.since), cmp.Compare(a.title, b.title))
}

// weight puts what harms many before what harms one, and that before who waits. For the rest of the day,
// what somebody waits for comes first, and then what is about money.
func weight(n need) int {
	switch n.kind {
	case needv1.OpenNeedKind_OPEN_NEED_KIND_SERVER, needv1.OpenNeedKind_OPEN_NEED_KIND_DISK:
		return 0
	case needv1.OpenNeedKind_OPEN_NEED_KIND_REPORT, needv1.OpenNeedKind_OPEN_NEED_KIND_SITE, needv1.OpenNeedKind_OPEN_NEED_KIND_PROJECT, needv1.OpenNeedKind_OPEN_NEED_KIND_SPACE, needv1.OpenNeedKind_OPEN_NEED_KIND_SECURITY:
		return 1
	case needv1.OpenNeedKind_OPEN_NEED_KIND_PAYMENT, needv1.OpenNeedKind_OPEN_NEED_KIND_EMAIL, needv1.OpenNeedKind_OPEN_NEED_KIND_ORDER:
		return 2
	case needv1.OpenNeedKind_OPEN_NEED_KIND_TICKET, needv1.OpenNeedKind_OPEN_NEED_KIND_BILL, needv1.OpenNeedKind_OPEN_NEED_KIND_DOMAIN:
		return 3
	}
	return 4
}

// late compares two times, one that nobody knows as the last.
func late(a, b time.Time) int {
	if a.IsZero() || b.IsZero() {
		return b2i(a.IsZero()) - b2i(b.IsZero())
	}
	return a.Compare(b)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func stamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

// PutNeedAway has something come back later, for whoever asks alone.
func (s *Service) PutNeedAway(ctx context.Context, req *needv1.PutNeedAwayRequest) (*needv1.PutNeedAwayResponse, error) {
	v, err := s.viewerOf(ctx, req.GetResellerId())
	if err != nil {
		return nil, s.fail(ctx, "see who puts something away", err)
	}
	list, err := s.workOut(ctx, v)
	if err != nil {
		return nil, s.fail(ctx, "work out what waits for somebody", err)
	}
	i := slices.IndexFunc(list, func(n need) bool { return n.id == req.GetId() })
	if i < 0 {
		return nil, connect.NewError(connect.CodeNotFound, "this does not wait for you any more")
	}
	until, at := req.GetUntil().AsTime(), s.cfg.Now()
	switch {
	case req.GetUntil() == nil || !until.After(at):
		return nil, connect.NewError(connect.CodeInvalidArgument, "say when it is to come back")
	case list[i].urgency == now && until.After(at.Add(longestNow)):
		return nil, connect.NewError(connect.CodeInvalidArgument, "somebody is harmed by this or waits, so it comes back within an hour")
	case until.After(at.Add(longest)):
		return nil, connect.NewError(connect.CodeInvalidArgument, "it comes back within a week")
	}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.ForgetNeedsPutAway(ctx, db.ForgetNeedsPutAwayParams{UserID: v.user, Now: at}); err != nil {
			return err
		}
		return q.PutNeedAway(ctx, db.PutNeedAwayParams{UserID: v.user, Need: list[i].id, Urgency: int32(list[i].urgency), Size: list[i].size, Until: until})
	})
	if err != nil {
		return nil, s.fail(ctx, "put something away", err)
	}
	return &needv1.PutNeedAwayResponse{}, nil
}

// BringNeedBack puts it on their list again. It is no error if it is there already.
func (s *Service) BringNeedBack(ctx context.Context, req *needv1.BringNeedBackRequest) (*needv1.BringNeedBackResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if _, err := s.store.Queries().BringNeedBack(ctx, db.BringNeedBackParams{UserID: p.UserID, Need: req.GetId()}); err != nil {
		return nil, s.fail(ctx, "bring something back", err)
	}
	return &needv1.BringNeedBackResponse{}, nil
}
