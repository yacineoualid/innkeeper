// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"os"
	"syscall"
	"testing"
)

// TestMain runs the tests with the umask of the agent's service
// (packaging/systemd/innkeeperd.service): no file's mode may depend on it.
func TestMain(m *testing.M) {
	syscall.Umask(0o077)
	os.Exit(m.Run())
}
