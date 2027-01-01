// SPDX-License-Identifier: AGPL-3.0-only

// Package find finds things by what somebody types (ADR-0080). Whose things it looks at is worked out first, from who asks;
// each query is told that, and looks at no others. So there is nothing to leave out afterwards, and the answer cannot hint
// at what somebody may not see. What was typed is in no log.
package find

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	findv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/find/v1/findv1connect"
	salesv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/sales/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/monitor"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// mostWords is how many words count, and mostLetters how much somebody can type.
	mostWords, mostLetters = 8, 200
	// most is how many of a kind are found, and mostNear how many of those to which something else led than their name.
	most, mostNear = 6, 3
	// mostInAll is how many there are in an answer.
	mostInAll = 24
	// patience is how long it may take: nobody waits longer for what they type.
	patience = 5 * time.Second
	// nowhere is how badly something fits to which something else led than its name.
	nowhere = 3
)

// Config is what is found out besides the database.
type Config struct {
	Now func() time.Time
	// FillingUp is what is full within two weeks if it goes on as it did.
	FillingUp func(ctx context.Context) ([]monitor.Filling, error)
	// Online is how recent a server's last word must be for it to count as online.
	Online time.Duration
	// Monthly is what customers of some firms pay again and again, brought to a month.
	Monthly func(ctx context.Context, q *db.Queries, firms []uuid.UUID) (map[uuid.UUID][]*salesv1.Money, error)
}

// Service serves innkeeper.find.v1.FindService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
}

var _ findv1connect.FindServiceHandler = (*Service)(nil)

// New returns the service.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.FillingUp == nil {
		cfg.FillingUp = func(context.Context) ([]monitor.Filling, error) { return nil, nil }
	}
	if cfg.Monthly == nil {
		cfg.Monthly = func(context.Context, *db.Queries, []uuid.UUID) (map[uuid.UUID][]*salesv1.Money, error) {
			return nil, nil
		}
	}
	return &Service{store: st, cfg: cfg, log: log}
}

// Register adds the service to a server.
func (s *Service) Register(server *connect.Server) {
	findv1connect.RegisterFindServiceHandler(server, s)
}

var (
	errNotYours = connect.NewError(connect.CodeNotFound, "there is no such thing, or it is not yours")
	errNotRole  = connect.NewError(connect.CodePermissionDenied, "your role does not allow this")
	errTooLong  = connect.NewError(connect.CodeInvalidArgument, "that is too much to look for: type a few words")
)

