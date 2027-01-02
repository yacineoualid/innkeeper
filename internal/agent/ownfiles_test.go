// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/ownfiles"
)

// lookingFiles is testFiles with the helper, which runs in this process.
func lookingFiles(t *testing.T) (f *files, home string) {
	t.Helper()
	f, home, _, _ = testFiles(t)
	f.own = newOwnFiles(nil, slog.New(slog.DiscardHandler))
	f.own.run = func(ctx context.Context, _ uint32, args []string, in io.Reader, out io.Writer) error {
		return ownfiles.Main(ctx, args, in, out)
	}
	return f, home
}

func TestFindFiles(t *testing.T) {
	f, home := lookingFiles(t)
	writeTestFile(t, path.Join(home, "sites/shop/style.css"), "x", 0o640)
	writeTestFile(t, path.Join(home, "sites/shop/css/my-style.css"), "xyz", 0o600)
	find := func(dir, name string) *agentv1.AgentResponse {
		return ask(f, bg, &agentv1.FileRequest{Op: &agentv1.FileRequest_Find{Find: &agentv1.FindFiles{Path: dir, Name: name}}})
	}
	got := find(home, "STYLE").GetFile().GetFound()
	if len(got) != 2 || got[0].GetName() != "sites/shop/style.css" || got[1].GetName() != "sites/shop/css/my-style.css" || got[1].GetSize() != 3 || got[1].GetMode() != 0o600 || got[1].GetType() != "file" || got[1].GetModified() == nil {
		t.Errorf("found %v", got)
	}
	if got := find(path.Join(home, "sites/shop/css"), "style").GetFile().GetFound(); len(got) != 1 || got[0].GetName() != "my-style.css" {
		t.Errorf("in a folder: %v", got)
	}
	for what, r := range map[string]*agentv1.AgentResponse{"elsewhere": find("/etc", "passwd"), "nothing": find(home, ""), "too long": find(home, strings.Repeat("x", 401))} {
		if code(r) != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", what, r)
		}
	}
	if r := find(path.Join(home, "none"), "x"); code(r) != agentv1.AgentError_CODE_FAILED {
		t.Errorf("in no folder: %v", r)
	}

	// The helper runs as the project, whose programs may say anything.
	f.own.run = func(_ context.Context, _ uint32, _ []string, _ io.Reader, out io.Writer) error {
		_, err := io.WriteString(out, `{"files":[{"path":"../../etc/passwd","type":"file"},{"path":"/etc/passwd"},{"path":"a/../b"},{"path":"good","type":"file","size":-5,"mode":4095}]}`)
		return err
	}
	if got := find(home, "x").GetFile().GetFound(); len(got) != 1 || got[0].GetName() != "good" || got[0].GetSize() != 0 || got[0].GetMode() != 0o777 {
		t.Errorf("what it cannot say: %v", got)
	}
	f.own.run = func(_ context.Context, _ uint32, _ []string, _ io.Reader, out io.Writer) error {
		for {
			if _, err := out.Write(make([]byte, 64<<10)); err != nil {
				return nil //nolint:nilerr // as a program that does not care
			}
		}
	}
	if r := find(home, "x"); code(r) != agentv1.AgentError_CODE_FAILED {
		t.Errorf("without an end: %v", r)
	}
}

