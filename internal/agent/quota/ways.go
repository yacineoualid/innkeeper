// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"context"
	"crypto/sha256"
	_ "embed" // the scripts
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

//go:embed fit.sh
var fitScript string

//go:embed hook-initramfs.sh
var initramfsHook string

//go:embed dracut-setup.sh
var dracutSetup string

// way is how a server gets its quotas at the next start. set prepares it for
// them to be on or off; on says how they are now. A way that is asked for
// nothing on a server that has nothing changes nothing.
type way interface {
	set(ctx context.Context, want, on bool) error
}

// way finds the one for this server, or says why there is none.
func (h *Host) way(ctx context.Context, m mount) (way, string, error) {
	switch {
	case m.fs != "ext4" && m.fs != "xfs":
		return nil, fmt.Sprintf("The projects' files are on a file system of the kind %s. Quotas need ext4 or XFS.", m.fs), nil
	case h.exists("/run/systemd/container") || h.exists("/run/.containerenv"):
		return nil, "This server is a container: its kernel and its disk are those of the machine it runs on.", nil
	}
	ubuntu, dracut := h.exists("/usr/share/initramfs-tools/hook-functions"), h.exists("/usr/lib/dracut/modules.d")
	if m.fs == "xfs" {
		switch {
		case m.point != "/":
			return h.fstab(m)
		case h.exists("/usr/sbin/grubby"):
			return grubby{h}, "", nil
		case h.exists("/usr/sbin/update-grub"):
			return updateGrub{h}, "", nil
		}
		return nil, "How this server starts is not known: Innkeeper found neither grubby nor update-grub, to add an option for the kernel.", nil
	}
	if !h.exists("/proc/sys/fs/quota") {
		return nil, "This server's kernel was built without quotas.", nil
	}
	small, err := h.smallInodes(ctx, m)
	if err != nil {
		return nil, "", err
	}
	switch {
	case small:
		return nil, "This ext4 file system was made with inodes of 128 bytes, which have no room for quotas of projects.", nil
	case m.point != "/":
		return unit{h, m}, "", nil
	case ubuntu && !h.exists("/run/initramfs"):
		return nil, "This server starts without an initramfs, in which its disk would be prepared.", nil
	case ubuntu:
		return initramfsTools{h}, "", nil
	case dracut:
		return dracutModule{h}, "", nil
	}
	return nil, "How this server starts is not known: Innkeeper found neither initramfs-tools nor dracut.", nil
}

// smallInodes says whether an ext4 file system's inodes are too small.
func (h *Host) smallInodes(ctx context.Context, m mount) (bool, error) {
	out, err := h.Output(ctx, "tune2fs", "-l", m.block())
	if err != nil {
		return false, fmt.Errorf("read the file system: %w", err)
	}
	for line := range strings.Lines(out) {
		if v, ok := strings.CutPrefix(line, "Inode size:"); ok {
			return strings.TrimSpace(v) == "128", nil
		}
	}
	return false, nil
}

// fit returns the script, with what follows its functions.
func fit(want bool, then string) string {
	return strings.Replace(fitScript, "@WANT@", onOff(want), 1) + "\n" + then
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// files are what a way writes, by path; a nil body removes a file.
type files map[string][]byte

// put writes files whose mode is mode, and says whether anything changed.
func (h *Host) put(f files, mode os.FileMode) (bool, error) {
	changed := false
	for name, body := range f {
		p := h.path(name)
		was, err := os.ReadFile(p) //nolint:gosec // the agent's own files
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return changed, err
		}
		switch {
		case body == nil && err == nil:
			if err := os.Remove(p); err != nil {
				return changed, err
			}
		case body == nil || err == nil && string(was) == string(body):
			continue
		default:
			if err := sysfile.MkdirAll(filepath.Dir(p)); err != nil {
				return changed, err
			}
			if err := sysfile.Write(p, body, mode); err != nil {
				return changed, err
			}
		}
		changed = true
	}
	return changed, nil
}

func (h *Host) any(f files) bool {
	for name := range f {
		if h.exists(name) {
			return true
		}
	}
	return false
}

