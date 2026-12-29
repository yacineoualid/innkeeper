// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// Whose sales a call is about (ADR-0069). There can be several firms that sell on one server. A request
// names one of them, or something that belongs to one, such as a bill; before the method runs, the
// interceptor finds out which it is, and refuses a request about two.
//
// Some of them are resellers. What these sell is between them and their customers: the staff deal with the
// firms of the host alone, and a reseller's people with their own.

// Sells reports whether whoever calls works for the firm whose sales it is about: on the staff, or for a
// reseller. Whoever looks at a customer's panel sees it as the customer does.
func Sells(ctx context.Context) bool {
	p, ok := PrincipalFrom(ctx)
	if !ok || p.Look != nil {
		return false
	}
	s, _ := ctx.Value(sellingKey{}).(*selling)
	return p.Role != "" || s != nil && s.sells || !FirmsFrom(ctx).All
}

// Firm is one that sells here. Reseller is whose it is; Nil for the host's.
type Firm struct{ ID, Reseller uuid.UUID }

// Firms are those whose sales somebody sees.
type Firms struct {
	// All is for customers: they see what they have, whoever sold it.
	All bool
	Of  []Firm
}

// Shows reports whether a firm is among them.
func (f Firms) Shows(seller uuid.UUID) bool {
	return f.All || slices.ContainsFunc(f.Of, func(o Firm) bool { return o.ID == seller })
}

// None reports whether there are none.
func (f Firms) None() bool { return !f.All && len(f.Of) == 0 }

type firmsKey struct{}

// WithFirms returns a context for somebody who sees only the sales of some firms.
func WithFirms(ctx context.Context, f Firms) context.Context {
	return context.WithValue(ctx, firmsKey{}, &f)
}

// FirmsFrom returns the firms of whose sales a call can show something. It is for methods with the option
// former_firms. Outside of calls, such as in a job, nothing is hidden.
func FirmsFrom(ctx context.Context) Firms {
	if f, ok := ctx.Value(firmsKey{}).(*Firms); ok {
		return *f
	}
	return Firms{All: true}
}

// selling is where a call keeps whose sales it is about: that is known only once the request is read.
type selling struct {
	seller uuid.UUID
	// sells says that whoever calls is on the side of that firm, and not a customer.
	sells bool
}

type sellingKey struct{}

// WithSeller returns a context for something about the sales of a firm.
func WithSeller(ctx context.Context, seller uuid.UUID) context.Context {
	return context.WithValue(ctx, sellingKey{}, &selling{seller: seller, sells: true})
}

// SellerFrom returns the firm whose sales a call is about, or false if it names none.
func SellerFrom(ctx context.Context) (uuid.UUID, bool) {
	s, ok := ctx.Value(sellingKey{}).(*selling)
	if !ok || s.seller == uuid.Nil {
		return uuid.Nil, false
	}
	return s.seller, true
}

// ofSeller reports whether things of a kind belong to one firm, or are one.
func ofSeller(kind optionsv1.Names) bool {
	return kind >= optionsv1.Names_NAMES_SELLER && kind <= optionsv1.Names_NAMES_MOVEMENT
}

// ofBuyer reports whether they belong to somebody who buys from one. Whoever changes a site does not ask who
// sells it, so that these count for methods about sales alone.
func ofBuyer(kind optionsv1.Names) bool {
	return kind == optionsv1.Names_NAMES_CUSTOMER || kind == optionsv1.Names_NAMES_PROJECT
}

// aboutSales reports whether a method is about what somebody sells.
func (r Rule) aboutSales() bool {
	return r.Permission == PermSalesRead || r.Permission == PermSalesManage
}

// aboutBuying reports whether it is about what a customer buys.
func (r Rule) aboutBuying() bool { return ForBuyers(r.Permission) }

// NamesSeller reports whether a request says whose sales it is about, or can say it: the contract has to do
// so for all methods about sales.
func NamesSeller(md protoreflect.MethodDescriptor) bool {
	return namesSeller(md.Input(), RuleOf(md).aboutSales(), map[protoreflect.FullName]bool{})
}

func namesSeller(md protoreflect.MessageDescriptor, sales bool, seen map[protoreflect.FullName]bool) bool {
	if seen[md.FullName()] {
		return false
	}
	seen[md.FullName()] = true
	for i := range md.Fields().Len() {
		fd := md.Fields().Get(i)
		if n := namesOf(fd); ofSeller(n) || sales && ofBuyer(n) {
			return true
		}
		if fd.IsMap() {
			fd = fd.MapValue()
		}
		if m := fd.Message(); m != nil && namesSeller(m, sales, seen) {
			return true
		}
	}
	return false
}

var (
	// errTwoSellers is for a request that mixes what belongs to two firms.
	errTwoSellers = connect.NewError(connect.CodeInvalidArgument, "that is about two firms that sell here: each has its own customers, products and bills")
	// errTheirSales is for the staff, who read nothing of what a reseller sells.
	errTheirSales = connect.NewError(connect.CodePermissionDenied, "a reseller sells that, or sells to them: what they do is between these two")
	// errNotSelling is for the people of a reseller whose customers do not buy from them.
	errNotSelling = connect.NewError(connect.CodeFailedPrecondition, "you do not sell to them here")
)

