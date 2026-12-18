// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"flag"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// landlockCmd refuses the making of FIFOs everywhere except beneath the
// given directories, with Landlock, and runs a command. Unlike the seccomp
// filter, it can let podman make the FIFOs it needs in its own storage
// while refusing them in the rest of the home. As root it needs no
// no_new_privs, so setuid helpers keep working; anyone else gets it set.
func landlockCmd(args []string) int {
	fs := flag.NewFlagSet("landlock", flag.ExitOnError)
	allow := fs.String("allow", "", "comma-separated directories where FIFOs may be made")
	_ = fs.Parse(args)
	cmd := fs.Args()
	if len(cmd) == 0 {
		return fail("landlock: no command")
	}
	path, err := exec.LookPath(cmd[0])
	if err != nil {
		return fail("landlock: %v", err)
	}

	runtime.LockOSThread()
	// Only the first field, which every Landlock version knows.
	attr := unix.LandlockRulesetAttr{Handled_access_fs: unix.LANDLOCK_ACCESS_FS_MAKE_FIFO}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr.Handled_access_fs), 0) //nolint:gosec // the kernel's interface
	if errno != 0 {
		return fail("landlock: create ruleset: %v", errno)
	}
	for _, dir := range strings.Split(*allow, ",") {
		if dir == "" {
			continue
		}
		d, err := unix.Open(dir, unix.O_PATH|unix.O_CLOEXEC|unix.O_DIRECTORY, 0)
		if err != nil {
			return fail("landlock: open %s: %v", dir, err)
		}
		rule := unix.LandlockPathBeneathAttr{Allowed_access: unix.LANDLOCK_ACCESS_FS_MAKE_FIFO, Parent_fd: int32(d)} //nolint:gosec // a file descriptor
		if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, fd, unix.LANDLOCK_RULE_PATH_BENEATH,
			uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 { //nolint:gosec // the kernel's interface
			return fail("landlock: allow %s: %v", dir, errno)
		}
		_ = unix.Close(d)
	}
	if os.Geteuid() != 0 {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return fail("landlock: no_new_privs: %v", err)
		}
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return fail("landlock: restrict: %v", errno)
	}
	_ = unix.Close(int(fd)) //nolint:gosec // a file descriptor
	err = unix.Exec(path, cmd, os.Environ())
	return fail("landlock: exec %s: %v", path, err)
}
