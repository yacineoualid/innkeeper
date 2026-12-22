// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
)

// testFiles returns the file manager's agent side with an SFTP server in
// this process, over pipes, standing for the account's sftp-server; home
// is a temporary directory.
func testFiles(t *testing.T) (f *files, home string, started *int, clock *time.Time) {
	t.Helper()
	home = t.TempDir()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	clock = &now
	n := 0
	var mu sync.Mutex
	acct := accountObj("a", "shop", 100000, 1, false)
	f = &files{
		objects: func(kind string) []*agentv1.DesiredObject {
			if kind == account.Kind {
				return []*agentv1.DesiredObject{acct}
			}
			return nil
		},
		start: func(string, uint32, string) (*sftp.Client, func(), error) {
			mu.Lock()
			n++
			mu.Unlock()
			toServer, fromClient := io.Pipe()
			toClient, fromServer := io.Pipe()
			srv, err := sftp.NewServer(struct {
				io.Reader
				io.WriteCloser
			}{toServer, fromServer})
			if err != nil {
				return nil, nil, err
			}
			// Like sftp-server, the server ends with its input and then
			// closes its output.
			go func() {
				_ = srv.Serve()
				_ = fromServer.Close()
			}()
			c, err := sftp.NewClientPipe(toClient, fromClient)
			if err != nil {
				return nil, nil, err
			}
			return c, func() { _ = c.Close() }, nil
		},
		home:     func(string) string { return home },
		now:      func() time.Time { return *clock },
		log:      slog.New(slog.DiscardHandler),
		sessions: map[string]*fileSession{},
	}
	t.Cleanup(func() {
		for _, s := range f.sessions {
			s.stop()
		}
	})
	return f, home, &n, clock
}

func fileReq(op *agentv1.FileRequest) *agentv1.AgentRequest {
	if op.GetAccount() == "" {
		op.Account, op.Uid = "shop", 100000
	}
	if op.GetClient() == "" {
		op.Client = "ada"
	}
	return &agentv1.AgentRequest{Id: "req-1", Body: &agentv1.AgentRequest_File{File: op}}
}

func ask(f *files, ctx context.Context, op *agentv1.FileRequest) *agentv1.AgentResponse {
	req := fileReq(op)
	return f.answer(ctx, req, req.GetFile())
}

func code(r *agentv1.AgentResponse) agentv1.AgentError_Code { return r.GetError().GetCode() }

func writeTestFile(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func TestFilesList(t *testing.T) {
	f, home, _, _ := testFiles(t)
	writeTestFile(t, filepath.Join(home, "b.txt"), "hello", 0o640)
	if err := os.MkdirAll(filepath.Join(home, "z-dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "a-dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(home, "a-dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/shadow", filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	r := ask(f, bg, &agentv1.FileRequest{Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: home}}})
	var names []string
	for _, e := range r.GetFile().GetEntries() {
		names = append(names, e.GetName()+":"+e.GetType())
	}
	if got := strings.Join(names, " "); got != "a-dir:directory z-dir:directory b.txt:file link:link" {
		t.Fatalf("entries %s (%v)", got, r)
	}
	e := r.GetFile().GetEntries()
	if e[2].GetSize() != 5 || e[2].GetMode() != 0o640 || e[0].GetMode() != 0o750 || e[3].GetLinkTarget() != "/etc/shadow" || e[2].GetModified() == nil {
		t.Errorf("entries %v", e)
	}
	if code(ask(f, bg, &agentv1.FileRequest{Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: home + "/b.txt"}}})) != agentv1.AgentError_CODE_INVALID {
		t.Error("a file listed as a folder")
	}
	if code(ask(f, bg, &agentv1.FileRequest{Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: home + "/none"}}})) != agentv1.AgentError_CODE_NOT_FOUND {
		t.Error("a missing folder")
	}

	// A listing larger than the answer may carry is cut short, and says so.
	budget := maxListAnswer
	maxListAnswer = 100
	t.Cleanup(func() { maxListAnswer = budget })
	r = ask(f, bg, &agentv1.FileRequest{Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: home}}})
	if got := len(r.GetFile().GetEntries()); !r.GetFile().GetTruncated() || got == 0 || got >= 4 {
		t.Errorf("a cut listing: %d entries, truncated %v", got, r.GetFile().GetTruncated())
	}
}

