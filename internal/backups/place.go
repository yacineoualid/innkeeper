// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	setupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/setup/v1"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/setup"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The kinds of place, as the database has them.
const (
	placeDirectory = "directory"
	placeS3        = "s3"

	versionsKept    = "kept"
	versionsNotKept = "not_kept"
)

// place is where the settings have backups go.
type place struct {
	answers *setupv1.Backups
	// row is what is known of it; nil until it is tried or used.
	row *db.BackupPlace
}

// location is what tells a place from others.
func location(b *setupv1.Backups) db.FindBackupPlaceParams {
	if b.GetTarget() == setupv1.BackupTarget_BACKUP_TARGET_S3 {
		return db.FindBackupPlaceParams{Kind: placeS3, Endpoint: strings.TrimSuffix(b.GetS3().GetEndpoint(), "/"), Bucket: b.GetS3().GetBucket()}
	}
	return db.FindBackupPlaceParams{Kind: placeDirectory, Directory: b.GetLocalPath()}
}

// usable reports whether the settings name a place that backups can go to: a
// whole answer, and not another server over SSH, which is not offered.
func usable(b *setupv1.Backups) bool {
	switch b.GetTarget() {
	case setupv1.BackupTarget_BACKUP_TARGET_LOCAL:
		return b.GetLocalPath() != ""
	case setupv1.BackupTarget_BACKUP_TARGET_S3:
		return b.GetS3().GetEndpoint() != "" && b.GetS3().GetBucket() != "" && b.GetS3().GetAccessKeyId() != ""
	default:
		return false
	}
}

// currentPlace returns where backups go now, or nil if they go nowhere.
func currentPlace(ctx context.Context, q *db.Queries) (*place, error) {
	b, err := setup.BackupAnswers(ctx, q)
	if err != nil || !usable(b) {
		return nil, err
	}
	p := &place{answers: b}
	row, err := q.FindBackupPlace(ctx, location(b))
	switch {
	case store.IsNotFound(err):
	case err != nil:
		return nil, err
	default:
		p.row = &row
	}
	return p, nil
}

func (p *place) message() *backupv1.BackupPlace {
	at := location(p.answers)
	m := &backupv1.BackupPlace{Name: placeName(at.Kind, at.Directory, at.Endpoint, at.Bucket)}
	if p.row == nil {
		return m
	}
	m.SameDisk = p.row.SameDisk
	switch p.row.OldVersions {
	case versionsKept:
		m.OldVersions = backupv1.OldVersions_OLD_VERSIONS_KEPT
	case versionsNotKept:
		m.OldVersions = backupv1.OldVersions_OLD_VERSIONS_NOT_KEPT
	}
	return m
}

func placeAAD(id uuid.UUID) []byte      { return []byte("innkeeper/backups/place/" + id.String()) }
func repositoryAAD(id uuid.UUID) []byte { return []byte("innkeeper/backups/repository/" + id.String()) }

// notPublic refuses the bucket in which the status page is: everybody can read it (ADR-0055).
func notPublic(ctx context.Context, q *db.Queries, at db.FindBackupPlaceParams) error {
	if at.Kind != placeS3 {
		return nil
	}
	has, err := q.BucketHasStatusPage(ctx, db.BucketHasStatusPageParams{Endpoint: at.Endpoint, Bucket: at.Bucket})
	if err != nil || !has {
		return err
	}
	return &placeError{"the status page is in this bucket, and everybody can read it. Make another bucket for backups"}
}

// keep writes a place down, with the key it has now.
func (s *Service) keep(ctx context.Context, q *db.Queries, b *setupv1.Backups, secret string) (db.BackupPlace, error) {
	at, now := location(b), s.cfg.Now()
	seal := func(id uuid.UUID) ([]byte, error) {
		if at.Kind != placeS3 {
			return nil, nil
		}
		if s.cfg.Keyring == nil {
			return nil, errors.New("no key-encryption key to seal secrets with")
		}
		return s.cfg.Keyring.Seal([]byte(secret), placeAAD(id))
	}
	if err := notPublic(ctx, q, at); err != nil {
		return db.BackupPlace{}, err
	}
	row, err := q.FindBackupPlace(ctx, at)
	if store.IsNotFound(err) {
		id := uuid.New()
		sealed, err := seal(id)
		if err != nil {
			return row, err
		}
		return q.InsertBackupPlace(ctx, db.InsertBackupPlaceParams{
			ID: id, Kind: at.Kind, Directory: at.Directory, Endpoint: at.Endpoint, Bucket: at.Bucket,
			Region: b.GetS3().GetRegion(), AccessKeyID: b.GetS3().GetAccessKeyId(), SecretSealed: sealed, Now: now,
		})
	}
	if err != nil || at.Kind != placeS3 {
		return row, err
	}
	if old, err := s.secretOf(row); err == nil && old == secret && row.Region == b.GetS3().GetRegion() && row.AccessKeyID == b.GetS3().GetAccessKeyId() {
		return row, nil
	}
	sealed, err := seal(row.ID)
	if err != nil {
		return row, err
	}
	return q.UpdateBackupPlaceKey(ctx, db.UpdateBackupPlaceKeyParams{
		ID: row.ID, Region: b.GetS3().GetRegion(), AccessKeyID: b.GetS3().GetAccessKeyId(), SecretSealed: sealed, Now: now,
	})
}

