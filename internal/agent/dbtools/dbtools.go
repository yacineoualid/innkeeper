// SPDX-License-Identifier: AGPL-3.0-only

// Package dbtools installs the database tools on a server (ADR-0023,
// decision 7): phpMyAdmin for MariaDB and Adminer for PostgreSQL, at
// releases pinned here with their SHA-256 sums, and the pages that sign in
// with Innkeeper's one-time tickets. The web stack serves them, as their
// own system user, on a host name of their own.
package dbtools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// The pinned releases. phpMyAdmin's sum is the one its project publishes,
// and its signature was checked against its release key (3D06 A59E CE73
// 0EB7 1B51 1C17 CE75 2F17 8259 BD92) when it was pinned; Adminer
// publishes no sums, so its is the sum of its release file when it was
// pinned, on 2026-12-19.
const (
	PhpMyAdminVersion = "5.2.3"
	phpMyAdminURL     = "https://files.phpmyadmin.net/phpMyAdmin/5.2.3/phpMyAdmin-5.2.3-english.tar.gz"
	phpMyAdminSHA256  = "03de2640bb25c9a6f96bc94eae316080b5fd5bd58d769e1318ba9dd94c83364c"

	AdminerVersion = "6.3.3"
	adminerURL     = "https://github.com/vrana/adminer/releases/download/v6.3.3/adminer-6.3.3-en.php"
	adminerSHA256  = "4f78acf285b3cdac5a9b74ec695790f9cf116223858c39a7aabc0745cbd1f71d"
)

// Where the tools live.
const (
	// Dir holds the tools, read-only to everyone but root.
	Dir = "/usr/share/innkeeper/dbtools"
	// DataDir is root's. It holds phpMyAdmin's secret, and the tools'
	// sessions and temporary files in folders of the tools' user.
	DataDir = "/var/lib/innkeeper/dbtools"
	// RunDir is root's, on tmpfs. It holds TicketDir.
	RunDir = "/run/innkeeper/dbtools"
	// TicketDir is the tools' user's: the agent writes the tickets there,
	// and the tools take them.
	TicketDir = RunDir + "/tickets"
	// User runs the tools; the agent's package makes it.
	User = "innkeeper-dbtools"
)

// release is a pinned download.
type release struct{ version, url, sum string }

func (r release) or(def release) release {
	if r.url == "" {
		return def
	}
	return r
}

var (
	pinnedPhpMyAdmin = release{PhpMyAdminVersion, phpMyAdminURL, phpMyAdminSHA256}
	pinnedAdminer    = release{AdminerVersion, adminerURL, adminerSHA256}
)

// maxDownload bounds a download.
const maxDownload = 64 << 20

//go:embed files/*
var files embed.FS

// Installer puts the tools in place.
type Installer struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	// Fetch gets a URL; nil means net/http.
	Fetch func(ctx context.Context, url string) (io.ReadCloser, error)
	// Owner is the tools' user; nil looks it up.
	Owner func() (uid, gid int, ok bool)
	// pma and adm are the releases; zero means the pinned ones. Tests set
	// them.
	pma, adm release

	mu    sync.Mutex
	ready bool
}

// New returns the Installer for a real server.
func New() *Installer { return &Installer{Root: "/"} }

// Ensure makes sure both tools, the sign-on pages and the tools'
// directories are in place. After it succeeded once in this process, it
// does nothing.
func (i *Installer) Ensure(ctx context.Context) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.ready {
		return nil
	}
	owner := i.Owner
	if owner == nil {
		owner = LookupUser
	}
	uid, gid, ok := owner()
	if !ok {
		return ErrNoUser
	}
	if err := MakeDirs(i.Root, uid, gid); err != nil {
		return err
	}
	if err := i.phpMyAdmin(ctx, gid); err != nil {
		return fmt.Errorf("phpMyAdmin: %w", err)
	}
	if err := i.adminer(ctx); err != nil {
		return fmt.Errorf("adminer: %w", err)
	}
	for src, dst := range map[string]string{"ticket.php": Dir + "/ticket.php", "index.html": Dir + "/root/index.html"} {
		if err := i.copyFile(src, dst); err != nil {
			return err
		}
	}
	i.ready = true
	return nil
}

