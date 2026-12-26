// SPDX-License-Identifier: AGPL-3.0-only

package scan

import (
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// Home is a project's home that somebody may change while it is read: no link leads out of
// it or anywhere in it, and nothing waits for the other end of a pipe.
type Home struct{ root *os.Root }

// OpenHome opens a home.
func OpenHome(dir string) (*Home, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Home{root: r}, nil
}

// Close closes it.
func (h *Home) Close() error { return h.root.Close() }

// Open implements fs.FS.
func (h *Home) Open(name string) (fs.File, error) {
	return h.root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
}

// ReadDir implements fs.ReadDirFS.
func (h *Home) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(h.root.FS(), name) }
