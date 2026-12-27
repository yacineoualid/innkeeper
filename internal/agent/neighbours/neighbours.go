// SPDX-License-Identifier: AGPL-3.0-only

package neighbours

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	// Root is where the control groups are.
	Root = "/sys/fs/cgroup"
	// userSlice has a slice for each user, and with it for each project (ADR-0005).
	userSlice = "user.slice"
	// The program's name in the kernel is this and the beginning of a hash of it.
	prefix = "ik_nb_"
	// maxPrograms is how many programs can be at the root at once.
	maxPrograms = 64
)

// Keep has the program in place, or takes it away. It does nothing if all is as it should be.
// root is where the control groups are, and firstUID the first user ID of a project.
func Keep(root string, firstUID uint32, on bool) error {
	dir, err := os.Open(root) //nolint:gosec // the caller says where they are
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	var fs unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &fs); err != nil {
		return err
	}
	if fs.Type != unix.CGROUP2_SUPER_MAGIC {
		return errors.New(root + " does not have control groups of version 2")
	}
	have, err := attached(dir)
	if err != nil {
		return fmt.Errorf("read which programs are at the control groups: %w", err)
	}
	var want string
	if on {
		var st unix.Stat_t
		if err := unix.Stat(filepath.Join(root, userSlice), &st); err != nil {
			return fmt.Errorf("%s: %w", userSlice, err)
		}
		code, err := assemble(program(int32(firstUID), st.Ino)) //nolint:gosec // projects' user IDs are small
		if err != nil {
			return err
		}
		sum := sha256.Sum256(code)
		want = prefix + hex.EncodeToString(sum[:4])
		if _, ok := have[want]; !ok {
			// The new one first, so that there always is one.
			if err := attach(dir, want, code); err != nil {
				return err
			}
		}
	}
	for name, ids := range have {
		if !ours(name) {
			continue
		}
		if name == want {
			ids = ids[1:]
		}
		for _, id := range ids {
			if err := detach(dir, id); err != nil {
				return fmt.Errorf("take an old program away: %w", err)
			}
		}
	}
	return nil
}

func ours(name string) bool { return strings.HasPrefix(name, prefix) }
