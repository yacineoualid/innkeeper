// SPDX-License-Identifier: AGPL-3.0-only

// Package lately says what happened in a project, in plain words (ADR-0078). It keeps nothing: it reads the audit log
// when somebody asks. Each action of the log is either told here or named among those that are left out, and a test
// sees to it that a new one is not forgotten.
package lately

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	latelyv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/lately/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/lately/v1/latelyv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// kept is how far back it goes. The log itself goes on.
	kept = 90 * 24 * time.Hour
	// together is how long somebody may rest between two entries that are told as one.
	together = 2 * time.Hour
	// siteKept is how long a site that was removed can come back (hosting.siteKeptFor).
	siteKept = 30 * 24 * time.Hour

	usual, most = 30, 100
	// batch is how many entries are read at a time, and longest how many for one answer: whoever writes a thousand
	// files is one line, and has to be read all the same.
	batch, longest = 200, 2000
	maxPaths       = 20
)

// Config configures the service.
type Config struct {
	Now func() time.Time
	// Zone is where the days are: what somebody did on two days is not told as one.
	Zone func(ctx context.Context, q *db.Queries) (*time.Location, error)
}

// Service serves innkeeper.lately.v1.LatelyService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ latelyv1connect.LatelyServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Zone == nil {
		cfg.Zone = func(context.Context, *db.Queries) (*time.Location, error) { return time.UTC, nil }
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to a server.
func (s *Service) Register(server *connect.Server) {
	latelyv1connect.RegisterLatelyServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// line is an entry of the answer while it grows: the newest event first.
type line struct {
	saying  saying
	last    db.LatelyInRow
	first   db.LatelyInRow
	count   int
	told    said
	paths   []string
	actor   latelyv1.LatelyActor
	name    string
	site    uuid.UUID
	oldest  int64
	inFiles bool
}

// ListLately returns what happened in a project.
func (s *Service) ListLately(ctx context.Context, req *latelyv1.ListLatelyRequest) (*latelyv1.ListLatelyResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	before := int64(math.MaxInt64)
	if req.GetBefore() != "" {
		if before, err = strconv.ParseInt(req.GetBefore(), 10, 64); err != nil || before <= 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, "that is no place to read on from")
		}
	}
	if _, ok := latelyv1.LatelyKind_name[int32(req.GetKind())]; !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, "this kind is not known")
	}
	limit := int(min(cmp.Or(req.GetLimit(), usual), most))
	q := s.store.Queries()
	project, err := q.ProjectOfWhom(ctx, id)
	if store.IsNotFound(err) {
		return nil, connect.NewError(connect.CodeNotFound, "no project has this ID")
	}
	if err != nil {
		return nil, s.fail(ctx, "read a project", err)
	}
	owner, err := s.readsPeople(ctx, q, p, project.CustomerID)
	if err != nil {
		return nil, s.fail(ctx, "see what somebody may read", err)
	}
	zone, err := s.cfg.Zone(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the host's time zone", err)
	}
	of, err := s.placesOf(ctx, q, id)
	if err != nil {
		return nil, s.fail(ctx, "read a project's sites", err)
	}
	now := s.cfg.Now()
	args := db.LatelyInParams{
		ProjectID: id, Before: before, Since: now.Add(-kept), Until: now.Add(time.Minute), Actions: actions(req.GetKind(), owner), MaxCount: batch, People: owner && project.CustomerID != nil,
	}
	if project.CustomerID != nil {
		args.CustomerID = *project.CustomerID
	}
	if t := req.GetUntil(); t != nil {
		args.Until = t.AsTime()
	}
	who := actorsOf{caller: p.UserID, house: cmp.Or(project.BrandName, "Your host"), own: project.CustomerID == nil}
	var lines []*line
	read, more := 0, false
	for {
		rows, err := q.LatelyIn(ctx, args)
		if err != nil {
			return nil, s.fail(ctx, "read what happened in a project", err)
		}
		for _, r := range rows {
			args.Before = r.ID
			n := newLine(r, who, of)
			if n == nil {
				continue
			}
			if len(lines) > 0 && lines[len(lines)-1].takes(n, zone) {
				lines[len(lines)-1].add(n)
				continue
			}
			if len(lines) == limit {
				more = true
				break
			}
			lines = append(lines, n)
		}
		read += len(rows)
		if more || len(rows) < batch {
			break
		}
		if read >= longest {
			more = true
			break
		}
	}
	out := &latelyv1.ListLatelyResponse{}
	undo, err := s.undoable(ctx, q, id)
	if err != nil {
		return nil, s.fail(ctx, "read what can be undone", err)
	}
	for _, l := range lines {
		out.Happenings = append(out.Happenings, l.message(of, undo, now))
	}
	if more && len(lines) > 0 {
		out.Next = strconv.FormatInt(lines[len(lines)-1].oldest, 10)
	}
	return out, nil
}

