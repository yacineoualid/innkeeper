// SPDX-License-Identifier: AGPL-3.0-only

// Package elsewhere is the door for programs in which the host sells what runs here, such as WHMCS
// (ADR-0065). Whoever breaks into such a program has its key. So the key reaches only what came by
// this door, or what the staff gave to it, and lets in only people who have nothing else here.
package elsewhere

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	elsewherev1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/elsewhere/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/elsewhere/v1/elsewherev1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/hosting"
	"github.com/yacineoualid/innkeeper/internal/hosting/suspend"
	"github.com/yacineoualid/innkeeper/internal/identity"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// area is what has to be ticked for a program that looks after projects.
	area = "elsewhere"
	// longestReason is how much of a reason for a suspension is kept.
	longestReason = 500
	// mostGiven is how many projects can be given to a program at a time.
	mostGiven = 2000
)

// Hosting is what the door needs of hosting.Service.
type Hosting interface {
	CheckDomain(ctx context.Context, q *db.Queries, name string) (string, error)
	ClaimForSite(ctx context.Context, customer uuid.UUID, domain string) error
	MakeSold(ctx context.Context, tx pgx.Tx, q *db.Queries, o hosting.Sold, now time.Time) (hosting.MadeSite, error)
	NameSold(ctx context.Context, tx pgx.Tx, q *db.Queries, project uuid.UUID, domain string, now time.Time) (leftOut string, err error)
	DomainWaits(ctx context.Context, q *db.Queries, customer uuid.UUID, domain string) (string, error)
	Suspend(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, kind suspend.Kind, reason string, by *uuid.UUID, now time.Time) (bool, error)
	SetPlan(ctx context.Context, tx pgx.Tx, q *db.Queries, project, plan, by uuid.UUID, ip netip.Addr, now time.Time) error
	RemoveSold(ctx context.Context, tx pgx.Tx, q *db.Queries, id, by uuid.UUID, ip netip.Addr, now time.Time) (waits bool, err error)
	WakeBackups()
}

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Brands have the panel's addresses. A new customer gets the brand at whose address the
	// program calls.
	Brands  *brands.Book
	Hosting Hosting
	// Move gives a project to a customer, as customers.Service.Move does.
	Move func(ctx context.Context, tx pgx.Tx, q *db.Queries, by *auth.Principal, project uuid.UUID, to *db.Organization) error
}

// Service serves innkeeper.elsewhere.v1.ElsewhereService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ elsewherev1connect.ElsewhereServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	elsewherev1connect.RegisterElsewhereServiceHandler(server, s)
}

var (
	errProgramsOnly = connect.NewError(connect.CodePermissionDenied, "only a program of the host or of a reseller calls this, with its key")
	errNumber       = connect.NewError(connect.CodeInvalidArgument, "give the number that you have for it: at most 64 letters, digits, dots, dashes and underscores")
	errNoService    = connect.NewError(connect.CodeNotFound, "there is no project for this service. If it was here before you sold it there, give it to the program first, in the console under Programs")
	errLeaving      = connect.NewError(connect.CodeFailedPrecondition, "its project is about to be removed, once the last backup is made: try again in a while, or keep the project in the console")
	errNotYours     = connect.NewError(connect.CodeFailedPrecondition, "somebody else looks after this client's customer here by now, so the program can do nothing for them")
	errPersonal     = connect.NewError(connect.CodeFailedPrecondition, "this is a personal server: let customers in first, in the console under Settings, Profile")
	errAgain        = connect.NewError(connect.CodeAborted, "somebody else did the same at this moment: try again")
	errNoProgram    = connect.NewError(connect.CodeNotFound, "there is no such program")
	errOwnerOnly    = connect.NewError(connect.CodePermissionDenied, "only an owner of the installation says what its programs sell")
	errNotFor       = connect.NewError(connect.CodeFailedPrecondition, "this program may not look after projects: let it see and change what is sold in another program first")
	errNoProject    = connect.NewError(connect.CodeNotFound, "the program does not look after this project")
	errTooMany      = connect.NewError(connect.CodeInvalidArgument, "give at most 2000 projects at a time")
)

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	switch {
	case errors.As(err, &known):
		return err
	case store.IsUniqueViolation(err):
		return errAgain
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

// caller is the program that calls, and from where.
type caller struct {
	*auth.Principal
	ip netip.Addr
	// reseller is whose program it is, and so whose customers its clients are; nil for the host.
	reseller *uuid.UUID
}

// programOf returns the program that calls. People have the console for all this, and a customer's
// program has no business here.
func programOf(ctx context.Context) (caller, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok || p.Program == nil {
		return caller{}, errProgramsOnly
	}
	by := caller{Principal: p, ip: auth.PeerAddr(ctx)}
	switch p.Program.Where() {
	case auth.ForHost:
	case auth.ForReseller:
		by.reseller = &p.Program.Reseller
	default:
		return caller{}, errProgramsOnly
	}
	return by, nil
}

// has reports whether a customer is one of those whom the owner of the program looks after. Whoever went to
// somebody else is none, whatever the program knows of them.
func (c caller) has(org db.Organization) bool {
	return c.reseller == nil && org.ResellerID == nil || c.reseller != nil && org.ResellerID != nil && *org.ResellerID == *c.reseller
}

func (s *Service) record(ctx context.Context, q *db.Queries, by caller, action, kind string, id uuid.UUID, details map[string]string) error {
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{Action: action, ActorUserID: &by.UserID, ActorIP: &by.ip, TargetType: kind, TargetID: id.String(), Details: details})
	return err
}

