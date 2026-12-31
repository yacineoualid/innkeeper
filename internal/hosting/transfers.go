// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	downloads "github.com/yacineoualid/innkeeper/internal/download"
)

// Uploads and downloads (ADR-0024, decision 6). An upload's bytes come in
// Connect calls of up to 1 MiB and go to the project's server through a
// tunnel, where the agent writes them as the account beside the file and
// puts it in place once whole. A download is a plain GET with a ticket, as
// browsers save files only from navigations; the file comes through a
// tunnel the same way. Uploads are audited; downloads are not, like reads.

const (
	// maxTransferSize is the largest file uploaded or downloaded.
	maxTransferSize = 4 << 30
	// maxUploadChunk is the most one SendUploadChunk call carries.
	maxUploadChunk = 1 << 20
	// maxUploadsPerUser is how many uploads a person may have under way.
	maxUploadsPerUser = 4
	// DownloadPath is where downloads are served, followed by the ticket.
	DownloadPath = "/files/download/"
)

var (
	// uploadIdle gives up an upload without a chunk for that long, and
	// uploadFinish is how long the last chunk waits for the file to be put
	// in place. Tests shorten them.
	uploadIdle   = 2 * time.Minute
	uploadFinish = time.Minute
)

var errNoUpload = connect.NewError(connect.CodeNotFound, "no upload of yours has this ID; it may have ended")

// upload is a file on its way to the project's server.
type upload struct {
	id      string
	target  fileTarget
	rel     string
	size    uint64
	replace bool
	tunnel  terminalTunnel
	// ended gets the agent's end of the transfer, once.
	ended chan *agentv1.TunnelEnd
	// mu lets one chunk in at a time; received is under it.
	mu       sync.Mutex
	received uint64
	idle     *time.Timer
	stopped  atomic.Bool
	stopOnce sync.Once
}

// watch passes on the agent's end of the transfer, or the tunnel's.
func (u *upload) watch() {
	for {
		r, err := u.tunnel.Receive()
		if err != nil {
			u.ended <- &agentv1.TunnelEnd{ExitCode: 1, Reason: "the server closed the transfer"}
			return
		}
		if e := r.GetEnd(); e != nil {
			u.ended <- e
			return
		}
	}
}

// uploads are the uploads under way through this process.
type uploads struct {
	mu      sync.Mutex
	byID    map[string]*upload
	perUser map[uuid.UUID]int
}

func newUploads() *uploads {
	return &uploads{byID: map[string]*upload{}, perUser: map[uuid.UUID]int{}}
}

// reserve takes one of user's places, if one is free.
func (us *uploads) reserve(user uuid.UUID) bool {
	us.mu.Lock()
	defer us.mu.Unlock()
	if us.perUser[user] >= maxUploadsPerUser {
		return false
	}
	us.perUser[user]++
	return true
}

func (us *uploads) release(user uuid.UUID) {
	us.mu.Lock()
	defer us.mu.Unlock()
	if us.perUser[user]--; us.perUser[user] <= 0 {
		delete(us.perUser, user)
	}
}

func (us *uploads) add(u *upload) {
	us.mu.Lock()
	defer us.mu.Unlock()
	us.byID[u.id] = u
}

// mine returns user's upload id.
func (us *uploads) mine(id string, user uuid.UUID) (*upload, bool) {
	us.mu.Lock()
	defer us.mu.Unlock()
	u, ok := us.byID[id]
	if !ok || u.target.user != user {
		return nil, false
	}
	return u, true
}

// stop ends an upload: the tunnel closes, so the agent removes what it
// wrote, unless the file is in place already. It frees the place once.
func (us *uploads) stop(u *upload) {
	// Its idle timer may still fire: stop runs once.
	u.stopOnce.Do(func() {
		u.stopped.Store(true)
		u.tunnel.Close()
		us.mu.Lock()
		delete(us.byID, u.id)
		us.mu.Unlock()
		us.release(u.target.user)
	})
}

