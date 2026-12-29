// SPDX-License-Identifier: AGPL-3.0-only

// Package mariadb installs and configures MariaDB on a server when one of
// its projects makes its first MariaDB database (ADR-0023): MariaDB 11.4
// LTS from MariaDB's own repository, whose signing key is pinned here,
// reachable over its socket and on loopback only. It makes the projects'
// databases, users and grants as MariaDB's root user, over the socket with
// unix_socket authentication: no password is kept on the server.
package mariadb

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// Series is the MariaDB release series that servers get (ADR-0023, Q1).
const Series = "11.4"

// The pinned signing key of MariaDB's repositories, fetched by its
// fingerprint, 177F 4010 FE56 CA33 3630 0305 F165 6F24 C74C D1D8, from
// Ubuntu's keyserver.
//
//go:embed keys/mariadb.asc
var signingKey []byte

// FilesDir is where MariaDB may read and write files for LOAD DATA and
// SELECT … INTO OUTFILE (secure_file_priv): an empty directory of its own.
// Users get no FILE privilege anyway.
const FilesDir = "/var/lib/mysql-files"

// hosts are where a user may connect from: the socket (localhost, with
// skip-name-resolve) and loopback.
var hosts = []string{"localhost", "127.0.0.1"}

// Runner runs a system command, with env added to the agent's own
// environment. webstack.ExecRunner is one; tests use a fake.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// OS is what Server needs to know of the distribution, from
// /etc/os-release.
type OS struct {
	ID        string
	IDLike    []string
	VersionID string
	Codename  string
}

type family int

const (
	ubuntu family = iota + 1
	rhel
)

func familyOf(o OS) (family, error) {
	switch {
	case o.ID == "ubuntu":
		if o.Codename == "" {
			return 0, errors.New("/etc/os-release names no VERSION_CODENAME")
		}
		return ubuntu, nil
	case o.ID == "almalinux" || o.ID == "rocky" || o.ID == "rhel" || slices.Contains(o.IDLike, "rhel"):
		if major, _, _ := strings.Cut(o.VersionID, "."); major != "9" {
			return 0, fmt.Errorf("MariaDB databases need Enterprise Linux 9, not %s", o.VersionID)
		}
		return rhel, nil
	}
	return 0, fmt.Errorf("MariaDB databases are not supported on %s %s yet", o.ID, o.VersionID)
}

// layout is where a family keeps MariaDB.
type layout struct {
	packages []string
	confFile string
	keyFile  string
	repoFile string
	// moveSocket has MariaDB's socket in socketFile, where Ubuntu has it, and a
	// link to it in oldSocket, where this family's programs look for it. Among
	// the data, each start makes another file: a project's app, which sees that
	// file and not the folder, would lose the database whenever MariaDB
	// restarts.
	moveSocket bool
}

const (
	socketFile = "/run/mysqld/mysqld.sock"
	oldSocket  = "/var/lib/mysql/mysql.sock"
	// tmpfiles has systemd make the socket's folder at each start.
	tmpfiles = "/etc/tmpfiles.d/innkeeper-mariadb.conf"
)

const binary = "/usr/sbin/mariadbd"

// Service is MariaDB's systemd unit, on both systems.
const Service = "mariadb.service"

var layouts = map[family]layout{
	ubuntu: {
		packages: []string{"mariadb-server", "mariadb-client"},
		confFile: "/etc/mysql/mariadb.conf.d/90-innkeeper.cnf",
		keyFile:  "/etc/apt/keyrings/innkeeper-mariadb.asc",
		repoFile: "/etc/apt/sources.list.d/innkeeper-mariadb.sources",
	},
	rhel: {
		packages: []string{"MariaDB-server", "MariaDB-client"},
		confFile: "/etc/my.cnf.d/innkeeper.cnf",
		keyFile:  "/etc/pki/rpm-gpg/RPM-GPG-KEY-innkeeper-mariadb",
		repoFile: "/etc/yum.repos.d/innkeeper-mariadb.repo",

		moveSocket: true,
	},
}

// header starts every file Innkeeper writes for MariaDB.
const header = "# Written by innkeeper-agent (ADR-0023); changes here are overwritten.\n"

func debSources(codename string) string {
	return header + `Types: deb
URIs: https://deb.mariadb.org/` + Series + `/ubuntu
Suites: ` + codename + `
Components: main
Signed-By: ` + layouts[ubuntu].keyFile + `
`
}