// readsPeople reports whether somebody reads what happened among a customer's people: its owners do, and those of the
// staff who see customers. Whoever only looks at the panel as the customer does not.
func (s *Service) readsPeople(ctx context.Context, q *db.Queries, p *auth.Principal, customer *uuid.UUID) (bool, error) {
	if p.Look != nil || p.Program != nil {
		return false, nil
	}
	if p.Role != "" {
		return p.Can(auth.PermCustomersRead), nil
	}
	if customer == nil {
		return false, nil
	}
	in, err := q.CustomersOf(ctx, p.UserID)
	if err != nil {
		return false, err
	}
	for _, c := range in {
		if c.ID == *customer {
			return auth.CustomerCan(c.Role, auth.PermPeopleManage), nil
		}
	}
	return false, nil
}

// actions are those that are told, of a kind or of all.
func actions(kind latelyv1.LatelyKind, owner bool) []string {
	var out []string
	for action, s := range sayings {
		if (kind == latelyv1.LatelyKind_LATELY_KIND_UNSPECIFIED || kind == s.kind) && (owner || !s.owners) {
			out = append(out, action)
		}
	}
	slices.Sort(out)
	return out
}

// places are a project's sites, for what is told about files and for the way back.
type places struct {
	// here are the sites that are there, by name, and gone those that were removed, by ID.
	here map[string]uuid.UUID
	ids  map[uuid.UUID]bool
	gone map[uuid.UUID]time.Time
}

func (s *Service) placesOf(ctx context.Context, q *db.Queries, project uuid.UUID) (places, error) {
	out := places{here: map[string]uuid.UUID{}, ids: map[uuid.UUID]bool{}, gone: map[uuid.UUID]time.Time{}}
	rows, err := q.SitesOfProject(ctx, project)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		if r.RemovedAt == nil {
			out.here[r.Name], out.ids[r.ID] = r.ID, true
		} else {
			out.gone[r.ID] = *r.RemovedAt
		}
	}
	return out, nil
}

// siteOf returns the site in whose folder a file is, by the folder that sites get.
func (p places) siteOf(file string) (string, uuid.UUID) {
	parts := strings.Split(strings.TrimPrefix(file, "/"), "/")
	if len(parts) > 2 && parts[0] == "sites" {
		if id, ok := p.here[parts[1]]; ok {
			return parts[1], id
		}
	}
	return "", uuid.Nil
}

// actorsOf says who did something, as the customer knows them.
type actorsOf struct {
	caller uuid.UUID
	// house is the name of whoever looks after the customer.
	house string
	// own is set for a project of the host's own: there, its people have their names.
	own bool
}

func (a actorsOf) of(r db.LatelyInRow) (latelyv1.LatelyActor, string) {
	switch {
	case r.ActorUserID == nil:
		return latelyv1.LatelyActor_LATELY_ACTOR_HOST, a.house
	case *r.ActorUserID == a.caller:
		return latelyv1.LatelyActor_LATELY_ACTOR_YOU, ""
	case r.Program && (r.Theirs || a.own):
		return latelyv1.LatelyActor_LATELY_ACTOR_PROGRAM, cmp.Or(r.ActorName, "A program")
	case r.Theirs || a.own || !r.Known:
		return latelyv1.LatelyActor_LATELY_ACTOR_PERSON, cmp.Or(r.ActorName, "Somebody who is no longer here")
	default:
		// Whoever else can do something here works for the house, or did.
		return latelyv1.LatelyActor_LATELY_ACTOR_HOST, a.house
	}
}

// newLine tells one event, or returns nil if there is nothing to tell.
func newLine(r db.LatelyInRow, who actorsOf, of places) *line {
	say, ok := sayings[r.Action]
	if !ok {
		return nil
	}
	d := details{}
	if err := json.Unmarshal(r.Details, &d); err != nil {
		return nil
	}
	if d["trying"] != "" {
		return nil // a copy that came and went by itself: the try of updates is told
	}
	told := say.tell(d)
	if told.what == "" {
		return nil
	}
	l := &line{saying: say, last: r, first: r, count: 1, told: told, oldest: r.ID, inFiles: say.many == changedFiles}
	if !say.nobody {
		l.actor, l.name = who.of(r)
	}
	if r.TargetType == "site" {
		if id, err := uuid.Parse(r.TargetID); err == nil && of.ids[id] {
			l.site = id
		}
	}
	if len(told.paths) > 0 {
		l.paths = told.paths
		if name, id := of.siteOf(told.paths[0]); id != uuid.Nil {
			l.site = id
			l.told.brief = l.told.what
			l.told.what += " of " + name
		}
	}
	return l
}

