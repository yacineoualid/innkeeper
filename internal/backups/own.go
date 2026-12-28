// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// Backups of Innkeeper itself (ADR-0028, decision 11): its database, its key,
// the server's settings and identity, and the projects' repositories with their
// passwords. In the database they are those without an account.

const (
	// ownName is what they are called where projects have their name.
	ownName = "Innkeeper itself"
	// ownMinute is when they are made, after lastHour: the night's backups of
	// projects are over then, and a new project has its password.
	ownMinute = 30
)

// ownNight returns when Innkeeper itself is backed up on a day.
func (s *Service) ownNight(day time.Time) time.Time {
	y, m, d := day.In(s.cfg.Location).Date()
	return time.Date(y, m, d, lastHour, ownMinute, 0, 0, s.cfg.Location)
}

func (s *Service) lastOwnNight() time.Time {
	now := s.cfg.Now()
	if at := s.ownNight(now); !at.After(now) {
		return at
	}
	return s.ownNight(now.In(s.cfg.Location).AddDate(0, 0, -1))
}

func (s *Service) nextOwnNight() time.Time {
	now := s.cfg.Now()
	if at := s.ownNight(now); at.After(now) {
		return at
	}
	return s.ownNight(now.In(s.cfg.Location).AddDate(0, 0, 1))
}

// stepOwn does for Innkeeper itself what step does for projects. others says
// that backups of projects wait or run, and busy on which servers one runs.
func (s *Service) stepOwn(ctx context.Context, q *db.Queries, p *place, others bool, busy map[uuid.UUID]bool) (running bool, err error) {
	if s.cfg.DumpDatabase == nil {
		return false, nil
	}
	if p != nil {
		if err := s.addOwnDue(ctx, q, p, others); err != nil {
			return false, err
		}
	}
	row, err := q.OpenOwnBackup(ctx)
	if store.IsNotFound(err) {
		s.clearHandover() // if the control plane was cut short
		return false, nil
	}
	if err != nil {
		return false, err
	}
	b := db.OpenBackupsRow{ID: row.ID, RepositoryID: row.RepositoryID, Kind: row.Kind, State: row.State, StartedAt: row.StartedAt, AccountName: ownName}
	servers, err := q.ControlNodes(ctx)
	switch {
	case err != nil:
		return false, err
	case len(servers) == 0:
		return false, s.failBackup(ctx, b, "No server has the control plane's role.")
	}
	b.NodeID = servers[0].ID
	if b.State == stateRunning {
		ended, err := s.follow(ctx, b)
		if ended {
			s.clearHandover()
		}
		return !ended, err
	}
	if p == nil {
		return false, s.failBackup(ctx, b, "There is no place for backups any longer: choose one in Settings.")
	}
	if busy[b.NodeID] {
		return false, nil
	}
	// Copying the database is not for nothing: is the server there?
	if _, err := s.cfg.Ask(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadBackup{
		ReadBackup: &agentv1.ReadBackupRequest{Id: b.ID.String()},
	}}, 0); errors.Is(err, nodes.ErrOffline) {
		return false, nil
	}
	started, err := s.beginOwn(ctx, b, p)
	if !started {
		s.clearHandover()
	}
	return started, err
}

// addOwnDue adds a backup of Innkeeper itself if there is none for the last
// night, none in the present place, or none that has the password of a new
// project's repository. The last waits until the backups of projects are over.
func (s *Service) addOwnDue(ctx context.Context, q *db.Queries, p *place, others bool) error {
	now, night := s.cfg.Now(), s.lastOwnNight()
	recent, err := q.OwnBackupsSince(ctx, now.Add(-49*time.Hour))
	if err != nil {
		return err
	}
	var last time.Time
	failed := 0
	for _, b := range recent {
		switch {
		case b.State == stateWaiting || b.State == stateRunning:
			return nil
		case b.State != stateFailed:
			if b.CreatedAt.After(last) {
				last = b.CreatedAt
			}
		case !b.CreatedAt.Before(night):
			failed++
			if b.EndedAt != nil && now.Sub(*b.EndedAt) < tryAgain {
				return nil
			}
		}
	}
	if failed >= nightTries {
		return nil
	}
	due := last.Before(night)
	if !due {
		here := false
		if p.row != nil {
			_, err := q.FindOwnBackupRepository(ctx, p.row.ID)
			if err != nil && !store.IsNotFound(err) {
				return err
			}
			here = err == nil
		}
		newest, err := q.NewestProjectRepository(ctx)
		if err != nil {
			return err
		}
		due = !here || newest.After(last) && !others
	}
	if !due {
		return nil
	}
	_, err = q.InsertBackup(ctx, db.InsertBackupParams{Kind: kindNightly, Now: now})
	if store.IsUniqueViolation(err) {
		return nil
	}
	return err
}

