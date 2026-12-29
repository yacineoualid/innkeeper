// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Putting backups back (ADR-0028, decision 7). A restore is a row, as a backup
// is. One in place waits for a backup of the present state, which can undo it.

var (
	errNoBackup    = connect.NewError(connect.CodeNotFound, "there is no such backup, or it is no longer kept")
	errRestoring   = connect.NewError(connect.CodeFailedPrecondition, "something is being put back into the project already: wait until that is done")
	errNotNow      = connect.NewError(connect.CodeFailedPrecondition, "the project is being backed up: try again once that is done")
	errNotAnswered = connect.NewError(connect.CodeFailedPrecondition, "the project's server did not answer in time; try again")
)

// source is what a server needs to read a backup.
func (s *Service) source(ctx context.Context, q *db.Queries, id uuid.UUID) (db.BackupToReadRow, *agentv1.BackupSource, error) {
	b, err := q.BackupToRead(ctx, id)
	if store.IsNotFound(err) || err == nil && b.RemovedAt != nil {
		return b, nil, errNoBackup
	}
	if err != nil {
		return b, nil, err
	}
	if s.cfg.Keyring == nil {
		return b, nil, errors.New("no key-encryption key to open secrets with")
	}
	password, err := s.cfg.Keyring.Open(b.BackupRepository.PasswordSealed, repositoryAAD(b.BackupRepository.ID))
	if err != nil {
		return b, nil, fmt.Errorf("open the repository's password: %w", err)
	}
	place, err := s.placeSpec(b.BackupPlace)
	return b, &agentv1.BackupSource{
		Account: b.AccountName, Repository: b.AccountID.String(), Place: place, Password: string(password), Snapshot: b.Backup.Snapshot,
	}, err
}

// listIn has the server list a folder of a backup.
func (s *Service) listIn(ctx context.Context, backupID, folder string, below, sizes bool) (db.BackupToReadRow, *agentv1.ListBackupFilesResponse, error) {
	id, err := uuid.Parse(backupID)
	if err != nil {
		return db.BackupToReadRow{}, nil, connect.NewError(connect.CodeInvalidArgument, "the backup ID is not valid")
	}
	b, src, err := s.source(ctx, s.store.Queries(), id)
	if err != nil {
		return b, nil, err
	}
	resp, err := s.cfg.Ask(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListBackupFiles{
		ListBackupFiles: &agentv1.ListBackupFilesRequest{Source: src, Path: folder, Below: below, FolderSizes: sizes},
	}}, nodes.MaxRequestTimeout)
	if err := readError(resp, err); err != nil {
		return b, nil, err
	}
	if resp.GetListBackupFiles() == nil {
		return b, nil, errors.New("the server's answer has no files")
	}
	return b, resp.GetListBackupFiles(), nil
}

// readError is why a server did not read a backup, or nil if it does.
func readError(resp *agentv1.AgentResponse, err error) error {
	switch {
	case errors.Is(err, nodes.ErrOffline):
		return connect.NewError(connect.CodeFailedPrecondition, "the project's server is not connected, so its backups cannot be read")
	case errors.Is(err, nodes.ErrBusy), errors.Is(err, nodes.ErrNoTunnel), errors.Is(err, context.DeadlineExceeded):
		return errNotAnswered
	case err != nil:
		return err
	}
	switch e := resp.GetError(); e.GetCode() {
	case agentv1.AgentError_CODE_UNSPECIFIED:
		return nil
	case agentv1.AgentError_CODE_NOT_FOUND:
		return connect.NewError(connect.CodeNotFound, "this is not in the backup")
	case agentv1.AgentError_CODE_UNSUPPORTED:
		return connect.NewError(connect.CodeFailedPrecondition, agentTooOld)
	case agentv1.AgentError_CODE_BUSY:
		return connect.NewError(connect.CodeResourceExhausted, e.GetMessage())
	default:
		return connect.NewError(connect.CodeFailedPrecondition, e.GetMessage())
	}
}

