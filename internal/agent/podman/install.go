// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/policy"
	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
)

// seccompSource is the filter of system calls that Podman ships.
const seccompSource = "/usr/share/containers/seccomp.json"

// Host installs Podman and keeps its configuration, the same for every
// project.
type Host struct {
	// Root is where the file system starts: "/" on a server, a temporary
	// directory in tests.
	Root string
	// Ubuntu is whether the server is of Ubuntu's family, and else of Red
	// Hat's.
	Ubuntu bool
	// Install runs the package manager and SELinux's tools.
	Install webstack.Runner
	// SELinux is whether it is on.
	SELinux bool
	// Version is podman --version; nil asks Podman.
	Version func(ctx context.Context) (string, error)

	mu sync.Mutex
	// dns is the name server that containers must be told of, if any.
	dns string
}

// DNS returns the name server that containers must be told of, or "". It is
// the one of Podman's network helper, which asks whatever the server asks.
// Left to itself, Podman lists Google's where the server's own is on loopback,
// as systemd-resolved's is: 4 lists no others, and 5 lists them after the
// helper's, where an Alpine image still asks them all at once.
func (h *Host) DNS(ctx context.Context) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dns == "" {
		out, err := h.version(ctx)
		if err != nil {
			return "", err
		}
		h.dns = dnsOf(out)
	}
	if h.dns == podmanKnows {
		return "", nil
	}
	return h.dns, nil
}

const (
	podmanKnows = "podman"
	// slirpDNS is slirp4netns's name server, which Podman 4 uses.
	slirpDNS = "10.0.2.3"
	// pastaDNS is the one that Podman has pasta answer at, since 5.3.
	pastaDNS = "169.254.1.1"
	// pastaServer is the address by which Podman has pasta lead to the server itself,
	// since 5.3.
	pastaServer = "169.254.1.2"
)

// slirpNetwork is what slirp4netns has inside: the server's own addresses there cannot
// be reached by it.
var slirpNetwork = netip.MustParsePrefix("10.0.2.0/24")

// Server returns the address by which containers reach the server itself, out of its own
// ones; empty if there is none. It is not the loopback, which they do not see.
func (h *Host) Server(ctx context.Context, own []netip.Addr) (string, error) {
	dns, err := h.DNS(ctx)
	if err != nil {
		return "", err
	}
	if dns == pastaDNS {
		return pastaServer, nil
	}
	best := netip.Addr{}
	for _, a := range own {
		if a = a.Unmap(); !a.Is4() || !a.IsGlobalUnicast() || slirpNetwork.Contains(a) {
			continue
		}
		if !best.IsValid() || best.IsPrivate() && !a.IsPrivate() {
			best = a
		}
	}
	if !best.IsValid() {
		return "", nil
	}
	return best.String(), nil
}

// dnsOf reads podman --version, such as "podman version 4.9.3".
func dnsOf(version string) string {
	f := strings.Fields(version)
	if len(f) == 0 {
		return podmanKnows
	}
	var major, minor int
	if n, _ := fmt.Sscanf(f[len(f)-1], "%d.%d", &major, &minor); n != 2 {
		return podmanKnows
	}
	switch {
	case major == 4:
		return slirpDNS
	case major > 5 || major == 5 && minor >= 3:
		return pastaDNS
	}
	return podmanKnows
}

func (h *Host) version(ctx context.Context) (string, error) {
	if h.Version != nil {
		return h.Version(ctx)
	}
	out, err := exec.CommandContext(ctx, Program, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("podman --version: %w", err)
	}
	return string(out), nil
}

func (h *Host) path(name string) string { return filepath.Join(h.Root, name) }

// packages are those of a family. Podman comes from the distribution, which
// also keeps it up to date (ADR-0026, Q3).
func (h *Host) packages() []string {
	if h.Ubuntu {
		return []string{"podman", "crun", "catatonit", "uidmap", "slirp4netns", "netavark"}
	}
	p := []string{"podman", "crun"}
	if h.SELinux {
		p = append(p, "policycoreutils-python-utils") // semanage
	}
	return p
}

