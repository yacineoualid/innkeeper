// SPDX-License-Identifier: AGPL-3.0-only

package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"google.golang.org/protobuf/reflect/protoreflect"

	jobsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/jobs/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

// newService returns a service over a runner that is not started, so jobs
// stay where the test puts them.
func newService(t *testing.T) (*Service, *Runner, *store.Store) {
	t.Helper()
	st := storetest.New(t)
	r, err := New(st, Config{NoPeriodicJobs: true}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return NewService(r, slog.New(slog.DiscardHandler)), r, st
}

func insertJobs(t *testing.T, r *Runner, n int) []int64 {
	t.Helper()
	ids := make([]int64, n)
	for i := range n {
		res, err := r.client.Insert(bg, eventArgs{
			Subscriber: "mailer",
			Event:      Event{Type: "test.happened", Subject: strconv.Itoa(i)},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = res.Job.ID
	}
	return ids
}

func staff(role string) context.Context {
	return auth.WithPrincipal(bg, &auth.Principal{UserID: uuid.New(), Role: role})
}

func code(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return 0
}

func TestServicePermissions(t *testing.T) {
	methods := jobsv1.File_innkeeper_jobs_v1_jobs_proto.Services().ByName("JobService").Methods()
	tests := []struct {
		method string
		want   string
	}{
		{"ListJobs", auth.PermJobsRead},
		{"RetryJob", auth.PermJobsManage},
		{"CancelJob", auth.PermJobsManage},
	}
	for _, tt := range tests {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(tt.method))).Permission; got != tt.want {
			t.Errorf("%s needs %q, want %q", tt.method, got, tt.want)
		}
	}
	grants := map[string][2]bool{ // role: read, manage
		auth.RoleOwner:    {true, true},
		auth.RoleSysadmin: {true, true},
		auth.RoleAuditor:  {true, false},
		auth.RoleBilling:  {false, false},
		auth.RoleSupport:  {false, false},
	}
	for role, want := range grants {
		p := &auth.Principal{Role: role}
		if p.Can(auth.PermJobsRead) != want[0] || p.Can(auth.PermJobsManage) != want[1] {
			t.Errorf("%s: jobs.read %v, jobs.manage %v; want %v", role,
				p.Can(auth.PermJobsRead), p.Can(auth.PermJobsManage), want)
		}
	}
}

func TestListJobs(t *testing.T) {
	svc, r, _ := newService(t)
	ids := insertJobs(t, r, 5)
	ctx := staff(auth.RoleAuditor)

	var got []int64
	before := int64(0)
	for range 5 {
		res, err := svc.ListJobs(ctx, &jobsv1.ListJobsRequest{PageSize: 2, BeforeId: before})
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range res.GetJobs() {
			got = append(got, j.GetId())
		}
		if before = res.GetNextBeforeId(); before == 0 {
			break
		}
	}
	want := []int64{ids[4], ids[3], ids[2], ids[1], ids[0]}
	if len(got) != len(want) {
		t.Fatalf("listed %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("listed %v, want %v", got, want)
		}
	}

	res, err := svc.ListJobs(ctx, &jobsv1.ListJobsRequest{PageSize: 5})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetNextBeforeId() != 0 {
		t.Errorf("a full last page has next_before_id %d, want 0", res.GetNextBeforeId())
	}
	j := res.GetJobs()[0]
	if j.GetKind() != "event" || j.GetState() != jobsv1.JobState_JOB_STATE_AVAILABLE ||
		j.GetQueue() != river.QueueDefault || j.GetMaxAttempts() != MaxAttempts ||
		j.GetCreatedAt() == nil || j.GetAttemptedAt() != nil || j.GetFinalizedAt() != nil {
		t.Errorf("job = %v", j)
	}
	var args eventArgs
	if err := json.Unmarshal([]byte(j.GetArgsJson()), &args); err != nil || args.Event.Subject != "4" {
		t.Errorf("args = %s (%v), want the newest event", j.GetArgsJson(), err)
	}
}

func TestListJobsByState(t *testing.T) {
	svc, r, _ := newService(t)
	ids := insertJobs(t, r, 3)
	if _, err := r.client.JobCancel(bg, ids[1]); err != nil {
		t.Fatal(err)
	}
	ctx := staff(auth.RoleOwner)

	res, err := svc.ListJobs(ctx, &jobsv1.ListJobsRequest{States: []jobsv1.JobState{jobsv1.JobState_JOB_STATE_CANCELLED}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.GetJobs()) != 1 || res.GetJobs()[0].GetId() != ids[1] || res.GetJobs()[0].GetFinalizedAt() == nil {
		t.Errorf("cancelled jobs = %v", res.GetJobs())
	}
	res, err = svc.ListJobs(ctx, &jobsv1.ListJobsRequest{States: []jobsv1.JobState{
		jobsv1.JobState_JOB_STATE_AVAILABLE, jobsv1.JobState_JOB_STATE_RUNNING,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.GetJobs()) != 2 {
		t.Errorf("available or running jobs = %v", res.GetJobs())
	}
}

func TestListJobsChecksTheRequest(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := staff(auth.RoleOwner)
	for name, req := range map[string]*jobsv1.ListJobsRequest{
		"page too big":       {PageSize: 201},
		"page negative":      {PageSize: -1},
		"before negative":    {BeforeId: -1},
		"unknown state":      {States: []jobsv1.JobState{jobsv1.JobState_JOB_STATE_UNSPECIFIED}},
		"state out of range": {States: []jobsv1.JobState{99}},
	} {
		if _, err := svc.ListJobs(ctx, req); code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: error %v, want InvalidArgument", name, err)
		}
	}
}

func TestCancelAndRetryJob(t *testing.T) {
	svc, r, st := newService(t)
	id := insertJobs(t, r, 1)[0]
	ctx := staff(auth.RoleSysadmin)
	actor, _ := auth.PrincipalFrom(ctx)

	cancelled, err := svc.CancelJob(ctx, &jobsv1.CancelJobRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.GetJob().GetState() != jobsv1.JobState_JOB_STATE_CANCELLED {
		t.Errorf("state after cancel = %v", cancelled.GetJob().GetState())
	}
	if _, err := svc.CancelJob(ctx, &jobsv1.CancelJobRequest{Id: id}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("cancelling a finished job: %v, want FailedPrecondition", err)
	}

	retried, err := svc.RetryJob(ctx, &jobsv1.RetryJobRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	if retried.GetJob().GetState() != jobsv1.JobState_JOB_STATE_AVAILABLE || retried.GetJob().GetFinalizedAt() != nil {
		t.Errorf("job after retry = %v", retried.GetJob())
	}

	events := auditEvents(t, st)
	if len(events) != 2 {
		t.Fatalf("audit events = %v, want 2", events)
	}
	for i, want := range []struct{ action, state string }{
		{audit.ActionJobRetried, "cancelled"},
		{audit.ActionJobCancelled, "available"},
	} {
		e := events[i]
		var details map[string]string
		_ = json.Unmarshal(e.Details, &details)
		if e.Action != want.action || e.TargetType != "job" || e.TargetID != strconv.FormatInt(id, 10) ||
			e.ActorUserID == nil || *e.ActorUserID != actor.UserID ||
			!maps.Equal(details, map[string]string{"kind": "event", "state": want.state}) {
			t.Errorf("event %d = %+v, want %s from %s", i, e, want.action, want.state)
		}
	}
	if _, err := audit.Verify(bg, st.Queries()); err != nil {
		t.Errorf("audit chain: %v", err)
	}
}

func TestRetryRunningJob(t *testing.T) {
	svc, r, st := newService(t)
	id := insertJobs(t, r, 1)[0]
	// Nothing works the jobs here, so put this one in the running state by
	// hand, as a worker would.
	if _, err := st.Pool().Exec(bg,
		`UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RetryJob(staff(auth.RoleOwner), &jobsv1.RetryJobRequest{Id: id}); code(err) != connect.CodeFailedPrecondition {
		t.Errorf("retrying a running job: %v, want FailedPrecondition", err)
	}
	if events := auditEvents(t, st); len(events) != 0 {
		t.Errorf("a refused retry was audited: %v", events)
	}
}

func TestChangeJobErrors(t *testing.T) {
	svc, _, st := newService(t)
	owner := staff(auth.RoleOwner)
	tests := []struct {
		name string
		ctx  context.Context
		id   int64
		want connect.Code
	}{
		{"missing job", owner, 12345, connect.CodeNotFound},
		{"no ID", owner, 0, connect.CodeInvalidArgument},
		{"signed out", bg, 1, connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		if _, err := svc.RetryJob(tt.ctx, &jobsv1.RetryJobRequest{Id: tt.id}); code(err) != tt.want {
			t.Errorf("retry, %s: %v, want %v", tt.name, err, tt.want)
		}
		if _, err := svc.CancelJob(tt.ctx, &jobsv1.CancelJobRequest{Id: tt.id}); code(err) != tt.want {
			t.Errorf("cancel, %s: %v, want %v", tt.name, err, tt.want)
		}
	}
	if events := auditEvents(t, st); len(events) != 0 {
		t.Errorf("failed changes were audited: %v", events)
	}
}

func TestJobErrorsHaveNoTraces(t *testing.T) {
	svc, r, _ := newService(t)
	id := insertJobs(t, r, 1)[0]
	if _, err := r.store.Pool().Exec(bg, `UPDATE river_job SET state = 'retryable', attempt = 1,
		errors = ARRAY[jsonb_build_object('at', now(), 'attempt', 1, 'error', 'mail server said no', 'trace', 'goroutine 1 [running]')]
		WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Pool().Exec(bg, `UPDATE river_job SET errors = errors ||
		jsonb_build_object('at', now(), 'attempt', 2, 'error', 'JobCancelError: no such mailbox', 'trace', '')
		WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	res, err := svc.ListJobs(staff(auth.RoleAuditor), &jobsv1.ListJobsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	errs := res.GetJobs()[0].GetErrors()
	if len(errs) != 2 || errs[0].GetMessage() != "mail server said no" || errs[0].GetAttempt() != 1 ||
		errs[0].GetAt() == nil || errs[1].GetMessage() != "no such mailbox" {
		t.Errorf("errors = %v", errs)
	}
	if strings.Contains(res.String(), "goroutine") {
		t.Error("the response holds a stack trace")
	}
}

func auditEvents(t *testing.T, st *store.Store) []db.ListAuditEventsNewestFirstRow {
	t.Helper()
	rows, err := st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 10})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
