// SPDX-License-Identifier: AGPL-3.0-only

// Package programs looks after programs of others and their keys (ADR-0057). A program is somebody of
// its own: a row among the users, with a name for the audit log, and without a passkey. What it may
// do is checked by package auth, for each call.
package programs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	programv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/program/v1/programv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/brands"
	"github.com/yacineoualid/innkeeper/internal/rest"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// mostOfHost and mostOfCustomer are how many programs there can be, and mostKeys how many keys of
	// one at a time.
	mostOfHost, mostOfCustomer = 50, 20
	mostKeys                   = 2
	mostNetworks               = 20
	longestName                = 60
	longestLife                = 3650
	// touchEvery is how often the last use of a key is written down.
	touchEvery = time.Minute
	// endingLetters is how much of a key's end people see.
	endingLetters = 4
)

// toldBefore is how many days before its end the owners hear of a key.
var toldBefore = []int32{14, 3}

// Config configures the service.
type Config struct {
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// PublicURL is the panel's address.
	PublicURL string
	// Keyring seals the answers that are kept for a day.
	Keyring *secrets.Keyring
	// Tell has an email sent to the owners of a customer, or with nil to those of the installation, as
	// notices.Service.TellOwners does.
	Tell func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error)
}

// Service serves innkeeper.program.v1.ProgramService, and finds the program that a key is of.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ programv1connect.ProgramServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to the web API's server.
func (s *Service) Register(server *connect.Server) {
	programv1connect.RegisterProgramServiceHandler(server, s)
}

// door finds who calls: programs by their keys, and people as before.
type door struct {
	programs *Service
	people   auth.Authenticator
}

// Beside returns an Authenticator that knows programs, too, beside people.
func (s *Service) Beside(people auth.Authenticator) auth.Authenticator { return door{s, people} }

// Authenticate implements auth.Authenticator. A call with a key is a program's, or nobody's: it never
// falls back on who is signed in in the same browser. All others are people's.
func (d door) Authenticate(ctx context.Context, header *connect.Header) (*auth.Principal, error) {
	var key string
	for _, v := range header.Values("Authorization") {
		// Others, such as Basic, are for a proxy before us.
		if scheme, rest, _ := strings.Cut(strings.TrimSpace(v), " "); strings.EqualFold(scheme, "Bearer") {
			if key != "" {
				return nil, auth.ErrBadKey
			}
			key = strings.TrimSpace(rest)
			if key == "" {
				return nil, auth.ErrBadKey
			}
		}
	}
	if key == "" {
		return d.people.Authenticate(ctx, header)
	}
	return d.programs.byKey(ctx, key)
}

// byKey returns the program that has a key.
func (s *Service) byKey(ctx context.Context, key string) (*auth.Principal, error) {
	hash, ok := hashOf(key)
	if !ok {
		return nil, auth.ErrBadKey
	}
	q, now := s.store.Queries(), s.cfg.Now()
	r, err := q.GetProgramByKey(ctx, db.GetProgramByKeyParams{Hash: hash, Now: now})
	if store.IsNotFound(err) {
		return nil, auth.ErrBadKey
	}
	if err != nil {
		return nil, err
	}
	p := &auth.Principal{UserID: r.ID, Name: r.Name, Program: &auth.Program{Key: r.KeyID, May: map[string]auth.Level{}}}
	switch {
	case r.OfReseller:
		p.Program.Reseller, p.Program.Firm = *r.CustomerID, r.FirmID
	case r.CustomerID != nil:
		p.Program.Customer = *r.CustomerID
	}
	if r.ProjectID != nil {
		p.Program.Project = *r.ProjectID
	}
	if p.Program.OfHost() {
		p.Role = auth.RoleProgram
	}
	if err := json.Unmarshal(r.May, &p.Program.May); err != nil {
		return nil, fmt.Errorf("read what a program may do: %w", err)
	}
	if p.Program.From, err = networks(r.OnlyFrom); err != nil {
		return nil, fmt.Errorf("read from where a key works: %w", err)
	}
	if from := auth.PeerAddr(ctx); from.IsValid() && (r.UsedAt == nil || now.Sub(*r.UsedAt) >= touchEvery || r.UsedFrom == nil || *r.UsedFrom != from) {
		if err := q.TouchProgramKey(ctx, db.TouchProgramKeyParams{ID: r.KeyID, Now: now, UsedFrom: &from}); err != nil {
			s.log.WarnContext(ctx, "could not record the use of a key", "error", err)
		}
	}
	return p, nil
}

