// SPDX-License-Identifier: AGPL-3.0-only

// Package backups has the projects backed up (ADR-0028): every night, and
// when somebody asks. The backups that wait and run are rows of the database.
// Run looks at them again and again, has each project's server make them, one
// at a time per server, and writes down what came of them.
package backups

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1/backupv1connect"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/download"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/secrets"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// AskFunc asks a server's agent, as nodes.Service.Ask does.
type AskFunc func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)

// Config configures the service.
type Config struct {
	// Keyring seals the repositories' passwords and the buckets' keys.
	Keyring *secrets.Keyring
	Ask     AskFunc
	// Access knows whose project is whose; nil means that only staff have any.
	Access auth.Access
	// OpenTunnel asks a server's agent for something that comes through a
	// tunnel, as nodes.Service.OpenTunnel does.
	OpenTunnel func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (download.Tunnel, *agentv1.AgentResponse, error)
	// Now is the clock, and Location where its nights are; nil means the
	// server's.
	Now      func() time.Time
	Location *time.Location
	// AddDatabase adds an empty database for a copy of one of a project's, as
	// hosting.Service.AddDatabaseCopy does, and returns its name.
	AddDatabase func(ctx context.Context, tx pgx.Tx, q *db.Queries, a db.HostingAccount, engine, name string, day time.Time, by *uuid.UUID, ip *netip.Addr) (string, error)
	// Projects removes the projects that wait for their last backup, and brings
	// removed ones back; it is the hosting service.
	Projects Projects
	// Notify writes to those who run the installation once tx commits, and
	// reports false if it has no way to; nil never does.
	Notify func(ctx context.Context, tx pgx.Tx, q *db.Queries, customer *uuid.UUID, subject, text string) (bool, error)
	// Along is what somebody gets besides the backup who takes all of a project elsewhere: its
	// settings, its domains' records, and a page that explains it all.
	Along func(ctx context.Context, project uuid.UUID) ([]*agentv1.TextFile, error)
	// PublicURL is the panel's address, for links in what it writes.
	PublicURL string
	// DumpDatabase writes Innkeeper's own database to a new file, for the
	// backups of Innkeeper itself. Without it there are none.
	DumpDatabase func(ctx context.Context, file string) error
	// KeyFile has the key-encryption key, which goes into them.
	KeyFile string
	// HandoverDir is where the agent takes them from; empty for
	// ownbackup.HandoverDir.
	HandoverDir string
}

// Projects removes projects and brings them back, as hosting.Service does. Each
// is locked by the caller, but for HoldProject.
type Projects interface {
	HoldProject(ctx context.Context, q *db.Queries, id uuid.UUID) error
	RemoveProject(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID, keep bool, by *uuid.UUID, ip *netip.Addr) error
	ReviveProject(ctx context.Context, tx pgx.Tx, q *db.Queries, gone db.HostingAccount) (a db.HostingAccount, leftOut []string, err error)
	ReleaseProject(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) (bool, error)
}

// Service makes backups, and serves innkeeper.backup.v1.BackupService.
type Service struct {
	store *store.Store
	cfg   Config
	log   *slog.Logger
	wake  chan struct{}
	links *download.Links[part]
	// judged is when Run last looked for problems to write about.
	judged time.Time
}

var _ backupv1connect.BackupServiceHandler = (*Service)(nil)

// New returns the service. Nothing is backed up until Run.
func New(st *store.Store, cfg Config, log *slog.Logger) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Location == nil {
		cfg.Location = time.Local
	}
	if cfg.HandoverDir == "" {
		cfg.HandoverDir = ownbackup.HandoverDir
	}
	s := &Service{store: st, cfg: cfg, log: log, wake: make(chan struct{}, 1)}
	s.links = download.New(DownloadPath, cfg.Now, cfg.Access, auth.PermBackupsTake, func(p part) uuid.UUID { return p.project }, s.openDownload)
	return s
}

// Register adds the service to the web API server.
func (s *Service) Register(server *connect.Server) {
	backupv1connect.RegisterBackupServiceHandler(server, s)
}

// The kinds and states of backups, as the database has them.
const (
	kindNightly = "nightly"
	kindManual  = "manual"
	kindBefore  = "before_restore"
	kindLast    = "last"
	kindStopped = "suspended"

	stateWaiting    = "waiting"
	stateRunning    = "running"
	stateSucceeded  = "succeeded"
	stateIncomplete = "incomplete"
	stateFailed     = "failed"
)

