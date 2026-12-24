// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	firewallv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/firewall/v1"
)

// listener is a program that waits for connections from outside.
type listener struct {
	protocol firewallv1.Protocol
	port     uint32
	program  string
	uid      uint32
	// known is whether the program was found.
	known bool
}

// firstEphemeral is where the ports begin that the kernel gives to programs
// that ask for any: a UDP socket on one of these waits for an answer.
const firstEphemeral = 32768

// readListeners returns the programs that listen on an address other than
// loopback, by port, as the files under root/proc have them.
func readListeners(root string) ([]listener, error) {
	type key struct {
		protocol firewallv1.Protocol
		port     uint32
	}
	inodes := map[string]key{}
	for _, f := range []struct {
		name     string
		protocol firewallv1.Protocol
		state    string // LISTEN, and for UDP a socket without a peer
	}{
		{"tcp", firewallv1.Protocol_PROTOCOL_TCP, "0A"},
		{"tcp6", firewallv1.Protocol_PROTOCOL_TCP, "0A"},
		{"udp", firewallv1.Protocol_PROTOCOL_UDP, "07"},
		{"udp6", firewallv1.Protocol_PROTOCOL_UDP, "07"},
	} {
		b, err := os.ReadFile(filepath.Join(root, "proc/net", f.name)) //nolint:gosec // fixed names
		if os.IsNotExist(err) {
			continue // without IPv6
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(b)) {
			// sl local_address rem_address st … uid timeout inode
			c := strings.Fields(line)
			if len(c) < 10 || c[3] != f.state {
				continue
			}
			addr, ok := parseProcAddr(c[1])
			if !ok || addr.Addr().IsLoopback() || f.protocol == firewallv1.Protocol_PROTOCOL_UDP && addr.Port() >= firstEphemeral {
				continue
			}
			inodes[c[9]] = key{f.protocol, uint32(addr.Port())}
		}
	}
	found := map[key]listener{}
	for _, k := range inodes {
		found[k] = listener{protocol: k.protocol, port: k.port}
	}
	procs, err := filepath.Glob(filepath.Join(root, "proc/[0-9]*"))
	if err != nil {
		return nil, err
	}
	// The oldest process with the socket, which is the one that started the
	// others, has the lowest ID in most cases.
	slices.SortFunc(procs, func(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) })
	for _, p := range procs {
		fds, err := os.ReadDir(filepath.Join(p, "fd"))
		if err != nil {
			continue // it ended
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(p, "fd", fd.Name()))
			if err != nil {
				continue
			}
			k, ok := inodes[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")]
			if !ok || found[k].known {
				continue
			}
			name, _ := os.ReadFile(filepath.Join(p, "comm")) //nolint:gosec // under /proc
			found[k] = listener{protocol: k.protocol, port: k.port, program: strings.TrimSpace(string(name)), uid: ownerOf(p), known: true}
		}
	}
	out := make([]listener, 0, len(found))
	for _, l := range found {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b listener) int {
		return cmp.Or(cmp.Compare(a.port, b.port), cmp.Compare(a.protocol, b.protocol))
	})
	return out, nil
}

// ownerOf returns the effective user of a process.
func ownerOf(proc string) uint32 {
	b, err := os.ReadFile(filepath.Join(proc, "status")) //nolint:gosec // under /proc
	if err != nil {
		return 0
	}
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 2 && f[0] == "Uid:" {
			n, _ := strconv.ParseUint(f[2], 10, 32)
			return uint32(n)
		}
	}
	return 0
}

// parseProcAddr reads an address of /proc/net/tcp, such as 0100007F:1F90: words
// of 32 bits in the machine's order, and the port.
func parseProcAddr(s string) (netip.AddrPort, bool) {
	host, port, ok := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	n, err2 := strconv.ParseUint(port, 16, 16)
	if !ok || err != nil || err2 != nil || len(b) != 4 && len(b) != 16 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		binary.NativeEndian.PutUint32(b[i:], binary.BigEndian.Uint32(b[i:]))
	}
	a, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(a.Unmap(), uint16(n)), true
}

// message returns a listener as the control plane's API has it.
func (l listener) message() *firewallv1.Listener {
	m := &firewallv1.Listener{Protocol: l.protocol, Port: l.port, Program: strings.ToValidUTF8(l.program, "?")}
	if l.known {
		m.User = strconv.FormatUint(uint64(l.uid), 10)
		if u, err := user.LookupId(m.GetUser()); err == nil {
			m.User = u.Username
		}
	}
	return m
}