// rebuilt does work, such as building the initramfs again, unless it was done
// for the same files and kernels before. It is done again after it failed, or
// was cut short.
func (h *Host) rebuilt(f files, kernels []kernel, work func() error) error {
	sum := sha256.New()
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(sum, "%s\x00%s\x00", name, f[name])
	}
	for _, k := range kernels {
		fmt.Fprintf(sum, "%s %t\x00", k.version, k.can)
	}
	const mark = stateDir + "/built"
	want := hex.EncodeToString(sum.Sum(nil)) + "\n"
	if was, err := os.ReadFile(h.path(mark)); err == nil && string(was) == want { //nolint:gosec // the agent's own file
		return nil
	}
	if err := work(); err != nil {
		return err
	}
	if err := sysfile.MkdirAll(h.path(stateDir)); err != nil {
		return err
	}
	return sysfile.Write(h.path(mark), []byte(want), 0o644)
}

// gone returns the files of a way that is not wanted any longer: they go once
// the quotas are off.
func gone(f files, want, on bool) files {
	if want || on {
		return f
	}
	out := files{}
	for name := range f {
		out[name] = nil
	}
	return out
}

// initramfsTools is for ext4 as the root file system on Ubuntu.
type initramfsTools struct{ h *Host }

func (w initramfsTools) set(ctx context.Context, want, on bool) error {
	script := fit(want, `# shellcheck disable=SC1091 # it is there where this runs
. /scripts/functions
ik_fit "$(resolve_device "$ROOT")"
exit 0
`)
	script = strings.Replace(script, "\n", "\nif [ \"$1\" = prereqs ]; then exit 0; fi\n", 1)
	f := files{
		"/etc/initramfs-tools/hooks/innkeeper-quota":                  []byte(initramfsHook),
		"/etc/initramfs-tools/scripts/local-premount/innkeeper-quota": []byte(script),
	}
	if !want && !on && !w.h.any(f) {
		return nil
	}
	if want {
		if err := w.h.modules(ctx); err != nil {
			return err
		}
	}
	f = gone(f, want, on)
	if _, err := w.h.put(f, 0o755); err != nil {
		return err
	}
	kernels, err := w.h.kernels()
	if err != nil {
		return err
	}
	return w.h.rebuilt(f, kernels, func() error { return w.h.Run.Run(ctx, nil, "update-initramfs", "-u", "-k", "all") })
}

// modules installs the kernel's module for quotas where it is missing. Ubuntu
// has it in a package of its own up to kernel 6.17, which its images for
// virtual servers leave out. The one that starts by default must have it.
func (h *Host) modules(ctx context.Context) error {
	kernels, err := h.kernels()
	if err != nil {
		return err
	}
	noninteractive := []string{"DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l"}
	var last error
	updated := false
	for _, k := range kernels {
		if k.can {
			continue
		}
		install := func() error {
			return h.Run.Run(ctx, noninteractive, "apt-get", "install", "-y", "-q", "--no-install-recommends", "-o", "Dpkg::Options::=--force-confold", "linux-modules-extra-"+k.version)
		}
		if last = install(); last != nil && !updated {
			updated = true
			if err := h.Run.Run(ctx, noninteractive, "apt-get", "update", "-q"); err != nil {
				return err
			}
			last = install()
		}
	}
	if kernels, err = h.kernels(); err != nil {
		return err
	}
	if len(kernels) == 0 {
		return errors.New("no kernel was found in /boot")
	}
	if newest := kernels[len(kernels)-1]; !newest.can {
		if last == nil {
			last = errors.New("the package linux-modules-extra-" + newest.version + " does not have it")
		}
		return fmt.Errorf("the kernel %s, which starts next, cannot do quotas, as its module quota_v2 is missing: %w", newest.version, last)
	}
	return nil
}

// dracutModule is for ext4 as the root file system on AlmaLinux.
type dracutModule struct{ h *Host }

