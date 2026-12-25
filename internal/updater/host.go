// SPDX-License-Identifier: AGPL-3.0-only

package updater

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/visit"
	"github.com/yacineoualid/innkeeper/internal/envfile"
	"github.com/yacineoualid/innkeeper/internal/updater/state"
)

// Innkeeper's packages, and their services.
const (
	agentPackage = "innkeeper-agent"
	agentService = "innkeeperd.service"
	corePackage  = "innkeeper"
	coreService  = "innkeeper-core.service"
	edgePackage  = "innkeeper-edge"
	edgeService  = "innkeeper-edge.service"
)

const (
	agentDir  = "/var/lib/innkeeper/agent"
	copiesDir = "/var/lib/innkeeper/core/copies"
	coreEnv   = "/etc/innkeeper/core.env"
	edgeEnv   = "/etc/innkeeper/edge.env"
	coreUser  = "innkeeper"
	// coreListen is where the control plane listens if nobody says otherwise
	// (core.DefaultListen).
	coreListen = "127.0.0.1:8443"
	// commandLimit is how long a command may take: the installer waits for ten
	// minutes for other programs that install packages.
	commandLimit = 30 * time.Minute
	// maxHosts is how many sites are looked at.
	maxHosts = 200
)

// Host is the server that this program runs on.
type Host struct {
	// root is "/", but in tests.
	root string
	deb  bool
	arch string
	// log takes what the commands say.
	log io.Writer
	// run runs a command to its end, also if the program is to stop
	// meanwhile: a package that is installed in part is worse than a wait.
	run func(ctx context.Context, name string, args ...string) error
	// output returns what a command says.
	output func(ctx context.Context, name string, args ...string) (string, error)
	edge   interface {
		Routes(ctx context.Context) ([]edgeapi.Route, error)
		Certificates(ctx context.Context) ([]edgeapi.Certificate, error)
	}
	ask func(ctx context.Context, address, host string) (string, error)
}

// NewHost returns this server.
func NewHost(log io.Writer) *Host {
	h := &Host{root: "/", arch: runtime.GOARCH, log: log, edge: edgeapi.NewClient(edgeapi.DefaultSocket), ask: visit.Site}
	_, err := os.Stat("/usr/bin/dpkg")
	h.deb = err == nil
	h.run, h.output = h.command, output
	return h
}

func (h *Host) path(p string) string { return filepath.Join(h.root, p) }

// PackageFile is the pattern of the name that a package's file has.
func (h *Host) PackageFile(pkg string) string {
	if h.deb {
		return pkg + "_[0-9]*_" + h.arch + ".deb"
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[h.arch]
	return pkg + "-[0-9]*." + cmp.Or(arch, h.arch) + ".rpm"
}

// Packages implements server.
func (h *Host) Packages(ctx context.Context) (map[string]string, bool, error) {
	// As the installer has it: a server that joined another one has no
	// control plane, or one that is turned off.
	_, err := os.Lstat(h.path("/etc/systemd/system/multi-user.target.wants/" + coreService))
	main := err == nil
	names := []string{agentPackage}
	if main {
		names = append(names, edgePackage, corePackage)
	}
	out := map[string]string{}
	for _, name := range names {
		args := []string{"rpm", "-q", "--qf", "%{VERSION}", name}
		if h.deb {
			args = []string{"dpkg-query", "-W", "-f", "${Version}", name}
		}
		v, err := h.output(ctx, args[0], args[1:]...)
		if err != nil {
			return nil, false, fmt.Errorf("the package %s is not installed as it should be: %w", name, err)
		}
		// Packages have 0.2.0~rc.1 for 0.2.0-rc.1, for that to be the older one.
		out[name] = strings.Replace(strings.TrimSpace(v), "~", "-", 1)
	}
	return out, main, nil
}

// Busy implements server.
func (h *Host) Busy() (string, error) {
	locks := []string{"/var/lib/rpm/.rpm.lock"}
	if h.deb {
		locks = []string{"/var/lib/dpkg/lock-frontend", "/var/lib/dpkg/lock"}
	}
	for _, name := range locks {
		held, err := locked(h.path(name))
		if err != nil {
			return "", err
		}
		if held {
			return "another program that installs packages", nil
		}
	}
	return "", nil
}

// locked reports whether another program holds a file's lock.
func locked(name string) (bool, error) {
	f, err := os.OpenFile(name, os.O_RDWR, 0) //nolint:gosec // the package manager's
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	lock := unix.Flock_t{Type: unix.F_WRLCK}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &lock); err != nil {
		return false, err
	}
	return lock.Type != unix.F_UNLCK, nil
}