// cleanFile checks a path from the home, and returns it in its shortest form.
func cleanFile(p string) (string, error) {
	c := path.Clean("/" + p)[1:]
	if len(p) > 4096 || strings.ContainsRune(p, 0) || c != "" && !filepath.IsLocal(p) {
		return "", connect.NewError(connect.CodeInvalidArgument, "the path is not valid")
	}
	return c, nil
}

var fileTypes = map[agentv1.BackupFileType]backupv1.BackupFileType{
	agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE:   backupv1.BackupFileType_BACKUP_FILE_TYPE_FILE,
	agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER: backupv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER,
	agentv1.BackupFileType_BACKUP_FILE_TYPE_LINK:   backupv1.BackupFileType_BACKUP_FILE_TYPE_LINK,
	agentv1.BackupFileType_BACKUP_FILE_TYPE_OTHER:  backupv1.BackupFileType_BACKUP_FILE_TYPE_OTHER,
}

// ListBackupFiles returns what is in a folder of a backup.
func (s *Service) ListBackupFiles(ctx context.Context, req *backupv1.ListBackupFilesRequest) (*backupv1.ListBackupFilesResponse, error) {
	folder, err := cleanFile(req.GetPath())
	if err != nil {
		return nil, err
	}
	_, found, err := s.listIn(ctx, req.GetBackupId(), path.Join(filesIn, folder), false, false)
	if err != nil {
		return nil, s.fail(ctx, "list a backup's files", err)
	}
	out := &backupv1.ListBackupFilesResponse{Truncated: found.GetTruncated()}
	for _, f := range found.GetFiles() {
		out.Files = append(out.Files, &backupv1.BackupFile{Name: f.GetPath(), Type: fileTypes[f.GetType()], Size: f.GetSize(), ModifiedAt: f.GetModifiedAt()})
	}
	slices.SortFunc(out.Files, func(a, b *backupv1.BackupFile) int {
		isFile := func(f *backupv1.BackupFile) int {
			if f.GetType() == backupv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(isFile(a), isFile(b)), cmp.Compare(a.GetName(), b.GetName()))
	})
	return out, nil
}

// ListBackupDatabases returns the databases that are in a backup.
func (s *Service) ListBackupDatabases(ctx context.Context, req *backupv1.ListBackupDatabasesRequest) (*backupv1.ListBackupDatabasesResponse, error) {
	out := &backupv1.ListBackupDatabasesResponse{}
	b, found, err := s.listIn(ctx, req.GetBackupId(), "/databases", true, false)
	if connect.CodeOf(err) == connect.CodeNotFound && err != errNoBackup { //nolint:errorlint // this very one
		return out, nil // the project had none
	}
	if err != nil {
		return nil, s.fail(ctx, "list a backup's databases", err)
	}
	there, err := databasesOf(ctx, s.store.Queries(), b.AccountID)
	if err != nil {
		return nil, s.fail(ctx, "list the project's databases", err)
	}
	for _, f := range found.GetFiles() {
		engine, file, ok := strings.Cut(f.GetPath(), "/")
		name, _, dotted := strings.Cut(file, ".")
		if !ok || !dotted || f.GetType() != agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE || database.CheckEngine(engine) != nil || database.CheckFullName(b.AccountName, name) != nil {
			continue
		}
		i := slices.IndexFunc(out.Databases, func(d *backupv1.BackupDatabase) bool { return d.GetEngine() == engine && d.GetName() == name })
		if i < 0 {
			i = len(out.Databases)
			out.Databases = append(out.Databases, &backupv1.BackupDatabase{Engine: engine, Name: name, Exists: there[engine+" "+name]})
		}
		out.Databases[i].Bytes += f.GetSize()
	}
	slices.SortFunc(out.Databases, func(a, b *backupv1.BackupDatabase) int {
		return cmp.Or(cmp.Compare(a.GetEngine(), b.GetEngine()), cmp.Compare(a.GetName(), b.GetName()))
	})
	return out, nil
}

