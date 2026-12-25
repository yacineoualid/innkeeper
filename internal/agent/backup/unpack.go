// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

// Unpacking is how an archive is unpacked.
type Unpacking struct {
	// Skip are names to leave out: restic makes files of those FIFOs and
	// devices that are not in a folder of the archive.
	Skip []string
	// Owners has the files of a container app's volume belong to the same users
	// inside its containers as before, with the bits that change who a program
	// runs as. Without, all of them are the project's.
	Owners *Owners
}

// Owners are the numbers of a project's users on the server that a backup was
// made on. Another one may give it others.
type Owners struct {
	// UID is the project's user and group, who is root in its containers.
	UID uint32
	// IDBase is the first of the numbers that its containers' other users have.
	IDBase uint32
}

// inside returns the number that a user or group of that server has in the
// project's containers. What is nobody's there becomes root's.
func (o Owners) inside(id int) int {
	n := int64(id) - int64(o.IDBase)
	if o.IDBase == 0 || int64(id) == int64(o.UID) || n < 0 || n >= container.IDCount {
		return 0
	}
	return int(n) + 1
}

// String is as ParseOwners reads it.
func (o Owners) String() string { return fmt.Sprintf("%d:%d", o.UID, o.IDBase) }

// ParseOwners reads what String writes.
func ParseOwners(s string) (*Owners, error) {
	uid, base, ok := strings.Cut(s, ":")
	u, err1 := strconv.ParseUint(uid, 10, 32)
	b, err2 := strconv.ParseUint(base, 10, 32)
	if !ok || err1 != nil || err2 != nil {
		return nil, fmt.Errorf("%q is not two numbers", s)
	}
	return &Owners{UID: uint32(u), IDBase: uint32(b)}, nil
}

// Unpack writes the files of a tar archive into a folder. It runs as the
// project, in its cage (ADR-0028, decision 7), so the kernel keeps it to what
// the project may do itself; or, for a volume, as root of the project's
// containers. Links are made as they were, wherever they lead, and never
// written through: a file goes only into a folder that is the archive's own.
// FIFOs, sockets and devices are left out.
//
// Folders inherit the group and the set-group-ID bit of the one that they are
// in, as those of a site's document root must. The project may not be in that
// group, and changing such a folder's mode would take the bit away. So the
// mode is given when a folder is made, and one that is there is left as it is.
// What had the project's own group among them gets it again: its files may be
// closed to the web servers for that reason. The caller's umask must be 0.
func Unpack(r io.Reader, dir string, how Unpacking) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	made := map[string]bool{".": true}
	type later struct {
		name string
		mode fs.FileMode
		time time.Time
		uid  int
		gid  int
	}
	var folders []later
	for a := tar.NewReader(r); ; {
		h, err := a.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read the backup's archive: %w", err)
		}
		name, mode := path.Clean(h.Name), h.FileInfo().Mode()
		if how.Owners == nil {
			mode = mode.Perm()
		} else {
			mode &= fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
		}
		if !filepath.IsLocal(name) || !made[path.Dir(name)] && name != "." {
			return fmt.Errorf("the archive has %q, which is in none of its folders", h.Name)
		}
		if slices.Contains(how.Skip, name) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if name != "." {
				err = root.Mkdir(name, mode.Perm()|0o700)
				if err == nil {
					err = how.keepGroup(root, name, h, mode|0o700)
				}
				if errors.Is(err, fs.ErrExist) {
					if fi, statErr := root.Lstat(name); statErr == nil && fi.IsDir() {
						mode, err = mode|0o700, nil // the agent made it
					}
				}
				made[name] = true
			}
			folders = append(folders, later{name, mode, h.ModTime, h.Uid, h.Gid})
		case tar.TypeReg:
			if err = unpackFile(root, name, mode.Perm(), a); err == nil {
				err = errors.Join(how.own(root, name, h.Uid, h.Gid, &mode), how.keepGroup(root, name, h, mode))
			}
			if err == nil {
				err = root.Chtimes(name, h.ModTime, h.ModTime)
			}
		case tar.TypeSymlink:
			if err = root.Symlink(h.Linkname, name); err == nil {
				err = errors.Join(how.own(root, name, h.Uid, h.Gid, nil), how.keepGroup(root, name, h, mode))
			}
		}
		if err != nil {
			return plain(err)
		}
	}
	// Last, as what is put into a folder changes its time, and may need it to
	// be writable. The deepest first.
	for i := len(folders) - 1; i >= 0; i-- {
		f := folders[i]
		if how.Owners != nil {
			if err := how.own(root, f.name, f.uid, f.gid, &f.mode); err != nil {
				return plain(err)
			}
		} else if f.mode&0o700 != 0o700 {
			if err := root.Chmod(f.name, f.mode); err != nil {
				return plain(err)
			}
		}
		_ = root.Chtimes(f.name, f.time, f.time)
	}
	return nil
}

// own gives a file of a volume the owner that it had, and its mode, which a
// change of the owner may take bits from.
func (how Unpacking) own(root *os.Root, name string, uid, gid int, mode *fs.FileMode) error {
	if how.Owners == nil {
		return nil
	}
	if err := root.Lchown(name, how.Owners.inside(uid), how.Owners.inside(gid)); err != nil || mode == nil {
		return err
	}
	return root.Chmod(name, *mode)
}

// keepGroup gives a file the project's own group if it had that, and the folder
// that it is in handed down another.
func (how Unpacking) keepGroup(root *os.Root, name string, h *tar.Header, mode fs.FileMode) error {
	if how.Owners != nil || h.Gid != h.Uid { // the project's group has its user's number
		return nil
	}
	fi, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Gid) == os.Getegid() {
		return nil
	}
	if err := root.Lchown(name, -1, os.Getegid()); err != nil || h.Typeflag == tar.TypeSymlink {
		return err
	}
	return root.Chmod(name, mode.Perm()) // a folder no longer hands a group down
}

func unpackFile(root *os.Root, name string, mode fs.FileMode, from io.Reader) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// plain leaves the system call's name out of an error.
func plain(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return fmt.Errorf("write %s: %w", p.Path, p.Err)
	}
	return err
}
