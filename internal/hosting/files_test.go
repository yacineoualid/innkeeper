// SPDX-License-Identifier: AGPL-3.0-only

package hosting

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	hostingv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/hosting/v1"
	"github.com/yacineoualid/innkeeper/internal/audit"
	"github.com/yacineoualid/innkeeper/internal/auth"
	"github.com/yacineoualid/innkeeper/internal/nodes"
	"github.com/yacineoualid/innkeeper/internal/store/db"
)

// fakeFiles plays the agent for the file manager: it records what it is
// asked and answers what the test set.
type fakeFiles struct {
	mu       sync.Mutex
	asked    []*agentv1.FileRequest
	timeouts []time.Duration
	answer   func(*agentv1.FileRequest) (*agentv1.AgentResponse, error)
	tunnels  []*fakeTermTunnel
	// fill runs on a new tunnel before the call goes on.
	fill func(*fakeTermTunnel)
}

func newFakeFiles(h *harness) *fakeFiles {
	f := &fakeFiles{}
	ok := func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{}}}, nil
	}
	f.answer = ok
	h.svc.ask = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, timeout time.Duration) (*agentv1.AgentResponse, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.asked = append(f.asked, req.GetFile())
		f.timeouts = append(f.timeouts, timeout)
		return f.answer(req.GetFile())
	}
	h.svc.tunnels = func(_ context.Context, _ uuid.UUID, req *agentv1.AgentRequest, _ time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.asked = append(f.asked, req.GetFile())
		resp, err := f.answer(req.GetFile())
		if err != nil || resp.GetError() != nil {
			return nil, resp, err
		}
		tun := newFakeTermTunnel()
		f.tunnels = append(f.tunnels, tun)
		if f.fill != nil {
			f.fill(tun)
		}
		return tun, resp, nil
	}
	return f
}

func (f *fakeTermTunnel) isClosed() bool {
	select {
	case <-f.closed:
		return true
	default:
		return false
	}
}

func (f *fakeFiles) last() *agentv1.FileRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) == 0 {
		return nil
	}
	return f.asked[len(f.asked)-1]
}

func (f *fakeFiles) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// auditCount counts the audit events of an action.
func (h *harness) auditCount(action string) int {
	h.t.Helper()
	rows, err := h.st.Queries().ListAuditEventsNewestFirst(bg, db.ListAuditEventsNewestFirstParams{MaxCount: 200})
	if err != nil {
		h.t.Fatal(err)
	}
	n := 0
	for _, r := range rows {
		if r.Action == action {
			n++
		}
	}
	return n
}

