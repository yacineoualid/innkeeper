// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"syscall"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/backup"
	"github.com/yacineoualid/innkeeper/internal/agent/dump"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// Parts of backups go to whoever downloads them through a tunnel (ADR-0028,
// decision 7). Nothing of them is written to the server's disk.

// maxBackupDownloads is how many go on at once. Each keeps restic running for
// as long as somebody's connection takes.
const maxBackupDownloads = 3

// download answers what a part of a backup is, and sends it.
func (r *restores) download(ctx context.Context, req *agentv1.AgentRequest) *agentv1.AgentResponse {
	q := req.GetDownloadBackup()
	select {
	case r.downloads <- struct{}{}:
	default:
		return refusal(agentv1.AgentError_CODE_BUSY, "as many downloads from backups go on as the server allows")
	}
	free := sync.OnceFunc(func() { <-r.downloads })
	reader, resp := r.reader(ctx, q.GetSource())
	if resp != nil {
		free()
		return resp
	}
	reader = reader.Slow()
	var write func(ctx context.Context, w io.Writer) error
	switch p := q.GetPart().(type) {
	case *agentv1.DownloadBackupRequest_Path:
		write, resp = r.pathOf(ctx, reader, p.Path)
	case *agentv1.DownloadBackupRequest_Database:
		write, resp = r.scriptOf(ctx, reader, q.GetSource().GetAccount(), p.Database)
	case *agentv1.DownloadBackupRequest_Mailbox:
		write, resp = messagesOf(ctx, reader, p.Mailbox)
	case *agentv1.DownloadBackupRequest_All:
		write, resp = r.allOf(ctx, reader, q.GetSource().GetAccount(), p.All.GetTexts())
	default:
		resp = refusal(agentv1.AgentError_CODE_UNSUPPORTED, "this agent does not know what to send; update it")
	}
	if write == nil {
		free()
		return resp
	}
	opener, _ := tunnelsFrom(ctx)
	tun, err := openTunnel(ctx, req)
	if err != nil {
		free()
		return refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	go func() { //nolint:contextcheck // it lasts as long as the stream, not the request
		ctx, cancel := context.WithCancel(opener.base)
		defer cancel()
		over := drainTunnel(tun)
		go func() {
			select {
			case <-over: // nobody takes it any longer
				cancel()
			case <-ctx.Done():
			}
		}()
		end := &agentv1.TunnelEnd{}
		w := bufio.NewWriterSize(tunnelWriter{tun}, terminalChunk)
		if err := errors.Join(write(ctx, w), w.Flush()); err != nil {
			end = &agentv1.TunnelEnd{ExitCode: 1, Reason: oneLine(err)}
			if ctx.Err() == nil {
				r.log.Warn("a download from a backup broke off", "account", q.GetSource().GetAccount(), "error", err)
			}
		}
		free()
		endTunnel(tun, end, over, tunnelLinger)
	}()
	return resp
}

// tunnelWriter sends what is written to it through a tunnel.
type tunnelWriter struct{ tun tunnel }

func (t tunnelWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		part := p[:min(len(p), terminalChunk)]
		if err := t.tun.Send(&agentv1.TunnelRequest{Data: append([]byte(nil), part...)}); err != nil {
			return n, err
		}
		n, p = n+len(part), p[len(part):]
	}
	return n, nil
}

func downloadAnswer(kind agentv1.BackupFileType, size *uint64) *agentv1.AgentResponse {
	return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_DownloadBackup{DownloadBackup: &agentv1.DownloadBackupResponse{Type: kind, Size: size}}}
}

