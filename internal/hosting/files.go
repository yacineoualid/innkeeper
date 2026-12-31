// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// The panel's file manager (ADR-0024, decision 6): a project's files, as
// its user, in its cage, on its server, through OpenSSH's sftp-server. The
// API's paths are relative to the project's home; the agent gets absolute
// ones and checks them again. Changes are audited with their paths; reads
// are not.

const (
	// maxEditorFile is the largest file the editor opens or saves, and maxPicture the largest picture that
	// is shown.
	maxEditorFile = 2 << 20
	maxPicture    = 8 << 20
	// leastFind and mostFind are how many letters somebody looks for in the names of files.
	leastFind, mostFind = 2, 100
	// maxFilePath is the longest path accepted, in bytes (Linux's PATH_MAX).
	maxFilePath = 4096
	// fileChunk is how much of a saved file one tunnel message carries.
	fileChunk = 64 << 10
	// fileTimeout is how long the server has to answer a file request,
	// starting sftp-server included.
	fileTimeout = 30 * time.Second
	// fileTransferTimeout is how long a read or a save may take in all.
	fileTransferTimeout = time.Minute
)

// askFunc asks a node's agent and waits for the answer; tests replace it.
type askFunc func(ctx context.Context, node uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error)

type fileHandler struct{ s *Service }

// fileTarget is the project a file call works on, and who calls.
type fileTarget struct {
	user uuid.UUID
	a    db.HostingAccount
	home string
}

func (h fileHandler) target(ctx context.Context, projectID string) (fileTarget, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return fileTarget{}, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	id, err := uuid.Parse(projectID)
	if err != nil {
		return fileTarget{}, connect.NewError(connect.CodeInvalidArgument, "the project ID is not valid")
	}
	a, err := h.s.store.Queries().GetHostingAccount(ctx, id)
	if store.IsNotFound(err) || (err == nil && a.RemovedAt != nil) {
		return fileTarget{}, errNoProject
	}
	if err != nil {
		return fileTarget{}, h.s.fail(ctx, "read the project", err)
	}
	return fileTarget{user: p.UserID, a: a, home: account.Home(a.Name)}, nil
}

// abs turns a path relative to the home into the server's absolute path.
// It returns that and the cleaned relative path, "" for the home.
func (t fileTarget) abs(rel string) (absolute, clean string, err error) {
	if len(rel) > maxFilePath || strings.ContainsRune(rel, 0) || !utf8.ValidString(rel) {
		return "", "", connect.NewError(connect.CodeInvalidArgument, "the path is not valid")
	}
	if strings.HasPrefix(rel, "/") {
		return "", "", connect.NewError(connect.CodeInvalidArgument,
			"give the path from the project's home, such as sites/blog/public")
	}
	clean = path.Clean(rel)
	if clean == "." {
		return t.home, "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", "", connect.NewError(connect.CodeInvalidArgument, "the path leaves the project's home")
	}
	return path.Join(t.home, clean), clean, nil
}

// inHome is abs for a path that must not be the home itself.
func (t fileTarget) inHome(rel string) (absolute, clean string, err error) {
	absolute, clean, err = t.abs(rel)
	if err == nil && clean == "" {
		err = connect.NewError(connect.CodeInvalidArgument, "choose a file or folder in the home, not the home itself")
	}
	return absolute, clean, err
}

// request is a file request for the target's account, as the caller.
func (t fileTarget) request(fr *agentv1.FileRequest) *agentv1.AgentRequest {
	fr.Account = t.a.Name
	fr.Uid = uint32(t.a.Uid) //nolint:gosec // from the reserved range
	fr.Client = t.user.String()
	return &agentv1.AgentRequest{Body: &agentv1.AgentRequest_File{File: fr}}
}

// ask sends a file request without bytes and returns the agent's answer.
func (h fileHandler) ask(ctx context.Context, t fileTarget, what string, fr *agentv1.FileRequest, timeout time.Duration) (*agentv1.FileResponse, error) {
	resp, err := h.s.ask(ctx, t.a.NodeID, t.request(fr), timeout)
	if err := h.s.askError(ctx, what, resp, err); err != nil {
		return nil, err
	}
	got := resp.GetFile()
	if got == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer is not about files")
	}
	return got, nil
}