func TestPackFolder(t *testing.T) {
	f, home := lookingFiles(t)
	big := strings.Repeat("0123456789", 20_000)
	writeTestFile(t, path.Join(home, "sites/shop/public/index.html"), big, 0o640)
	writeTestFile(t, path.Join(home, "sites/shop/.env"), "x", 0o640)
	pack := func(tun *fakeTunnel, dir string) *agentv1.AgentResponse {
		return ask(f, tunnelCtx(tun), &agentv1.FileRequest{Op: &agentv1.FileRequest_Pack{Pack: &agentv1.FilePath{Path: dir}}})
	}
	tun := newFakeTunnel()
	r := pack(tun, path.Join(home, "sites/shop"))
	if e := r.GetFile().GetEntry(); e.GetName() != "shop" || e.GetSize() != uint64(len(big)+1) || e.GetType() != "directory" {
		t.Fatalf("it answers %v", r)
	}
	data, end := drain(t, tun)
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || end.GetExitCode() != 0 {
		t.Fatalf("%v, %v", err, end)
	}
	if len(z.File) != 3 {
		t.Errorf("it has %d parts", len(z.File))
	}
	if r := pack(newFakeTunnel(), path.Join(home, "sites/shop/.env")); code(r) != agentv1.AgentError_CODE_INVALID || r.GetError().GetMessage() != "This is no folder." {
		t.Errorf("a file: %v", r)
	}
	if r := pack(newFakeTunnel(), path.Join(home, "none")); code(r) != agentv1.AgentError_CODE_FAILED || !strings.Contains(r.GetError().GetMessage(), "no such file") {
		t.Errorf("nothing: %v", r)
	}
	if r := pack(newFakeTunnel(), "/etc"); code(r) != agentv1.AgentError_CODE_INVALID {
		t.Errorf("elsewhere: %v", r)
	}
	if n := len(f.own.slots); n != 0 {
		t.Errorf("%d looks still have their place", n)
	}

	// It breaks off in the middle: whoever takes it learns that.
	f.own.run = func(_ context.Context, _ uint32, _ []string, _ io.Reader, out io.Writer) error {
		_, _ = io.WriteString(out, "{\"files\":1,\"bytes\":9}\nPK half")
		return errors.New("the disk broke")
	}
	tun = newFakeTunnel()
	if r := pack(tun, home); r.GetFile() == nil {
		t.Fatal(r)
	}
	if data, end := drain(t, tun); string(data) != "PK half" || end.GetExitCode() != 1 || !strings.Contains(end.GetReason(), "the disk broke") {
		t.Errorf("%q, %v", data, end)
	}
	// Nobody takes it any longer: then it ends.
	stopped := make(chan struct{})
	f.own.run = func(ctx context.Context, _ uint32, _ []string, _ io.Reader, out io.Writer) error {
		defer close(stopped)
		_, _ = io.WriteString(out, "{\"files\":1,\"bytes\":9}\n")
		<-ctx.Done()
		return ctx.Err()
	}
	tun = newFakeTunnel()
	if r := pack(tun, home); r.GetFile() == nil {
		t.Fatal(r)
	}
	tun.end()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Error("it goes on though nobody takes it")
	}

	// As many at once as there are places, and not one more. The last one gives its place
	// back a moment after it has ended.
	for range cap(f.own.slots) {
		select {
		case f.own.slots <- struct{}{}:
		case <-time.After(10 * time.Second):
			t.Fatal("somebody keeps a place")
		}
	}
	if r := pack(newFakeTunnel(), home); code(r) != agentv1.AgentError_CODE_BUSY {
		t.Errorf("one too many: %v", r)
	}
}

func TestDatabaseUses(t *testing.T) {
	f, _ := lookingFiles(t)
	var asked []string
	says := `[{"site":"blog","database":"alice_blog","in":"public/wp-config.php"},{"site":"blog","database":"alice_blog","in":".env"},{"site":"blog","database":"bob_shop"},{"site":"other","database":"alice_blog"}]`
	f.own.run = func(_ context.Context, uid uint32, args []string, in io.Reader, out io.Writer) error {
		b, err := io.ReadAll(in)
		if err != nil || uid != 100000 {
			return errors.New("not as it should be")
		}
		asked = append(asked, strings.Join(args, " ")+" "+string(b))
		_, err = io.WriteString(out, says)
		return err
	}
	a := &accounts{files: f, objects: func(string) []*agentv1.DesiredObject {
		return []*agentv1.DesiredObject{siteObject("alice", "blog", 100000, false), siteObject("bob", "shop", 100001, false), siteObject("alice", "old", 100000, true)}
	}}
	uses := func(acct string, names ...string) *agentv1.AgentResponse {
		t.Helper()
		r, ok := a.answer(bg, &agentv1.AgentRequest{Body: &agentv1.AgentRequest_FindDatabaseUses{FindDatabaseUses: &agentv1.FindDatabaseUsesRequest{Account: acct, Uid: 100000, Databases: names}}})
		if !ok {
			t.Fatal("it does not answer")
		}
		return r
	}
	want := &agentv1.FindDatabaseUsesResponse{Uses: []*agentv1.DatabaseUse{{Site: "blog", Database: "alice_blog"}}}
	if got := uses("alice", "alice_blog", "alice_shop").GetFindDatabaseUses(); !proto.Equal(got, want) {
		t.Errorf("it says %v, want %v", got, want)
	}
	if len(asked) != 1 || asked[0] != `uses {"sites":[{"name":"blog","root":"/home/alice/sites/blog"}],"databases":["alice_blog","alice_shop"]}` {
		t.Errorf("the helper is asked %q", asked)
	}
	if r := uses("alice", "bob_shop"); code(r) != agentv1.AgentError_CODE_INVALID {
		t.Errorf("a database of somebody else: %v", r)
	}
	if r := uses("carol", "carol_x"); r.GetFindDatabaseUses() == nil || len(asked) != 1 {
		t.Errorf("without sites: %v", r)
	}
	says = "Welcome!"
	if r := uses("alice", "alice_blog"); code(r) != agentv1.AgentError_CODE_FAILED {
		t.Errorf("no answer: %v", r)
	}
}
