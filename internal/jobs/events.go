// SPDX-License-Identifier: AGPL-3.0-only

package jobs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// Event records that something happened, such as a spec reaching a new
// revision. It holds IDs and small values only, never secrets.
type Event struct {
	// Type names what happened, such as "node.enrolled".
	Type string `json:"type"`
	// Subject is the ID of the object the event is about.
	Subject string `json:"subject"`
	// Data holds other IDs and values, such as a revision.
	Data map[string]string `json:"data,omitempty"`
	// At is when it happened; Publish sets it when zero.
	At time.Time `json:"at"`
}

// Subscriber handles events of some types. Delivery is at least once and in
// no particular order: Handle must be idempotent, and read the current state
// rather than trust the event to be the latest (ADR-0011).
type Subscriber struct {
	// Name identifies the subscriber in stored jobs; keep it stable.
	Name string
	// Types are the event types it receives.
	Types []string
	// Handle processes one event. An error makes the delivery retry.
	Handle func(ctx context.Context, e Event) error
}

func checkSubscribers(subs []Subscriber) error {
	seen := make(map[string]bool, len(subs))
	for _, s := range subs {
		switch {
		case s.Name == "":
			return errors.New("an event subscriber has no name")
		case seen[s.Name]:
			return fmt.Errorf("two event subscribers are named %q", s.Name)
		case len(s.Types) == 0:
			return fmt.Errorf("event subscriber %q has no event types", s.Name)
		case s.Handle == nil:
			return fmt.Errorf("event subscriber %q has no handler", s.Name)
		}
		seen[s.Name] = true
	}
	return nil
}

// Subscribe adds subscribers. Call it before Start, and before anything
// publishes: services that publish events can also subscribe to them, so
// they are made after the runner.
func (r *Runner) Subscribe(subs ...Subscriber) error {
	all := append(slices.Clone(r.subscribers), subs...)
	if err := checkSubscribers(all); err != nil {
		return err
	}
	r.subscribers = all
	return nil
}

// eventArgs is the job that delivers one event to one subscriber.
type eventArgs struct {
	Subscriber string `json:"subscriber"`
	Event      Event  `json:"event"`
}

func (eventArgs) Kind() string { return "event" }

// Publish records e in tx: when tx commits, every subscriber to e's type
// receives it. If tx rolls back, nobody does.
func (r *Runner) Publish(ctx context.Context, tx pgx.Tx, e Event) error {
	if e.Type == "" {
		return errors.New("an event needs a type")
	}
	if e.At.IsZero() {
		e.At = r.now()
	}
	var params []river.InsertManyParams
	for _, s := range r.subscribers {
		if slices.Contains(s.Types, e.Type) {
			params = append(params, river.InsertManyParams{Args: eventArgs{Subscriber: s.Name, Event: e}})
		}
	}
	if len(params) == 0 {
		return nil
	}
	if _, err := r.client.InsertManyTx(ctx, tx, params); err != nil {
		return fmt.Errorf("publish %s event: %w", e.Type, err)
	}
	return nil
}

// GiveUp wraps an error of Subscriber.Handle that trying again cannot mend: the
// delivery ends, and the Jobs page shows why.
func GiveUp(err error) error { return river.JobCancel(err) }

// Again has a delivery come again after a while, without counting as a failure.
func Again(in time.Duration) error { return river.JobSnooze(in) }

type eventWorker struct {
	river.WorkerDefaults[eventArgs]
	runner *Runner
}

func (w *eventWorker) Work(ctx context.Context, job *river.Job[eventArgs]) error {
	for _, s := range w.runner.subscribers {
		if s.Name == job.Args.Subscriber {
			return s.Handle(ctx, job.Args.Event)
		}
	}
	// The subscriber was removed in a newer version: retrying cannot help.
	return river.JobCancel(fmt.Errorf("no event subscriber is named %q", job.Args.Subscriber))
}
