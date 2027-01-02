// SPDX-License-Identifier: AGPL-3.0-only

// Package advice says what is not right on the servers and in the projects, and what to do
// (ADR-0041, decisions 13 to 16). It asks nobody: it is worked out from what Innkeeper
// knows anyway, whenever somebody looks.
package advice

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	advicev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/advice/v1/advicev1connect"
	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// AwayFor is how long an entry stays away that somebody put away.
	AwayFor = 365 * 24 * time.Hour
	// maxReason is how long a reason may be.
	maxReason = 500
	// RestartPrefix begins the ID of an entry about a server that waits for a restart.
	RestartPrefix = "restart:"
)

// The grades, by how pressing they are.
const (
	now    = advicev1.AdviceGrade_ADVICE_GRADE_NOW
	soon   = advicev1.AdviceGrade_ADVICE_GRADE_SOON
	better = advicev1.AdviceGrade_ADVICE_GRADE_BETTER
)

// Config is what the advice is worked out from, besides the database.
type Config struct {
	Now func() time.Time
	// Update is the version of Innkeeper that waits, if any, and whether it mends a security
	// problem of what runs.
	Update func(ctx context.Context) (version string, mends bool, err error)
	// Backups says where backups go: whether there is a place, and whether that is on the
	// server itself, or on the very disk that it backs up.
	Backups func(ctx context.Context, q *db.Queries) (BackupPlace, error)
	// Emails reports whether Innkeeper can write emails, and Watchdog the address of the
	// watchdog; empty for none.
	Emails   func(ctx context.Context, q *db.Queries) (bool, error)
	Watchdog func(ctx context.Context, q *db.Queries) (string, error)
	// TXT looks up a domain's texts in the DNS. It returns none, without an error, if there
	// are none.
	TXT func(ctx context.Context, name string) ([]string, error)
}

// BackupPlace is where backups go.
type BackupPlace struct{ There, OnServer, SameDisk bool }

// Service serves innkeeper.advice.v1.AdviceService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger

	mu sync.Mutex
	// texts are answers of the DNS, by name.
	texts map[string]looked
}

var _ advicev1connect.AdviceServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log, texts: map[string]looked{}}
}

// Register adds the service to a server.
func (s *Service) Register(server *connect.Server) {
	advicev1connect.RegisterAdviceServiceHandler(server, s)
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// ListAdvice returns what is not right anywhere, for the staff.
func (s *Service) ListAdvice(ctx context.Context, _ *advicev1.ListAdviceRequest) (*advicev1.ListAdviceResponse, error) {
	list, inOrder, err := s.list(ctx, nil)
	if err != nil {
		return nil, s.fail(ctx, "work the advice out", err)
	}
	return &advicev1.ListAdviceResponse{Advice: list, InOrder: inOrder}, nil
}

// ListProjectAdvice returns what is not right in a project.
func (s *Service) ListProjectAdvice(ctx context.Context, req *advicev1.ListProjectAdviceRequest) (*advicev1.ListProjectAdviceResponse, error) {
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	list, err := s.List(ctx, &id)
	if err != nil {
		return nil, s.fail(ctx, "work a project's advice out", err)
	}
	return &advicev1.ListProjectAdviceResponse{Advice: list}, nil
}

// List works the advice out: all of it, or that of one project. The most pressing comes
// first, and what somebody put away last.
func (s *Service) List(ctx context.Context, project *uuid.UUID) ([]*advicev1.Advice, error) {
	list, _, err := s.list(ctx, project)
	return list, err
}

// list returns what is in order, too.
func (s *Service) list(ctx context.Context, project *uuid.UUID) ([]*advicev1.Advice, []string, error) {
	seen, err := s.workOut(ctx, project)
	if err != nil {
		return nil, nil, err
	}
	list := seen.advice
	if err := s.markPutAway(ctx, list); err != nil {
		return nil, nil, err
	}
	slices.SortStableFunc(list, func(a, b *advicev1.Advice) int {
		return cmp.Or(
			cmp.Compare(b2i(a.GetPutAway() != nil), b2i(b.GetPutAway() != nil)), cmp.Compare(a.GetGrade(), b.GetGrade()),
			cmp.Compare(a.GetProjectName(), b.GetProjectName()), cmp.Compare(a.GetServerName(), b.GetServerName()), cmp.Compare(a.GetTitle(), b.GetTitle()),
		)
	})
	return list, seen.inOrder, nil
}

// Pressing returns what is about Innkeeper itself and its servers and should not wait: what somebody can use
// today, and a restart that updates wait for. It leaves out what somebody put away. Unlike List, it asks
// nobody and reads no project's report, so it can be called often.
func (s *Service) Pressing(ctx context.Context) ([]*advicev1.Advice, error) {
	q := s.store.Queries()
	var out []*advicev1.Advice
	for _, look := range []func(context.Context, *db.Queries) (seen, error){s.innkeeper, s.servers} {
		more, err := look(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, more.advice...)
	}
	out = slices.DeleteFunc(out, func(a *advicev1.Advice) bool {
		return a.GetGrade() != now && !strings.HasPrefix(a.GetId(), RestartPrefix)
	})
	if err := s.markPutAway(ctx, out); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(a *advicev1.Advice) bool { return a.GetPutAway() != nil }), nil
}

