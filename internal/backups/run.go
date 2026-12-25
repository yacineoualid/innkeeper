// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const (
	// lookEvery is how often Run looks at the backups, and lookOften how often
	// while one runs.
	lookEvery = 30 * time.Second
	lookOften = 2 * time.Second
	// Nightly backups start between firstHour and lastHour, each project's at a
	// minute of its own.
	firstHour, lastHour = 1, 5
	// A nightly backup that failed is tried again, nightTries times in all,
	// tryAgain apart.
	nightTries = 3
	tryAgain   = time.Hour
	// tidyEvery is how often a repository's unused data is removed, and part of
	// the rest read back.
	tidyEvery = 7 * 24 * time.Hour
	// unknownFor is how long a server may not know a backup that it was asked
	// for, and lostAfter how long it may say nothing of one.
	unknownFor = 2 * time.Minute
	lostAfter  = 24 * time.Hour
	// beforeKept is how long the state before a restore is kept.
	beforeKept = 7 * 24 * time.Hour
	// failedKept is how long failed backups are listed.
	failedKept = 30 * 24 * time.Hour
)

// Default times to keep backups (ADR-0028, decision 6).
const (
	defaultDays, defaultWeeks, defaultMonths = 7, 4, 6
)

// Run has backups made until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		running, err := s.step(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.ErrorContext(ctx, "look at the backups", "error", err)
		}
		wait := lookEvery
		if running {
			wait = lookOften
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-time.After(wait):
		}
	}
}

// step adds the nightly backups that are due, follows those that run, and
// starts one on each server that has none. Then it looks at the restores, and at
// the projects that leave or are gone. It reports whether something goes on.
func (s *Service) step(ctx context.Context) (running bool, err error) {
	q := s.store.Queries()
	p, err := currentPlace(ctx, q)
	if err != nil {
		return false, err
	}
	if p != nil {
		if err := s.addDue(ctx, q); err != nil {
			return false, err
		}
	}
	open, err := q.OpenBackups(ctx)
	if err != nil {
		return false, err
	}
	// busy are the servers on which one runs, and slow those where it takes so
	// long that it is to give way to others: the server ends it once it is
	// asked for another.
	busy, slow := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	var errs []error
	for _, b := range open {
		if why := gone(b); why != "" {
			errs = append(errs, s.failBackup(ctx, b, why))
			continue
		}
		if b.State == stateRunning {
			ended, err := s.follow(ctx, b)
			errs = append(errs, err)
			busy[b.NodeID] = busy[b.NodeID] || !ended
			slow[b.NodeID] = !ended && s.tooSlow(b)
		}
	}
	for _, b := range open {
		if b.State != stateWaiting || busy[b.NodeID] && !slow[b.NodeID] || gone(b) != "" {
			continue
		}
		slow[b.NodeID] = false // one that asks is enough
		if p == nil {
			errs = append(errs, s.failBackup(ctx, b, "There is no place for backups any longer: choose one in Settings."))
			continue
		}
		started, err := s.begin(ctx, b, p)
		errs = append(errs, err)
		busy[b.NodeID] = busy[b.NodeID] || started
	}
	for _, b := range busy {
		running = running || b
	}
	for node, is := range slow {
		busy[node] = busy[node] && !is
	}
	own, err := s.stepOwn(ctx, q, p, len(open) > 0, busy)
	errs = append(errs, err)
	running = running || own
	restoring, err := s.stepRestores(ctx)
	errs = append(errs, err, s.stepLeaving(ctx, q, p))
	deleting, err := s.stepForget(ctx, q)
	errs = append(errs, err, s.tell(ctx))
	return running || restoring || deleting, errors.Join(errs...)
}

// turn is how long a backup may take while others wait on the same server. The
// server has the same limit, and counts from a little later.
const turn = 2*time.Hour + time.Minute

func (s *Service) tooSlow(b db.OpenBackupsRow) bool {
	return b.StartedAt != nil && s.cfg.Now().Sub(*b.StartedAt) > turn
}

// gone says why a backup can no longer be made, or "".
func gone(b db.OpenBackupsRow) string {
	switch {
	case b.RemovedAt != nil:
		return "The project was removed."
	case b.NodeRemovedAt != nil:
		return "The project's server was removed."
	}
	return ""
}

// night returns when a project's backup is due in the night of a day.
func (s *Service) night(account uuid.UUID, day time.Time) time.Time {
	minute := int(binary.BigEndian.Uint16(account[14:])) % ((lastHour - firstHour) * 60)
	y, m, d := day.In(s.cfg.Location).Date()
	return time.Date(y, m, d, firstHour, minute, 0, 0, s.cfg.Location)
}