func (h fileHandler) ListFiles(ctx context.Context, req *hostingv1.ListFilesRequest) (*hostingv1.ListFilesResponse, error) {
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	dir, rel, err := t.abs(req.GetPath())
	if err != nil {
		return nil, err
	}
	got, err := h.ask(ctx, t, "list the folder",
		&agentv1.FileRequest{Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: dir}}}, fileTimeout)
	if err != nil {
		return nil, err
	}
	entries := make([]*hostingv1.FileEntry, 0, len(got.GetEntries()))
	for _, e := range got.GetEntries() {
		entries = append(entries, fileEntry(e))
	}
	return &hostingv1.ListFilesResponse{Path: rel, Home: t.home, Entries: entries, Truncated: got.GetTruncated()}, nil
}

// FindFiles returns the files below a folder whose names have some words in them (ADR-0082).
func (h fileHandler) FindFiles(ctx context.Context, req *hostingv1.FindFilesRequest) (*hostingv1.FindFilesResponse, error) {
	name := strings.Join(strings.Fields(req.GetName()), " ")
	if n := utf8.RuneCountInString(name); !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) || n < leastFind || n > mostFind {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("look for %d to %d letters of a name", leastFind, mostFind))
	}
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	dir, rel, err := t.abs(req.GetPath())
	if err != nil {
		return nil, err
	}
	got, err := h.ask(ctx, t, "look for files",
		&agentv1.FileRequest{Op: &agentv1.FileRequest_Find{Find: &agentv1.FindFiles{Path: dir, Name: name}}}, fileTimeout)
	if err != nil {
		return nil, err
	}
	out := &hostingv1.FindFilesResponse{More: got.GetTruncated()}
	for _, e := range got.GetFound() {
		entry := fileEntry(e)
		entry.Name = path.Base(e.GetName())
		out.Files = append(out.Files, &hostingv1.FileMatch{Path: path.Join(rel, e.GetName()), Entry: entry})
	}
	return out, nil
}

// pictures are the endings of files that browsers show as pictures.
var pictures = []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".svg", ".ico", ".bmp"}

func (h fileHandler) ReadFile(ctx context.Context, req *hostingv1.ReadFileRequest) (*hostingv1.ReadFileResponse, error) {
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	file, rel, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	most := maxEditorFile
	if req.GetPicture() {
		if !slices.Contains(pictures, strings.ToLower(path.Ext(rel))) {
			return nil, connect.NewError(connect.CodeInvalidArgument, "this is no picture that a browser shows")
		}
		most = maxPicture
	}
	ctx, cancel := context.WithTimeout(ctx, fileTransferTimeout)
	defer cancel()
	tun, resp, err := h.s.tunnels(ctx, t.a.NodeID, t.request(&agentv1.FileRequest{
		Op: &agentv1.FileRequest_Read{Read: &agentv1.ReadFile{Path: file, MaxSize: uint64(most)}}, //nolint:gosec // one of two sizes
	}), fileTimeout)
	if err := h.s.tunnelError(ctx, "read the file", resp, err); err != nil {
		return nil, err
	}
	defer tun.Close()
	stop := context.AfterFunc(ctx, tun.Close)
	defer stop()
	entry := resp.GetFile().GetEntry()
	if entry == nil {
		return nil, connect.NewError(connect.CodeInternal, "the server's answer does not describe the file")
	}
	content := make([]byte, 0, min(entry.GetSize(), uint64(most))) //nolint:gosec // one of two sizes
	for {
		r, err := tun.Receive()
		if err != nil {
			return nil, errTransferStopped(ctx)
		}
		if end := r.GetEnd(); end != nil {
			if end.GetExitCode() != 0 {
				return nil, connect.NewError(connect.CodeAborted, "the server stopped reading the file: "+end.GetReason())
			}
			break
		}
		if len(content)+len(r.GetData()) > most {
			return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Sprintf("the file grew past %d MiB while it was read", most>>20))
		}
		content = append(content, r.GetData()...)
	}
	return &hostingv1.ReadFileResponse{Content: content, Mode: entry.GetMode(), Modified: entry.GetModified()}, nil
}