func TestFilesChanges(t *testing.T) {
	f, home, _, _ := testFiles(t)
	in := func(p string) string { return filepath.Join(home, p) }
	op := func(o *agentv1.FileRequest) agentv1.AgentError_Code { return code(ask(f, bg, o)) }
	mkdir := func(p string) *agentv1.FileRequest {
		return &agentv1.FileRequest{Op: &agentv1.FileRequest_MakeDirectory{MakeDirectory: &agentv1.FilePath{Path: p}}}
	}
	rename := func(from, to string) *agentv1.FileRequest {
		return &agentv1.FileRequest{Op: &agentv1.FileRequest_Rename{Rename: &agentv1.RenameFile{From: from, To: to}}}
	}
	remove := func(p string, recursive bool) *agentv1.FileRequest {
		return &agentv1.FileRequest{Op: &agentv1.FileRequest_Remove{Remove: &agentv1.RemoveFile{Path: p, Recursive: recursive}}}
	}
	chmod := func(p string, mode uint32) *agentv1.FileRequest {
		return &agentv1.FileRequest{Op: &agentv1.FileRequest_ChangeMode{ChangeMode: &agentv1.ChangeFileMode{Path: p, Mode: mode}}}
	}

	// Folders.
	if c := op(mkdir(in("sites"))); c != agentv1.AgentError_CODE_UNSPECIFIED {
		t.Fatalf("mkdir: %v", c)
	}
	if fi, err := os.Stat(in("sites")); err != nil || !fi.IsDir() {
		t.Errorf("no folder: %v", err)
	}
	for name, o := range map[string]*agentv1.FileRequest{"again": mkdir(in("sites")), "the home": mkdir(home)} {
		if c := op(o); c != agentv1.AgentError_CODE_INVALID {
			t.Errorf("mkdir %s: %v", name, c)
		}
	}

	// Renames.
	writeTestFile(t, in("a.txt"), "a", 0o644)
	writeTestFile(t, in("b.txt"), "b", 0o644)
	if c := op(rename(in("a.txt"), in("sites/a.txt"))); c != agentv1.AgentError_CODE_UNSPECIFIED {
		t.Fatalf("rename: %v", c)
	}
	if b, _ := os.ReadFile(in("sites/a.txt")); string(b) != "a" {
		t.Error("not moved")
	}
	for name, o := range map[string]*agentv1.FileRequest{
		"over a file":   rename(in("b.txt"), in("sites/a.txt")),
		"into itself":   rename(in("sites"), in("sites/inner")),
		"the home":      rename(home, in("elsewhere")),
		"over the home": rename(in("b.txt"), home),
	} {
		if c := op(o); c != agentv1.AgentError_CODE_INVALID {
			t.Errorf("rename %s: %v", name, c)
		}
	}
	if b, _ := os.ReadFile(in("sites/a.txt")); string(b) != "a" {
		t.Error("a refused rename changed a file")
	}

	// Modes.
	if c := op(chmod(in("b.txt"), 0o600)); c != agentv1.AgentError_CODE_UNSPECIFIED {
		t.Fatalf("chmod: %v", c)
	}
	if fi, _ := os.Stat(in("b.txt")); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := os.Symlink(in("b.txt"), in("b-link")); err != nil {
		t.Fatal(err)
	}
	for name, o := range map[string]*agentv1.FileRequest{"setuid": chmod(in("b.txt"), 0o4755), "a link": chmod(in("b-link"), 0o644)} {
		if c := op(o); c != agentv1.AgentError_CODE_INVALID {
			t.Errorf("chmod %s: %v", name, c)
		}
	}

	// Deletes: a folder with a link out of it goes; what the link points
	// to stays.
	outside := t.TempDir()
	writeTestFile(t, filepath.Join(outside, "keep.txt"), "keep", 0o644)
	writeTestFile(t, in("sites/blog/public/index.html"), "<h1>hi</h1>", 0o644)
	if err := os.Symlink(outside, in("sites/blog/out")); err != nil {
		t.Fatal(err)
	}
	if c := op(remove(in("sites"), false)); c != agentv1.AgentError_CODE_INVALID {
		t.Errorf("a folder with files, without recursive: %v", c)
	}
	if c := op(remove(in("sites"), true)); c != agentv1.AgentError_CODE_UNSPECIFIED {
		t.Fatalf("recursive delete: %v", c)
	}
	if _, err := os.Stat(in("sites")); !os.IsNotExist(err) {
		t.Errorf("the folder is still there: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(b) != "keep" {
		t.Errorf("a link was followed: %v", err)
	}
	if c := op(remove(in("b-link"), false)); c != agentv1.AgentError_CODE_UNSPECIFIED {
		t.Errorf("delete a link: %v", c)
	}
	if _, err := os.Stat(in("b.txt")); err != nil {
		t.Errorf("deleting a link deleted its target: %v", err)
	}
	if c := op(remove(home, true)); c != agentv1.AgentError_CODE_INVALID {
		t.Errorf("delete the home: %v", c)
	}
	if c := op(remove(in("none"), false)); c != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("delete what is not there: %v", c)
	}
	// A delete stops once its request has timed out.
	writeTestFile(t, in("big/one/a"), "a", 0o644)
	writeTestFile(t, in("big/two/b"), "b", 0o644)
	done, cancel := context.WithCancel(bg)
	cancel()
	if c := code(ask(f, done, remove(in("big"), true))); c != agentv1.AgentError_CODE_FAILED {
		t.Errorf("a delete after its time: %v", c)
	}
	if _, err := os.Stat(in("big")); err != nil {
		t.Errorf("deleted anyway: %v", err)
	}
}

