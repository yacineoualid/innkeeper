// SPDX-License-Identifier: AGPL-3.0-only

package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/riverqueue/river"

	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

const (
	// CleanupInterval is how often housekeeping runs.
	CleanupInterval = time.Hour
	// Retention is how long ended sessions and used, cancelled or expired
	// links stay in the database. The audit log keeps their history.
	Retention = 30 * 24 * time.Hour
)

// CleanupArgs is the periodic housekeeping job.
type CleanupArgs struct{}

func (CleanupArgs) Kind() string { return "cleanup" }

// zonesKept is for how long a removed zone is known, so that its domain goes on
// being its owner's (ADR-0036, decision 13).
const zonesKept = 30 * 24 * time.Hour

// CleanupResult counts the rows that housekeeping deleted.
type CleanupResult struct {
	Ceremonies     int64 `json:"ceremonies"`
	Sessions       int64 `json:"sessions"`
	SetupTokens    int64 `json:"setup_tokens"`
	Invitations    int64 `json:"invitations"`
	RecoveryTokens int64 `json:"recovery_tokens"`
	SignInLinks    int64 `json:"sign_in_links"`
	JoinTokens     int64 `json:"join_tokens"`
	Zones          int64 `json:"zones"`
}

// Cleanup deletes expired sign-in attempts at once, and sessions and links
// that ended more than Retention before now, in one transaction.
func Cleanup(ctx context.Context, st *store.Store, now time.Time) (CleanupResult, error) {
	var r CleanupResult
	before := now.Add(-Retention)
	err := st.Tx(ctx, func(q *db.Queries) error {
		var err error
		if r.Ceremonies, err = q.CleanupCeremonies(ctx, now); err != nil {
			return err
		}
		if r.Sessions, err = q.CleanupSessions(ctx, before); err != nil {
			return err
		}
		if r.SetupTokens, err = q.CleanupSetupTokens(ctx, before); err != nil {
			return err
		}
		if r.Invitations, err = q.CleanupInvitations(ctx, before); err != nil {
			return err
		}
		if r.RecoveryTokens, err = q.CleanupRecoveryTokens(ctx, before); err != nil {
			return err
		}
		if r.SignInLinks, err = q.CleanupSignInLinks(ctx, before); err != nil {
			return err
		}
		if r.JoinTokens, err = q.CleanupJoinTokens(ctx, before); err != nil {
			return err
		}
		r.Zones, err = q.CleanupZones(ctx, now.Add(-zonesKept))
		return err
	})
	if err != nil {
		return CleanupResult{}, fmt.Errorf("clean up expired rows: %w", err)
	}
	return r, nil
}

type cleanupWorker struct {
	river.WorkerDefaults[CleanupArgs]
	runner *Runner
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	r, err := Cleanup(ctx, w.runner.store, w.runner.now())
	if err != nil {
		return err
	}
	w.runner.log.InfoContext(ctx, "housekeeping done",
		"ceremonies", r.Ceremonies, "sessions", r.Sessions, "setup_tokens", r.SetupTokens,
		"invitations", r.Invitations, "recovery_tokens", r.RecoveryTokens, "sign_in_links", r.SignInLinks, "join_tokens", r.JoinTokens, "zones", r.Zones)
	// The Jobs page shows what each run removed.
	return river.RecordOutput(ctx, r)
}
