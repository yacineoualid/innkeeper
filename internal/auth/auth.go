// SPDX-License-Identifier: AGPL-3.0-only

// Package auth knows who is calling the API and enforces the access rule
// that each method declares in the contract (ADR-0009, ADR-0010):
//
//   - (innkeeper.options.v1.access) = ACCESS_PUBLIC: anyone;
//   - (innkeeper.options.v1.access) = ACCESS_SIGNED_IN: any signed-in user;
//   - (innkeeper.options.v1.permission) = "…": a signed-in user whose role
//     grants that permission.
//
// A method with none of these is refused to everyone, so a new method stays
// closed until it says who may call it. (innkeeper.options.v1.step_up) also
// asks for a passkey used in the last few minutes. Anonymous calls to public
// methods are rate limited per client address.
package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
)

// Principal is the signed-in user behind a call.
type Principal struct {
	UserID    uuid.UUID
	SessionID uuid.UUID
	Email     string
	Name      string
	// Role is the user's role in the host organisation; empty if none.
	Role string
	// RecentlyVerified is true if the user used a passkey on this session
	// recently enough for step-up methods.
	RecentlyVerified bool
	// CameFrom is the program with whose link the session began; empty for all others.
	CameFrom string
	// Look is set while a member of the staff looks at the panel as a customer
	// sees it. Then Role is empty.
	Look *Look
	// Program is set if a program of somebody else calls with a key (ADR-0057). For one of the
	// host's, Role is RoleProgram; for one of a customer's, it is empty.
	Program *Program
}

// Can reports whether the principal's role grants permission p.
func (p *Principal) Can(perm string) bool { return grants(p.Role, perm) }

// Permissions returns the permissions that the principal's role grants.
func (p *Principal) Permissions() []string {
	r, ok := RoleByID(p.Role)
	if !ok {
		return []string{}
	}
	return r.Permissions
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

// Rule is the access rule of a method, read from its options.
type Rule struct {
	Access     optionsv1.Access
	Permission string
	StepUp     bool
	// Own is whether the method answers only about what its caller may see.
	Own bool
	// Resellers is whether the people of a reseller may call it about their customers, although no
	// customer has the permission.
	Resellers bool
	// FormerFirms is whether the method answers about all firms from which a customer has something, or had
	// it, and shows each caller those of their side: see FirmsFrom.
	FormerFirms bool
}

// forOthers reports whether somebody who is not on the staff may call the method, about what is
// theirs.
func (r Rule) forOthers() bool { return forCustomers(r.Permission) || r.Resellers }

// RuleOf returns the access rule of the method md.
func RuleOf(md protoreflect.MethodDescriptor) Rule {
	opts, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok || opts == nil {
		return Rule{}
	}
	var r Rule
	r.Access, _ = proto.GetExtension(opts, optionsv1.E_Access).(optionsv1.Access)
	r.Permission, _ = proto.GetExtension(opts, optionsv1.E_Permission).(string)
	r.StepUp, _ = proto.GetExtension(opts, optionsv1.E_StepUp).(bool)
	r.Own, _ = proto.GetExtension(opts, optionsv1.E_Own).(bool)
	r.Resellers, _ = proto.GetExtension(opts, optionsv1.E_Resellers).(bool)
	r.FormerFirms, _ = proto.GetExtension(opts, optionsv1.E_FormerFirms).(bool)
	return r
}

// Check reports why r cannot be enforced, or nil if it can.
func (r Rule) Check() error {
	switch r.Access {
	case optionsv1.Access_ACCESS_PUBLIC:
		if r.Permission != "" || r.StepUp {
			return errors.New("a public method cannot need a permission or step-up")
		}
	case optionsv1.Access_ACCESS_SIGNED_IN:
		if r.Permission != "" {
			return errors.New("set either access = ACCESS_SIGNED_IN or a permission, not both")
		}
	case optionsv1.Access_ACCESS_NODE:
		if r.Permission != "" || r.StepUp {
			return errors.New("a node method cannot need a permission or step-up")
		}
	case optionsv1.Access_ACCESS_UNSPECIFIED:
		if r.Permission == "" {
			return errors.New("no access rule: set access or permission")
		}
		if !KnownPermission(r.Permission) {
			return fmt.Errorf("unknown permission %q", r.Permission)
		}
	default:
		return fmt.Errorf("unknown access value %d", r.Access)
	}
	if r.Own && !r.forOthers() {
		return errors.New("own is for methods that somebody else than the staff can call")
	}
	if r.Resellers && (forCustomers(r.Permission) || !forResellers(r.Permission)) {
		return errors.New("resellers is for methods that need a permission which a reseller's people can have, and customers cannot")
	}
	if r.FormerFirms && !r.aboutBuying() {
		return errors.New("former_firms is for methods about what a customer buys")
	}
	return nil
}

// checkProject reports why a call by somebody who is not on the staff cannot
// be checked, or nil if it can, or if none can make it. request is the type of
// the method's request.
func (r Rule) checkProject(request protoreflect.MessageDescriptor) error {
	if r.Permission == "" || !r.forOthers() {
		return nil
	}
	return checkNames(request, r.Own)
}

// CheckRules checks the access rule of every Innkeeper method in files, so
// that the control plane refuses to start with a method it would refuse to
// everyone by mistake.
func CheckRules(files *protoregistry.Files) error {
	var errs []error
	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(fd.Package()), "innkeeper.") {
			return true
		}
		services := fd.Services()
		for i := range services.Len() {
			methods := services.Get(i).Methods()
			for j := range methods.Len() {
				md := methods.Get(j)
				r := RuleOf(md)
				if err := errors.Join(r.Check(), r.checkProject(md.Input()), r.checkProgram(md)); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", md.FullName(), err))
				}
			}
		}
		return true
	})
	return errors.Join(errs...)
}

