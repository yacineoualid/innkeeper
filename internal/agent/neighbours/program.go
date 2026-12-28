// SPDX-License-Identifier: AGPL-3.0-only

// Package neighbours keeps the programs of one project from reaching those of another on the
// same server (ADR-0052, decision 18). All share the server's loopback, and what a project opens
// there, such as a Redis without a password, would answer all others.
//
// The kernel's firewall knows who sends something, and not who listens. So a small program in the
// kernel looks at whatever goes out over the loopback. If a project sends it, it asks who listens
// there, and drops what is for another project. It is attached to the root of all control
// groups, where it stays until the server starts anew or somebody detaches it.
package neighbours

import (
	"encoding/binary"
	"fmt"

	"golang.org/x/sys/unix"
)

// The kernel's numbers for the functions that the program calls (linux/bpf.h).
const (
	fnLoadBytes      = 26  // bpf_skb_load_bytes
	fnSenderUID      = 47  // bpf_get_socket_uid
	fnSenderAncestor = 83  // bpf_skb_ancestor_cgroup_id
	fnLookupTCP      = 84  // bpf_sk_lookup_tcp
	fnLookupUDP      = 85  // bpf_sk_lookup_udp
	fnRelease        = 86  // bpf_sk_release
	fnSocketAncestor = 129 // bpf_sk_ancestor_cgroup_id
)

const (
	// Where the packet's description has what it is, and through which interface it goes.
	offProtocol, offInterface = 16, 40
	loopback                  = 1  // the interface's number, in every network
	currentNetwork            = -1 // where to look for who listens

	flagsOfTCP     = 13
	syn, synAndAck = 0x02, 0x12

	headerOfIPv4, headerOfIPv6 = 20, 40
	// The first byte of an IPv4 packet whose header has nothing optional.
	plainIPv4 = 0x45

	// maxDepth is how deep user.slice may be. It is right below the root, but for a server that
	// runs in a container itself.
	maxDepth = 6

	pass, drop = 1, 0
)

// ins is one instruction. to is where it jumps, and label what others call it.
type ins struct {
	code      uint8
	dst, src  uint8
	off       int16
	imm       int32
	wide      uint64 // for the one that is as long as two
	label, to string
}

func (i ins) as(label string) ins { i.label = label; return i }

const opWide = 0x18

func mov(dst uint8, imm int32) ins          { return ins{code: 0xb7, dst: dst, imm: imm} }
func movWide(dst uint8, v uint64) ins       { return ins{code: opWide, dst: dst, wide: v} }
func movr(dst, src uint8) ins               { return ins{code: 0xbf, dst: dst, src: src} }
func add(dst uint8, imm int32) ins          { return ins{code: 0x07, dst: dst, imm: imm} }
func and(dst uint8, imm int32) ins          { return ins{code: 0x57, dst: dst, imm: imm} }
func call(fn int32) ins                     { return ins{code: 0x85, imm: fn} }
func exit() ins                             { return ins{code: 0x95} }
func goTo(to string) ins                    { return ins{code: 0x05, to: to} }
func jeq(a uint8, imm int32, to string) ins { return ins{code: 0x15, dst: a, imm: imm, to: to} }
func jne(a uint8, imm int32, to string) ins { return ins{code: 0x55, dst: a, imm: imm, to: to} }
func jlt(a uint8, imm int32, to string) ins { return ins{code: 0xa5, dst: a, imm: imm, to: to} }
func jeqr(a, b uint8, to string) ins        { return ins{code: 0x1d, dst: a, src: b, to: to} }

var sizes = map[int]uint8{4: 0, 2: 0x08, 1: 0x10, 8: 0x18}

// ldx reads size bytes (1, 2, 4 or 8) from memory, and stx writes them.
func ldx(size int, dst, src uint8, off int16) ins {
	return ins{code: 0x61 | sizes[size], dst: dst, src: src, off: off}
}

func stx(size int, dst, src uint8, off int16) ins {
	return ins{code: 0x63 | sizes[size], dst: dst, src: src, off: off}
}

// copyPacket has the kernel copy n bytes of the packet, from the offset from, to the stack. What
// is too short for that is no program's of a site.
func copyPacket(from, to, n int32) []ins {
	return []ins{movr(1, 6), mov(2, from), movr(3, 10), add(3, to), mov(4, n), call(fnLoadBytes), jne(0, 0, "drop")}
}

