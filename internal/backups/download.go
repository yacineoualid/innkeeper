// SPDX-License-Identifier: AGPL-3.0-only

package backups

import (
	"cmp"
	"context"
	"net/http"
	"path"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	backupv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/backup/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/download"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// Downloads from backups (ADR-0028, decision 7). The project's server reads
// the backup and packs what is asked for on the way.

// DownloadPath is where downloads are served, followed by the ticket.
const DownloadPath = "/backups/download/"

// part is what a link is for.
type part struct {
	backup, project uuid.UUID
	// path is a file or a folder in the backup, and base its name; or engine
	// and base are a database's.
	path, engine, base string
	// mailbox is the address of one, instead of a path.
	mailbox string
	// all is everything, instead of a path.
	all bool
}

// partOf checks what is to be downloaded, and says it for the audit log.
func partOf(account string, req *backupv1.CreateBackupDownloadRequest) (p part, what string, err error) {
	bad := func(msg string) (part, string, error) {
		return part{}, "", connect.NewError(connect.CodeInvalidArgument, msg)
	}
	switch i := req.GetPart().(type) {
	case *backupv1.CreateBackupDownloadRequest_File:
		file, err := cleanFile(i.File)
		if err != nil {
			return part{}, "", err
		}
		p.path, p.base = path.Join(filesIn, file), path.Base(file)
		if file == "" {
			p.base = account
		}
		return p, "~/" + file, nil
	case *backupv1.CreateBackupDownloadRequest_Database:
		d := i.Database
		if database.CheckEngine(d.GetEngine()) != nil || database.CheckFullName(account, d.GetName()) != nil {
			return bad("the project has no such database")
		}
		p.engine, p.base = d.GetEngine(), d.GetName()
		return p, d.GetEngine() + " database " + d.GetName(), nil
	case *backupv1.CreateBackupDownloadRequest_Volume:
		app, volume := i.Volume.GetContainerApp(), i.Volume.GetName()
		if process.CheckName(app) != nil || volume == "" || len(volume) > 255 || strings.ContainsAny(volume, "/\x00") {
			return bad("the volume's name is not valid")
		}
		p.base = app + "_" + volume
		p.path = path.Join(volumesIn, p.base, "_data")
		return p, "volume " + volume + " of the container app " + app, nil
	case *backupv1.CreateBackupDownloadRequest_Mailbox:
		address, err := post.CheckAddress(i.Mailbox)
		if err != nil {
			return bad(err.Error())
		}
		p.mailbox, p.base = address, address
		return p, "mailbox " + address, nil
	case *backupv1.CreateBackupDownloadRequest_All:
		if i.All {
			p.all, p.base = true, account
			return p, "everything", nil
		}
	}
	return bad("say what to download")
}

// CreateBackupDownload returns a link to a part of a backup.
func (s *Service) CreateBackupDownload(ctx context.Context, req *backupv1.CreateBackupDownloadRequest) (*backupv1.CreateBackupDownloadResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(req.GetBackupId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the backup ID is not valid")
	}
	ip := auth.PeerAddr(ctx)
	out := &backupv1.CreateBackupDownloadResponse{}
	err = s.store.Tx(ctx, func(q *db.Queries) error {
		b, err := q.BackupToRead(ctx, id)
		if store.IsNotFound(err) || err == nil && b.RemovedAt != nil {
			return errNoBackup
		}
		if err != nil {
			return err
		}
		want, what, err := partOf(b.AccountName, req)
		if err != nil {
			return err
		}
		if _, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: audit.ActionBackupDownloaded, ActorUserID: &p.UserID, ActorIP: &ip, TargetType: "hosting_account", TargetID: b.AccountID.String(),
			Details: map[string]string{"name": b.AccountName, "backup": id.String(), "what": what},
		}); err != nil {
			return err
		}
		want.backup, want.project = id, b.AccountID
		url, expires, err := s.links.Add(p, want)
		out.Url, out.ExpiresAt = url, timestamppb.New(expires)
		return err
	})
	if err != nil {
		return nil, s.fail(ctx, "make a link to a part of a backup", err)
	}
	return out, nil
}

// Routes returns the service's plain HTTP handlers, outside /rpc/, by pattern.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{s.links.Pattern(): s.links}
}

// openDownload has the project's server send a part of a backup.
func (s *Service) openDownload(ctx context.Context, p part) (download.Content, error) {
	b, src, err := s.source(ctx, s.store.Queries(), p.backup)
	if err != nil {
		return download.Content{}, s.fail(ctx, "open a backup for a download", err)
	}
	req := &agentv1.DownloadBackupRequest{Source: src, Part: &agentv1.DownloadBackupRequest_Path{Path: p.path}}
	switch {
	case p.engine != "":
		req.Part = &agentv1.DownloadBackupRequest_Database{Database: &agentv1.BackupDatabase{Engine: p.engine, Name: p.base}}
	case p.mailbox != "":
		req.Part = &agentv1.DownloadBackupRequest_Mailbox{Mailbox: p.mailbox}
	case p.all:
		all := &agentv1.AllOfBackup{}
		if s.cfg.Along != nil {
			if all.Texts, err = s.cfg.Along(ctx, p.project); err != nil {
				return download.Content{}, s.fail(ctx, "write down a project's settings for a download", err)
			}
		}
		req.Part = &agentv1.DownloadBackupRequest_All{All: all}
	}
	tun, resp, err := s.cfg.OpenTunnel(ctx, b.NodeID, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_DownloadBackup{DownloadBackup: req}}, nodes.MaxRequestTimeout)
	if err := readError(resp, err); err != nil {
		if tun != nil {
			tun.Close()
		}
		return download.Content{}, s.fail(ctx, "start a download from a backup", err)
	}
	c := download.Content{Name: p.base, Size: resp.GetDownloadBackup().Size, Tunnel: tun}
	switch {
	case p.engine != "":
		c.Name += ".sql.gz"
	case resp.GetDownloadBackup().GetType() == agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER:
		c.Name = cmp.Or(c.Name, "files") + ".zip"
	}
	return c, nil
}
