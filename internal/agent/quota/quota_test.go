// SPDX-License-Identifier: AGPL-3.0-only

package quota

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// server is a made-up one.
type server struct {
	*testing.T
	*Host
	ran []string
	// does is what a command does, by its beginning.
	does map[string]func() error
	// says is what a command prints.
	says map[string]string
	on   bool
}

func (s *server) Run(_ context.Context, _ []string, name string, args ...string) error {
	cmd := strings.Join(append([]string{name}, args...), " ")
	s.ran = append(s.ran, cmd)
	for prefix, do := range s.does {
		if strings.HasPrefix(cmd, prefix) {
			return do()
		}
	}
	return nil
}

func newServer(t *testing.T, mountinfo string) *server {
	s := &server{T: t, does: map[string]func() error{}, says: map[string]string{"tune2fs": "Filesystem features: extent quota\nInode size:	          256\n"}}
	s.Host = &Host{
		Root: t.TempDir(), Run: s,
		Enforce: func(dev string) (bool, error) {
			if dev != "/dev/block/252:1" && dev != "/dev/block/252:16" {
				t.Errorf("asked about %s", dev)
			}
			return s.on, nil
		},
		Output: func(_ context.Context, name string, args ...string) (string, error) {
			cmd := strings.Join(append([]string{name}, args...), " ")
			for prefix, text := range s.says {
				if strings.HasPrefix(cmd, prefix) {
					return text, nil
				}
			}
			return "", errors.New("no such command: " + cmd)
		},
	}
	s.file("proc/self/mountinfo", mountinfo)
	s.file("proc/sys/kernel/random/boot_id", "first\n")
	s.file("proc/sys/fs/quota/syncs", "0")
	return s
}

func (s *server) file(name, body string) {
	s.Helper()
	p := s.path(name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(body), 0o600)); err != nil {
		s.Fatal(err)
	}
}

func (s *server) text(name string) string {
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		return "none"
	}
	return string(b)
}

// ensure returns the status, and what was run for it.
func (s *server) ensure(want bool) (Status, string) {
	s.Helper()
	s.ran = nil
	st, err := s.Ensure(context.Background(), want)
	if err != nil {
		s.Fatal(err)
	}
	return st, strings.Join(s.ran, "\n")
}

const (
	ext4Root = "22 1 252:1 / / rw,relatime shared:1 - ext4 /dev/vda1 rw,discard\n30 22 0:5 / /proc rw - proc proc rw\n"
	xfsRoot  = "22 1 252:4 / / rw,relatime shared:1 - xfs /dev/vda4 rw,attr2,noquota\n"
)

func ubuntu(t *testing.T) *server {
	s := newServer(t, ext4Root)
	s.file("usr/share/initramfs-tools/hook-functions", "")
	s.file("run/initramfs/x", "")
	s.file("boot/vmlinuz-6.8.0-155-generic", "")
	s.file("lib/modules/6.8.0-155-generic/modules.builtin", "kernel/fs/ext4/ext4.ko\n")
	s.file("lib/modules/6.8.0-31-generic/kernel/fs/quota/quota_v2.ko.zst", "") // it has no kernel any longer
	s.does["apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold linux-modules-extra-6.8.0-155-generic"] = func() error {
		s.file("lib/modules/6.8.0-155-generic/kernel/fs/quota/quota_v2.ko.zst", "")
		return nil
	}
	return s
}

const (
	hook   = "etc/initramfs-tools/hooks/innkeeper-quota"
	script = "etc/initramfs-tools/scripts/local-premount/innkeeper-quota"
)