func (h fileHandler) StartUpload(ctx context.Context, req *hostingv1.StartUploadRequest) (*hostingv1.StartUploadResponse, error) {
	if req.GetSize() > maxTransferSize {
		return nil, connect.NewError(connect.CodeInvalidArgument, "upload files of at most 4 GiB; use SFTP for larger ones")
	}
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	file, rel, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	ups := h.s.uploads
	if !ups.reserve(t.user) {
		return nil, connect.NewError(connect.CodeResourceExhausted,
			"you have "+strconv.Itoa(maxUploadsPerUser)+" uploads under way; wait for one to finish")
	}
	tun, resp, err := h.s.tunnels(ctx, t.a.NodeID, t.request(&agentv1.FileRequest{
		Op: &agentv1.FileRequest_Write{Write: &agentv1.WriteFile{Path: file, Size: req.GetSize(), Create: !req.GetReplace()}},
	}), fileTimeout)
	if err := h.s.tunnelError(ctx, "start the upload", resp, err); err != nil {
		ups.release(t.user)
		return nil, err
	}
	u := &upload{
		id: newSessionID(), target: t, rel: rel, size: req.GetSize(), replace: req.GetReplace(),
		tunnel: tun, ended: make(chan *agentv1.TunnelEnd, 1),
	}
	go u.watch()
	if u.size == 0 {
		// Nothing to send: the agent puts the empty file in place at once.
		defer ups.stop(u)
		if err := h.finishUpload(ctx, u); err != nil {
			return nil, err
		}
		return &hostingv1.StartUploadResponse{UploadId: u.id, Done: true}, nil
	}
	u.idle = time.AfterFunc(uploadIdle, func() { ups.stop(u) })
	ups.add(u)
	return &hostingv1.StartUploadResponse{UploadId: u.id}, nil
}

func (h fileHandler) SendUploadChunk(ctx context.Context, req *hostingv1.SendUploadChunkRequest) (*hostingv1.SendUploadChunkResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	data := req.GetData()
	if len(data) == 0 || len(data) > maxUploadChunk {
		return nil, connect.NewError(connect.CodeInvalidArgument, "send between 1 byte and 1 MiB at a time")
	}
	ups := h.s.uploads
	u, ok := ups.mine(req.GetUploadId(), p.UserID)
	if !ok {
		return nil, errNoUpload
	}
	if !h.s.mayManage(ctx, p, u.target.a.ID) {
		ups.stop(u)
		return nil, errNoUpload
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped.Load() {
		return nil, errNoUpload
	}
	if req.GetOffset() != u.received {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			fmt.Sprintf("the upload has %d bytes so far: send from there", u.received))
	}
	if u.received+uint64(len(data)) > u.size {
		return nil, connect.NewError(connect.CodeInvalidArgument, "these bytes go past the file's size")
	}
	// The server may have stopped already, such as on a full disk.
	select {
	case end := <-u.ended:
		ups.stop(u)
		return nil, uploadEnded(end)
	default:
	}
	u.idle.Reset(uploadIdle)
	for off := 0; off < len(data); off += fileChunk {
		if err := u.tunnel.Send(&agentv1.TunnelResponse{Data: data[off:min(off+fileChunk, len(data))]}); err != nil {
			ups.stop(u)
			return nil, errTransferStopped(ctx)
		}
	}
	u.received += uint64(len(data))
	if u.received < u.size {
		return &hostingv1.SendUploadChunkResponse{Received: u.received}, nil
	}
	defer ups.stop(u)
	if err := h.finishUpload(ctx, u); err != nil {
		return nil, err
	}
	return &hostingv1.SendUploadChunkResponse{Received: u.received, Done: true}, nil
}