// ownRepository returns the one of Innkeeper itself in the present place, and
// the recovery key, which opens it. What is missing is made.
func (s *Service) ownRepository(ctx context.Context, q *db.Queries, p *place) (db.BackupRepository, db.BackupPlace, string, error) {
	var repo db.BackupRepository
	row, err := s.present(ctx, q, p)
	if err != nil {
		return repo, row, "", err
	}
	key, err := s.recoveryKey(ctx, q)
	if err != nil {
		return repo, row, "", err
	}
	repo, err = q.FindOwnBackupRepository(ctx, row.ID)
	if store.IsNotFound(err) {
		id := uuid.New()
		sealed, err := s.cfg.Keyring.Seal([]byte(key), repositoryAAD(id))
		if err != nil {
			return repo, row, "", err
		}
		repo, err = q.InsertBackupRepository(ctx, db.InsertBackupRepositoryParams{ID: id, PlaceID: row.ID, PasswordSealed: sealed, Now: s.cfg.Now()})
		return repo, row, key, err
	}
	return repo, row, key, err
}

var recoveryKeyAAD = []byte("innkeeper/backups/recovery-key")

// recoveryKey returns the installation's recovery key. It is made the first
// time, and is the same in every place.
func (s *Service) recoveryKey(ctx context.Context, q *db.Queries) (string, error) {
	row, err := q.GetRecoveryKey(ctx)
	if store.IsNotFound(err) {
		var sealed []byte
		if sealed, err = s.cfg.Keyring.Seal([]byte(ownbackup.NewKey()), recoveryKeyAAD); err != nil {
			return "", err
		}
		if err := q.InsertRecoveryKey(ctx, db.InsertRecoveryKeyParams{Sealed: sealed, Now: s.cfg.Now()}); err != nil {
			return "", err
		}
		row, err = q.GetRecoveryKey(ctx) // another may have been faster
	}
	if err != nil {
		return "", fmt.Errorf("read the recovery key: %w", err)
	}
	key, err := s.cfg.Keyring.Open(row.Sealed, recoveryKeyAAD)
	if err != nil {
		return "", fmt.Errorf("open the recovery key: %w", err)
	}
	return string(key), nil
}

// beginOwn has the control plane's server start a backup of Innkeeper itself,
// and reports whether it did.
func (s *Service) beginOwn(ctx context.Context, b db.OpenBackupsRow, p *place) (bool, error) {
	req, repo, err := s.requestOwn(ctx, b, p)
	var bad *placeError
	switch {
	case errors.As(err, &bad):
		return false, s.failBackup(ctx, b, bad.why)
	case errors.Is(err, nodes.ErrOffline), errors.Is(err, nodes.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return false, nil
	case err != nil:
		return false, errors.Join(err, s.failBackup(ctx, b, "The control plane could not prepare the backup: "+err.Error()))
	}
	if n, err := s.store.Queries().ClaimBackup(ctx, db.ClaimBackupParams{ID: b.ID, RepositoryID: &repo, Now: s.cfg.Now()}); err != nil || n == 0 {
		return false, err
	}
	b.RepositoryID = &repo
	return s.launch(ctx, b, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartOwnBackup{StartOwnBackup: req}})
}