// tx runs do in a transaction that nothing else of the same program is in: whoever hears no answer
// asks again, and may do so before the first call has ended.
func (s *Service) tx(ctx context.Context, by caller, do func(tx pgx.Tx, q *db.Queries) error) error {
	return s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if _, err := q.LockProgram(ctx, by.UserID); store.IsNotFound(err) {
			return errProgramsOnly // it was removed a moment ago
		} else if err != nil {
			return err
		}
		return do(tx, q)
	})
}

var numbers = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func checkNumber(n string) error {
	if !numbers.MatchString(n) {
		return errNumber
	}
	return nil
}

// known is what a program says of a service.
type known struct{ number, userName, domain string }

// project is one that the program has.
type project struct {
	db.HostingAccount
	// client is the program's number for who has it; empty as long as it told none.
	client string
}

// find returns the project of a service, and false if there is none. One that was given to the
// program has no number until it is asked for: then its name and a domain say which it is.
func (s *Service) find(ctx context.Context, q *db.Queries, by caller, k known) (project, bool, error) {
	row, err := q.ElsewhereProject(ctx, db.ElsewhereProjectParams{ProgramID: by.UserID, Number: k.number})
	if err == nil {
		return project{row.HostingAccount, row.ClientNumber}, true, nil
	}
	if !store.IsNotFound(err) || k.userName == "" || k.domain == "" {
		return project{}, false, ignoreNotFound(err)
	}
	domain, err := s.cfg.Hosting.CheckDomain(ctx, q, k.domain)
	if err != nil {
		return project{}, false, nil //nolint:nilerr // no project has it
	}
	id, err := q.ElsewhereGiven(ctx, db.ElsewhereGivenParams{ProgramID: by.UserID, Name: strings.ToLower(k.userName), Domain: domain})
	if err != nil {
		return project{}, false, ignoreNotFound(err)
	}
	a, err := q.GetHostingAccount(ctx, id)
	return project{a, ""}, err == nil, err
}

func ignoreNotFound(err error) error {
	if store.IsNotFound(err) {
		return nil
	}
	return err
}

// take is find for whoever changes something: from now on, the project has this number.
func (s *Service) take(ctx context.Context, q *db.Queries, by caller, k known) (project, bool, error) {
	p, ok, err := s.find(ctx, q, by, k)
	if err != nil || !ok {
		return p, false, err
	}
	n, err := q.NumberElsewhere(ctx, db.NumberElsewhereParams{ProjectID: p.ID, ProgramID: by.UserID, Number: k.number})
	if err != nil || n == 0 {
		return p, true, err // it had it before
	}
	return p, true, s.record(ctx, q, by, audit.ActionProgramProjectFound, "hosting_account", p.ID, map[string]string{"name": p.Name, "number": k.number})
}