// finishUpload waits for the agent to put the whole file in place, and
// records it.
func (h fileHandler) finishUpload(ctx context.Context, u *upload) error {
	var end *agentv1.TunnelEnd
	select {
	case end = <-u.ended:
	case <-time.After(uploadFinish):
		return connect.NewError(connect.CodeDeadlineExceeded, "the server did not put the file in place within a minute")
	case <-ctx.Done():
		return errTransferStopped(ctx)
	}
	if end.GetExitCode() != 0 {
		return uploadEnded(end)
	}
	return h.s.auditFile(ctx, audit.ActionFileUploaded, u.target, map[string]string{
		"path": u.rel, "size": strconv.FormatUint(u.size, 10), "replace": strconv.FormatBool(u.replace),
	})
}

// uploadEnded says why the server stopped an upload.
func uploadEnded(end *agentv1.TunnelEnd) error {
	return connect.NewError(connect.CodeAborted, "the server stopped the upload: "+end.GetReason())
}

func (h fileHandler) CancelUpload(ctx context.Context, req *hostingv1.CancelUploadRequest) (*hostingv1.CancelUploadResponse, error) {
	p, ok := auth.PrincipalFrom(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "sign in to continue")
	}
	u, ok := h.s.uploads.mine(req.GetUploadId(), p.UserID)
	if !ok {
		return nil, errNoUpload
	}
	h.s.uploads.stop(u)
	return &hostingv1.CancelUploadResponse{}, nil
}

// download is a ticket's file.
type download struct {
	target fileTarget
	path   string
	name   string
	// folder says that it is one, which comes as a ZIP file (ADR-0082).
	folder bool
}

func (h fileHandler) CreateDownload(ctx context.Context, req *hostingv1.CreateDownloadRequest) (*hostingv1.CreateDownloadResponse, error) {
	t, err := h.target(ctx, req.GetProjectId())
	if err != nil {
		return nil, err
	}
	file, rel, err := t.inHome(req.GetPath())
	if err != nil {
		return nil, err
	}
	p, _ := auth.PrincipalFrom(ctx) // target checked it
	d := download{target: t, path: file, name: path.Base(rel), folder: req.GetFolder()}
	if d.folder {
		d.name += ".zip"
	}
	url, expires, err := h.s.downloads.Add(p, d)
	if err != nil {
		return nil, err
	}
	return &hostingv1.CreateDownloadResponse{Url: url, ExpiresAt: timestamppb.New(expires)}, nil
}

// Routes returns the service's plain HTTP handlers, outside /rpc/, by
// pattern. Their requests carry the caller's principal, if signed in.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{s.downloads.Pattern(): s.downloads, "GET /picture/{site}": http.HandlerFunc(s.servePicture)}
}

// openDownload has the project's server send a file, or a folder.
func (s *Service) openDownload(ctx context.Context, d download) (downloads.Content, error) {
	if d.folder {
		// How large the ZIP file gets, nobody knows before it is packed.
		tun, resp, err := s.tunnels(ctx, d.target.a.NodeID, d.target.request(&agentv1.FileRequest{
			Op: &agentv1.FileRequest_Pack{Pack: &agentv1.FilePath{Path: d.path}},
		}), fileTimeout)
		if err := s.tunnelError(ctx, "pack the folder", resp, err); err != nil {
			return downloads.Content{}, err
		}
		return downloads.Content{Name: d.name, Tunnel: tun}, nil
	}
	tun, resp, err := s.tunnels(ctx, d.target.a.NodeID, d.target.request(&agentv1.FileRequest{
		Op: &agentv1.FileRequest_Read{Read: &agentv1.ReadFile{Path: d.path, MaxSize: maxTransferSize}},
	}), fileTimeout)
	if err := s.tunnelError(ctx, "start the download", resp, err); err != nil {
		return downloads.Content{}, err
	}
	size := resp.GetFile().GetEntry().GetSize()
	return downloads.Content{Name: d.name, Size: &size, Tunnel: tun}, nil
}