// ErrNoUser means that the tools' user is missing.
var ErrNoUser = errors.New("the " + User + " user is missing: install the innkeeper-agent package again")

// LookupUser returns the tools' user's IDs, if it exists.
func LookupUser() (uid, gid int, ok bool) {
	u, err := user.Lookup(User)
	if err != nil {
		return 0, 0, false
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	return uid, gid, err1 == nil && err2 == nil
}

// marker records which release a tool's directory holds.
const marker = ".innkeeper-release"

// phpMyAdmin unpacks the pinned release, without its setup pages, when the
// directory holds another, then writes Innkeeper's files into it.
func (i *Installer) phpMyAdmin(ctx context.Context, gid int) error {
	dir := Dir + "/phpmyadmin"
	r := i.pma.or(pinnedPhpMyAdmin)
	release := r.version + " " + r.sum + "\n"
	if !i.has(dir+"/"+marker, release) {
		body, err := i.download(ctx, r.url, r.sum)
		if err != nil {
			return err
		}
		if err := i.replaceDir(dir, func(tmp string) error {
			if err := untar(body, i.path(tmp)); err != nil {
				return err
			}
			return os.WriteFile(i.path(tmp+"/"+marker), []byte(release), 0o644) //nolint:gosec // world-readable, as the rest of the tool
		}); err != nil {
			return err
		}
	}
	if err := i.copyFile("phpmyadmin-signon.php", dir+"/signon.php"); err != nil {
		return err
	}
	if err := i.copyFile("signon.js", dir+"/innkeeper-signon.js"); err != nil {
		return err
	}
	// The secret phpMyAdmin encrypts its cookies with stays from one install
	// to the next, so a new configuration does not sign everyone out. It is
	// root's, in root's folder.
	secret, err := i.secret(DataDir + "/phpmyadmin-secret")
	if err != nil {
		return err
	}
	tmpl, err := files.ReadFile("files/phpmyadmin-config.inc.php")
	if err != nil {
		return err
	}
	conf := strings.Replace(string(tmpl), "@SECRET@", secret, 1)
	// The configuration holds the secret: readable by the tools' user only.
	return i.writeOwned(dir+"/config.inc.php", []byte(conf), 0o640, 0, gid)
}

// adminer writes the pinned release, the wrapper that limits it to the
// sites' PostgreSQL cluster, and its sign-on page.
func (i *Installer) adminer(ctx context.Context) error {
	dir := Dir + "/adminer"
	r := i.adm.or(pinnedAdminer)
	release := r.version + " " + r.sum + "\n"
	if !i.has(dir+"/"+marker, release) {
		body, err := i.download(ctx, r.url, r.sum)
		if err != nil {
			return err
		}
		if err := i.writeOwned(dir+"/adminer.php", body, 0o644, 0, 0); err != nil {
			return err
		}
		if err := i.writeOwned(dir+"/"+marker, []byte(release), 0o644, 0, 0); err != nil {
			return err
		}
	}
	for src, dst := range map[string]string{
		"adminer-index.php": "index.php", "adminer-innkeeper.php": "innkeeper.php",
		"adminer-signon.php": "signon.php", "signon.js": "innkeeper-signon.js",
	} {
		if err := i.copyFile(src, dir+"/"+dst); err != nil {
			return err
		}
	}
	return nil
}

// download gets a release and checks its pinned sum.
func (i *Installer) download(ctx context.Context, url, sum string) ([]byte, error) {
	fetch := i.Fetch
	if fetch == nil {
		fetch = httpFetch
	}
	r, err := fetch(ctx, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	body, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if len(body) > maxDownload {
		return nil, fmt.Errorf("%s is larger than %d MiB", url, maxDownload>>20)
	}
	got := sha256.Sum256(body)
	if hex.EncodeToString(got[:]) != sum {
		return nil, fmt.Errorf("%s does not have its pinned SHA-256 sum: refused", url)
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
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // a pinned URL of this package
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

// untar unpacks phpMyAdmin's tarball into dir: its top directory dropped,
// regular files and directories only, nothing outside dir, and without its
// setup pages, which could change its configuration.
func untar(body []byte, dir string) error {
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
		if !ok || rest == "" {
			continue // the top directory
		}
		if rest == "setup" || strings.HasPrefix(rest, "setup/") {
			continue
		}
		target := filepath.Join(dir, filepath.FromSlash(rest))
		if rel, err := filepath.Rel(dir, target); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return fmt.Errorf("the archive names %q, outside its directory", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil { //nolint:gosec // the tool's files are world-readable
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // as above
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
			if err := f.Close(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the archive holds %q, which is neither a file nor a directory", h.Name)
		}
	}
}

// replaceDir fills a new directory, then puts it in the old one's place.
func (i *Installer) replaceDir(dir string, fill func(tmp string) error) error {
	tmp, old := dir+".new", dir+".old"
	for _, d := range []string{tmp, old} {
		if err := os.RemoveAll(i.path(d)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(i.path(tmp), 0o755); err != nil { //nolint:gosec // the tool's files are world-readable
		return err
	}
	if err := fill(tmp); err != nil {
		_ = os.RemoveAll(i.path(tmp))
		return err
	}
	if err := os.Rename(i.path(dir), i.path(old)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(i.path(tmp), i.path(dir)); err != nil {
		return err
	}
	return os.RemoveAll(i.path(old))
}

// secret returns a stored random secret, made on first use, as 64 hex
// digits.
func (i *Installer) secret(p string) (string, error) {
	if b, err := os.ReadFile(i.path(p)); err == nil && len(bytes.TrimSpace(b)) == 64 { //nolint:gosec // a path of this package
		return string(bytes.TrimSpace(b)), nil
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails (crypto/rand)
	s := hex.EncodeToString(raw)
	if err := os.MkdirAll(filepath.Dir(i.path(p)), 0o700); err != nil {
		return "", err
	}
	return s, os.WriteFile(i.path(p), []byte(s+"\n"), 0o600)
}

// has reports whether a file holds exactly body.
func (i *Installer) has(p, body string) bool {
	b, err := os.ReadFile(i.path(p)) //nolint:gosec // a path of this package
	return err == nil && string(b) == body
}

// copyFile writes one of the embedded files, world-readable and root's.
func (i *Installer) copyFile(name, dst string) error {
	b, err := files.ReadFile("files/" + name)
	if err != nil {
		return err
	}
	return i.writeOwned(dst, b, 0o644, 0, 0)
}

// writeOwned writes a file, if its content, mode or owner differ, through
// a temporary file and a rename.
func (i *Installer) writeOwned(p string, body []byte, mode fs.FileMode, uid, gid int) error {
	full := i.path(p)
	if old, err := os.ReadFile(full); err == nil && bytes.Equal(old, body) { //nolint:gosec // a path of this package
		if fi, err := os.Stat(full); err == nil && fi.Mode().Perm() == mode {
			return i.chown(full, uid, gid)
		}
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // the tools' directories are world-readable
		return err
	}
	tmp := full + ".innkeeper-new"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	if err := i.chown(tmp, uid, gid); err != nil {
		return err
	}
	return os.Rename(tmp, full)
}

// MakeDirs makes the tools' folders under root ("/" on a server): DataDir
// and RunDir are root's, and the folders in them that the tools write to
// are the tools' user's (uid and gid). The parent of every folder it
// changes is root's, and it follows no link, so the tools' user cannot
// make root change another file.
func MakeDirs(root string, uid, gid int) error {
	for _, d := range []struct {
		path  string
		mode  fs.FileMode
		tools bool
	}{
		{DataDir, 0o711, false},
		{DataDir + "/sessions", 0o700, true},
		{DataDir + "/tmp", 0o700, true},
		{RunDir, 0o711, false},
		{TicketDir, 0o700, true},
	} {
		full := filepath.Join(root, d.path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil { //nolint:gosec // root's folders, such as /var/lib/innkeeper
			return err
		}
		u, g := 0, 0
		if d.tools {
			u, g = uid, gid
		}
		if err := makeDir(full, d.mode, u, g); err != nil {
			return err
		}
	}
	return nil
}

// makeDir makes a folder, or takes the one there without following a
// link, then sets its mode and, as root, its owner.
func makeDir(p string, mode fs.FileMode, uid, gid int) error {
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
func (i *Installer) chown(p string, uid, gid int) error {
	if os.Geteuid() != 0 {
		return nil
	}
	return os.Chown(p, uid, gid)
}

func (i *Installer) path(p string) string { return filepath.Join(i.Root, p) }