// pausePrograms are where catatonit is: it runs --init, and holds a
// project's network.
var pausePrograms = []string{"/usr/libexec/podman/catatonit", "/usr/bin/catatonit"}

// Ensure installs Podman if it is missing, and writes its configuration.
func (h *Host) Ensure(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.has(Program) || !h.has(seccompSource) || h.pause() == "" {
		if err := h.install(ctx); err != nil {
			return err
		}
	}
	// systemd runs Podman, and its output comes back over a pipe.
	if err := (policy.Policy{Root: h.Root}).Ensure(ctx); err != nil {
		return err
	}
	pause := h.pause()
	if pause == "" {
		return errors.New("podman's packages are installed, but catatonit is not there")
	}
	program, err := os.ReadFile(h.path(pause)) //nolint:gosec // a fixed path
	if err != nil {
		return err
	}
	source, err := os.ReadFile(h.path(seccompSource)) //nolint:gosec // a fixed path
	if err != nil {
		return err
	}
	filter, err := seccomp(source)
	if err != nil {
		return fmt.Errorf("%s: %w", seccompSource, err)
	}
	for _, f := range []struct {
		name string
		body []byte
		mode fs.FileMode
	}{
		{ConfigDir + "/seccomp.json", filter, 0o644},
		{ConfigDir + "/containers.conf", []byte(containersConf), 0o644},
		{ConfigDir + "/storage.conf", []byte(storageConf), 0o644},
		{pauseDir + "/pause", program, 0o755},
	} {
		if _, err := h.write(f.name, f.body, f.mode); err != nil {
			return err
		}
	}
	return nil
}

func (h *Host) install(ctx context.Context) error {
	pkgs := h.packages()
	if h.Ubuntu {
		env := []string{"DEBIAN_FRONTEND=noninteractive"}
		if err := h.Install.Run(ctx, env, "apt-get", "update", "-q"); err != nil {
			return err
		}
		return h.Install.Run(ctx, env, "apt-get", append([]string{"install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold"}, pkgs...)...)
	}
	return h.Install.Run(ctx, nil, "dnf", append([]string{"install", "-y", "-q", "--setopt=install_weak_deps=False"}, pkgs...)...)
}

func (h *Host) has(name string) bool {
	_, err := os.Stat(h.path(name))
	return err == nil
}

func (h *Host) pause() string {
	for _, p := range pausePrograms {
		if h.has(p) {
			return p
		}
	}
	return ""
}

// containersConf is Podman's configuration. The limits on processes are the
// project's, and a service's own.
const containersConf = `# Written by innkeeper-agent (ADR-0026). Changes here are overwritten.
[containers]
log_driver = "journald"
pids_limit = 0
seccomp_profile = "` + ConfigDir + `/seccomp.json"

[engine]
cgroup_manager = "cgroupfs"
events_logger = "none"
runtime = "crun"
`

const storageConf = `# Written by innkeeper-agent (ADR-0026). Changes here are overwritten.
[storage]
driver = "overlay"
`

// newNamespaces are clone's flags for the namespaces that it can make.
const newNamespaces = unix.CLONE_NEWNS | unix.CLONE_NEWCGROUP | unix.CLONE_NEWUTS | unix.CLONE_NEWIPC |
	unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWNET

