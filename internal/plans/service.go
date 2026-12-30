// SPDX-License-Identifier: AGPL-3.0-only

package plans

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	planv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/plan/v1/planv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	maxName        = 60
	maxDescription = 200
)

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// ProjectChanged has a project's server learn of its new limits, once the
	// transaction is done.
	ProjectChanged func(ctx context.Context, tx pgx.Tx, project uuid.UUID) error
}

// Service manages plans, and the limits of projects.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ planv1connect.PlanServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	planv1connect.RegisterPlanServiceHandler(server, s)
}

var (
	// ErrNoPlan is the answer to an ID that is no plan's.
	ErrNoPlan    = connect.NewError(connect.CodeNotFound, "no plan has this ID")
	errNoProject = connect.NewError(connect.CodeNotFound, "no project has this ID, or it is being removed")
	errNameTaken = connect.NewError(connect.CodeAlreadyExists, "another plan has this name")
)

// withDetail adds what the web app needs to an error.
func withDetail(e *connect.Error, d proto.Message) error {
	detail, err := connectproto.NewErrorDetail(d)
	if err != nil {
		return e // it still says what is wrong
	}
	return e.WithDetail(detail)
}

// fail returns err as it is if it is for people, and otherwise logs it.
func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

func invalid(err error) error { return connect.NewError(connect.CodeInvalidArgument, err.Error()) }

// caller is who calls, and from where.
type caller struct {
	user uuid.UUID
	ip   netip.Addr
}

func callerOf(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return caller{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	return caller{p.UserID, auth.PeerAddr(ctx)}, nil
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action, kind string, id uuid.UUID, now time.Time, details ...map[string]string) error {
	all := map[string]string{}
	for _, d := range details {
		maps.Copy(all, d)
	}
	e := audit.Event{Action: action, TargetType: kind, TargetID: id.String(), Details: all}
	if by.user != uuid.Nil { // and not Innkeeper itself
		e.ActorUserID, e.ActorIP = &by.user, &by.ip
	}
	_, err := audit.Append(ctx, q, now, e)
	return err
}

// LimitsOfPlans are the limits of plans.
func LimitsOfPlans(ctx context.Context, q *db.Queries, ids ...uuid.UUID) (map[uuid.UUID]Limits, error) {
	rows, err := q.ListPlanLimits(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Limits, len(ids))
	for _, id := range ids {
		out[id] = Limits{}
	}
	for _, r := range rows {
		out[r.PlanID][Kind(r.Kind)] = loaded(r.Most)
	}
	for _, l := range out {
		l.full()
	}
	return out, nil
}

// OfPlan locks a plan until the transaction ends, and returns its limits.
// Whoever gives it to a project locks it before the project.
func OfPlan(ctx context.Context, q *db.Queries, id uuid.UUID) (db.Plan, Limits, error) {
	p, err := q.LockPlan(ctx, id)
	if store.IsNotFound(err) {
		return p, nil, ErrNoPlan
	}
	if err != nil {
		return p, nil, err
	}
	l, err := LimitsOfPlans(ctx, q, id)
	return p, l[id], err
}

// list returns one plan, or with a zero ID those of a reseller, or of the host.
func (s *Service) list(ctx context.Context, q *db.Queries, id uuid.UUID, of *uuid.UUID) ([]*planv1.Plan, error) {
	rows, err := q.ListPlans(ctx, db.ListPlansParams{ID: id, ResellerID: of})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.Plan.ID
	}
	limits, err := LimitsOfPlans(ctx, q, ids...)
	if err != nil {
		return nil, err
	}
	out := make([]*planv1.Plan, len(rows))
	for i, r := range rows {
		out[i] = &planv1.Plan{
			Id: r.Plan.ID.String(), Name: r.Plan.Name, Description: r.Plan.Description, Limits: limits[r.Plan.ID].Messages(),
			Projects:  uint32(r.Projects), //nolint:gosec // a count
			CreatedAt: timestamppb.New(r.Plan.CreatedAt), UpdatedAt: timestamppb.New(r.Plan.UpdatedAt), ResellerId: textOf(r.Plan.ResellerID),
		}
	}
	return out, nil
}

// one is a plan as the contract has it, after a change.
func (s *Service) one(ctx context.Context, id uuid.UUID) (*planv1.Plan, error) {
	out, err := s.list(ctx, s.store.Queries(), id, nil)
	if err != nil {
		return nil, s.fail(ctx, "read a plan", err)
	}
	if len(out) != 1 {
		return nil, ErrNoPlan
	}
	return out[0], nil
}

