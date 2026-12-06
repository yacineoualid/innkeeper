// SPDX-License-Identifier: AGPL-3.0-only

package auth_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"

	identityv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/identity/v1/identityv1connect"
	optionsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/options/v1"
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

func (stubAuth) SignOut(ctx context.Context, _ *identityv1.SignOutRequest) (*identityv1.SignOutResponse, error) {
	return &identityv1.SignOutResponse{}, nil
}

// headerAuth signs in calls whose X-Test-User header is "alice".
type headerAuth struct{ err error }

var alice = &auth.Principal{UserID: uuid.New(), SessionID: uuid.New(), Email: "alice@example.com", Name: "Alice"}

func (a headerAuth) Authenticate(_ context.Context, h *connect.Header) (*auth.Principal, error) {
	if a.err != nil {
		return nil, a.err
	}
	if h.Get("X-Test-User") == "alice" {
		return alice, nil
	}
	return nil, nil
}

func newClient(t *testing.T, a auth.Authenticator) identityv1connect.AuthServiceClient {
	t.Helper()
	server := connect.NewServer(auth.NewInterceptor(a, slog.New(slog.DiscardHandler)))
	identityv1connect.RegisterAuthServiceHandler(server, stubAuth{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return identityv1connect.NewAuthServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL)))
}

func asUser(name string) context.Context {
	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set("X-Test-User", name)
	return ctx
}

func TestAccessOf(t *testing.T) {
	methods := identityv1.File_innkeeper_identity_v1_identity_proto.Services().ByName("AuthService").Methods()
	tests := []struct {
		method string
		want   optionsv1.Access
	}{
		{"BeginSignIn", optionsv1.Access_ACCESS_PUBLIC},
		{"FinishSignIn", optionsv1.Access_ACCESS_PUBLIC},
		{"SignOut", optionsv1.Access_ACCESS_PUBLIC},
		{"GetCurrentUser", optionsv1.Access_ACCESS_SIGNED_IN}, // no option: protected
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			spec := connect.Spec{Schema: methods.ByName(protoreflect.Name(tt.method))}
			if got := auth.AccessOf(spec); got != tt.want {
				t.Errorf("AccessOf(%s) = %v, want %v", tt.method, got, tt.want)
			}
		})
	}
	if got := auth.AccessOf(connect.Spec{}); got != optionsv1.Access_ACCESS_SIGNED_IN {
		t.Errorf("AccessOf(no schema) = %v, want signed in", got)
	}
}

func TestInterceptor(t *testing.T) {
	tests := []struct {
		name string
		auth auth.Authenticator
		user string
		want connect.Code // for GetCurrentUser; 0 means success
	}{
		{name: "no authenticator", auth: nil, user: "alice", want: connect.CodeUnauthenticated},
		{name: "anonymous", auth: headerAuth{}, user: "", want: connect.CodeUnauthenticated},
		{name: "unknown user", auth: headerAuth{}, user: "mallory", want: connect.CodeUnauthenticated},
		{name: "signed in", auth: headerAuth{}, user: "alice"},
		{name: "authenticator fails", auth: headerAuth{err: errors.New("database down")}, user: "alice", want: connect.CodeUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newClient(t, tt.auth)
			ctx := asUser(tt.user)

			res, err := client.GetCurrentUser(ctx, &identityv1.GetCurrentUserRequest{})
			if tt.want == 0 {
				if err != nil {
					t.Fatalf("GetCurrentUser: %v", err)
				}
				if res.GetUser().GetEmail() != alice.Email {
					t.Errorf("GetCurrentUser = %v, want alice", res)
				}
			} else if code := connect.CodeOf(err); code != tt.want {
				t.Errorf("GetCurrentUser code = %v (%v), want %v", code, err, tt.want)
			}

			// A public method works for everybody, even when authentication fails.
			if _, err := client.SignOut(ctx, &identityv1.SignOutRequest{}); err != nil {
				t.Errorf("SignOut: %v", err)
			}
		})
	}
}
