// SPDX-License-Identifier: AGPL-3.0-only

package auth_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/connect/v2/connectproto"
	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1"
	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1/identityv1connect"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/jobs/v1"
	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	_ "github.com/yacineoualid/innkeeper/gen/go/innkeeper/system/v1"
	teamv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/team/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/team/v1/teamv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

// stubAuth is an AuthService whose methods report the caller they see.
type stubAuth struct {
	identityv1connect.UnimplementedAuthServiceHandler
}

func (stubAuth) GetCurrentUser(ctx context.Context, _ *identityv1.GetCurrentUserRequest) (*identityv1.GetCurrentUserResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, errors.New("handler reached without a principal")
	}
	return &identityv1.GetCurrentUserResponse{User: &identityv1.User{Id: p.UserID.String(), Email: p.Email}}, nil
}

func (stubAuth) SignOut(context.Context, *identityv1.SignOutRequest) (*identityv1.SignOutResponse, error) {
	return &identityv1.SignOutResponse{}, nil
}

// stubTeam answers the team methods that the tests call.
type stubTeam struct {
	teamv1connect.UnimplementedTeamServiceHandler
}

func (stubTeam) ListRoles(context.Context, *teamv1.ListRolesRequest) (*teamv1.ListRolesResponse, error) {
	return &teamv1.ListRolesResponse{}, nil
}

func (stubTeam) CreateInvitation(context.Context, *teamv1.CreateInvitationRequest) (*teamv1.CreateInvitationResponse, error) {
	return &teamv1.CreateInvitationResponse{}, nil
}

// headerAuth signs in the callers named in the X-Test-User header.
type headerAuth struct{ err error }

var users = map[string]*auth.Principal{
	"owner":      {UserID: uuid.New(), Email: "owner@example.com", Role: auth.RoleOwner, RecentlyVerified: true},
	"stale":      {UserID: uuid.New(), Email: "stale@example.com", Role: auth.RoleOwner},
	"support":    {UserID: uuid.New(), Email: "support@example.com", Role: auth.RoleSupport, RecentlyVerified: true},
	"no-role":    {UserID: uuid.New(), Email: "nobody@example.com", RecentlyVerified: true},
	"odd-role":   {UserID: uuid.New(), Email: "odd@example.com", Role: "superuser", RecentlyVerified: true},
	"sysadmin":   {UserID: uuid.New(), Email: "sys@example.com", Role: auth.RoleSysadmin, RecentlyVerified: true},
	"auditor":    {UserID: uuid.New(), Email: "auditor@example.com", Role: auth.RoleAuditor},
	"billing":    {UserID: uuid.New(), Email: "billing@example.com", Role: auth.RoleBilling},
	"no-session": nil,
}

func (a headerAuth) Authenticate(_ context.Context, h *connect.Header) (*auth.Principal, error) {
	if a.err != nil {
		return nil, a.err
	}
	return users[h.Get("X-Test-User")], nil
}

type clients struct {
	auth identityv1connect.AuthServiceClient
	team teamv1connect.TeamServiceClient
}

func newClients(t *testing.T, a auth.Authenticator, limit *auth.Limiter) clients {
	t.Helper()
	server := connect.NewServer(auth.NewInterceptor(auth.Checks{Authenticator: a, Public: limit, Log: slog.New(slog.DiscardHandler)}))
	identityv1connect.RegisterAuthServiceHandler(server, stubAuth{})
	teamv1connect.RegisterTeamServiceHandler(server, stubTeam{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	c := connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL))
	return clients{auth: identityv1connect.NewAuthServiceClient(c), team: teamv1connect.NewTeamServiceClient(c)}
}

func asUser(name string) context.Context {
	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set("X-Test-User", name)
	return ctx
}

