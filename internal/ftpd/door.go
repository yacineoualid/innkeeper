// SPDX-License-Identifier: AGPL-3.0-only

package ftpd

import (
	"net"
	"net/netip"
	"sync"
)

// door lets connections in, as many as there are places. The FTP library has no limit.
type door struct {
	most, strangers int

	mu sync.Mutex
	// in are the connections by the other end, and from how many have not signed in, by
	// their network.
	in   map[string]*guest
	from map[netip.Prefix]int
}

type guest struct {
	net.Conn
	d        *door
	network  netip.Prefix
	stranger bool
	once     sync.Once
}

func newDoor(most, strangers int) *door {
	return &door{most: most, strangers: strangers, in: map[string]*guest{}, from: map[netip.Prefix]int{}}
}

// networkOf is what counts as one address: with IPv6, everybody has a network.
func networkOf(a netip.Addr) netip.Prefix {
	bits := 32
	if a.Is6() {
		bits = 64
	}
	p, _ := a.Prefix(bits)
	return p
}

type doorListener struct {
	net.Listener
	d *door
}

func (d *door) guard(l net.Listener) net.Listener { return &doorListener{l, d} }

func (l *doorListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if g := l.d.enter(c); g != nil {
			return g, nil
		}
		_ = c.Close()
	}
}

func (d *door) enter(c net.Conn) *guest {
	g := &guest{Conn: c, d: d, network: networkOf(addressOf(c.RemoteAddr())), stranger: true}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.in) >= d.most || d.from[g.network] >= d.strangers {
		return nil
	}
	d.in[c.RemoteAddr().String()] = g
	d.from[g.network]++
	return g
}

// signedIn takes a connection from those of strangers.
func (d *door) signedIn(a net.Addr) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if g := d.in[a.String()]; g != nil {
		d.known(g)
	}
}

func (d *door) known(g *guest) {
	if !g.stranger {
		return
	}
	g.stranger = false
	if d.from[g.network]--; d.from[g.network] <= 0 {
		delete(d.from, g.network)
	}
}

func (g *guest) Close() error {
	g.once.Do(func() {
		g.d.mu.Lock()
		defer g.d.mu.Unlock()
		if g.d.in[g.RemoteAddr().String()] == g {
			delete(g.d.in, g.RemoteAddr().String())
		}
		g.d.known(g)
	})
	return g.Conn.Close()
}

// close ends all connections.
func (d *door) close() {
	d.mu.Lock()
	all := make([]*guest, 0, len(d.in))
	for _, g := range d.in {
		all = append(all, g)
	}
	d.mu.Unlock()
	for _, g := range all {
		_ = g.Close()
	}
}