// message returns a service as the API has it.
func (s *Service) message(ctx context.Context, q *db.Queries, by caller, id uuid.UUID) (*elsewherev1.Service, error) {
	all, err := s.messages(ctx, q, by, &id)
	if err != nil {
		return nil, err
	}
	if len(all) != 1 {
		return nil, errNoService
	}
	return all[0], nil
}

func (s *Service) messages(ctx context.Context, q *db.Queries, by caller, id *uuid.UUID) ([]*elsewherev1.Service, error) {
	since, minutes := plans.MonthSums(s.cfg.Now())
	rows, err := q.ElsewhereServices(ctx, db.ElsewhereServicesParams{ProgramID: by.UserID, ProjectID: id, Since: since, MinutesFrom: minutes})
	if err != nil {
		return nil, err
	}
	known, err := s.cfg.Brands.All(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]*elsewherev1.Service, len(rows))
	for i, r := range rows {
		brand := brands.First // of a project without a customer
		if r.BrandID != nil {
			brand = *r.BrandID
		}
		out[i] = &elsewherev1.Service{
			ClientNumber: r.ClientNumber, ProjectId: r.ProjectID.String(), ProjectName: r.Name, Plan: r.Plan, Domain: r.Domain, Email: r.Email,
			CreatedAt: timestamppb.New(r.CreatedAt), Suspended: r.SuspendedAt != nil, SuspendedWhy: r.SuspendedWhy, Leaves: r.LeavingSince != nil,
			DiskBytes: natural(r.DiskUsed), DiskLimitBytes: natural(r.DiskBytes), TrafficBytes: natural(r.Sent),
			Url: brands.Pick(known, brand).URL + "/panel/projects/" + r.ProjectID.String(),
		}
		if r.Number != nil {
			out[i].Number = *r.Number
		}
	}
	return out, nil
}

func natural(n int64) uint64 { return uint64(max(n, 0)) } //nolint:gosec // never negative

// ListServices implements the ElsewhereService.
func (s *Service) ListServices(ctx context.Context, _ *elsewherev1.ListServicesRequest) (*elsewherev1.ListServicesResponse, error) {
	by, err := programOf(ctx)
	if err != nil {
		return nil, err
	}
	out := &elsewherev1.ListServicesResponse{}
	if out.Services, err = s.messages(ctx, s.store.Queries(), by, nil); err != nil {
		return nil, s.fail(ctx, "list what is sold in a program", err)
	}
	return out, nil
}

