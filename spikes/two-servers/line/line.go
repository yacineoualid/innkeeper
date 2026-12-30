// SPDX-License-Identifier: AGPL-3.0-only

// Package line stands in for the network between two servers.
package line

import (
	"context"
	"net"
	"sync"
	"time"
)

// Line stands in for the network between two servers: whoever connects to it
// reaches the other end, later by half a round trip in each direction, and
// not faster than the line allows. All connections share the line.
type Line struct {
	ln      net.Listener
	to      string
	oneWay  time.Duration
	perByte time.Duration // 0 for as fast as it goes

	mu   sync.Mutex
	free [2]time.Time // when each direction of the line is free again
	sent [2]int64
}

// New lays a line to an address, with how long the way there and back takes and
// how much fits through in a second; 0 is as much as goes.
func New(ctx context.Context, listen, to string, roundTrip time.Duration, bitsPerSecond int64) (*Line, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listen)
	if err != nil {
		return nil, err
	}
	l := &Line{ln: ln, to: to, oneWay: roundTrip / 2}
	if bitsPerSecond > 0 {
		l.perByte = time.Duration(8 * int64(time.Second) / bitsPerSecond)
	}
	go l.serve(ctx)
	return l, nil
}

// Port is where the line begins.
func (l *Line) Port() int { return l.ln.Addr().(*net.TCPAddr).Port }

func (l *Line) serve(ctx context.Context) {
	for {
		c, err := l.ln.Accept()
		if err != nil {
			return
		}
		go func() {
			// A new connection takes a round trip before anything can be said.
			time.Sleep(2 * l.oneWay)
			d, err := (&net.Dialer{}).DialContext(ctx, "tcp", l.to)
			if err != nil {
				_ = c.Close()
				return
			}
			go l.carry(d, c, 0)
			l.carry(c, d, 1)
		}()
	}
}

type parcel struct {
	b  []byte
	at time.Time
}

// carry takes what from says to to. What is under way does not hold up what
// follows, as on a real line.
func (l *Line) carry(to, from net.Conn, way int) {
	under := make(chan parcel, 4096)
	go func() {
		defer close(under)
		for {
			b := make([]byte, 64<<10)
			n, err := from.Read(b)
			if n > 0 {
				under <- parcel{b[:n], l.arrival(way, n)}
			}
			if err != nil {
				return
			}
		}
	}()
	for p := range under {
		time.Sleep(time.Until(p.at))
		if _, err := to.Write(p.b); err != nil {
			break
		}
	}
	if c, ok := to.(*net.TCPConn); ok {
		_ = c.CloseWrite()
	}
	for range under { //nolint:revive // the rest is for nobody
	}
}

func (l *Line) arrival(way, n int) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.free[way].Before(now) {
		l.free[way] = now
	}
	l.free[way] = l.free[way].Add(time.Duration(n) * l.perByte)
	l.sent[way] += int64(n)
	return l.free[way].Add(l.oneWay)
}

// Sent is how many bytes have gone over it, both ways.
func (l *Line) Sent() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sent[0] + l.sent[1]
}

// Close takes the line away.
func (l *Line) Close() error { return l.ln.Close() }