// Free implements server.
func (h *Host) Free() (uint64, error) {
	least := ^uint64(0)
	for _, dir := range []string{"/usr", "/var"} {
		var st unix.Statfs_t
		if err := unix.Statfs(h.path(dir), &st); err != nil {
			return 0, err
		}
		least = min(least, st.Bavail*uint64(st.Bsize)) //nolint:gosec // a size
	}
	return least, nil
}

func installArgs(dir string, more ...string) []string {
	// Innkeeper runs on this system already, supported or not.
	return append([]string{filepath.Join(dir, installer), "--from", dir, "--unsupported-os"}, more...)
}

// Ready implements server.
func (h *Host) Ready(ctx context.Context, dir string) error {
	said, err := h.output(ctx, "bash", installArgs(dir, "--check")...)
	_, _ = io.WriteString(h.log, said)
	if err == nil {
		return nil
	}
	var why []string
	for l := range strings.Lines(said) {
		if text, ok := strings.CutPrefix(strings.TrimSpace(l), "FAIL "); ok {
			why = append(why, strings.TrimSpace(text))
		}
	}
	if len(why) == 0 {
		return fmt.Errorf("the installer's checks failed: %w", err)
	}
	return errors.New(strings.Join(why, " "))
}

// Copies implements server.
func (h *Host) Copies() ([]string, error) {
	entries, err := os.ReadDir(h.path(copiesDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out, err
}

// Hosts implements server: the panel's, and those of the sites.
func (h *Host) Hosts(ctx context.Context) ([]string, error) {
	routes, err := h.edge.Routes(ctx)
	if errors.Is(err, edgeapi.ErrNotRunning) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	certs, err := h.edge.Certificates(ctx)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, c := range certs {
		has[c.Host] = true
	}
	var out []string
	for _, r := range routes {
		if r.Redirect == "" && r.Lock == "" && has[r.Host] {
			out = append(out, r.Host)
		}
	}
	slices.Sort(out)
	out = out[:min(len(out), maxHosts)]
	env, err := envfile.Read(h.path(edgeEnv))
	if err != nil {
		return nil, err
	}
	if panel := env["INNKEEPER_EDGE_PANEL"]; panel != "" {
		out = append(out, panel)
	}
	return out, nil
}

// Ask implements server.
func (h *Host) Ask(ctx context.Context, host string) string {
	problem, err := h.ask(ctx, visit.Address, host)
	if err != nil {
		return err.Error()
	}
	return problem
}

// Runs implements server.
func (h *Host) Runs(ctx context.Context, v string, main bool) (time.Time, error) {
	services := []string{agentService}
	if main {
		services = append(services, coreService, edgeService)
	}
	for _, s := range services {
		if err := h.runs(ctx, s); err != nil {
			return time.Time{}, err
		}
	}
	if main {
		if err := h.panel(ctx); err != nil {
			return time.Time{}, err
		}
	}
	var c state.Connected
	b, err := os.ReadFile(h.path(filepath.Join(agentDir, state.ConnectedFile)))
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	switch {
	case err != nil:
		return time.Time{}, errors.New("the agent has not connected to the control plane yet")
	case c.Agent != v:
		return time.Time{}, fmt.Errorf("the agent of %s has not connected to the control plane yet", v)
	case main && c.ControlPlane != v:
		return time.Time{}, fmt.Errorf("the control plane is still of version %s", c.ControlPlane)
	}
	return c.At, nil
}

// runs returns an error unless a service runs the program that is installed.
func (h *Host) runs(ctx context.Context, service string) error {
	said, err := h.output(ctx, "systemctl", "show", "--property=ActiveState,MainPID", service)
	if err != nil {
		return err
	}
	p := map[string]string{}
	for l := range strings.Lines(said) {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		p[k] = v
	}
	if p["ActiveState"] != "active" || p["MainPID"] == "0" || p["MainPID"] == "" {
		return fmt.Errorf("%s does not run", service)
	}
	exe, err := os.Readlink(h.path("/proc/" + p["MainPID"] + "/exe"))
	if err != nil {
		return fmt.Errorf("%s does not run", service)
	}
	if strings.HasSuffix(exe, " (deleted)") {
		return fmt.Errorf("%s still runs the program of before", service)
	}
	return nil
}

// panel asks the control plane whether it answers people.
func (h *Host) panel(ctx context.Context) error {
	env, err := envfile.Read(h.path(coreEnv))
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(cmp.Or(env["INNKEEPER_LISTEN"], coreListen))
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	scheme := "http"
	if env["INNKEEPER_TLS_CERT"] != "" {
		scheme = "https"
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		// It is this very server, asked by its number.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("the panel does not answer")
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the panel answered %s", resp.Status)
	}
	return nil
}

// Install implements server.
func (h *Host) Install(ctx context.Context, dir string) error {
	err := h.run(ctx, "bash", installArgs(dir)...)
	if failed := (*commandError)(nil); errors.As(err, &failed) {
		if why := installerSays(failed.said); why != "" {
			return errors.New(why)
		}
	}
	return err
}

// installerSays finds why the installer failed in what it said: its own words,
// or those of the service that did not start.
func installerSays(said string) string {
	var why, cause string
	for l := range strings.Lines(said) {
		l = strings.TrimSpace(l)
		if text, ok := strings.CutPrefix(l, "install.sh: "); ok {
			why, cause = text, ""
		} else if service, _, ok := strings.Cut(l, " did not start. Its last log lines:"); ok {
			why, cause = service+" did not start", ""
		} else if _, entry, ok := strings.Cut(l, "{"); ok {
			var e struct{ Level, Error string }
			if json.Unmarshal([]byte("{"+entry), &e) == nil && e.Level == "ERROR" && e.Error != "" {
				cause = e.Error
			}
		}
	}
	if why != "" && cause != "" {
		return why + ": " + cause
	}
	return why
}

// PutBack implements server.
func (h *Host) PutBack(ctx context.Context, packages []string, main bool, dbCopy string) (err error) {
	services := []string{agentService}
	if main {
		services = append(services, edgeService, coreService)
	}
	// Whatever happens, what can run is to run.
	defer func() {
		// A service that failed too often would not start.
		_ = h.run(ctx, "systemctl", append([]string{"reset-failed"}, services...)...)
		err = errors.Join(err, h.run(ctx, "systemctl", append([]string{"start"}, services...)...))
	}()
	if main {
		// It must not change the database once more.
		if err := h.run(ctx, "systemctl", "stop", coreService); err != nil {
			return err
		}
	}
	if h.deb {
		// If the installation was cut off, the packages wait for this. Whether
		// it succeeds shows below.
		_ = h.run(ctx, "dpkg", "--configure", "-a", "--force-confdef", "--force-confold")
		if err := h.run(ctx, "apt-get", append([]string{
			"-y", "-q", "--allow-downgrades", "--reinstall", "-o", "DPkg::Lock::Timeout=600",
			"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "install",
		}, packages...)...); err != nil {
			return err
		}
	} else if err := h.run(ctx, "rpm", append([]string{"-U", "--oldpackage", "--replacepkgs"}, packages...)...); err != nil {
		return err
	}
	if main && dbCopy != "" {
		// As the control plane's own user, who alone can do that.
		if err := h.run(ctx, "runuser", "-u", coreUser, "--", "innkeeper-core", "load-copy", "--file", filepath.Join(copiesDir, dbCopy)); err != nil {
			return err
		}
	}
	return nil
}

// environment is what the commands get.
func environment() []string {
	return []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LC_ALL=C.UTF-8",
		"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l",
	}
}

func (h *Host) command(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commandLimit)
	defer cancel()
	_, _ = fmt.Fprintf(h.log, "+ %s %s\n", name, strings.Join(args, " "))
	var said tail
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // no shell
	cmd.Dir, cmd.Env = "/", environment()
	cmd.Stdout = io.MultiWriter(h.log, &said)
	cmd.Stderr = cmd.Stdout
	// It is not to end with this program, but on its own.
	cmd.SysProcAttr = &unix.SysProcAttr{Setpgid: true}
	if err := cmd.Run(); err != nil {
		return &commandError{name: name, err: err, said: said.String()}
	}
	return nil
}

// commandError is a command that failed, and the last of what it said.
type commandError struct {
	name, said string
	err        error
}

func (e *commandError) Unwrap() error { return e.err }

func (e *commandError) Error() string {
	lines := strings.Split(e.said, "\n")
	last := strings.Join(lines[max(len(lines)-3, 0):], " ")
	return fmt.Sprintf("%s failed (%v): %s See %s", e.name, e.err, strings.ToValidUTF8(last[max(len(last)-400, 0):], ""), state.Log)
}

func output(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // no shell
	cmd.Dir, cmd.Env = "/", environment()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			err = fmt.Errorf("%s: %w", said, err)
		}
	}
	return string(out), err
}

// tail keeps the last lines of what a command said.
type tail struct{ b []byte }

const tailSize = 16 << 10

func (t *tail) Write(b []byte) (int, error) {
	t.b = append(t.b, b...)
	if len(t.b) > 2*tailSize {
		t.b = slices.Clone(t.b[len(t.b)-tailSize:])
	}
	return len(b), nil
}

func (t *tail) String() string {
	b := t.b[max(len(t.b)-tailSize, 0):]
	return strings.TrimSpace(strings.ToValidUTF8(string(b), ""))
}
