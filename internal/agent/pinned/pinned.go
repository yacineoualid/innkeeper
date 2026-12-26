// SPDX-License-Identifier: AGPL-3.0-only

// Package pinned puts programs in place that Innkeeper gets from their makers itself:
// each at one release, which it knows by its SHA-256 sum (ADR-0023, ADR-0039).
package pinned

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// maxDownload bounds a download, and each file in one.
const maxDownload = 64 << 20

// Release is a pinned download.
type Release struct{ Version, URL, Sum string }

// Or returns the release, or another one if it is none.
func (r Release) Or(def Release) Release {
	if r.URL == "" {
		return def
	}
	return r
}

// id is what a folder's marker says about the release in it.
func (r Release) id() string { return r.Version + " " + r.Sum + "\n" }

// Marker is the file in a program's folder that says which release it holds.
const Marker = ".innkeeper-release"

// Files are a server's.
type Files struct {
	// Root is where the file system starts: "/" on a server, a temporary directory in
	// tests.
	Root string
	// Fetch gets a URL; nil means net/http.
	Fetch func(ctx context.Context, url string) (io.ReadCloser, error)
}

// Path is where a file of the server's is.
func (f Files) Path(p string) string { return filepath.Join(f.Root, p) }

// Download gets a release and checks its sum.
func (f Files) Download(ctx context.Context, r Release) ([]byte, error) {
	fetch := f.Fetch
	if fetch == nil {
		fetch = httpFetch
	}
	from, err := fetch(ctx, r.URL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = from.Close() }()
	body, err := io.ReadAll(io.LimitReader(from, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", r.URL, err)
	}
	if len(body) > maxDownload {
		return nil, fmt.Errorf("%s is larger than %d MiB", r.URL, maxDownload>>20)
	}
	got := sha256.Sum256(body)
	if hex.EncodeToString(got[:]) != r.Sum {
		return nil, fmt.Errorf("%s does not have its pinned SHA-256 sum: refused", r.URL)
	}
	return body, nil
}

func httpFetch(ctx context.Context, url string) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // a pinned URL
	if err != nil {
		cancel()
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	return cancelOnClose{resp.Body, cancel}, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}

// Unpack puts a release's tarball in a folder, in place of any other release that is
// there. skip leaves files out, by their names below the archive's top folder.
func (f Files) Unpack(ctx context.Context, r Release, dir string, skip func(name string) bool) error {
	if f.Has(dir+"/"+Marker, r.id()) {
		return nil
	}
	body, err := f.Download(ctx, r)
	if err != nil {
		return err
	}
	return f.replace(dir, func(tmp string) error {
		if err := untar(body, f.Path(tmp), skip); err != nil {
			return err
		}
		return sysfile.Write(f.Path(tmp+"/"+Marker), []byte(r.id()), 0o644)
	})
}

// Single puts a release that is one file in a folder.
func (f Files) Single(ctx context.Context, r Release, dir, name string) error {
	if f.Has(dir+"/"+Marker, r.id()) {
		return nil
	}
	body, err := f.Download(ctx, r)
	if err != nil {
		return err
	}
	if err := f.Write(dir+"/"+name, body, 0o644, 0, 0); err != nil {
		return err
	}
	return f.Write(dir+"/"+Marker, []byte(r.id()), 0o644, 0, 0)
}

// untar unpacks a tarball into dir: its top directory dropped, regular files and
// directories only, and nothing outside dir.
func untar(body []byte, dir string, skip func(name string) bool) error {
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("the archive names %q, outside its directory", h.Name)
		}
		_, rest, ok := strings.Cut(name, "/")
		if !ok || rest == "" || skip != nil && skip(rest) {
			continue // the top directory, or what nobody needs
		}
		target := filepath.Join(dir, filepath.FromSlash(rest))
		if rel, err := filepath.Rel(dir, target); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return fmt.Errorf("the archive names %q, outside its directory", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeDir:
			if err := sysfile.MkdirAll(target); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := sysfile.MkdirAll(filepath.Dir(target)); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // a path checked above
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, io.LimitReader(tr, maxDownload)); err != nil { //nolint:gosec // bounded
				_ = f.Close()
				return err
			}
			// The program's own user reads it, whatever the agent's umask.
			err = f.Chmod(0o644)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("the archive holds %q, which is neither a file nor a directory", h.Name)
		}
	}
}

// replace fills a new directory, then puts it in the old one's place.
func (f Files) replace(dir string, fill func(tmp string) error) error {
	tmp, old := dir+".new", dir+".old"
	for _, d := range []string{tmp, old} {
		if err := os.RemoveAll(f.Path(d)); err != nil {
			return err
		}
	}
	if err := sysfile.MkdirAll(f.Path(tmp)); err != nil {
		return err
	}
	if err := fill(tmp); err != nil {
		_ = os.RemoveAll(f.Path(tmp))
		return err
	}
	if err := os.Rename(f.Path(dir), f.Path(old)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(f.Path(tmp), f.Path(dir)); err != nil {
		return err
	}
	return os.RemoveAll(f.Path(old))
}

// Secret returns a stored random secret, made on first use, as 64 hex digits.
func (f Files) Secret(p string) (string, error) {
	if b, err := os.ReadFile(f.Path(p)); err == nil && len(bytes.TrimSpace(b)) == 64 {
		return string(bytes.TrimSpace(b)), nil
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	s := hex.EncodeToString(raw)
	if err := os.MkdirAll(filepath.Dir(f.Path(p)), 0o700); err != nil {
		return "", err
	}
	return s, os.WriteFile(f.Path(p), []byte(s+"\n"), 0o600)
}

// Has reports whether a file holds exactly body.
func (f Files) Has(p, body string) bool {
	b, err := os.ReadFile(f.Path(p))
	return err == nil && string(b) == body
}

// Write writes a file, if its content, mode or owner differ, through a temporary file and
// a rename.
func (f Files) Write(p string, body []byte, mode fs.FileMode, uid, gid int) error {
	full := f.Path(p)
	if old, err := os.ReadFile(full); err == nil && bytes.Equal(old, body) { //nolint:gosec // a path of the agent's
		if fi, err := os.Stat(full); err == nil && fi.Mode().Perm() == mode {
			return chown(full, uid, gid)
		}
	}
	if err := sysfile.MkdirAll(filepath.Dir(full)); err != nil {
		return err
	}
	tmp := full + ".innkeeper-new"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	if err := chown(tmp, uid, gid); err != nil {
		return err
	}
	return os.Rename(tmp, full)
}

// MakeDir makes a folder in one of root's, or takes the one there without following a
// link, then sets its mode and, as root, its owner.
func MakeDir(p string, mode fs.FileMode, uid, gid int) error {
	if err := os.Mkdir(p, mode); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	fd, err := unix.Open(p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("%s is not a folder: %w", p, err)
	}
	f := os.NewFile(uintptr(fd), p)
	defer func() { _ = f.Close() }()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return nil
	}
	return f.Chown(uid, gid)
}

// chown changes an owner, but only as root: tests run as themselves.
func chown(p string, uid, gid int) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(p, uid, gid)
}
