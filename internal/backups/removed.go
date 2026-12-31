// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/plans"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Projects that leave are backed up a last time, and then removed. Their
// backups are kept for a while, so that they can come back, and then deleted
// (ADR-0028, decision 12). Package hosting removes them and brings them back;
// here is what has to do with their backups.

// deleteAgain is how long the backups of a removed project are left alone after
// they could not be deleted.
const deleteAgain = time.Hour

// forgetSoon is for how long the server of a project that was removed with its
// backups is expected to say any moment that it is gone.
const forgetSoon = 5 * time.Minute

var (
	errNotThere = connect.NewError(connect.CodeFailedPrecondition, "the project's data is not back yet: wait until it is, or let the project run without it")
	errLeaving  = connect.NewError(connect.CodeFailedPrecondition, "the project is about to be removed, once its last backup is made: keep the project first")
	errNotKept  = connect.NewError(connect.CodeNotFound, "no removed project has this ID, or its backups are no longer kept")
)

// HasPlace reports whether there is a place for backups.
func HasPlace(ctx context.Context, q *db.Queries) (bool, error) {
	p, err := currentPlace(ctx, q)
	return p != nil, err
}

// BackUpStopped adds a backup of a project that was just suspended, because nobody paid for it
// or because its product has ended: its people can take their data along from it (ADR-0050).
// Nothing happens without a place for backups, or while another backup goes on.
func (s *Service) BackUpStopped(ctx context.Context, q *db.Queries, project uuid.UUID) error {
	if ok, err := HasPlace(ctx, q); err != nil || !ok {
		return err
	}
	// Without the check, the index that allows one at a time would end the transaction.
	if busy, err := q.IsBackedUpNow(ctx, project); err != nil || busy {
		return err
	}
	_, err := q.InsertBackup(ctx, db.InsertBackupParams{AccountID: &project, Kind: kindStopped, Now: s.cfg.Now()})
	if err == nil {
		s.Wake()
	}
	return err
}

// Where says where backups go: whether there is a place, whether that is a folder of the
// server, and whether it is on the disk with the projects.
func Where(ctx context.Context, q *db.Queries) (there, folder, sameDisk bool, err error) {
	p, err := currentPlace(ctx, q)
	if err != nil || p == nil {
		return false, false, false, err
	}
	folder = location(p.answers).Kind == placeDirectory
	return true, folder, folder && p.row != nil && p.row.SameDisk, nil
}

// Beside is what the backups of a server's projects take on the disk with the projects; 0 if they go
// elsewhere.
func Beside(ctx context.Context, q *db.Queries, node uuid.UUID) (int64, error) {
	p, err := currentPlace(ctx, q)
	if err != nil || p == nil || p.row == nil || !p.row.SameDisk || location(p.answers).Kind != placeDirectory {
		return 0, err
	}
	return q.StoredOfServer(ctx, db.StoredOfServerParams{NodeID: node, PlaceID: p.row.ID})
}