var (
	errNoProgram = connect.NewError(connect.CodeNotFound, "there is no such program")
	errNoKey     = connect.NewError(connect.CodeNotFound, "there is no such key, or it has ended")
	errHostOnly  = connect.NewError(connect.CodePermissionDenied, "only an owner of the installation looks after its programs")
	errOff       = connect.NewError(connect.CodeFailedPrecondition, "your host has turned off programs for its customers")
	errByHost    = connect.NewError(connect.CodePermissionDenied, "your host stopped this program: only your host can let it go on")
	errKeys      = connect.NewError(connect.CodeFailedPrecondition, "it has two keys already: end one first")
	errLife      = connect.NewError(connect.CodeInvalidArgument, "say for how many days the key is good, up to 3650, or that it does not end")
	errTaken     = connect.NewError(connect.CodeAlreadyExists, "another program has this name")
	errName      = connect.NewError(connect.CodeInvalidArgument, "give it a name of at most 60 letters")
	errProject   = connect.NewError(connect.CodeInvalidArgument, "there is no such project here")
)

func (s *Service) fail(ctx context.Context, doing string, err error) error {
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(ctx, "could not "+doing, "error", err)
	return connect.NewError(connect.CodeInternal, "something went wrong; the control plane's log says what")
}

// caller returns who calls, if they look after the programs of a customer, or of the host. That they
// do for a customer was checked before the call came here.
func caller(ctx context.Context, customer *uuid.UUID) (*auth.Principal, error) {
	p, ok := auth.PrincipalFrom(ctx)
	switch {
	case !ok:
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	case customer == nil && !p.Can(auth.PermStaffManage):
		return nil, errHostOnly
	}
	return p, nil
}

func (s *Service) record(ctx context.Context, q *db.Queries, p *auth.Principal, action string, id uuid.UUID, details map[string]string) error {
	ip := auth.PeerAddr(ctx)
	_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{Action: action, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "program", TargetID: id.String(), Details: details})
	return err
}

// whose says for whom programs are: for the host, with a customer for what is their own, or for what a reseller
// looks after here.
type whose struct {
	customer   *uuid.UUID
	ofReseller bool
}

func (w whose) where(project bool) auth.Where {
	if w.ofReseller {
		return auth.ForReseller
	}
	return auth.WhereOf(w.customer != nil, project)
}

func whoseIs(p db.Program) whose { return whose{p.CustomerID, p.OfReseller} }

// whoseOf reads for whom the programs of a request are.
func whoseOf(ctx context.Context, q *db.Queries, req interface {
	GetCustomerId() string
	GetResellerId() string
},
) (whose, error) {
	if req.GetResellerId() == "" {
		c, err := customerOf(ctx, q, req.GetCustomerId())
		return whose{c, false}, err
	}
	if req.GetCustomerId() != "" {
		return whose{}, connect.NewError(connect.CodeInvalidArgument, "say either a customer or a reseller")
	}
	r, err := uuid.Parse(req.GetResellerId())
	if err == nil {
		_, err = q.GetReseller(ctx, r)
	}
	if err != nil && (store.IsNotFound(err) || r == uuid.Nil) {
		return whose{}, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
	}
	return whose{&r, true}, err
}

// above reports whether somebody looks after a program from outside: the staff those of all others, and a reseller
// those of their customers.
func above(ctx context.Context, q *db.Queries, by *auth.Principal, p db.Program) (bool, error) {
	if p.CustomerID == nil || by.Role != "" {
		return p.CustomerID != nil, nil
	}
	r, err := q.RolesInCustomer(ctx, db.RolesInCustomerParams{CustomerID: *p.CustomerID, UserID: by.UserID})
	return err == nil && r.InCustomer == "", err
}