func TestFilesRefuses(t *testing.T) {
	f, home, started, _ := testFiles(t)
	list := func(p string) *agentv1.FileRequest {
		return &agentv1.FileRequest{Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: p}}}
	}
	for name, tc := range map[string]struct {
		op   *agentv1.FileRequest
		code agentv1.AgentError_Code
	}{
		"outside the home":    {list("/etc"), agentv1.AgentError_CODE_INVALID},
		"beside the home":     {list(home + "x"), agentv1.AgentError_CODE_INVALID},
		"up and out":          {list(home + "/../x"), agentv1.AgentError_CODE_INVALID},
		"relative":            {list("sites"), agentv1.AgentError_CODE_INVALID},
		"a trailing slash":    {list(home + "/"), agentv1.AgentError_CODE_INVALID},
		"a NUL":               {list(home + "/a\x00b"), agentv1.AgentError_CODE_INVALID},
		"a rename out":        {&agentv1.FileRequest{Op: &agentv1.FileRequest_Rename{Rename: &agentv1.RenameFile{From: home + "/a", To: "/tmp/a"}}}, agentv1.AgentError_CODE_INVALID},
		"an account not here": {&agentv1.FileRequest{Account: "other", Uid: 100009, Op: list(home).GetOp()}, agentv1.AgentError_CODE_NOT_FOUND},
		"a bad account":       {&agentv1.FileRequest{Account: "Shop", Uid: 100000, Op: list(home).GetOp()}, agentv1.AgentError_CODE_INVALID},
		"a client too long":   {&agentv1.FileRequest{Client: strings.Repeat("x", 65), Op: list(home).GetOp()}, agentv1.AgentError_CODE_INVALID},
		"no operation":        {&agentv1.FileRequest{}, agentv1.AgentError_CODE_UNSUPPORTED},
	} {
		if got := code(ask(f, bg, tc.op)); got != tc.code {
			t.Errorf("%s: %v, want %v", name, got, tc.code)
		}
	}
	if *started != 0 {
		t.Errorf("%d sessions started for refused requests", *started)
	}
}