// pathOf returns what writes a file, or a folder as a ZIP archive.
func (r *restores) pathOf(ctx context.Context, reader *backup.Reader, name string) (func(context.Context, io.Writer) error, *agentv1.AgentResponse) {
	if !overlap(name, backup.InFiles) && !overlap(name, backup.InVolumes) {
		return nil, refusal(agentv1.AgentError_CODE_INVALID, "only files, and the volumes of container apps, can be downloaded")
	}
	var node backup.Node
	err := reader.List(ctx, name, false, func(n backup.Node) error {
		if n.Path != name {
			return nil
		}
		node = n
		return errEnough
	})
	switch {
	case err != nil && !errors.Is(err, errEnough):
		return nil, refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	case node.Path == "":
		return nil, refusal(agentv1.AgentError_CODE_NOT_FOUND, "the backup has no such file")
	case node.Type == backup.TypeFolder:
		return func(ctx context.Context, w io.Writer) error { return reader.CopyFolder(ctx, name, backup.Zip, w) },
			downloadAnswer(agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER, nil)
	case node.Type == backup.TypeFile:
		return func(ctx context.Context, w io.Writer) error { return reader.Copy(ctx, name, w) },
			downloadAnswer(agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, &node.Size)
	}
	return nil, refusal(agentv1.AgentError_CODE_INVALID, "this is a link or a special file: download the folder that it is in")
}

// messagesOf returns what writes the messages of a mailbox as a ZIP archive. The backup says
// itself which mailbox had the address.
func messagesOf(ctx context.Context, reader *backup.Reader, address string) (func(context.Context, io.Writer) error, *agentv1.AgentResponse) {
	facts, err := reader.Server(ctx)
	if err != nil {
		return nil, refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	for id, a := range facts.Mailboxes {
		if a == address {
			return func(ctx context.Context, w io.Writer) error { return reader.CopyFolder(ctx, mailIn(id), backup.Zip, w) },
				downloadAnswer(agentv1.BackupFileType_BACKUP_FILE_TYPE_FOLDER, nil)
		}
	}
	return nil, refusal(agentv1.AgentError_CODE_NOT_FOUND, "the backup has no such mailbox")
}

// scriptOf returns what writes a database as SQL, compressed.
func (r *restores) scriptOf(ctx context.Context, reader *backup.Reader, acct string, d *agentv1.BackupDatabase) (func(context.Context, io.Writer) error, *agentv1.AgentResponse) {
	if err := errors.Join(database.CheckEngine(d.GetEngine()), database.CheckFullName(acct, d.GetName())); err != nil {
		return nil, refusal(agentv1.AgentError_CODE_INVALID, err.Error())
	}
	e := r.databases.engines[d.GetEngine()]
	if e == nil {
		return nil, refusal(agentv1.AgentError_CODE_UNSUPPORTED, "this agent does not run "+engineName(d.GetEngine()))
	}
	as, err := r.host.DumpAs()
	if err != nil {
		return nil, refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	names, err := databaseFiles(ctx, reader, d.GetEngine(), d.GetName())
	if err != nil {
		return nil, refusal(agentv1.AgentError_CODE_FAILED, oneLine(err))
	}
	if len(names) == 0 {
		return nil, refusal(agentv1.AgentError_CODE_NOT_FOUND, "the backup has no such database")
	}
	return func(ctx context.Context, w io.Writer) error {
		z, err := gzip.NewWriterLevel(w, gzip.BestSpeed)
		if err != nil {
			return err
		}
		z.Name = d.GetName() + ".sql"
		if err := writeScript(ctx, reader, e, d.GetEngine(), d.GetName(), as, z); err != nil {
			return err
		}
		return z.Close()
	}, downloadAnswer(agentv1.BackupFileType_BACKUP_FILE_TYPE_FILE, nil)
}

// writeScript writes a database of a backup as SQL.
func writeScript(ctx context.Context, reader *backup.Reader, e Engine, engine, name string, as *syscall.Credential, w io.Writer) error {
	if err := e.Script(ctx, dump.ScriptRequest{Database: name, As: as, Copy: func(ctx context.Context, suffix string, w io.Writer) error {
		return reader.Copy(ctx, path.Join(backup.InDatabases, engine, name+suffix), w)
	}}, w); err != nil {
		return fmt.Errorf("the database %s: %w", name, err)
	}
	return nil
}

// databaseFiles returns the names of the files that a backup has of a
// database, or of all of an engine's without a name.
func databaseFiles(ctx context.Context, reader *backup.Reader, engine, name string) ([]string, error) {
	var names []string
	err := reader.List(ctx, path.Join(backup.InDatabases, engine), false, func(f backup.Node) error {
		if n := path.Base(f.Path); f.Type == backup.TypeFile && (name == "" || strings.HasPrefix(n, name+".")) {
			names = append(names, n)
		}
		return nil
	})
	return names, err
}
