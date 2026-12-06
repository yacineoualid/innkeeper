// SPDX-License-Identifier: AGPL-3.0-only

package audit

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/store/storetest"
)

func appendEvents(t *testing.T, s *store.Store, n int) {
	t.Helper()
	ctx := context.Background()
	user := uuid.New()
	ip := netip.MustParseAddr("::ffff:203.0.113.7") // stored unmapped
	now := time.Date(2026, 12, 6, 10, 0, 0, 123456789, time.UTC)
	for i := range n {
		err := s.Tx(ctx, func(q *db.Queries) error {
			_, err := Append(ctx, q, now.Add(time.Duration(i)*time.Second), Event{
				Action:      ActionSignIn,
				ActorUserID: &user,
				ActorIP:     &ip,
				TargetType:  "user",
				TargetID:    user.String(),
				Details:     map[string]string{"b": "<2>", "a": "1"},
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// An event with no actor, IP or details.
	if err := s.Tx(ctx, func(q *db.Queries) error {
		_, err := Append(ctx, q, now, Event{Action: ActionSignInFailed})
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAppendAndVerify(t *testing.T) {
	s := storetest.New(t)
	appendEvents(t, s, 3)

	n, err := Verify(context.Background(), s.Queries())
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if n != 4 {
		t.Errorf("Verify() checked %d events, want 4", n)
	}
}

func TestAppendRequiresAction(t *testing.T) {
	s := storetest.New(t)
	err := s.Tx(context.Background(), func(q *db.Queries) error {
		_, err := Append(context.Background(), q, time.Now(), Event{})
		return err
	})
	if err == nil {
		t.Fatal("Append accepted an event without an action")
	}
}

func TestDatabaseRejectsChanges(t *testing.T) {
	s := storetest.New(t)
	appendEvents(t, s, 1)
	ctx := context.Background()
	for _, stmt := range []string{
		"UPDATE audit_events SET action = 'x'",
		"DELETE FROM audit_events",
		"TRUNCATE audit_events",
	} {
		_, err := s.Pool().Exec(ctx, stmt)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: error = %v, want append-only error", stmt, err)
		}
	}
}

func TestVerifyFindsTampering(t *testing.T) {
	tests := []struct {
		name, stmt string
		wantID     int64
	}{
		{"changed action", "UPDATE audit_events SET action = 'auth.sign_out' WHERE id = 2", 2},
		{"changed details", `UPDATE audit_events SET details = '{"a": "9", "b": "<2>"}' WHERE id = 3`, 3},
		{"removed event", "DELETE FROM audit_events WHERE id = 2", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := storetest.New(t)
			appendEvents(t, s, 3)
			ctx := context.Background()
			// The table owner can switch the trigger off; a database
			// superuser could too. The chain still shows the change.
			for _, stmt := range []string{
				"ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_change",
				tt.stmt,
				"ALTER TABLE audit_events ENABLE TRIGGER audit_events_no_change",
			} {
				if _, err := s.Pool().Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			_, err := Verify(ctx, s.Queries())
			var broken *BrokenChainError
			if !errors.As(err, &broken) {
				t.Fatalf("Verify() error = %v, want BrokenChainError", err)
			}
			if broken.EventID != tt.wantID {
				t.Errorf("broken at event %d, want %d", broken.EventID, tt.wantID)
			}
		})
	}
}
