// SPDX-License-Identifier: AGPL-3.0-only

// Package postgres runs the sites' own PostgreSQL cluster on a server
// (ADR-0023): PostgreSQL 16 from the distribution, the one the control
// plane uses, in a cluster apart from the control plane's, on port 5433
// and its socket, loopback only. It makes the projects' databases, users
// and grants as postgres, over the socket with peer authentication: no
// password is kept on the server.
package postgres

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// Where the sites' cluster listens (ADR-0023, Q2).
const (
	Major     = "16"
	Port      = 5433
	SocketDir = "/run/postgresql"
)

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
		return ubuntu, nil
	case o.ID == "almalinux" || o.ID == "rocky" || o.ID == "rhel" || slices.Contains(o.IDLike, "rhel"):
		if major, _, _ := strings.Cut(o.VersionID, "."); major != "9" {
			return 0, fmt.Errorf("PostgreSQL databases need Enterprise Linux 9, not %s", o.VersionID)
		}
		return rhel, nil
	}
	return 0, fmt.Errorf("PostgreSQL databases are not supported on %s %s yet", o.ID, o.VersionID)
}

// layout is where a family keeps the sites' cluster.
type layout struct {
	binary   string // the server's program, which shows PostgreSQL is installed
	dataDir  string
	confDir  string // pg_hba.conf and pg_ident.conf
	confFile string // Innkeeper's settings
	service  string
}

var layouts = map[family]layout{
	ubuntu: {
		binary:   "/usr/lib/postgresql/" + Major + "/bin/postgres",
		dataDir:  "/var/lib/postgresql/" + Major + "/sites",
		confDir:  "/etc/postgresql/" + Major + "/sites",
		confFile: "/etc/postgresql/" + Major + "/sites/conf.d/90-innkeeper.conf",
		service:  "postgresql@" + Major + "-sites.service",
	},
	rhel: {
		binary:   "/usr/bin/postgres",
		dataDir:  "/var/lib/pgsql/sites",
		confDir:  "/var/lib/pgsql/sites",
		confFile: "/var/lib/pgsql/sites/innkeeper.conf",
		service:  "postgresql-sites.service",
	},
}

// Services returns the names of the sites' cluster's systemd unit on the systems
// that Innkeeper runs on.
func Services() []string { return []string{layouts[ubuntu].service, layouts[rhel].service} }

// header starts every file Innkeeper writes for PostgreSQL.
const header = "# Written by innkeeper-agent (ADR-0023); changes here are overwritten.\n"

// serverConf is Innkeeper's settings for the sites' cluster.
var serverConf = header + `port = ` + strconv.Itoa(Port) + `
# Loopback and the socket only; neither engine is reachable from other machines.
listen_addresses = 'localhost'
unix_socket_directories = '` + SocketDir + `'
password_encryption = 'scram-sha-256'
# Room for all projects: each has a limit of its own (ADR-0035, decision 13).
max_connections = 500
`

// shareConf lets the agent divide PostgreSQL's processor time among projects:
// the kernel can do that only for a service that has a weight (ADR-0035).
const shareConf = header + "[Service]\nCPUWeight=100\n"

// hbaConf lets the agent in as postgres, as root, through the innkeeper
// map, and everyone else with a password only.
const hbaConf = header + `local   all  postgres                 peer map=innkeeper
local   all  all                      scram-sha-256
host    all  all      127.0.0.1/32    scram-sha-256
host    all  all      ::1/128         scram-sha-256
`

const identConf = header + `innkeeper  root      postgres
innkeeper  postgres  postgres
`

// rhelUnit runs the sites' cluster on Enterprise Linux, beside the
// distribution's own postgresql.service, which holds the control plane's.
var rhelUnit = header + `[Unit]
Description=PostgreSQL for Innkeeper's sites (ADR-0023)
After=network.target

[Service]
Type=notify
User=postgres
Group=postgres
Environment=PGDATA=` + layouts[rhel].dataDir + `
OOMScoreAdjust=-1000
ExecStart=/usr/bin/postgres -D ${PGDATA}
ExecReload=/bin/kill -HUP $MAINPID
KillMode=mixed
KillSignal=SIGINT
TimeoutSec=0

[Install]
WantedBy=multi-user.target
`

