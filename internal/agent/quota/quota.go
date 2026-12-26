// SPDX-License-Identifier: AGPL-3.0-only

// Package quota gives a server disk quotas, so that its kernel holds each
// project to its disk space (ADR-0031). The file system that has the homes
// cannot get them while it is mounted: the package prepares the server, and
// they come on when it starts the next time.
package quota

import (
	"bufio"
	"bytes"
	"context"
	_ "embed" // the scripts
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

// Homes is where the projects' files are, those of their containers too.
const Homes = "/home"

const (
	// stateDir has what the agent keeps about the quotas.
	stateDir = "/etc/innkeeper/quota"
	// preparedFile says for what the server was prepared last, and during which
	// run of it.
	preparedFile = stateDir + "/prepared.json"
	// startFile is what the script says of a start at which something was
	// wrong.
	startFile = "/run/innkeeper-quota"

	option = "prjquota"
)

// Status is how it is with a server's quotas.
type Status struct {
	// On says that the kernel holds projects to their limits.
	On bool
	// Restart says that it is otherwise after the next start.
	Restart bool
	// FileSystem and Mount are those of the homes.
	FileSystem, Mount string
	// Impossible is why the server cannot have quotas.
	Impossible string
	// KernelsWithout are installed kernels that cannot do them.
	KernelsWithout []string
	// LastStart is why they did not come on when the server last started.
	LastStart string
	// Boot is another one each time that the server starts.
	Boot string
}

// Runner runs a system command, with env added to the agent's own environment.
// webstack.ExecRunner is one; tests use a fake.
type Runner interface {
	Run(ctx context.Context, env []string, name string, args ...string) error
}

// Host is a server.
type Host struct {
	// Root is where its file system starts: "/", or a test's folder.
	Root string
	Run  Runner
	// Output runs a command and returns what it prints.
	Output func(ctx context.Context, name string, args ...string) (string, error)
	// Enforce has the kernel hold projects on an ext4 file system to their
	// limits, and says whether it does. It takes the device.
	Enforce func(dev string) (bool, error)
}

// NewHost returns the Host of a real server.
func NewHost(run Runner) *Host {
	return &Host{Root: "/", Run: run, Enforce: enforce, Output: func(ctx context.Context, name string, args ...string) (string, error) {
		var out, bad bytes.Buffer
		cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // fixed programs from this package
		cmd.Stdout, cmd.Stderr = &out, &bad
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(bad.String()))
		}
		return out.String(), nil
	}}
}

func (h *Host) path(p string) string { return filepath.Join(h.Root, p) }

func (h *Host) exists(p string) bool {
	_, err := os.Stat(h.path(p))
	return err == nil
}

// Ensure prepares the server for quotas that are on or off, and says how it is
// with them. It changes nothing on a server that has none and shall have none.
func (h *Host) Ensure(ctx context.Context, want bool) (Status, error) {
	m, err := h.homes()
	if err != nil {
		return Status{}, err
	}
	st := Status{FileSystem: m.fs, Mount: m.point}
	boot, err := os.ReadFile(h.path("/proc/sys/kernel/random/boot_id"))
	if err != nil {
		return st, err
	}
	st.Boot = strings.TrimSpace(string(boot))
	if st.On, err = h.on(m); err != nil {
		return st, err
	}
	way, why, err := h.way(ctx, m)
	if err != nil {
		return st, err
	}
	if why != "" {
		if !st.On { // else somebody else turned them on, which is as good
			st.Impossible = why
		}
		return st, nil
	}
	if err := way.set(ctx, want, st.On); err != nil {
		return st, err
	}
	if m.fs == "ext4" && want {
		if st.KernelsWithout, err = h.without(); err != nil {
			return st, err
		}
	}
	if st.Restart = st.On != want; st.Restart {
		st.LastStart, err = h.lastStart(prepared{On: want, Boot: st.Boot})
	}
	return st, err
}

// prepared is what preparedFile has.
type prepared struct {
	On   bool   `json:"on"`
	Boot string `json:"boot"`
}

// lastStart says why the quotas are not as they should be since the server
// started, if it did so after it was prepared.
func (h *Host) lastStart(now prepared) (string, error) {
	var was prepared
	b, err := os.ReadFile(h.path(preparedFile))
	if err == nil {
		err = json.Unmarshal(b, &was)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		was = prepared{} // it is written again
	}
	if err == nil && was.On == now.On {
		if was.Boot == now.Boot {
			return "", nil
		}
		said, err := os.ReadFile(h.path(startFile))
		switch text := strings.TrimSpace(string(said)); {
		case errors.Is(err, fs.ErrNotExist) || text == "":
			return "The server started again, and its kernel left them as they were.", nil
		case err != nil:
			return "", err
		case text == "module":
			return "The kernel that started cannot do quotas: it has no module quota_v2.", nil
		default:
			return "At the start of the server: " + text, nil
		}
	}
	if b, err = json.Marshal(now); err != nil {
		return "", err
	}
	if err := sysfile.MkdirAll(h.path(stateDir)); err != nil {
		return "", err
	}
	return "", sysfile.Write(h.path(preparedFile), append(b, '\n'), 0o644)
}