// ListPlans implements the PlanService.
func (s *Service) ListPlans(ctx context.Context, req *planv1.ListPlansRequest) (*planv1.ListPlansResponse, error) {
	of, err := resellerOf(ctx, s.store.Queries(), req.GetResellerId())
	if err != nil {
		return nil, s.fail(ctx, "list the plans", err)
	}
	out, err := s.list(ctx, s.store.Queries(), uuid.Nil, of)
	if err != nil {
		return nil, s.fail(ctx, "list the plans", err)
	}
	return &planv1.ListPlansResponse{Plans: out}, nil
}

// clean makes a text of a request's fit into a line, and checks its length.
func clean(what, text string, least, most int) (string, error) {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if n := utf8.RuneCountInString(text); n < least || n > most {
		if least > 0 {
			return "", errors.New("the " + what + " must have 1 to " + strconv.Itoa(most) + " characters")
		}
		return "", errors.New("the " + what + " must have at most " + strconv.Itoa(most) + " characters")
	}
	return text, nil
}

func texts(name, description string) (string, string, error) {
	name, err := clean("name", name, 1, maxName)
	if err != nil {
		return "", "", err
	}
	description, err = clean("description", description, 0, maxDescription)
	return name, description, err
}

func savePlanLimits(ctx context.Context, q *db.Queries, plan uuid.UUID, l Limits) error {
	if err := q.DeletePlanLimits(ctx, plan); err != nil {
		return err
	}
	for k, most := range l {
		if err := q.InsertPlanLimit(ctx, db.InsertPlanLimitParams{PlanID: plan, Kind: string(k), Most: stored(most)}); err != nil {
			return err
		}
	}
	return nil
}

// CreatePlan implements the PlanService.
func (s *Service) CreatePlan(ctx context.Context, req *planv1.CreatePlanRequest) (*planv1.CreatePlanResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	name, description, err := texts(req.GetName(), req.GetDescription())
	if err != nil {
		return nil, invalid(err)
	}
	limits, err := parsePlan(req.GetLimits())
	if err != nil {
		return nil, invalid(err)
	}
	now := s.cfg.Now()
	var id uuid.UUID
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		of, err := resellerOf(ctx, q, req.GetResellerId())
		if err != nil {
			return err
		}
		if err := within(ctx, q, of, limits); err != nil {
			return err
		}
		p, err := q.InsertPlan(ctx, db.InsertPlanParams{Name: name, Description: description, ResellerID: of, Now: now})
		if store.IsUniqueViolation(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		id = p.ID
		if err := savePlanLimits(ctx, q, id, limits); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionPlanCreated, "plan", id, now, limits.details(""), map[string]string{"name": name})
	})
	if err != nil {
		return nil, s.fail(ctx, "create a plan", err)
	}
	p, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &planv1.CreatePlanResponse{Plan: p}, nil
}

// UpdatePlan implements the PlanService.
func (s *Service) UpdatePlan(ctx context.Context, req *planv1.UpdatePlanRequest) (*planv1.UpdatePlanResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, ErrNoPlan
	}
	name, description, err := texts(req.GetName(), req.GetDescription())
	if err != nil {
		return nil, invalid(err)
	}
	limits, err := parsePlan(req.GetLimits())
	if err != nil {
		return nil, invalid(err)
	}
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		before, old, err := OfPlan(ctx, q, id)
		if err != nil {
			return err
		}
		if err := within(ctx, q, before.ResellerID, limits); err != nil {
			return err
		}
		err = q.UpdatePlan(ctx, db.UpdatePlanParams{ID: id, Name: name, Description: description, Now: now})
		if store.IsUniqueViolation(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		changed := differing(old, limits)
		if len(changed) > 0 {
			err := WithRoom(ctx, q, before.ResellerID, func() error {
				if err := savePlanLimits(ctx, q, id, limits); err != nil {
					return err
				}
				if err := s.applyToAll(ctx, tx, q, id, now); err != nil {
					return err
				}
				// Projects of resellers' customers may get less, or more again.
				under, err := q.ProjectsUnderPlan(ctx, id)
				if err != nil {
					return err
				}
				return s.ApplyTo(ctx, tx, q, under, now)
			})
			if err != nil {
				return err
			}
		}
		was, is := Limits{}, Limits{}
		for _, k := range changed {
			was[k], is[k] = old[k], limits[k]
		}
		return s.record(ctx, q, by, audit.ActionPlanUpdated, "plan", id, now, is.details(""), was.details("old_"),
			map[string]string{"name": name, "old_name": before.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "change a plan", err)
	}
	p, err := s.one(ctx, id)
	if err != nil {
		return nil, err
	}
	return &planv1.UpdatePlanResponse{Plan: p}, nil
}