func (s *Service) requestOwn(ctx context.Context, b db.OpenBackupsRow, p *place) (*agentv1.StartOwnBackupRequest, uuid.UUID, error) {
	var repo db.BackupRepository
	var row db.BackupPlace
	var key string
	err := s.store.Tx(ctx, func(q *db.Queries) (err error) {
		repo, row, key, err = s.ownRepository(ctx, q, p)
		return err
	})
	if err != nil {
		return nil, uuid.Nil, err
	}
	spec, err := s.triedSpec(ctx, b.NodeID, row)
	if err != nil {
		return nil, uuid.Nil, err
	}
	// The repository is in the database by now, and so in its copy: a control
	// plane that is put back goes on with it.
	if err := s.handOver(ctx, b.ID, repositoryAt(row.Kind, row.Directory, row.Endpoint, row.Bucket, ownbackup.Folder(repo.ID.String()))); err != nil {
		return nil, uuid.Nil, err
	}
	req := &agentv1.StartOwnBackupRequest{
		Id: b.ID.String(), Repository: repo.ID.String(), Place: spec, Password: key, Nightly: b.Kind == kindNightly, Keep: retention(p.answers.GetKeep()),
	}
	if b.Kind == kindNightly {
		req.Prune, req.CheckPart = s.tidying(repo)
	}
	return req, repo.ID, nil
}