// stepLeaving has the projects that leave backed up a last time, and removes
// those for which that is done. One whose last backup failed, or lacks
// something, stays: somebody is to look at that and choose.
func (s *Service) stepLeaving(ctx context.Context, q *db.Queries, p *place) error {
	list, err := q.LeavingAccounts(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range list {
		switch {
		case a.NodeRemovedAt != nil || a.LastState == stateSucceeded:
			errs = append(errs, s.removeLeaving(ctx, a))
		case a.LastState == stateFailed:
			errs = append(errs, s.stay(ctx, a, cmp.Or(a.LastProblem, "The last backup failed.")))
		case a.LastState == stateIncomplete:
			errs = append(errs, s.stay(ctx, a, "The last backup lacks something. "+a.LastProblem))
		case a.LastState != "": // it goes on
		case p == nil:
			errs = append(errs, s.stay(ctx, a, "There is no place for backups any longer."))
		default:
			_, err := q.InsertBackup(ctx, db.InsertBackupParams{AccountID: &a.ID, Kind: kindLast, CreatedBy: a.LeavingBy, Now: s.cfg.Now()})
			switch {
			case store.IsUniqueViolation(err): // once the one that goes on is done
			case err != nil:
				errs = append(errs, err)
			default:
				s.Wake()
			}
		}
	}
	return errors.Join(errs...)
}

// leaves locks a project, and reports whether it still leaves as it did.
func leaves(ctx context.Context, q *db.Queries, a db.LeavingAccountsRow) (bool, error) {
	now, err := q.LockHostingAccount(ctx, a.ID)
	return err == nil && now.LeavingSince != nil && now.LeavingSince.Equal(a.LeavingSince), err
}

func (s *Service) removeLeaving(ctx context.Context, a db.LeavingAccountsRow) error {
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		if ok, err := leaves(ctx, q, a); err != nil || !ok {
			return err
		}
		return s.cfg.Projects.RemoveProject(ctx, tx, q, a.ID, true, a.LeavingBy, nil)
	})
	if err != nil {
		return fmt.Errorf("remove the project %s after its last backup: %w", a.Name, err)
	}
	s.log.InfoContext(ctx, "a project is removed after its last backup", "account", a.Name)
	return nil
}

// stay has a project that was to be removed stay, and says why.
func (s *Service) stay(ctx context.Context, a db.LeavingAccountsRow, why string) error {
	s.log.WarnContext(ctx, "a project is not removed", "account", a.Name, "why", why)
	return s.store.Tx(ctx, func(q *db.Queries) error {
		if ok, err := leaves(ctx, q, a); err != nil || !ok {
			return err
		}
		if _, err := q.StayHostingAccount(ctx, db.StayHostingAccountParams{ID: a.ID, Problem: why, Now: s.cfg.Now()}); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionAccountKept, TargetType: "hosting_account", TargetID: a.ID.String(), Details: map[string]string{"name": a.Name, "why": why},
		})
		return err
	})
}

// obstacle says why a removed project cannot come back now, or "".
func (s *Service) obstacle(r db.RemovedProjectsRow) string {
	switch {
	case !r.KeptUntil.After(s.cfg.Now()):
		return "Its backups are being deleted."
	case r.NodeRemovedAt != nil:
		return "Its server was removed from Innkeeper."
	case !isSet(r.BackupAt):
		return "None of its backups can be used."
	case r.OnServer:
		return "It is still being removed from its server. That takes a moment."
	case r.NameTaken:
		return "Another project is named " + r.Name + " now."
	}
	return ""
}

// ListRemovedProjects returns the removed projects whose backups are kept.
func (s *Service) ListRemovedProjects(ctx context.Context, req *backupv1.ListRemovedProjectsRequest) (*backupv1.ListRemovedProjectsResponse, error) {
	var of *uuid.UUID
	if req.GetResellerId() != "" {
		id, err := uuid.Parse(req.GetResellerId())
		if err != nil {
			return nil, connect.NewError(connect.CodeNotFound, "no reseller has this ID")
		}
		of = &id
	}
	rows, err := s.store.Queries().RemovedProjects(ctx, db.RemovedProjectsParams{ResellerID: of})
	if err != nil {
		return nil, s.fail(ctx, "list removed projects", err)
	}
	out := &backupv1.ListRemovedProjectsResponse{}
	for _, r := range rows {
		out.Projects = append(out.Projects, &backupv1.RemovedProject{
			AccountId: r.ID.String(), Name: r.Name, Server: r.Server, RemovedAt: timestamppb.New(r.RemovedAt), KeptUntil: timestamppb.New(r.KeptUntil),
			BackupAt: stamp(r.BackupAt), BackupProblem: r.BackupProblem, Place: placeName(r.PlaceKind, r.Directory, r.Endpoint, r.Bucket),
			Obstacle: s.obstacle(r), Problem: r.DeleteProblem,
		})
	}
	return out, nil
}