// lastNight returns when a project's last backup was due.
func (s *Service) lastNight(account uuid.UUID) time.Time {
	now := s.cfg.Now()
	if at := s.night(account, now); !at.After(now) {
		return at
	}
	return s.night(account, now.In(s.cfg.Location).AddDate(0, 0, -1))
}

// nextNight returns when a project's next backup is due.
func (s *Service) nextNight(account uuid.UUID) time.Time {
	now := s.cfg.Now()
	if at := s.night(account, now); at.After(now) {
		return at
	}
	return s.night(account, now.In(s.cfg.Location).AddDate(0, 0, 1))
}

// addDue adds a nightly backup for each project that has none for its last
// night, be it that the night was now, or that the server was off or there was
// no place then. A project that is newer than that waits for its first night.
func (s *Service) addDue(ctx context.Context, q *db.Queries) error {
	accounts, err := q.NightlyBackupAccounts(ctx)
	if err != nil || len(accounts) == 0 {
		return err
	}
	now := s.cfg.Now()
	recent, err := q.NightlyBackupsSince(ctx, now.Add(-49*time.Hour)) // more than any night is ago
	if err != nil {
		return err
	}
	for _, a := range accounts {
		night := s.lastNight(a.ID)
		if a.CreatedAt.After(night) {
			continue
		}
		due, failed := true, 0
		for _, b := range recent {
			if b.AccountID != a.ID || b.CreatedAt.Before(night) {
				continue
			}
			if b.State != stateFailed {
				due = false
				continue
			}
			failed++
			if b.EndedAt != nil && now.Sub(*b.EndedAt) < tryAgain {
				due = false
			}
		}
		if !due || failed >= nightTries {
			continue
		}
		if _, err := q.InsertBackup(ctx, db.InsertBackupParams{AccountID: &a.ID, Kind: kindNightly, Now: now}); err != nil && !store.IsUniqueViolation(err) {
			return err
		}
	}
	return nil
}

// begin has a server start a backup, and reports whether it did. A server that
// is not connected, or busy, is asked again later.
func (s *Service) begin(ctx context.Context, b db.OpenBackupsRow, p *place) (bool, error) {
	req, repository, err := s.request(ctx, b, p)
	var bad *placeError
	switch {
	case errors.As(err, &bad):
		return false, s.failBackup(ctx, b, bad.why)
	case errors.Is(err, nodes.ErrOffline), errors.Is(err, nodes.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return false, nil
	case err != nil:
		return false, errors.Join(err, s.failBackup(ctx, b, "The control plane could not prepare the backup; its log says why."))
	}
	q := s.store.Queries()
	if n, err := q.ClaimBackup(ctx, db.ClaimBackupParams{ID: b.ID, RepositoryID: &repository, Now: s.cfg.Now()}); err != nil || n == 0 {
		return false, err
	}
	return s.launch(ctx, b, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartBackup{StartBackup: req}})
}

// launch asks a server to start a backup that was claimed, and reports whether
// it did.
func (s *Service) launch(ctx context.Context, b db.OpenBackupsRow, req *agentv1.AgentRequest) (bool, error) {
	resp, err := s.cfg.Ask(ctx, b.NodeID, req, nodes.MaxRequestTimeout/2)
	code := resp.GetError().GetCode()
	switch {
	case errors.Is(err, nodes.ErrOffline), errors.Is(err, nodes.ErrBusy), code == agentv1.AgentError_CODE_BUSY:
		_, err := s.store.Queries().ReleaseBackup(ctx, b.ID)
		return false, err
	case err != nil:
		// It may have started all the same: follow finds out.
		return true, nil //nolint:nilerr // see above
	case code == agentv1.AgentError_CODE_UNSUPPORTED:
		return false, s.failBackup(ctx, b, agentTooOld)
	case resp.GetError() != nil:
		return false, s.failBackup(ctx, b, resp.GetError().GetMessage())
	}
	s.log.InfoContext(ctx, "a backup started", "backup", b.ID, "account", b.AccountName, "kind", b.Kind)
	return true, nil
}

