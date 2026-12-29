// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// Whose sales a call is about (ADR-0069). There can be several firms that sell on one server. A request
// names one of them, or something that belongs to one, such as a bill; before the method runs, the
// interceptor finds out which it is, and refuses a request about two.

// selling is where a call keeps whose sales it is about: that is known only once the request is read.
type selling struct{ seller uuid.UUID }

type sellingKey struct{}

// WithSeller returns a context for something about the sales of a firm.
func WithSeller(ctx context.Context, seller uuid.UUID) context.Context {
	return context.WithValue(ctx, sellingKey{}, &selling{seller})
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
func ofSeller(kind optionsv1.Names) bool { return kind >= optionsv1.Names_NAMES_SELLER }

// ofBuyer reports whether they belong to somebody who buys from one. Whoever changes a site does not ask who
// sells it, so that these count for methods about sales alone.
func ofBuyer(kind optionsv1.Names) bool {
	return kind == optionsv1.Names_NAMES_CUSTOMER || kind == optionsv1.Names_NAMES_PROJECT
}

// aboutSales reports whether a method is about what somebody sells.
func (r Rule) aboutSales() bool {
	return r.Permission == PermSalesRead || r.Permission == PermSalesManage
}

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

// errTwoSellers is for a request that mixes what belongs to two firms.
var errTwoSellers = connect.NewError(connect.CodeInvalidArgument, "that is about two firms that sell here: each has its own customers, products and bills")

// sellerStream is a call that names a firm which sells, or something of one.
type sellerStream struct {
	connect.ServerStream
	ctx    context.Context //nolint:containedctx // of the call that the stream belongs to
	about  *selling
	sales  bool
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
	seller, err := sellerIn(s.ctx, s.access, m, s.sales)
	if err == nil {
		s.about.seller = seller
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

// sellerIn returns the one firm to which all belongs that a request names; Nil if it names nothing of any.
// What does not exist is left to the method, which knows what to call it.
//
// A customer, or a project, says it only if nothing else does: they can have bills of a firm from which they
// do not buy any more.
func sellerIn(ctx context.Context, a Access, m proto.Message, sales bool) (uuid.UUID, error) {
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
			return uuid.Nil, errNotYours
		}
	}
	one, err := sellerOfAll(ctx, a, theirs)
	if err != nil || one != uuid.Nil {
		return one, err
	}
	return sellerOfAll(ctx, a, buyers)
}

func sellerOfAll(ctx context.Context, a Access, things map[optionsv1.Names][]uuid.UUID) (uuid.UUID, error) {
	var one uuid.UUID
	for kind, ids := range things {
		of, err := a.SellersOf(ctx, kind, ids)
		if err != nil {
			return uuid.Nil, err
		}
		if kind == optionsv1.Names_NAMES_SELLER && len(of) == 0 {
			return uuid.Nil, errNotYours // otherwise it would be about the first one
		}
		for _, id := range of {
			if one != uuid.Nil && id != one {
				return uuid.Nil, errTwoSellers
			}
			one = id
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
