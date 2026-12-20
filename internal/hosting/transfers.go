// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"context"
	"errors"
	"fmt"
	"mime"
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
	// maxDownloadTickets is how many unused tickets a person may hold.
	maxDownloadTickets = 16
	// DownloadPath is where downloads are served, followed by the ticket.
	DownloadPath = "/files/download/"
)

var (
	// uploadIdle gives up an upload without a chunk for that long,
	// uploadFinish is how long the last chunk waits for the file to be put
	// in place, and downloadTTL is how long a download ticket works. Tests
	// shorten them.
	uploadIdle   = 2 * time.Minute
	uploadFinish = time.Minute
	downloadTTL  = time.Minute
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

// download is a ticket's file, and who may fetch it.
type download struct {
	target  fileTarget
	session uuid.UUID
	path    string
	name    string
	expires time.Time
}

// downloads are the tickets that have not been used yet.
type downloads struct {
	mu       sync.Mutex
	byTicket map[string]download
}

func newDownloads() *downloads { return &downloads{byTicket: map[string]download{}} }

// add keeps d under a new ticket, after it forgets expired ones; it
// refuses when the person holds too many.
func (ds *downloads) add(d download, now time.Time) (string, bool) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	held := 0
	for t, other := range ds.byTicket {
		switch {
		case !now.Before(other.expires):
			delete(ds.byTicket, t)
		case other.target.user == d.target.user:
			held++
		}
	}
	if held >= maxDownloadTickets {
		return "", false
	}
	ticket := newSessionID()
	ds.byTicket[ticket] = d
	return ticket, true
}

// take returns the ticket's download and forgets it, if it is for that
// session and has not expired. A ticket from another session stays, so
// that someone who saw the link cannot spend it.
func (ds *downloads) take(ticket string, session uuid.UUID, now time.Time) (download, bool) {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	d, ok := ds.byTicket[ticket]
	if !ok || d.session != session {
		return download{}, false
	}
	delete(ds.byTicket, ticket)
	if !now.Before(d.expires) {
		return download{}, false
	}
	return d, true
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
	now := h.s.cfg.Now()
	d := download{target: t, session: p.SessionID, path: file, name: path.Base(rel), expires: now.Add(downloadTTL)}
	ticket, ok := h.s.downloads.add(d, now)
	if !ok {
		return nil, connect.NewError(connect.CodeResourceExhausted, "too many download links are waiting; try again in a minute")
	}
	return &hostingv1.CreateDownloadResponse{Url: DownloadPath + ticket, ExpiresAt: timestamppb.New(d.expires)}, nil
}

// Routes returns the service's plain HTTP handlers, outside /rpc/, by
// pattern. Their requests carry the caller's principal, if signed in.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{"GET " + DownloadPath + "{ticket}": http.HandlerFunc(s.serveDownload)}
}

// serveDownload sends a ticket's file as an attachment that the browser
// saves. Whatever it is, it never runs as a page on the panel's origin.
func (s *Service) serveDownload(w http.ResponseWriter, r *http.Request) {
	hdr := w.Header()
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Cache-Control", "no-store")
	refuse := func(code int, msg string) {
		hdr.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(msg + "\n"))
	}
	p, ok := auth.PrincipalFrom(r.Context())
	if !ok || !p.Can(auth.PermHostingManage) {
		refuse(http.StatusNotFound, "This download link is not valid here: sign in to the panel and download the file again.")
		return
	}
	d, ok := s.downloads.take(r.PathValue("ticket"), p.SessionID, s.cfg.Now())
	if !ok || d.target.user != p.UserID {
		refuse(http.StatusNotFound, "This download link is not valid: it works once, for a minute, in the session that asked for it.")
		return
	}
	ctx := r.Context()
	tun, resp, err := s.tunnels(ctx, d.target.a.NodeID, d.target.request(&agentv1.FileRequest{
		Op: &agentv1.FileRequest_Read{Read: &agentv1.ReadFile{Path: d.path, MaxSize: maxTransferSize}},
	}), fileTimeout)
	if err := s.tunnelError(ctx, "start the download", resp, err); err != nil {
		var ce *connect.Error
		code := http.StatusBadGateway
		if errors.As(err, &ce) {
			code = downloadStatus(ce.Code())
		}
		refuse(code, "The download did not start: "+errorMessage(err)+".")
		return
	}
	defer tun.Close()
	stop := context.AfterFunc(ctx, tun.Close)
	defer stop()
	size := resp.GetFile().GetEntry().GetSize()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.name}))
	hdr.Set("Content-Length", strconv.FormatUint(size, 10))
	w.WriteHeader(http.StatusOK)
	// The headers go now: the browser shows the download at once, and a
	// transfer that breaks then fails in it, rather than being asked again
	// with a ticket that is spent.
	_ = http.NewResponseController(w).Flush()
	var sent uint64
	for {
		m, err := tun.Receive()
		if err != nil {
			// The browser sees the download fail rather than a short file.
			panic(http.ErrAbortHandler)
		}
		if end := m.GetEnd(); end != nil {
			if end.GetExitCode() != 0 || sent != size {
				panic(http.ErrAbortHandler)
			}
			return
		}
		data := m.GetData()
		if sent+uint64(len(data)) > size {
			panic(http.ErrAbortHandler)
		}
		if _, err := w.Write(data); err != nil {
			return
		}
		sent += uint64(len(data))
	}
}

// downloadStatus is the HTTP status for an API error code.
func downloadStatus(c connect.Code) int {
	switch c {
	case connect.CodeNotFound:
		return http.StatusNotFound
	case connect.CodeInvalidArgument:
		return http.StatusUnprocessableEntity
	case connect.CodeFailedPrecondition, connect.CodeResourceExhausted, connect.CodeUnavailable:
		return http.StatusServiceUnavailable
	case connect.CodeDeadlineExceeded:
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

// errorMessage is an API error's message for people.
func errorMessage(err error) string {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Message()
	}
	return err.Error()
}
