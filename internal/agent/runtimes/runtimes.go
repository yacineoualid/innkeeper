// SPDX-License-Identifier: AGPL-3.0-only

// Package runtimes installs the runtimes that a project's processes may use
// (ADR-0025, decision 5):
//
//   - Node.js: the newest release of each line a process asks for, from
//     Node.js's official builds, whose SHASUMS256.txt gpgv checks against
//     the releasers' keys pinned in the agent;
//   - Python: the distribution's 3.12;
//   - PHP: the command-line program of a version that PHP sites can use.
//
// Each runtime is a folder in Dir, root's and read-only, which the cage
// shows. Its bin folder goes first in the process's PATH.
package runtimes

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/hosting/process"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// Dir holds the runtimes.
const Dir = "/opt/innkeeper/runtimes"

// retryAfter is how long a runtime that failed to install is not tried again,
// after its first failure, its second and so on: each try may download tens of
// megabytes. A package source that fails once often works a minute later, and
// somebody waits for their app.
var retryAfter = []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

//go:embed keys/nodejs-releasers.asc
var nodeReleasers []byte

// Runner runs a command; webstack.ExecRunner is one.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// Manager installs runtimes. Its methods are safe for concurrent use.
type Manager struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	// Ubuntu is the family whose packages are used: Ubuntu's, or else
	// AlmaLinux's.
	Ubuntu bool
	Run    Runner
	// HTTP downloads Node.js; NodeDist is where its releases are, such as
	// https://nodejs.org/dist; Arch is its name for the machine, x64 or
	// arm64.
	HTTP     *http.Client
	NodeDist string
	Arch     string
	// GPGV is gpgv; Keys are the armored keys that sign Node.js's releases,
	// the pinned ones when nil.
	GPGV string
	Keys []byte
	// PHP installs a PHP version's command-line program and returns it.
	PHP func(ctx context.Context, version string) (string, error)
	Now func() time.Time

	// tools replaces the pinned tools in tests.
	tools map[string]pinned

	mu     sync.Mutex
	failed map[string]failure
}

// failure is a runtime's last failed installation.
type failure struct {
	at  time.Time
	err error
	// times is how often it failed in a row.
	times int
}

// Bin is where a runtime's programs are, as a process sees them.
func Bin(name string) string { return Dir + "/" + name + "/bin" }

// Parse checks a runtime's name, such as "node-22", and returns its kind
// and version.
func Parse(name string) (kind, version string, err error) {
	kind, version, _ = strings.Cut(name, "-")
	var ok bool
	switch kind {
	case "node":
		ok = slices.Contains(process.NodeVersions, version)
	case "python":
		ok = slices.Contains(process.PythonVersions, version)
	case "php":
		_, ok = site.FindPHPVersion(version)
	}
	if !ok {
		return "", "", fmt.Errorf("this agent does not know the runtime %q; update it", name)
	}
	return kind, version, nil
}

// Ensure makes a runtime ready, installing what is missing. A runtime that
// is there costs no download; one that failed lately fails again at once.
func (m *Manager) Ensure(ctx context.Context, name string) error {
	kind, version, err := Parse(name)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	f, ok := m.failed[name]
	if ok && m.now().Sub(f.at) < retryAfter[min(f.times, len(retryAfter))-1] {
		return f.err
	}
	switch kind {
	case "node":
		err = m.ensureNode(ctx, version)
	case "python":
		err = m.ensurePython(ctx, version)
	default:
		err = m.ensurePHP(ctx, version)
	}
	if err != nil {
		if m.failed == nil {
			m.failed = map[string]failure{}
		}
		m.failed[name] = failure{at: m.now(), err: err, times: f.times + 1}
		return err
	}
	delete(m.failed, name)
	return nil
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) path(p string) string { return filepath.Join(m.Root, p) }

func (m *Manager) exists(p string) bool {
	_, err := os.Stat(m.path(p))
	return err == nil
}