// seccomp is Podman's filter without two things that it allows:
//
//   - the system calls that make a FIFO or a device: a server's program that
//     opens a FIFO waits for ever (ADR-0005);
//   - namespaces inside the container. In a user namespace of its own a
//     process has every capability, and with them reaches much more of the
//     kernel. Docker's filter refuses them too, so images do without.
func seccomp(source []byte) ([]byte, error) {
	var profile map[string]json.RawMessage
	if err := json.Unmarshal(source, &profile); err != nil {
		return nil, err
	}
	var rules []map[string]any
	if err := json.Unmarshal(profile["syscalls"], &rules); err != nil {
		return nil, fmt.Errorf("its system calls: %w", err)
	}
	refuse := []string{"mknod", "mknodat", "unshare", "setns"}
	drop := append([]string{"clone", "clone3"}, refuse...)
	kept := rules[:0]
	for _, r := range rules {
		names, _ := r["names"].([]any)
		left := slices.DeleteFunc(names, func(n any) bool { s, _ := n.(string); return slices.Contains(drop, s) })
		if len(left) == 0 {
			continue
		}
		r["names"] = left
		kept = append(kept, r)
	}
	if len(kept) == 0 {
		return nil, errors.New("it allows nothing")
	}
	rule := func(action string, errno unix.Errno, args []any, names ...string) {
		r := map[string]any{"names": names, "action": action, "args": args, "includes": map[string]any{}, "excludes": map[string]any{}}
		if errno != 0 {
			r["errnoRet"] = int(errno)
		}
		kept = append(kept, r)
	}
	rule("SCMP_ACT_ERRNO", unix.EPERM, []any{}, refuse...)
	rule("SCMP_ACT_ALLOW", 0, []any{
		map[string]any{"index": 0, "value": newNamespaces, "valueTwo": 0, "op": "SCMP_CMP_MASKED_EQ"},
	}, "clone")
	// The filter cannot see clone3's flags. C libraries use clone where the
	// kernel does not know clone3.
	rule("SCMP_ACT_ERRNO", unix.ENOSYS, []any{}, "clone3")
	b, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	profile["syscalls"] = b
	return json.Marshal(profile)
}

// EnsureAccount makes an account's folders, the files that its Podman sees
// in place of the server's, and the unit that holds its network. It reports
// whether the unit, or what it sees, changed.
func (h *Host) EnsureAccount(ctx context.Context, a Account) (changed bool, err error) {
	for _, d := range []struct {
		path string
		mode fs.FileMode
		uid  int
	}{
		{filepath.Dir(StoreDir), 0o711, 0},
		{StoreDir, 0o711, 0},
		{a.store(), 0o700, int(a.UID)},
		{a.store() + "/tmp", 0o700, int(a.UID)},
		{RunDir, 0o711, 0},
		{a.run(), 0o700, int(a.UID)},
	} {
		made, err := h.folder(d.path, d.mode, d.uid)
		if err != nil {
			return false, err
		}
		if made && d.path == a.store() && h.SELinux {
			if err := h.label(ctx, a); err != nil {
				return false, err
			}
		}
	}
	for name, body := range map[string]string{
		a.config("passwd"):             fmt.Sprintf("root:x:0:0:root:/root:/sbin/nologin\n%s:x:%d:%d::%s:/sbin/nologin\nnobody:x:65534:65534::/:/sbin/nologin\n", a.Name, a.UID, a.UID, a.store()),
		a.config("group"):              fmt.Sprintf("root:x:0:\n%s:x:%d:\nnogroup:x:65534:\n", a.Name, a.UID),
		a.config("subid"):              fmt.Sprintf("%s:%d:%d\n", a.Name, a.IDBase, a.IDCount),
		unitDir + "/" + a.HolderUnit(): holderUnit(a),
		// For the next start of the server, before the units.
		tmpfilesDir + "/innkeeper-containers-" + a.Name + ".conf": fmt.Sprintf(
			"# Written by innkeeper-agent (ADR-0026).\nd %s 0711 root root -\nd %s 0700 %d %d -\n", RunDir, a.run(), a.UID, a.UID),
	} {
		c, err := h.write(name, []byte(body), 0o644)
		if err != nil {
			return false, err
		}
		changed = changed || c
	}
	linked, err := h.enable(a.HolderUnit())
	return changed || linked, err
}

