// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	downloads "github.com/yacineoualid/innkeeper/internal/download"
)

// fakeUploadAgent plays the agent's side of uploads: it takes the bytes it
// was told of, then ends with end.
type fakeUploadAgent struct {
	mu       sync.Mutex
	received map[*fakeTermTunnel][]byte
	pieces   int
	end      *agentv1.TunnelEnd
}

func (a *fakeUploadAgent) serve(f *fakeFiles) {
	f.fill = func(tun *fakeTermTunnel) {
		size := f.asked[len(f.asked)-1].GetWrite().GetSize()
		a.mu.Lock()
		end := a.end
		a.mu.Unlock()
		go func() {
			var got uint64
			for got < size {
				select {
				case r := <-tun.toAgent:
					a.mu.Lock()
					a.received[tun] = append(a.received[tun], r.GetData()...)
					a.pieces++
					a.mu.Unlock()
					got += uint64(len(r.GetData()))
				case <-tun.closed:
					return
				}
			}
			tun.fromAgent <- &agentv1.TunnelRequest{End: end}
		}()
	}
}

func TestUploads(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	agent := &fakeUploadAgent{received: map[*fakeTermTunnel][]byte{}, end: &agentv1.TunnelEnd{}}
	agent.serve(fake)
	project := alice.GetId()

	// A file in two chunks, sent on to the server in 64 KiB pieces.
	content := bytes.Repeat([]byte("ab"), 700<<10) // 1.4 MiB
	start, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "sites/blog/public/photo.jpg", Size: uint64(len(content))})
	if err != nil {
		t.Fatal(err)
	}
	if w := fake.last().GetWrite(); w.GetPath() != "/home/alice/sites/blog/public/photo.jpg" || !w.GetCreate() || w.GetSize() != uint64(len(content)) {
		t.Errorf("the server was asked %v", w)
	}
	chunk := func(ctx context.Context, id string, offset int, data []byte) (*hostingv1.SendUploadChunkResponse, error) {
		return files.SendUploadChunk(ctx, &hostingv1.SendUploadChunkRequest{UploadId: id, Offset: uint64(offset), Data: data})
	}
	res, err := chunk(h.owner, start.GetUploadId(), 0, content[:maxUploadChunk])
	if err != nil || res.GetReceived() != maxUploadChunk || res.GetDone() {
		t.Fatalf("first chunk: %v, %v", res, err)
	}
	// Out of order, too large, past the end, or someone else's: refused.
	other := auth.WithPrincipal(bg, &auth.Principal{UserID: uuid.New(), Role: auth.RoleOwner})
	for name, tc := range map[string]struct {
		ctx    context.Context
		offset int
		data   []byte
		code   connect.Code
	}{
		"again":          {h.owner, 0, content[:10], connect.CodeFailedPrecondition},
		"ahead":          {h.owner, maxUploadChunk + 1, content[:10], connect.CodeFailedPrecondition},
		"too large":      {h.owner, maxUploadChunk, make([]byte, maxUploadChunk+1), connect.CodeInvalidArgument},
		"empty":          {h.owner, maxUploadChunk, nil, connect.CodeInvalidArgument},
		"past the end":   {h.owner, maxUploadChunk, make([]byte, len(content)), connect.CodeInvalidArgument},
		"someone else's": {other, maxUploadChunk, content[maxUploadChunk:], connect.CodeNotFound},
	} {
		if _, err := chunk(tc.ctx, start.GetUploadId(), tc.offset, tc.data); codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	res, err = chunk(h.owner, start.GetUploadId(), maxUploadChunk, content[maxUploadChunk:])
	if err != nil || !res.GetDone() || res.GetReceived() != uint64(len(content)) {
		t.Fatalf("last chunk: %v, %v", res, err)
	}
	agent.mu.Lock()
	got, pieces := agent.received[fake.tunnels[0]], agent.pieces
	agent.mu.Unlock()
	if !bytes.Equal(got, content) || pieces != (len(content)+fileChunk-1)/fileChunk {
		t.Errorf("the server got %d bytes in %d pieces", len(got), pieces)
	}
	if !fake.tunnels[0].isClosed() {
		t.Error("the tunnel was left open")
	}
	if d := h.auditDetails(audit.ActionFileUploaded, "hosting_account"); d["path"] != "sites/blog/public/photo.jpg" ||
		d["size"] != "1433600" || d["replace"] != "false" {
		t.Errorf("audit %v", d)
	}
	if _, err := chunk(h.owner, start.GetUploadId(), len(content), []byte("x")); codeOf(err) != connect.CodeNotFound {
		t.Errorf("a chunk after the end: %v", err)
	}

	// An empty file is in place at once; replace asks the server to
	// overwrite.
	empty, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: ".keep", Replace: true})
	if err != nil || !empty.GetDone() {
		t.Fatalf("empty upload: %v, %v", empty, err)
	}
	if w := fake.last().GetWrite(); w.GetCreate() || w.GetSize() != 0 {
		t.Errorf("empty upload asked %v", w)
	}

	// Refused before the server is asked.
	before := fake.count()
	for name, req := range map[string]*hostingv1.StartUploadRequest{
		"too large": {ProjectId: project, Path: "big.iso", Size: maxTransferSize + 1},
		"the home":  {ProjectId: project, Path: "", Size: 1},
		"outside":   {ProjectId: project, Path: "../bob/x", Size: 1},
	} {
		if _, err := files.StartUpload(h.owner, req); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fake.count() != before {
		t.Error("the server was asked for a refused upload")
	}

	// The server stops an upload, such as on a full disk: the next chunk
	// says why, and nothing is audited.
	uploaded := h.auditCount(audit.ActionFileUploaded)
	agent.mu.Lock()
	agent.end = &agentv1.TunnelEnd{ExitCode: 1, Reason: "no space left on device"}
	agent.mu.Unlock()
	stopped, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "a.bin", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chunk(h.owner, stopped.GetUploadId(), 0, make([]byte, 10)); codeOf(err) != connect.CodeAborted ||
		!strings.Contains(err.Error(), "no space") {
		t.Errorf("a full disk: %v", err)
	}
	if h.auditCount(audit.ActionFileUploaded) != uploaded {
		t.Error("a failed upload was audited")
	}

	// Cancelled, and given up when idle: the tunnel closes, so the server
	// removes what it wrote.
	cancelled, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "c.bin", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	tun := fake.tunnels[len(fake.tunnels)-1]
	if _, err := files.CancelUpload(other, &hostingv1.CancelUploadRequest{UploadId: cancelled.GetUploadId()}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("someone else cancels: %v", err)
	}
	if _, err := files.CancelUpload(h.owner, &hostingv1.CancelUploadRequest{UploadId: cancelled.GetUploadId()}); err != nil {
		t.Fatal(err)
	}
	if !tun.isClosed() {
		t.Error("a cancelled upload's tunnel is open")
	}
	if _, err := chunk(h.owner, cancelled.GetUploadId(), 0, []byte("x")); codeOf(err) != connect.CodeNotFound {
		t.Errorf("a chunk after a cancel: %v", err)
	}

	idleBefore := uploadIdle
	uploadIdle = 50 * time.Millisecond
	t.Cleanup(func() { uploadIdle = idleBefore })
	idle, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "i.bin", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	tun = fake.tunnels[len(fake.tunnels)-1]
	select {
	case <-tun.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("an idle upload stayed open")
	}
	if _, err := chunk(h.owner, idle.GetUploadId(), 0, []byte("x")); codeOf(err) != connect.CodeNotFound {
		t.Errorf("a chunk after the idle timeout: %v", err)
	}
	uploadIdle = idleBefore

	// Four at a time per person; their places come back.
	var ids []string
	for i := range maxUploadsPerUser {
		u, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "f" + string(rune('a'+i)), Size: 10})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.GetUploadId())
	}
	if _, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "g", Size: 10}); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("a fifth upload: %v", err)
	}
	if _, err := files.CancelUpload(h.owner, &hostingv1.CancelUploadRequest{UploadId: ids[0]}); err != nil {
		t.Fatal(err)
	}
	if _, err := files.StartUpload(h.owner, &hostingv1.StartUploadRequest{ProjectId: project, Path: "g", Size: 10}); err != nil {
		t.Errorf("after a cancel: %v", err)
	}
}

