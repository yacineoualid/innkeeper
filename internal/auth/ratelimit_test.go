// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"net/netip"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func allowN(l *Limiter, addr netip.Addr, n int) int {
	allowed := 0
	for range n {
		if ok, _ := l.Allow(addr); ok {
			allowed++
		}
	}
	return allowed
}

func TestLimiterBurstAndRefill(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	l := NewLimiter(5, 2*time.Second, clk.now)
	a := netip.MustParseAddr("192.0.2.1")

	if got := allowN(l, a, 10); got != 5 {
		t.Fatalf("allowed %d of 10 at once, want the burst of 5", got)
	}
	ok, wait := l.Allow(a)
	if ok || wait != 2*time.Second {
		t.Errorf("empty bucket: ok=%v wait=%v, want false and 2s", ok, wait)
	}

	clk.advance(time.Second)
	if ok, wait := l.Allow(a); ok || wait != time.Second {
		t.Errorf("half a refill later: ok=%v wait=%v, want false and 1s", ok, wait)
	}
	clk.advance(time.Second)
	if got := allowN(l, a, 3); got != 1 {
		t.Errorf("one refill later: allowed %d, want 1", got)
	}

	// A long pause fills the bucket, but never above the burst.
	clk.advance(time.Hour)
	if got := allowN(l, a, 10); got != 5 {
		t.Errorf("after an hour: allowed %d, want 5", got)
	}
}

func TestLimiterKeys(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	l := NewLimiter(1, time.Hour, clk.now)
	use := func(addr string) bool {
		ok, _ := l.Allow(netip.MustParseAddr(addr))
		return ok
	}

	if !use("192.0.2.1") || use("192.0.2.1") {
		t.Fatal("an IPv4 address should get exactly its burst")
	}
	if !use("192.0.2.2") {
		t.Error("another IPv4 address shares the first one's bucket")
	}
	if use("::ffff:192.0.2.1") {
		t.Error("an IPv4-mapped IPv6 address should count as the IPv4 address")
	}
	if !use("2001:db8:1:2::1") || use("2001:db8:1:2:ffff::9") {
		t.Error("addresses in one IPv6 /64 should share a bucket")
	}
	if !use("2001:db8:1:3::1") {
		t.Error("another IPv6 /64 shares the first one's bucket")
	}
	ok, _ := l.Allow(netip.Addr{})
	if !ok {
		t.Error("the first call without an address should be allowed")
	}
	if ok, _ := l.Allow(netip.Addr{}); ok {
		t.Error("calls without an address should share one bucket")
	}
}

func TestLimiterForgetsIdleAddresses(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	l := NewLimiter(2, time.Second, clk.now)
	for i := range 50 {
		l.Allow(netip.AddrFrom4([4]byte{192, 0, 2, byte(i)}))
	}
	if n := l.size(); n != 50 {
		t.Fatalf("tracking %d addresses, want 50", n)
	}
	// Two seconds fill every bucket, so a new address sweeps them away.
	clk.advance(2 * time.Second)
	l.Allow(netip.MustParseAddr("198.51.100.1"))
	if n := l.size(); n != 1 {
		t.Errorf("tracking %d addresses after they went idle, want 1", n)
	}
}

func TestLimiterCapsAddresses(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_000_000, 0)}
	l := NewLimiter(2, time.Hour, clk.now)
	l.maxKeys = 3
	for i := range 3 {
		if ok, _ := l.Allow(netip.AddrFrom4([4]byte{192, 0, 2, byte(i)})); !ok {
			t.Fatalf("address %d refused", i)
		}
	}
	if ok, _ := l.Allow(netip.MustParseAddr("198.51.100.1")); ok {
		t.Error("a new address was allowed while the table is full of busy addresses")
	}
	if ok, _ := l.Allow(netip.AddrFrom4([4]byte{192, 0, 2, 0})); !ok {
		t.Error("a known address was refused while the table is full")
	}
	if n := l.size(); n != 3 {
		t.Errorf("tracking %d addresses, want the cap of 3", n)
	}
}