// differing returns the kinds of which two plans say different things.
func differing(a, b Limits) []Kind {
	var out []Kind
	for _, r := range rules {
		x, xok := a.Most(r.kind)
		y, yok := b.Most(r.kind)
		if x != y || xok != yok {
			out = append(out, r.kind)
		}
	}
	return out
}

// applyToAll has all projects of a plan learn that it changed. One that is
// removed learns it if it comes back.
func (s *Service) applyToAll(ctx context.Context, tx pgx.Tx, q *db.Queries, plan uuid.UUID, now time.Time) error {
	projects, err := q.LockProjectsOfPlan(ctx, &plan)
	if err != nil {
		return err
	}
	for _, a := range projects {
		if a.RemovedAt != nil {
			continue
		}
		if err := Apply(ctx, q, a.ID, now); err != nil {
			return err
		}
		if err := s.cfg.ProjectChanged(ctx, tx, a.ID); err != nil {
			return err
		}
	}
	return nil
}

// PreviewPlan implements the PlanService.
func (s *Service) PreviewPlan(ctx context.Context, req *planv1.PreviewPlanRequest) (*planv1.PreviewPlanResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, ErrNoPlan
	}
	limits, err := parsePlan(req.GetLimits())
	if err != nil {
		return nil, invalid(err)
	}
	out := &planv1.PreviewPlanResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		projects, err := q.LivingProjectsOfPlan(ctx, &id)
		if err != nil {
			return err
		}
		now, err := limitsOf(ctx, q, projects)
		if err != nil {
			return err
		}
		has, err := q.UsedByProjects(ctx, projects)
		if err != nil {
			return err
		}
		for _, r := range has {
			own := maps.Clone(now[r.AccountID].base)
			maps.DeleteFunc(own, func(k Kind, _ *uint64) bool { return !now[r.AccountID].own[k] })
			may, uses := limits.with(own).and(now[r.AccountID].extras).Within(now[r.AccountID].ceiling), used(r)
			for _, rl := range rules {
				if most, limited := may.Most(rl.kind); limited && uses[rl.kind] > most {
					out.Excesses = append(out.Excesses, &planv1.Excess{
						ProjectId: r.AccountID.String(), ProjectName: r.Name, Kind: rl.message, Used: uses[rl.kind], Most: most,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, s.fail(ctx, "see what a plan would change", err)
	}
	return out, nil
}

// RemovePlan implements the PlanService.
func (s *Service) RemovePlan(ctx context.Context, req *planv1.RemovePlanRequest) (*planv1.RemovePlanResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, ErrNoPlan
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		p, _, err := OfPlan(ctx, q, id)
		if err != nil {
			return err
		}
		products, err := q.NamesOfProductsWithPlan(ctx, &id)
		if err != nil {
			return err
		}
		largest, err := q.ResellerPlansWithLargest(ctx, id)
		if err != nil {
			return err
		}
		if len(largest) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition,
				"it is the largest project that resellers can make with "+strings.Join(largest, ", ")+": choose another one there first")
		}
		if len(products) > 0 {
			return connect.NewError(connect.CodeFailedPrecondition,
				"what is sold as "+strings.Join(products, ", ")+" has this plan: give it another one first")
		}
		projects, err := q.LockProjectsOfPlan(ctx, &id)
		if err != nil {
			return err
		}
		living := 0
		for _, a := range projects {
			if a.RemovedAt == nil {
				living++
			}
		}
		places, err := q.CustomersWithPlaces(ctx, id)
		if err != nil {
			return err
		}
		if places > 0 {
			return connect.NewError(connect.CodeFailedPrecondition,
				"customers have places for projects of this plan ("+strconv.Itoa(int(places))+"): take them away first")
		}
		if living > 0 {
			return connect.NewError(connect.CodeFailedPrecondition,
				"projects have this plan ("+strconv.Itoa(living)+"): give them another one first")
		}
		// Removed projects that come back keep what it said.
		for _, a := range projects {
			l, err := limitsOf(ctx, q, []uuid.UUID{a.ID})
			if err != nil {
				return err
			}
			if err := Save(ctx, q, a.ID, nil, l[a.ID].base); err != nil {
				return err
			}
		}
		if err := q.DeletePlan(ctx, id); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionPlanRemoved, "plan", id, now, map[string]string{"name": p.Name})
	})
	if err != nil {
		return nil, s.fail(ctx, "remove a plan", err)
	}
	return &planv1.RemovePlanResponse{}, nil
}