// Server runs the sites' cluster and makes databases, users and grants.
type Server struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	OS   OS
	Run  Runner
	// Connect opens a session in a database as postgres. nil means pgx
	// over the cluster's socket.
	Connect func(ctx context.Context, database string) (Session, error)
	// Wait is how long Ensure waits for the cluster to answer; zero means
	// a minute.
	Wait time.Duration

	mu    sync.Mutex
	ready atomic.Bool
}

// New returns the Server for a real server.
func New(o OS, run Runner) *Server { return &Server{Root: "/", OS: o, Run: run} }

// Unit is the systemd unit of the sites' cluster.
func (s *Server) Unit() string {
	fam, err := familyOf(s.OS)
	if err != nil {
		return ""
	}
	return layouts[fam].service
}

// Installed reports whether the sites' cluster exists.
func (s *Server) Installed() bool {
	fam, err := familyOf(s.OS)
	return err == nil && s.exists(layouts[fam].dataDir+"/PG_VERSION")
}

// Ensure makes sure PostgreSQL and the sites' cluster are installed,
// configured and running. After it succeeded once in this process, it does
// nothing until a statement fails.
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
	if !s.exists(lay.binary) {
		if err := s.install(ctx, fam); err != nil {
			return fmt.Errorf("install PostgreSQL: %w", err)
		}
	}
	todo := s.todo()
	if fam == rhel {
		if _, err := todo.Change(s.path("/etc/systemd/system/"+lay.service), []byte(rhelUnit), 0o644, reloadUnit); err != nil {
			return err
		}
	}
	if _, err := todo.Change(s.path("/etc/systemd/system/"+lay.service+".d/50-innkeeper.conf"), []byte(shareConf), 0o644, reloadUnit); err != nil {
		return err
	}
	if !s.exists(lay.dataDir + "/PG_VERSION") {
		if err := s.initCluster(ctx, fam, lay); err != nil {
			return fmt.Errorf("create the sites' cluster: %w", err)
		}
	}
	if err := s.configure(ctx, fam, lay); err != nil {
		return err
	}
	if s.selinux(fam) {
		if err := s.labelPort(ctx); err != nil {
			return err
		}
	}
	if todo.Has(reloadUnit) {
		if err := s.Run.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		if err := todo.Done(reloadUnit); err != nil {
			return err
		}
	}
	if err := s.Run.Run(ctx, nil, "systemctl", "enable", "--now", lay.service); err != nil {
		return err
	}
	if todo.Has(restart) {
		if err := s.Run.Run(ctx, nil, "systemctl", "restart", lay.service); err != nil {
			return err
		}
		if err := todo.Done(restart); err != nil {
			return err
		}
	}
	if err := s.waitReady(ctx); err != nil {
		return err
	}
	if err := s.harden(ctx); err != nil {
		return err
	}
	s.ready.Store(true)
	return nil
}

// harden keeps sites' users to their own databases: postgres and template1
// are open to everyone by default, and a member of a database's owner
// could drop it from there (ADR-0023's lab).
func (s *Server) harden(ctx context.Context) error {
	return s.exec(ctx, "postgres", "REVOKE ALL ON DATABASE postgres FROM PUBLIC; REVOKE ALL ON DATABASE template1 FROM PUBLIC;")
}

func (s *Server) install(ctx context.Context, fam family) error {
	if fam == ubuntu {
		return s.Run.Run(ctx, []string{"DEBIAN_FRONTEND=noninteractive"}, "apt-get", "install", "-y", "-q",
			"--no-install-recommends", "-o", "Dpkg::Options::=--force-confold", "postgresql-"+Major)
	}
	// The stream the installer enables for the control plane's own
	// database (ADR-0014).
	if err := s.Run.Run(ctx, nil, "dnf", "-y", "-q", "module", "enable", "postgresql:"+Major); err != nil {
		return err
	}
	return s.Run.Run(ctx, nil, "dnf", "install", "-y", "-q", "--setopt=install_weak_deps=False", "postgresql-server")
}