// GetService implements the ElsewhereService.
func (s *Service) GetService(ctx context.Context, req *elsewherev1.GetServiceRequest) (*elsewherev1.GetServiceResponse, error) {
	by, err := programOf(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkNumber(req.GetNumber()); err != nil {
		return nil, err
	}
	q := s.store.Queries()
	p, ok, err := s.find(ctx, q, by, known{req.GetNumber(), req.GetUserName(), req.GetDomain()})
	if err != nil {
		return nil, s.fail(ctx, "find what is sold in a program", err)
	}
	if !ok {
		return nil, errNoService
	}
	m, err := s.message(ctx, q, by, p.ID)
	if err != nil {
		return nil, s.fail(ctx, "read what is sold in a program", err)
	}
	m.Number = req.GetNumber()
	out := &elsewherev1.GetServiceResponse{Service: m}
	switch {
	case m.GetDomain() == "":
		out.DomainProblem = "Its site has no domain yet."
	case p.CustomerID != nil:
		waits, err := s.cfg.Hosting.DomainWaits(ctx, q, *p.CustomerID, m.GetDomain())
		if err != nil {
			return nil, s.fail(ctx, "see whether a domain waits", err)
		}
		out.DomainProblem = sentence(waits)
	}
	return out, nil
}

// SuspendService implements the ElsewhereService.
func (s *Service) SuspendService(ctx context.Context, req *elsewherev1.SuspendServiceRequest) (*elsewherev1.SuspendServiceResponse, error) {
	reason := clean(req.GetReason(), longestReason)
	if reason == "" {
		reason = "Your host has suspended it."
	}
	err := s.change(ctx, "suspend what was sold in a program", req.GetNumber(), req.GetKnown(), func(tx pgx.Tx, q *db.Queries, by caller, p project) error {
		_, err := s.cfg.Hosting.Suspend(ctx, tx, q, p.ID, suspend.Elsewhere, reason, &by.UserID, s.cfg.Now())
		return err
	})
	if err != nil {
		return nil, err
	}
	s.cfg.Hosting.WakeBackups()
	return &elsewherev1.SuspendServiceResponse{}, nil
}

// ResumeService implements the ElsewhereService.
func (s *Service) ResumeService(ctx context.Context, req *elsewherev1.ResumeServiceRequest) (*elsewherev1.ResumeServiceResponse, error) {
	out := &elsewherev1.ResumeServiceResponse{}
	err := s.change(ctx, "let go on what was sold in a program", req.GetNumber(), req.GetKnown(), func(tx pgx.Tx, q *db.Queries, by caller, p project) error {
		out.StillSuspended = ""
		if _, err := s.cfg.Hosting.Suspend(ctx, tx, q, p.ID, suspend.Elsewhere, "", &by.UserID, s.cfg.Now()); err != nil {
			return err
		}
		left, err := q.ListSuspensions(ctx, []uuid.UUID{p.ID})
		for _, r := range left {
			out.StillSuspended = strings.TrimSpace(out.StillSuspended + " " + r.Suspension.Reason)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EndService implements the ElsewhereService.
func (s *Service) EndService(ctx context.Context, req *elsewherev1.EndServiceRequest) (*elsewherev1.EndServiceResponse, error) {
	out := &elsewherev1.EndServiceResponse{}
	err := s.change(ctx, "end what was sold in a program", req.GetNumber(), req.GetKnown(), func(tx pgx.Tx, q *db.Queries, by caller, p project) (err error) {
		out.Waits, err = s.cfg.Hosting.RemoveSold(ctx, tx, q, p.ID, by.UserID, by.ip, s.cfg.Now())
		return err
	})
	if errors.Is(err, errNoService) {
		// Whoever asks twice, or after somebody removed it here, has what they want.
		by, err := programOf(ctx)
		if err != nil {
			return nil, err
		}
		if was, err := s.store.Queries().WasElsewhere(ctx, db.WasElsewhereParams{ProgramID: by.UserID, Number: req.GetNumber()}); err != nil {
			return nil, s.fail(ctx, "look for what was sold in a program", err)
		} else if was {
			return out, nil
		}
		return nil, errNoService
	}
	if err != nil {
		return nil, err
	}
	s.cfg.Hosting.WakeBackups()
	return out, nil
}

// change runs do with the project of a service.
func (s *Service) change(ctx context.Context, doing, number string, k *elsewherev1.Known, do func(tx pgx.Tx, q *db.Queries, by caller, p project) error) error {
	by, err := programOf(ctx)
	if err != nil {
		return err
	}
	if err := checkNumber(number); err != nil {
		return err
	}
	err = s.tx(ctx, by, func(tx pgx.Tx, q *db.Queries) error {
		p, ok, err := s.take(ctx, q, by, known{number, k.GetUserName(), k.GetDomain()})
		if err != nil {
			return err
		}
		if !ok {
			return errNoService
		}
		if p.HostingAccount, err = q.LockHostingAccount(ctx, p.ID); err != nil {
			return err
		}
		if p.RemovedAt != nil {
			return errNoService
		}
		return do(tx, q, by, p)
	})
	if err != nil {
		return s.fail(ctx, doing, err)
	}
	return nil
}

// clean returns a text of others in one line, with at most so many letters.
func clean(text string, most int) string {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, ""))), " ")
	if utf8.RuneCountInString(text) > most {
		text = strings.TrimSpace(string([]rune(text)[:most-1])) + "…"
	}
	return text
}

// checked returns a client whose number, name and address are as they have to be.
func checked(c *elsewherev1.Client) (client, error) {
	out := client{number: c.GetNumber(), name: clean(c.GetName(), 80)}
	if !numbers.MatchString(out.number) {
		return out, connect.NewError(connect.CodeInvalidArgument, "say who bought it: the client's number, name and email address")
	}
	var err error
	if out.email, err = identity.CheckEmail(c.GetEmail()); err != nil {
		return out, connect.NewError(connect.CodeInvalidArgument, "the client's email address is not one")
	}
	if out.name == "" {
		out.name = "Client " + out.number
	}
	return out, nil
}
