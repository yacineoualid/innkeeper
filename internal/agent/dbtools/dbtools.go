// SPDX-License-Identifier: AGPL-3.0-only

// Package dbtools installs the database tools on a server (ADR-0023,
// decision 7): phpMyAdmin for MariaDB and Adminer for PostgreSQL, at
// releases pinned here with their SHA-256 sums, and the pages that sign in
// with Innkeeper's one-time tickets. The web stack serves them, as their
// own system user, on a host name of their own.
package dbtools

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/yacineoualid/innkeeper/internal/agent/pinned"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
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

var (
	pinnedPhpMyAdmin = pinned.Release{Version: PhpMyAdminVersion, URL: phpMyAdminURL, Sum: phpMyAdminSHA256}
	pinnedAdminer    = pinned.Release{Version: AdminerVersion, URL: adminerURL, Sum: adminerSHA256}
)

//go:embed files/*
var embedded embed.FS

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
	pma, adm pinned.Release

	mu    sync.Mutex
	ready bool
}

func (i *Installer) files() pinned.Files { return pinned.Files{Root: i.Root, Fetch: i.Fetch} }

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

// phpMyAdmin unpacks the pinned release, without its setup pages, when the
// directory holds another, then writes Innkeeper's files into it.
func (i *Installer) phpMyAdmin(ctx context.Context, gid int) error {
	dir := Dir + "/phpmyadmin"
	f := i.files()
	// Its setup pages could change its configuration.
	if err := f.Unpack(ctx, i.pma.Or(pinnedPhpMyAdmin), dir, func(name string) bool { return name == "setup" || strings.HasPrefix(name, "setup/") }); err != nil {
		return err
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
	secret, err := f.Secret(DataDir + "/phpmyadmin-secret")
	if err != nil {
		return err
	}
	tmpl, err := embedded.ReadFile("files/phpmyadmin-config.inc.php")
	if err != nil {
		return err
	}
	conf := strings.Replace(string(tmpl), "@SECRET@", secret, 1)
	// The configuration holds the secret: readable by the tools' user only.
	return f.Write(dir+"/config.inc.php", []byte(conf), 0o640, 0, gid)
}

// adminer writes the pinned release, the wrapper that limits it to the
// sites' PostgreSQL cluster, and its sign-on page.
func (i *Installer) adminer(ctx context.Context) error {
	dir := Dir + "/adminer"
	if err := i.files().Single(ctx, i.adm.Or(pinnedAdminer), dir, "adminer.php"); err != nil {
		return err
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

// copyFile writes one of the embedded files, world-readable and root's.
func (i *Installer) copyFile(name, dst string) error {
	b, err := embedded.ReadFile("files/" + name)
	if err != nil {
		return err
	}
	return i.files().Write(dst, b, 0o644, 0, 0)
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
		if err := sysfile.MkdirAll(filepath.Dir(full)); err != nil { // root's, such as /var/lib/innkeeper
			return err
		}
		u, g := 0, 0
		if d.tools {
			u, g = uid, gid
		}
		if err := pinned.MakeDir(full, d.mode, u, g); err != nil {
			return err
		}
	}
	return nil
}