// handOver leaves the control plane's part of a backup for the agent, which
// adds the server's. It goes as soon as the backup ended. repository is where
// the backup goes.
func (s *Service) handOver(ctx context.Context, id uuid.UUID, repository string) error {
	s.clearHandover()
	dir := filepath.Join(s.cfg.HandoverDir, id.String())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := s.cfg.DumpDatabase(ctx, filepath.Join(dir, ownbackup.DatabaseFile)); err != nil {
		return err
	}
	key, err := os.ReadFile(s.cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("read the key-encryption key: %w", err)
	}
	q := s.store.Queries()
	rows, err := q.AllBackupRepositories(ctx)
	if err != nil {
		return err
	}
	list := ownbackup.Repositories{Format: ownbackup.Format, Repositories: []ownbackup.Repository{}}
	for _, r := range rows {
		a, err := s.access(db.ProjectBackupRepositoriesRow(r))
		if err != nil {
			return err
		}
		list.Repositories = append(list.Repositories, ownbackup.Repository{
			Project: a.Project, ProjectID: r.AccountID.String(), Removed: a.Removed, Repository: a.Repository, Password: a.Password, AccessKeyID: a.AccessKeyID,
		})
	}
	repositories, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return err
	}
	about, err := s.installation(ctx, q)
	if err != nil {
		return err
	}
	about.Repository = repository
	installation, err := json.MarshalIndent(about, "", " ")
	if err != nil {
		return err
	}
	for name, body := range map[string][]byte{
		ownbackup.KeyFile: key, ownbackup.RepositoriesFile: repositories, ownbackup.InstallationFile: installation, ownbackup.ReadmeFile: []byte(readme),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// installation says what a restore must know before it changes anything.
func (s *Service) installation(ctx context.Context, q *db.Queries) (ownbackup.Installation, error) {
	out := ownbackup.Installation{
		Format: ownbackup.Format, Innkeeper: version.Version, PublicURL: s.cfg.PublicURL, MadeAt: s.cfg.Now().UTC().Truncate(time.Second), Projects: []ownbackup.Project{},
	}
	var err error
	if out.Database, err = store.Newest(); err != nil {
		return out, err
	}
	servers, err := q.ControlNodes(ctx)
	if err != nil {
		return out, err
	}
	if len(servers) > 0 {
		out.Server, out.ServerID = servers[0].Name, servers[0].ID.String()
	}
	projects, err := q.LiveProjects(ctx)
	for _, p := range projects {
		out.Projects = append(out.Projects, ownbackup.Project{ID: p.ID.String(), Name: p.Name, UID: uint32(p.Uid), ServerID: p.NodeID.String()}) //nolint:gosec // from the reserved range
	}
	return out, err
}

// clearHandover removes what was left for the agent: the key and all passwords.
func (s *Service) clearHandover() {
	if err := os.RemoveAll(s.cfg.HandoverDir); err != nil {
		s.log.Error("remove what was gathered for a backup of Innkeeper itself", "error", err)
	}
}

// serverName is what the control plane's server is called.
func (s *Service) serverName(ctx context.Context, q *db.Queries) string {
	servers, err := q.ControlNodes(ctx)
	if err != nil || len(servers) == 0 {
		return ""
	}
	return servers[0].Name
}

// ownStanding is how the backups of Innkeeper itself stand, as BackupStandings
// has it for projects.
func (s *Service) ownStanding(ctx context.Context, q *db.Queries, p *place) (db.BackupStandingsRow, error) {
	params := db.OwnBackupStandingParams{Since: s.cfg.Now(), GoneSince: s.cfg.Now().Add(-goneTold)}
	if p.row != nil {
		params.PlaceID, params.Since = p.row.ID, p.row.CreatedAt
	}
	row, err := q.OwnBackupStanding(ctx, params)
	row.Name = ownName
	return db.BackupStandingsRow(row), err
}

// GetOwnBackup returns how Innkeeper itself is backed up.
func (s *Service) GetOwnBackup(ctx context.Context, _ *backupv1.GetOwnBackupRequest) (*backupv1.GetOwnBackupResponse, error) {
	q := s.store.Queries()
	out := &backupv1.GetOwnBackupResponse{}
	rows, err := q.ListOwnBackups(ctx)
	if err != nil {
		return nil, s.fail(ctx, "list backups", err)
	}
	for _, r := range rows {
		out.Backups = append(out.Backups, backupMessage(db.ListBackupsRow(r)))
	}
	p, err := currentPlace(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the place for backups", err)
	}
	var repo uuid.UUID
	if p != nil {
		out.Place, out.NextAt = p.message(), timestamppb.New(s.nextOwnNight())
	}
	if p != nil && p.row != nil {
		r, err := q.FindOwnBackupRepository(ctx, p.row.ID)
		if err != nil && !store.IsNotFound(err) {
			return nil, s.fail(ctx, "read the repository", err)
		}
		repo, out.StoredBytes, out.Damage = r.ID, uint64(r.StoredBytes), r.Damage //nolint:gosec // a size
	}
	key, err := q.GetRecoveryKey(ctx)
	if err != nil && !store.IsNotFound(err) {
		return nil, s.fail(ctx, "read who has the recovery kit", err)
	}
	if err == nil && key.KitAt != nil {
		out.KitTakenAt, out.KitTakenBy = timestamppb.New(*key.KitAt), key.KitByName
		out.KitOutdated = p != nil && (key.KitRepositoryID == nil || *key.KitRepositoryID != repo)
	}
	return out, nil
}

// StartOwnBackup adds a backup of Innkeeper itself that somebody asked for.
func (s *Service) StartOwnBackup(ctx context.Context, _ *backupv1.StartOwnBackupRequest) (*backupv1.StartOwnBackupResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	if s.cfg.DumpDatabase == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "this control plane does not back itself up")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var made db.Backup
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		if place, err := currentPlace(ctx, q); err != nil {
			return err
		} else if place == nil {
			return errNoPlace
		}
		var err error
		made, err = q.InsertBackup(ctx, db.InsertBackupParams{Kind: kindManual, CreatedBy: &p.UserID, Now: now})
		if store.IsUniqueViolation(err) {
			return connect.NewError(connect.CodeFailedPrecondition, "Innkeeper is being backed up already")
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionOwnBackupStarted, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "backup", TargetID: made.ID.String(),
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "start a backup", err)
	}
	s.Wake()
	return &backupv1.StartOwnBackupResponse{Backup: &backupv1.Backup{
		Id: made.ID.String(), Kind: kinds[made.Kind], State: states[made.State], CreatedAt: timestamppb.New(made.CreatedAt),
	}}, nil
}