// PressingIn returns what should not wait in some projects: files that look harmful, and plugins of WordPress
// that were taken away for a hole. As Pressing, it leaves out what somebody put away, and asks nobody.
func (s *Service) PressingIn(ctx context.Context, projects []uuid.UUID) ([]*advicev1.Advice, error) {
	q := s.store.Queries()
	rows, err := q.AdviceProjects(ctx, db.AdviceProjectsParams{Projects: projects})
	if err != nil {
		return nil, err
	}
	accepted, err := q.ListAllAcceptedFiles(ctx)
	if err != nil {
		return nil, err
	}
	var out []*advicev1.Advice
	for _, p := range rows {
		r := &agentv1.FileCheckReport{}
		if len(p.Report) == 0 || proto.Unmarshal(p.Report, r) != nil {
			continue
		}
		for _, a := range append(fileAdvice(p.ID, r, accepted), wordPressAdvice(p.ID, r)...) {
			if a.GetGrade() == now {
				a.ProjectId, a.ProjectName, a.Link = p.ID.String(), p.Name, "/panel/projects/"+p.ID.String()+a.GetLink()
				out = append(out, short(a))
			}
		}
	}
	if err := s.markPutAway(ctx, out); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(out, func(a *advicev1.Advice) bool { return a.GetPutAway() != nil }), nil
}

// markPutAway says of each entry whether somebody put it away, and it is not back yet.
func (s *Service) markPutAway(ctx context.Context, list []*advicev1.Advice) error {
	rows, err := s.store.Queries().ListAdvicePutAway(ctx)
	if err != nil {
		return err
	}
	away := map[string]db.ListAdvicePutAwayRow{}
	for _, r := range rows {
		away[r.ID] = r
	}
	for _, a := range list {
		r, ok := away[a.GetId()]
		until := r.At.Add(AwayFor)
		if !ok || int32(a.GetGrade()) < r.Grade || !s.cfg.Now().Before(until) || (r.AccountID == nil) != (a.GetProjectId() == "") {
			continue
		}
		a.PutAway = &advicev1.PutAway{By: r.ByName, Reason: r.Reason, At: timestamppb.New(r.At), Until: timestamppb.New(until)}
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// PutAdviceAway takes an entry off the staff's list.
func (s *Service) PutAdviceAway(ctx context.Context, req *advicev1.PutAdviceAwayRequest) (*advicev1.PutAdviceAwayResponse, error) {
	if err := s.putAway(ctx, nil, req.GetId(), req.GetReason()); err != nil {
		return nil, err
	}
	return &advicev1.PutAdviceAwayResponse{}, nil
}

// PutProjectAdviceAway takes one off a project's list.
func (s *Service) PutProjectAdviceAway(ctx context.Context, req *advicev1.PutProjectAdviceAwayRequest) (*advicev1.PutProjectAdviceAwayResponse, error) {
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	if err := s.putAway(ctx, &id, req.GetAdviceId(), req.GetReason()); err != nil {
		return nil, err
	}
	return &advicev1.PutProjectAdviceAwayResponse{}, nil
}

func (s *Service) putAway(ctx context.Context, project *uuid.UUID, id, reason string) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxReason || len(reason) > 2*maxReason {
		return connect.NewError(connect.CodeInvalidArgument, "the reason is too long")
	}
	seen, err := s.workOut(ctx, project)
	if err != nil {
		return s.fail(ctx, "work the advice out", err)
	}
	list := seen.advice
	// The staff's button is for what is no project's: that has its own.
	i := slices.IndexFunc(list, func(a *advicev1.Advice) bool {
		return a.GetId() == id && (project == nil) == (a.GetProjectId() == "")
	})
	if i < 0 {
		return connect.NewError(connect.CodeNotFound, "this is not on the list any more")
	}
	return s.change(ctx, audit.ActionAdvicePutAway, project, id, map[string]string{"title": list[i].GetTitle(), "reason": reason}, func(q *db.Queries) error {
		return q.PutAdviceAway(ctx, db.PutAdviceAwayParams{ID: id, AccountID: project, Grade: int32(list[i].GetGrade()), Reason: reason, UserID: &p.UserID, At: s.cfg.Now()})
	})
}

// TakeAdviceBack puts an entry on the staff's list again.
func (s *Service) TakeAdviceBack(ctx context.Context, req *advicev1.TakeAdviceBackRequest) (*advicev1.TakeAdviceBackResponse, error) {
	if err := s.takeBack(ctx, nil, req.GetId()); err != nil {
		return nil, err
	}
	return &advicev1.TakeAdviceBackResponse{}, nil
}

// TakeProjectAdviceBack puts one on a project's list again.
func (s *Service) TakeProjectAdviceBack(ctx context.Context, req *advicev1.TakeProjectAdviceBackRequest) (*advicev1.TakeProjectAdviceBackResponse, error) {
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	if err := s.takeBack(ctx, &id, req.GetAdviceId()); err != nil {
		return nil, err
	}
	return &advicev1.TakeProjectAdviceBackResponse{}, nil
}

func (s *Service) takeBack(ctx context.Context, project *uuid.UUID, id string) error {
	return s.change(ctx, audit.ActionAdviceTakenBack, project, id, nil, func(q *db.Queries) error {
		n, err := q.TakeAdviceBack(ctx, db.TakeAdviceBackParams{ID: id, AccountID: project})
		if err == nil && n == 0 {
			return connect.NewError(connect.CodeNotFound, "nobody put this away")
		}
		return err
	})
}

// change does something, and records who wanted it.
func (s *Service) change(ctx context.Context, action string, project *uuid.UUID, id string, details map[string]string, do func(q *db.Queries) error) error {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	event := audit.Event{Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "advice", TargetID: id, Details: details}
	if project != nil {
		if event.Details == nil {
			event.Details = map[string]string{}
		}
		event.TargetType, event.TargetID, event.Details["advice"] = "hosting_account", project.String(), id
	}
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if err := do(q); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, s.cfg.Now(), event)
		return err
	})
	if err != nil {
		return s.fail(ctx, "change which advice is put away", err)
	}
	return nil
}