func TestUbuntu(t *testing.T) {
	s := ubuntu(t)
	// A server that has no quotas and shall have none stays as it is.
	if st, ran := s.ensure(false); st.On || st.Restart || ran != "" || s.exists("/etc") || st.FileSystem != "ext4" || st.Mount != "/" {
		t.Errorf("%+v, %q", st, ran)
	}

	st, ran := s.ensure(true)
	if st.On || !st.Restart || st.LastStart != "" || len(st.KernelsWithout) != 0 {
		t.Errorf("%+v", st)
	}
	if ran != "apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold linux-modules-extra-6.8.0-155-generic\nupdate-initramfs -u -k all" {
		t.Errorf("it ran %s", ran)
	}
	text := s.text(script)
	if !strings.HasPrefix(text, "#!/bin/sh\nif [ \"$1\" = prereqs ]; then exit 0; fi\n") || !strings.Contains(text, "\nik_want=on\n") || !strings.HasSuffix(text, "\nik_fit \"$(resolve_device \"$ROOT\")\"\nexit 0\n") {
		t.Errorf("the script:\n%s", text)
	}
	for _, name := range []string{hook, script} {
		if fi, err := os.Stat(s.path(name)); err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
	}
	// Asked again, it has nothing to do.
	if st, ran := s.ensure(true); !st.Restart || ran != "" || st.LastStart != "" {
		t.Errorf("again: %+v, %q", st, ran)
	}

	// The server started, and they are on.
	s.file("proc/sys/kernel/random/boot_id", "second\n")
	s.on = true
	if st, ran := s.ensure(true); !st.On || st.Restart || ran != "" || st.Boot != "second" {
		t.Errorf("on: %+v, %q", st, ran)
	}

	// An update brings a kernel without the module. The older one can stay as it is.
	s.file("boot/vmlinuz-6.8.0-160-generic", "")
	s.file("lib/modules/6.8.0-160-generic/modules.builtin", "")
	s.does["apt-get install -y -q --no-install-recommends -o Dpkg::Options::=--force-confold linux-modules-extra-6.8.0-160-generic"] = func() error { return errors.New("no network") }
	s.ran = nil
	st, err := s.Ensure(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "the kernel 6.8.0-160-generic, which starts next, cannot do quotas, as its module quota_v2 is missing: no network") {
		t.Errorf("a kernel without: %v", err)
	}
	if !st.On || !slices.ContainsFunc(s.ran, func(c string) bool { return c == "apt-get update -q" }) {
		t.Errorf("%+v, %q", st, s.ran)
	}
	s.file("lib/modules/6.8.0-160-generic/modules.builtin", "kernel/fs/quota/quota_v2.ko\n")
	if _, ran := s.ensure(true); ran != "update-initramfs -u -k all" {
		t.Errorf("with a new kernel it ran %q", ran)
	}

	// Off: at the next start, and then nothing is left of it.
	if st, ran := s.ensure(false); !st.On || !st.Restart || ran != "update-initramfs -u -k all" || !strings.Contains(s.text(script), "\nik_want=off\n") {
		t.Errorf("off: %+v, %q", st, ran)
	}
	s.on = false
	if st, ran := s.ensure(false); st.On || st.Restart || ran != "update-initramfs -u -k all" || s.exists("/"+script) || s.exists("/"+hook) {
		t.Errorf("gone: %+v, %q", st, ran)
	}
	if _, ran := s.ensure(false); ran != "" {
		t.Errorf("nothing left to do, it ran %q", ran)
	}
}

// What was wrong at a start is told, and a build that failed is done again.
func TestLastStart(t *testing.T) {
	s := ubuntu(t)
	s.does["update-initramfs"] = func() error { return errors.New("no space") }
	if _, err := s.Ensure(context.Background(), true); err == nil {
		t.Error("it did not fail")
	}
	delete(s.does, "update-initramfs")
	if _, ran := s.ensure(true); ran != "update-initramfs -u -k all" {
		t.Errorf("after a failure it ran %q", ran)
	}
	for said, want := range map[string]string{
		"":               "The server started again, and its kernel left them as they were.",
		"module\n":       "The kernel that started cannot do quotas: it has no module quota_v2.",
		"tune2fs: bad\n": "At the start of the server: tune2fs: bad",
	} {
		s.file("proc/sys/kernel/random/boot_id", "another\n")
		s.file("run/innkeeper-quota", said)
		if st, _ := s.ensure(true); !st.Restart || st.LastStart != want {
			t.Errorf("%q: %+v", said, st)
		}
	}
}