// Where a backup has files and volumes, as in the agent.
const (
	filesIn   = "/files"
	volumesIn = "/volumes"
)

// ListBackupContainerApps returns the container apps whose volumes are in a
// backup.
func (s *Service) ListBackupContainerApps(ctx context.Context, req *backupv1.ListBackupContainerAppsRequest) (*backupv1.ListBackupContainerAppsResponse, error) {
	out := &backupv1.ListBackupContainerAppsResponse{}
	b, found, err := s.listIn(ctx, req.GetBackupId(), volumesIn, false, true)
	if connect.CodeOf(err) == connect.CodeNotFound && err != errNoBackup { //nolint:errorlint // this very one
		return out, nil // the project had none
	}
	if err != nil {
		return nil, s.fail(ctx, "list a backup's volumes", err)
	}
	there, err := appsOf(ctx, s.store.Queries(), b.AccountID)
	if err != nil {
		return nil, s.fail(ctx, "list the project's container apps", err)
	}
	for _, f := range found.GetFiles() {
		// An app's name has no underscore.
		app, volume, ok := strings.Cut(f.GetPath(), "_")
		if !ok || volume == "" || f.GetType() != agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER || process.CheckName(app) != nil {
			continue
		}
		i := slices.IndexFunc(out.Apps, func(a *backupv1.BackupContainerApp) bool { return a.GetName() == app })
		if i < 0 {
			i = len(out.Apps)
			out.Apps = append(out.Apps, &backupv1.BackupContainerApp{Name: app, Exists: there[app]})
		}
		out.Apps[i].Volumes = append(out.Apps[i].Volumes, &backupv1.BackupVolume{Name: volume, Bytes: f.GetSize()})
	}
	slices.SortFunc(out.Apps, func(a, b *backupv1.BackupContainerApp) int { return cmp.Compare(a.GetName(), b.GetName()) })
	for _, a := range out.Apps {
		slices.SortFunc(a.Volumes, func(a, b *backupv1.BackupVolume) int { return cmp.Compare(a.GetName(), b.GetName()) })
	}
	return out, nil
}

// appsOf returns the names of a project's container apps.
func appsOf(ctx context.Context, q *db.Queries, account uuid.UUID) (map[string]bool, error) {
	rows, err := q.ListContainerApps(ctx, account)
	out := map[string]bool{}
	for _, r := range rows {
		out[r.Name] = true
	}
	return out, err
}

// databasesOf returns a project's databases, as "engine name".
func databasesOf(ctx context.Context, q *db.Queries, account uuid.UUID) (map[string]bool, error) {
	rows, err := q.ListDatabases(ctx, account)
	out := map[string]bool{}
	for _, r := range rows {
		if r.RemovedAt == nil {
			out[r.Engine+" "+r.Name] = true
		}
	}
	return out, err
}

// ListBackupMailboxes returns the mailboxes that are in a backup.
func (s *Service) ListBackupMailboxes(ctx context.Context, req *backupv1.ListBackupMailboxesRequest) (*backupv1.ListBackupMailboxesResponse, error) {
	id, err := uuid.Parse(req.GetBackupId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the backup ID is not valid")
	}
	b, src, err := s.source(ctx, s.store.Queries(), id)
	if err != nil {
		return nil, s.fail(ctx, "list a backup's mailboxes", err)
	}
	resp, err := s.cfg.Ask(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ListBackupMailboxes{
		ListBackupMailboxes: &agentv1.ListBackupMailboxesRequest{Source: src},
	}}, nodes.MaxRequestTimeout)
	if err := readError(resp, err); err != nil {
		return nil, s.fail(ctx, "list a backup's mailboxes", err)
	}
	there, err := mailboxesOf(ctx, s.store.Queries(), b.AccountID)
	if err != nil {
		return nil, s.fail(ctx, "list the project's mailboxes", err)
	}
	out := &backupv1.ListBackupMailboxesResponse{}
	for _, m := range resp.GetListBackupMailboxes().GetMailboxes() {
		_, exists := there[m.GetAddress()]
		box := &backupv1.BackupMailbox{Address: m.GetAddress(), Messages: m.GetMessages(), Bytes: m.GetBytes(), Exists: exists}
		for _, f := range m.GetFolders() {
			box.Folders = append(box.Folders, &backupv1.BackupMailFolder{Name: f.GetName(), Messages: f.GetMessages(), Bytes: f.GetBytes()})
		}
		out.Mailboxes = append(out.Mailboxes, box)
	}
	return out, nil
}