func TestFileServiceRules(t *testing.T) {
	methods := hostingv1.File_innkeeper_hosting_v1_files_proto.Services().ByName("FileService").Methods()
	names := []string{
		"ListFiles", "FindFiles", "ReadFile", "WriteFile", "MakeDirectory", "RenameFile", "DeleteFile", "ChangeFileMode",
		"StartUpload", "SendUploadChunk", "CancelUpload", "UnpackIntoSite", "ReadUnpacking", "CreateDownload",
	}
	if methods.Len() != len(names) {
		t.Errorf("FileService has %d methods, the test knows %d", methods.Len(), len(names))
	}
	for _, name := range names {
		if got := auth.RuleOf(methods.ByName(protoreflect.Name(name))); got != (auth.Rule{Permission: auth.PermHostingManage}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestListFiles(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{
			Truncated: true,
			Entries: []*agentv1.FileEntry{
				{Name: "public", Type: "directory", Mode: 0o755},
				{Name: "index.php", Type: "file", Size: 120, Mode: 0o644},
				{Name: "current", Type: "link", LinkTarget: "releases/3"},
				{Name: "php.sock", Type: "other"},
			},
		}}}, nil
	}

	// The home, and a folder: the agent gets absolute paths, the caller
	// cleaned relative ones.
	res, err := files.ListFiles(h.owner, &hostingv1.ListFilesRequest{ProjectId: alice.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetHome() != "/home/alice" || res.GetPath() != "" || !res.GetTruncated() {
		t.Errorf("home listing %v", res)
	}
	asked := fake.last()
	if asked.GetList().GetPath() != "/home/alice" || asked.GetAccount() != "alice" || asked.GetUid() != alice.GetUid() ||
		asked.GetClient() != h.ownerID.String() {
		t.Errorf("the server was asked %v", asked)
	}
	want := []hostingv1.FileType{
		hostingv1.FileType_FILE_TYPE_DIRECTORY, hostingv1.FileType_FILE_TYPE_FILE,
		hostingv1.FileType_FILE_TYPE_LINK, hostingv1.FileType_FILE_TYPE_OTHER,
	}
	for i, e := range res.GetEntries() {
		if e.GetType() != want[i] {
			t.Errorf("entry %s: %v", e.GetName(), e.GetType())
		}
	}
	if e := res.GetEntries()[2]; e.GetLinkTarget() != "releases/3" {
		t.Errorf("link %v", e)
	}
	res, err = files.ListFiles(h.owner, &hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: "sites/./blog/../blog/"})
	if err != nil {
		t.Fatal(err)
	}
	if res.GetPath() != "sites/blog" || fake.last().GetList().GetPath() != "/home/alice/sites/blog" {
		t.Errorf("listing %q, asked %v", res.GetPath(), fake.last())
	}

	// Paths and projects refused before the server is asked.
	before := fake.count()
	for name, tc := range map[string]struct {
		req  *hostingv1.ListFilesRequest
		code connect.Code
	}{
		"absolute":        {&hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: "/etc"}, connect.CodeInvalidArgument},
		"up":              {&hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: ".."}, connect.CodeInvalidArgument},
		"up and over":     {&hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: "sites/../../bob"}, connect.CodeInvalidArgument},
		"a NUL":           {&hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: "a\x00b"}, connect.CodeInvalidArgument},
		"not UTF-8":       {&hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: "a\xffb"}, connect.CodeInvalidArgument},
		"too long":        {&hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: strings.Repeat("a/", 2049)}, connect.CodeInvalidArgument},
		"a bad ID":        {&hostingv1.ListFilesRequest{ProjectId: "x"}, connect.CodeInvalidArgument},
		"no such project": {&hostingv1.ListFilesRequest{ProjectId: uuid.NewString()}, connect.CodeNotFound},
	} {
		if _, err := files.ListFiles(h.owner, tc.req); codeOf(err) != tc.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fake.count() != before {
		t.Errorf("the server was asked %d times for refused calls", fake.count()-before)
	}

	// The agent's refusals and a server that is away.
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_NOT_FOUND, Message: "no such file"}}}, nil
	}
	if _, err := files.ListFiles(h.owner, &hostingv1.ListFilesRequest{ProjectId: alice.GetId(), Path: "none"}); codeOf(err) != connect.CodeNotFound {
		t.Errorf("not found: %v", err)
	}
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) { return nil, nodes.ErrOffline }
	if _, err := files.ListFiles(h.owner, &hostingv1.ListFilesRequest{ProjectId: alice.GetId()}); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("offline: %v", err)
	}
}

func TestFindFiles(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{
			Truncated: true, Found: []*agentv1.FileEntry{{Name: "public/css/style.css", Type: "file", Size: 12, Mode: 0o640}, {Name: "styles", Type: "directory"}},
		}}}, nil
	}
	find := func(folder, name string) (*hostingv1.FindFilesResponse, error) {
		return files.FindFiles(h.owner, &hostingv1.FindFilesRequest{ProjectId: alice.GetId(), Path: folder, Name: name})
	}
	got, err := find("sites/blog", "  my   style ")
	if err != nil {
		t.Fatal(err)
	}
	if q := fake.last().GetFind(); q.GetPath() != "/home/alice/sites/blog" || q.GetName() != "my style" {
		t.Errorf("the server was asked for %v", q)
	}
	if f := got.GetFiles(); !got.GetMore() || len(f) != 2 || f[0].GetPath() != "sites/blog/public/css/style.css" || f[0].GetEntry().GetName() != "style.css" || f[0].GetEntry().GetSize() != 12 ||
		f[1].GetPath() != "sites/blog/styles" || f[1].GetEntry().GetType() != hostingv1.FileType_FILE_TYPE_DIRECTORY {
		t.Errorf("found %v", got)
	}
	if got, err := find("", "ö1"); err != nil || got.GetFiles()[1].GetPath() != "styles" || fake.last().GetFind().GetPath() != "/home/alice" {
		t.Errorf("from the home: %v, %v", got, err)
	}
	n := fake.count()
	for _, name := range []string{"", "x", " y ", strings.Repeat("x", 101), "a\nb\x00", "\xff\xfe"} {
		if _, err := find("", name); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := find("../bob", "style"); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("elsewhere: %v", err)
	}
	if fake.count() != n {
		t.Error("the server was asked all the same")
	}
}