// mount is a mounted file system.
type mount struct {
	// id is the device's number, such as 252:1, and dev its name.
	id, dev   string
	point, fs string
	// super are the file system's own options.
	super []string
}

func (m mount) block() string { return "/dev/block/" + m.id }

// homes finds the file system that has the homes.
func (h *Host) homes() (mount, error) {
	b, err := os.ReadFile(h.path("/proc/self/mountinfo"))
	if err != nil {
		return mount{}, err
	}
	var best mount
	for line := range strings.Lines(string(b)) {
		// 26 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw,errors=remount-ro
		f := strings.Fields(line)
		i := slices.Index(f, "-")
		if len(f) < 6 || i < 0 || len(f) < i+4 {
			continue
		}
		point := unescape(f[4])
		if point != "/" && point != Homes && !strings.HasPrefix(Homes, point+"/") {
			continue
		}
		// The last one that is mounted at a place hides those before it.
		if len(point) >= len(best.point) {
			best = mount{id: f[2], dev: unescape(f[i+2]), point: point, fs: f[i+1], super: strings.Split(f[i+3], ",")}
		}
	}
	if best.point == "" {
		return mount{}, errors.New("no file system that has " + Homes + " is mounted")
	}
	return best, nil
}

// unescape reads a path as mountinfo has it, with \040 for a space.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// on says whether the kernel holds projects to their limits. On ext4 it only
// counts after a start of the server, until it is told to enforce them too.
func (h *Host) on(m mount) (bool, error) {
	switch m.fs {
	case "xfs":
		return slices.Contains(m.super, option), nil
	case "ext4":
		return h.Enforce(m.block())
	}
	return false, nil
}

// enforce makes the kernel's quotactl call for ext4's project quotas.
func enforce(dev string) (bool, error) {
	const (
		quotaOn = 0x800002 // Q_QUOTAON
		project = 2        // PRJQUOTA
		format  = 4        // QFMT_VFS_V1
	)
	// Below, the kernel says the same of a device that is not there.
	if _, err := os.Stat(dev); err != nil {
		return false, err
	}
	name, err := unix.BytePtrFromString(dev)
	if err != nil {
		return false, err
	}
	none, err := unix.BytePtrFromString("")
	if err != nil {
		return false, err
	}
	_, _, no := unix.Syscall6(unix.SYS_QUOTACTL, quotaOn<<8|project, uintptr(unsafe.Pointer(name)), format, uintptr(unsafe.Pointer(none)), 0, 0) //nolint:gosec // the kernel only reads the names
	switch no {
	case 0, unix.EBUSY, unix.EEXIST: // these two: it does so already
		return true, nil
	case unix.EINVAL, unix.ESRCH, unix.ENOSYS, unix.ENOTSUP, unix.ENOENT:
		// It does not even count. ENOENT: it looked for a file with quotas, as
		// ext4 had them once.
		return false, nil
	}
	return false, fmt.Errorf("ask the kernel to enforce the quotas on %s: %w", dev, no)
}

// kernel is an installed kernel.
type kernel struct {
	version string
	// can says that it can do quotas on ext4.
	can bool
}

// kernels returns the installed kernels, the newest last: that is the one that
// starts by default.
func (h *Host) kernels() ([]kernel, error) {
	dirs, err := os.ReadDir(h.path("/lib/modules"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []kernel
	for _, d := range dirs {
		k := kernel{version: d.Name()}
		if !h.exists("/boot/vmlinuz-" + k.version) {
			continue // only its modules are left
		}
		found, err := filepath.Glob(h.path("/lib/modules/" + k.version + "/kernel/fs/quota/quota_v2.ko*"))
		if err != nil {
			return nil, err
		}
		k.can = len(found) > 0
		if !k.can {
			if k.can, err = h.builtIn(k.version); err != nil {
				return nil, err
			}
		}
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b kernel) int { return compareVersions(a.version, b.version) })
	return out, nil
}

func (h *Host) builtIn(version string) (bool, error) {
	f, err := os.Open(h.path("/lib/modules/" + version + "/modules.builtin"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	for s := bufio.NewScanner(f); s.Scan(); {
		if strings.HasSuffix(s.Text(), "/quota_v2.ko") {
			return true, nil
		}
	}
	return false, nil
}

// compareVersions compares versions such as 6.8.0-155-generic: numbers by their
// value, and the rest as text.
func compareVersions(a, b string) int {
	for a != "" && b != "" {
		na, nb := digits(a), digits(b)
		if na > 0 && nb > 0 {
			x, _ := strconv.ParseUint(a[:na], 10, 64)
			y, _ := strconv.ParseUint(b[:nb], 10, 64)
			if x != y {
				if x < y {
					return -1
				}
				return 1
			}
			a, b = a[na:], b[nb:]
			continue
		}
		if a[0] != b[0] {
			return strings.Compare(a[:1], b[:1])
		}
		a, b = a[1:], b[1:]
	}
	return strings.Compare(a, b)
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// without names the kernels that cannot do quotas.
func (h *Host) without() ([]string, error) {
	all, err := h.kernels()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, k := range all {
		if !k.can {
			out = append(out, k.version)
		}
	}
	return out, nil
}