var (
	kinds = map[string]backupv1.BackupKind{
		kindNightly: backupv1.BackupKind_BACKUP_KIND_NIGHTLY, kindManual: backupv1.BackupKind_BACKUP_KIND_MANUAL,
		kindBefore: backupv1.BackupKind_BACKUP_KIND_BEFORE_RESTORE, kindLast: backupv1.BackupKind_BACKUP_KIND_LAST,
		kindStopped: backupv1.BackupKind_BACKUP_KIND_SUSPENDED,
	}
	states = map[string]backupv1.BackupState{
		stateWaiting: backupv1.BackupState_BACKUP_STATE_WAITING, stateRunning: backupv1.BackupState_BACKUP_STATE_RUNNING,
		stateSucceeded: backupv1.BackupState_BACKUP_STATE_SUCCEEDED, stateIncomplete: backupv1.BackupState_BACKUP_STATE_INCOMPLETE,
		stateFailed: backupv1.BackupState_BACKUP_STATE_FAILED,
	}
)

var (
	errNoProject = connect.NewError(connect.CodeNotFound, "no project has this ID, or it is being removed")
	errNoPlace   = connect.NewError(connect.CodeFailedPrecondition, "there is no place for backups yet: choose one in Settings")
	errGoingOn   = connect.NewError(connect.CodeFailedPrecondition, "the project is being backed up already")
)

// project returns a project that is not being removed.
func (s *Service) project(ctx context.Context, q *db.Queries, id string) (db.HostingAccount, error) {
	accountID, err := uuid.Parse(id)
	if err != nil {
		return db.HostingAccount{}, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	a, err := q.GetHostingAccount(ctx, accountID)
	if store.IsNotFound(err) || err == nil && a.RemovedAt != nil {
		return db.HostingAccount{}, errNoProject
	}
	return a, err
}

// settled returns a project as project does, if its data is there and it is not
// about to be removed.
func (s *Service) settled(ctx context.Context, q *db.Queries, id string) (db.HostingAccount, error) {
	a, err := s.project(ctx, q, id)
	switch {
	case err != nil:
		return a, err
	case a.Held:
		return a, errNotThere
	case a.LeavingSince != nil:
		return a, errLeaving
	}
	return a, nil
}

// ListBackups returns a project's backups, and how it is backed up.
func (s *Service) ListBackups(ctx context.Context, req *backupv1.ListBackupsRequest) (*backupv1.ListBackupsResponse, error) {
	q := s.store.Queries()
	a, err := s.project(ctx, q, req.GetAccountId())
	if err != nil {
		return nil, s.fail(ctx, "read the project", err)
	}
	rows, err := q.ListBackups(ctx, db.ListBackupsParams{AccountID: a.ID})
	if err != nil {
		return nil, s.fail(ctx, "list backups", err)
	}
	p, err := currentPlace(ctx, q)
	if err != nil {
		return nil, s.fail(ctx, "read the place for backups", err)
	}
	out := &backupv1.ListBackupsResponse{Nightly: a.NightlyBackups}
	if by, ok := auth.PrincipalFrom(ctx); !ok || !by.Can(auth.PermHostingRead) {
		n, err := q.GetNode(ctx, a.NodeID)
		if err != nil {
			return nil, s.fail(ctx, "read the project's server", err)
		}
		defer func() { forCustomer(out, rows, p, n.Name) }()
	}
	for _, r := range rows {
		out.Backups = append(out.Backups, backupMessage(r))
	}
	if out.Restores, err = s.restores(ctx, q, a.ID); err != nil {
		return nil, s.fail(ctx, "list restores", err)
	}
	if p == nil {
		return out, nil
	}
	if out.Problems, _, err = s.problems(ctx, q, p, a.ID); err != nil {
		return nil, s.fail(ctx, "look for problems with backups", err)
	}
	out.Place = p.message()
	keep := retention(p.answers.GetKeep())
	out.Keep = &backupv1.BackupKeep{Days: keep.GetDays(), Weeks: keep.GetWeeks(), Months: keep.GetMonths()}
	if a.NightlyBackups && a.SuspendedAt == nil {
		out.NextAt = timestamppb.New(s.nextNight(a.ID))
	}
	if p.row == nil {
		return out, nil
	}
	repo, err := q.FindBackupRepository(ctx, db.FindBackupRepositoryParams{AccountID: a.ID, PlaceID: p.row.ID})
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return nil, s.fail(ctx, "read the project's repository", err)
	default:
		out.StoredBytes, out.Damage = uint64(repo.StoredBytes), repo.Damage //nolint:gosec // a size
	}
	return out, nil
}

// forCustomer takes the names of servers and of places for backups out of what
// a server said went wrong, for those who are not on the staff.
func forCustomer(out *backupv1.ListBackupsResponse, rows []db.ListBackupsRow, p *place, server string) {
	hide := []string{server}
	add := func(directory, endpoint, bucket string) {
		hide = append(hide, directory, endpoint, bucket)
		if u, err := url.Parse(endpoint); err == nil {
			hide = append(hide, u.Host)
		}
	}
	for _, r := range rows {
		add(r.Directory, r.Endpoint, r.Bucket)
	}
	if p != nil {
		at := location(p.answers)
		add(at.Directory, at.Endpoint, at.Bucket)
	}
	hide = slices.DeleteFunc(hide, func(s string) bool { return s == "" })
	// The longest first, as an endpoint has its host in it.
	slices.SortFunc(hide, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(hide))
	for _, s := range hide {
		pairs = append(pairs, s, "…")
	}
	clean := strings.NewReplacer(pairs...).Replace
	for _, b := range out.GetBackups() {
		b.Problem = clean(b.GetProblem())
	}
	for _, r := range out.GetRestores() {
		r.Problem = clean(r.GetProblem())
	}
	for _, w := range out.GetProblems() {
		w.Detail = clean(w.GetDetail())
	}
	out.Damage = clean(out.GetDamage())
}