// ReadProjectLimits implements the PlanService.
func (s *Service) ReadProjectLimits(ctx context.Context, req *planv1.ReadProjectLimitsRequest) (*planv1.ReadProjectLimitsResponse, error) {
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	l, err := s.project(ctx, id)
	if err != nil {
		return nil, err
	}
	return &planv1.ReadProjectLimitsResponse{Limits: l}, nil
}

func (s *Service) project(ctx context.Context, id uuid.UUID) (*planv1.ProjectLimits, error) {
	q := s.store.Queries()
	a, err := q.GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return nil, errNoProject
	}
	if err != nil {
		return nil, s.fail(ctx, "read a project", err)
	}
	limits, err := limitsOf(ctx, q, []uuid.UUID{id})
	if err != nil {
		return nil, s.fail(ctx, "read a project's limits", err)
	}
	has, err := q.UsedByProjects(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, s.fail(ctx, "read what a project has", err)
	}
	out := &planv1.ProjectLimits{}
	if a.PlanID != nil {
		plans, err := q.ListPlans(ctx, db.ListPlansParams{ID: *a.PlanID})
		if err != nil {
			return nil, s.fail(ctx, "read a project's plan", err)
		}
		for _, p := range plans {
			out.PlanId, out.PlanName, out.PlanDescription = p.Plan.ID.String(), p.Plan.Name, p.Plan.Description
		}
	}
	if at := limits[id].newUntil; at != nil {
		out.NewUntil = timestamppb.New(*at)
	}
	uses := map[Kind]uint64{}
	for _, r := range has {
		uses = used(r)
	}
	if err := s.addUse(ctx, q, id, uses, out); err != nil {
		return nil, s.fail(ctx, "read what a project uses", err)
	}
	for _, r := range rules {
		m := &planv1.ProjectLimit{Kind: r.message, Most: limits[id].Limits[r.kind], Own: limits[id].own[r.kind]}
		later := limits[id].later[r.kind]
		if base, limited := limits[id].base.Most(r.kind); limited && later != nil && *later > base {
			m.Extra = *later - base
		}
		if m.Most != nil && (later == nil || *later != *m.Most) {
			m.Less, m.Later = true, later
		}
		if n, ok := uses[r.kind]; ok {
			m.Used = &n
		}
		out.Limits = append(out.Limits, m)
	}
	return out, nil
}

// SetProjectLimits implements the PlanService.
func (s *Service) SetProjectLimits(ctx context.Context, req *planv1.SetProjectLimitsRequest) (*planv1.SetProjectLimitsResponse, error) {
	by, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetProjectId())
	if err != nil {
		return nil, errNoProject
	}
	var plan *uuid.UUID
	if req.GetPlanId() != "" {
		p, err := uuid.Parse(req.GetPlanId())
		if err != nil {
			return nil, ErrNoPlan
		}
		plan = &p
	}
	own, err := parse(req.GetLimits(), plan == nil)
	if err != nil {
		return nil, invalid(err)
	}
	now := s.cfg.Now()
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		return s.Set(ctx, tx, q, by.user, by.ip, id, plan, own, now)
	})
	if err != nil {
		return nil, s.fail(ctx, "change a project's limits", err)
	}
	l, err := s.project(ctx, id)
	if err != nil {
		return nil, err
	}
	return &planv1.SetProjectLimitsResponse{Limits: l}, nil
}

// Set gives a project a plan, or none, and limits of its own, has its server
// know, and records who did it. No user is Innkeeper itself.
func (s *Service) Set(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, ip netip.Addr, project uuid.UUID, plan *uuid.UUID, own Limits, now time.Time) error {
	var p db.Plan
	if plan != nil {
		var err error
		if p, _, err = OfPlan(ctx, q, *plan); err != nil {
			return err
		}
	}
	// Whose customer it is, before anything of it is locked.
	a, err := q.GetHostingAccount(ctx, project)
	if store.IsNotFound(err) {
		return errNoProject
	}
	if err != nil {
		return err
	}
	var org *db.Organization
	if a.CustomerID != nil {
		c, err := q.GetCustomer(ctx, *a.CustomerID)
		if err != nil {
			return err
		}
		org = &c
	}
	if plan != nil {
		if err := SameSide(p, org); err != nil {
			return err
		}
	}
	var of *uuid.UUID
	if org != nil {
		of = org.ResellerID
	}
	if Held(ctx) {
		asked := own
		if plan != nil {
			asked = own.said() // the plan is within it already
		}
		if err := within(ctx, q, of, asked); err != nil {
			return err
		}
	}
	return WithRoom(ctx, q, of, func() error { return s.set(ctx, tx, q, user, ip, project, plan, p.Name, own, now) })
}

