// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"fmt"
	"os"
	"syscall"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/agent/oldcopy"
)

// TestMain runs the tests with the umask of the agent's service
// (packaging/systemd/innkeeperd.service): no file's mode may depend on it.
//
// The test's own program takes the place of the agent's where files come from an old server.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == oldcopy.Verb {
		status, err := oldcopy.Main(os.Args[2:], os.Stdin, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
		}
		syscall.Exit(status) // os.Exit waits for a second when the race detector is on
	}
	syscall.Umask(0o077)
	os.Exit(m.Run())
}