// request prepares what the server is asked, and the repository's row.
func (s *Service) request(ctx context.Context, b db.OpenBackupsRow, p *place) (*agentv1.StartBackupRequest, uuid.UUID, error) {
	var row db.BackupPlace
	var repo db.BackupRepository
	var configuration []byte
	var forget []string
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		var err error
		if row, err = s.present(ctx, q, p); err != nil {
			return err
		}
		repo, err = q.FindBackupRepository(ctx, db.FindBackupRepositoryParams{AccountID: b.AccountID, PlaceID: row.ID})
		if store.IsNotFound(err) {
			id := uuid.New()
			var sealed []byte
			if sealed, err = s.cfg.Keyring.Seal([]byte(newPassword()), repositoryAAD(id)); err != nil {
				return err
			}
			repo, err = q.InsertBackupRepository(ctx, db.InsertBackupRepositoryParams{ID: id, AccountID: &b.AccountID, PlaceID: row.ID, PasswordSealed: sealed, Now: s.cfg.Now()})
		}
		if err != nil {
			return err
		}
		if b.Kind != kindBefore {
			if forget, err = q.OldBackupsBeforeRestores(ctx, db.OldBackupsBeforeRestoresParams{RepositoryID: &repo.ID, Before: s.cfg.Now().Add(-beforeKept)}); err != nil {
				return err
			}
		}
		configuration, err = projectConfiguration(ctx, q, b.AccountID, s.cfg.Now())
		return err
	})
	if err != nil {
		return nil, uuid.Nil, err
	}
	spec, err := s.triedSpec(ctx, b.NodeID, row)
	if err != nil {
		return nil, uuid.Nil, err
	}
	password, err := s.cfg.Keyring.Open(repo.PasswordSealed, repositoryAAD(repo.ID))
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("open the repository's password: %w", err)
	}
	req := &agentv1.StartBackupRequest{
		Id: b.ID.String(), Account: b.AccountName, Repository: b.AccountID.String(), Place: spec, Password: string(password),
		Configuration: configuration, Nightly: b.Kind == kindNightly, Keep: retention(p.answers.GetKeep()),
		BeforeRestore: b.Kind == kindBefore, Forget: forget,
	}
	// At night, when there is time for it; by day only if there is no night.
	if b.Kind == kindNightly || b.Kind == kindManual && !b.NightlyBackups {
		req.Prune, req.CheckPart = s.tidying(repo)
	}
	return req, repo.ID, nil
}

// tidying says whether it is time to remove a repository's old data, and which
// part of it to read back; 0 for none.
func (s *Service) tidying(repo db.BackupRepository) (prune bool, checkPart uint32) {
	since := func(at *time.Time) time.Duration {
		if at == nil {
			at = &repo.CreatedAt
		}
		return s.cfg.Now().Sub(*at)
	}
	if since(repo.CheckedAt) >= tidyEvery {
		checkPart = uint32(repo.CheckedPart%10 + 1) //nolint:gosec // 1 to 10
	}
	return since(repo.PrunedAt) >= tidyEvery, checkPart
}

// retention is how long backups are kept, with the defaults for what is unset.
func retention(k *setupv1.BackupRetention) *agentv1.BackupRetention {
	if k.GetDays() == 0 {
		return &agentv1.BackupRetention{Days: defaultDays, Weeks: defaultWeeks, Months: defaultMonths}
	}
	return &agentv1.BackupRetention{Days: k.GetDays(), Weeks: k.GetWeeks(), Months: k.GetMonths()}
}

// follow asks how a backup does, and reports whether it ended.
func (s *Service) follow(ctx context.Context, b db.OpenBackupsRow) (bool, error) {
	account := b.AccountName
	if b.AccountID == uuid.Nil {
		account = "" // Innkeeper itself
	}
	resp, err := s.cfg.Ask(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadBackup{
		ReadBackup: &agentv1.ReadBackupRequest{Id: b.ID.String(), Account: account},
	}}, 0)
	ago := s.cfg.Now().Sub(*b.StartedAt)
	if err != nil || resp.GetReadBackup() == nil {
		switch {
		case resp.GetError().GetCode() == agentv1.AgentError_CODE_NOT_FOUND && ago > unknownFor:
			return true, s.failBackup(ctx, b, "The server knows nothing of the backup: it was probably interrupted.")
		case ago > lostAfter:
			return true, s.failBackup(ctx, b, "The server has not said for a day what became of the backup.")
		}
		return false, nil // asked again soon
	}
	r := resp.GetReadBackup().GetResult()
	if r == nil {
		return false, nil
	}
	return true, s.finish(ctx, b, r)
}

func (s *Service) failBackup(ctx context.Context, b db.OpenBackupsRow, why string) error {
	return s.finish(ctx, b, &agentv1.BackupResult{Problem: why})
}

