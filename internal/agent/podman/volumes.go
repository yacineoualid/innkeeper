// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// volumesDir is where Podman keeps an account's volumes, in its storage.
const volumesDir = ".local/share/containers/storage/volumes"

// VolumeData is the folder in a volume's that its containers see.
const VolumeData = "_data"

// VolumeFolder returns where Podman keeps an app's volume: the account's
// storage, which belongs to the account, and the path from there.
func (h *Host) VolumeFolder(acct, app, volume string) (storage, folder string) {
	return h.path(Account{Name: acct}.store()), filepath.Join(volumesDir, VolumeName(app, volume))
}

// EnsureVolume makes an app's volume if there is none yet, as the app's start
// would.
func (h *Host) EnsureVolume(ctx context.Context, r Runner, a Account, app, volume string) error {
	storage, folder := h.VolumeFolder(a.Name, app, volume)
	if fi, err := os.Lstat(filepath.Join(storage, folder, VolumeData)); err == nil && fi.IsDir() {
		return nil
	}
	if !h.Installed(a) {
		return errors.New("the server is still putting the project's containers in place: try again in a while")
	}
	_, err := r.Podman(ctx, a, "volume", "create", "--ignore", VolumeName(app, volume))
	return err
}

// Label gives a new folder in a volume's the label that containers' files have
// with SELinux. What is made in it gets the same.
func (h *Host) Label(ctx context.Context, folder string) error {
	if !h.SELinux {
		return nil
	}
	return h.Install.Run(ctx, nil, "restorecon", folder)
}

// IDBase returns the first of the numbers that the other users in an account's
// containers have: also of one whose apps are gone, while their volumes are
// not. It is 0 if the account never had a container.
func (h *Host) IDBase(acct string) uint32 {
	b, err := os.ReadFile(h.path(Account{Name: acct}.config("subid")))
	if err != nil {
		return 0
	}
	f := strings.Split(strings.TrimSpace(string(b)), ":")
	if len(f) != 3 || f[0] != acct {
		return 0
	}
	base, err := strconv.ParseUint(f[1], 10, 32)
	if err != nil {
		return 0
	}
	return uint32(base)
}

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