func (h fileHandler) WriteFile(ctx context.Context, req *hostingv1.WriteFileRequest) (*hostingv1.WriteFileResponse, error) {
	content := req.GetContent()
	if len(content) > maxEditorFile {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the editor saves files of at most 2 MiB")
	}
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	file, rel, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, fileTransferTimeout)
	defer cancel()
	tun, resp, err := h.s.tunnels(ctx, t.a.NodeID, t.request(&agentv1.FileRequest{
		Op: &agentv1.FileRequest_Write{Write: &agentv1.WriteFile{Path: file, Size: uint64(len(content)), Create: req.GetCreate()}},
	}), fileTimeout)
	if err := h.s.tunnelError(ctx, "save the file", resp, err); err != nil {
		return nil, err
	}
	defer tun.Close()
	stop := context.AfterFunc(ctx, tun.Close)
	defer stop()
	for off := 0; off < len(content); off += fileChunk {
		if err := tun.Send(&agentv1.TunnelResponse{Data: content[off:min(off+fileChunk, len(content))]}); err != nil {
			return nil, errTransferStopped(ctx)
		}
	}
	// The agent ends the tunnel once the new file is in place, or not.
	for {
		r, err := tun.Receive()
		if err != nil {
			return nil, errTransferStopped(ctx)
		}
		if end := r.GetEnd(); end != nil {
			if end.GetExitCode() != 0 {
				return nil, connect.NewError(connect.CodeAborted, "the server did not save the file: "+end.GetReason())
			}
			break
		}
	}
	if err := h.s.auditFile(ctx, audit.ActionFileWritten, t, map[string]string{
		"path": rel, "size": strconv.Itoa(len(content)), "created": strconv.FormatBool(req.GetCreate()),
	}); err != nil {
		return nil, err
	}
	return &hostingv1.WriteFileResponse{}, nil
}

func (h fileHandler) MakeDirectory(ctx context.Context, req *hostingv1.MakeDirectoryRequest) (*hostingv1.MakeDirectoryResponse, error) {
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	dir, rel, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	if _, err := h.ask(ctx, t, "make the folder",
		&agentv1.FileRequest{Op: &agentv1.FileRequest_MakeDirectory{MakeDirectory: &agentv1.FilePath{Path: dir}}}, fileTimeout); err != nil {
		return nil, err
	}
	if err := h.s.auditFile(ctx, audit.ActionDirectoryMade, t, map[string]string{"path": rel}); err != nil {
		return nil, err
	}
	return &hostingv1.MakeDirectoryResponse{}, nil
}

func (h fileHandler) RenameFile(ctx context.Context, req *hostingv1.RenameFileRequest) (*hostingv1.RenameFileResponse, error) {
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	from, fromRel, err := t.inHome(req.GetFrom())
	if err != nil {
		return nil, err
	}
	to, toRel, err := t.inHome(req.GetTo())
	if err != nil {
		return nil, err
	}
	if _, err := h.ask(ctx, t, "rename the file",
		&agentv1.FileRequest{Op: &agentv1.FileRequest_Rename{Rename: &agentv1.RenameFile{From: from, To: to}}}, fileTimeout); err != nil {
		return nil, err
	}
	if err := h.s.auditFile(ctx, audit.ActionFileRenamed, t, map[string]string{"from": fromRel, "to": toRel}); err != nil {
		return nil, err
	}
	return &hostingv1.RenameFileResponse{}, nil
}