// tunnelCtx returns a context whose requests open tun.
func tunnelCtx(tun *fakeTunnel) context.Context {
	return withTunnels(bg, tunnelOpener{base: bg, open: func(context.Context, string) (tunnel, error) { return tun, nil }})
}

// drain reads a tunnel's data until its end.
func drain(t *testing.T, tun *fakeTunnel) ([]byte, *agentv1.TunnelEnd) {
	t.Helper()
	var data []byte
	for {
		select {
		case r := <-tun.out:
			if r.GetEnd() != nil {
				return data, r.GetEnd()
			}
			data = append(data, r.GetData()...)
		case <-time.After(10 * time.Second):
			t.Fatal("no end within 10 seconds")
		}
	}
}

func TestFilesReadWrite(t *testing.T) {
	f, home, _, _ := testFiles(t)
	in := func(p string) string { return filepath.Join(home, p) }
	big := bytes.Repeat([]byte("0123456789"), 10000) // 100 KB: several messages
	writeTestFile(t, in("wp-config.php"), string(big), 0o600)

	// A read: the file in the answer, its bytes through the tunnel.
	tun := newFakeTunnel()
	r := ask(f, tunnelCtx(tun), &agentv1.FileRequest{Op: &agentv1.FileRequest_Read{Read: &agentv1.ReadFile{Path: in("wp-config.php"), MaxSize: 2 << 20}}})
	if r.GetFile().GetEntry().GetSize() != uint64(len(big)) || r.GetFile().GetEntry().GetMode() != 0o600 {
		t.Fatalf("read answer %v", r)
	}
	if data, end := drain(t, tun); !bytes.Equal(data, big) || end.GetExitCode() != 0 {
		t.Errorf("read %d bytes, end %v", len(data), end)
	}
	if err := os.Symlink(in("wp-config.php"), in("link.php")); err != nil {
		t.Fatal(err)
	}
	for name, rd := range map[string]*agentv1.ReadFile{
		"too large": {Path: in("wp-config.php"), MaxSize: 10},
		"a link":    {Path: in("link.php"), MaxSize: 2 << 20},
		"a folder":  {Path: home, MaxSize: 2 << 20},
	} {
		if c := code(ask(f, tunnelCtx(newFakeTunnel()), &agentv1.FileRequest{Op: &agentv1.FileRequest_Read{Read: rd}})); c != agentv1.AgentError_CODE_INVALID {
			t.Errorf("read %s: %v", name, c)
		}
	}

	write := func(w *agentv1.WriteFile, chunks ...[]byte) (*agentv1.AgentResponse, *agentv1.TunnelEnd) {
		t.Helper()
		tun := newFakeTunnel()
		r := ask(f, tunnelCtx(tun), &agentv1.FileRequest{Op: &agentv1.FileRequest_Write{Write: w}})
		if r.GetError() != nil {
			return r, nil
		}
		for _, c := range chunks {
			tun.in <- &agentv1.TunnelResponse{Data: c}
		}
		if len(chunks) == 0 && w.GetSize() > 0 {
			close(tun.in) // the transfer stops
		}
		_, end := drain(t, tun)
		return r, end
	}
	// A new file.
	if _, end := write(&agentv1.WriteFile{Path: in("new.txt"), Size: 11, Create: true}, []byte("hello "), []byte("world")); end.GetExitCode() != 0 {
		t.Fatalf("create: %v", end)
	}
	if b, _ := os.ReadFile(in("new.txt")); string(b) != "hello world" {
		t.Errorf("new.txt %q", b)
	}
	// A save keeps the file's mode.
	if _, end := write(&agentv1.WriteFile{Path: in("wp-config.php"), Size: 4}, []byte("<?ph"), nil); end.GetExitCode() != 0 {
		t.Fatalf("save: %v", end)
	}
	if fi, _ := os.Stat(in("wp-config.php")); fi.Mode().Perm() != 0o600 || fi.Size() != 4 {
		t.Errorf("after the save: %v, %d bytes", fi.Mode(), fi.Size())
	}
	// An empty file.
	if _, end := write(&agentv1.WriteFile{Path: in("empty"), Size: 0, Create: true}); end.GetExitCode() != 0 {
		t.Errorf("empty: %v", end)
	}
	// Refusals before any byte.
	for name, w := range map[string]*agentv1.WriteFile{
		"create over a file": {Path: in("new.txt"), Size: 1, Create: true},
		"a folder":           {Path: home, Size: 1},
		"a link":             {Path: in("link.php"), Size: 1},
		"no such folder":     {Path: in("none/x.txt"), Size: 1},
		"too large":          {Path: in("huge"), Size: maxWriteSize + 1},
	} {
		if r, _ := write(w); code(r) == agentv1.AgentError_CODE_UNSPECIFIED {
			t.Errorf("write %s: accepted", name)
		}
	}
	// A transfer that stops, or brings too much, leaves the file as it was
	// and nothing beside it.
	if _, end := write(&agentv1.WriteFile{Path: in("new.txt"), Size: 100}); end.GetExitCode() == 0 {
		t.Error("a stopped transfer was put in place")
	}
	if _, end := write(&agentv1.WriteFile{Path: in("new.txt"), Size: 2}, []byte("abc")); end.GetExitCode() == 0 {
		t.Error("too many bytes were put in place")
	}
	if b, _ := os.ReadFile(in("new.txt")); string(b) != "hello world" {
		t.Errorf("new.txt became %q", b)
	}
	leftover, _ := filepath.Glob(in(".innkeeper-*"))
	if len(leftover) != 0 {
		t.Errorf("left behind: %v", leftover)
	}
	// Without a way to open a tunnel, nothing is read.
	if c := code(ask(f, bg, &agentv1.FileRequest{Op: &agentv1.FileRequest_Read{Read: &agentv1.ReadFile{Path: in("new.txt"), MaxSize: 100}}})); c != agentv1.AgentError_CODE_FAILED {
		t.Errorf("no tunnels: %v", c)
	}
}

