// SPDX-License-Identifier: AGPL-3.0-only

package measure

import (
	"os"

	"golang.org/x/sys/unix"
)

// New returns a meter for this server.
func New() *Meter { return &Meter{Root: os.DirFS("/"), Space: space} }

func space(path string) (Disk, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Disk{}, err
	}
	block := uint64(st.Bsize) //nolint:gosec // a size
	// What the file system keeps for root is neither free nor used: without
	// it, the shares are the ones that df shows.
	size := (st.Blocks - st.Bfree + st.Bavail) * block
	return Disk{Size: size, Used: (st.Blocks - st.Bfree) * block, Files: st.Files, FilesUsed: st.Files - st.Ffree}, nil
}
