// SPDX-License-Identifier: AGPL-3.0-only

package cage

import (
	"encoding/binary"
	"slices"
)

// The filter is a classic BPF program over the kernel's seccomp_data:
//
//	struct seccomp_data {
//		int   nr;                  // offset 0
//		__u32 arch;                // offset 4
//		__u64 instruction_pointer; // offset 8
//		__u64 args[6];             // offset 16
//	};
//
// It refuses mknod and mknodat with EPERM for every architecture that an
// x86-64 or arm64 server can run: native, x32, i386 and 32-bit ARM. A
// system call from any other architecture is refused too, so that a
// program cannot slip past the filter by switching architecture.

// Classic BPF instructions, from linux/filter.h and linux/bpf_common.h.
const (
	bpfLdWAbs  = 0x20 // BPF_LD | BPF_W | BPF_ABS
	bpfJeqK    = 0x15 // BPF_JMP | BPF_JEQ | BPF_K
	bpfRetK    = 0x06 // BPF_RET | BPF_K
	offsetNr   = 0
	offsetArch = 4
)

// Seccomp return values, from linux/seccomp.h.
const (
	retAllow = 0x7fff0000
	retErrno = 0x00050000
	ePerm    = 1
)

// Architectures, from linux/audit.h, and their numbers for mknod and
// mknodat (arm64 has only mknodat).
var arches = []struct {
	name  string
	audit uint32
	nrs   []uint32
}{
	{"x86_64", 0xc000003e, []uint32{133, 259, x32Bit | 133, x32Bit | 259}},
	{"i386", 0x40000003, []uint32{14, 297}},
	{"aarch64", 0xc00000b7, []uint32{33}},
	{"arm", 0x40000028, []uint32{14, 324}},
}

// x32Bit marks the system calls of the x32 ABI, which use the x86_64
// architecture value (__X32_SYSCALL_BIT).
const x32Bit = 0x40000000

type insn struct {
	code   uint16
	jt, jf uint8
	k      uint32
}

// program returns the filter's instructions.
func program() []insn {
	// Layout: one arch check per architecture, then "refuse" for an
	// unknown one; then a block per architecture that compares the system
	// call number and allows anything else; then the shared "refuse".
	var p []insn
	p = append(p, insn{code: bpfLdWAbs, k: offsetArch})
	blockLen := func(i int) int { return 1 + len(arches[i].nrs) + 1 } // load, compares, allow
	// Offsets of each block from the start of the blocks.
	starts := make([]int, len(arches))
	for i := 1; i < len(arches); i++ {
		starts[i] = starts[i-1] + blockLen(i-1)
	}
	blocksStart := 1 + len(arches) + 1 // load arch, one jump each, refuse
	total := 0
	for i := range arches {
		total += blockLen(i)
	}
	refuse := blocksStart + total // the final "refuse" instruction
	for i, a := range arches {
		here := 1 + i
		p = append(p, insn{code: bpfJeqK, k: a.audit, jt: uint8(blocksStart + starts[i] - here - 1)}) //nolint:gosec // a few instructions
	}
	p = append(p, insn{code: bpfRetK, k: retErrno | ePerm}) // unknown architecture
	for _, a := range arches {
		p = append(p, insn{code: bpfLdWAbs, k: offsetNr})
		for _, nr := range a.nrs {
			here := len(p)
			p = append(p, insn{code: bpfJeqK, k: nr, jt: uint8(refuse - here - 1)}) //nolint:gosec // a few instructions
		}
		p = append(p, insn{code: bpfRetK, k: retAllow})
	}
	p = append(p, insn{code: bpfRetK, k: retErrno | ePerm})
	return p
}

// Filter returns the seccomp filter as an array of struct sock_filter in
// the host's byte order, as bubblewrap's --seccomp option reads it.
func Filter() []byte {
	var b []byte
	for _, in := range program() {
		b = binary.NativeEndian.AppendUint16(b, in.code)
		b = append(b, in.jt, in.jf)
		b = binary.NativeEndian.AppendUint32(b, in.k)
	}
	return b
}

// Refused reports whether the filter refuses a system call. It runs the
// filter, for tests and for the spike's report.
func Refused(arch, nr uint32) bool {
	return run(program(), arch, nr) != retAllow
}

// run interprets the subset of classic BPF that program uses.
func run(p []insn, arch, nr uint32) uint32 {
	var acc uint32
	for pc := 0; pc < len(p); pc++ {
		in := p[pc]
		switch in.code {
		case bpfLdWAbs:
			switch in.k {
			case offsetNr:
				acc = nr
			case offsetArch:
				acc = arch
			}
		case bpfJeqK:
			if acc == in.k {
				pc += int(in.jt)
			} else {
				pc += int(in.jf)
			}
		case bpfRetK:
			return in.k
		}
	}
	return 0 // falling off the end: the kernel refuses such a program
}

// Arches lists the architectures the filter knows, by name.
func Arches() []string {
	names := make([]string, 0, len(arches))
	for _, a := range arches {
		names = append(names, a.name)
	}
	return slices.Clip(names)
}