// customerOf reads the ID of a customer in a request; nil for the host.
func customerOf(ctx context.Context, q *db.Queries, id string) (*uuid.UUID, error) {
	if id == "" {
		return nil, nil
	}
	c, err := uuid.Parse(id)
	if err == nil {
		_, err = q.GetCustomer(ctx, c)
	}
	if err != nil && (store.IsNotFound(err) || c == uuid.Nil) {
		return nil, connect.NewError(connect.CodeNotFound, "no customer has this ID")
	}
	return &c, err
}

// ListPrograms implements the ProgramService.
func (s *Service) ListPrograms(ctx context.Context, req *programv1.ListProgramsRequest) (*programv1.ListProgramsResponse, error) {
	out, err := s.list(ctx, req)
	if err != nil {
		return nil, s.fail(ctx, "list programs", err)
	}
	return out, nil
}

func (s *Service) list(ctx context.Context, req *programv1.ListProgramsRequest) (*programv1.ListProgramsResponse, error) {
	q := s.store.Queries()
	of, err := whoseOf(ctx, q, req)
	if err != nil {
		return nil, err
	}
	customer := of.customer
	if _, err := caller(ctx, customer); err != nil {
		return nil, err
	}
	out := &programv1.ListProgramsResponse{Most: mostOfHost, Url: brands.Address(ctx, s.cfg.PublicURL) + rest.Prefix}
	if customer != nil {
		out.Most = mostOfCustomer
	}
	if out.CustomersCan, err = q.CustomersHavePrograms(ctx); err != nil {
		return nil, err
	}
	if out.Programs, err = s.messages(ctx, q, db.ListProgramsParams{CustomerID: customer, OfReseller: of.ofReseller, Now: s.cfg.Now()}); err != nil {
		return nil, err
	}
	inProject := map[string]auth.Level{}
	for _, a := range auth.ProgramAreas(auth.ForProject) {
		inProject[a.ID] = a.Most
	}
	for _, a := range auth.ProgramAreas(of.where(false)) {
		out.Areas = append(out.Areas, &programv1.Area{Id: a.ID, Name: a.Name, About: a.About, All: a.All, Most: programv1.Level(a.Most), MostInProject: programv1.Level(inProject[a.ID])}) //nolint:gosec // one of three
	}
	if of.ofReseller {
		return out, nil // one is for all of their customers
	}
	projects, err := q.ProjectsForPrograms(ctx, customer)
	for _, p := range projects {
		out.Projects = append(out.Projects, &programv1.ProgramProject{Id: p.ID.String(), Name: p.Name})
	}
	return out, err
}

// messages returns programs as the API has them.
func (s *Service) messages(ctx context.Context, q *db.Queries, which db.ListProgramsParams) ([]*programv1.ProgramOfOthers, error) {
	rows, err := q.ListPrograms(ctx, which)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.Program.ID
	}
	keys, err := q.ProgramKeys(ctx, db.ProgramKeysParams{Programs: ids, Now: s.cfg.Now()})
	if err != nil {
		return nil, err
	}
	out := make([]*programv1.ProgramOfOthers, len(rows))
	for i, r := range rows {
		p := &programv1.ProgramOfOthers{
			Id: r.Program.ID.String(), Name: r.Name, OnlyFrom: r.Program.OnlyFrom, ProjectName: r.ProjectName, ProjectGone: r.ProjectGone,
			MadeAt: timestamppb.New(r.Program.CreatedAt), MadeBy: r.Maker, MakerLeft: r.MakerLeft, StoppedByHost: r.Program.StoppedByHost, StoppedAt: at(r.Program.StoppedAt),
		}
		if r.Program.ProjectID != nil {
			p.ProjectId = r.Program.ProjectID.String()
		}
		may := map[string]auth.Level{}
		if err := json.Unmarshal(r.Program.May, &may); err != nil {
			return nil, err
		}
		for _, a := range auth.ProgramAreas(whoseIs(r.Program).where(r.Program.ProjectID != nil)) {
			if l := may[a.ID]; l > 0 {
				p.May = append(p.May, &programv1.May{Area: a.ID, Level: programv1.Level(l)}) //nolint:gosec // one of three
			}
		}
		for _, k := range keys {
			if k.ProgramID != r.Program.ID {
				continue
			}
			key := &programv1.ProgramKey{Id: k.ID.String(), Ending: k.Ending, MadeAt: timestamppb.New(k.CreatedAt), EndsAt: at(k.EndsAt), UsedAt: at(k.UsedAt)}
			if k.UsedFrom != nil {
				key.UsedFrom = k.UsedFrom.String()
			}
			p.Keys = append(p.Keys, key)
		}
		out[i] = p
	}
	return out, nil
}

