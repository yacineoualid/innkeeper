// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/billing"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/ownbackup"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// After `innkeeper-core restore` put Innkeeper's database back (ADR-0028,
// decision 11), it is made to fit what is there now, before any server connects:
// the backups that were made since, where they are, and the projects that are
// not on the server and come back from them.

// FoundBackup is a backup that a repository has.
type FoundBackup struct {
	ID            uuid.UUID `json:"id"`
	Snapshot      string    `json:"snapshot"`
	Nightly       bool      `json:"nightly,omitempty"`
	BeforeRestore bool      `json:"before_restore,omitempty"`
	At            time.Time `json:"at"`
	EndedAt       time.Time `json:"ended_at"`
	Files         uint64    `json:"files"`
	Bytes         uint64    `json:"bytes"`
	Added         uint64    `json:"added"`
}

// Rebuild is what a restore found.
type Rebuild struct {
	// Server is the node that this server is, and New says that it is another
	// machine than before. Here are the server's projects that are on it.
	Server uuid.UUID   `json:"server"`
	New    bool        `json:"new"`
	Here   []uuid.UUID `json:"here"`
	// Certificate is what the server's agent has, in DER; empty for none.
	Certificate []byte `json:"certificate,omitempty"`
	// Repository is Innkeeper's own, found in Place. Secret is a bucket's key's.
	Repository  uuid.UUID       `json:"repository"`
	Place       ownbackup.Place `json:"place"`
	Region      string          `json:"region"`
	AccessKeyID string          `json:"access_key_id"`
	Secret      string          `json:"secret"`
	// Backup is the backup that the database is from, among Own, which are all
	// of Innkeeper itself.
	Backup uuid.UUID     `json:"backup"`
	Own    []FoundBackup `json:"own"`
	// Projects are the backups of projects in Place, by project. One is missing
	// if its repository could not be read.
	Projects map[uuid.UUID][]FoundBackup `json:"projects"`
	// Directories are other places on this server that have backups.
	Directories []string `json:"directories"`
	// Addresses are the server's own.
	Addresses []netip.Addr `json:"addresses"`
}

// Rebuilt is what came of it.
type Rebuilt struct {
	// Key and Certificate are the server's from now on; not set if it keeps
	// what it has.
	Key         *ecdsa.PrivateKey
	Certificate *x509.Certificate
	// Projects are those that come back from their backups.
	Projects []ReturningProject
	// Addresses are the public ones that changed in the settings, as old and
	// new.
	Addresses [][2]string
	// Servers are the other servers of the installation.
	Servers []string
	// BillingHeld says that bills came by themselves, and no longer do.
	BillingHeld bool
}

// ReturningProject is one that comes back from a backup.
type ReturningProject struct {
	Name string `json:"name"`
	// BackupAt is when that was made; not set if there is none.
	BackupAt *time.Time `json:"backup_at,omitempty"`
}

// cutShort is why nothing came of what went on when the database was copied.
const cutShort = "It was cut short: Innkeeper was put back from its backup."

// Rebuild makes the database fit. nodeSvc and setupSvc are those of the same
// database.
func (s *Service) Rebuild(ctx context.Context, nodeSvc *nodes.Service, setupSvc *setup.Service, r Rebuild) (Rebuilt, error) {
	var out Rebuilt
	if s.cfg.Keyring == nil || s.cfg.Projects == nil {
		return out, errors.New("a database is not made to fit without its key and the projects' service")
	}
	now := s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		out = Rebuilt{}
		all, err := q.ListNodes(ctx, false)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(all, func(n db.Node) bool { return n.ID == r.Server }) {
			return fmt.Errorf("the database does not know the server %s", r.Server)
		}
		for _, n := range all {
			if n.ID != r.Server {
				out.Servers = append(out.Servers, n.Name)
			}
		}
		if _, err := q.EndOpenRestores(ctx, db.EndOpenRestoresParams{Problem: cutShort, Now: now}); err != nil {
			return err
		}
		place, err := s.placeAgain(ctx, tx, q, setupSvc, r, &out)
		if err != nil {
			return err
		}
		if err := s.foundBackups(ctx, q, place, r); err != nil {
			return err
		}
		// Those that were found are done by now.
		if _, err := q.EndOpenBackups(ctx, db.EndOpenBackupsParams{Problem: cutShort, Now: now}); err != nil {
			return err
		}
		// First that, as what comes next is for the servers to see.
		if err := nodeSvc.Restored(ctx, q, now); err != nil {
			return err
		}
		if !r.New || len(all) > 1 {
			if err := nodes.SkipUserIDs(ctx, q); err != nil {
				return err
			}
		}
		if r.New {
			if err := nodes.Replaced(ctx, q, r.Server); err != nil {
				return err
			}
		}
		if out.Projects, err = s.comeBack(ctx, q, place, r); err != nil {
			return err
		}
		if err := s.certificate(ctx, q, nodeSvc, r, &out); err != nil {
			return err
		}
		if _, err := q.EndAllSessions(ctx); err != nil {
			return err
		}
		// Projects may have gone live that this database still takes for new ones.
		if err := q.HoldMoves(ctx); err != nil {
			return err
		}
		// Customers have bills that this database does not know. The same time would be
		// billed again, under the same numbers.
		if out.BillingHeld, err = billing.Hold(ctx, q, r.madeAt()); err != nil {
			return err
		}
		// Nor does it know what they paid since.
		if err := billing.Missed(ctx, q, r.madeAt()); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionInnkeeperRestored, TargetType: "installation", TargetID: r.Server.String(),
			Details: map[string]string{
				"source": "cli", "backup": r.Backup.String(), "made_at": r.madeAt().UTC().Format(time.RFC3339), "place": r.Place.String(),
				"new_server": strconv.FormatBool(r.New), "projects": strconv.Itoa(len(out.Projects)),
			},
		})
		return err
	})
	return out, err
}