// finish writes down what came of a backup, and which others are gone since.
func (s *Service) finish(ctx context.Context, b db.OpenBackupsRow, r *agentv1.BackupResult) error {
	state, problem := stateSucceeded, r.GetMissing()
	switch {
	case r.GetProblem() != "" || r.GetSnapshot() == "":
		state, problem = stateFailed, r.GetProblem()
		if problem == "" {
			problem = "The server did not say what became of the backup."
		}
	case problem != "":
		state = stateIncomplete
	}
	problem = sentence(problem)
	now := s.cfg.Now()
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		done := db.FinishBackupParams{ID: b.ID, State: state, Problem: problem, Now: now}
		if state != stateFailed {
			done.Snapshot, done.WhileRunning = r.GetSnapshot(), r.GetWhileRunning()
			done.Files, done.Bytes, done.AddedBytes = int64(r.GetFiles()), int64(r.GetBytes()), int64(r.GetAddedBytes()) //nolint:gosec // sizes
		}
		if n, err := q.FinishBackup(ctx, done); err != nil || n == 0 {
			return err
		}
		account := &b.AccountID
		if b.AccountID == uuid.Nil {
			account = nil // Innkeeper itself
		}
		if _, err := q.DeleteOldFailedBackups(ctx, db.DeleteOldFailedBackupsParams{AccountID: account, Before: now.Add(-failedKept)}); err != nil {
			return err
		}
		if state == stateFailed || b.RepositoryID == nil {
			return nil
		}
		repo := *b.RepositoryID
		if stored := r.GetStoredBytes(); stored > 0 {
			if err := q.SetBackupRepositoryStored(ctx, db.SetBackupRepositoryStoredParams{ID: repo, StoredBytes: int64(stored)}); err != nil { //nolint:gosec // a size
				return err
			}
		}
		if r.GetPruned() {
			if err := q.SetBackupRepositoryPruned(ctx, db.SetBackupRepositoryPrunedParams{ID: repo, Now: now}); err != nil {
				return err
			}
		}
		if r.GetChecked() {
			if err := q.SetBackupRepositoryChecked(ctx, db.SetBackupRepositoryCheckedParams{ID: repo, Damage: sentence(r.GetDamage()), Now: now}); err != nil {
				return err
			}
		}
		if there := r.GetSnapshots().GetIds(); len(there) > 0 {
			return s.settle(ctx, q, repo, there, r.GetRemoved())
		}
		return nil
	})
	if err != nil {
		return err
	}
	level := s.log.InfoContext
	if state != stateSucceeded || r.GetDamage() != "" {
		level = s.log.WarnContext
	}
	level(ctx, "a backup ended", "backup", b.ID, "account", b.AccountName, "state", state, "problem", problem, "damage", r.GetDamage())
	return nil
}

// goneKept is how long a backup stays listed that somebody else removed, and
// goneTold how long that is told. A bucket keeps old versions for 30 days if it
// is set up as the guide says, so it may come back until then.
const (
	goneKept = 30 * 24 * time.Hour
	goneTold = 7 * 24 * time.Hour
)

// settle has the list of a repository's backups say what is there. What the
// server removed itself, as it was old, is not listed any longer. What else is
// not there, somebody else removed: a thief who has the key of the bucket, or
// the administrator by hand. That is told, and not taken for well.
func (s *Service) settle(ctx context.Context, q *db.Queries, repo uuid.UUID, there []string, removed *agentv1.SnapshotList) error {
	if removed == nil { // an older agent does not say what it removed
		_, err := q.DeleteGoneBackups(ctx, db.DeleteGoneBackupsParams{RepositoryID: &repo, Snapshots: there})
		return err
	}
	now := s.cfg.Now()
	if _, err := q.DeleteRemovedBackups(ctx, db.DeleteRemovedBackupsParams{RepositoryID: &repo, Removed: removed.GetIds(), Before: now.Add(-goneKept)}); err != nil {
		return err
	}
	n, err := q.MarkGoneBackups(ctx, db.MarkGoneBackupsParams{RepositoryID: &repo, Snapshots: there, Now: now})
	if n > 0 {
		s.log.WarnContext(ctx, "backups are gone from their place, or there again, and Innkeeper did not do that", "repository", repo, "backups", n)
	}
	return err
}

// sentence turns an agent's message into one.
func sentence(msg string) string {
	if msg == "" {
		return ""
	}
	r := []rune(msg)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] -= 'a' - 'A'
	}
	if last := r[len(r)-1]; last != '.' && last != '!' && last != '?' {
		r = append(r, '.')
	}
	return string(r)
}

// configurationFormat is raised when the form of a project's configuration in
// its backups changes in a way that readers must know.
const configurationFormat = 1

// projectConfiguration is what a project's backups have of it beside its
// files: its rows in Innkeeper's database, by table, so that it can be made
// again. Secrets in them stay sealed with this installation's key.
func projectConfiguration(ctx context.Context, q *db.Queries, account uuid.UUID, now time.Time) ([]byte, error) {
	rows, err := q.ProjectConfiguration(ctx, account)
	if err != nil {
		return nil, fmt.Errorf("read the project's configuration: %w", err)
	}
	tables := map[string][]json.RawMessage{}
	for _, r := range rows {
		tables[r.TableName] = append(tables[r.TableName], r.Content)
	}
	return json.MarshalIndent(struct {
		Format    int                          `json:"format"`
		Innkeeper string                       `json:"innkeeper"`
		MadeAt    time.Time                    `json:"made_at"`
		Tables    map[string][]json.RawMessage `json:"tables"`
	}{configurationFormat, version.Version, now.UTC(), tables}, "", " ")
}
