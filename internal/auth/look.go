// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// LookHeader is the header with which a call belongs to a look: a member of the
// staff looks at the panel as a customer sees it (ADR-0034, decision 17). The
// browser sends it in one tab only.
const LookHeader = "Innkeeper-Look"

// Look is a look at a customer's panel, by the staff or by the people of the reseller who looks after
// them, or at one project in it, as somebody sees that who
// is only let into the project. Then Project is not uuid.Nil.
type Look struct {
	ID, Customer uuid.UUID
	Project      uuid.UUID
	CustomerName string
	EndsAt       time.Time
	// Staff says that a member of the staff looks, and not one of the reseller who looks after them.
	Staff bool
}

// Can reports whether a look allows something in the customer and in its
// projects: what somebody may do there who only reads.
func (l *Look) Can(permission string) bool { return CustomerCan(CustomerReadOnly, permission) }

var errLookChanges = connect.NewError(connect.CodePermissionDenied, "you only look at this customer's panel: end that to change anything, as yourself")

// errLookOver is the error for a call that belongs to a look which is over, or
// is not the caller's. It carries an innkeeper.options.v1.LookOver detail.
func errLookOver() error {
	err := connect.NewError(connect.CodeFailedPrecondition, "your look at this customer's panel is over")
	detail, derr := connectproto.NewErrorDetail(&optionsv1.LookOver{})
	if derr != nil {
		return err
	}
	return err.WithDetail(detail)
}

// changesNothing reports whether the contract says that a method only reads.
func changesNothing(md protoreflect.MethodDescriptor) bool {
	opts, ok := md.Options().(*descriptorpb.MethodOptions)
	return ok && opts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS
}

// lookOf returns the look that a call says it belongs to, or "".
func lookOf(ctx context.Context) string {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return ""
	}
	return info.RequestHeader().Get(LookHeader)
}

// looking returns p as a call sees them that belongs to a look: without their
// role on the staff, and with the customer's. A look that is over is an error,
// so that nobody goes on as staff who thinks that they only look.
func (c Checks) looking(ctx context.Context, procedure string, p *Principal, reads bool, id string) (*Principal, error) {
	if c.Looks == nil {
		return nil, errLookOver()
	}
	look, err := c.Looks(ctx, p, id)
	if err != nil {
		c.Log.ErrorContext(ctx, "could not find a look at a customer's panel", "procedure", procedure, "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "your access could not be checked; try again")
	}
	if look != nil {
		look.Staff = p.Can(PermCustomersRead)
	}
	if look != nil && !look.Staff {
		// One of a reseller's people, as long as the customer is theirs.
		may := false
		if c.Access != nil {
			if may, err = c.Access.May(ctx, p, InCustomer(look.Customer), PermCustomersRead); err != nil {
				c.Log.ErrorContext(ctx, "could not find out whose customer a look is at", "procedure", procedure, "error", err)
				return nil, connect.NewError(connect.CodeUnavailable, "your access could not be checked; try again")
			}
		}
		if !may {
			look = nil
		}
	}
	if look == nil {
		return nil, errLookOver()
	}
	if !reads {
		return nil, errLookChanges
	}
	as := *p
	as.Role, as.RecentlyVerified, as.Look = "", false, look
	return &as, nil
}
