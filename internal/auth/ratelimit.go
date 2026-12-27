// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Defaults for anonymous calls to public methods (sign-in, setup,
// invitations, recovery): a burst of 30 calls per client address, refilled
// at one call every 2 seconds.
const (
	DefaultPublicBurst  = 30
	DefaultPublicRefill = 2 * time.Second

	// Defaults for anonymous calls to the shop, which counts on its own (ADR-0051): 120 at once,
	// and 2 every second after that. An order takes about 20, most of them to see how it goes on,
	// and several people may order behind one address. Whoever has just ordered then makes an
	// account, and must not find that they have called too often.
	DefaultShopBurst  = 120
	DefaultShopRefill = 500 * time.Millisecond

	// Defaults for each person who is not on the staff: 200 calls at once, and
	// 20 every second after that. A page of the panel makes about ten calls
	// when it opens, and one every few seconds while it is open.
	DefaultPeopleBurst  = 200
	DefaultPeopleRefill = 50 * time.Millisecond

	// defaultMaxKeys bounds the memory a flood from many addresses can take.
	defaultMaxKeys = 100_000
)

// Limiter is a token bucket per client address, or per person, kept in memory.
// IPv4 addresses count one by one; IPv6 addresses count per /64 network,
// because one machine usually has a whole /64.
type Limiter struct {
	burst   float64
	refill  time.Duration
	maxKeys int
	now     func() time.Time

	mu        sync.Mutex
	buckets   map[any]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// NewLimiter returns a limiter that allows burst calls at once and gives one
// call back every refill. now is the clock; nil means time.Now.
func NewLimiter(burst int, refill time.Duration, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{
		burst:   float64(max(burst, 1)),
		refill:  max(refill, time.Nanosecond),
		maxKeys: defaultMaxKeys,
		now:     now,
		buckets: make(map[any]*bucket),
	}
}

// Network groups addresses as clients have them: one IPv4 address, or one IPv6
// /64 network. An address that is not valid gives the zero prefix.
func Network(addr netip.Addr) netip.Prefix {
	addr = addr.Unmap()
	switch {
	case addr.Is4():
		return netip.PrefixFrom(addr, 32)
	case addr.Is6():
		p, _ := addr.Prefix(64)
		return p
	default:
		return netip.Prefix{}
	}
}

// Allow takes one call from addr's bucket. When the bucket is empty, it
// returns false and how long until the next call is allowed.
func (l *Limiter) Allow(addr netip.Addr) (bool, time.Duration) { return l.allow(Network(addr)) }

// Left reports whether Allow would say yes, and takes nothing.
func (l *Limiter) Left(addr netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[Network(addr)]
	if !ok {
		return true
	}
	l.fill(b, l.now())
	return b.tokens >= 1
}

// AllowPerson is Allow for a person's bucket.
func (l *Limiter) AllowPerson(user uuid.UUID) (bool, time.Duration) { return l.allow(user) }

func (l *Limiter) allow(k any) (bool, time.Duration) {
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[k]
	if !ok {
		if now.Sub(l.lastSweep) >= l.fullAfter() || len(l.buckets) >= l.maxKeys {
			l.sweep(now)
		}
		if len(l.buckets) >= l.maxKeys {
			// Too many at once: refuse new ones rather than grow without
			// bound. Known ones keep their buckets.
			return false, l.refill
		}
		b = &bucket{tokens: l.burst, at: now}
		l.buckets[k] = b
	}
	l.fill(b, now)
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) * float64(l.refill))
}

// fill adds the calls earned since the bucket was last used.
func (l *Limiter) fill(b *bucket, now time.Time) {
	if elapsed := now.Sub(b.at); elapsed > 0 {
		b.tokens = min(l.burst, b.tokens+float64(elapsed)/float64(l.refill))
	}
	b.at = now
}

// fullAfter is how long an empty bucket takes to fill up.
func (l *Limiter) fullAfter() time.Duration {
	return time.Duration(l.burst * float64(l.refill))
}

// sweep forgets addresses whose buckets have filled up again: they would
// start full anyway.
func (l *Limiter) sweep(now time.Time) {
	for k, b := range l.buckets {
		if now.Sub(b.at) >= l.fullAfter() {
			delete(l.buckets, k)
		}
	}
	l.lastSweep = now
}

// size returns the number of addresses tracked, for tests.
func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}