// certificate has the server's agent go on with the certificate that it has, so
// that an earlier copy of the database still fits it. A new server gets one.
func (s *Service) certificate(ctx context.Context, q *db.Queries, nodeSvc *nodes.Service, r Rebuild, out *Rebuilt) (err error) {
	if !r.New && len(r.Certificate) > 0 {
		if err = nodeSvc.KeepCertificate(ctx, q, r.Server, r.Certificate); err == nil {
			return nil
		}
		s.log.WarnContext(ctx, "the server's certificate cannot be kept; it gets a new one", "error", err)
	}
	out.Key, out.Certificate, err = nodeSvc.NewCertificate(ctx, q, r.Server)
	return err
}

func (r Rebuild) madeAt() time.Time {
	i := slices.IndexFunc(r.Own, func(b FoundBackup) bool { return b.ID == r.Backup })
	if i < 0 {
		return time.Time{}
	}
	return r.Own[i].At
}

// placeAgain has the backups go on where they were found, which may be another
// directory, another bucket, or the same with another key.
func (s *Service) placeAgain(ctx context.Context, tx pgx.Tx, q *db.Queries, setupSvc *setup.Service, r Rebuild, out *Rebuilt) (uuid.UUID, error) {
	was, err := q.PlaceOfRepository(ctx, r.Repository)
	if store.IsNotFound(err) {
		return uuid.Nil, fmt.Errorf("the database does not know the repository %s that it was in", r.Repository)
	}
	if err != nil {
		return uuid.Nil, err
	}
	params := db.MoveBackupPlaceParams{ID: was.ID, Kind: placeDirectory, Directory: r.Place.Directory, Now: s.cfg.Now()}
	if r.Place.InBucket() {
		params.Kind, params.Endpoint, params.Bucket = placeS3, r.Place.Endpoint, r.Place.Bucket
		params.Region, params.AccessKeyID = cmp.Or(r.Region, was.Region), r.AccessKeyID
		if params.SecretSealed, err = s.cfg.Keyring.Seal([]byte(r.Secret), placeAAD(was.ID)); err != nil {
			return uuid.Nil, err
		}
	}
	if err := q.MoveBackupPlace(ctx, params); store.IsUniqueViolation(err) {
		return uuid.Nil, fmt.Errorf("the backups are in %s, where Innkeeper has had others before: put them back where they were", r.Place)
	} else if err != nil {
		return uuid.Nil, err
	}
	move := setup.Move{}
	if r.New {
		move.Addresses = r.Addresses
	}
	answers, err := setup.BackupAnswers(ctx, q)
	if err != nil {
		return uuid.Nil, err
	}
	if location(answers) == (db.FindBackupPlaceParams{Kind: was.Kind, Directory: was.Directory, Endpoint: was.Endpoint, Bucket: was.Bucket}) {
		move.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_LOCAL, LocalPath: r.Place.Directory}
		if r.Place.InBucket() {
			move.Backups = &setupv1.Backups{Target: setupv1.BackupTarget_BACKUP_TARGET_S3, S3: &setupv1.S3Target{
				Endpoint: params.Endpoint, Region: params.Region, Bucket: params.Bucket, AccessKeyId: params.AccessKeyID,
			}}
			move.S3Secret = r.Secret
		}
		if answers.GetKeep() != nil {
			move.Backups.Keep = proto.CloneOf(answers.GetKeep())
		}
	}
	out.Addresses, err = setupSvc.Move(ctx, tx, q, move)
	return was.ID, err
}