// RestoreProject brings a removed project back, and has the data of its newest
// backup put into it; or, for one that is back, tries the latter again.
func (s *Service) RestoreProject(ctx context.Context, req *backupv1.RestoreProjectRequest) (*backupv1.RestoreProjectResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var leftOut string
	restore := func(tx pgx.Tx, q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, id)
		if store.IsNotFound(err) {
			return errNotKept
		}
		if err != nil {
			return err
		}
		if a.RemovedAt == nil && !a.Held {
			return connect.NewError(connect.CodeFailedPrecondition, "the project is there: put parts of its backups back under Backups")
		}
		if a.RemovedAt != nil {
			rows, err := q.RemovedProjects(ctx, db.RemovedProjectsParams{ID: id})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return errNotKept
			}
			if why := s.obstacle(rows[0]); why != "" {
				return connect.NewError(connect.CodeFailedPrecondition, strings.TrimSuffix(strings.ToLower(why[:1])+why[1:], "."))
			}
			var missing []string
			if a, missing, err = s.cfg.Projects.ReviveProject(ctx, tx, q, a); err != nil {
				return err
			}
			leftOut = strings.Join(missing, " ")
		}
		b, err := q.NewestBackup(ctx, a.ID)
		if store.IsNotFound(err) {
			return errNoBackup
		}
		if err != nil {
			return err
		}
		items, err := wholeProject(ctx, q, a.ID)
		if err != nil {
			return err
		}
		row := db.InsertRestoreParams{
			AccountID: a.ID, BackupID: b.ID, BackupAt: b.CreatedAt, InPlace: true, Whole: true, LeftOut: leftOut, CreatedBy: &p.UserID, Now: now,
		}
		if row.Items, err = marshalItems(items); err != nil {
			return err
		}
		made, err := q.InsertRestore(ctx, row)
		if store.IsUniqueViolation(err) {
			return errRestoring
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProjectRestored, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: a.ID.String(),
			Details: map[string]string{"name": a.Name, "backup": b.ID.String(), "restore": made.ID.String()},
		})
		return err
	}
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		// It counts again for the reseller who looks after its customer.
		reseller, err := q.ResellerOf(ctx, db.ResellerOfParams{ProjectID: id})
		if err != nil && !store.IsNotFound(err) {
			return err
		}
		return plans.WithRoom(ctx, q, reseller, func() error { return restore(tx, q) })
	})
	if err != nil {
		return nil, s.fail(ctx, "restore a project", err)
	}
	s.log.InfoContext(ctx, "a project is put back", "account", id)
	s.Wake()
	return &backupv1.RestoreProjectResponse{LeftOut: leftOut}, nil
}

// wholeProject is all that a restore of a whole project puts back: its home,
// its databases, the container apps that have volumes, and its mail.
func wholeProject(ctx context.Context, q *db.Queries, account uuid.UUID) ([]*backupv1.RestoreItem, error) {
	items := []*backupv1.RestoreItem{{Item: &backupv1.RestoreItem_File{File: ""}}}
	databases, err := q.ListDatabases(ctx, account)
	if err != nil {
		return nil, err
	}
	for _, d := range databases {
		if d.RemovedAt == nil {
			items = append(items, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_Database{Database: &backupv1.RestoreDatabase{Engine: d.Engine, Name: d.Name, To: d.Name}}})
		}
	}
	apps, err := q.ListContainerApps(ctx, account)
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		spec := &agentv1.ContainerAppSpec{}
		if err := proto.Unmarshal(a.Services, spec); err != nil {
			return nil, fmt.Errorf("the services of the container app %s: %w", a.Name, err)
		}
		if len(spec.GetVolumes()) > 0 {
			items = append(items, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_ContainerApp{ContainerApp: a.Name}})
		}
	}
	boxes, err := q.ProjectMailboxes(ctx, account)
	if err != nil {
		return nil, err
	}
	for _, b := range boxes {
		items = append(items, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_Mailbox{Mailbox: &backupv1.RestoreMailbox{Address: b.Address}}})
	}
	return items, nil
}