func TestFileChanges(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	project := alice.GetId()

	// Each change asks the server with absolute paths and is audited with
	// relative ones.
	if _, err := files.MakeDirectory(h.owner, &hostingv1.MakeDirectoryRequest{ProjectId: project, Path: "sites/shop"}); err != nil {
		t.Fatal(err)
	}
	if got := fake.last().GetMakeDirectory().GetPath(); got != "/home/alice/sites/shop" {
		t.Errorf("mkdir asked %q", got)
	}
	if d := h.auditDetails(audit.ActionDirectoryMade, "hosting_account"); d["project"] != "alice" || d["path"] != "sites/shop" {
		t.Errorf("mkdir audit %v", d)
	}

	if _, err := files.RenameFile(h.owner, &hostingv1.RenameFileRequest{ProjectId: project, From: "a.txt", To: "sites/b.txt"}); err != nil {
		t.Fatal(err)
	}
	if r := fake.last().GetRename(); r.GetFrom() != "/home/alice/a.txt" || r.GetTo() != "/home/alice/sites/b.txt" {
		t.Errorf("rename asked %v", r)
	}
	if d := h.auditDetails(audit.ActionFileRenamed, "hosting_account"); d["from"] != "a.txt" || d["to"] != "sites/b.txt" {
		t.Errorf("rename audit %v", d)
	}

	if _, err := files.ChangeFileMode(h.owner, &hostingv1.ChangeFileModeRequest{ProjectId: project, Path: "wp-config.php", Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	if c := fake.last().GetChangeMode(); c.GetPath() != "/home/alice/wp-config.php" || c.GetMode() != 0o600 {
		t.Errorf("chmod asked %v", c)
	}
	if d := h.auditDetails(audit.ActionFileModeChanged, "hosting_account"); d["path"] != "wp-config.php" || d["mode"] != "0600" {
		t.Errorf("chmod audit %v", d)
	}

	if _, err := files.DeleteFile(h.owner, &hostingv1.DeleteFileRequest{ProjectId: project, Path: "old.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := files.DeleteFile(h.owner, &hostingv1.DeleteFileRequest{ProjectId: project, Path: "sites/old", Recursive: true}); err != nil {
		t.Fatal(err)
	}
	if r := fake.last().GetRemove(); r.GetPath() != "/home/alice/sites/old" || !r.GetRecursive() {
		t.Errorf("delete asked %v", r)
	}
	if got := fake.timeouts[len(fake.timeouts)-2:]; got[0] != fileTimeout || got[1] != nodes.MaxRequestTimeout {
		t.Errorf("delete timeouts %v", got)
	}
	if d := h.auditDetails(audit.ActionFileDeleted, "hosting_account"); d["path"] != "sites/old" || d["recursive"] != "true" || d["finished"] != "" {
		t.Errorf("delete audit %v", d)
	}

	// Refusals before the server is asked.
	before := fake.count()
	for name, err := range map[string]error{
		"mkdir the home":  second(files.MakeDirectory(h.owner, &hostingv1.MakeDirectoryRequest{ProjectId: project, Path: "."})),
		"rename the home": second(files.RenameFile(h.owner, &hostingv1.RenameFileRequest{ProjectId: project, From: "", To: "x"})),
		"rename out":      second(files.RenameFile(h.owner, &hostingv1.RenameFileRequest{ProjectId: project, From: "a", To: "../bob/a"})),
		"delete the home": second(files.DeleteFile(h.owner, &hostingv1.DeleteFileRequest{ProjectId: project, Path: "sites/..", Recursive: true})),
		"setuid":          second(files.ChangeFileMode(h.owner, &hostingv1.ChangeFileModeRequest{ProjectId: project, Path: "a", Mode: 0o4755})),
		"chmod out":       second(files.ChangeFileMode(h.owner, &hostingv1.ChangeFileModeRequest{ProjectId: project, Path: "/etc/passwd", Mode: 0o644})),
	} {
		if codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if fake.count() != before {
		t.Errorf("the server was asked %d times for refused calls", fake.count()-before)
	}

	// What the server refuses is not audited.
	renames := h.auditCount(audit.ActionFileRenamed)
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_INVALID, Message: "a file or folder of that name is there already"}}}, nil
	}
	_, err := files.RenameFile(h.owner, &hostingv1.RenameFileRequest{ProjectId: project, From: "a", To: "b"})
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "there already") {
		t.Errorf("refused rename: %v", err)
	}
	if h.auditCount(audit.ActionFileRenamed) != renames {
		t.Error("a refused rename was audited")
	}

	// A recursive delete that runs out of time may have deleted part of
	// the folder: that is audited too.
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) { return nil, context.DeadlineExceeded }
	_, err = files.DeleteFile(h.owner, &hostingv1.DeleteFileRequest{ProjectId: project, Path: "node_modules", Recursive: true})
	if codeOf(err) != connect.CodeDeadlineExceeded || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("slow delete: %v", err)
	}
	if d := h.auditDetails(audit.ActionFileDeleted, "hosting_account"); d["path"] != "node_modules" || d["finished"] != "false" {
		t.Errorf("slow delete audit %v", d)
	}
}