func (w dracutModule) set(ctx context.Context, want, on bool) error {
	const dir = "/usr/lib/dracut/modules.d/95innkeeper-quota/"
	f := files{
		dir + "module-setup.sh": []byte(dracutSetup),
		// dracut reads the script into its own shell, which must go on.
		dir + "innkeeper-quota.sh": []byte(fit(want, "# shellcheck disable=SC2154 # dracut sets it\n(ik_fit \"${root#block:}\")\n")),
	}
	if !want && !on && !w.h.any(f) {
		return nil
	}
	f = gone(f, want, on)
	if _, err := w.h.put(f, 0o755); err != nil {
		return err
	}
	if !want && !on {
		_ = os.Remove(w.h.path(dir)) // empty now
	}
	kernels, err := w.h.kernels()
	if err != nil {
		return err
	}
	return w.h.rebuilt(f, kernels, func() error { return w.h.Run.Run(ctx, nil, "dracut", "--force", "--regenerate-all") })
}

// unit is for ext4 on a disk of the homes' own: a service does it before the
// disk is mounted.
type unit struct {
	h *Host
	m mount
}

func (w unit) set(ctx context.Context, want, on bool) error {
	const service, script = "/etc/systemd/system/innkeeper-quota.service", stateDir + "/fit.sh"
	f := files{service: nil, script: nil}
	if !want && !on && !w.h.any(f) {
		return nil
	}
	if want {
		if w.h.exists("/usr/share/initramfs-tools/hook-functions") { // Ubuntu
			if err := w.h.modules(ctx); err != nil {
				return err
			}
		}
	}
	if !want && !on {
		if err := w.h.Run.Run(ctx, nil, "systemctl", "disable", filepath.Base(service)); err != nil {
			return err
		}
	} else {
		escaped, err := w.h.Output(ctx, "systemd-escape", "--path", "--suffix=mount", w.m.point)
		if err != nil {
			return err
		}
		mountUnit := strings.TrimSpace(escaped)
		dev, err := w.disk(ctx, mountUnit)
		if err != nil {
			return err
		}
		if escaped, err = w.h.Output(ctx, "systemd-escape", "--path", dev); err != nil {
			return err
		}
		disk := strings.TrimSpace(escaped)
		f[script] = []byte(fit(want, "ik_fit '"+dev+"'\nexit 0\n"))
		f[service] = []byte(`# Written by innkeeper-agent (ADR-0031). Changes here are overwritten.
[Unit]
Description=Innkeeper: disk quotas of ` + w.m.point + `
DefaultDependencies=no
Requires=` + disk + `.device
After=` + disk + `.device systemd-remount-fs.service
Before=systemd-fsck@` + disk + `.service ` + mountUnit + `
Conflicts=shutdown.target
Before=shutdown.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/bin/sh ` + script + `

[Install]
WantedBy=` + mountUnit + `
`)
	}
	changed, err := w.h.put(f, 0o644)
	if err != nil || !changed {
		return err
	}
	if err := w.h.Run.Run(ctx, nil, "systemctl", "daemon-reload"); err != nil || f[service] == nil {
		return err
	}
	return w.h.Run.Run(ctx, nil, "systemctl", "enable", filepath.Base(service))
}

// disk is the name of the disk by which its mount was set up. systemd checks the
// disk under that name before, which must wait: only one program may work on it.
// Once it is mounted, systemd gives the kernel's name as well.
func (w unit) disk(ctx context.Context, mountUnit string) (string, error) {
	show := func(property string) (string, error) {
		out, err := w.h.Output(ctx, "systemctl", "show", "--property="+property, "--value", mountUnit)
		return strings.TrimSpace(out), err
	}
	name, err := show("FragmentPath")
	if err != nil {
		return "", err
	}
	if name != "" {
		b, err := os.ReadFile(w.h.path(name))
		if err != nil {
			return "", err
		}
		for line := range strings.Lines(string(b)) {
			if what, ok := strings.CutPrefix(strings.TrimSpace(line), "What=/dev/"); ok {
				return "/dev/" + strings.ReplaceAll(what, "%%", "%"), nil
			}
		}
	}
	dev, err := show("What")
	if err == nil && !strings.HasPrefix(dev, "/dev/") {
		err = fmt.Errorf("systemd does not know which disk %s is on", w.m.point)
	}
	return dev, err
}

// flags adds quotas to mount options, or takes them away.
func flags(have string, want bool) string {
	var out []string
	for o := range strings.SplitSeq(have, ",") {
		if o != "" && o != option {
			out = append(out, o)
		}
	}
	if want {
		out = append(out, option)
	}
	return strings.Join(out, ",")
}

