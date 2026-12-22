// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// pauseFile is where Podman keeps the ID of the process that holds an
// account's namespaces, in the account's run folder.
const pauseFile = "libpod/tmp/pause.pid"

// clearPause removes Podman's record of the process that holds the
// account's namespaces if that process is gone. Each command starts one if
// there is none, and it ends with the unit of the command. Podman usually
// copes, but 4.9 can stay stuck on such a record, with "cannot re-exec
// process to join the existing user namespace", until the server restarts.
func clearPause(root string, a Account) error {
	// Beneath the folder only: it is the account's.
	dir, err := os.OpenRoot(filepath.Join(root, a.run()))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	f, err := dir.Open(pauseFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	b, err := io.ReadAll(io.LimitReader(f, 32))
	_ = f.Close()
	if err != nil {
		return err
	}
	if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && runsAs(root, pid, a.UID) {
		return nil
	}
	if err := dir.Remove(pauseFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// runsAs reports whether a process is there and runs as a user. The number
// of one that ended may be another's by now.
func runsAs(root string, pid int, uid uint32) bool {
	if pid <= 1 {
		return false
	}
	b, err := os.ReadFile(filepath.Join(root, "proc", strconv.Itoa(pid), "status")) //nolint:gosec // a number
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "Uid:" {
			return f[1] == strconv.FormatUint(uint64(uid), 10)
		}
	}
	return false
}