// mailboxesOf returns the IDs of a project's mailboxes, by their addresses.
func mailboxesOf(ctx context.Context, q *db.Queries, account uuid.UUID) (map[string]uuid.UUID, error) {
	rows, err := q.ProjectMailboxes(ctx, account)
	out := map[string]uuid.UUID{}
	for _, r := range rows {
		out[r.Address] = r.ID
	}
	return out, err
}

// maxItems is how many parts one restore puts back, as in the agent.
const maxItems = 50

// checkItems checks what is to be put back, and returns it in its shortest
// form. exists tells which databases the project has, apps which container apps,
// and mail which mailboxes.
func checkItems(account string, items []*backupv1.RestoreItem, inPlace bool, exists, apps map[string]bool, mail map[string]uuid.UUID) ([]*backupv1.RestoreItem, error) {
	bad := func(format string, args ...any) ([]*backupv1.RestoreItem, error) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf(format, args...))
	}
	if n := len(items); n == 0 || n > maxItems {
		return bad("choose 1 to %d parts of the backup", maxItems)
	}
	var out []*backupv1.RestoreItem
	var files []string
	seen := map[string]bool{}
	for _, i := range items {
		switch i := i.GetItem().(type) {
		case *backupv1.RestoreItem_File:
			p, err := cleanFile(i.File)
			if err != nil {
				return nil, err
			}
			if inPlace && (p == "" || p == "sites") {
				return bad("choose single sites or folders to put back in place, or put them beside what is there")
			}
			if first, _, _ := strings.Cut(p, "/"); inPlace && first == ".innkeeper" {
				return bad("what is in .innkeeper is the server's own, and is not put back in place")
			}
			for _, f := range files {
				if f == p || f == "" || p == "" || strings.HasPrefix(p, f+"/") || strings.HasPrefix(f, p+"/") {
					return bad("%s and %s are one in the other: choose one of them", cmp.Or(f, "the home"), cmp.Or(p, "the home"))
				}
			}
			files = append(files, p)
			out = append(out, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_File{File: p}})
		case *backupv1.RestoreItem_Database:
			d := i.Database
			key := d.GetEngine() + " " + d.GetName()
			switch {
			case database.CheckEngine(d.GetEngine()) != nil || database.CheckFullName(account, d.GetName()) != nil || seen[key]:
				return bad("the database %q cannot be put back", d.GetName())
			case inPlace && !exists[key]:
				return bad("the project no longer has a database %s: put it back beside what is there", d.GetName())
			}
			seen[key] = true
			out = append(out, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_Database{Database: &backupv1.RestoreDatabase{Engine: d.GetEngine(), Name: d.GetName(), To: d.GetName()}}})
		case *backupv1.RestoreItem_ContainerApp:
			name := i.ContainerApp
			switch {
			case process.CheckName(name) != nil || seen["app "+name]:
				return bad("the data of the container app %q cannot be put back", name)
			case inPlace && !apps[name]:
				return bad("the project no longer has a container app %s: put its data beside what is there, or add the app first", name)
			}
			seen["app "+name] = true
			out = append(out, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_ContainerApp{ContainerApp: name}})
		case *backupv1.RestoreItem_Mailbox:
			m := i.Mailbox
			if _, ok := mail[m.GetAddress()]; !ok {
				return bad("the project has no mailbox %s: add it first, then put its messages back", m.GetAddress())
			}
			if len(m.GetFolder()) > 1000 || strings.ContainsFunc(m.GetFolder(), unicode.IsControl) {
				return bad("the name of the mailbox's folder is not valid")
			}
			key, whole := "mail "+m.GetAddress()+" ", "mail "+m.GetAddress()+" all"
			if m.GetFolder() == "" {
				key = whole
			} else {
				key += "in " + m.GetFolder()
			}
			if seen[key] || seen[whole] || key == whole && seen["mail "+m.GetAddress()] {
				return bad("choose %s as a whole, or some of its folders", m.GetAddress())
			}
			seen[key], seen["mail "+m.GetAddress()] = true, true
			out = append(out, &backupv1.RestoreItem{Item: &backupv1.RestoreItem_Mailbox{Mailbox: &backupv1.RestoreMailbox{Address: m.GetAddress(), Folder: m.GetFolder()}}})
		default:
			return bad("a part of the backup is not named")
		}
	}
	return out, nil
}

