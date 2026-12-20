// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// The parts of the kernel's socket diagnostics (linux/sock_diag.h,
// linux/inet_diag.h) that connOwner uses.
const (
	diagReqLen     = 16 + 56 // nlmsghdr, inet_diag_req_v2
	diagMsgUID     = 4 + 48 + 12
	diagMsgMinLen  = diagMsgUID + 8
	tcpEstablished = 1
)

// errNoSocket means the kernel has no socket for the connection's far end.
var errNoSocket = errors.New("no such socket")

// connOwner returns the user that owns the far end of a TCP connection to
// a local address: the socket that the listener accepted, which belongs to
// the listener's user. As the connection exists already, no other process
// can come between the check and its use (ADR-0025, decision 3). It asks
// the kernel's socket diagnostics, as ss does, which needs no privilege.
//
// Just after connecting, the far end may still be a request socket, which
// has no user; it is asked again for a few milliseconds.
func connOwner(local, remote *net.TCPAddr) (uint32, error) {
	var err error
	for range 20 {
		var state uint8
		var uid uint32
		state, uid, err = diagLookup(local, remote)
		if err == nil && state == tcpEstablished {
			return uid, nil
		}
		if err == nil {
			err = fmt.Errorf("the socket is in state %d", state)
		}
		time.Sleep(time.Millisecond)
	}
	return 0, err
}

// diagLookup asks for the socket whose local address is remote and whose
// peer is local, and returns its state and user.
func diagLookup(local, remote *net.TCPAddr) (state uint8, uid uint32, err error) {
	family, src, dst := uint8(unix.AF_INET6), remote.IP.To16(), local.IP.To16()
	if r4, l4 := remote.IP.To4(), local.IP.To4(); r4 != nil && l4 != nil {
		family, src, dst = unix.AF_INET, r4, l4
	}
	if src == nil || dst == nil {
		return 0, 0, errors.New("not an IP address")
	}
	req := make([]byte, diagReqLen)
	ne := binary.NativeEndian
	ne.PutUint32(req[0:], diagReqLen)
	ne.PutUint16(req[4:], unix.SOCK_DIAG_BY_FAMILY)
	ne.PutUint16(req[6:], unix.NLM_F_REQUEST)
	ne.PutUint32(req[8:], 1) // sequence
	r := req[16:]
	r[0], r[1] = family, unix.IPPROTO_TCP
	ne.PutUint32(r[4:], 0xFFFFFFFF) // every state
	id := r[8:]
	binary.BigEndian.PutUint16(id[0:], uint16(remote.Port)) //nolint:gosec // a port
	binary.BigEndian.PutUint16(id[2:], uint16(local.Port))  //nolint:gosec // a port
	copy(id[4:20], src)
	copy(id[20:36], dst)
	ne.PutUint32(id[40:], 0xFFFFFFFF) // no cookie
	ne.PutUint32(id[44:], 0xFFFFFFFF)

	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.NETLINK_SOCK_DIAG)
	if err != nil {
		return 0, 0, fmt.Errorf("socket diagnostics: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Sendto(fd, req, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return 0, 0, fmt.Errorf("socket diagnostics: %w", err)
	}
	buf := make([]byte, 8192)
	n, _, err := unix.Recvfrom(fd, buf, 0)
	if err != nil {
		return 0, 0, fmt.Errorf("socket diagnostics: %w", err)
	}
	buf = buf[:n]
	if len(buf) < 16 {
		return 0, 0, errors.New("socket diagnostics: a short answer")
	}
	switch ne.Uint16(buf[4:]) {
	case unix.NLMSG_ERROR:
		if len(buf) >= 20 {
			if errno := -int32(ne.Uint32(buf[16:])); errno == int32(unix.ENOENT) { //nolint:gosec // an errno
				return 0, 0, errNoSocket
			} else if errno != 0 {
				return 0, 0, fmt.Errorf("socket diagnostics: %w", unix.Errno(errno)) //nolint:gosec // an errno
			}
		}
		return 0, 0, errNoSocket
	case unix.SOCK_DIAG_BY_FAMILY:
		msg := buf[16:]
		if len(msg) < diagMsgMinLen {
			return 0, 0, errors.New("socket diagnostics: a short answer")
		}
		return msg[1], ne.Uint32(msg[diagMsgUID:]), nil
	}
	return 0, 0, fmt.Errorf("socket diagnostics: an answer of type %d", ne.Uint16(buf[4:]))
}
