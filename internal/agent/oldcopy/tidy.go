// SPDX-License-Identifier: AGPL-3.0-only

package oldcopy

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/landing"
	"github.com/yacineoualid/innkeeper/internal/migrate/mysqlpass"
)

// Tidied is what a home has once it was tidied.
type Tidied struct {
	Files   uint64 `json:"files"`
	Folders uint64 `json:"folders"`
	Links   uint64 `json:"links"`
	Bytes   uint64 `json:"bytes"`
	// Rewritten counts the .htaccess files that named the home's old place.
	Rewritten int `json:"rewritten"`
}

const (
	maxRead = 1 << 20
	// resultName is what the Tidied is called in what tidy writes, and settingsDir where
	// files with settings are. No file of the home can be called so there.
	resultName  = "result"
	settingsDir = "settings/"
	// maxSettings is how many of them there may be.
	maxSettings = 5000
)

// tidy is the command. It writes a tar archive with the files that may have a site's
// settings and name one of users, for the agent to look for passwords in, and behind them
// the Tidied.
func tidy(out io.Writer, from, here string, users []string) error {
	return tidyIn(out, here, from, here, users)
}

// tidyIn is tidy with the home in another folder, which a test needs.
func tidyIn(out io.Writer, dir, from, here string, users []string) error {
	w := tar.NewWriter(out)
	write := func(name string, content []byte) error {
		if err := w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: int64(len(content)), Mode: 0o600}); err != nil {
			return err
		}
		_, err := w.Write(content)
		return err
	}
	var settings func(name string, content []byte) error
	if n := 0; len(users) > 0 {
		settings = func(name string, content []byte) error {
			if n > maxSettings || !slices.ContainsFunc(users, func(u string) bool { return bytes.Contains(content, []byte(u)) }) {
				return nil
			}
			n++
			return write(settingsDir+name, content)
		}
	}
	t, err := Tidy(dir, from, here, settings)
	if err != nil {
		return err
	}
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return errors.Join(write(resultName, b), w.Close())
}

// Tidy looks through a home that rsync has filled. Whatever Apache reads there that names
// the home's old place names the new one after it: .htaccess files, and links. settings is
// told of files that may have a site's settings, unless it is nil. It runs as the project,
// in its cage.
func Tidy(dir, from, here string, settings func(name string, content []byte) error) (Tidied, error) {
	var t Tidied
	root, err := os.OpenRoot(dir)
	if err != nil {
		return t, err
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if name == "." {
			return err
		}
		if landing.Reason(name) != "" || d.Name() == partial {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if err != nil {
			return nil //nolint:nilerr // somebody has just removed it, or closed it
		}
		switch d.Type() {
		case fs.ModeDir:
			t.Folders++
		case fs.ModeSymlink:
			t.Links++
			to, err := root.Readlink(name)
			if err != nil {
				return nil //nolint:nilerr // as above
			}
			if now := landing.Target(to, from, here); now != to {
				if err := relink(root, name, now); err != nil {
					return err
				}
			}
		case 0:
			fi, err := d.Info()
			if err != nil {
				return nil //nolint:nilerr // as above
			}
			t.Files++
			t.Bytes += uint64(max(fi.Size(), 0)) //nolint:gosec // not negative
			access := d.Name() == ".htaccess" && from != here
			if !access && (settings == nil || !mysqlpass.Settings(name)) || fi.Size() > maxRead {
				return nil
			}
			content, err := read(root, name)
			if err != nil {
				return nil //nolint:nilerr // as above
			}
			if !access {
				return settings(name, content)
			}
			if with := landing.Repath(content, from, here); !bytes.Equal(with, content) {
				if err := replace(root, name, with, fi); err != nil {
					return err
				}
				t.Rewritten++
			}
		}
		return nil
	})
	return t, err
}

// Renaming says which names change in which files, by their paths from the home.
type Renaming struct {
	Names map[string]string `json:"names"`
	Files [][]byte          `json:"files"`
}

// Rename changes names in files with a site's settings. It runs as the project, in its cage.
func Rename(dir string, r Renaming) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	for _, f := range r.Files {
		name := string(f)
		fi, err := root.Lstat(name)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxRead {
			continue // it is another file by now
		}
		content, err := read(root, name)
		if err != nil {
			continue
		}
		if with, found := landing.Rename(content, r.Names); len(found) > 0 {
			if err := replace(root, name, with, fi); err != nil {
				return err
			}
		}
	}
	return nil
}

func read(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxRead+1))
}

func beside(name string) string { return path.Join(path.Dir(name), ".innkeeper-next") }

func relink(root *os.Root, name, to string) error {
	next := beside(name)
	_ = root.Remove(next)
	if err := root.Symlink(to, next); err != nil {
		return fmt.Errorf("%s: %w", strings.ToValidUTF8(name, "?"), err)
	}
	return root.Rename(next, name)
}

// replace writes a file anew, with the time and the rights that it had: rsync looks at
// them the next time.
func replace(root *os.Root, name string, content []byte, was fs.FileInfo) error {
	next := beside(name)
	_ = root.Remove(next)
	f, err := root.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, was.Mode().Perm()|0o600)
	if err != nil {
		return fmt.Errorf("%s: %w", strings.ToValidUTF8(name, "?"), err)
	}
	_, err = f.Write(content)
	if err := errors.Join(err, f.Close(), root.Chtimes(next, time.Time{}, was.ModTime())); err != nil {
		_ = root.Remove(next)
		return err
	}
	return root.Rename(next, name)
}

// ReadTidied reads what the command writes.
func ReadTidied(in io.Reader, settings func(name string, content []byte)) (Tidied, error) {
	var t Tidied
	for r := tar.NewReader(in); ; {
		h, err := r.Next()
		if err != nil {
			return t, fmt.Errorf("what came of the files cannot be read: %w", errors.Join(err, io.ErrUnexpectedEOF))
		}
		if h.Size > maxRead+1 {
			return t, errors.New("what came of the files cannot be read")
		}
		content, err := io.ReadAll(r)
		if err != nil {
			return t, err
		}
		if h.Name == resultName {
			return t, json.Unmarshal(content, &t)
		}
		if name, ok := strings.CutPrefix(h.Name, settingsDir); ok {
			settings(name, content)
		}
	}
}