func at(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// named checks a program's name.
func named(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > longestName || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", errName
	}
	return name, nil
}

// ticked checks what a program may do, in a place that has these areas.
func ticked(may []*programv1.May, areas []auth.Area) ([]byte, error) {
	out := map[string]auth.Level{}
	for _, m := range may {
		i := slices.IndexFunc(areas, func(a auth.Area) bool { return a.ID == m.GetArea() })
		l := auth.Level(m.GetLevel())
		if _, twice := out[m.GetArea()]; i < 0 || l < auth.See || l > areas[i].Most || twice {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("a program here cannot have that for %q", m.GetArea()))
		}
		out[m.GetArea()] = l
	}
	return json.Marshal(out)
}

// networks reads addresses and networks.
func networks(texts []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, t := range texts {
		t = strings.TrimSpace(t)
		if n, err := netip.ParsePrefix(t); err == nil && !n.Addr().Is4In6() {
			out = append(out, n.Masked())
			continue
		}
		a, err := netip.ParseAddr(t)
		if err != nil || a.Zone() != "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("%q is no address and no network, such as 203.0.113.7 or 2001:db8::/48", t))
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	if len(out) > mostNetworks {
		return nil, connect.NewError(connect.CodeInvalidArgument, "that are too many addresses: put them together in networks, 20 at most")
	}
	return out, nil
}

// written are networks as people write them.
func written(ns []netip.Prefix) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		if out[i] = n.String(); n.IsSingleIP() {
			out[i] = n.Addr().String()
		}
	}
	return out
}

// life returns when a key ends that is made now, and of what the owners need not be told any more as it
// is that short.
func life(l *programv1.KeyLife, now time.Time) (*time.Time, *int32, error) {
	days := l.GetDays()
	if l.GetNoEnd() != (days == 0) || days > longestLife {
		return nil, nil, errLife
	}
	if days == 0 {
		return nil, nil, nil
	}
	ends := now.AddDate(0, 0, int(days))
	var told *int32
	for _, d := range toldBefore {
		if int64(days) <= int64(d) {
			told = &d
		}
	}
	return &ends, told, nil
}

func (s *Service) addKey(ctx context.Context, q *db.Queries, by, program uuid.UUID, l *programv1.KeyLife) (string, error) {
	now := s.cfg.Now()
	ends, told, err := life(l, now)
	if err != nil {
		return "", err
	}
	key, hash := newKey()
	row, err := q.InsertProgramKey(ctx, db.InsertProgramKeyParams{ProgramID: program, Hash: hash, Ending: key[len(key)-endingLetters:], MadeBy: &by, Now: now, EndsAt: ends})
	if err == nil && told != nil {
		err = q.SetKeyTold(ctx, db.SetKeyToldParams{ID: row.ID, Days: *told})
	}
	return key, err
}

// one returns a program as the API has it.
func (s *Service) one(ctx context.Context, q *db.Queries, id uuid.UUID) (*programv1.ProgramOfOthers, error) {
	list, err := s.messages(ctx, q, db.ListProgramsParams{ID: &id, Now: s.cfg.Now()})
	if err == nil && len(list) != 1 {
		err = errNoProgram
	}
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// CreateProgram implements the ProgramService.
func (s *Service) CreateProgram(ctx context.Context, req *programv1.CreateProgramRequest) (*programv1.CreateProgramResponse, error) {
	var out *programv1.CreateProgramResponse
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) (err error) {
		out, err = s.create(ctx, tx, q, req)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "make a program", err)
	}
	return out, nil
}