func (h fileHandler) DeleteFile(ctx context.Context, req *hostingv1.DeleteFileRequest) (*hostingv1.DeleteFileResponse, error) {
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	p, rel, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	timeout := fileTimeout
	if req.GetRecursive() {
		timeout = nodes.MaxRequestTimeout
	}
	details := map[string]string{"path": rel, "recursive": strconv.FormatBool(req.GetRecursive())}
	_, err = h.ask(ctx, t, "delete the file",
		&agentv1.FileRequest{Op: &agentv1.FileRequest_Remove{Remove: &agentv1.RemoveFile{Path: p, Recursive: req.GetRecursive()}}}, timeout)
	if req.GetRecursive() && connect.CodeOf(err) == connect.CodeDeadlineExceeded {
		// Part of the folder may be gone: that is recorded too.
		details["finished"] = "false"
		if aerr := h.s.auditFile(ctx, audit.ActionFileDeleted, t, details); aerr != nil {
			return nil, aerr
		}
		return nil, connect.NewError(connect.CodeDeadlineExceeded,
			"the server did not finish deleting the folder within a minute, and stopped; part of it may be gone. Delete large folders from the terminal")
	}
	if err != nil {
		return nil, err
	}
	if err := h.s.auditFile(ctx, audit.ActionFileDeleted, t, details); err != nil {
		return nil, err
	}
	return &hostingv1.DeleteFileResponse{}, nil
}

func (h fileHandler) ChangeFileMode(ctx context.Context, req *hostingv1.ChangeFileModeRequest) (*hostingv1.ChangeFileModeResponse, error) {
	if req.GetMode() > 0o777 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "use permission bits only, at most 0777")
	}
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	p, rel, err := t.abs(req.GetPath())
	if err != nil {
		return nil, err
	}
	if _, err := h.ask(ctx, t, "change the file's permissions",
		&agentv1.FileRequest{Op: &agentv1.FileRequest_ChangeMode{ChangeMode: &agentv1.ChangeFileMode{Path: p, Mode: req.GetMode()}}}, fileTimeout); err != nil {
		return nil, err
	}
	if err := h.s.auditFile(ctx, audit.ActionFileModeChanged, t, map[string]string{
		"path": rel, "mode": fmt.Sprintf("%04o", req.GetMode()),
	}); err != nil {
		return nil, err
	}
	return &hostingv1.ChangeFileModeResponse{}, nil
}

// tunnelError is askError for a request that opens a tunnel.
func (s *Service) tunnelError(ctx context.Context, what string, resp *agentv1.AgentResponse, err error) error {
	if errors.Is(err, nodes.ErrNoTunnel) {
		return connect.NewError(connect.CodeAborted, "the project's server answered but opened no tunnel for the file; try again")
	}
	return s.askError(ctx, what, resp, err)
}

// errTransferStopped says why a file's bytes stopped coming or going.
func errTransferStopped(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return connect.NewError(connect.CodeDeadlineExceeded, "the transfer took more than a minute and was stopped")
	}
	return connect.NewError(connect.CodeAborted, "the transfer with the project's server stopped; try again")
}

// auditFile records a change to a project's files. It is written even if
// the caller has gone, since the change is made.
func (s *Service) auditFile(ctx context.Context, action string, t fileTarget, details map[string]string) error {
	details["project"] = t.a.Name
	ip := auth.PeerAddr(ctx)
	ctx = context.WithoutCancel(ctx)
	err := s.store.Tx(ctx, func(q *db.Queries) error {
		_, err := audit.Append(ctx, q, s.cfg.Now(), audit.Event{
			Action: action, ActorUserID: &t.user, ActorIP: &ip,
			TargetType: "hosting_account", TargetID: t.a.ID.String(), Details: details,
		})
		return err
	})
	if err != nil {
		return s.fail(ctx, "record the change to the files", err)
	}
	return nil
}

// fileEntry turns the agent's entry into the API's.
func fileEntry(e *agentv1.FileEntry) *hostingv1.FileEntry {
	types := map[string]hostingv1.FileType{
		"file": hostingv1.FileType_FILE_TYPE_FILE, "directory": hostingv1.FileType_FILE_TYPE_DIRECTORY,
		"link": hostingv1.FileType_FILE_TYPE_LINK,
	}
	typ, ok := types[e.GetType()]
	if !ok {
		typ = hostingv1.FileType_FILE_TYPE_OTHER
	}
	return &hostingv1.FileEntry{
		Name: e.GetName(), Type: typ, Size: e.GetSize(), Mode: e.GetMode(), Modified: e.GetModified(), LinkTarget: e.GetLinkTarget(),
	}
}