func second[T any](_ T, err error) error { return err }

func TestReadFile(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	modified := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{
			Entry: &agentv1.FileEntry{Name: "index.php", Type: "file", Size: 11, Mode: 0o640, Modified: timestamppb.New(modified)},
		}}}, nil
	}
	read := func(chunks ...*agentv1.TunnelRequest) (*hostingv1.ReadFileResponse, error) {
		fake.fill = func(tun *fakeTermTunnel) {
			for _, c := range chunks {
				tun.fromAgent <- c
			}
			// Without an end, the transfer stops.
			if len(chunks) == 0 || chunks[len(chunks)-1].GetEnd() == nil {
				tun.Close()
			}
		}
		return files.ReadFile(h.owner, &hostingv1.ReadFileRequest{ProjectId: alice.GetId(), Path: "public/index.php"})
	}
	data := func(s string) *agentv1.TunnelRequest { return &agentv1.TunnelRequest{Data: []byte(s)} }
	end := func(code int32, reason string) *agentv1.TunnelRequest {
		return &agentv1.TunnelRequest{End: &agentv1.TunnelEnd{ExitCode: code, Reason: reason}}
	}

	res, err := read(data("<?php "), data("echo 1;"), end(0, ""))
	if err != nil {
		t.Fatal(err)
	}
	if string(res.GetContent()) != "<?php echo 1;" || res.GetMode() != 0o640 || !res.GetModified().AsTime().Equal(modified) {
		t.Errorf("read %v", res)
	}
	if r := fake.last().GetRead(); r.GetPath() != "/home/alice/public/index.php" || r.GetMaxSize() != maxEditorFile {
		t.Errorf("the server was asked %v", r)
	}
	if !fake.tunnels[0].isClosed() {
		t.Error("the tunnel was left open")
	}
	// A picture can be larger.
	fake.fill = func(tun *fakeTermTunnel) { tun.fromAgent <- end(0, "") }
	if _, err := files.ReadFile(h.owner, &hostingv1.ReadFileRequest{ProjectId: alice.GetId(), Path: "public/Tulips.JPG", Picture: true}); err != nil || fake.last().GetRead().GetMaxSize() != 8<<20 {
		t.Errorf("a picture: %v, asked for %v", err, fake.last().GetRead())
	}
	if _, err := files.ReadFile(h.owner, &hostingv1.ReadFileRequest{ProjectId: alice.GetId(), Path: "public/index.php", Picture: true}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a program as a picture: %v", err)
	}

	if _, err := read(data("<?php"), end(1, "read the file: input/output error")); codeOf(err) != connect.CodeAborted || !strings.Contains(err.Error(), "input/output") {
		t.Errorf("a failed read: %v", err)
	}
	if _, err := read(data("<?php")); codeOf(err) != connect.CodeAborted {
		t.Errorf("a stopped read: %v", err)
	}
	big := bytes.Repeat([]byte("a"), 1<<20)
	if _, err := read(&agentv1.TunnelRequest{Data: big}, &agentv1.TunnelRequest{Data: big}, data("a"), end(0, "")); codeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("too much: %v", err)
	}
	if _, err := files.ReadFile(h.owner, &hostingv1.ReadFileRequest{ProjectId: alice.GetId()}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("read the home: %v", err)
	}
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_Error{Error: &agentv1.AgentError{Code: agentv1.AgentError_CODE_INVALID, Message: "this is a link: open the file it points to"}}}, nil
	}
	if _, err := read(); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "link") {
		t.Errorf("a link: %v", err)
	}
	fake.answer = func(*agentv1.FileRequest) (*agentv1.AgentResponse, error) {
		return &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{}}}, nil
	}
	h.svc.tunnels = func(context.Context, uuid.UUID, *agentv1.AgentRequest, time.Duration) (terminalTunnel, *agentv1.AgentResponse, error) {
		return nil, &agentv1.AgentResponse{Result: &agentv1.AgentResponse_File{File: &agentv1.FileResponse{}}}, nodes.ErrNoTunnel
	}
	if _, err := read(); codeOf(err) != connect.CodeAborted {
		t.Errorf("no tunnel: %v", err)
	}
}

