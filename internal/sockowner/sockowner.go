// SPDX-License-Identifier: AGPL-3.0-only

// Package sockowner asks the kernel which user a TCP connection on this machine
// belongs to.
package sockowner

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// The parts of the kernel's socket diagnostics (linux/sock_diag.h,
// linux/inet_diag.h) that Of uses.
const (
	diagReqLen     = 16 + 56 // nlmsghdr, inet_diag_req_v2
	diagMsgUID     = 4 + 48 + 12
	diagMsgInode   = diagMsgUID + 4
	diagMsgMinLen  = diagMsgInode + 4
	tcpEstablished = 1
	tcpListen      = 10
)

// ErrNoSocket means the kernel has no socket for the connection's far end.
var ErrNoSocket = errors.New("no such socket")

// tcpSocket is what the kernel says of a socket.
type tcpSocket struct {
	state uint8
	uid   uint32
	// inode is 0 for a connection that its listener has not accepted yet: no
	// process has a socket for it.
	inode uint32
}

// Of returns the user that owns the far end of a TCP connection to
// a local address: the socket that the listener accepted, which belongs to
// the listener's user. As the connection exists already, no other process
// can come between the check and its use (ADR-0025, decision 3). It asks
// the kernel's socket diagnostics, as ss does, which needs no privilege.
//
// Just after connecting, the far end may still be a request socket, which
// has no user; it is asked again for a few milliseconds.
func Of(local, remote *net.TCPAddr) (uint32, error) {
	return ofFrom(diagLookup, local, remote)
}

// ofFrom is Of with the kernel's answers from lookup.
//
// Until the listener accepts the connection, which a busy app may do much
// later, it has no owner: Linux before 6.17 says root's. It then waits at
// its listener, whose user is asked for. No other user's listener can have
// taken that one's place: closing a listener resets the connections that
// wait at it, and this one is seen to be still there afterwards.
func ofFrom(lookup func(local, remote *net.TCPAddr) (tcpSocket, error), local, remote *net.TCPAddr) (uint32, error) {
	nobody := &net.TCPAddr{IP: make(net.IP, len(remote.IP))} // no connection's address: finds the listener
	var err error
	for range 20 {
		var far, listener tcpSocket
		far, err = lookup(local, remote)
		if err == nil && far.state == tcpEstablished {
			if far.inode != 0 {
				return far.uid, nil
			}
			listener, err = lookup(nobody, remote)
			if err == nil && listener.state == tcpListen {
				far, err = lookup(local, remote)
				if err == nil && far.state == tcpEstablished {
					if far.inode != 0 {
						return far.uid, nil // accepted meanwhile
					}
					return listener.uid, nil
				}
			}
		}
		if err == nil {
			err = fmt.Errorf("the socket is in state %d", far.state)
		}
		time.Sleep(time.Millisecond)
	}
	return 0, err
}

// diagLookup asks for the socket whose local address is remote and whose
// peer is local; without such a connection, for the one that listens there.
func diagLookup(local, remote *net.TCPAddr) (tcpSocket, error) {
	family, src, dst := uint8(unix.AF_INET6), remote.IP.To16(), local.IP.To16()
	if r4, l4 := remote.IP.To4(), local.IP.To4(); r4 != nil && l4 != nil {
		family, src, dst = unix.AF_INET, r4, l4
	}
	if src == nil || dst == nil {
		return tcpSocket{}, errors.New("not an IP address")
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
		return tcpSocket{}, fmt.Errorf("socket diagnostics: %w", err)
	}
	defer func() { _ = unix.Close(fd) }()
	if err := unix.Sendto(fd, req, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return tcpSocket{}, fmt.Errorf("socket diagnostics: %w", err)
	}
	buf := make([]byte, 8192)
	n, _, err := unix.Recvfrom(fd, buf, 0)
	if err != nil {
		return tcpSocket{}, fmt.Errorf("socket diagnostics: %w", err)
	}
	buf = buf[:n]
	if len(buf) < 16 {
		return tcpSocket{}, errors.New("socket diagnostics: a short answer")
	}
	switch ne.Uint16(buf[4:]) {
	case unix.NLMSG_ERROR:
		if len(buf) >= 20 {
			if errno := -int32(ne.Uint32(buf[16:])); errno == int32(unix.ENOENT) { //nolint:gosec // an errno
				return tcpSocket{}, ErrNoSocket
			} else if errno != 0 {
				return tcpSocket{}, fmt.Errorf("socket diagnostics: %w", unix.Errno(errno)) //nolint:gosec // an errno
			}
		}
		return tcpSocket{}, ErrNoSocket
	case unix.SOCK_DIAG_BY_FAMILY:
		msg := buf[16:]
		if len(msg) < diagMsgMinLen {
			return tcpSocket{}, errors.New("socket diagnostics: a short answer")
		}
		return tcpSocket{state: msg[1], uid: ne.Uint32(msg[diagMsgUID:]), inode: ne.Uint32(msg[diagMsgInode:])}, nil
	}
	return tcpSocket{}, fmt.Errorf("socket diagnostics: an answer of type %d", ne.Uint16(buf[4:]))
}