func (s *Service) create(ctx context.Context, tx pgx.Tx, q *db.Queries, req *programv1.CreateProgramRequest) (*programv1.CreateProgramResponse, error) {
	of, err := whoseOf(ctx, q, req)
	if err != nil {
		return nil, err
	}
	customer := of.customer
	by, err := caller(ctx, customer)
	if err != nil {
		return nil, err
	}
	name, err := named(req.GetName())
	if err != nil {
		return nil, err
	}
	// Two at once wait for each other here.
	where, err := q.GetHostOrganization(ctx)
	if customer != nil {
		where.ID = *customer
	}
	if err == nil {
		err = q.LockOrganization(ctx, where.ID)
	}
	if err != nil {
		return nil, err
	}
	if customer != nil {
		if can, err := q.CustomersHavePrograms(ctx); err != nil || !can {
			return nil, errors.Join(err, errOff)
		}
	}
	most := int64(mostOfHost)
	if customer != nil {
		most = mostOfCustomer
	}
	if n, err := q.CountPrograms(ctx, db.CountProgramsParams{CustomerID: customer, OfReseller: of.ofReseller}); err != nil {
		return nil, err
	} else if n >= most {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("there are %d programs already: remove one that nobody uses", most))
	}
	if taken, err := q.ProgramNameTaken(ctx, db.ProgramNameTakenParams{CustomerID: customer, Name: name}); err != nil {
		return nil, err
	} else if taken {
		return nil, errTaken
	}
	new := db.InsertProgramParams{ID: uuid.New(), CustomerID: customer, OfReseller: of.ofReseller, MadeBy: &by.UserID, Now: s.cfg.Now()}
	projectName := ""
	if req.GetProjectId() != "" && of.ofReseller {
		return nil, connect.NewError(connect.CodeInvalidArgument, "it is for all of your customers: for one project, make one of theirs, on the customer's page")
	}
	if req.GetProjectId() != "" {
		projects, err := q.ProjectsForPrograms(ctx, customer)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(projects, func(p db.ProjectsForProgramsRow) bool { return p.ID.String() == strings.ToLower(req.GetProjectId()) })
		if i < 0 {
			return nil, errProject
		}
		new.ProjectID, projectName = &projects[i].ID, projects[i].Name
	}
	if new.May, err = ticked(req.GetMay(), auth.ProgramAreas(of.where(new.ProjectID != nil))); err != nil {
		return nil, err
	}
	from, err := networks(req.GetOnlyFrom())
	if err != nil {
		return nil, err
	}
	new.OnlyFrom = written(from)
	// Nobody has this address, and nobody can: .invalid has no mail server (RFC 2606).
	if _, err := q.InsertProgramUser(ctx, db.InsertProgramUserParams{ID: new.ID, Email: new.ID.String() + "@program.invalid", Name: name, WebauthnHandle: new.ID[:], Now: new.Now}); err != nil {
		return nil, err
	}
	if _, err := q.InsertProgram(ctx, new); err != nil {
		return nil, err
	}
	key, err := s.addKey(ctx, q, by.UserID, new.ID, req.GetKeyLife())
	if err != nil {
		return nil, err
	}
	out := &programv1.CreateProgramResponse{Key: key}
	if out.Program, err = s.one(ctx, q, new.ID); err != nil {
		return nil, err
	}
	details := map[string]string{"name": name, "may": string(new.May), "project": projectName, "from": strings.Join(new.OnlyFrom, ", ")}
	if err := s.record(ctx, q, by, audit.ActionProgramCreated, new.ID, details); err != nil {
		return nil, err
	}
	_, err = s.cfg.Tell(ctx, tx, q, customer, "A key for the program “"+name+"”", s.newKeyText(by.Name, out.Program, of))
	return out, err
}

// change changes a program in a transaction, for somebody who looks after it.
func (s *Service) change(ctx context.Context, doing, id string, f func(tx pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error) error {
	program, err := uuid.Parse(id)
	if err != nil {
		return errNoProgram
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		r, err := q.LockProgram(ctx, program)
		if store.IsNotFound(err) {
			return errNoProgram
		}
		if err != nil {
			return err
		}
		by, err := caller(ctx, r.Program.CustomerID)
		if err != nil {
			return err
		}
		return f(tx, q, by, r)
	})
	if err != nil {
		return s.fail(ctx, doing, err)
	}
	return nil
}