func (s *Server) initCluster(ctx context.Context, fam family, lay layout) error {
	if fam == ubuntu {
		return s.Run.Run(ctx, nil, "pg_createcluster", Major, "sites", "--port", strconv.Itoa(Port),
			"--locale", "C.UTF-8", "--encoding", "UTF8", "--", "--auth-local=peer", "--auth-host=scram-sha-256")
	}
	if err := s.Run.Run(ctx, nil, "install", "-d", "-o", "postgres", "-g", "postgres", "-m", "0700", lay.dataDir); err != nil {
		return err
	}
	if err := s.Run.Run(ctx, nil, "runuser", "-u", "postgres", "--", "/usr/bin/initdb", "-D", lay.dataDir,
		"--locale=C.UTF-8", "--encoding=UTF8", "--auth-local=peer", "--auth-host=scram-sha-256"); err != nil {
		return err
	}
	if s.selinux(fam) {
		return s.Run.Run(ctx, nil, "restorecon", "-R", lay.dataDir)
	}
	return nil
}

// What is to be done once files were changed: see sysfile.Todo.
const (
	reloadUnit = "reload-postgresql-unit"
	restart    = "restart-postgresql"
)

func (s *Server) todo() sysfile.Todo { return sysfile.Todo(s.path(sysfile.TodoDir)) }

// configure writes Innkeeper's settings and access rules, and notes that the
// server is to be started again if any changed.
func (s *Server) configure(ctx context.Context, fam family, lay layout) error {
	files := []struct {
		path, body string
	}{
		{lay.confFile, serverConf},
		{lay.confDir + "/pg_hba.conf", hbaConf},
		{lay.confDir + "/pg_ident.conf", identConf},
	}
	for _, f := range files {
		if _, err := s.todo().Change(s.path(f.path), []byte(f.body), 0o640, restart); err != nil {
			return err
		}
		if err := s.Run.Run(ctx, nil, "chown", "postgres:postgres", f.path); err != nil {
			return err
		}
	}
	if fam == rhel {
		// initdb's postgresql.conf includes no directory: name the file.
		return s.appendLine(lay.dataDir+"/postgresql.conf", "include 'innkeeper.conf'")
	}
	return nil
}

func (s *Server) selinux(fam family) bool {
	return fam == rhel && s.exists("/sys/fs/selinux/enforce")
}

// labelPort lets PostgreSQL's domain bind the sites' port.
func (s *Server) labelPort(ctx context.Context) error {
	port := strconv.Itoa(Port)
	err := s.Run.Run(ctx, nil, "semanage", "port", "-a", "-t", "postgresql_port_t", "-p", "tcp", port)
	if err != nil && strings.Contains(err.Error(), "already defined") {
		err = s.Run.Run(ctx, nil, "semanage", "port", "-m", "-t", "postgresql_port_t", "-p", "tcp", port)
	}
	return err
}

func (s *Server) waitReady(ctx context.Context) error {
	wait := s.Wait
	if wait == 0 {
		wait = time.Minute
	}
	deadline := time.Now().Add(wait)
	for {
		err := s.exec(ctx, "postgres", "SELECT 1")
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the sites' PostgreSQL does not answer: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// appendLine adds a line to a file that lacks it, and notes that the server is
// to be started again then.
func (s *Server) appendLine(path, line string) error {
	full := s.path(path)
	b, err := os.ReadFile(full) //nolint:gosec // a fixed path of this package
	if err != nil {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	if len(b) > 0 && !bytes.HasSuffix(b, []byte("\n")) {
		b = append(b, '\n')
	}
	b = append(b, []byte("# Added by innkeeper-agent (ADR-0023).\n"+line+"\n")...)
	fi, err := os.Stat(full)
	if err != nil {
		return err
	}
	if err := s.todo().Add(restart); err != nil {
		return err
	}
	// Rewritten in place, so that the file keeps its owner, postgres.
	return os.WriteFile(full, b, fi.Mode()) //nolint:gosec // the file's own mode
}

func (s *Server) exists(path string) bool {
	_, err := os.Stat(s.path(path))
	return err == nil
}

func (s *Server) path(p string) string { return filepath.Join(s.Root, p) }