// Had is the plan of a project, and the limits of its own, at one time.
type Had struct {
	Plan *uuid.UUID `json:"plan,omitempty"`
	Own  Limits     `json:"own,omitempty"`
}

// HadNow is what a project has now, to give it back later.
func HadNow(ctx context.Context, q *db.Queries, a db.HostingAccount) (Had, error) {
	all, err := limitsOf(ctx, q, []uuid.UUID{a.ID})
	if err != nil {
		return Had{}, err
	}
	l, out := all[a.ID], Had{Plan: a.PlanID, Own: Limits{}}
	for k, most := range l.base {
		if l.own[k] {
			out.Own[k] = most
		}
	}
	return out, nil
}

// GiveBack gives a project the plan and the limits that it had. If that plan is gone, it keeps those that it has.
func (s *Service) GiveBack(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, ip netip.Addr, project uuid.UUID, had Had, now time.Time) error {
	if had.Plan != nil {
		if _, _, err := OfPlan(ctx, q, *had.Plan); err != nil {
			if errors.Is(err, ErrNoPlan) {
				return Detach(ctx, q, project)
			}
			return err
		}
	}
	return s.Set(ctx, tx, q, user, ip, project, had.Plan, had.Own, now)
}

// said are the exceptions from a plan, so that what is left out is not taken for no limit.
func (l Limits) said() Limits {
	out := maps.Clone(l)
	for _, r := range rules {
		if _, said := l[r.kind]; !said {
			if out == nil {
				out = Limits{}
			}
			out[r.kind] = number(0)
		}
	}
	return out
}

func (s *Service) set(ctx context.Context, tx pgx.Tx, q *db.Queries, user uuid.UUID, ip netip.Addr, project uuid.UUID, plan *uuid.UUID, planName string, own Limits, now time.Time) error {
	a, err := q.LockHostingAccount(ctx, project)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return errNoProject
	}
	if err != nil {
		return err
	}
	// Nothing would apply the change on a removed server.
	n, err := q.GetNode(ctx, a.NodeID)
	if err != nil {
		return err
	}
	if n.RemovedAt != nil {
		return connect.NewError(connect.CodeFailedPrecondition,
			"the server of this project was removed, so the project cannot change; remove it instead")
	}
	if a.SubscriptionID != nil && !same(a.PlanID, plan) {
		names, err := q.ProductsOfProject(ctx, a.ID)
		if err != nil {
			return err
		}
		return connect.NewError(connect.CodeFailedPrecondition,
			"its plan comes with what the customer has ("+strings.Join(names[:min(1, len(names))], "")+"): end that first, and keep the project")
	}
	before, err := OfProject(ctx, q, project)
	if err != nil {
		return err
	}
	if err := Save(ctx, q, project, plan, own); err != nil {
		return err
	}
	after, err := OfProject(ctx, q, project)
	if err != nil {
		return err
	}
	changed := differing(before, after)
	if len(changed) == 0 && same(a.PlanID, plan) {
		return nil
	}
	if err := Apply(ctx, q, project, now); err != nil {
		return err
	}
	was, is := Limits{}, Limits{}
	for _, k := range changed {
		was[k], is[k] = before[k], after[k]
	}
	if err := s.record(ctx, q, caller{user, ip}, audit.ActionAccountUpdated, "hosting_account", project, now, is.details(""), was.details("old_"),
		map[string]string{"name": a.Name, "plan": planName}); err != nil {
		return err
	}
	return s.cfg.ProjectChanged(ctx, tx, project)
}

func same(a, b *uuid.UUID) bool { return cmp.Compare(textOf(a), textOf(b)) == 0 }

func textOf(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// Exceptions are the limits of a project's own, for whoever changes a part of
// them.
func Exceptions(ctx context.Context, q *db.Queries, project uuid.UUID) (Limits, error) {
	l, err := limitsOf(ctx, q, []uuid.UUID{project})
	if err != nil {
		return nil, err
	}
	out := Limits{}
	for _, k := range slices.Collect(maps.Keys(l[project].own)) {
		out[k] = l[project].base[k]
	}
	return out, nil
}
