// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	auditv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/audit/v1/auditv1connect"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/jobs/v1/jobsv1connect"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

type outer struct {
	auditv1connect.UnimplementedAuditServiceHandler
	inside *Inside
	method string
	got    string
	err    error
}

func (o *outer) ListEvents(ctx context.Context, _ *auditv1.ListEventsRequest) (*auditv1.ListEventsResponse, error) {
	b, err := o.inside.Call(ctx, "", o.method, []byte("{}"))
	o.got, o.err = string(b), err
	return &auditv1.ListEventsResponse{}, nil
}

func (o *outer) VerifyLog(ctx context.Context, _ *auditv1.VerifyLogRequest) (*auditv1.VerifyLogResponse, error) {
	p, _ := auth.PrincipalFrom(ctx)
	return &auditv1.VerifyLogResponse{Reason: p.Email + " from " + auth.PeerAddr(ctx).String()}, nil
}

// byCookie signs everybody in who has a cookie with a role in it.
type byCookie struct{}

func (byCookie) Authenticate(_ context.Context, h *connect.Header) (*auth.Principal, error) {
	c := h.Get("Cookie")
	if c == "" || h.Get("X-Other") != "" && c == "role=auditor" {
		return nil, nil
	}
	return &auth.Principal{Email: c, Role: strings.TrimPrefix(c, "role=")}, nil
}

// TestInside: a call from within has the rights of whoever calls, and no more.
func TestInside(t *testing.T) {
	inside := &Inside{}
	if _, err := inside.Call(t.Context(), "", "x", nil); err == nil {
		t.Error("a call before there is an API")
	}
	o := &outer{inside: inside}
	s, err := New(Config{Authenticator: byCookie{}, Inside: inside, Register: func(srv *connect.Server) {
		auditv1connect.RegisterAuditServiceHandler(srv, o)
		jobsv1connect.RegisterJobServiceHandler(srv, jobsv1connect.UnimplementedJobServiceHandler{})
	}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(s.handler)
	defer web.Close()
	call := func(role, method string) {
		t.Helper()
		o.method, o.got, o.err = method, "", nil
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, web.URL+"/rpc/innkeeper.audit.v1.AuditService/ListEvents", strings.NewReader("{}"))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Cookie", "role="+role)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	call("auditor", "innkeeper.audit.v1.AuditService/VerifyLog")
	if o.err != nil || o.got != `{"reason":"role=auditor from 127.0.0.1"}` {
		t.Errorf("as an auditor: %s, %v", o.got, o.err)
	}
	for method, want := range map[string]connect.Code{
		"innkeeper.system.v1.SystemService/GetVersion": 0,
		"innkeeper.audit.v1.AuditService/None":         connect.CodeUnimplemented,
		"innkeeper.jobs.v1.JobService/ListJobs":        connect.CodeUnimplemented,    // which it may
		"innkeeper.jobs.v1.JobService/RetryJob":        connect.CodePermissionDenied, // which it may not
		"../healthz":                                   connect.CodeUnknown,
	} {
		call("auditor", method)
		var e *connect.Error
		if want == 0 && o.err != nil || want != 0 && (!errors.As(o.err, &e) || e.Code() != want && want != connect.CodeUnknown) {
			t.Errorf("%s: %s, %v", method, o.got, o.err)
		}
	}
	if _, err := inside.Call(t.Context(), "", "innkeeper.audit.v1.AuditService/VerifyLog", []byte("{}")); err == nil {
		t.Error("a call for which nobody calls")
	}
}
