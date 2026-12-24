// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// realRunner runs commands on the server that the test is on.
type realRunner struct{ *testing.T }

func (r realRunner) Run(ctx context.Context, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the package's own commands
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	r.Logf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, out)
	}
	return nil
}

// TestRealServer prepares the server that it runs on for quotas, for
// test/server/quotas.sh. It changes how the server starts.
func TestRealServer(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_SYSTEM") == "" || os.Getenv("QUOTA_WANT") == "" {
		t.Skip("it changes how this machine starts; test/server/quotas.sh runs it")
	}
	st, err := NewHost(realRunner{t}).Ensure(context.Background(), os.Getenv("QUOTA_WANT") == "on")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("status: %s\n", b)
}

// TestRealProjects holds projects of the server that it runs on to their disk
// space, for test/server/quotas.sh. QUOTA_PROJECTS has them, as JSON.
func TestRealProjects(t *testing.T) {
	text := os.Getenv("QUOTA_PROJECTS")
	if os.Getenv("INNKEEPER_TEST_SYSTEM") == "" || text == "" {
		t.Skip("it changes this machine's files; test/server/quotas.sh runs it")
	}
	var list []Project
	if err := json.Unmarshal([]byte(text), &list); err != nil {
		t.Fatal(err)
	}
	p := NewProjects(NewHost(realRunner{t}))
	todo, err := p.Hold(list)
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range todo {
		if err := p.Mark(context.Background(), pr); err != nil {
			t.Error(err)
		}
	}
	if left, err := p.Hold(list); err != nil || len(left) > 0 {
		t.Errorf("not held: %v, %v", left, err)
	}
	b, err := json.Marshal(struct {
		Marked int
		Uses   map[uint32]Use
	}{len(todo), p.Uses()})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("projects: %s\n", b)
}
