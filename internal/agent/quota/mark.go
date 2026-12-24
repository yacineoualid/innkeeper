// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// deepest is how many folders may be in each other: one is open for each.
const deepest = 4096

// markTree has a folder and all that is in it count for a project. New files
// inherit the mark from their folder, so it does this once. It follows no
// links, and leaves other file systems alone. Links, sockets and pipes stay
// without a mark, as the kernel has no way to give them one; they take no
// space.
//
// A project may change its files meanwhile. A folder gets its mark before it is
// read, so whatever is made in it later has the mark; and the kernel lets
// nothing move from a folder without it into one that has it.
func markTree(ctx context.Context, dir string, id uint32) error {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", dir, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return fmt.Errorf("read %s: %w", dir, err)
	}
	m := marker{id: id, device: st.Dev}
	if err := m.folder(ctx, fd, dir, 1); err != nil {
		return err
	}
	if m.failed > 1 {
		return fmt.Errorf("%w (and %d more)", m.first, m.failed-1)
	}
	return m.first
}

type marker struct {
	id     uint32
	device uint64
	// first is what was wrong with the first file that did not get the mark.
	first  error
	failed int
}

func (m *marker) wrong(err error) {
	if m.failed++; m.first == nil {
		m.first = err
	}
}

// folder marks an open folder, which it closes, and what is in it. It returns
// an error only when it is to stop.
func (m *marker) folder(ctx context.Context, fd int, name string, depth int) error {
	f := os.NewFile(uintptr(fd), name) //nolint:gosec // a descriptor
	defer func() { _ = f.Close() }()
	if err := kernelMark(fd, true, m.id); err != nil {
		m.wrong(fmt.Errorf("mark %s: %w", name, err))
		return nil
	}
	for {
		names, err := f.Readdirnames(1024)
		for _, n := range names {
			if err := m.entry(ctx, fd, name, n, depth); err != nil {
				return err
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				m.wrong(fmt.Errorf("read %s: %w", name, err))
			}
			return nil
		}
	}
}

func (m *marker) entry(ctx context.Context, dir int, parent, name string, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		m.gone(parent, name, err)
		return nil
	}
	kind := st.Mode & unix.S_IFMT
	if st.Dev != m.device || kind != unix.S_IFDIR && kind != unix.S_IFREG {
		return nil
	}
	// Without waiting, should it be a pipe by now.
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		m.gone(parent, name, err)
		return nil
	}
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		m.wrong(fmt.Errorf("read %s: %w", path.Join(parent, name), err))
		return nil
	}
	if st.Dev == m.device && st.Mode&unix.S_IFMT == unix.S_IFDIR {
		if depth == deepest {
			_ = unix.Close(fd)
			m.wrong(fmt.Errorf("%s has more than %d folders in each other", parent[:min(len(parent), 200)], deepest))
			return nil
		}
		return m.folder(ctx, fd, path.Join(parent, name), depth+1)
	}
	if st.Dev == m.device && st.Mode&unix.S_IFMT == unix.S_IFREG {
		if err := kernelMark(fd, false, m.id); err != nil {
			m.wrong(fmt.Errorf("mark %s: %w", path.Join(parent, name), err))
		}
	}
	_ = unix.Close(fd)
	return nil
}

// gone notes a file that could not be opened, unless the project took it away
// or put something else in its place meanwhile.
func (m *marker) gone(parent, name string, err error) {
	for _, fine := range []error{unix.ENOENT, unix.ELOOP, unix.ENXIO, unix.ENOTDIR} {
		if errors.Is(err, fine) {
			return
		}
	}
	m.wrong(fmt.Errorf("open %s: %w", path.Join(parent, name), err))
}