// fail logs what went wrong, without what was typed. Whoever goes on typing gives up what they asked before.
func (s *Service) fail(ctx context.Context, err error) error {
	if ce := (*connect.Error)(nil); errors.As(err, &ce) {
		return ce
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return connect.NewError(connect.CodeCanceled, "nobody waits for this any more")
	}
	s.log.ErrorContext(ctx, "find something", "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

// Find implements the FindService.
func (s *Service) Find(ctx context.Context, req *findv1.FindRequest) (*findv1.FindResponse, error) {
	if utf8.RuneCountInString(req.GetWords()) > mostLetters {
		return nil, errTooLong
	}
	until, stop := context.WithTimeout(ctx, patience)
	defer stop()
	out, err := s.find(until, req)
	if err != nil {
		return nil, s.fail(ctx, err)
	}
	return out, nil
}

func (s *Service) find(ctx context.Context, req *findv1.FindRequest) (*findv1.FindResponse, error) {
	q := s.store.Queries()
	w, err := s.whoseOf(ctx, q, req.GetResellerId())
	if err != nil {
		return nil, err
	}
	out := &findv1.FindResponse{}
	if req.GetCustomerId() != "" {
		if w, err = s.within(ctx, q, w, req.GetCustomerId()); err != nil {
			return nil, err
		}
		if out.Inside, err = s.inside(ctx, q, w); err != nil {
			return nil, err
		}
	}
	typed := readable(req.GetWords())
	plain, err := q.SearchPlain(ctx, typed)
	if err != nil {
		return nil, err
	}
	plain = slices.DeleteFunc(plain, func(w string) bool { return w == "" })
	if letters := utf8.RuneCountInString(strings.Join(plain, "")); letters < 2 && (letters > 0 || w.customer == nil) {
		return out, nil // every other name has any one letter in it
	}
	look := looking{s: s, q: q, w: w, words: plain, now: s.cfg.Now()}
	for _, k := range kinds {
		if !k.sees(w) || w.customer != nil && len(plain) == 0 && !k.first {
			continue
		}
		list, err := k.find(ctx, look, look.filter(k))
		if err != nil {
			return nil, err
		}
		near := mostNear
		if len(plain) == 0 {
			near = most // nothing was typed that they could fit better
		}
		list, more := few(list, near)
		out.Found, out.More = append(out.Found, list...), out.More || more
	}
	// Those of one kind stay together where they fit as well as others.
	slices.SortStableFunc(out.Found, func(a, b *findv1.Found) int { return cmp.Compare(a.GetFit(), b.GetFit()) })
	if at, err := netip.ParseAddr(strings.TrimSpace(req.GetWords())); err == nil {
		// 192.0.2.1 is not the beginning of 192.0.2.10.
		out.Found = slices.DeleteFunc(out.Found, func(f *findv1.Found) bool { return f.GetFit() > 0 })
		if w.everywhere && w.sees(auth.PermNodesRead) {
			f, err := look.address(ctx, at.Unmap().WithZone(""))
			if err != nil {
				return nil, err
			}
			out.Found = append([]*findv1.Found{f}, out.Found...)
		}
	}
	if len(out.Found) > mostInAll {
		out.Found, out.More = out.Found[:mostInAll], true
	}
	return out, nil
}

// few takes those that fit best, and says whether there are more. The queries bring one more than most.
func few(list []*findv1.Found, mostNear int) ([]*findv1.Found, bool) {
	near := 0
	for i, f := range list {
		if f.GetFit() >= nowhere {
			near++
		}
		if i == most || near > mostNear {
			return list[:i], true
		}
	}
	return list, false
}

// whose is whose things somebody finds.
type whose struct {
	// everywhere is all that the host has; reseller is set for what the customers of one have.
	everywhere bool
	reseller   *uuid.UUID
	// can says what the staff, or a reseller's people, may do there. It is nil for whoever finds what is their own.
	can func(permission string) bool
	// projects are somebody's own, payers the customers whose bills they see, and reader is them, for what they asked.
	projects, payers []uuid.UUID
	reader           *uuid.UUID
	// sellers are the firms whose bills the staff, or a reseller's people, see: those of their side, and no others.
	sellers []uuid.UUID
	// names are those of the customers that they are with.
	names map[uuid.UUID]string
	// customer is the one within which they look.
	customer *uuid.UUID
}

// sees says whether somebody of the staff, or of a reseller's, may see something.
func (w whose) sees(permission string) bool { return w.can != nil && w.can(permission) }

// own says that somebody looks for what is their own.
func (w whose) own() bool { return w.can == nil }

// byProject says that the name of a project leads to what is in it. Whoever has one alone need not find everything by it.
func (w whose) byProject() bool { return !w.own() || len(w.projects) > 1 }

// whoseOf says whose things somebody finds, and refuses whoever names a reseller without being one of its people.
func (s *Service) whoseOf(ctx context.Context, q *db.Queries, resellerID string) (whose, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return whose{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	switch {
	case resellerID == "" && p.Role == "":
		return own(ctx, q, p)
	case resellerID == "":
		w := whose{everywhere: true, can: p.Can}
		if w.can(auth.PermBillingRead) {
			firms, err := q.HostSellerNames(ctx)
			if err != nil {
				return w, err
			}
			for _, f := range firms {
				w.sellers = append(w.sellers, f.ID)
			}
		}
		return w, nil
	}
	id, err := uuid.Parse(resellerID)
	if err != nil || p.Look != nil {
		return whose{}, errNotYours
	}
	in, err := q.CustomersOf(ctx, p.UserID)
	if err != nil {
		return whose{}, err
	}
	for _, c := range in {
		if grants := auth.ResellerGrants(c.Role, c.Reseller, c.Stopped, c.FirmID != uuid.Nil); c.ID == id && len(grants) > 0 {
			w := whose{reseller: &id, can: func(permission string) bool { return slices.Contains(grants, permission) }}
			if w.can(auth.PermBillingRead) {
				w.sellers = append(w.sellers, c.FirmID)
			}
			return w, nil
		}
	}
	return whose{}, errNotYours
}

// own is what somebody has here who is not on the staff. Whoever looks at a customer's panel finds what is in the projects,
// and neither bills nor tickets, as everywhere (ADR-0044).
func own(ctx context.Context, q *db.Queries, p *auth.Principal) (whose, error) {
	w := whose{names: map[uuid.UUID]string{}}
	which := db.ProjectsOfPersonParams{Person: p.UserID}
	if p.Look != nil {
		if which.CustomerID = &p.Look.Customer; p.Look.Project != uuid.Nil {
			which.ProjectID = &p.Look.Project
		} else {
			w.names[p.Look.Customer] = p.Look.CustomerName
		}
	} else {
		w.reader = &p.UserID
		in, err := q.CustomersOf(ctx, p.UserID)
		if err != nil {
			return w, err
		}
		for _, c := range in {
			w.names[c.ID] = c.Name
			if auth.CustomerCan(c.Role, auth.PermBillingRead) {
				w.payers = append(w.payers, c.ID)
			}
		}
	}
	// All roles in a customer and in a project let people see what is in it.
	rows, err := q.ProjectsOfPerson(ctx, which)
	for _, r := range rows {
		w.projects = append(w.projects, r.ID)
	}
	return w, err
}

// within narrows it down to what one customer has.
func (s *Service) within(ctx context.Context, q *db.Queries, w whose, id string) (whose, error) {
	customer, err := uuid.Parse(id)
	if err != nil {
		return w, errNotYours
	}
	if w.own() {
		if _, ok := w.names[customer]; !ok {
			return w, errNotYours
		}
	} else {
		c, err := q.GetCustomer(ctx, customer)
		if err != nil && !store.IsNotFound(err) {
			return w, err
		}
		if err != nil || w.reseller != nil && (c.ResellerID == nil || *c.ResellerID != *w.reseller) {
			return w, errNotYours
		}
		if !w.can(auth.PermCustomersRead) {
			return w, errNotRole
		}
	}
	w.customer = &customer
	return w, nil
}

// readable takes apart what somebody typed or pasted.
func readable(typed string) []string {
	typed = strings.TrimSpace(typed)
	if one := !strings.ContainsFunc(typed, isSpace); one && typed != "" {
		typed = domainIn(typed)
	}
	var out []string
	for _, w := range strings.FieldsFunc(typed, isSpace) {
		if w = strings.Trim(w, "#\"'“”„‘’«»,;()<>"); w != "" && len(out) < mostWords {
			out = append(out, w)
		}
	}
	return out
}

// address says whether Guard keeps out an address that somebody typed as a whole.
func (l looking) address(ctx context.Context, at netip.Addr) (*findv1.Found, error) {
	out := &findv1.Found{Kind: findv1.FoundKind_FOUND_KIND_ADDRESS, Name: at.String(), State: findv1.FoundState_FOUND_STATE_NOT_SHUT_OUT}
	b, err := l.q.FindBan(ctx, db.FindBanParams{Address: at, Now: l.now})
	if store.IsNotFound(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.State, out.Id, out.At, out.Count, out.Detail = findv1.FoundState_FOUND_STATE_SHUT_OUT, b.ID.String(), timestamppb.New(b.BeganAt), uint32(b.Failures), b.Server //nolint:gosec // never below zero
	return out, nil
}