// RestoreBackup adds a restore, and before one in place, a backup of the
// present state.
func (s *Service) RestoreBackup(ctx context.Context, req *backupv1.RestoreBackupRequest) (*backupv1.RestoreBackupResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetBackupId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the backup ID is not valid")
	}
	ip, now := auth.PeerAddr(ctx), s.cfg.Now()
	var made db.Restore
	err = s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		b, err := q.BackupToRead(ctx, id)
		if store.IsNotFound(err) {
			return errNoBackup
		}
		if err != nil {
			return err
		}
		a, err := s.settled(ctx, q, b.AccountID.String())
		if err != nil {
			return err
		}
		exists, err := databasesOf(ctx, q, a.ID)
		if err != nil {
			return err
		}
		apps, err := appsOf(ctx, q, a.ID)
		if err != nil {
			return err
		}
		mail, err := mailboxesOf(ctx, q, a.ID)
		if err != nil {
			return err
		}
		items, err := checkItems(a.Name, req.GetItems(), req.GetInPlace(), exists, apps, mail)
		if err != nil {
			return err
		}
		// Nothing of a mailbox changes, so there is no state of before to keep.
		inPlace := req.GetInPlace() && slices.ContainsFunc(items, func(i *backupv1.RestoreItem) bool { return i.GetMailbox() == nil })
		at := b.Backup.CreatedAt.In(s.cfg.Location)
		row := db.InsertRestoreParams{
			AccountID: a.ID, BackupID: b.Backup.ID, BackupAt: b.Backup.CreatedAt, InPlace: inPlace,
			Folder: "restored-" + at.Format("2006-01-02-1504"), CreatedBy: &p.UserID, Now: now,
		}
		if inPlace {
			row.Folder = ""
			if place, err := currentPlace(ctx, q); err != nil {
				return err
			} else if place == nil {
				return errNoPlace
			}
			before, err := q.InsertBackup(ctx, db.InsertBackupParams{AccountID: &a.ID, Kind: kindBefore, CreatedBy: &p.UserID, Now: now})
			if store.IsUniqueViolation(err) {
				return errNotNow
			}
			if err != nil {
				return err
			}
			row.BeforeID = &before.ID
		} else {
			for _, i := range items {
				if d := i.GetDatabase(); d != nil {
					if d.To, err = s.cfg.AddDatabase(ctx, tx, q, a, d.GetEngine(), d.GetName(), at, &p.UserID, &ip); err != nil {
						return err
					}
				}
			}
		}
		if row.Items, err = marshalItems(items); err != nil {
			return err
		}
		made, err = q.InsertRestore(ctx, row)
		if store.IsUniqueViolation(err) {
			return errRestoring
		}
		if err != nil {
			return err
		}
		_, err = audit.Append(ctx, q, now, audit.Event{
			Action: audit.ActionBackupRestored, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: a.ID.String(),
			Details: map[string]string{
				"name": a.Name, "backup": b.Backup.ID.String(), "restore": made.ID.String(), "in_place": strconv.FormatBool(inPlace), "what": describe(items),
			},
		})
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "start a restore", err)
	}
	s.Wake()
	list, err := s.restores(ctx, s.store.Queries(), made.AccountID)
	i := slices.IndexFunc(list, func(r *backupv1.Restore) bool { return r.GetId() == made.ID.String() })
	if err != nil || i < 0 {
		return nil, s.fail(ctx, "read the restore", errors.Join(err, errors.New("it is not there")))
	}
	return &backupv1.RestoreBackupResponse{Restore: list[i]}, nil
}

