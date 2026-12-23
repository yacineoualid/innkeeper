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
	"time"
)

// Unpack writes the files of a tar archive into a folder. It runs as the
// project, in its cage (ADR-0028, decision 7), so the kernel keeps it to what
// the project may do itself. Links are made as they were, wherever they lead,
// and never written through: a file goes only into a folder that is the
// archive's own. FIFOs, sockets and devices are left out, and so are
// set-user-ID bits. skip are names to leave out: restic makes files of those
// FIFOs and devices that are not in a folder of the archive.
//
// Folders inherit the group and the set-group-ID bit of the one that they are
// in, as those of a site's document root must. The project may not be in that
// group, and changing such a folder's mode would take the bit away. So the
// mode is given when a folder is made, and one that is there is left as it is.
// The caller's umask must be 0.
func Unpack(r io.Reader, dir string, skip ...string) error {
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
		name, mode := path.Clean(h.Name), h.FileInfo().Mode().Perm()
		if !filepath.IsLocal(name) || !made[path.Dir(name)] && name != "." {
			return fmt.Errorf("the archive has %q, which is in none of its folders", h.Name)
		}
		if slices.Contains(skip, name) {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if name != "." {
				err = root.Mkdir(name, mode|0o700)
				if errors.Is(err, fs.ErrExist) {
					if fi, statErr := root.Lstat(name); statErr == nil && fi.IsDir() {
						mode, err = mode|0o700, nil // the agent made it
					}
				}
				made[name] = true
			}
			folders = append(folders, later{name, mode, h.ModTime})
		case tar.TypeReg:
			err = unpackFile(root, name, mode, h.ModTime, a)
		case tar.TypeSymlink:
			err = root.Symlink(h.Linkname, name)
		}
		if err != nil {
			return plain(err)
		}
	}
	// Last, as what is put into a folder changes its time, and may need it to
	// be writable. The deepest first.
	for i := len(folders) - 1; i >= 0; i-- {
		f := folders[i]
		if f.mode&0o700 != 0o700 {
			if err := root.Chmod(f.name, f.mode); err != nil {
				return plain(err)
			}
		}
		_ = root.Chtimes(f.name, f.time, f.time)
	}
	return nil
}

func unpackFile(root *os.Root, name string, mode fs.FileMode, at time.Time, from io.Reader) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	return root.Chtimes(name, at, at)
}

// plain leaves the system call's name out of an error.
func plain(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) {
		return fmt.Errorf("write %s: %w", p.Path, p.Err)
	}
	return err
}