// StepUpError is the error for a call that needs a recent passkey
// confirmation. It carries an innkeeper.options.v1.StepUpRequired detail.
func StepUpError() error {
	err := connect.NewError(connect.CodePermissionDenied, "confirm it is you with your passkey, then try again")
	detail, derr := connectproto.NewErrorDetail(&optionsv1.StepUpRequired{})
	if derr != nil {
		return err
	}
	return err.WithDetail(detail)
}

// Checks is what the interceptor needs to check a call.
type Checks struct {
	// Authenticator finds who calls. With nil, nobody is signed in, so only
	// public methods work.
	Authenticator Authenticator
	// Access knows whose project is whose. With nil, only staff have projects.
	Access Access
	// Looks finds a look at a customer's panel that a member of the staff
	// began; nil if it is over, or not theirs. With nil, nobody can look.
	Looks func(ctx context.Context, p *Principal, id string) (*Look, error)
	// Public, when not nil, caps anonymous calls to public methods per client
	// address.
	Public *Limiter
	// Own are services whose anonymous calls have a limit of their own, by the service's name.
	Own map[string]*Limiter
	// People, when not nil, caps the calls of each person who is not on the
	// staff. Those about something that they have open, such as a terminal or
	// an upload, have limits of their own and are not counted.
	People *Limiter
	// Programs, when not nil, caps the calls of each program.
	Programs *Limiter
	Log      *slog.Logger
}

// serviceOf is the service of a procedure, such as "/innkeeper.shop.v1.ShopService/Quote".
func serviceOf(procedure string) string {
	service, _, _ := strings.Cut(strings.TrimPrefix(procedure, "/"), "/")
	return service
}

