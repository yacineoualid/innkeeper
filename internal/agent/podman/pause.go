// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// pauseFile is where Podman keeps the ID of the process that holds an
// account's namespaces, in the account's run folder.
const pauseFile = "libpod/tmp/pause.pid"

const (
	// aliveFile is Podman's mark that it has run since the server started.
	// Without it, it forgets which containers ran, as they cannot run any
	// more.
	aliveFile = "libpod/tmp/alive"
	// locksFile is the memory with Podman's locks, which goes with the mark
	// when a server restarts. Podman's own name of it ends in the user's ID.
	locksFile = "dev/shm/libpod_rootless_lock_"
)

// clearState clears what an account's Podman left when its processes were
// killed, before the unit of the account's network starts. Podman 4.9 and 5
// believe then that a container still runs, look for its process to join its
// namespaces, and refuse every command, with "invalid internal status", until
// the server restarts. So if nothing of the account's containers is there,
// neither Podman nor a container's conmon, it is told that the server did.
func clearState(root string, a Account) error {
	if err := clearPause(root, a); err != nil {
		return err
	}
	dir, err := os.OpenRoot(filepath.Join(root, a.run()))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if _, err := dir.Lstat(pauseFile); err == nil {
		return nil // clearPause left it: its process is there
	}
	busy, err := runsAny(root, a.UID, "podman", "conmon")
	if err != nil || busy {
		return err
	}
	if err := dir.Remove(aliveFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(filepath.Join(root, locksFile+strconv.FormatUint(uint64(a.UID), 10))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// runsAny reports whether a program of one of these names runs as a user. One
// of the project's own that takes such a name keeps only its own Podman from
// being mended.
func runsAny(root string, uid uint32, names ...string) (bool, error) {
	entries, err := os.ReadDir(filepath.Join(root, "proc"))
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, "proc", e.Name(), "comm")) //nolint:gosec // a number
		if err != nil {
			continue // it ended
		}
		if slices.Contains(names, strings.TrimSpace(string(b))) && runsAs(root, pid, uid) {
			return true, nil
		}
	}
	return false, nil
}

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
