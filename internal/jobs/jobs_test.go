// SPDX-License-Identifier: AGPL-3.0-only

package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

var bg = context.Background()

// newRunner returns a started runner that polls and retries quickly.
func newRunner(t *testing.T, st *store.Store, subs ...Subscriber) *Runner {
	t.Helper()
	r, err := New(st, Config{
		Subscribers:    subs,
		PollInterval:   20 * time.Millisecond,
		RetryDelay:     10 * time.Millisecond,
		NoPeriodicJobs: true,
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(bg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Stop(bg); err != nil {
			t.Errorf("stop: %v", err)
		}
	})
	return r
}

// recorder is a subscriber that records what it receives and can fail the
// first deliveries.
type recorder struct {
	mu       sync.Mutex
	events   []Event
	failures int
	got      chan Event
}

func newRecorder(failures int) *recorder {
	return &recorder{failures: failures, got: make(chan Event, 16)}
}

func (r *recorder) handle(_ context.Context, e Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	r.got <- e
	if r.failures > 0 {
		r.failures--
		return errors.New("not yet")
	}
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func (r *recorder) wait(t *testing.T) Event {
	t.Helper()
	select {
	case e := <-r.got:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("no event delivered within 10 seconds")
		return Event{}
	}
}

func publish(t *testing.T, st *store.Store, r *Runner, e Event, commit bool) {
	t.Helper()
	rollback := errors.New("roll back")
	err := st.TxPgx(bg, func(tx pgx.Tx, _ *db.Queries) error {
		if err := r.Publish(bg, tx, e); err != nil {
			return err
		}
		if !commit {
			return rollback
		}
		return nil
	})
	if commit && err != nil || !commit && !errors.Is(err, rollback) {
		t.Fatalf("publish: %v", err)
	}
}

// jobsOf lists the jobs of a kind.
func jobsOf(t *testing.T, r *Runner, kind string) []*rivertype.JobRow {
	t.Helper()
	res, err := r.Client().JobList(bg, river.NewJobListParams().Kinds(kind).First(100))
	if err != nil {
		t.Fatal(err)
	}
	return res.Jobs
}

func TestPublishDeliversAfterCommit(t *testing.T) {
	st := storetest.New(t)
	changed, other := newRecorder(0), newRecorder(0)
	r := newRunner(t, st,
		Subscriber{Name: "changed", Types: []string{"thing.changed", "thing.deleted"}, Handle: changed.handle},
		Subscriber{Name: "other", Types: []string{"other.thing"}, Handle: other.handle},
	)

	publish(t, st, r, Event{Type: "thing.changed", Subject: "t-1", Data: map[string]string{"revision": "7"}}, true)
	e := changed.wait(t)
	if e.Type != "thing.changed" || e.Subject != "t-1" || e.Data["revision"] != "7" || e.At.IsZero() {
		t.Errorf("delivered %+v", e)
	}
	if n := len(jobsOf(t, r, "event")); n != 1 {
		t.Errorf("%d event jobs, want one for the one subscriber", n)
	}
	if other.count() != 0 {
		t.Error("a subscriber to another type received the event")
	}
}

func TestPublishRolledBackDeliversNothing(t *testing.T) {
	st := storetest.New(t)
	rec := newRecorder(0)
	r := newRunner(t, st, Subscriber{Name: "rec", Types: []string{"thing.changed"}, Handle: rec.handle})

	publish(t, st, r, Event{Type: "thing.changed", Subject: "t-1"}, false)
	publish(t, st, r, Event{Type: "thing.changed", Subject: "t-2"}, true)
	if e := rec.wait(t); e.Subject != "t-2" {
		t.Errorf("delivered %q, want only the committed t-2", e.Subject)
	}
	if n := len(jobsOf(t, r, "event")); n != 1 {
		t.Errorf("%d event jobs, want 1", n)
	}
}

func TestFailingSubscriberRetriesAlone(t *testing.T) {
	st := storetest.New(t)
	steady, flaky := newRecorder(0), newRecorder(2)
	r := newRunner(t, st,
		Subscriber{Name: "steady", Types: []string{"thing.changed"}, Handle: steady.handle},
		Subscriber{Name: "flaky", Types: []string{"thing.changed"}, Handle: flaky.handle},
	)

	publish(t, st, r, Event{Type: "thing.changed", Subject: "t-1"}, true)
	steady.wait(t)
	for range 3 {
		flaky.wait(t)
	}
	// Wait for the flaky delivery to be recorded as done, then check that the
	// steady subscriber was not called again.
	deadline := time.Now().Add(10 * time.Second)
	for {
		jobs := jobsOf(t, r, "event")
		done := 0
		for _, j := range jobs {
			if j.State == rivertype.JobStateCompleted {
				done++
			}
		}
		if done == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("event jobs not completed: %v", jobs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := steady.count(); n != 1 {
		t.Errorf("steady subscriber called %d times, want 1", n)
	}
	if n := flaky.count(); n != 3 {
		t.Errorf("flaky subscriber called %d times, want 3", n)
	}
}

func TestEventForRemovedSubscriberIsCancelled(t *testing.T) {
	st := storetest.New(t)
	r := newRunner(t, st)
	res, err := r.Client().Insert(bg, eventArgs{Subscriber: "gone", Event: Event{Type: "thing.changed"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err := r.Client().JobGet(bg, res.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == rivertype.JobStateCancelled {
			if len(job.Errors) != 1 || !strings.Contains(job.Errors[0].Error, `"gone"`) {
				t.Errorf("errors = %+v", job.Errors)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job state = %s, want cancelled", job.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPublishChecksTheEvent(t *testing.T) {
	st := storetest.New(t)
	r := newRunner(t, st)
	err := st.TxPgx(bg, func(tx pgx.Tx, _ *db.Queries) error { return r.Publish(bg, tx, Event{}) })
	if err == nil {
		t.Error("an event without a type was published")
	}
	// No subscriber for the type: nothing to do, and no error.
	publish(t, st, r, Event{Type: "nobody.cares"}, true)
	if n := len(jobsOf(t, r, "event")); n != 0 {
		t.Errorf("%d event jobs, want 0", n)
	}
}

func TestSubscribersAreChecked(t *testing.T) {
	st := storetest.New(t)
	ok := func(context.Context, Event) error { return nil }
	tests := map[string][]Subscriber{
		"no name":       {{Types: []string{"a"}, Handle: ok}},
		"same name":     {{Name: "s", Types: []string{"a"}, Handle: ok}, {Name: "s", Types: []string{"b"}, Handle: ok}},
		"no event type": {{Name: "s", Handle: ok}},
		"no handler":    {{Name: "s", Types: []string{"a"}}},
	}
	for name, subs := range tests {
		if _, err := New(st, Config{Subscribers: subs}, slog.New(slog.DiscardHandler)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// Subscribe checks the new subscribers against the ones already there,
	// and keeps them when they are refused.
	r, err := New(st, Config{Subscribers: []Subscriber{{Name: "s", Types: []string{"a"}, Handle: ok}}},
		slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Subscribe(Subscriber{Name: "s", Types: []string{"b"}, Handle: ok}); err == nil {
		t.Error("Subscribe accepted a second subscriber named s")
	}
	if err := r.Subscribe(Subscriber{Name: "t", Types: []string{"b"}, Handle: ok}); err != nil {
		t.Errorf("Subscribe = %v", err)
	}
	if len(r.subscribers) != 2 {
		t.Errorf("%d subscribers, want 2", len(r.subscribers))
	}
}

func TestCleanup(t *testing.T) {
	st := storetest.New(t)
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	old := now.Add(-Retention - time.Hour)
	recent := now.Add(-Retention + time.Hour)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(bg, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var user, org string
	if err := st.Pool().QueryRow(bg,
		`INSERT INTO users (email, name, webauthn_handle, created_at) VALUES ('a@example.com', 'A', 'h', $1) RETURNING id`, old,
	).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool().QueryRow(bg,
		`INSERT INTO organizations (name, kind, created_at) VALUES ('Host', 'host', $1) RETURNING id`, old,
	).Scan(&org); err != nil {
		t.Fatal(err)
	}

	// Sessions, labelled by their user agent. "gone" ones must be deleted.
	session := func(label string, lastSeen, expires time.Time, revoked *time.Time) {
		exec(`INSERT INTO sessions (token_hash, user_id, created_at, last_seen_at, verified_at, expires_at, revoked_at, user_agent)
			VALUES (uuid_send(gen_random_uuid()), $1, $2, $3, $2, $4, $5, $6)`, user, old.Add(-time.Hour), lastSeen, expires, revoked, label)
	}
	session("gone: revoked long ago", recent, now.Add(time.Hour), &old)
	session("gone: expired long ago", old, old, nil)
	session("gone: idle for a month", old, now.Add(time.Hour), nil)
	session("kept: revoked recently", recent, now.Add(time.Hour), &recent)
	session("kept: active", now, now.Add(time.Hour), nil)

	ceremony := func(expires time.Time) {
		exec(`INSERT INTO webauthn_ceremonies (kind, session_data, expires_at) VALUES ('sign_in', '{}', $1)`, expires)
	}
	ceremony(now.Add(-time.Minute))
	ceremony(now.Add(time.Minute))

	invitation := func(email string, expires time.Time, accepted, revoked *time.Time) {
		exec(`INSERT INTO invitations (organization_id, email, role, token_hash, created_at, expires_at, accepted_at, revoked_at)
			VALUES ($1, $2, 'support', uuid_send(gen_random_uuid()), $3, $4, $5, $6)`, org, email, old, expires, accepted, revoked)
	}
	invitation("gone-accepted@example.com", now.Add(time.Hour), &old, nil)
	invitation("gone-revoked@example.com", now.Add(time.Hour), nil, &old)
	invitation("gone-expired@example.com", old, nil, nil)
	invitation("kept-accepted@example.com", now.Add(time.Hour), &recent, nil)
	invitation("kept-open@example.com", now.Add(time.Hour), nil, nil)

	exec(`INSERT INTO setup_tokens (token_hash, expires_at, used_at) VALUES ('a', $1, $2), ('b', $3, NULL), ('c', $4, NULL)`,
		now.Add(time.Hour), old, old, now.Add(time.Hour))
	exec(`INSERT INTO recovery_tokens (token_hash, user_id, created_at, expires_at, used_at)
		VALUES ('a', $1, $2, $3, $2), ('b', $1, $2, $2, NULL), ('c', $1, $4, $5, NULL)`,
		user, old, now.Add(time.Hour), recent, now.Add(time.Hour))
	exec(`INSERT INTO join_tokens (token_hash, created_at, expires_at, used_at, cancelled_at)
		VALUES ('a', $1, $2, $1, NULL), ('b', $1, $2, NULL, $1), ('c', $1, $1, NULL, NULL), ('d', $1, $2, NULL, NULL), ('e', $3, $3, NULL, NULL)`,
		old, now.Add(time.Hour), recent)

	got, err := Cleanup(bg, st, now)
	if err != nil {
		t.Fatal(err)
	}
	want := CleanupResult{Ceremonies: 1, Sessions: 3, SetupTokens: 2, Invitations: 3, RecoveryTokens: 2, JoinTokens: 3}
	if got != want {
		t.Errorf("Cleanup = %+v, want %+v", got, want)
	}

	labels := func(sql string) []string {
		t.Helper()
		rows, err := st.Pool().Query(bg, sql)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, l := range append(labels(`SELECT user_agent FROM sessions`), labels(`SELECT email FROM invitations`)...) {
		if !strings.HasPrefix(l, "kept") {
			t.Errorf("%q was not deleted", l)
		}
	}
	if n := len(labels(`SELECT user_agent FROM sessions`)) + len(labels(`SELECT email FROM invitations`)); n != 4 {
		t.Errorf("%d sessions and invitations left, want 4", n)
	}

	// Running again finds nothing more: the job is safe to repeat.
	again, err := Cleanup(bg, st, now)
	if err != nil {
		t.Fatal(err)
	}
	if again != (CleanupResult{}) {
		t.Errorf("second Cleanup = %+v, want nothing", again)
	}
}

func TestCleanupRunsAtStart(t *testing.T) {
	st := storetest.New(t)
	r, err := New(st, Config{PollInterval: 20 * time.Millisecond}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Start(bg); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Stop(bg) }()

	deadline := time.Now().Add(15 * time.Second)
	for {
		for _, j := range jobsOf(t, r, "cleanup") {
			if j.State != rivertype.JobStateCompleted {
				continue
			}
			var meta struct {
				Output CleanupResult `json:"output"`
			}
			if err := json.Unmarshal(j.Metadata, &meta); err != nil {
				t.Fatalf("metadata %s: %v", j.Metadata, err)
			}
			if !strings.Contains(string(j.Metadata), `"sessions"`) {
				t.Errorf("metadata %s has no recorded output", j.Metadata)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no completed cleanup job after start")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
