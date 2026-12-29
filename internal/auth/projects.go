// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// Whose project a call is about (ADR-0034). People who are not on the staff
// have their permissions in their own projects only. The contract says of each
// ID in a request what it belongs to; before a method runs, the interceptor
// finds the project, or the customer, of everything that the request names.

// Scope is where somebody has a permission: in a project, in a customer, or with
// all customers of a reseller. It has one of the three.
type Scope struct{ Project, Customer, Reseller uuid.UUID }

// InProject is the scope of a project.
func InProject(id uuid.UUID) Scope { return Scope{Project: id} }

// InCustomer is the scope of a customer.
func InCustomer(id uuid.UUID) Scope { return Scope{Customer: id} }

// OfReseller is the scope of a reseller's customers, all together (ADR-0068). What the reseller has
// as a customer is elsewhere: in InCustomer.
func OfReseller(id uuid.UUID) Scope { return Scope{Reseller: id} }

// Access knows whose project is whose; package access has one.
type Access interface {
	// ScopeOf returns the project that has a thing, or the customer, or false
	// if there is no such thing.
	ScopeOf(ctx context.Context, kind optionsv1.Names, id uuid.UUID) (Scope, bool, error)
	// May reports whether p has a permission somewhere, from a role on the
	// staff, in the customer, which may be the one that has the project, in the
	// reseller who looks after that customer, or in the project itself.
	May(ctx context.Context, p *Principal, in Scope, permission string) (bool, error)
	// ResellerOf is who looks after a project's customer, or a customer; Nil for the host. Of a
	// reseller's customers all together, it is the reseller.
	ResellerOf(ctx context.Context, in Scope) (uuid.UUID, error)
	// SellersOf returns the firms to which some things of a kind belong, each once (ADR-0069). What does not
	// exist, and what belongs to nobody who sells, is left out.
	SellersOf(ctx context.Context, kind optionsv1.Names, ids []uuid.UUID) ([]Firm, error)
	// FirmsOf returns the firms of which p sees what a customer has from them: all for the customer's own
	// people, those of the host for the staff, and that of a reseller for the reseller's people, if the
	// customer buys from it or has bills of it. The permission is the one that their role has to have.
	FirmsOf(ctx context.Context, p *Principal, customer uuid.UUID, permission string) (Firms, error)
	// Suspended reports whether a project is suspended (ADR-0044). May says no to
	// those who are not on the staff, but for seeing it.
	Suspended(ctx context.Context, in Scope) (bool, error)
	// Stopped reports whether a permission is kept from p only because the host has stopped the reseller
	// for whom they work (ADR-0068). May says no then.
	Stopped(ctx context.Context, p *Principal, in Scope, permission string) (bool, error)
	// Still reports whether what p has open somewhere may go on: p's session is
	// still good, and May as of now.
	Still(ctx context.Context, p *Principal, in Scope, permission string) (bool, error)
}

// WatchEvery is how often Watch looks.
const WatchEvery = 10 * time.Second

// maxUnknown is how many looks in a row may fail before Watch gives up: a
// database that is restarted ends nobody's work.
const maxUnknown = 3

// Watch returns a channel that is closed once p may not go on with what they
// have open somewhere: their session ended, or their role there. It looks
// every now and then until ctx ends.
func Watch(ctx context.Context, a Access, every time.Duration, p *Principal, in Scope, permission string) <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		unknown := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			ok, err := a.Still(ctx, p, in, permission)
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				unknown++
			case ok:
				unknown = 0
			}
			if err == nil && !ok || unknown >= maxUnknown {
				close(ended)
				return
			}
		}
	}()
	return ended
}

// StaffOnly is the Access of an installation without customers: whoever has a
// permission has it in every project.
type StaffOnly struct{}

// ScopeOf implements Access.
func (StaffOnly) ScopeOf(context.Context, optionsv1.Names, uuid.UUID) (Scope, bool, error) {
	return Scope{}, false, nil
}

// May implements Access.
func (StaffOnly) May(_ context.Context, p *Principal, _ Scope, permission string) (bool, error) {
	return p.Can(permission), nil
}

// ResellerOf implements Access: there are none.
func (StaffOnly) ResellerOf(context.Context, Scope) (uuid.UUID, error) { return uuid.Nil, nil }

// SellersOf implements Access: nobody sells anything.
func (StaffOnly) SellersOf(context.Context, optionsv1.Names, []uuid.UUID) ([]Firm, error) {
	return nil, nil
}