func TestWriteFile(t *testing.T) {
	h := newHarness(t)
	files := fileHandler{h.svc}
	h.addNode("main", time.Second, "web")
	alice := h.mustCreate("alice", "")
	h.sync()
	fake := newFakeFiles(h)
	// The agent's side: it takes the bytes it was told of, then ends.
	agentEnd := &agentv1.TunnelEnd{}
	var received [][]byte
	fake.fill = func(tun *fakeTermTunnel) {
		size := fake.asked[len(fake.asked)-1].GetWrite().GetSize()
		go func() {
			var got uint64
			for got < size {
				r, ok := <-tun.toAgent
				if !ok {
					return
				}
				received = append(received, r.GetData())
				got += uint64(len(r.GetData()))
			}
			tun.fromAgent <- &agentv1.TunnelRequest{End: agentEnd}
		}()
	}

	content := bytes.Repeat([]byte("x"), 150<<10)
	if _, err := files.WriteFile(h.owner, &hostingv1.WriteFileRequest{ProjectId: alice.GetId(), Path: "public/big.txt", Content: content, Create: true}); err != nil {
		t.Fatal(err)
	}
	if w := fake.last().GetWrite(); w.GetPath() != "/home/alice/public/big.txt" || w.GetSize() != uint64(len(content)) || !w.GetCreate() {
		t.Errorf("the server was asked %v", w)
	}
	if len(received) != 3 || len(received[0]) != fileChunk || !bytes.Equal(bytes.Join(received, nil), content) {
		t.Errorf("%d chunks", len(received))
	}
	if d := h.auditDetails(audit.ActionFileWritten, "hosting_account"); d["path"] != "public/big.txt" || d["size"] != "153600" || d["created"] != "true" {
		t.Errorf("audit %v", d)
	}

	// An empty file: no bytes, only the end.
	received = nil
	if _, err := files.WriteFile(h.owner, &hostingv1.WriteFileRequest{ProjectId: alice.GetId(), Path: "empty"}); err != nil {
		t.Fatal(err)
	}
	if len(received) != 0 {
		t.Errorf("sent %d chunks for nothing", len(received))
	}

	// A save the server refuses at the end is not audited.
	written := h.auditCount(audit.ActionFileWritten)
	agentEnd = &agentv1.TunnelEnd{ExitCode: 1, Reason: "no space left on device"}
	_, err := files.WriteFile(h.owner, &hostingv1.WriteFileRequest{ProjectId: alice.GetId(), Path: "a.txt", Content: []byte("a")})
	if codeOf(err) != connect.CodeAborted || !strings.Contains(err.Error(), "no space") {
		t.Errorf("a failed save: %v", err)
	}
	if h.auditCount(audit.ActionFileWritten) != written {
		t.Error("a failed save was audited")
	}

	// Too large, or the home: refused before the server is asked.
	before := fake.count()
	if _, err := files.WriteFile(h.owner, &hostingv1.WriteFileRequest{ProjectId: alice.GetId(), Path: "a", Content: make([]byte, maxEditorFile+1)}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("too large: %v", err)
	}
	if _, err := files.WriteFile(h.owner, &hostingv1.WriteFileRequest{ProjectId: alice.GetId(), Path: "", Content: []byte("a")}); codeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("the home: %v", err)
	}
	if fake.count() != before {
		t.Error("the server was asked for a refused save")
	}
}