// release has a held project run, and backed up as it is now if it is backed up
// every night: its last backup may be weeks old.
func (s *Service) release(ctx context.Context, tx pgx.Tx, q *db.Queries, id uuid.UUID) error {
	released, err := s.cfg.Projects.ReleaseProject(ctx, tx, q, id)
	if err != nil || !released {
		return err
	}
	a, err := q.GetHostingAccount(ctx, id)
	if err != nil || !a.NightlyBackups {
		return err
	}
	if there, err := HasPlace(ctx, q); err != nil || !there {
		return err
	}
	// One that ran when the project was removed may not have ended yet.
	if open, err := q.HasOpenBackup(ctx, id); err != nil || open {
		return err
	}
	_, err = q.InsertBackup(ctx, db.InsertBackupParams{AccountID: &id, Kind: kindNightly, Now: s.cfg.Now()})
	return err
}

// ReleaseProject has a project run whose data could not all be put back.
func (s *Service) ReleaseProject(ctx context.Context, req *backupv1.ReleaseProjectRequest) (*backupv1.ReleaseProjectResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		a, err := s.project(ctx, q, req.GetAccountId())
		if err != nil {
			return err
		}
		if a, err = q.LockHostingAccount(ctx, a.ID); err != nil || a.RemovedAt != nil || !a.Held {
			return err // it runs already
		}
		if open, err := q.HasOpenRestore(ctx, a.ID); err != nil {
			return err
		} else if open {
			return errRestoring
		}
		if err := s.release(ctx, tx, q, a.ID); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionProjectReleased, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: a.ID.String(), Details: map[string]string{"name": a.Name},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "let a project run", err)
	}
	s.Wake()
	return &backupv1.ReleaseProjectResponse{}, nil
}

// DeleteRemovedProject has the backups of a removed project deleted now.
func (s *Service) DeleteRemovedProject(ctx context.Context, req *backupv1.DeleteRemovedProjectRequest) (*backupv1.DeleteRemovedProjectResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		a, err := q.LockHostingAccount(ctx, id)
		if store.IsNotFound(err) || err == nil && a.KeptUntil == nil {
			return errNotKept
		}
		if err != nil {
			return err
		}
		if _, err := q.KeepUntil(ctx, db.KeepUntilParams{ID: id, KeptUntil: now}); err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionBackupsDeleting, ActorUserID: &p.UserID, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: id.String(), Details: map[string]string{"name": a.Name},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "delete a removed project's backups", err)
	}
	s.Wake()
	return &backupv1.DeleteRemovedProjectResponse{}, nil
}

// stepForget deletes the backups of one of the removed projects that are no
// longer kept, as far as its server gets in a moment, and reports whether there
// is more to do soon.
func (s *Service) stepForget(ctx context.Context, q *db.Queries) (bool, error) {
	now := s.cfg.Now()
	list, err := q.ProjectsToForget(ctx, db.ProjectsToForgetParams{Now: now, TriedBefore: now.Add(-deleteAgain)})
	if err != nil {
		return false, err
	}
	for _, a := range list {
		repositories, err := q.RepositoriesToDelete(ctx, a.ID)
		if err != nil {
			return false, err
		}
		if len(repositories) == 0 {
			return true, s.forget(ctx, a)
		}
		more, why, err := s.deleteRepository(ctx, a, repositories[0])
		if err != nil {
			return false, err
		}
		if why == "" {
			return true, s.deleted(ctx, a, repositories[0], more)
		}
		if err := s.notDeleted(ctx, a, why); err != nil {
			return false, err
		}
	}
	return q.ForgettingSoon(ctx, db.ForgettingSoonParams{Now: now, Since: now.Add(-forgetSoon)})
}

// notConnected is why backups are not deleted while the server is off.
const notConnected = "The server that can delete them is not connected."