func TestFileSessions(t *testing.T) {
	f, home, started, clock := testFiles(t)
	list := func(client string) agentv1.AgentError_Code {
		return code(ask(f, bg, &agentv1.FileRequest{Client: client, Op: &agentv1.FileRequest_List{List: &agentv1.FilePath{Path: home}}}))
	}
	// One session per client, used again.
	for _, c := range []string{"ada", "ada", "grace"} {
		if got := list(c); got != agentv1.AgentError_CODE_UNSPECIFIED {
			t.Fatalf("list as %s: %v", c, got)
		}
	}
	if *started != 2 || len(f.sessions) != 2 {
		t.Errorf("%d started, %d open", *started, len(f.sessions))
	}
	// Idle ones close.
	*clock = clock.Add(fileSessionIdle - time.Second)
	f.sweep()
	if len(f.sessions) != 2 {
		t.Errorf("closed early: %d open", len(f.sessions))
	}
	*clock = clock.Add(2 * time.Second)
	f.sweep()
	if len(f.sessions) != 0 {
		t.Errorf("%d still open", len(f.sessions))
	}
	// A full server refuses a new client while all are in use.
	for i := range maxFileSessions {
		f.sessions[string(rune('a'+i))] = &fileSession{inUse: 1, stop: func() {}, lastUsed: *clock}
	}
	if got := list("someone"); got != agentv1.AgentError_CODE_BUSY {
		t.Errorf("full: %v", got)
	}
	for k := range f.sessions {
		delete(f.sessions, k)
	}
}