func TestRuleOf(t *testing.T) {
	authMethods := identityv1.File_innkeeper_identity_v1_identity_proto.Services().ByName("AuthService").Methods()
	teamMethods := teamv1.File_innkeeper_team_v1_team_proto.Services().ByName("TeamService").Methods()
	setupMethods := setupv1.File_innkeeper_setup_v1_setup_proto.Services().ByName("SetupService").Methods()
	tests := []struct {
		method protoreflect.MethodDescriptor
		want   auth.Rule
	}{
		{authMethods.ByName("SignOut"), auth.Rule{Access: optionsv1.Access_ACCESS_PUBLIC}},
		{authMethods.ByName("GetCurrentUser"), auth.Rule{Access: optionsv1.Access_ACCESS_SIGNED_IN}},
		{teamMethods.ByName("ListRoles"), auth.Rule{Permission: auth.PermStaffRead}},
		{teamMethods.ByName("CreateInvitation"), auth.Rule{Permission: auth.PermStaffManage, StepUp: true}},
		{setupMethods.ByName("BeginCreateFirstAdmin"), auth.Rule{Access: optionsv1.Access_ACCESS_PUBLIC}},
		{setupMethods.ByName("GetInstallation"), auth.Rule{Access: optionsv1.Access_ACCESS_SIGNED_IN}},
		{setupMethods.ByName("GetSetup"), auth.Rule{Permission: auth.PermSettingsRead}},
		{setupMethods.ByName("SaveSetup"), auth.Rule{Permission: auth.PermSettingsManage}},
		{setupMethods.ByName("CheckEmail"), auth.Rule{Permission: auth.PermSettingsManage}},
		{setupMethods.ByName("FinishSetup"), auth.Rule{Permission: auth.PermSettingsManage}},
	}
	for _, tt := range tests {
		if got := auth.RuleOf(tt.method); got != tt.want {
			t.Errorf("RuleOf(%s) = %+v, want %+v", tt.method.Name(), got, tt.want)
		}
	}
}

func TestRuleCheck(t *testing.T) {
	public := optionsv1.Access_ACCESS_PUBLIC
	signedIn := optionsv1.Access_ACCESS_SIGNED_IN
	node := optionsv1.Access_ACCESS_NODE
	tests := []struct {
		rule auth.Rule
		ok   bool
	}{
		{auth.Rule{}, false}, // no rule at all: refused to everyone
		{auth.Rule{Access: public}, true},
		{auth.Rule{Access: public, Permission: auth.PermAuditRead}, false},
		{auth.Rule{Access: public, StepUp: true}, false},
		{auth.Rule{Access: signedIn}, true},
		{auth.Rule{Access: signedIn, StepUp: true}, true},
		{auth.Rule{Access: signedIn, Permission: auth.PermAuditRead}, false},
		{auth.Rule{Permission: auth.PermAuditRead}, true},
		{auth.Rule{Permission: auth.PermStaffManage, StepUp: true}, true},
		{auth.Rule{Permission: "audit.write"}, false},
		{auth.Rule{Access: node}, true},
		{auth.Rule{Access: node, Permission: auth.PermNodesRead}, false},
		{auth.Rule{Access: node, StepUp: true}, false},
		{auth.Rule{Access: 99}, false},
	}
	for _, tt := range tests {
		if err := tt.rule.Check(); (err == nil) != tt.ok {
			t.Errorf("%+v.Check() = %v, want ok=%v", tt.rule, err, tt.ok)
		}
	}
}

// TestEveryMethodHasARule checks the contract itself: every Innkeeper
// method says who may call it, with a permission the control plane knows.
func TestEveryMethodHasARule(t *testing.T) {
	if err := auth.CheckRules(protoregistry.GlobalFiles); err != nil {
		t.Fatal(err)
	}
}

func TestRoles(t *testing.T) {
	roles := auth.Roles()
	if len(roles) == 0 || roles[0].ID != auth.RoleOwner {
		t.Fatalf("the first role is %v, want the owner", roles)
	}
	seen := map[string]bool{}
	for _, r := range roles {
		if seen[r.ID] || r.ID == "" || r.Name == "" || r.Description == "" {
			t.Errorf("role %+v is duplicated or incomplete", r)
		}
		seen[r.ID] = true
		for _, p := range r.Permissions {
			if !auth.KnownPermission(p) {
				t.Errorf("role %s grants unknown permission %q", r.ID, p)
			}
		}
	}
	// The owner can do everything any other role can.
	owner, _ := auth.RoleByID(auth.RoleOwner)
	for _, r := range roles {
		for _, p := range r.Permissions {
			if !slices.Contains(owner.Permissions, p) {
				t.Errorf("role %s grants %s, which the owner lacks", r.ID, p)
			}
		}
	}
	// Callers cannot change the built-in roles through the returned copies.
	roles[0].Permissions[0] = "changed"
	if again, _ := auth.RoleByID(auth.RoleOwner); again.Permissions[0] == "changed" {
		t.Error("Roles returned the internal slice")
	}
}