func TestDownloads(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	content := bytes.Repeat([]byte("<script>alert(1)</script>"), 4000)
	// The agent's side: the file's entry, then its bytes in pieces.
	var sendBack func(tun *fakeTermTunnel)
	fake.answer = func(fr *agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{
			Entry: &agentv1.FileEntry{Name: "page.html", Type: "file", Size: uint64(len(content))},
		}}}, nil
	}
	fake.fill = func(tun *fakeTermTunnel) { go sendBack(tun) }
	whole := func(tun *fakeTermTunnel) {
		for off := 0; off < len(content); off += 32 << 10 {
			tun.fromAgent <- &agentv1.TunnelRequest{Data: content[off:min(off+32<<10, len(content))]}
		}
		tun.fromAgent <- &agentv1.TunnelRequest{End: &agentv1.TunnelEnd{}}
	}
	sendBack = whole

	session := uuid.New()
	me := auth.WithPrincipal(bg, &auth.Principal{UserID: h.ownerID, SessionID: session, Role: auth.RoleOwner})
	// The route as innkeeper-core mounts it, with the principal a cookie
	// would give.
	var caller *auth.Principal
	var callerMu sync.Mutex
	mux := http.NewServeMux()
	for pattern, handler := range h.svc.Routes() {
		mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			callerMu.Lock()
			p := caller
			callerMu.Unlock()
			if p != nil {
				r = r.WithContext(auth.WithPrincipal(r.Context(), p))
			}
			handler.ServeHTTP(w, r)
		}))
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	as := func(p *auth.Principal) {
		callerMu.Lock()
		caller = p
		callerMu.Unlock()
	}
	// fetch returns the answer's status and headers, its body read whole.
	type answer struct {
		StatusCode int
		Header     http.Header
	}
	fetch := func(url string) (answer, []byte, error) {
		res, err := http.Get(srv.URL + url) //nolint:noctx // a test's server
		if err != nil {
			return answer{}, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		return answer{res.StatusCode, res.Header}, body, err
	}
	link := func() string {
		t.Helper()
		d, err := files.CreateDownload(me, &hostingv1.CreateDownloadRequest{ProjectId: alice.GetId(), Path: "sites/blog/public/page.html"})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(d.GetUrl(), DownloadPath) || !d.GetExpiresAt().AsTime().Equal(h.now.Add(downloads.TTL)) {
			t.Errorf("link %v", d)
		}
		return d.GetUrl()
	}
	mine := &auth.Principal{UserID: h.ownerID, SessionID: session, Role: auth.RoleOwner}

	// The owner's session gets the file as an attachment that never runs.
	url := link()
	as(mine)
	res, body, err := fetch(url)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, content) {
		t.Fatalf("download: %d, %d bytes", res.StatusCode, len(body))
	}
	for k, want := range map[string]string{
		"Content-Type":            "application/octet-stream",
		"Content-Disposition":     "attachment; filename=page.html",
		"Content-Security-Policy": "default-src 'none'; sandbox",
		"X-Content-Type-Options":  "nosniff",
		"Cache-Control":           "no-store",
	} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s: %q", k, got)
		}
	}
	if r := fake.last().GetRead(); r.GetPath() != "/home/alice/sites/blog/public/page.html" || r.GetMaxSize() != maxTransferSize ||
		fake.last().GetClient() != h.ownerID.String() {
		t.Errorf("the server was asked %v", fake.last())
	}
	// Once only.
	if res, _, _ := fetch(url); res.StatusCode != http.StatusNotFound {
		t.Errorf("a second use: %d", res.StatusCode)
	}

	// Another session, nobody, or another person cannot spend it; the
	// owner still can.
	url = link()
	for name, p := range map[string]*auth.Principal{
		"another session": {UserID: h.ownerID, SessionID: uuid.New(), Role: auth.RoleOwner},
		"nobody":          nil,
		"a billing user":  {UserID: h.ownerID, SessionID: session, Role: auth.RoleBilling},
	} {
		as(p)
		if res, _, _ := fetch(url); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	as(mine)
	if res, _, _ := fetch(url); res.StatusCode != http.StatusOK {
		t.Errorf("the owner after the others: %d", res.StatusCode)
	}

	// After a minute it has expired.
	url = link()
	h.now = h.now.Add(downloads.TTL)
	if res, _, _ := fetch(url); res.StatusCode != http.StatusNotFound {
		t.Errorf("an expired link: %d", res.StatusCode)
	}

	// A transfer that stops short fails, rather than giving a short file.
	sendBack = func(tun *fakeTermTunnel) {
		tun.fromAgent <- &agentv1.TunnelRequest{Data: content[:100]}
		tun.Close()
	}
	if res, body, err := fetch(link()); err == nil {
		t.Errorf("a short transfer looked whole: %d, %d bytes, %q", res.StatusCode, len(body), body[:min(len(body), 200)])
	}
	sendBack = whole

	// A folder comes as a ZIP file, and how large that is, nobody knows before.
	d, err := files.CreateDownload(me, &hostingv1.CreateDownloadRequest{ProjectId: alice.GetId(), Path: "sites/blog/", Folder: true})
	if err != nil {
		t.Fatal(err)
	}
	res, body, err = fetch(d.GetUrl())
	if err != nil || res.StatusCode != http.StatusOK || !bytes.Equal(body, content) || res.Header.Get("Content-Disposition") != "attachment; filename=blog.zip" || res.Header.Get("Content-Length") != "" {
		t.Errorf("a folder: %v, %d, %v", err, res.StatusCode, res.Header)
	}
	if p := fake.last().GetPack(); p.GetPath() != "/home/alice/sites/blog" {
		t.Errorf("the server was asked %v", fake.last())
	}
	if _, err := files.CreateDownload(me, &hostingv1.CreateDownloadRequest{ProjectId: alice.GetId(), Folder: true}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("the home: %v", err)
	}

	// The server's refusal.
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{
			Code: agentv1.AgentError_CODE_NOT_FOUND, Message: "no such file or folder",
		}}}, nil
	}
	res, body, _ = fetch(link())
	if res.StatusCode != http.StatusNotFound || !strings.Contains(string(body), "no such file") ||
		res.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Errorf("a missing file: %d %q", res.StatusCode, body)
	}

	// Paths are checked as everywhere; tickets per person are limited.
	if _, err := files.CreateDownload(me, &hostingv1.CreateDownloadRequest{ProjectId: alice.GetId(), Path: "../bob/x"}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("outside the home: %v", err)
	}
	for range downloads.MaxTickets {
		link()
	}
	if _, err := files.CreateDownload(me, &hostingv1.CreateDownloadRequest{ProjectId: alice.GetId(), Path: "a"}); codeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("too many tickets: %v", err)
	}
}
