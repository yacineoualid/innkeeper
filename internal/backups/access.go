// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"context"
	"fmt"
	"path"

	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Access is what opens one of a project's repositories with restic, without
// Innkeeper.
type Access struct {
	// Project is its name, and Removed whether it is gone: another one may
	// have its name now.
	Project string
	Removed bool
	// Place is where the repository is, for people.
	Place string
	// Repository and Password are as restic takes them.
	Repository, Password string
	// AccessKeyID is a bucket's; its secret is not shown.
	AccessKeyID string
}

func (s *Service) access(r db.ProjectBackupRepositoriesRow) (Access, error) {
	password, err := s.cfg.Keyring.Open(r.PasswordSealed, repositoryAAD(r.ID))
	if err != nil {
		return Access{}, fmt.Errorf("open the password: %w", err)
	}
	return Access{
		Project: r.Project, Removed: r.RemovedAt != nil, Password: string(password), AccessKeyID: r.AccessKeyID,
		Place:      placeName(r.Kind, r.Directory, r.Endpoint, r.Bucket),
		Repository: repositoryAt(r.Kind, r.Directory, r.Endpoint, r.Bucket, path.Join("projects", r.AccountID.String())),
	}, nil
}

// repositoryAt is restic's name for a repository in a folder of a place, as
// the agent has it (internal/agent/backup).
func repositoryAt(kind, directory, endpoint, bucket, folder string) string {
	if kind == placeS3 {
		return "s3:" + endpoint + "/" + path.Join(bucket, "innkeeper", folder)
	}
	return path.Join(directory, folder)
}

// Access returns how to open the repositories of the projects that have or had
// a name, the newest first. It is for the command line of the control plane's
// server, and audited.
func (s *Service) Access(ctx context.Context, name string) ([]Access, error) {
	var out []Access
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		rows, err := q.ProjectBackupRepositories(ctx, name)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return fmt.Errorf("no project named %q was ever backed up", name)
		}
		for _, r := range rows {
			a, err := s.access(r)
			if err != nil {
				return err
			}
			out = append(out, a)
		}
		_, err = audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionBackupAccessShown, TargetType: "hosting_account", TargetID: rows[0].AccountID.String(),
			Details: map[string]string{"name": name, "source": "cli"},
		})
		return err
	})
	return out, err
}