func TestPrincipalPermissions(t *testing.T) {
	tests := []struct {
		user string
		want []string
	}{
		{"owner", []string{
			"staff.read", "staff.manage", "audit.read", "jobs.read", "jobs.manage", "nodes.read", "nodes.manage",
			"hosting.read", "hosting.manage", "backups.take", "projects.read", "projects.manage", "projects.make",
			"customers.read", "customers.manage", "brands.manage", "plans.read", "plans.manage", "sales.read", "sales.manage", "billing.read", "billing.manage", "people.read", "people.manage", "settings.read", "settings.manage", "recovery.kit", "ai.use", "support.read", "support.answer", "answers.manage", "programs.manage",
		}},
		{"auditor", []string{"staff.read", "audit.read", "jobs.read", "nodes.read", "hosting.read", "projects.read", "customers.read", "plans.read", "sales.read", "billing.read", "people.read", "settings.read"}},
		{"billing", []string{"staff.read", "hosting.read", "projects.read", "customers.read", "plans.read", "people.read", "sales.read", "sales.manage", "billing.read", "billing.manage", "support.read", "support.answer"}},
		{"no-role", []string{}},
		{"odd-role", []string{}},
	}
	for _, tt := range tests {
		if got := users[tt.user].Permissions(); !slices.Equal(got, tt.want) {
			t.Errorf("%s permissions = %v, want %v", tt.user, got, tt.want)
		}
	}
}

func TestInterceptor(t *testing.T) {
	tests := []struct {
		name string
		auth auth.Authenticator
		user string
		// Expected codes for GetCurrentUser (signed in), ListRoles
		// (staff.read) and CreateInvitation (staff.manage with step-up);
		// 0 means success.
		signedIn, read, manage connect.Code
	}{
		{"no authenticator", nil, "owner", connect.CodeUnauthenticated, connect.CodeUnauthenticated, connect.CodeUnauthenticated},
		{"anonymous", headerAuth{}, "", connect.CodeUnauthenticated, connect.CodeUnauthenticated, connect.CodeUnauthenticated},
		{"unknown user", headerAuth{}, "no-session", connect.CodeUnauthenticated, connect.CodeUnauthenticated, connect.CodeUnauthenticated},
		{"owner", headerAuth{}, "owner", 0, 0, 0},
		{"owner without recent passkey", headerAuth{}, "stale", 0, 0, connect.CodePermissionDenied},
		{"support", headerAuth{}, "support", 0, 0, connect.CodePermissionDenied},
		{"no role", headerAuth{}, "no-role", 0, connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"unknown role", headerAuth{}, "odd-role", 0, connect.CodePermissionDenied, connect.CodePermissionDenied},
		{"authenticator fails", headerAuth{err: errors.New("database down")}, "owner", connect.CodeUnavailable, connect.CodeUnavailable, connect.CodeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newClients(t, tt.auth, nil)
			ctx := asUser(tt.user)

			res, err := c.auth.GetCurrentUser(ctx, &identityv1.GetCurrentUserRequest{})
			if checkCode(t, "GetCurrentUser", err, tt.signedIn) && res.GetUser().GetEmail() != users[tt.user].Email {
				t.Errorf("GetCurrentUser = %v, want %s", res, tt.user)
			}
			_, err = c.team.ListRoles(ctx, &teamv1.ListRolesRequest{})
			checkCode(t, "ListRoles", err, tt.read)
			_, err = c.team.CreateInvitation(ctx, &teamv1.CreateInvitationRequest{})
			checkCode(t, "CreateInvitation", err, tt.manage)

			// A public method works for everybody, even when authentication fails.
			if _, err := c.auth.SignOut(ctx, &identityv1.SignOutRequest{}); err != nil {
				t.Errorf("SignOut: %v", err)
			}
		})
	}
}

// checkCode reports whether err is a success, after checking it has code
// want (0 for success).
func checkCode(t *testing.T, method string, err error, want connect.Code) bool {
	t.Helper()
	if want == 0 {
		if err != nil {
			t.Errorf("%s: %v", method, err)
		}
		return err == nil
	}
	if code := connect.CodeOf(err); code != want {
		t.Errorf("%s code = %v (%v), want %v", method, code, err, want)
	}
	return false
}