func backupMessage(r db.ListBackupsRow) *backupv1.Backup {
	b := &backupv1.Backup{
		Id: r.ID.String(), Kind: kinds[r.Kind], State: states[r.State], CreatedAt: timestamppb.New(r.CreatedAt),
		Files: uint64(r.Files), Bytes: uint64(r.Bytes), AddedBytes: uint64(r.AddedBytes), WhileRunning: r.WhileRunning, //nolint:gosec // sizes
		Problem: r.Problem, Place: placeName(r.PlaceKind, r.Directory, r.Endpoint, r.Bucket),
	}
	if r.StartedAt != nil {
		b.StartedAt = timestamppb.New(*r.StartedAt)
	}
	if r.EndedAt != nil {
		b.EndedAt = timestamppb.New(*r.EndedAt)
	}
	if r.GoneAt != nil {
		b.GoneAt = timestamppb.New(*r.GoneAt)
	}
	return b
}

// placeName names a place for people.
func placeName(kind, directory, endpoint, bucket string) string {
	switch kind {
	case placeDirectory:
		return directory
	case placeS3:
		if u, err := url.Parse(endpoint); err == nil {
			endpoint = u.Host
		}
		return bucket + " at " + endpoint
	}
	return ""
}

// StartBackup adds a backup that somebody asked for.
func (s *Service) StartBackup(ctx context.Context, req *backupv1.StartBackupRequest) (*backupv1.StartBackupResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var made db.Backup
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		a, err := s.settled(ctx, q, req.GetAccountId())
		if err != nil {
			return err
		}
		if place, err := currentPlace(ctx, q); err != nil {
			return err
		} else if place == nil {
			return errNoPlace
		}
		made, err = q.InsertBackup(ctx, db.InsertBackupParams{AccountID: &a.ID, Kind: kindManual, CreatedBy: &p.UserID, Now: now})
		if store.IsUniqueViolation(err) {
			return errGoingOn
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionBackupStarted, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: a.ID.String(), Details: map[string]string{"name": a.Name, "backup": made.ID.String()},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "start a backup", err)
	}
	s.Wake()
	rows, err := s.store.Queries().ListBackups(ctx, db.ListBackupsParams{AccountID: *made.AccountID, ID: made.ID})
	if err != nil || len(rows) != 1 {
		return nil, s.fail(ctx, "read the backup", errors.Join(err, errors.New("it is not there")))
	}
	return &backupv1.StartBackupResponse{Backup: backupMessage(rows[0])}, nil
}

// SetNightlyBackups turns a project's nightly backups on or off.
func (s *Service) SetNightlyBackups(ctx context.Context, req *backupv1.SetNightlyBackupsRequest) (*backupv1.SetNightlyBackupsResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.TxPgx(ctx, func(_ pgx.Tx, q *db.Queries) error {
		a, err := s.project(ctx, q, req.GetAccountId())
		if err != nil {
			return err
		}
		n, err := q.SetNightlyBackups(ctx, db.SetNightlyBackupsParams{ID: a.ID, Nightly: req.GetNightly(), Now: now})
		if err != nil || n == 0 {
			return err // it was so already
		}
		nightly := "off"
		if req.GetNightly() {
			nightly = "on"
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionBackupNightlyChanged, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: a.ID.String(), Details: map[string]string{"name": a.Name, "nightly": nightly},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "change a project's nightly backups", err)
	}
	s.Wake()
	return &backupv1.SetNightlyBackupsResponse{}, nil
}

// GetBackupPlace returns where backups go.
func (s *Service) GetBackupPlace(ctx context.Context, _ *backupv1.GetBackupPlaceRequest) (*backupv1.GetBackupPlaceResponse, error) {
	p, err := currentPlace(ctx, s.store.Queries())
	if err != nil {
		return nil, s.fail(ctx, "read the place for backups", err)
	}
	if p == nil {
		return &backupv1.GetBackupPlaceResponse{}, nil
	}
	return &backupv1.GetBackupPlaceResponse{Place: p.message()}, nil
}

// Wake has Run look at the backups at once.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// newPassword makes a repository's password: 256 random bits.
func newPassword() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

func (s *Service) fail(ctx context.Context, what string, err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	s.log.ErrorContext(ctx, what, "error", err)
	return connect.NewError(connect.CodeInternal, "internal error")
}
