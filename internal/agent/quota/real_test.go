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