func TestStepUpErrorDetail(t *testing.T) {
	c := newClients(t, headerAuth{}, nil)
	_, err := c.team.CreateInvitation(asUser("stale"), &teamv1.CreateInvitationRequest{})
	var ce *connect.Error
	if !errors.As(err, &ce) {
		t.Fatalf("CreateInvitation error = %v, want a Connect error", err)
	}
	found := false
	for _, d := range ce.Details() {
		msg, derr := connectproto.UnmarshalErrorDetail(d)
		if _, ok := msg.(*optionsv1.StepUpRequired); derr == nil && ok {
			found = true
		}
	}
	if !found {
		t.Errorf("CreateInvitation error %v has no StepUpRequired detail", err)
	}
	// A missing permission is not a step-up problem.
	_, err = c.team.CreateInvitation(asUser("support"), &teamv1.CreateInvitationRequest{})
	if errors.As(err, &ce) && len(ce.Details()) != 0 {
		t.Errorf("permission error carries details %v", ce.Details())
	}
}

func TestInterceptorRefusesMethodWithoutRule(t *testing.T) {
	called := false
	next := func(context.Context, connect.Spec, connect.ServerStream) error {
		called = true
		return nil
	}
	intercept := auth.NewInterceptor(auth.Checks{Authenticator: headerAuth{}, Log: slog.New(slog.DiscardHandler)})
	ctx := auth.WithPrincipal(context.Background(), users["owner"])
	err := intercept(next)(ctx, connect.Spec{Procedure: "/innkeeper.example.v1.ExampleService/Unruled"}, nil)
	if connect.CodeOf(err) != connect.CodePermissionDenied || called {
		t.Errorf("method without a rule: err = %v, handler called = %v; want refused", err, called)
	}
}

func TestInterceptorRateLimit(t *testing.T) {
	limit := auth.NewLimiter(2, time.Hour, nil)
	c := newClients(t, headerAuth{}, limit)

	// Anonymous calls to a public method use up the bucket...
	for i := range 2 {
		if _, err := c.auth.SignOut(asUser(""), &identityv1.SignOutRequest{}); err != nil {
			t.Fatalf("anonymous call %d: %v", i+1, err)
		}
	}
	ctx, info := connect.NewClientContext(context.Background())
	_, err := c.auth.SignOut(ctx, &identityv1.SignOutRequest{})
	if code := connect.CodeOf(err); code != connect.CodeResourceExhausted {
		t.Fatalf("over the limit: %v, want ResourceExhausted", err)
	}
	if got := info.ResponseHeader().Get("Retry-After"); got != "3600" {
		t.Errorf("Retry-After = %q, want 3600", got)
	}

	// ...but signed-in callers are not counted, and methods that need
	// sign-in still answer Unauthenticated rather than ResourceExhausted.
	if _, err := c.auth.SignOut(asUser("owner"), &identityv1.SignOutRequest{}); err != nil {
		t.Errorf("signed-in call over the anonymous limit: %v", err)
	}
	_, err = c.auth.GetCurrentUser(asUser(""), &identityv1.GetCurrentUserRequest{})
	checkCode(t, "GetCurrentUser", err, connect.CodeUnauthenticated)
}

func TestInterceptorRefusesNodeMethods(t *testing.T) {
	called := false
	next := func(context.Context, connect.Spec, connect.ServerStream) error {
		called = true
		return nil
	}
	intercept := auth.NewInterceptor(auth.Checks{Authenticator: headerAuth{}, Log: slog.New(slog.DiscardHandler)})
	ctx := auth.WithPrincipal(context.Background(), users["owner"])
	md := agentv1.File_innkeeper_agent_v1_agent_proto.Services().ByName("AgentService").Methods().ByName("Connect")
	err := intercept(next)(ctx, connect.Spec{Procedure: "/innkeeper.agent.v1.AgentService/Connect", Schema: md}, nil)
	if connect.CodeOf(err) != connect.CodePermissionDenied || called {
		t.Errorf("node method on the user API: err = %v, handler called = %v; want refused", err, called)
	}
}
