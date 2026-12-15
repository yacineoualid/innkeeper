// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"encoding/binary"
	"flag"
	"os"
	"os/exec"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/cage"
)

// filterCmd sets the cage's mknod filter on itself and runs a command, as a
// root launcher would just before it drops to the account. Root needs no
// no_new_privs to set a filter, so setuid helpers such as podman's
// newuidmap keep working under it. Run as anyone else, it sets
// no_new_privs first, as the kernel requires.
func filterCmd(args []string) int {
	fs := flag.NewFlagSet("filter", flag.ExitOnError)
	_ = fs.Parse(args)
	cmd := fs.Args()
	if len(cmd) == 0 {
		return fail("filter: no command")
	}
	path, err := exec.LookPath(cmd[0])
	if err != nil {
		return fail("filter: %v", err)
	}

	runtime.LockOSThread()
	if os.Geteuid() != 0 {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return fail("filter: no_new_privs: %v", err)
		}
	}
	raw := cage.Filter()
	prog := make([]unix.SockFilter, len(raw)/8)
	for i := range prog {
		b := raw[i*8 : i*8+8]
		prog[i] = unix.SockFilter{Code: binary.NativeEndian.Uint16(b), Jt: b[2], Jf: b[3], K: binary.NativeEndian.Uint32(b[4:])}
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]} //nolint:gosec // a few instructions
	// TSYNC sets it on every thread of the process, so exec runs filtered
	// whichever thread makes the call.
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC,
		uintptr(unsafe.Pointer(&fprog))); errno != 0 { //nolint:gosec // the kernel's interface
		return fail("filter: seccomp: %v", errno)
	}
	err = unix.Exec(path, cmd, os.Environ())
	return fail("filter: exec %s: %v", path, err)
}
