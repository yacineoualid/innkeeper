// SPDX-License-Identifier: AGPL-3.0-only

// Package auth knows who is calling the API and enforces the access rule
// that each method declares in the contract with the
// (innkeeper.options.v1.access) option (ADR-0009). A method without the
// option needs a signed-in user, so a new method is protected unless it is
// made public on purpose.
package auth

import (
	"context"
	"log/slog"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// Principal is the signed-in user behind a call.
type Principal struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	Email     string
	Name      string
}

type principalKey struct{}

// WithPrincipal returns a copy of ctx that carries p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the principal of the call that ctx belongs to, if
// the caller is signed in.
func PrincipalFrom(ctx context.Context) (*Principal, bool) {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p, p != nil
}

// Authenticator finds the principal from a call's request headers. It
// returns nil and no error when the headers carry no valid credentials.
type Authenticator interface {
	Authenticate(ctx context.Context, header *connect.Header) (*Principal, error)
}

// AccessOf returns the access rule of the method that spec describes. Every
// value other than ACCESS_PUBLIC, including values added later, means
// ACCESS_SIGNED_IN.
func AccessOf(spec connect.Spec) optionsv1.Access {
	md, ok := spec.Schema.(protoreflect.MethodDescriptor)
	if !ok {
		return optionsv1.Access_ACCESS_SIGNED_IN
	}
	opts, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok || opts == nil {
		return optionsv1.Access_ACCESS_SIGNED_IN
	}
	if a, _ := proto.GetExtension(opts, optionsv1.E_Access).(optionsv1.Access); a == optionsv1.Access_ACCESS_PUBLIC {
		return a
	}
	return optionsv1.Access_ACCESS_SIGNED_IN
}

// NewInterceptor returns a server interceptor that authenticates every call
// with a and refuses calls to protected methods without a principal. With a
// nil Authenticator nobody is signed in, so only public methods work.
func NewInterceptor(a Authenticator, log *slog.Logger) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			public := AccessOf(spec) == optionsv1.Access_ACCESS_PUBLIC
			if a != nil {
				var header *connect.Header
				if info, ok := connect.CallInfoForServerContext(ctx); ok {
					header = info.RequestHeader()
				}
				p, err := a.Authenticate(ctx, header)
				switch {
				case err != nil && public:
					// Public methods still work, as an anonymous caller.
					log.WarnContext(ctx, "could not authenticate call", "procedure", spec.Procedure, "error", err)
				case err != nil:
					log.ErrorContext(ctx, "could not authenticate call", "procedure", spec.Procedure, "error", err)
					return connect.NewError(connect.CodeUnavailable, "the session could not be checked; try again")
				case p != nil:
					ctx = WithPrincipal(ctx, p)
				}
			}
			if _, ok := PrincipalFrom(ctx); !ok && !public {
				return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
			}
			return next(ctx, spec, stream)
		}
	}
}