// present writes the place that is used now down, with its key.
func (s *Service) present(ctx context.Context, q *db.Queries, p *place) (db.BackupPlace, error) {
	if s.cfg.Keyring == nil {
		return db.BackupPlace{}, errors.New("no key-encryption key to seal secrets with")
	}
	secret := ""
	if p.answers.GetTarget() == setupv1.BackupTarget_BACKUP_TARGET_S3 {
		var err error
		if secret, err = setup.S3Secret(ctx, q, s.cfg.Keyring); err != nil {
			return db.BackupPlace{}, err
		}
		if secret == "" {
			return db.BackupPlace{}, &placeError{"the bucket's secret key is missing: enter it in Settings"}
		}
	}
	return s.keep(ctx, q, p.answers, secret)
}

// triedSpec is placeSpec, for a server that tries the place first if none did
// yet.
func (s *Service) triedSpec(ctx context.Context, node uuid.UUID, row db.BackupPlace) (*agentv1.BackupPlace, error) {
	spec, err := s.placeSpec(row)
	if err != nil || row.TriedAt != nil {
		return spec, err
	}
	found, err := s.try(ctx, node, spec)
	if err != nil {
		return nil, err
	}
	return spec, s.tried(ctx, s.store.Queries(), row.ID, found)
}

// secretOf opens a bucket's secret key; empty for a directory.
func (s *Service) secretOf(row db.BackupPlace) (string, error) {
	if row.SecretSealed == nil {
		return "", nil
	}
	if s.cfg.Keyring == nil {
		return "", errors.New("no key-encryption key to open secrets with")
	}
	b, err := s.cfg.Keyring.Open(row.SecretSealed, placeAAD(row.ID))
	return string(b), err
}

// placeSpec is a place as the agent gets it.
func (s *Service) placeSpec(row db.BackupPlace) (*agentv1.BackupPlace, error) {
	secret, err := s.secretOf(row)
	if err != nil {
		return nil, fmt.Errorf("open the bucket's key: %w", err)
	}
	return specOf(db.FindBackupPlaceParams{Kind: row.Kind, Directory: row.Directory, Endpoint: row.Endpoint, Bucket: row.Bucket}, row.Region, row.AccessKeyID, secret), nil
}

func specOf(at db.FindBackupPlaceParams, region, keyID, secret string) *agentv1.BackupPlace {
	if at.Kind == placeDirectory {
		return &agentv1.BackupPlace{Place: &agentv1.BackupPlace_Directory{Directory: at.Directory}}
	}
	return &agentv1.BackupPlace{Place: &agentv1.BackupPlace_S3{S3: &agentv1.S3BackupPlace{
		Endpoint: at.Endpoint, Region: region, Bucket: at.Bucket, AccessKeyId: keyID, SecretAccessKey: secret,
	}}}
}

// placeError says why a place could not be used; it is for people.
type placeError struct{ why string }

func (e *placeError) Error() string { return e.why }

// try has a server write, read and delete a small file in a place. A
// *placeError says what is wrong with the place.
func (s *Service) try(ctx context.Context, node uuid.UUID, spec *agentv1.BackupPlace) (*agentv1.TryBackupPlaceResponse, error) {
	resp, err := s.cfg.Ask(ctx, node, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_TryBackupPlace{
		TryBackupPlace: &agentv1.TryBackupPlaceRequest{Place: spec},
	}}, nodes.MaxRequestTimeout)
	if err != nil {
		return nil, err
	}
	if e := resp.GetError(); e != nil {
		if e.GetCode() == agentv1.AgentError_CODE_UNSUPPORTED {
			return nil, &placeError{agentTooOld}
		}
		return nil, &placeError{e.GetMessage()}
	}
	if resp.GetTryBackupPlace() == nil {
		return nil, errors.New("the server's answer does not say how trying the place went")
	}
	return resp.GetTryBackupPlace(), nil
}

// tried writes down what a server found when it tried a place.
func (s *Service) tried(ctx context.Context, q *db.Queries, id uuid.UUID, found *agentv1.TryBackupPlaceResponse) error {
	versions := ""
	if found.KeepsOldVersions != nil {
		versions = versionsNotKept
		if found.GetKeepsOldVersions() {
			versions = versionsKept
		}
	}
	return q.SetBackupPlaceTried(ctx, db.SetBackupPlaceTriedParams{ID: id, SameDisk: found.GetSameDisk(), OldVersions: versions, Now: s.cfg.Now()})
}

const agentTooOld = "the server's agent is too old to make backups; update the innkeeper-agent package on it"

// TryPlace tries a place before the settings name it (setup.Config.TryBackups),
// and keeps it if it works. The error is for people. With required unset, a
// server that is not connected is no error: the place is tried before the first
// backup then.
func (s *Service) TryPlace(ctx context.Context, b *setupv1.Backups, secret string, required bool) error {
	if !usable(b) {
		return nil
	}
	if err := notPublic(ctx, s.store.Queries(), location(b)); err != nil {
		return err
	}
	servers, err := s.store.Queries().ControlNodes(ctx)
	if err != nil {
		return err
	}
	found, err := (*agentv1.TryBackupPlaceResponse)(nil), nodes.ErrOffline
	if len(servers) > 0 {
		found, err = s.try(ctx, servers[0].ID, specOf(location(b), b.GetS3().GetRegion(), b.GetS3().GetAccessKeyId(), secret))
	}
	switch {
	case errors.Is(err, nodes.ErrOffline) && required:
		return errors.New("this server is not connected to the control plane, so it cannot try the place; try again in a moment")
	case errors.Is(err, nodes.ErrOffline):
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the server did not answer in time")
	case err != nil:
		return err
	}
	return s.store.Tx(ctx, func(q *db.Queries) error {
		row, err := s.keep(ctx, q, b, secret)
		if err != nil {
			return err
		}
		return s.tried(ctx, q, row.ID, found)
	})
}
