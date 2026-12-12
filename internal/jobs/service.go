// SPDX-License-Identifier: AGPL-3.0-only

package jobs

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"google.golang.org/protobuf/types/known/timestamppb"

	jobsv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/jobs/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/jobs/v1/jobsv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements innkeeper.jobs.v1.JobService. The interceptor in package
// auth checks the jobs.read and jobs.manage permissions before every call.
type Service struct {
	runner *Runner
	log    *slog.Logger
}

// NewService returns a JobService for the runner's jobs.
func NewService(r *Runner, log *slog.Logger) *Service {
	return &Service{runner: r, log: log}
}

// Register adds the service to server.
func (s *Service) Register(server *connect.Server) {
	jobsv1connect.RegisterJobServiceHandler(server, s)
}

// ListJobs returns a page of jobs, newest first.
func (s *Service) ListJobs(ctx context.Context, req *jobsv1.ListJobsRequest) (*jobsv1.ListJobsResponse, error) {
	size := int(req.GetPageSize())
	switch {
	case size == 0:
		size = defaultPageSize
	case size < 0 || size > maxPageSize:
		return nil, connect.NewError(connect.CodeInvalidArgument, "page size must be between 1 and 200")
	}
	if req.GetBeforeId() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "before_id cannot be negative")
	}

	// One more than asked, to know whether there is a next page.
	params := river.NewJobListParams().
		First(size+1).
		OrderBy(river.JobListOrderByID, river.SortOrderDesc)
	if len(req.GetStates()) > 0 {
		states := make([]rivertype.JobState, 0, len(req.GetStates()))
		for _, st := range req.GetStates() {
			rs, ok := riverState(st)
			if !ok {
				return nil, connect.NewError(connect.CodeInvalidArgument, "unknown job state "+st.String())
			}
			states = append(states, rs)
		}
		params = params.States(states...)
	}
	if id := req.GetBeforeId(); id > 0 {
		params = params.Where("id < @before_id", river.NamedArgs{"before_id": id})
	}

	found, err := s.runner.client.JobList(ctx, params)
	if err != nil {
		return nil, s.fail(ctx, "list jobs", err)
	}
	rows := found.Jobs
	res := &jobsv1.ListJobsResponse{}
	if len(rows) > size {
		rows = rows[:size]
		res.NextBeforeId = rows[size-1].ID
	}
	res.Jobs = make([]*jobsv1.Job, 0, len(rows))
	for _, j := range rows {
		res.Jobs = append(res.Jobs, jobMessage(j))
	}
	return res, nil
}

// RetryJob makes a job available to run again at once.
func (s *Service) RetryJob(ctx context.Context, req *jobsv1.RetryJobRequest) (*jobsv1.RetryJobResponse, error) {
	job, err := s.change(ctx, req.GetId(), audit.ActionJobRetried,
		func(ctx context.Context, tx pgx.Tx, before *rivertype.JobRow) (*rivertype.JobRow, error) {
			if before.State == rivertype.JobStateRunning {
				return nil, connect.NewError(connect.CodeFailedPrecondition,
					"this job is running; wait for it to finish, or cancel it")
			}
			return s.runner.client.JobRetryTx(ctx, tx, before.ID)
		})
	if err != nil {
		return nil, s.fail(ctx, "retry job", err)
	}
	return &jobsv1.RetryJobResponse{Job: jobMessage(job)}, nil
}

// CancelJob stops a job from running again.
func (s *Service) CancelJob(ctx context.Context, req *jobsv1.CancelJobRequest) (*jobsv1.CancelJobResponse, error) {
	job, err := s.change(ctx, req.GetId(), audit.ActionJobCancelled,
		func(ctx context.Context, tx pgx.Tx, before *rivertype.JobRow) (*rivertype.JobRow, error) {
			if before.FinalizedAt != nil {
				return nil, connect.NewError(connect.CodeFailedPrecondition, "this job has already finished")
			}
			return s.runner.client.JobCancelTx(ctx, tx, before.ID)
		})
	if err != nil {
		return nil, s.fail(ctx, "cancel job", err)
	}
	return &jobsv1.CancelJobResponse{Job: jobMessage(job)}, nil
}