// FirmsOf implements Access: whoever may see it at all sees all of it.
func (StaffOnly) FirmsOf(_ context.Context, p *Principal, _ uuid.UUID, permission string) (Firms, error) {
	return Firms{All: p.Can(permission)}, nil
}

// Suspended implements Access: staff can do everything in any project.
func (StaffOnly) Suspended(context.Context, Scope) (bool, error) { return false, nil }

// Stopped implements Access: nobody is.
func (StaffOnly) Stopped(context.Context, *Principal, Scope, string) (bool, error) { return false, nil }

// Still implements Access.
func (StaffOnly) Still(_ context.Context, p *Principal, _ Scope, permission string) (bool, error) {
	return p.Can(permission), nil
}

var (
	errNotYours = connect.NewError(connect.CodeNotFound, "there is no such thing, or it is not yours")
	errNotRole  = connect.NewError(connect.CodePermissionDenied, "your role does not allow this")
	// ErrResellerStopped is for the people of a reseller whom the host has stopped.
	ErrResellerStopped = connect.NewError(connect.CodeFailedPrecondition, "your host has stopped this for now: you can look at everything and answer tickets, and change nothing. The overview says why")
	errStopped         = connect.NewError(connect.CodeFailedPrecondition, "the project is suspended: until your host lets it go on, you can look at it and change nothing")
)

// named is a thing that a request names.
type named struct {
	kind optionsv1.Names
	id   string
}

// namesOf returns what the field's ID belongs to, as the contract says.
func namesOf(fd protoreflect.FieldDescriptor) optionsv1.Names {
	opts, ok := fd.Options().(*descriptorpb.FieldOptions)
	if !ok || opts == nil {
		return optionsv1.Names_NAMES_UNSPECIFIED
	}
	n, _ := proto.GetExtension(opts, optionsv1.E_Names).(optionsv1.Names)
	return n
}

// isID reports whether a field holds an ID, going by its name.
func isID(fd protoreflect.FieldDescriptor) bool {
	n := string(fd.Name())
	return fd.Kind() == protoreflect.StringKind && (n == "id" || strings.HasSuffix(n, "_id") || strings.HasSuffix(n, "_ids"))
}

// namedIn returns everything that a message names, wherever in it.
func namedIn(m protoreflect.Message, out []named) []named {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		value := fd
		if fd.IsMap() {
			value = fd.MapValue()
		}
		kind := namesOf(fd)
		one := func(v protoreflect.Value) {
			switch {
			case value.Message() != nil:
				out = namedIn(v.Message(), out)
			case kind != optionsv1.Names_NAMES_UNSPECIFIED:
				out = append(out, named{kind, v.String()})
			}
		}
		switch {
		case fd.IsList():
			for i := range v.List().Len() {
				one(v.List().Get(i))
			}
		case fd.IsMap():
			v.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool { one(v); return true })
		default:
			one(v)
		}
		return true
	})
	return out
}

// checkNames reports why a request's type does not say whose project it is
// about, or nil if it does.
func checkNames(md protoreflect.MessageDescriptor, own bool) error {
	var errs []error
	names := false
	seen := map[protoreflect.FullName]bool{}
	var walk func(protoreflect.MessageDescriptor)
	walk = func(md protoreflect.MessageDescriptor) {
		if seen[md.FullName()] {
			return
		}
		seen[md.FullName()] = true
		for i := range md.Fields().Len() {
			fd := md.Fields().Get(i)
			switch n := namesOf(fd); {
			case fd.IsMap():
				if m := fd.MapValue().Message(); m != nil {
					walk(m)
				}
			case fd.Message() != nil:
				walk(fd.Message())
			case n == optionsv1.Names_NAMES_UNSPECIFIED:
				if isID(fd) {
					errs = append(errs, fmt.Errorf("%s has an ID and does not say what it names", fd.FullName()))
				}
			case fd.Kind() != protoreflect.StringKind:
				errs = append(errs, fmt.Errorf("%s names something, but is not a string", fd.FullName()))
			case n != optionsv1.Names_NAMES_PART && n != optionsv1.Names_NAMES_PUBLIC && n != optionsv1.Names_NAMES_STAFF:
				names = true
			}
		}
	}
	walk(md)
	if !names && !own && len(errs) == 0 {
		return errors.New("it names no project and nothing in one: set the option own, or a permission that only staff have")
	}
	return errors.Join(errs...)
}

