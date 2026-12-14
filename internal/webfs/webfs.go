// SPDX-License-Identifier: AGPL-3.0-only

// Package webfs opens a hosting account's files for a web server without
// letting the account point the server at anybody else's files.
//
// The web server can read every account's public files, and an account
// controls what is in its own document root. It can put a symbolic link
// there that points into another account's home, swap a harmless file for
// such a link while the server is checking it, or leave a FIFO that blocks
// a read for ever. Docroot resolves each name beneath the document root in
// one openat2 call with RESOLVE_BENEATH, so the kernel refuses any link or
// ".." that leads out of it, whatever the account changes meanwhile.
//
// os.Root would give the same guarantee, but it opens every directory on
// the way for reading, and account homes are 0710: the web server may pass
// through them but not list them. openat2 needs search permission only.
// ADR-0017 and docs/security/threat-note-web-files.md explain the design.
package webfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// ErrNotRegular is returned for names that exist but are neither regular
// files nor directories: FIFOs, sockets and device files.
var ErrNotRegular = errors.New("not a regular file")

// beneath is how names below a document root are resolved: never above
// it, never through /proc's magic links, never into another mount (such as
// a FUSE file system the account mounted itself).
const beneath = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV

// Docroot is a document root, opened beneath an account's home directory.
// It is safe for concurrent use.
type Docroot struct {
	mu   sync.RWMutex
	fd   int // O_PATH descriptor; -1 once closed
	name string
}

// OpenDocroot opens the document root dir, a slash-separated path relative
// to home, such as "public_html". home must be an absolute path with no
// symbolic link in it, and every directory above it must be writable only
// by root: home itself is trusted. Links inside the home may lead to dir,
// as with an atomic deploy's public_html -> releases/42, but never out of
// the home.
//
// The document root is resolved once. If the account later replaces it,
// the Docroot keeps serving the directory it opened; open it again when the
// site's configuration changes.
func OpenDocroot(home, dir string) (*Docroot, error) {
	h, err := openat2(unix.AT_FDCWD, home, unix.O_PATH|unix.O_DIRECTORY,
		unix.RESOLVE_NO_SYMLINKS|unix.RESOLVE_NO_MAGICLINKS)
	if err != nil {
		return nil, fmt.Errorf("open home: %w", err)
	}
	defer func() { _ = unix.Close(h) }()
	fd, err := openat2(h, dir, unix.O_PATH|unix.O_DIRECTORY, beneath)
	if err != nil {
		return nil, fmt.Errorf("open document root: %w", err)
	}
	return &Docroot{fd: fd, name: home + "/" + dir}, nil
}

// Close releases the document root. Opens that are under way finish first.
func (d *Docroot) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fd < 0 {
		return nil
	}
	err := unix.Close(d.fd)
	d.fd = -1
	return err
}

// Open opens name, a slash-separated path relative to the document root,
// for reading. Symbolic links are followed only while they stay beneath the
// document root; anything else fails. Open returns regular files and
// directories, and ErrNotRegular for anything else. It never blocks on a
// FIFO. Errors satisfy errors.Is(err, fs.ErrNotExist) for missing names.
func (d *Docroot) Open(name string) (*os.File, fs.FileInfo, error) {
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		name = "."
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.fd < 0 {
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrClosed}
	}
	// O_NONBLOCK: opening a FIFO for reading otherwise waits for a writer.
	fd, err := openat2(d.fd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOCTTY, beneath)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), d.name+"/"+name)
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		_ = f.Close()
		return nil, nil, &fs.PathError{Op: "open", Path: name, Err: ErrNotRegular}
	}
	return f, fi, nil
}

// openat2 opens path with O_CLOEXEC added to flags. The kernel answers
// EAGAIN when a rename elsewhere races with a RESOLVE_BENEATH lookup; the
// lookup is then tried again a few times.
func openat2(dirfd int, path string, flags uint64, resolve uint64) (int, error) {
	how := &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Resolve: resolve}
	var err error
	for range 16 {
		var fd int
		fd, err = unix.Openat2(dirfd, path, how)
		if err == nil {
			return fd, nil
		}
		if !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EINTR) {
			break
		}
	}
	return -1, &fs.PathError{Op: "openat2", Path: path, Err: err}
}

// CheckHost reports the host settings that account isolation for web
// files depends on, as problems for the node's facts. fsys is the node's
// root filesystem (os.DirFS("/") outside tests).
func CheckHost(fsys fs.FS) []string {
	var problems []string
	b, err := fs.ReadFile(fsys, "proc/sys/fs/protected_hardlinks")
	switch {
	case err != nil:
		problems = append(problems, "cannot read fs.protected_hardlinks")
	case strings.TrimSpace(string(b)) != "1":
		problems = append(problems, "fs.protected_hardlinks is not 1: an account could hard-link another account's files into its own site")
	}
	// With user_allow_other, an account could mount a FUSE file system in
	// its site that the web server reads from, answering with links of its
	// own or never answering at all.
	if b, err := fs.ReadFile(fsys, "etc/fuse.conf"); err == nil {
		for line := range strings.Lines(string(b)) {
			if strings.TrimSpace(line) == "user_allow_other" {
				problems = append(problems, "/etc/fuse.conf sets user_allow_other: accounts could mount file systems that the web server reads")
				break
			}
		}
	}
	return problems
}
