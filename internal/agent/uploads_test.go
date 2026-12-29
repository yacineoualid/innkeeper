// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/account"
	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
)

const uploadID = "0a1b2c3d-7a47-4d0f-9a5e-2f1f0a7d5c21"

func (b *moveBed) upload(id string, size, offset uint64, data []byte) (uint64, *agentv1.AgentError) {
	b.t.Helper()
	resp, ok := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_UploadArchive{UploadArchive: &agentv1.UploadArchiveRequest{Id: id, Size: size, Offset: offset, Data: data}}})
	if !ok {
		b.t.Fatal("no answer")
	}
	return resp.GetUploadArchive().GetHave(), resp.GetError()
}

// TestUpload: an archive comes in parts, over restarts, and becomes a project like any other.
func TestUpload(t *testing.T) {
	b := newMoveBed(t, anna())
	free, size := uint64(100<<30), uint64(200<<30)
	b.m.uploads.space = func(string) (uint64, uint64, error) { return free, size, nil }
	var archive bytes.Buffer
	if err := anna().Write(&archive, "backup-12.29.2026_10-00-00_anna", true); err != nil {
		t.Fatal(err)
	}
	whole, all := archive.Bytes(), uint64(archive.Len())
	want := func(what string, have, want uint64, e *agentv1.AgentError) {
		t.Helper()
		if e != nil || have != want {
			t.Fatalf("%s: %d bytes, %v; want %d", what, have, e, want)
		}
	}
	have, e := b.upload(uploadID, all, 0, nil)
	want("before it", have, 0, e)
	have, e = b.upload(uploadID, all, 0, whole[:1000])
	want("the first part", have, 1000, e)
	have, e = b.upload(uploadID, all, 0, whole[:1000])
	want("the first part again", have, 1000, e)
	have, e = b.upload(uploadID, all, 3000, whole[3000:4000])
	want("one too early", have, 1000, e)
	b.again()
	b.m.uploads.space = func(string) (uint64, uint64, error) { return free, size, nil }
	have, e = b.upload(uploadID, all, 0, nil)
	want("after a restart", have, 1000, e)
	if _, e := b.upload(uploadID, all, 1000, append(bytes.Clone(whole[1000:]), 'x')); e == nil || !strings.Contains(e.GetMessage(), "longer than") {
		t.Errorf("more than was said: %v", e)
	}
	have, e = b.upload(uploadID, all, 1000, whole[1000:])
	want("the rest", have, all, e)
	p := filepath.Join(b.root, "var/lib/innkeeper/agent/uploads", uploadID)
	if fi, err := os.Stat(p); err != nil || fi.Mode() != 0o600 {
		t.Errorf("%v, %v", fi, err)
	}

	q := b.ask()
	q.Uploaded = uploadID
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("with a name, too: %v", e)
	}
	q.Name = ""
	b.wantMoved2(b.move(q))

	remove := func() *agentv1.AgentError {
		resp, _ := b.m.answer(&agentv1.AgentRequest{Body: &agentv1.AgentRequest_DeleteArrival{DeleteArrival: &agentv1.DeleteArrivalRequest{Uploaded: uploadID}}})
		return resp.GetError()
	}
	for range 2 {
		if e := remove(); e != nil {
			t.Error(e)
		}
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("it is still there")
	}
	q.Id = secondID
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND || !strings.Contains(e.GetMessage(), "upload it again") {
		t.Errorf("without the archive: %v", e)
	}

	// Others need room, too.
	free = 25 << 30
	if _, e := b.upload(uploadID, 10<<30, 0, []byte("x")); e.GetCode() != agentv1.AgentError_CODE_FAILED || !strings.Contains(e.GetMessage(), "no room") || strings.ContainsAny(e.GetMessage(), "0123456789") {
		t.Errorf("without room: %v", e)
	}
	have, e = b.upload(uploadID, 5<<30, 0, []byte("x"))
	want("with room", have, 1, e)
	for what, q := range map[string]*agentv1.UploadArchiveRequest{
		"a path": {Id: "../../etc/passwd", Size: 1, Data: []byte("x")}, "another ID": {Id: strings.ToUpper(uploadID), Size: 1}, "no size": {Id: uploadID}, "a long part": {Id: uploadID, Size: 1 << 30, Data: make([]byte, maxPart+1)},
	} {
		if resp := b.m.uploads.take(q); resp.GetError().GetCode() != agentv1.AgentError_CODE_INVALID {
			t.Errorf("%s: %v", what, resp)
		}
	}
	// A link in the archive's place is not followed.
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	_, _ = b.upload(uploadID, 1<<20, uint64(len(target)), []byte("y"))
	if got, err := os.ReadFile(target); err != nil || len(got) > 0 {
		t.Errorf("behind a link: %q, %v", got, err)
	}
	if _, err := b.m.uploads.whole(uploadID); err == nil {
		t.Error("a link is taken for an archive")
	}
}

// wantMoved2 is wantMoved for a project that nobody had put anything into.
func (b *moveBed) wantMoved2(res *agentv1.MoveResult) {
	b.t.Helper()
	if res.GetProblem() != "" || res.GetFiles() < 12 || !strings.Contains(b.read("home/alice/public_html/index.php"), "example.com") {
		b.t.Fatalf("the move failed: %s", res.GetProblem())
	}
}

// TestNothing: a project that somebody gave up is emptied.
func TestNothing(t *testing.T) {
	b := newMoveBed(t, cpmovetest.Account{User: "anna", Domain: "example.com"})
	b.file("home/alice/public_html/index.php", "x", 0o600)
	b.file("home/alice/.innkeeper/kept", "kept", 0o600)
	q := &agentv1.StartMoveRequest{Id: moveID, Account: "alice", Nothing: true, Name: "cpmove-anna.tar.gz"}
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("with an archive: %v", e)
	}
	q.Name = ""
	b.objects[account.Kind][0].GetAccount().Held = false
	if e := b.start(q); e.GetCode() != agentv1.AgentError_CODE_INVALID {
		t.Errorf("one that is not held: %v", e)
	}
	b.objects[account.Kind][0].GetAccount().Held = true
	var forgotten []string
	b.m.forgetMail = func(project string) error { forgotten = append(forgotten, project); return nil }
	if res := b.move(q); res.GetProblem() != "" {
		t.Fatal(res)
	}
	if !slices.Equal(forgotten, []string{"alice"}) {
		t.Errorf("the mail that went: %v", forgotten)
	}
	if _, err := os.Stat(filepath.Join(b.root, "home/alice/public_html")); !os.IsNotExist(err) {
		t.Errorf("its files are there: %v", err)
	}
	if b.read("home/alice/.innkeeper/kept") != "kept" {
		t.Error("Innkeeper's own went, too")
	}
}