func TestAlmaLinux(t *testing.T) {
	s := newServer(t, xfsRoot)
	s.file("usr/sbin/grubby", "")
	info := func(flags string) string {
		return "index=0\nkernel=\"/boot/vmlinuz-5.14.0-741\"\nargs=\"ro console=tty0" + flags + "\"\nroot=\"UUID=6844\"\nindex=1\nkernel=\"/boot/vmlinuz-0-rescue\"\nargs=\"ro rootflags=noatime\"\n"
	}
	s.says["grubby --info=ALL"] = info("")
	if st, ran := s.ensure(true); st.On || !st.Restart || st.FileSystem != "xfs" ||
		ran != "grubby --update-kernel=/boot/vmlinuz-5.14.0-741 --args=rootflags=prjquota\ngrubby --update-kernel=/boot/vmlinuz-0-rescue --args=rootflags=noatime,prjquota" {
		t.Errorf("%+v, %s", st, ran)
	}
	s.says["grubby --info=ALL"] = strings.Replace(info(" rootflags=prjquota"), "rootflags=noatime", "rootflags=noatime,prjquota", 1)
	if _, ran := s.ensure(true); ran != "" {
		t.Errorf("again it ran %s", ran)
	}
	s.file("proc/self/mountinfo", strings.Replace(xfsRoot, "noquota", "prjquota", 1))
	if st, _ := s.ensure(true); !st.On || st.Restart {
		t.Errorf("on: %+v", st)
	}
	if st, ran := s.ensure(false); !st.Restart ||
		ran != "grubby --update-kernel=/boot/vmlinuz-5.14.0-741 --remove-args=rootflags=prjquota\ngrubby --update-kernel=/boot/vmlinuz-0-rescue --args=rootflags=noatime" {
		t.Errorf("off: %+v, %s", st, ran)
	}
}

func TestAlmaLinuxExt4(t *testing.T) {
	s := newServer(t, ext4Root)
	s.file("usr/lib/dracut/modules.d/00bash/module-setup.sh", "")
	s.file("boot/vmlinuz-5.14.0-741", "")
	s.file("lib/modules/5.14.0-741/modules.builtin", "kernel/fs/quota/quota_v2.ko\n")
	const dir = "usr/lib/dracut/modules.d/95innkeeper-quota"
	if st, ran := s.ensure(true); !st.Restart || ran != "dracut --force --regenerate-all" || !strings.HasSuffix(s.text(dir+"/innkeeper-quota.sh"), "\n(ik_fit \"${root#block:}\")\n") {
		t.Errorf("%+v, %s", st, ran)
	}
	if strings.Contains(s.text(dir+"/innkeeper-quota.sh"), "\nexit") {
		t.Error("the script would end dracut's own shell")
	}
	if _, ran := s.ensure(false); ran != "dracut --force --regenerate-all" || s.exists("/"+dir) {
		t.Errorf("off: %s", ran)
	}
}

func TestUbuntuXFS(t *testing.T) {
	s := newServer(t, xfsRoot)
	s.file("usr/sbin/update-grub", "")
	s.file("proc/cmdline", "BOOT_IMAGE=/vmlinuz root=UUID=1 ro rootflags=noatime quiet\n")
	const name = "etc/default/grub.d/90-innkeeper-quota.cfg"
	if st, ran := s.ensure(true); !st.Restart || ran != "update-grub" || !strings.HasSuffix(s.text(name), "\nGRUB_CMDLINE_LINUX=\"$GRUB_CMDLINE_LINUX rootflags=noatime,prjquota\"\n") {
		t.Errorf("%+v, %s, %s", st, ran, s.text(name))
	}
	if _, ran := s.ensure(true); ran != "" {
		t.Errorf("again it ran %s", ran)
	}
	if _, ran := s.ensure(false); ran != "update-grub" || s.exists("/"+name) {
		t.Errorf("off: %s", ran)
	}
}