// deleteRepository asks a server to delete a repository, and reports whether
// more of it is left, or why it could not be done.
func (s *Service) deleteRepository(ctx context.Context, a db.ProjectsToForgetRow, r db.RepositoriesToDeleteRow) (more bool, why string, err error) {
	servers := []uuid.UUID{a.NodeID}
	if a.NodeRemovedAt != nil {
		if r.BackupPlace.Kind == placeDirectory {
			return false, "", nil // it was on that server
		}
		control, err := s.store.Queries().ControlNodes(ctx)
		if err != nil {
			return false, "", err
		}
		if len(control) == 0 {
			return false, notConnected, nil
		}
		servers[0] = control[0].ID
	}
	spec, err := s.placeSpec(r.BackupPlace)
	if err != nil {
		return false, "", err
	}
	resp, err := s.cfg.Ask(ctx, servers[0], &agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteRepository{
		DeleteRepository: &agentv1.DeleteRepositoryRequest{Place: spec, Repository: a.ID.String()},
	}}, nodes.MaxRequestTimeout/2)
	switch {
	case errors.Is(err, nodes.ErrOffline):
		return false, notConnected, nil
	case errors.Is(err, nodes.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return true, "", nil // asked again soon
	case err != nil:
		return false, "", err
	case resp.GetError().GetCode() == agentv1.AgentError_CODE_UNSUPPORTED:
		return false, sentence(agentTooOld), nil
	case resp.GetError() != nil:
		return false, sentence(resp.GetError().GetMessage()), nil
	case resp.GetDeleteRepository() == nil:
		return false, "The server did not say what became of them.", nil
	}
	return resp.GetDeleteRepository().GetMore(), "", nil
}

// notDeleted writes down why a removed project's backups are still there. It
// is tried again after a while, or soon if the server is only off.
func (s *Service) notDeleted(ctx context.Context, a db.ProjectsToForgetRow, why string) error {
	if why == a.DeleteProblem && why == notConnected {
		return nil
	}
	set := db.SetDeleteProblemParams{ID: a.ID, Problem: why}
	if why != notConnected {
		now := s.cfg.Now()
		set.TriedAt = &now
	}
	s.log.WarnContext(ctx, "the backups of a removed project could not be deleted", "account", a.Name, "why", why)
	return s.store.Queries().SetDeleteProblem(ctx, set)
}

// deleted forgets a repository that is gone from its place.
func (s *Service) deleted(ctx context.Context, a db.ProjectsToForgetRow, r db.RepositoriesToDeleteRow, more bool) error {
	if more {
		return nil
	}
	details := map[string]string{"name": a.Name, "place": placeName(r.BackupPlace.Kind, r.BackupPlace.Directory, r.BackupPlace.Endpoint, r.BackupPlace.Bucket)}
	if a.NodeRemovedAt != nil && r.BackupPlace.Kind == placeDirectory {
		details["left"] = "on the server that was removed"
	}
	s.log.InfoContext(ctx, "the backups of a removed project are deleted", "account", a.Name, "place", details["place"])
	return s.store.Tx(ctx, func(q *db.Queries) error {
		if err := q.DeleteRepositoryBackups(ctx, r.BackupRepository.ID); err != nil {
			return err
		}
		if err := q.DeleteBackupRepository(ctx, r.BackupRepository.ID); err != nil {
			return err
		}
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionBackupsDeleted, TargetType: "hosting_account", TargetID: a.ID.String(), Details: details,
		})
		return err
	})
}

// forget removes what was kept of a project so that it could come back, its
// secrets first of all, once it has no backups.
func (s *Service) forget(ctx context.Context, a db.ProjectsToForgetRow) error {
	return s.store.Tx(ctx, func(q *db.Queries) error {
		if kept, err := q.LockHostingAccount(ctx, a.ID); err != nil || kept.KeptUntil == nil {
			return err
		}
		if err := q.DeleteProjectBackups(ctx, a.ID); err != nil {
			return err
		}
		for _, forget := range []func(context.Context, uuid.UUID) error{
			q.DeleteProjectRestores, q.ForgetEnvironment, q.ForgetSshKeys, q.ForgetFtpAccounts, q.ForgetContainerVariables, q.ForgetContainerFiles,
			q.ForgetSiteLocks, q.DeleteAccountRegistryLogins, q.DeleteRemovedSiteDomains, q.ForgetHostingAccount,
		} {
			if err := forget(ctx, a.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