// inProject checks a request of somebody who is not let in by a role on the
// staff: all that it names is in one project, or of one customer, where they
// have the method's permission. A method that is open to resellers can name
// several things, if they are all of one reseller's where they have it. So can any method about something that
// is a reseller's own, such as a program, and their customers' projects.
func (r Rule) inScope(ctx context.Context, a Access, p *Principal, m proto.Message) error {
	// What is not theirs does not exist, for whoever cannot see all projects.
	refused := errNotYours
	if p.Can(PermHostingRead) {
		refused = errNotRole
	}
	var scope Scope
	var more []Scope
	own := false
	for _, n := range namedIn(m.ProtoReflect(), nil) {
		switch n.kind {
		case optionsv1.Names_NAMES_PART, optionsv1.Names_NAMES_PUBLIC:
			continue
		case optionsv1.Names_NAMES_OWN:
			own = true
			continue
		case optionsv1.Names_NAMES_SELLER:
			if r.aboutBuying() {
				continue // one of those from which the customer buys, or has bought: sellerStream sees to it
			}
		}
		id, err := uuid.Parse(n.id)
		if err != nil {
			return refused
		}
		of, ok, err := a.ScopeOf(ctx, n.kind, id)
		if err != nil {
			return err
		}
		switch {
		case !ok:
			return refused
		case scope == (Scope{}):
			scope = of
		case of == scope:
		case !r.Resellers && scope.Reseller == uuid.Nil && of.Reseller == uuid.Nil:
			return refused
		default:
			more = append(more, of)
		}
	}
	for _, other := range more {
		if ok, err := r.together(ctx, a, p, scope, other); err != nil {
			return err
		} else if ok {
			continue
		}
		// p works for the reseller of the other one, whom the host has stopped.
		if stopped, err := a.Stopped(ctx, p, other, r.Permission); err != nil {
			return err
		} else if stopped {
			return ErrResellerStopped
		}
		return refused
	}
	if scope == (Scope{}) {
		// A list that names nobody is of everybody's, unless the method itself sees to whose it is.
		theirs := aboutThem(p)
		switch {
		case theirs != nil && r.Own:
			scope = OfReseller(theirs.reseller) // whose program it is
		case own || r.Own && forCustomers(r.Permission):
			return nil
		default:
			return errNotRole
		}
	}
	switch ok, err := a.May(ctx, p, scope, r.Permission); {
	case err != nil:
		return err
	case ok:
		return nil
	}
	// Whoever sees the project may know that their role is the reason, or that it is
	// suspended.
	if ok, err := a.May(ctx, p, scope, PermHostingRead); err != nil {
		return err
	} else if !ok {
		return refused
	}
	if stopped, err := a.Stopped(ctx, p, scope, r.Permission); err != nil {
		return err
	} else if stopped {
		return ErrResellerStopped
	}
	if stopped, err := a.Suspended(ctx, scope); err != nil {
		return err
	} else if stopped {
		return errStopped
	}
	return errNotRole
}

// together reports whether two things that a request names are of one reseller's, and p has the
// method's permission with both. Otherwise somebody who is with two resellers could mix what is of
// one with what is of the other.
func (r Rule) together(ctx context.Context, acc Access, p *Principal, a, b Scope) (bool, error) {
	if r.aboutSales() {
		// A bill of a reseller's stays theirs, also if the customer is somebody else's by now.
		firm, customer := a, b
		if firm.Reseller == uuid.Nil {
			firm, customer = b, a
		}
		if firm.Reseller != uuid.Nil && customer.Customer != uuid.Nil {
			sees, err := acc.FirmsOf(ctx, p, customer.Customer, r.Permission)
			return slices.ContainsFunc(sees.Of, func(f Firm) bool { return f.Reseller == firm.Reseller }), err
		}
	}
	of, err := acc.ResellerOf(ctx, a)
	if err != nil || of == uuid.Nil {
		return false, err
	}
	other, err := acc.ResellerOf(ctx, b)
	if err != nil || other != of {
		return false, err
	}
	return acc.May(ctx, p, b, r.Permission)
}

// projectChecks checks the calls of those who are not let in by a role on the
// staff.
type projectChecks struct {
	access Access
	log    *slog.Logger
	// What the contract says of a type of message does not change: requests
	// that cannot be checked, requests about something that the caller has open,
	// answers with fields for staff, and, by the method, requests that say whose sales they are about.
	unchecked, open, staff, selling sync.Map
}