// ChangeProgram implements the ProgramService.
func (s *Service) ChangeProgram(ctx context.Context, req *programv1.ChangeProgramRequest) (*programv1.ChangeProgramResponse, error) {
	out := &programv1.ChangeProgramResponse{}
	return out, s.change(ctx, "change a program", req.GetId(), func(_ pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error {
		name, err := named(req.GetName())
		if err != nil {
			return err
		}
		if taken, err := q.ProgramNameTaken(ctx, db.ProgramNameTakenParams{CustomerID: r.Program.CustomerID, Name: name, But: r.Program.ID}); err != nil {
			return err
		} else if taken {
			return errTaken
		}
		may, err := ticked(req.GetMay(), auth.ProgramAreas(whoseIs(r.Program).where(r.Program.ProjectID != nil)))
		if err != nil {
			return err
		}
		from, err := networks(req.GetOnlyFrom())
		if err != nil {
			return err
		}
		if err := q.ChangeProgram(ctx, db.ChangeProgramParams{ID: r.Program.ID, Name: name, May: may, OnlyFrom: written(from)}); err != nil {
			return err
		}
		if out.Program, err = s.one(ctx, q, r.Program.ID); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionProgramChanged, r.Program.ID, map[string]string{"name": name, "before": r.Name, "may": string(may), "from": strings.Join(written(from), ", ")})
	})
}

