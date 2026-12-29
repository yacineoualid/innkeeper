// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/hosting/database"
)

// writtenEngine is one that knows which databases were written to.
type writtenEngine struct {
	Engine
	asked []string
}

func (e *writtenEngine) Written(_ context.Context, names []string, _ time.Time) ([]string, error) {
	e.asked = names
	return names[:1], nil
}

// What was written into a project since its switch is counted, before somebody goes back.
func TestCountWritten(t *testing.T) {
	home := t.TempDir()
	since := time.Now().Add(-time.Hour).Truncate(time.Second)
	put := func(name string, age time.Duration) {
		t.Helper()
		p := filepath.Join(home, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte("x"), 0o600), os.Chtimes(p, since.Add(-age), since.Add(-age))); err != nil { //nolint:gosec // a test's own
			t.Fatal(err)
		}
	}
	put("public_html/old.php", time.Hour)
	put("public_html/same.php", 0)
	for i, n := range []string{"a", "b", "c", "d", "e", "f"} {
		put("public_html/new "+n+"\n.php", -time.Duration(i+1)*time.Minute)
	}
	put(".local/share/containers/storage/x", -time.Minute)
	if err := os.Symlink("/etc/passwd", filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	e := &writtenEngine{}
	d := &databases{engines: map[string]Engine{database.MariaDB: e}}
	d.useDesired(func(kind string) []*agentv1.DesiredObject {
		if kind != database.Kind {
			return nil
		}
		db := func(name, engine string) *agentv1.DesiredObject {
			return &agentv1.DesiredObject{Kind: database.Kind, Id: name, Spec: &agentv1.DesiredObject_Database{Database: &agentv1.DatabaseSpec{Account: "alice", Name: name, Engine: engine}}}
		}
		return []*agentv1.DesiredObject{db("alice_shop", database.MariaDB), db("alice_other", database.MariaDB), db("alice_pg", database.PostgreSQL)}
	})
	w := &writtenCount{
		databases: d, factsOf: func(acct string) (uint32, bool) { return 100000, acct == "alice" }, live: func(_, id string) bool { return id != "gone" },
		messages: func(_, box string, _ time.Time) (uint64, error) { return uint64(len(box)), nil },
		files: func(ctx context.Context, _ uint32, _ string, since time.Time, each func(newerFile) error) error {
			argv := newerFiles(home, since)
			cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // the test's own
			cmd.Stdout = &newerList{each: each}
			return cmd.Run()
		},
	}
	ask := func(acct string) *agentv1.AgentResponse {
		resp, ok := w.answer(t.Context(), &agentv1.AgentRequest{Body: &agentv1.AgentRequest_CountWritten{CountWritten: &agentv1.CountWrittenRequest{Account: acct, SinceUnix: since.Unix(), Mailboxes: []string{"b1", "gone"}}}})
		if !ok {
			t.Fatal("nobody answers")
		}
		return resp
	}
	got := ask("alice").GetCountWritten()
	if got.GetFiles() != 6 || len(got.GetExamples()) != writtenExamples || got.GetExamples()[0] != "public_html/new f?.php" || !slices.Equal(got.GetMessages(), []uint64{2, 0}) {
		t.Errorf("%v", got)
	}
	if len(got.GetDatabases()) != 1 || !slices.Contains(e.asked, "alice_shop") || len(e.asked) != 2 {
		t.Errorf("databases %v, asked for %v", got.GetDatabases(), e.asked)
	}
	if e := ask("bob").GetError(); e.GetCode() != agentv1.AgentError_CODE_NOT_FOUND {
		t.Errorf("another project: %v", e)
	}
	w.files = func(_ context.Context, _ uint32, _ string, _ time.Time, each func(newerFile) error) error {
		_, err := (&newerList{each: each}).Write([]byte("no time\x00"))
		return err
	}
	if e := ask("alice").GetError(); !strings.Contains(e.GetMessage(), "files could not be counted") {
		t.Errorf("%v", e)
	}
}