// The homes may have a disk of their own.
func TestOwnDisk(t *testing.T) {
	const more = "40 22 252:16 / /home rw - "
	s := newServer(t, ext4Root+more+"xfs /dev/vdb rw,noquota\n41 22 252:32 / /homestead rw - ext4 /dev/vdc rw\n")
	s.file("etc/fstab", "# /home is large\nUUID=1 /     ext4 defaults 0 1\nUUID=2\t/home xfs  defaults,noatime\t0 2 # ours\n")
	if st, ran := s.ensure(true); !st.Restart || st.Mount != "/home" || st.FileSystem != "xfs" || ran != "systemctl daemon-reload" {
		t.Errorf("%+v, %s", st, ran)
	}
	if got := s.text("etc/fstab"); got != "# /home is large\nUUID=1 /     ext4 defaults 0 1\nUUID=2\t/home xfs  defaults,noatime,prjquota\t0 2 # ours\n" {
		t.Errorf("fstab: %s", got)
	}
	if _, ran := s.ensure(true); ran != "" {
		t.Errorf("again it ran %s", ran)
	}
	s.ensure(false)
	if got := s.text("etc/fstab"); !strings.Contains(got, "defaults,noatime\t0 2 # ours") {
		t.Errorf("fstab: %s", got)
	}

	s = newServer(t, ext4Root+more+"ext4 /dev/vdb rw\n")
	s.says["systemd-escape --path --suffix=mount /home"] = "home.mount\n"
	// systemd's own check of the disk runs under the name in fstab, not under
	// the kernel's, and must wait.
	s.says["systemctl show --property=FragmentPath --value home.mount"] = "/run/systemd/generator/home.mount\n"
	s.says["systemctl show --property=What --value home.mount"] = "/dev/vdb\n"
	s.file("run/systemd/generator/home.mount", "# Automatically generated by systemd-fstab-generator\n\n[Mount]\nWhat=/dev/disk/by-uuid/2-a\nWhere=/home\nType=ext4\n")
	s.says["systemd-escape --path /dev/disk/by-uuid/2-a"] = "dev-disk-by\\x2duuid-2\\x2da\n"
	st, ran := s.ensure(true)
	if !st.Restart || ran != "systemctl daemon-reload\nsystemctl enable innkeeper-quota.service" {
		t.Errorf("%+v, %s", st, ran)
	}
	service := s.text("etc/systemd/system/innkeeper-quota.service")
	for _, line := range []string{`Requires=dev-disk-by\x2duuid-2\x2da.device`, `Before=systemd-fsck@dev-disk-by\x2duuid-2\x2da.service home.mount`, "WantedBy=home.mount", "DefaultDependencies=no"} {
		if !strings.Contains(service, "\n"+line+"\n") {
			t.Errorf("the service has no %s", line)
		}
	}
	if !strings.HasSuffix(s.text("etc/innkeeper/quota/fit.sh"), "\nik_fit '/dev/disk/by-uuid/2-a'\nexit 0\n") {
		t.Error(s.text("etc/innkeeper/quota/fit.sh"))
	}
	if _, ran := s.ensure(false); ran != "systemctl disable innkeeper-quota.service\nsystemctl daemon-reload" || s.exists("/etc/systemd/system/innkeeper-quota.service") {
		t.Errorf("off: %s", ran)
	}
}

func TestImpossible(t *testing.T) {
	for name, tt := range map[string]struct {
		mountinfo string
		change    func(s *server)
		want      string
	}{
		"btrfs":     {strings.Replace(ext4Root, "ext4", "btrfs", 1), nil, "Quotas need ext4 or XFS"},
		"container": {ext4Root, func(s *server) { s.file("run/systemd/container", "lxc") }, "a container"},
		"no initramfs": {ext4Root, func(s *server) {
			s.file("usr/share/initramfs-tools/hook-functions", "")
		}, "without an initramfs"},
		"nothing known": {ext4Root, nil, "neither initramfs-tools nor dracut"},
		"xfs":           {xfsRoot, nil, "neither grubby nor update-grub"},
		"small inodes":  {ext4Root, func(s *server) { s.says["tune2fs"] = "Inode size:	          128\n" }, "128 bytes"},
		"kernel": {ext4Root, func(s *server) {
			if err := os.RemoveAll(s.path("proc/sys/fs")); err != nil {
				s.Fatal(err)
			}
		}, "built without quotas"},
		"not in fstab": {ext4Root + "40 22 252:16 / /home rw - xfs /dev/vdb rw\n", func(s *server) { s.file("etc/fstab", "") }, "not in /etc/fstab"},
	} {
		s := newServer(t, tt.mountinfo)
		if tt.change != nil {
			tt.change(s)
		}
		for _, want := range []bool{false, true} {
			if st, ran := s.ensure(want); !strings.Contains(st.Impossible, tt.want) || st.Restart || ran != "" {
				t.Errorf("%s: %+v, %s", name, st, ran)
			}
		}
	}
}