// BackUpFirst adds a backup of Innkeeper itself before somebody updates it, or
// returns the one that goes on; nil without a place for backups. Wake starts it.
func (s *Service) BackUpFirst(ctx context.Context, q *db.Queries, by uuid.UUID) (*uuid.UUID, error) {
	if p, err := currentPlace(ctx, q); err != nil || p == nil || s.cfg.DumpDatabase == nil {
		return nil, err
	}
	open, err := q.OpenOwnBackup(ctx)
	if err == nil {
		return &open.ID, nil
	}
	if !store.IsNotFound(err) {
		return nil, err
	}
	made, err := q.InsertBackup(ctx, db.InsertBackupParams{Kind: kindManual, CreatedBy: &by, Now: s.cfg.Now()})
	return &made.ID, err
}

// Ended reports whether a backup is over, and what is wrong with it. One that
// is gone is over too.
func (s *Service) Ended(ctx context.Context, id uuid.UUID) (ended bool, problem string, err error) {
	b, err := s.store.Queries().GetBackup(ctx, id)
	switch {
	case store.IsNotFound(err):
		return true, "", nil
	case err != nil:
		return false, "", err
	case b.State == stateSucceeded:
		return true, "", nil
	}
	return b.State != stateWaiting && b.State != stateRunning, b.Problem, nil
}

// GetRecoveryKit returns the recovery kit to an owner.
func (s *Service) GetRecoveryKit(ctx context.Context, _ *backupv1.GetRecoveryKitRequest) (*backupv1.GetRecoveryKitResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip := auth.PeerAddr(ctx)
	name, kit, err := s.RecoveryKit(ctx, KitFor{UserID: &p.UserID, Name: p.Name, IP: &ip})
	if err != nil {
		return nil, s.fail(ctx, "make the recovery kit", err)
	}
	return &backupv1.GetRecoveryKitResponse{FileName: name, Content: kit}, nil
}

// KitFor is who takes a recovery kit: nobody that is known on the command line.
type KitFor struct {
	UserID *uuid.UUID
	Name   string
	IP     *netip.Addr
}

// RecoveryKit returns the recovery kit, a text file, and its name. That it was
// taken is written down.
func (s *Service) RecoveryKit(ctx context.Context, who KitFor) (name, kit string, err error) {
	if s.cfg.Keyring == nil {
		return "", "", errors.New("no key-encryption key to open the recovery key with")
	}
	now := s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		p, err := currentPlace(ctx, q)
		if err != nil {
			return err
		}
		if p == nil {
			return errNoPlace
		}
		repo, row, key, err := s.ownRepository(ctx, q, p)
		var bad *placeError
		if errors.As(err, &bad) {
			return connect.NewError(connect.CodeFailedPrecondition, bad.why)
		}
		if err != nil {
			return err
		}
		if err := q.SetRecoveryKitTaken(ctx, db.SetRecoveryKitTakenParams{UserID: who.UserID, RepositoryID: &repo.ID, Now: now}); err != nil {
			return err
		}
		server := s.serverName(ctx, q)
		name = "innkeeper-recovery-kit-" + cmp.Or(server, "server") + "-" + now.In(s.cfg.Location).Format("2006-01-02") + ".txt"
		var status *db.StatusPlace
		if p, err := q.GetStatusPlace(ctx); err == nil {
			status = &p
		} else if !store.IsNotFound(err) {
			return err
		}
		kit = recoveryKit(kitFacts{
			url: s.cfg.PublicURL, server: server, at: now.In(s.cfg.Location), by: who.Name, key: key, place: row, status: status,
			repository: repositoryAt(row.Kind, row.Directory, row.Endpoint, row.Bucket, ownbackup.Folder(repo.ID.String())),
		})
		details := map[string]string{"place": placeName(row.Kind, row.Directory, row.Endpoint, row.Bucket)}
		if who.UserID == nil {
			details["source"] = "cli"
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionRecoveryKitTaken, ActorUserID: who.UserID, ActorIP: who.IP, TargetType: "installation", TargetID: "recovery_kit", Details: details,
		})
		return err
	})
	return name, kit, err
}