// sellerStream is a call about money: about what a firm sells, or what somebody buys from one.
type sellerStream struct {
	connect.ServerStream
	ctx    context.Context //nolint:containedctx // of the call that the stream belongs to
	about  *selling
	firms  *Firms
	names  bool // whether its requests say which firm
	rule   Rule
	person *Principal
	access Access
	log    *slog.Logger
}

func (s *sellerStream) Receive(msg any) error {
	if err := s.ServerStream.Receive(msg); err != nil {
		return err
	}
	m, ok := msg.(proto.Message)
	if !ok {
		return errNotRole
	}
	err := s.whose(m)
	if err == nil {
		return nil
	}
	proto.Reset(m)
	var known *connect.Error
	if errors.As(err, &known) {
		return err
	}
	s.log.ErrorContext(s.ctx, "could not find out whose sales a call is about", "error", err)
	return connect.NewError(connect.CodeUnavailable, "whose sales that is about could not be checked; try again")
}

// whose finds the firm of a request, and says no if it is none with which whoever calls deals.
func (s *sellerStream) whose(m proto.Message) error {
	var firm Firm
	var err error
	if s.names {
		if firm, err = sellerIn(s.ctx, s.access, m, s.rule.aboutSales()); err != nil {
			return err
		}
	}
	if s.rule.aboutBuying() {
		if err := s.buying(m, firm); err != nil {
			return err
		}
	} else if err := s.selling(firm); err != nil {
		return err
	}
	s.about.seller, s.about.sells = firm.ID, !s.rule.aboutBuying() || !s.firms.All
	return nil
}

// selling is for methods about what a firm sells: the staff for the host, and a reseller's people for theirs.
func (s *sellerStream) selling(firm Firm) error {
	if s.person.Can(s.rule.Permission) {
		if firm.Reseller != uuid.Nil {
			return errTheirSales
		}
		return nil
	}
	if firm.Reseller == uuid.Nil {
		return errNotSelling
	}
	if ok, err := s.access.May(s.ctx, s.person, OfReseller(firm.Reseller), s.rule.Permission); err != nil || ok {
		return err
	}
	return errNotRole
}

// buying is for methods about what a customer buys. They see all of it, and whoever sells to them their part.
func (s *sellerStream) buying(m proto.Message, named Firm) error {
	var customer uuid.UUID
	for _, n := range namedIn(m.ProtoReflect(), nil) {
		if n.kind == optionsv1.Names_NAMES_CUSTOMER {
			if id, err := uuid.Parse(n.id); err == nil {
				customer = id
			}
		}
	}
	if customer == uuid.Nil {
		return nil // the method says that there is no such customer
	}
	var err error
	if *s.firms, err = s.access.FirmsOf(s.ctx, s.person, customer, s.rule.Permission); err != nil || s.firms.All {
		return err
	}
	about := []Firm{named}
	switch {
	case named.ID != uuid.Nil:
	case s.rule.FormerFirms:
		return nil
	default:
		if about, err = s.access.SellersOf(s.ctx, optionsv1.Names_NAMES_CUSTOMER, []uuid.UUID{customer}); err != nil {
			return err
		}
	}
	for _, f := range about {
		if s.firms.Shows(f.ID) {
			continue
		}
		switch {
		case s.person.Can(s.rule.Permission):
			return errTheirSales
		case named.ID != uuid.Nil:
			return errNotYours
		}
		return errNotSelling
	}
	return nil
}

// sellerIn returns the one firm to which all belongs that a request names; none if it names nothing of any.
// What does not exist is left to the method, which knows what to call it.
//
// A customer, or a project, says it only if nothing else does: they can have bills of a firm from which they
// do not buy any more.
func sellerIn(ctx context.Context, a Access, m proto.Message, sales bool) (Firm, error) {
	theirs, buyers := map[optionsv1.Names][]uuid.UUID{}, map[optionsv1.Names][]uuid.UUID{}
	for _, n := range namedIn(m.ProtoReflect(), nil) {
		in := theirs
		switch {
		case ofSeller(n.kind):
		case sales && ofBuyer(n.kind):
			in = buyers
		default:
			continue
		}
		if id, err := uuid.Parse(n.id); err == nil {
			in[n.kind] = append(in[n.kind], id)
		} else if n.kind == optionsv1.Names_NAMES_SELLER {
			return Firm{}, errNotYours
		}
	}
	one, err := sellerOfAll(ctx, a, theirs)
	if err != nil || one.ID != uuid.Nil {
		return one, err
	}
	return sellerOfAll(ctx, a, buyers)
}

func sellerOfAll(ctx context.Context, a Access, things map[optionsv1.Names][]uuid.UUID) (Firm, error) {
	var one Firm
	for kind, ids := range things {
		of, err := a.SellersOf(ctx, kind, ids)
		if err != nil {
			return Firm{}, err
		}
		if kind == optionsv1.Names_NAMES_SELLER && len(of) == 0 {
			return Firm{}, errNotYours // otherwise it would be about the first one
		}
		for _, f := range of {
			if one.ID != uuid.Nil && f != one {
				return Firm{}, errTwoSellers
			}
			one = f
		}
	}
	return one, nil
}

// saysSeller reports whether requests of a method say whose sales they are about.
func (c *projectChecks) saysSeller(md protoreflect.MethodDescriptor) bool {
	if v, ok := c.selling.Load(md.FullName()); ok {
		return v.(bool) //nolint:forcetypeassert // only bools are stored
	}
	v := NamesSeller(md)
	c.selling.Store(md.FullName(), v)
	return v
}