// remember returns what f says of a type of message, which it is asked once.
func remember(m *sync.Map, md protoreflect.MessageDescriptor, f func() bool) bool {
	if v, ok := m.Load(md.FullName()); ok {
		return v.(bool) //nolint:forcetypeassert // only bools are stored
	}
	v := f()
	m.Store(md.FullName(), v)
	return v
}

// can reports whether a method can be called at all by somebody who is not let
// in by a role on the staff.
func (c *projectChecks) can(ctx context.Context, procedure string, r Rule, request protoreflect.MessageDescriptor) bool {
	return r.forOthers() && !remember(&c.unchecked, request, func() bool {
		err := r.checkProject(request)
		if err != nil {
			c.log.ErrorContext(ctx, "method does not say whose project it is about", "procedure", procedure, "error", err)
		}
		return err != nil
	})
}

// openThing reports whether a method is about something that its caller has
// open, such as a terminal.
func (c *projectChecks) openThing(request protoreflect.MessageDescriptor) bool {
	return remember(&c.open, request, func() bool {
		for i := range request.Fields().Len() {
			if namesOf(request.Fields().Get(i)) == optionsv1.Names_NAMES_OWN {
				return true
			}
		}
		return false
	})
}

// projectStream is a call of somebody who is not let in by a role on the
// staff. The method gets a request only once it was checked, and what it
// answers leaves without the fields that are for staff.
type projectStream struct {
	connect.ServerStream
	ctx    context.Context //nolint:containedctx // of the call that the stream belongs to
	rule   Rule
	person *Principal
	checks *projectChecks
}

func (s *projectStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	m, ok := msg.(proto.Message)
	if !ok {
		return errNotRole
	}
	err := s.rule.inScope(s.ctx, s.checks.access, s.person, m)
	if err == nil {
		return nil
	}
	proto.Reset(m)
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.checks.log.ErrorContext(s.ctx, "could not find out whose project a call is about", "error", err)
	return connect.NewError(connect.CodeUnavailable, "your access could not be checked; try again")
}

func (s *projectStream) Send(msg any) error {
	// Those who sell something are the staff of what they sell.
	if s.person.Role != "" || s.rule.aboutSales() || s.rule.aboutBuying() && !FirmsFrom(s.ctx).All {
		return s.ServerStream.Send(msg)
	}
	m, ok := msg.(proto.Message)
	if !ok {
		return errNotRole
	}
	md := m.ProtoReflect().Descriptor()
	if remember(&s.checks.staff, md, func() bool { return hasStaffFields(md, nil) }) {
		// The method may have kept its answer.
		m = proto.Clone(m)
		emptyStaffFields(m.ProtoReflect())
	}
	return s.ServerStream.Send(m)
}

// staffOnly reports whether only staff get a field.
func staffOnly(fd protoreflect.FieldDescriptor) bool {
	opts, ok := fd.Options().(*descriptorpb.FieldOptions)
	if !ok || opts == nil {
		return false
	}
	v, _ := proto.GetExtension(opts, optionsv1.E_StaffOnly).(bool)
	return v
}

// hasStaffFields reports whether a message can have a field that is for staff,
// itself or in one inside it.
func hasStaffFields(md protoreflect.MessageDescriptor, seen map[protoreflect.FullName]bool) bool {
	if seen == nil {
		seen = map[protoreflect.FullName]bool{}
	}
	if seen[md.FullName()] {
		return false
	}
	seen[md.FullName()] = true
	for i := range md.Fields().Len() {
		fd := md.Fields().Get(i)
		if staffOnly(fd) {
			return true
		}
		if fd.IsMap() {
			fd = fd.MapValue()
		}
		if m := fd.Message(); m != nil && hasStaffFields(m, seen) {
			return true
		}
	}
	return false
}

// emptyStaffFields empties the fields that are for staff.
func emptyStaffFields(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case staffOnly(fd):
			m.Clear(fd)
		case fd.IsMap() && fd.MapValue().Message() != nil:
			v.Map().Range(func(_ protoreflect.MapKey, v protoreflect.Value) bool {
				emptyStaffFields(v.Message())
				return true
			})
		case fd.IsList() && fd.Message() != nil:
			for i := range v.List().Len() {
				emptyStaffFields(v.List().Get(i).Message())
			}
		case !fd.IsMap() && !fd.IsList() && fd.Message() != nil:
			emptyStaffFields(v.Message())
		}
		return true
	})
}