// rpmRepo is MariaDB's repository for Enterprise Linux 9. module_hotfixes
// keeps the distribution's mariadb module streams from hiding its
// packages.
var rpmRepo = header + `[innkeeper-mariadb]
name=MariaDB ` + Series + ` for Enterprise Linux 9 (for Innkeeper)
baseurl=https://rpm.mariadb.org/` + Series + `/rhel/$releasever/$basearch
enabled=1
module_hotfixes=1
gpgcheck=1
gpgkey=file://` + layouts[rhel].keyFile + `
`

// serverConf is Innkeeper's settings (ADR-0023, decision 2).
const serverConf = header + `[mariadb]
# Loopback and the socket only; neither engine is reachable from other machines.
bind-address = 127.0.0.1
# Users are made for localhost (the socket) and 127.0.0.1, never by host name.
skip-name-resolve
# No client file is read into a table.
local-infile = 0
# Tables never follow links out of the data directory.
skip-symbolic-links
# LOAD DATA and INTO OUTFILE, for those with FILE (no project's user), stay
# in an empty directory.
secure-file-priv = ` + FilesDir + `
# Whoever waits for a table that somebody keeps locked gives up after five
# minutes, not a day: a backup leaves the table out then.
lock-wait-timeout = 300
# Room for all projects: each has a limit of its own (ADR-0035, decision 13).
max-connections = 1000
`

// shareConf lets the agent divide MariaDB's processor time among projects: the
// kernel can do that only for a service that has a weight (ADR-0035).
const (
	shareFile = "/etc/systemd/system/" + Service + ".d/50-innkeeper.conf"
	shareConf = header + "[Service]\nCPUWeight=100\n"
)

// Server installs and configures MariaDB and makes databases, users and
// grants.
type Server struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	OS   OS
	Run  Runner
	// SQL runs statements as MariaDB's root user and returns what they
	// print: rows of tab-separated values, each result after a line of
	// column names. nil means the mariadb client.
	SQL func(ctx context.Context, script string) (string, error)
	// UserSQL runs a script in a database as one of its users. nil means the
	// mariadb client.
	UserSQL func(ctx context.Context, u UserScript) error
	// Wait is how long Ensure waits for MariaDB to answer after starting
	// it; zero means a minute.
	Wait time.Duration

	mu    sync.Mutex
	ready atomic.Bool
	// owners are held, by database, while its owner is changed or used. Loading
	// a large database takes long, and must not hold up the others.
	owners locks
	// rights is held from reading what users may do until that is changed. MariaDB refuses to
	// take away what somebody else has just taken away.
	rights sync.Mutex
	// adopted says that every database was looked through for what temporary
	// users left. Only the sweep of temporary users uses it.
	adopted bool
}

// New returns the Server for a real server.
func New(o OS, run Runner) *Server { return &Server{Root: "/", OS: o, Run: run} }

// Unit is MariaDB's systemd unit.
func (s *Server) Unit() string { return Service }

// Installed reports whether MariaDB is on the server.
func (s *Server) Installed() bool { return s.exists(binary) }

