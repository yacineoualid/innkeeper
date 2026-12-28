// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// foreignFlag comes before the folder that UnpackForeign unpacks into.
const foreignFlag = "--foreign"

// UnpackForeignCommand is the agent's command for UnpackForeign. It writes the
// Unpacked as JSON.
func UnpackForeignCommand(dir string) []string {
	return []string{"/usr/bin/innkeeperd", "backup", "unpack", foreignFlag, dir}
}

// Unpacked is what came of a home from another server.
type Unpacked struct {
	Files   uint64 `json:"files"`
	Folders uint64 `json:"folders"`
	Links   uint64 `json:"links"`
	Bytes   uint64 `json:"bytes"`
	// Failed counts what could not be written, and Errors has the first of them.
	Failed uint64        `json:"failed,omitempty"`
	Errors []UnpackError `json:"errors,omitempty"`
}

// UnpackError is a file that could not be written.
type UnpackError struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

const maxUnpackErrors = 20

func (u *Unpacked) fail(name string, err error) {
	u.Failed++
	if len(u.Errors) < maxUnpackErrors {
		var p *fs.PathError
		var l *os.LinkError
		switch {
		case errors.As(err, &p):
			err = p.Err
		case errors.As(err, &l):
			err = l.Err
		}
		u.Errors = append(u.Errors, UnpackError{Name: strings.ToValidUTF8(name, "?"), Why: err.Error()})
	}
}

// stops reports whether nothing can be written any longer.
func stops(err error) bool {
	for _, e := range []error{syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EIO, errArchive} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

var errArchive = errors.New("the archive cannot be read")

// UnpackForeign writes the files of a home from another server into a folder
// (ADR-0060). It runs as the project in its cage, as Unpack does. All files are
// the project's. What cannot be written, such as a name that is too long, does
// not stop the rest. A file that the archive has twice is as the second one has
// it. Hard links lead to files that are written already. FIFOs, sockets and
// devices are left out. The caller's umask must be 0.
func UnpackForeign(r io.Reader, dir string) (Unpacked, error) {
	var out Unpacked
	root, err := os.OpenRoot(dir)
	if err != nil {
		return out, err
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
			return out, fmt.Errorf("%w: %w", errArchive, err)
		}
		name, mode := path.Clean(h.Name), h.FileInfo().Mode().Perm()
		if !filepath.IsLocal(name) {
			return out, fmt.Errorf("%w: it has %q", errArchive, h.Name)
		}
		if name == "." {
			continue
		}
		if parent := path.Dir(name); !made[parent] {
			// Some archives do not have each folder.
			if err := root.MkdirAll(parent, 0o755); stops(err) {
				return out, err
			}
			made[parent] = true
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.Mkdir(name, mode|0o700)
			if errors.Is(err, fs.ErrExist) {
				if fi, statErr := root.Lstat(name); statErr == nil && fi.IsDir() {
					err = root.Chmod(name, mode|0o700)
				}
			}
			if err == nil {
				made[name] = true
				out.Folders++
				folders = append(folders, later{name, mode, h.ModTime})
			}
		case tar.TypeReg:
			err = again(root, name, func() error { return writeForeign(root, name, mode, a) })
			if err == nil {
				out.Files++
				out.Bytes += uint64(h.Size) //nolint:gosec // never negative in what tar reads
				_ = root.Chtimes(name, h.ModTime, h.ModTime)
			}
		case tar.TypeLink:
			to := path.Clean(h.Linkname)
			if !filepath.IsLocal(to) {
				return out, fmt.Errorf("%w: it has a link to %q", errArchive, h.Linkname)
			}
			if err = again(root, name, func() error { return root.Link(to, name) }); err == nil {
				out.Files++
			} else if errors.Is(err, fs.ErrNotExist) {
				err = errors.New("the file that it is another name of did not come along")
			}
		case tar.TypeSymlink:
			if err = again(root, name, func() error { return root.Symlink(h.Linkname, name) }); err == nil {
				out.Links++
			}
		}
		if stops(err) {
			return out, plain(err)
		}
		if err != nil {
			out.fail(name, err)
		}
	}
	for i := len(folders) - 1; i >= 0; i-- {
		f := folders[i]
		if f.mode&0o700 != 0o700 {
			_ = root.Chmod(f.name, f.mode)
		}
		_ = root.Chtimes(f.name, f.time, f.time)
	}
	return out, nil
}

// again does what makes a file, and once more without the file that has its name
// already.
func again(root *os.Root, name string, do func() error) error {
	err := do()
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if fi, statErr := root.Lstat(name); statErr != nil || fi.IsDir() {
		return err
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	return do()
}

func writeForeign(root *os.Root, name string, mode fs.FileMode, from io.Reader) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	in := &source{r: from}
	_, err = io.Copy(f, in)
	err = errors.Join(err, f.Close())
	if in.err != nil {
		return fmt.Errorf("%w: %w", errArchive, in.err)
	}
	return err
}

// source remembers that reading failed, which writing did not.
type source struct {
	r   io.Reader
	err error
}

func (s *source) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

// unpackForeign is the command.
func unpackForeign(in io.Reader, out io.Writer, dir string) error {
	u, err := UnpackForeign(in, dir)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(u); err != nil {
		return fmt.Errorf("say what came of %s files: %w", strconv.FormatUint(u.Files, 10), err)
	}
	return nil
}