func TestCompareVersions(t *testing.T) {
	list := []string{"6.8.0-155-generic", "7.0.0-44-generic", "6.8.0-31-generic", "6.17.0-1020-aws", "6.8.0-1077-azure"}
	slices.SortFunc(list, compareVersions)
	if got := strings.Join(list, " "); got != "6.8.0-31-generic 6.8.0-155-generic 6.8.0-1077-azure 6.17.0-1020-aws 7.0.0-44-generic" {
		t.Error(got)
	}
}

// The script, with ext4's own tools, on a file system in a file.
func TestScript(t *testing.T) {
	for _, tool := range []string{"mkfs.ext4", "tune2fs", "e2fsck", "sh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	dir := t.TempDir()
	disk, said := filepath.Join(dir, "disk"), filepath.Join(dir, "said")
	output := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput() //nolint:gosec // the test's own
		if err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
		return string(out)
	}
	output("mkfs.ext4", "-q", "-I", "256", disk, "16M")
	start := func(want, can bool) (quotas bool, text string) {
		t.Helper()
		answer := "exit 1"
		if can {
			answer = `[ "$1" = quota_v2 ]`
		}
		if err := os.WriteFile(filepath.Join(dir, "modprobe"), []byte("#!/bin/sh\n"+answer+"\n"), 0o700); err != nil { //nolint:gosec // it must be executable
			t.Fatal(err)
		}
		// The file is no disk, but is to be handled as one.
		script := strings.NewReplacer("/dev/kmsg", filepath.Join(dir, "kmsg"), "/run/innkeeper-quota", said, "[ -b ", "[ -e ").Replace(fit(want, "ik_fit '"+disk+"'\nexit 0\n"))
		cmd := exec.Command("sh", "-c", script) //nolint:gosec // the script that is tested
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH")+":/usr/sbin:/sbin")
		if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
			t.Fatalf("%v: %s", err, out)
		}
		b, _ := os.ReadFile(said) //nolint:gosec // the test's own
		for line := range strings.Lines(output("tune2fs", "-l", disk)) {
			if strings.HasPrefix(line, "Filesystem features:") {
				quotas = slices.Contains(strings.Fields(line), "quota") && slices.Contains(strings.Fields(line), "project")
			}
		}
		return quotas, strings.TrimSpace(string(b))
	}
	// What was asked of udev, which must not read the disk while it is written to.
	asked := filepath.Join(dir, "asked")
	if err := os.WriteFile(filepath.Join(dir, "udevadm"), []byte(`#!/bin/sh
[ "$2" != --help ] || exit 0
echo "$*" >>"`+asked+`"
if [ "$1" = lock ]; then shift 3; exec "$@"; fi
`), 0o700); err != nil { //nolint:gosec // it must be executable
		t.Fatal(err)
	}
	for i, tt := range []struct {
		want, can, quotas bool
		says              string
	}{
		{false, true, false, ""},
		{true, false, false, "module"},
		{true, true, true, ""},
		{true, true, true, ""},
		{true, false, false, "module"}, // a kernel without: it could not write to the disk
		{true, true, true, ""},
		{false, true, false, ""},
	} {
		if quotas, says := start(tt.want, tt.can); quotas != tt.quotas || says != tt.says {
			t.Errorf("%d: wanted %t, can %t: %t, %q", i, tt.want, tt.can, quotas, says)
		}
	}
	b, _ := os.ReadFile(asked) //nolint:gosec // the test's own
	on := "lock --timeout=30 --device=DISK e2fsck -p DISK\nlock --timeout=30 --device=DISK tune2fs -Q prjquota DISK\ntrigger --action=change DISK\nsettle --timeout=30\n"
	off := strings.Replace(on, "-Q prjquota", "-O ^quota", 1)
	if got := strings.ReplaceAll(string(b), disk, "DISK"); got != on+off+on+off {
		t.Errorf("asked of udev:\n%s", got)
	}
	// A file system that is not ext4 is left alone.
	if err := os.WriteFile(disk, make([]byte, 1<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	script := fit(true, "ik_fit '"+disk+"'\n")
	if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil || len(out) > 0 { //nolint:gosec // the script that is tested
		t.Errorf("%v: %s", err, out)
	}
}