// AddKey implements the ProgramService.
func (s *Service) AddKey(ctx context.Context, req *programv1.AddKeyRequest) (*programv1.AddKeyResponse, error) {
	out := &programv1.AddKeyResponse{}
	return out, s.change(ctx, "make a key", req.GetId(), func(tx pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error {
		keys, err := q.ProgramKeys(ctx, db.ProgramKeysParams{Programs: []uuid.UUID{r.Program.ID}, Now: s.cfg.Now()})
		if err != nil {
			return err
		}
		if len(keys) >= mostKeys {
			return errKeys
		}
		if out.Key, err = s.addKey(ctx, q, by.UserID, r.Program.ID, req.GetKeyLife()); err != nil {
			return err
		}
		if out.Program, err = s.one(ctx, q, r.Program.ID); err != nil {
			return err
		}
		if err := s.record(ctx, q, by, audit.ActionProgramKeyAdded, r.Program.ID, map[string]string{"name": r.Name}); err != nil {
			return err
		}
		_, err = s.cfg.Tell(ctx, tx, q, r.Program.CustomerID, "A key for the program “"+r.Name+"”", s.newKeyText(by.Name, out.Program, whoseIs(r.Program)))
		return err
	})
}

// EndKey implements the ProgramService.
func (s *Service) EndKey(ctx context.Context, req *programv1.EndKeyRequest) (*programv1.EndKeyResponse, error) {
	return &programv1.EndKeyResponse{}, s.change(ctx, "end a key", req.GetId(), func(_ pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error {
		key, err := uuid.Parse(req.GetKeyId())
		if err != nil {
			return errNoKey
		}
		n, err := q.EndProgramKey(ctx, db.EndProgramKeyParams{ID: key, ProgramID: r.Program.ID, Now: s.cfg.Now()})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoKey
		}
		return s.record(ctx, q, by, audit.ActionProgramKeyEnded, r.Program.ID, map[string]string{"name": r.Name})
	})
}

// StopProgram implements the ProgramService.
func (s *Service) StopProgram(ctx context.Context, req *programv1.StopProgramRequest) (*programv1.StopProgramResponse, error) {
	return &programv1.StopProgramResponse{}, s.change(ctx, "stop a program", req.GetId(), func(_ pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error {
		byHost, err := above(ctx, q, by, r.Program)
		if err != nil {
			return err
		}
		if r.Program.StoppedAt != nil && (r.Program.StoppedByHost || !byHost) {
			return nil
		}
		now := s.cfg.Now()
		if err := q.SetProgramStopped(ctx, db.SetProgramStoppedParams{ID: r.Program.ID, StoppedAt: &now, ByHost: byHost, ByReseller: byHost && by.Role == ""}); err != nil {
			return err
		}
		if err := q.EndSessionsOfProgram(ctx, db.EndSessionsOfProgramParams{ProgramID: &r.Program.ID, Now: now}); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionProgramStopped, r.Program.ID, map[string]string{"name": r.Name})
	})
}

// LetProgramGoOn implements the ProgramService.
func (s *Service) LetProgramGoOn(ctx context.Context, req *programv1.LetProgramGoOnRequest) (*programv1.LetProgramGoOnResponse, error) {
	return &programv1.LetProgramGoOnResponse{}, s.change(ctx, "let a program go on", req.GetId(), func(_ pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error {
		if r.Program.StoppedAt == nil {
			return nil
		}
		if outside, err := above(ctx, q, by, r.Program); err != nil {
			return err
		} else if r.Program.StoppedByHost && by.Role == "" && (!outside || !r.Program.StoppedByReseller) {
			return errByHost
		}
		if err := q.SetProgramStopped(ctx, db.SetProgramStoppedParams{ID: r.Program.ID}); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionProgramGoesOn, r.Program.ID, map[string]string{"name": r.Name})
	})
}

// RemoveProgram implements the ProgramService.
func (s *Service) RemoveProgram(ctx context.Context, req *programv1.RemoveProgramRequest) (*programv1.RemoveProgramResponse, error) {
	return &programv1.RemoveProgramResponse{}, s.change(ctx, "remove a program", req.GetId(), func(_ pgx.Tx, q *db.Queries, by *auth.Principal, r db.LockProgramRow) error {
		if err := remove(ctx, q, r.Program.ID, s.cfg.Now()); err != nil {
			return err
		}
		return s.record(ctx, q, by, audit.ActionProgramRemoved, r.Program.ID, map[string]string{"name": r.Name})
	})
}

func remove(ctx context.Context, q *db.Queries, program uuid.UUID, now time.Time) error {
	if err := q.EndProgramKeys(ctx, db.EndProgramKeysParams{ProgramID: program, Now: now}); err != nil {
		return err
	}
	if err := q.RemoveProgram(ctx, db.RemoveProgramParams{ID: program, Now: now}); err != nil {
		return err
	}
	if err := q.EndSessionsOfProgram(ctx, db.EndSessionsOfProgramParams{ProgramID: &program, Now: now}); err != nil {
		return err
	}
	// What it sold is for whoever had it to look after again (ADR-0065).
	if err := q.KeepSuspended(ctx, db.KeepSuspendedParams{ProgramID: program}); err != nil {
		return err
	}
	return q.ForgetElsewhere(ctx, program)
}

// OfNobody removes the programs and the webhooks with which somebody looked after their customers who is no
// reseller any more.
func OfNobody(ctx context.Context, q *db.Queries, reseller uuid.UUID, now time.Time) error {
	all, err := q.ProgramsOfReseller(ctx, reseller)
	if err != nil {
		return err
	}
	for _, p := range all {
		if err := remove(ctx, q, p.ID, now); err != nil {
			return err
		}
	}
	return q.RemoveHooksOfReseller(ctx, reseller)
}

// SetCustomersPrograms implements the ProgramService.
func (s *Service) SetCustomersPrograms(ctx context.Context, req *programv1.SetCustomersProgramsRequest) (*programv1.SetCustomersProgramsResponse, error) {
	err := s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		p, ok := auth.PrincipalFrom(ctx)
		if !ok {
			return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
		}
		if err := q.SetCustomersPrograms(ctx, req.GetCan()); err != nil {
			return err
		}
		ip := auth.PeerAddr(ctx)
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{Action: audit.ActionProgramsForCustomers, ActorUserID: &p.UserID, ActorIP: &ip, Details: map[string]string{"can": fmt.Sprint(req.GetCan())}})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "say whether customers can have programs", err)
	}
	return &programv1.SetCustomersProgramsResponse{}, nil
}