// takes reports whether an older event is one more of the same: by the same one, of the same kind, on the same day and
// not long before. Files are told together for each site.
func (l *line) takes(n *line, zone *time.Location) bool {
	if l.saying.many == "" || l.saying.many != n.saying.many || l.actor != n.actor || l.name != n.name || l.inFiles && l.site != n.site {
		return false
	}
	at, before := l.first.OccurredAt.In(zone), n.last.OccurredAt.In(zone)
	return at.Sub(before) <= together && at.Format(time.DateOnly) == before.Format(time.DateOnly)
}

func (l *line) add(n *line) {
	l.count, l.first, l.oldest = l.count+1, n.last, n.oldest
	for _, p := range n.paths {
		if !slices.Contains(l.paths, p) {
			l.paths = append(l.paths, p)
		}
	}
}

func (l *line) message(of places, undo map[int64]bool, now time.Time) *latelyv1.Happening {
	out := &latelyv1.Happening{
		Id: strconv.FormatInt(l.last.ID, 10), At: timestamppb.New(l.last.OccurredAt), Actor: l.actor, Name: l.name,
		What: l.told.what, Brief: cmp.Or(l.told.brief, l.told.what), More: l.told.more, Kind: l.saying.kind,
	}
	if l.site != uuid.Nil {
		out.SiteId = l.site.String()
	}
	if l.count > 1 {
		out.Since = timestamppb.New(l.first.OccurredAt)
		switch {
		case !l.inFiles:
			out.What, out.More = fmt.Sprintf(l.saying.many, l.count), ""
			out.Brief = out.What
		case len(l.paths) == 1:
			// The same file again and again is still one file.
		default:
			out.Brief = fmt.Sprintf(l.saying.many, len(l.paths))
			out.What, out.More = out.Brief, ""
			if name, id := of.siteOf(l.paths[0]); id != uuid.Nil {
				out.What += " of " + name
			}
			if dir := common(l.paths); dir != "" {
				out.More = "In " + dir
			}
		}
	}
	out.Paths = l.paths[:min(len(l.paths), maxPaths)]
	switch {
	case undo[l.last.ID]:
		out.WayBack = latelyv1.WayBack_WAY_BACK_WORDPRESS
	case l.last.Action == audit.ActionSiteRemoved:
		id, _ := uuid.Parse(l.last.TargetID)
		// The last time that it was removed: it may have come back in between.
		if gone, ok := of.gone[id]; ok && gone.Sub(l.last.OccurredAt).Abs() < time.Minute && now.Before(gone.Add(siteKept)) {
			out.WayBack, out.GoneSiteId, out.BackUntil = latelyv1.WayBack_WAY_BACK_SITE, id.String(), timestamppb.New(gone.Add(siteKept))
		}
	}
	return out
}

// common returns the folder that some files share, without the slash before it.
func common(files []string) string {
	dir := strings.Split(strings.TrimPrefix(path.Dir(files[0]), "/"), "/")
	for _, f := range files[1:] {
		other := strings.Split(strings.TrimPrefix(path.Dir(f), "/"), "/")
		n := 0
		for n < len(dir) && n < len(other) && dir[n] == other[n] {
			n++
		}
		dir = dir[:n]
	}
	if out := strings.Join(dir, "/"); out != "." {
		return out
	}
	return ""
}

// undoable are the events that are the last change to the WordPress of a site: only that one can be undone.
func (s *Service) undoable(ctx context.Context, q *db.Queries, project uuid.UUID) (map[int64]bool, error) {
	rows, err := q.LastWordPressChanges(ctx, db.LastWordPressChangesParams{
		ProjectID: project, Actions: []string{audit.ActionWordPressUpdated, audit.ActionWordPressMoved, audit.ActionWordPressBrought, audit.ActionWordPressUndone},
	})
	if err != nil {
		return nil, err
	}
	out := map[int64]bool{}
	for _, r := range rows {
		out[r.ID] = r.Action != audit.ActionWordPressUndone
	}
	return out, nil
}

// Told returns the actions that are told, for the tests that look after the list. Those in a project are the ones that
// all of its people read: each entry of them has to say which project it is.
func Told(inProject bool) []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(sayings)), func(action string) bool { return inProject && sayings[action].owners })
}
