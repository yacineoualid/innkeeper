// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// volumesDir is where Podman keeps an account's volumes, in its storage.
const volumesDir = ".local/share/containers/storage/volumes"

// VolumeSizes returns how much an app's volumes take on the disk, in bytes,
// by their names in the app. One that Podman has not made yet is left out.
func (h *Host) VolumeSizes(ctx context.Context, acct, app string, volumes []string) (map[string]uint64, error) {
	out := map[string]uint64{}
	// Beneath the folder only, and no link is followed: what is in it is the
	// containers'.
	root, err := os.OpenRoot(h.path(filepath.Join(Account{Name: acct}.store(), volumesDir)))
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	for _, v := range volumes {
		size, err := sizeOf(ctx, root.FS(), VolumeName(app, v))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[v] = size
	}
	return out, nil
}

// sizeOf adds up the blocks of a folder's files, each once however many
// names it has. Files that go meanwhile are left out.
func sizeOf(ctx context.Context, fsys fs.FS, dir string) (uint64, error) {
	var total uint64
	seen := map[[2]uint64]bool{}
	err := fs.WalkDir(fsys, dir, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if path != dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		fi, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			id := [2]uint64{st.Dev, st.Ino}
			if seen[id] {
				return nil
			}
			seen[id] = true
		}
		total += uint64(st.Blocks) * 512 //nolint:gosec // never negative
		return nil
	})
	return total, err
}