const rootFlags = "rootflags="

// rootFlagsOf returns the options for the root file system on a kernel's
// command line.
func rootFlagsOf(line string) string {
	have := ""
	for arg := range strings.FieldsSeq(line) {
		if v, ok := strings.CutPrefix(strings.Trim(arg, `"`), rootFlags); ok {
			have = v
		}
	}
	return have
}

// grubby is for XFS as the root file system on AlmaLinux.
type grubby struct{ h *Host }

func (w grubby) set(ctx context.Context, want, _ bool) error {
	out, err := w.h.Output(ctx, "grubby", "--info=ALL")
	if err != nil {
		return err
	}
	kernel := ""
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "kernel="); ok {
			kernel = strings.Trim(v, `"`)
			continue
		}
		args, ok := strings.CutPrefix(line, "args=")
		if !ok || kernel == "" {
			continue
		}
		have := rootFlagsOf(args)
		should := flags(have, want)
		if have == should {
			continue
		}
		change := "--args=" + rootFlags + should
		if should == "" {
			change = "--remove-args=" + rootFlags + have
		}
		if err := w.h.Run.Run(ctx, nil, "grubby", "--update-kernel="+kernel, change); err != nil {
			return err
		}
	}
	return nil
}

// updateGrub is for XFS as the root file system on Ubuntu.
type updateGrub struct{ h *Host }

func (w updateGrub) set(ctx context.Context, want, on bool) error {
	const name = "/etc/default/grub.d/90-innkeeper-quota.cfg"
	f := files{name: nil}
	if want {
		line, err := os.ReadFile(w.h.path("/proc/cmdline"))
		if err != nil {
			return err
		}
		// The last of several is the one that counts.
		f[name] = []byte("# Written by innkeeper-agent (ADR-0031). Changes here are overwritten.\n" +
			`GRUB_CMDLINE_LINUX="$GRUB_CMDLINE_LINUX ` + rootFlags + flags(rootFlagsOf(string(line)), true) + "\"\n")
	} else if !on && !w.h.any(f) {
		return nil
	}
	if _, err := w.h.put(f, 0o644); err != nil {
		return err
	}
	return w.h.rebuilt(f, nil, func() error { return w.h.Run.Run(ctx, nil, "update-grub") })
}

// fstabLine is for XFS on a disk of the homes' own.
type fstabLine struct {
	h     *Host
	point string
}

func (h *Host) fstab(m mount) (way, string, error) {
	b, err := os.ReadFile(h.path("/etc/fstab"))
	if err != nil {
		return nil, "", err
	}
	if _, found := editFstab(string(b), m.point, true); !found {
		return nil, fmt.Sprintf("The disk at %s is not in /etc/fstab, where the option for quotas would go.", m.point), nil
	}
	return fstabLine{h, m.point}, "", nil
}

func (w fstabLine) set(ctx context.Context, want, _ bool) error {
	name := w.h.path("/etc/fstab")
	b, err := os.ReadFile(name) //nolint:gosec // a fixed file
	if err != nil {
		return err
	}
	text, found := editFstab(string(b), w.point, want)
	if !found || text == string(b) {
		return nil
	}
	if err := sysfile.Write(name, []byte(text), 0o644); err != nil {
		return err
	}
	return w.h.Run.Run(ctx, nil, "systemctl", "daemon-reload")
}

// editFstab changes the options of the line for a mount point, and leaves all
// else as it is.
func editFstab(text, point string, want bool) (string, bool) {
	found := false
	var out strings.Builder
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) >= 4 && !strings.HasPrefix(f[0], "#") && unescape(f[1]) == point {
			found = true
			if should := flags(f[3], want); should != f[3] {
				if should == "" {
					should = "defaults"
				}
				// The fourth field, wherever it stands.
				rest := line
				for range 3 {
					rest = strings.TrimLeft(rest, " \t")
					rest = rest[strings.IndexAny(rest, " \t"):]
				}
				rest = strings.TrimLeft(rest, " \t")
				line = line[:len(line)-len(rest)] + should + rest[len(f[3]):]
			}
		}
		out.WriteString(line)
	}
	return out.String(), found
}