// program is what looks at a packet: whose sender has a user ID from firstUID on, which no person
// and no program of the server's has. userSlice is the control group with everybody's slices.
//
// The kernel ends at the first rule that says so:
//
//  1. What does not go over the loopback, or is not a project's, passes.
//  2. TCP and UDP are looked at, and what pings passes. Nothing else does, nor what has options in
//     its header: no site needs it, and we could not say for whom it is.
//  3. Of TCP, only what begins a connection matters.
//  4. If nobody listens there, it passes, and the kernel answers that. A connection that was just
//     closed is somebody, too.
//  5. If who listens is not in a slice below user.slice, it is the server's own, such as MariaDB
//     or the edge, and it passes.
//  6. It passes if the sender is in the same slice, and only then.
func program(firstUID int32, userSlice uint64) []ins {
	const (
		// Where things are on the stack: the packet's header, the ports, the flags, and the
		// addresses with the ports as the kernel wants them for a question.
		header, flags, tuple = -104, -56, -48
		// How long such a question is.
		lengthOfIPv4, lengthOfIPv6 = 12, 36
	)
	ipv4, ipv6 := int32(htons(unix.ETH_P_IP)), int32(htons(unix.ETH_P_IPV6))
	var p []ins
	do := func(more ...ins) { p = append(p, more...) }

	// r6 is the packet, r7 how long the question is, r8 where the ports are, r9 the protocol.
	do(
		movr(6, 1),
		ldx(4, 1, 6, offInterface), jne(1, loopback, "pass"),
		movr(1, 6), call(fnSenderUID), jlt(0, firstUID, "pass"),
		ldx(4, 7, 6, offProtocol), jeq(7, ipv6, "six"), jne(7, ipv4, "pass"),
	)
	do(copyPacket(0, header, headerOfIPv4)...)
	do(
		ldx(1, 1, 10, header), jne(1, plainIPv4, "drop"),
		ldx(1, 9, 10, header+9),
		ldx(4, 1, 10, header+12), stx(4, 10, 1, tuple), ldx(4, 1, 10, header+16), stx(4, 10, 1, tuple+4),
		jeq(9, unix.IPPROTO_ICMP, "pass"),
	)
	do(copyPacket(headerOfIPv4, tuple+8, 4)...)
	do(mov(7, lengthOfIPv4), mov(8, headerOfIPv4), goTo("ports"))

	six := copyPacket(0, header, headerOfIPv6)
	six[0] = six[0].as("six")
	do(six...)
	do(ldx(1, 9, 10, header+6))
	for i := int16(0); i < 32; i += 8 {
		do(ldx(8, 1, 10, header+8+i), stx(8, 10, 1, tuple+i))
	}
	do(jeq(9, unix.IPPROTO_ICMPV6, "pass"))
	do(copyPacket(headerOfIPv6, tuple+32, 4)...)
	do(mov(7, lengthOfIPv6), mov(8, headerOfIPv6))

	ask := func(fn int32) []ins {
		return []ins{movr(1, 6), movr(2, 10), add(2, tuple), movr(3, 7), mov(4, currentNetwork), mov(5, 0), call(fn)}
	}
	do(jeq(9, unix.IPPROTO_UDP, "udp").as("ports"), jne(9, unix.IPPROTO_TCP, "drop"))
	do(movr(1, 6), movr(2, 8), add(2, flagsOfTCP), movr(3, 10), add(3, flags), mov(4, 1), call(fnLoadBytes), jne(0, 0, "drop"))
	do(ldx(1, 1, 10, flags), and(1, synAndAck), jne(1, syn, "pass"))
	do(ask(fnLookupTCP)...)
	// If who listens there has just closed a connection from the same port, the kernel still knows
	// that one, says nobody to us, and gives the packet to who listens all the same. So we ask again
	// as if it came from port 0, from where nothing comes.
	do(jne(0, 0, "found"), mov(1, 0), jeq(7, lengthOfIPv6, "six again"), stx(2, 10, 1, tuple+8), goTo("again"), stx(2, 10, 1, tuple+32).as("six again"))
	again := ask(fnLookupTCP)
	again[0] = again[0].as("again")
	do(again...)
	do(goTo("found"))
	udp := ask(fnLookupUDP)
	udp[0] = udp[0].as("udp")
	do(udp...)

	// r7 is who listens, r8 user.slice, and r9 how deep the slices below it are.
	do(jeq(0, 0, "pass").as("found"), movr(7, 0), movWide(8, userSlice))
	for depth := int32(1); depth <= maxDepth; depth++ {
		do(movr(1, 7), mov(2, depth), call(fnSocketAncestor), mov(9, depth+1), jeqr(0, 8, "slice"))
	}
	do(movr(1, 7), call(fnRelease), goTo("pass"))
	do(
		movr(1, 7).as("slice"), movr(2, 9), call(fnSocketAncestor), movr(8, 0),
		movr(1, 7), call(fnRelease),
		movr(1, 6), movr(2, 9), call(fnSenderAncestor), jeqr(0, 8, "pass"),
		mov(0, drop).as("drop"), exit(),
		mov(0, pass).as("pass"), exit(),
	)
	return p
}

func htons(n uint16) uint16 { return binary.NativeEndian.Uint16(binary.BigEndian.AppendUint16(nil, n)) }

// assemble writes the instructions as the kernel reads them.
func assemble(p []ins) ([]byte, error) {
	at, n := map[string]int{}, 0
	for _, in := range p {
		if in.label != "" {
			at[in.label] = n
		}
		n++
		if in.code == opWide {
			n++
		}
	}
	var out []byte
	write := func(code, regs uint8, off int16, imm uint32) {
		out = append(out, code, regs)
		out = binary.NativeEndian.AppendUint16(out, uint16(off)) //nolint:gosec // as the kernel has it
		out = binary.NativeEndian.AppendUint32(out, imm)
	}
	for _, in := range p {
		if in.to != "" {
			target, ok := at[in.to]
			if !ok {
				return nil, fmt.Errorf("nothing is called %q", in.to)
			}
			in.off = int16(target - len(out)/insSize - 1) //nolint:gosec // the program is short
		}
		regs := in.src<<4 | in.dst
		if in.code == opWide {
			write(in.code, regs, 0, uint32(in.wide)) //nolint:gosec // its lower half
			write(0, 0, 0, uint32(in.wide>>32))
			continue
		}
		write(in.code, regs, in.off, uint32(in.imm)) //nolint:gosec // as the kernel has it
	}
	return out, nil
}

// insSize is how many bytes an instruction has.
const insSize = 8
