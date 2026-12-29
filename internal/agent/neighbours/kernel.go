// SPDX-License-Identifier: AGPL-3.0-only

//nolint:gosec // this is how one talks to the kernel; the numbers are small
package neighbours

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

func bpf(cmd uintptr, attr unsafe.Pointer, size uintptr) (int, error) {
	fd, _, e := unix.Syscall(unix.SYS_BPF, cmd, uintptr(attr), size)
	if e != 0 {
		return 0, e
	}
	return int(fd), nil
}

// What the kernel is told for each command (union bpf_attr in linux/bpf.h). The pointers are
// pointers here, so that Go knows of them; the systems that we run on have as many bits as the
// kernel wants.
type (
	loadAttr struct {
		kind, count      uint32
		code, license    unsafe.Pointer
		logLevel, logLen uint32
		log              unsafe.Pointer
		kernel, flags    uint32
		name             [16]byte
		ifindex, expects uint32
	}
	attachAttr struct{ target, program, kind, flags, replace uint32 }
	queryAttr  struct {
		target, kind, flags, attachFlags uint32
		ids                              unsafe.Pointer
		count, _                         uint32
	}
	idAttr   struct{ id, next, flags uint32 }
	infoAttr struct {
		fd, size uint32
		info     unsafe.Pointer
	}
	// programInfo is as much as is needed of struct bpf_prog_info.
	programInfo struct {
		kind, id        uint32
		tag             [8]byte
		jited, xlated   uint32
		jitedAt, codeAt uint64
		loaded          uint64
		by, maps        uint32
		mapsAt          uint64
		name            [16]byte
	}
)

// attach loads a program and puts it at a control group, beside those that others have there.
func attach(dir *os.File, name string, code []byte) error {
	license := []byte("AGPL-3.0-only\x00")
	log := make([]byte, 1<<16)
	load := func(level uint32) (int, error) {
		a := loadAttr{
			kind: unix.BPF_PROG_TYPE_CGROUP_SKB, count: uint32(len(code) / insSize), code: unsafe.Pointer(&code[0]), license: unsafe.Pointer(&license[0]),
			expects: unix.BPF_CGROUP_INET_EGRESS,
		}
		if level > 0 {
			a.logLevel, a.logLen, a.log = level, uint32(len(log)), unsafe.Pointer(&log[0])
		}
		copy(a.name[:len(a.name)-1], name)
		return undisturbed(func() (int, error) { return bpf(unix.BPF_PROG_LOAD, unsafe.Pointer(&a), unsafe.Sizeof(a)) })
	}
	fd, err := load(0)
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EINVAL) {
		// The kernel says why, if it is asked to.
		if fd, err = load(1); err != nil {
			said := strings.Split(strings.TrimSpace(unix.ByteSliceToString(log)), "\n")
			return fmt.Errorf("the kernel does not take the program: %w: %s", err, strings.Join(said[max(0, len(said)-3):], "; "))
		}
	}
	if err != nil {
		return fmt.Errorf("the kernel does not take the program: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	a := attachAttr{target: uint32(dir.Fd()), program: uint32(fd), kind: unix.BPF_CGROUP_INET_EGRESS, flags: unix.BPF_F_ALLOW_MULTI}
	if _, err := bpf(unix.BPF_PROG_ATTACH, unsafe.Pointer(&a), unsafe.Sizeof(a)); err != nil {
		return fmt.Errorf("attach the program: %w", err)
	}
	return nil
}

// undisturbed calls f on a thread that no signal reaches meanwhile. The kernel stops looking
// through a program when one comes, and answers EAGAIN (bpf(2)). Go sends signals to its own
// threads, to have goroutines take turns.
func undisturbed(f func() (int, error)) (int, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var all, before unix.Sigset_t
	for i := range all.Val {
		all.Val[i] = ^all.Val[i]
	}
	if err := unix.PthreadSigmask(unix.SIG_BLOCK, &all, &before); err != nil {
		return 0, err
	}
	defer func() { _ = unix.PthreadSigmask(unix.SIG_SETMASK, &before, nil) }()
	return f()
}

// attached returns the programs at a control group: their IDs by name.
func attached(dir *os.File) (map[string][]uint32, error) {
	ids := make([]uint32, maxPrograms)
	q := queryAttr{target: uint32(dir.Fd()), kind: unix.BPF_CGROUP_INET_EGRESS, ids: unsafe.Pointer(&ids[0]), count: maxPrograms}
	if _, err := bpf(unix.BPF_PROG_QUERY, unsafe.Pointer(&q), unsafe.Sizeof(q)); err != nil {
		return nil, err
	}
	out := map[string][]uint32{}
	for _, id := range ids[:min(q.count, maxPrograms)] {
		fd, err := open(id)
		if errors.Is(err, unix.ENOENT) {
			continue // it went away meanwhile
		}
		if err != nil {
			return nil, err
		}
		var info programInfo
		a := infoAttr{fd: uint32(fd), size: uint32(unsafe.Sizeof(info)), info: unsafe.Pointer(&info)}
		_, err = bpf(unix.BPF_OBJ_GET_INFO_BY_FD, unsafe.Pointer(&a), unsafe.Sizeof(a))
		_ = unix.Close(fd)
		if err != nil {
			return nil, err
		}
		name := unix.ByteSliceToString(info.name[:])
		out[name] = append(out[name], id)
	}
	return out, nil
}

func open(id uint32) (int, error) {
	a := idAttr{id: id}
	return bpf(unix.BPF_PROG_GET_FD_BY_ID, unsafe.Pointer(&a), unsafe.Sizeof(a))
}

func detach(dir *os.File, id uint32) error {
	fd, err := open(id)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	a := attachAttr{target: uint32(dir.Fd()), program: uint32(fd), kind: unix.BPF_CGROUP_INET_EGRESS}
	if _, err := bpf(unix.BPF_PROG_DETACH, unsafe.Pointer(&a), unsafe.Sizeof(a)); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}