// ensurePython installs the distribution's Python, with what virtual
// environments need, and links python and python3 to it.
func (m *Manager) ensurePython(ctx context.Context, version string) error {
	prog := "/usr/bin/python" + version
	links := map[string]string{"python": prog, "python3": prog, "python" + version: prog}
	if m.exists(prog) && m.linked("python-"+version, links) {
		return nil
	}
	pkgs := []string{"python" + version, "python" + version + "-pip"}
	if m.Ubuntu {
		// Debian keeps venv and its pip apart; pip itself is for venvs.
		pkgs = []string{"python" + version, "python" + version + "-venv"}
	}
	if err := m.packages(ctx, pkgs...); err != nil {
		return fmt.Errorf("install Python %s: %w", version, err)
	}
	if !m.exists(prog) {
		return fmt.Errorf("the packages of Python %s are installed, but %s is not there", version, prog)
	}
	return m.link("python-"+version, links)
}

// ensurePHP installs a PHP version's command-line program and links php to
// it.
func (m *Manager) ensurePHP(ctx context.Context, version string) error {
	if m.PHP == nil {
		return errors.New("PHP is not available on this server")
	}
	prog, err := m.PHP(ctx, version)
	if err != nil {
		return fmt.Errorf("install PHP %s: %w", version, err)
	}
	return m.link("php-"+version, map[string]string{"php": prog})
}

// packages installs distribution packages; on Ubuntu, with fresh lists if
// the first try fails.
func (m *Manager) packages(ctx context.Context, pkgs ...string) error {
	if !m.Ubuntu {
		return m.Run.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, pkgs...)...)
	}
	env := []string{"DEBIAN_FRONTEND=noninteractive"}
	args := append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, pkgs...)
	if err := m.Run.Run(ctx, env, "apt-get", args...); err == nil {
		return nil
	}
	if err := m.Run.Run(ctx, env, "apt-get", "update", "-q"); err != nil {
		return err
	}
	return m.Run.Run(ctx, env, "apt-get", args...)
}

// linked reports whether a runtime's bin folder has exactly these links.
func (m *Manager) linked(name string, links map[string]string) bool {
	bin := m.path(Bin(name))
	entries, err := os.ReadDir(bin)
	if err != nil || len(entries) != len(links) {
		return false
	}
	for l, target := range links {
		if t, err := os.Readlink(filepath.Join(bin, l)); err != nil || t != target {
			return false
		}
	}
	return true
}

// link makes a runtime's folder a bin folder of links, replacing it whole.
func (m *Manager) link(name string, links map[string]string) error {
	if m.linked(name, links) {
		return nil
	}
	if err := m.mkdirs(); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(m.path(Dir), "."+name+".")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := os.Mkdir(filepath.Join(tmp, "bin"), 0o755); err != nil { //nolint:gosec // a runtime's programs, for every account
		return err
	}
	for _, d := range []string{tmp, filepath.Join(tmp, "bin")} {
		if err := os.Chmod(d, 0o755); err != nil { //nolint:gosec // as above
			return err
		}
	}
	for l, target := range links {
		if err := os.Symlink(target, filepath.Join(tmp, "bin", l)); err != nil {
			return err
		}
	}
	return m.replace(tmp, m.path(Dir+"/"+name))
}

// replace puts the folder src in the place of dst, whatever dst was.
func (m *Manager) replace(src, dst string) error {
	old := dst + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(dst, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	return os.RemoveAll(old)
}

// mkdirs makes Dir, root's and readable by all, whatever the agent's umask.
func (m *Manager) mkdirs() error {
	for _, d := range []string{"/opt/innkeeper", Dir} {
		p := m.path(d)
		if err := os.MkdirAll(p, 0o755); err != nil { //nolint:gosec // the runtimes, for every account
			return err
		}
		if err := os.Chmod(p, 0o755); err != nil { //nolint:gosec // as above
			return err
		}
	}
	return nil
}