// foundBackups has the database know the backups that are there: those that
// were made after it was copied, and no others.
func (s *Service) foundBackups(ctx context.Context, q *db.Queries, place uuid.UUID, r Rebuild) error {
	put := func(account *uuid.UUID, list []FoundBackup) error {
		repo, err := q.RepositoryInPlace(ctx, db.RepositoryInPlaceParams{AccountID: account, PlaceID: place})
		if store.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		there := make([]string, 0, len(list))
		for _, b := range list {
			there = append(there, b.Snapshot)
			kind := kindManual
			switch {
			case b.Nightly:
				kind = kindNightly
			case b.BeforeRestore:
				kind = kindBefore
			}
			if _, err := q.PutFoundBackup(ctx, db.PutFoundBackupParams{
				ID: b.ID, AccountID: account, RepositoryID: repo.ID, Kind: kind, Snapshot: b.Snapshot, MadeAt: b.At, EndedAt: b.EndedAt,
				Files: int64(b.Files), Bytes: int64(b.Bytes), AddedBytes: int64(b.Added), //nolint:gosec // sizes
			}); err != nil {
				return err
			}
		}
		// The database may be from before old ones were removed, or gone ones
		// were brought back.
		_, err = q.DeleteGoneBackups(ctx, db.DeleteGoneBackupsParams{RepositoryID: &repo.ID, Snapshots: there})
		if err == nil {
			_, err = q.MarkGoneBackups(ctx, db.MarkGoneBackupsParams{RepositoryID: &repo.ID, Snapshots: there, Now: s.cfg.Now()})
		}
		return err
	}
	if err := put(nil, r.Own); err != nil {
		return err
	}
	for id, list := range r.Projects {
		if err := put(&id, list); err != nil {
			return err
		}
	}
	return nil
}

// comeBack holds the projects that are not on the server, and has the data of
// their newest backups put into them.
func (s *Service) comeBack(ctx context.Context, q *db.Queries, place uuid.UUID, r Rebuild) ([]ReturningProject, error) {
	places, err := q.ListBackupPlaces(ctx)
	if err != nil {
		return nil, err
	}
	var reachable []uuid.UUID
	for _, p := range places {
		if p.ID == place || p.Kind == placeS3 || slices.Contains(r.Directories, p.Directory) {
			reachable = append(reachable, p.ID)
		}
	}
	list, err := q.ProjectsOnNode(ctx, r.Server)
	if err != nil {
		return nil, err
	}
	var out []ReturningProject
	for _, p := range list {
		if slices.Contains(r.Here, p.ID) {
			continue
		}
		if err := s.cfg.Projects.HoldProject(ctx, q, p.ID); err != nil {
			return nil, err
		}
		b, err := q.NewestBackupIn(ctx, db.NewestBackupInParams{AccountID: p.ID, Places: reachable})
		if store.IsNotFound(err) {
			out = append(out, ReturningProject{Name: p.Name})
			continue
		}
		if err != nil {
			return nil, err
		}
		row := db.InsertRestoreParams{AccountID: p.ID, BackupID: b.ID, BackupAt: b.CreatedAt, InPlace: true, Whole: true, Now: s.cfg.Now()}
		items, err := wholeProject(ctx, q, p.ID)
		if err == nil {
			row.Items, err = marshalItems(items)
		}
		if err == nil {
			_, err = q.InsertRestore(ctx, row)
		}
		if err != nil {
			return nil, fmt.Errorf("put the project %s back: %w", p.Name, err)
		}
		out = append(out, ReturningProject{Name: p.Name, BackupAt: &b.CreatedAt})
	}
	return out, nil
}

// Returning is how far a project is that comes back.
type Returning struct {
	Name string
	// Done says that nothing more happens by itself; Problem why the project
	// does not run then.
	Done    bool
	Problem string
}

// Returning returns the projects whose data is not back yet.
func (s *Service) Returning(ctx context.Context) ([]Returning, error) {
	rows, err := s.store.Queries().HeldProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Returning, 0, len(rows))
	for _, r := range rows {
		p := Returning{Name: r.Name, Done: r.State != stateWaiting && r.State != stateRunning, Problem: r.Problem}
		if r.State == "" {
			p.Problem = "It has no backup."
		}
		out = append(out, p)
	}
	return out, nil
}