// describe names what is put back, for the audit log.
func describe(items []*backupv1.RestoreItem) string {
	var out []string
	for _, i := range items {
		if d := i.GetDatabase(); d != nil {
			name := d.GetEngine() + " database " + d.GetName()
			if d.GetTo() != d.GetName() {
				name += " to " + d.GetTo()
			}
			out = append(out, name)
			continue
		}
		if app := i.GetContainerApp(); app != "" {
			out = append(out, "data of the container app "+app)
			continue
		}
		if m := i.GetMailbox(); m != nil {
			name := "mail of " + m.GetAddress()
			if m.GetFolder() != "" {
				name += " in " + m.GetFolder()
			}
			out = append(out, name)
			continue
		}
		out = append(out, "~/"+i.GetFile())
	}
	s := []rune(strings.Join(out, ", "))
	if len(s) > 1000 {
		s = append(s[:1000], '…')
	}
	return string(s)
}

func marshalItems(items []*backupv1.RestoreItem) ([]byte, error) {
	out := make([]json.RawMessage, 0, len(items))
	for _, i := range items {
		b, err := protojson.Marshal(i)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return json.Marshal(out)
}

func unmarshalItems(b []byte) ([]*backupv1.RestoreItem, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := make([]*backupv1.RestoreItem, 0, len(raw))
	for _, r := range raw {
		i := &backupv1.RestoreItem{}
		if err := protojson.Unmarshal(r, i); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

var restoreStates = map[string]backupv1.RestoreState{
	stateWaiting: backupv1.RestoreState_RESTORE_STATE_WAITING, stateRunning: backupv1.RestoreState_RESTORE_STATE_RUNNING,
	stateSucceeded: backupv1.RestoreState_RESTORE_STATE_SUCCEEDED, stateIncomplete: backupv1.RestoreState_RESTORE_STATE_INCOMPLETE,
	stateFailed: backupv1.RestoreState_RESTORE_STATE_FAILED,
}

// restores returns a project's restores, the newest first.
func (s *Service) restores(ctx context.Context, q *db.Queries, account uuid.UUID) ([]*backupv1.Restore, error) {
	rows, err := q.ListRestores(ctx, account)
	if err != nil {
		return nil, err
	}
	var out []*backupv1.Restore
	for _, r := range rows {
		items, err := unmarshalItems(r.Items)
		if err != nil {
			return nil, err
		}
		m := &backupv1.Restore{
			Id: r.ID.String(), BackupAt: timestamppb.New(r.BackupAt), InPlace: r.InPlace, Items: items, State: restoreStates[r.State],
			CreatedAt: timestamppb.New(r.CreatedAt), Problem: strings.TrimSpace(r.LeftOut + " " + r.Problem), Whole: r.Whole,
			Messages: uint64(r.Messages), //nolint:gosec // not negative
		}
		if r.State == stateWaiting && (r.BeforeState == stateWaiting || r.BeforeState == stateRunning) {
			m.State = backupv1.RestoreState_RESTORE_STATE_BACKING_UP
		}
		if r.EndedAt != nil {
			m.EndedAt = timestamppb.New(*r.EndedAt)
			m.Folder = r.Folder
		}
		out = append(out, m)
	}
	return out, nil
}

// stepRestores goes on with the restores, and reports whether one is open.
func (s *Service) stepRestores(ctx context.Context) (bool, error) {
	open, err := s.store.Queries().OpenRestores(ctx)
	if err != nil || len(open) == 0 {
		return false, err
	}
	var errs []error
	for _, r := range open {
		switch {
		case r.RemovedAt != nil:
			errs = append(errs, s.failRestore(ctx, r, "The project was removed."))
		case r.NodeRemovedAt != nil:
			errs = append(errs, s.failRestore(ctx, r, "The project's server was removed."))
		case r.State == stateRunning:
			errs = append(errs, s.followRestore(ctx, r))
		case r.Whole:
			errs = append(errs, s.beginWhole(ctx, r))
		case r.InPlace && (r.BeforeState == stateWaiting || r.BeforeState == stateRunning):
		case r.InPlace && r.BeforeState != stateSucceeded && r.BeforeState != stateIncomplete:
			errs = append(errs, s.failRestore(ctx, r, "The present state could not be backed up first, so nothing was changed. "+cmp.Or(r.BeforeProblem, "That backup is gone.")))
		default:
			errs = append(errs, s.beginRestore(ctx, r))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return len(open) > 0, err
	}
	// Some may have ended by now.
	open, err = s.store.Queries().OpenRestores(ctx)
	return len(open) > 0, err
}

// beginWhole has the server put a whole project back, once it has the account
// and all that is to be filled.
func (s *Service) beginWhole(ctx context.Context, r db.OpenRestoresRow) error {
	if waits, err := s.store.Queries().ProjectWaitsForServer(ctx, r.AccountID); err != nil || waits {
		return err
	}
	return s.beginRestore(ctx, r)
}

// beginRestore has the server start a restore. One that is not connected, or
// busy, is asked again later.
func (s *Service) beginRestore(ctx context.Context, r db.OpenRestoresRow) error {
	q := s.store.Queries()
	if r.BackupID == nil {
		return s.failRestore(ctx, r, "The backup is no longer kept, so nothing was changed.")
	}
	_, src, err := s.source(ctx, q, *r.BackupID)
	if err == errNoBackup { //nolint:errorlint // this very one
		return s.failRestore(ctx, r, "The backup is no longer kept, so nothing was changed.")
	}
	var items []*backupv1.RestoreItem
	if err == nil {
		items, err = unmarshalItems(r.Items)
	}
	var mail map[string]uuid.UUID
	if err == nil {
		mail, err = mailboxesOf(ctx, q, r.AccountID)
	}
	if err != nil {
		return errors.Join(err, s.failRestore(ctx, r, "The control plane could not prepare the restore; its log says why. Nothing was changed."))
	}
	req := &agentv1.StartRestoreRequest{Id: r.ID.String(), Source: src, Folder: r.Folder, Whole: r.Whole}
	for _, i := range items {
		if _, home := i.GetItem().(*backupv1.RestoreItem_File); home && r.Whole {
			continue // it goes without saying
		}
		out := &agentv1.RestoreItem{}
		switch i := i.GetItem().(type) {
		case *backupv1.RestoreItem_File:
			out.Item = &agentv1.RestoreItem_File{File: i.File}
		case *backupv1.RestoreItem_Database:
			out.Item = &agentv1.RestoreItem_Database{Database: &agentv1.RestoreDatabase{Engine: i.Database.GetEngine(), Name: i.Database.GetName(), To: i.Database.GetTo()}}
		case *backupv1.RestoreItem_ContainerApp:
			out.Item = &agentv1.RestoreItem_ContainerApp{ContainerApp: i.ContainerApp}
		case *backupv1.RestoreItem_Mailbox:
			to, ok := mail[i.Mailbox.GetAddress()]
			if !ok {
				return s.failRestore(ctx, r, "The mailbox "+i.Mailbox.GetAddress()+" was removed meanwhile, so nothing was changed.")
			}
			out.Item = &agentv1.RestoreItem_Mailbox{Mailbox: &agentv1.RestoreMailbox{Address: i.Mailbox.GetAddress(), Folder: i.Mailbox.GetFolder(), To: to.String()}}
		}
		req.Items = append(req.Items, out)
	}
	now := s.cfg.Now()
	if n, err := q.SetRestoreState(ctx, db.SetRestoreStateParams{ID: r.ID, State: stateRunning, StartedAt: &now}); err != nil || n == 0 {
		return err
	}
	resp, err := s.cfg.Ask(ctx, r.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_StartRestore{StartRestore: req}}, nodes.MaxRequestTimeout/2)
	code := resp.GetError().GetCode()
	switch {
	case errors.Is(err, nodes.ErrOffline), errors.Is(err, nodes.ErrBusy), code == agentv1.AgentError_CODE_BUSY:
		_, err := q.SetRestoreState(ctx, db.SetRestoreStateParams{ID: r.ID, State: stateWaiting})
		return err
	case err != nil:
		return nil //nolint:nilerr // it may have started all the same: followRestore finds out
	case code == agentv1.AgentError_CODE_UNSUPPORTED:
		return s.failRestore(ctx, r, "The server's agent is too old to put backups back: update the innkeeper-agent package on it. Nothing was changed.")
	case resp.GetError() != nil:
		return s.failRestore(ctx, r, sentence(resp.GetError().GetMessage())+" Nothing was changed.")
	}
	s.log.InfoContext(ctx, "a restore started", "restore", r.ID, "account", r.AccountName, "in_place", r.InPlace)
	return nil
}

// followRestore asks how a restore does.
func (s *Service) followRestore(ctx context.Context, r db.OpenRestoresRow) error {
	resp, err := s.cfg.Ask(ctx, r.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_ReadRestore{
		ReadRestore: &agentv1.ReadRestoreRequest{Id: r.ID.String(), Account: r.AccountName},
	}}, 0)
	ago := s.cfg.Now().Sub(*r.StartedAt)
	if err != nil || resp.GetReadRestore() == nil {
		// A server that is off goes on once it is back, so it may take its time.
		switch {
		case resp.GetError().GetCode() == agentv1.AgentError_CODE_NOT_FOUND && ago > unknownFor:
			return s.failRestore(ctx, r, "The server knows nothing of the restore: look at what is there before you try again.")
		case ago > restoreLostAfter:
			return s.failRestore(ctx, r, "The server has not said for a week what became of the restore. Look at what is there before you try again.")
		}
		return nil
	}
	got := resp.GetReadRestore().GetResult()
	if got == nil {
		return nil
	}
	state, problem := stateSucceeded, got.GetMissing()
	switch {
	case got.GetProblem() != "":
		state, problem = stateFailed, strings.TrimSpace(got.GetProblem()+" "+got.GetMissing())
	case problem != "":
		state = stateIncomplete
	}
	return s.finishRestore(ctx, r, state, problem, got.GetFolder(), got.GetMessages())
}

// restoreLostAfter is how long a server may say nothing of a restore.
const restoreLostAfter = 7 * 24 * time.Hour

func (s *Service) failRestore(ctx context.Context, r db.OpenRestoresRow, why string) error {
	return s.finishRestore(ctx, r, stateFailed, why, "", 0)
}

// finishRestore writes down what came of a restore. A whole project runs from
// then on, unless it failed: without its data, it could do harm, such as offer
// an app's installer to whoever comes first.
func (s *Service) finishRestore(ctx context.Context, r db.OpenRestoresRow, state, problem, folder string, messages uint64) error {
	if r.Whole && state == stateSucceeded && r.LeftOut != "" {
		state = stateIncomplete
	}
	err := s.store.TxPgx(ctx, func(tx pgx.Tx, q *db.Queries) error {
		n, err := q.FinishRestore(ctx, db.FinishRestoreParams{ID: r.ID, State: state, Problem: sentence(problem), Folder: folder, Messages: int64(min(messages, math.MaxInt64)), Now: s.cfg.Now()}) //nolint:gosec // capped
		if err != nil || n == 0 || !r.Whole || state == stateFailed {
			return err
		}
		return s.release(ctx, tx, q, r.AccountID)
	})
	if err != nil {
		return err
	}
	if r.Whole {
		s.Wake() // it is backed up now
	}
	s.log.InfoContext(ctx, "a restore ended", "restore", r.ID, "account", r.AccountName, "state", state, "problem", problem)
	return nil
}