// Ensure makes sure MariaDB is installed, configured and running. After it
// succeeded once in this process, it does nothing until a statement fails.
func (s *Server) Ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready.Load() {
		return nil
	}
	fam, err := familyOf(s.OS)
	if err != nil {
		return err
	}
	lay := layouts[fam]
	if !s.exists(binary) {
		if err := s.repository(ctx, fam, lay); err != nil {
			return err
		}
		if err := s.install(ctx, fam, lay.packages); err != nil {
			return fmt.Errorf("install MariaDB: %w", err)
		}
	}
	if err := s.Run.Run(ctx, nil, "install", "-d", "-o", "mysql", "-g", "mysql", "-m", "0750", FilesDir); err != nil {
		return err
	}
	if fam == rhel {
		// A directory made in /var/lib gets its parent's label; MariaDB's
		// policy names this one.
		_ = s.Run.Run(ctx, nil, "restorecon", "-R", FilesDir)
	}
	conf := serverConf
	if lay.moveSocket {
		conf += "# Where a project's sandbox shows its folder, so that apps find it after a restart.\nsocket = " + socketFile + "\n"
		if _, err := s.write(tmpfiles, []byte(header+"d "+path.Dir(socketFile)+" 0755 mysql mysql -\n"), 0o644); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "systemd-tmpfiles", "--create", path.Base(tmpfiles)); err != nil {
			return err
		}
	}
	todo := sysfile.Todo(s.path(sysfile.TodoDir))
	if _, err := todo.Change(s.path(lay.confFile), []byte(conf), 0o644, restart); err != nil {
		return err
	}
	if _, err := todo.Change(s.path(shareFile), []byte(shareConf), 0o644, reloadUnit); err != nil {
		return err
	}
	if todo.Has(reloadUnit) {
		if err := s.Run.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if err := todo.Done(reloadUnit); err != nil {
			return err
		}
	}
	if err := s.Run.Run(ctx, nil, "systemctl", "enable", "--now", Service); err != nil {
		return err
	}
	if todo.Has(restart) {
		if err := s.Run.Run(ctx, nil, "systemctl", "restart", Service); err != nil {
			return err
		}
		if err := todo.Done(restart); err != nil {
			return err
		}
	}
	if lay.moveSocket {
		if err := s.linkSocket(); err != nil {
			return err
		}
	}
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	// What a fresh install may still hold: anonymous users and the test
	// database that everyone could use (mariadb-secure-installation).
	if _, err := s.sql(ctx, `DROP USER IF EXISTS ''@'localhost';
DELETE FROM mysql.global_priv WHERE User = '';
DROP DATABASE IF EXISTS test;
DELETE FROM mysql.db WHERE Db = 'test' OR Db = 'test\\_%';
FLUSH PRIVILEGES;
`); err != nil {
		return err
	}
	s.ready.Store(true)
	return nil
}

// linkSocket leads from the old place of the socket to the new one. A socket
// that is there was left behind: nothing listens at it any more.
func (s *Server) linkSocket() error {
	old := s.path(oldSocket)
	if to, err := os.Readlink(old); err == nil && to == socketFile {
		return nil
	}
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("the old place of MariaDB's socket: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil { //nolint:gosec // as MariaDB's package makes it
		return err
	}
	return os.Symlink(socketFile, old)
}

func (s *Server) waitReady(ctx context.Context) error {
	wait := s.Wait
	if wait == 0 {
		wait = time.Minute
	}
	deadline := time.Now().Add(wait)
	for {
		_, err := s.sql(ctx, "SELECT 1;")
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("MariaDB does not answer: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func (s *Server) repository(ctx context.Context, fam family, lay layout) error {
	if _, err := s.write(lay.keyFile, signingKey, 0o644); err != nil {
		return err
	}
	if fam == ubuntu {
		if _, err := s.write(lay.repoFile, []byte(debSources(s.OS.Codename)), 0o644); err != nil {
			return err
		}
		return s.Run.Run(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", "update", "-q")
	}
	_, err := s.write(lay.repoFile, []byte(rpmRepo), 0o644)
	return err
}

func (s *Server) install(ctx context.Context, fam family, pkgs []string) error {
	if fam == ubuntu {
		args := append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, pkgs...)
		return s.Run.Run(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", args...)
	}
	return s.Run.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, pkgs...)...)
}

// sql runs a script, and forgets that MariaDB was ready if it fails, so
// that the next Ensure checks the service again.
func (s *Server) sql(ctx context.Context, script string) (string, error) {
	run := s.SQL
	if run == nil {
		run = clientSQL
	}
	out, err := run(ctx, script)
	if err != nil {
		s.ready.Store(false)
	}
	return out, err
}

// clientSQL runs a script with the mariadb client, as root over the
// socket. The script comes from this package: names checked against the
// database package's rules, verifiers of a fixed form.
func clientSQL(ctx context.Context, script string) (string, error) {
	cmd := exec.CommandContext(ctx, "mariadb", "--batch", "--protocol=socket", "--user=root",
		"--default-character-set=utf8mb4")
	cmd.Stdin = strings.NewReader(script)
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return out.String(), nil
}

// restart is what is to be done once its settings were changed: see
// sysfile.Todo.
const (
	reloadUnit = "reload-mariadb-unit"
	restart    = "restart-mariadb"
)

// write writes a file if its content changed, and reports whether it did.
func (s *Server) write(path string, body []byte, mode fs.FileMode) (bool, error) {
	full := s.path(path)
	if old, err := os.ReadFile(full); err == nil && bytes.Equal(old, body) { //nolint:gosec // a fixed path of this package
		return false, nil
	}
	if err := sysfile.Write(full, body, mode); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Server) exists(path string) bool {
	_, err := os.Stat(s.path(path))
	return err == nil
}

func (s *Server) path(p string) string { return filepath.Join(s.Root, p) }