// label has SELinux treat the account's storage as Podman's usual one.
func (h *Host) label(ctx context.Context, a Account) error {
	store := a.store() + "/.local/share/containers"
	if err := os.MkdirAll(h.path(store), 0o700); err != nil {
		return err
	}
	for d := store; d != a.store(); d = filepath.Dir(d) {
		if err := chown(h.path(d), int(a.UID), int(a.UID)); err != nil {
			return err
		}
	}
	err := h.Install.Run(ctx, nil, "semanage", "fcontext", "-a", "-e", "/var/lib/containers", store)
	if err != nil && !strings.Contains(err.Error(), "already") {
		return err
	}
	return h.Install.Run(ctx, nil, "restorecon", "-R", store)
}

// folder makes a folder with a mode and an owner, and reports whether it was
// missing.
func (h *Host) folder(name string, mode fs.FileMode, uid int) (made bool, err error) {
	p := h.path(name)
	if err := sysfile.MkdirAll(filepath.Dir(p)); err != nil {
		return false, err
	}
	if err := os.Mkdir(p, mode); err == nil {
		made = true
	} else if !errors.Is(err, fs.ErrExist) {
		return false, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return false, err
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("%s is not a folder", name)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && !made && os.Geteuid() == 0 && int(st.Uid) != uid {
		return false, fmt.Errorf("%s belongs to the user with UID %d", name, st.Uid)
	}
	if made || fi.Mode().Perm() != mode {
		if err := chown(p, uid, uid); err != nil {
			return false, err
		}
		if err := os.Chmod(p, mode); err != nil {
			return false, err
		}
	}
	return made, nil
}

// write writes a file unless it is as it should be, and reports whether it
// did.
func (h *Host) write(name string, body []byte, mode fs.FileMode) (bool, error) {
	p := h.path(name)
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, body) { //nolint:gosec // a path the agent builds
		return false, nil
	}
	return true, sysfile.Write(p, body, mode)
}

// enable has a unit start with the server, and reports whether it did not.
func (h *Host) enable(unit string) (bool, error) {
	link, target := h.path(wantsDir+"/"+unit), unitDir+"/"+unit
	if t, err := os.Readlink(link); err == nil && t == target {
		return false, nil
	}
	if err := sysfile.MkdirAll(filepath.Dir(link)); err != nil {
		return false, err
	}
	_ = os.Remove(link)
	return true, os.Symlink(target, link)
}

// Disable has a unit no longer start with the server, and reports whether it
// did.
func (h *Host) Disable(unit string) (bool, error) { return h.remove(wantsDir + "/" + unit) }

// remove removes a file and reports whether it was there.
func (h *Host) remove(name string) (bool, error) {
	err := os.Remove(h.path(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// RemoveUnit removes a unit's files and reports whether any was there. The
// unit must be stopped.
func (h *Host) RemoveUnit(unit string) (bool, error) {
	link, err := h.remove(wantsDir + "/" + unit)
	if err != nil {
		return false, err
	}
	file, err := h.remove(unitDir + "/" + unit)
	return link || file, err
}

// RemoveAccount removes everything of an account's Podman but its units,
// which must be gone: with the storage go its images and volumes.
func (h *Host) RemoveAccount(ctx context.Context, a Account) error {
	if a.Name == "" || strings.ContainsAny(a.Name, "/.") {
		return errors.New("not an account's name")
	}
	if h.SELinux {
		_ = h.Install.Run(ctx, nil, "semanage", "fcontext", "-d", "-e", "/var/lib/containers", a.store()+"/.local/share/containers")
	}
	if _, err := h.remove(tmpfilesDir + "/innkeeper-containers-" + a.Name + ".conf"); err != nil {
		return err
	}
	for _, d := range []string{a.store(), a.run(), filepath.Dir(a.config("passwd")), filepath.Join(AppsDir, a.Name)} {
		if err := os.RemoveAll(h.path(d)); err != nil {
			return err
		}
	}
	return nil
}

// Installed reports whether the account's Podman can run: it is installed,
// and the account has its storage.
func (h *Host) Installed(a Account) bool { return h.has(Program) && h.has(a.store()) }