// NewInterceptor returns a server interceptor that authenticates every call
// and enforces the method's access rule.
func NewInterceptor(c Checks) connect.ServerInterceptor {
	a, log := c.Authenticator, c.Log
	projects := &projectChecks{access: c.Access, log: log}
	if projects.access == nil {
		projects.access = StaffOnly{}
	}
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			var rule Rule
			var request protoreflect.MessageDescriptor
			reads := false
			md, ok := spec.Schema.(protoreflect.MethodDescriptor)
			if ok {
				rule, request, reads = RuleOf(md), md.Input(), changesNothing(md)
			}
			if err := rule.Check(); err != nil {
				log.ErrorContext(ctx, "method has no valid access rule", "procedure", spec.Procedure, "error", err)
				return connect.NewError(connect.CodePermissionDenied, "this method is not available")
			}
			if rule.Access == optionsv1.Access_ACCESS_NODE {
				// Node methods belong on the agent listener only (ADR-0012).
				log.ErrorContext(ctx, "node method served to users", "procedure", spec.Procedure)
				return connect.NewError(connect.CodePermissionDenied, "this method is not available")
			}
			public := rule.Access == optionsv1.Access_ACCESS_PUBLIC

			if a != nil {
				var header *connect.Header
				if info, ok := connect.CallInfoForServerContext(ctx); ok {
					header = info.RequestHeader()
				}
				p, err := a.Authenticate(ctx, header)
				switch {
				case errors.Is(err, ErrBadKey):
					// Never as nobody, or as whoever is signed in there.
					return c.badKey(ctx, spec.Procedure)
				case err != nil && public:
					// Public methods still work, as an anonymous caller.
					log.WarnContext(ctx, "could not authenticate call", "procedure", spec.Procedure, "error", err)
				case err != nil:
					log.ErrorContext(ctx, "could not authenticate call", "procedure", spec.Procedure, "error", err)
					return connect.NewError(connect.CodeUnavailable, "the session could not be checked; try again")
				case p != nil && p.Program != nil:
					if err := c.program(ctx, spec.Procedure, rule, md, p); err != nil {
						return err
					}
					ctx = WithPrincipal(ctx, p)
				case p != nil:
					ctx = WithPrincipal(ctx, p)
				}
			}
			limit := c.Public
			if own, ok := c.Own[serviceOf(spec.Procedure)]; ok {
				limit = own
			}
			if _, signedIn := PrincipalFrom(ctx); public && !signedIn && limit != nil {
				if ok, wait := limit.Allow(PeerAddr(ctx)); !ok {
					log.WarnContext(ctx, "rate limit reached", "procedure", spec.Procedure, "peer", PeerAddr(ctx))
					return RateLimitError(ctx, wait)
				}
			}
			if !public {
				p, ok := PrincipalFrom(ctx)
				if !ok {
					return connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
				}
				if id := lookOf(ctx); id != "" {
					var err error
					if p, err = c.looking(ctx, spec.Procedure, p, reads, id); err != nil {
						return err
					}
					ctx = WithPrincipal(ctx, p)
				}
				if p.Role == "" && p.Program == nil && c.People != nil && !projects.openThing(request) {
					if ok, wait := c.People.AllowPerson(p.UserID); !ok {
						log.WarnContext(ctx, "a person calls too often", "procedure", spec.Procedure, "user", p.UserID)
						return tooMany(ctx, wait, "too many requests; wait a moment and try again")
					}
				}
				inProject := rule.Permission != "" && !p.Can(rule.Permission)
				if inProject && !projects.can(ctx, spec.Procedure, rule, request) {
					return errNotRole
				}
				// Whether a program may do that is ticked, with a passkey.
				if rule.StepUp && !p.RecentlyVerified && p.Program == nil {
					return StepUpError()
				}
				about, firms, names := &selling{}, &Firms{}, projects.saysSeller(md)
				if names {
					ctx = context.WithValue(ctx, sellingKey{}, about)
				}
				if rule.aboutBuying() {
					ctx = context.WithValue(ctx, firmsKey{}, firms)
				}
				if theirs := aboutThem(p); theirs != nil {
					stream = &aboutStream{ServerStream: stream, about: theirs}
				}
				if inProject {
					// Whose project it is about, the request says.
					stream = &projectStream{ServerStream: stream, ctx: ctx, rule: rule, person: p, checks: projects}
				}
				if names || rule.aboutBuying() {
					stream = &sellerStream{ServerStream: stream, ctx: ctx, about: about, firms: firms, names: names, rule: rule, person: p, access: projects.access, log: log}
				}
			}
			return next(ctx, spec, stream)
		}
	}
}

// PeerAddr returns the address of the client that made the call, or the zero
// Addr if unknown. It is the direct peer: behind a reverse proxy, the proxy's
// address.
func PeerAddr(ctx context.Context) netip.Addr {
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		return netip.Addr{}
	}
	if ap, err := netip.ParseAddrPort(info.PeerAddr); err == nil {
		return ap.Addr().Unmap()
	}
	if ip, err := netip.ParseAddr(info.PeerAddr); err == nil {
		return ip.Unmap()
	}
	return netip.Addr{}
}

// RateLimitError is the error for a call over the limit. A Retry-After
// header tells clients how many seconds to wait.
func RateLimitError(ctx context.Context, wait time.Duration) error {
	return tooMany(ctx, wait, "too many requests from your address; wait a moment and try again")
}

func tooMany(ctx context.Context, wait time.Duration, msg string) error {
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		seconds := max(1, int(math.Ceil(wait.Seconds())))
		info.ResponseHeader().Set("Retry-After", strconv.Itoa(seconds))
	}
	return connect.NewError(connect.CodeResourceExhausted, msg)
}