// change reads job id, applies fn to it, and records action in the audit
// log, all in one transaction.
func (s *Service) change(ctx context.Context, id int64, action string,
	fn func(context.Context, pgx.Tx, *rivertype.JobRow) (*rivertype.JobRow, error),
) (*rivertype.JobRow, error) {
	if id <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a job ID is required")
	}
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in first")
	}
	ip := auth.PeerAddr(ctx)
	var after *rivertype.JobRow
	err := s.runner.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		before, err := s.runner.client.JobGetTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if after, err = fn(ctx, tx, before); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, s.runner.now(), audit.Event{
			Action:      action,
			ActorUserID: &p.UserID,
			ActorIP:     &ip,
			TargetType:  "job",
			TargetID:    strconv.FormatInt(id, 10),
			Details:     map[string]string{"kind": before.Kind, "state": string(before.State)},
		})
		return err
	})
	return after, err
}

// fail turns err into an API error, logging unexpected ones.
func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	switch {
	case errors.As(err, &ce):
		return ce
	case errors.Is(err, rivertype.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, "no job has this ID; finished jobs are deleted after a while")
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}

func jobMessage(j *rivertype.JobRow) *jobsv1.Job {
	m := &jobsv1.Job{
		Id:          j.ID,
		Kind:        j.Kind,
		State:       protoState(j.State),
		Queue:       j.Queue,
		Attempt:     int32(min(j.Attempt, maxInt32)),     //nolint:gosec // clamped
		MaxAttempts: int32(min(j.MaxAttempts, maxInt32)), //nolint:gosec // clamped
		CreatedAt:   timestamppb.New(j.CreatedAt),
		ScheduledAt: timestamppb.New(j.ScheduledAt),
		ArgsJson:    string(j.EncodedArgs),
		OutputJson:  string(j.Output()),
	}
	if j.AttemptedAt != nil {
		m.AttemptedAt = timestamppb.New(*j.AttemptedAt)
	}
	if j.FinalizedAt != nil {
		m.FinalizedAt = timestamppb.New(*j.FinalizedAt)
	}
	// Traces stay on the server: they show code paths, not what went wrong.
	for _, e := range j.Errors {
		m.Errors = append(m.Errors, &jobsv1.JobError{
			Attempt: int32(min(e.Attempt, maxInt32)), //nolint:gosec // clamped
			At:      timestamppb.New(e.At),
			Message: strings.TrimPrefix(e.Error, cancelPrefix),
		})
	}
	return m
}

const maxInt32 = 1<<31 - 1

// cancelPrefix starts the error of a job that cancelled itself with
// river.JobCancel. The state already says the job was cancelled.
const cancelPrefix = "JobCancelError: "

func protoState(s rivertype.JobState) jobsv1.JobState {
	switch s {
	case rivertype.JobStateAvailable:
		return jobsv1.JobState_JOB_STATE_AVAILABLE
	case rivertype.JobStateScheduled:
		return jobsv1.JobState_JOB_STATE_SCHEDULED
	case rivertype.JobStateRunning:
		return jobsv1.JobState_JOB_STATE_RUNNING
	case rivertype.JobStateRetryable:
		return jobsv1.JobState_JOB_STATE_RETRYABLE
	case rivertype.JobStateCompleted:
		return jobsv1.JobState_JOB_STATE_COMPLETED
	case rivertype.JobStateCancelled:
		return jobsv1.JobState_JOB_STATE_CANCELLED
	case rivertype.JobStateDiscarded:
		return jobsv1.JobState_JOB_STATE_DISCARDED
	case rivertype.JobStatePending:
		return jobsv1.JobState_JOB_STATE_PENDING
	}
	return jobsv1.JobState_JOB_STATE_UNSPECIFIED
}

func riverState(s jobsv1.JobState) (rivertype.JobState, bool) {
	for _, rs := range rivertype.JobStates() {
		if protoState(rs) == s {
			return rs, true
		}
	}
	return "", false
}
