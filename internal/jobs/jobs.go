// SPDX-License-Identifier: AGPL-3.0-only

// Package jobs runs the control plane's durable jobs with River (ADR-0011):
// work added in the same transaction as the change that needs it, events
// delivered to subscribers, and periodic housekeeping.
//
// Job arguments and errors are shown to admins on the Jobs page, so they
// must never hold secrets: jobs carry IDs and look secrets up when they run.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/yacineoualid/innkeeper/internal/store"
)

const (
	// MaxAttempts is how many times a job runs before it is discarded.
	MaxAttempts = 10
	// MaxWorkers is how many jobs one process runs at a time.
	MaxWorkers = 10

	// How long River keeps finished jobs. Discarded jobs stay longer, so
	// failures can be looked into.
	completedRetention = 24 * time.Hour
	cancelledRetention = 24 * time.Hour
	discardedRetention = 30 * 24 * time.Hour

	// stopTimeout is how long running jobs get to finish at shutdown.
	stopTimeout = 10 * time.Second
)

// Config configures the job runner.
type Config struct {
	// Subscribers receive published events.
	Subscribers []Subscriber
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// PollInterval is how often idle workers look for jobs, besides being
	// woken by PostgreSQL notifications. Zero means River's default.
	PollInterval time.Duration
	// RetryDelay, when set, replaces River's backoff between attempts. Tests
	// use it to see retries without waiting.
	RetryDelay time.Duration
	// NoPeriodicJobs turns housekeeping off. Tests use it to run housekeeping
	// themselves.
	NoPeriodicJobs bool
}

// Runner adds jobs and, once started, works them.
type Runner struct {
	store       *store.Store
	client      *river.Client[pgx.Tx]
	subscribers []Subscriber
	now         func() time.Time
	log         *slog.Logger
}

// New prepares a runner. It does not work jobs until Start, but can add them
// at once.
func New(st *store.Store, cfg Config, log *slog.Logger) (*Runner, error) {
	if err := checkSubscribers(cfg.Subscribers); err != nil {
		return nil, err
	}
	r := &Runner{store: st, subscribers: cfg.Subscribers, now: cfg.Now, log: log}
	if r.now == nil {
		r.now = time.Now
	}

	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &eventWorker{runner: r}); err != nil {
		return nil, err
	}
	if err := river.AddWorkerSafely(workers, &cleanupWorker{runner: r}); err != nil {
		return nil, err
	}

	rc := &river.Config{
		Logger:                      log.With("component", "jobs"),
		Queues:                      map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: MaxWorkers}},
		Workers:                     workers,
		MaxAttempts:                 MaxAttempts,
		CompletedJobRetentionPeriod: completedRetention,
		CancelledJobRetentionPeriod: cancelledRetention,
		DiscardedJobRetentionPeriod: discardedRetention,
	}
	if !cfg.NoPeriodicJobs {
		rc.PeriodicJobs = []*river.PeriodicJob{
			river.NewPeriodicJob(river.PeriodicInterval(CleanupInterval),
				func() (river.JobArgs, *river.InsertOpts) { return CleanupArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true}),
		}
	}
	if cfg.PollInterval > 0 {
		rc.FetchPollInterval = cfg.PollInterval
		rc.FetchCooldown = min(cfg.PollInterval, 100*time.Millisecond)
	}
	if cfg.RetryDelay > 0 {
		rc.RetryPolicy = fixedDelay(cfg.RetryDelay)
	}

	client, err := river.NewClient(riverpgxv5.New(st.Pool()), rc)
	if err != nil {
		return nil, fmt.Errorf("prepare the job runner: %w", err)
	}
	r.client = client
	return r, nil
}

// Client returns the River client, for the Jobs API.
func (r *Runner) Client() *river.Client[pgx.Tx] { return r.client }

// Start begins working jobs, until Stop. Cancelling ctx does not stop the
// runner: call Stop, which lets running jobs finish first.
func (r *Runner) Start(ctx context.Context) error {
	if err := r.client.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("start the job runner: %w", err)
	}
	return nil
}

// Stop lets running jobs finish for a few seconds, then cancels them. A
// cancelled job runs again later, so its work must be idempotent.
func (r *Runner) Stop(ctx context.Context) error {
	soft, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
	defer cancel()
	err := r.client.Stop(soft)
	if errors.Is(err, context.DeadlineExceeded) {
		r.log.Warn("jobs still running at shutdown; cancelling them")
		hard, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopTimeout)
		defer cancel()
		err = r.client.StopAndCancel(hard)
	}
	if err != nil {
		return fmt.Errorf("stop the job runner: %w", err)
	}
	return nil
}

// fixedDelay retries a failed job after the same delay every time.
type fixedDelay time.Duration

func (d fixedDelay) NextRetry(*rivertype.JobRow) time.Time {
	return time.Now().Add(time.Duration(d))
}
