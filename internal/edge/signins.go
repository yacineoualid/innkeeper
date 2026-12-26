// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Whoever guesses passwords of a WordPress or of a mailbox gets few tries (ADR-0029,
// decision 17, and ADR-0039, decision 9): an address may fail to sign in 10 times within 5 minutes, and call
// xmlrpc.php, which takes many passwords in one call, 60 times. It is not
// banned for more, as behind a proxy many visitors have one address.
const (
	signInWindow = 5 * time.Minute
	maxFailed    = 10
	maxXMLRPC    = 60
	// maxSignInKeys bounds the memory that a flood from many addresses takes.
	maxSignInKeys = 50_000
)

// signIns counts attempts to sign in, in memory.
type signIns struct {
	now func() time.Time

	mu    sync.Mutex
	tries map[signInKey]*[]time.Time
	swept time.Time
}

type signInKey struct {
	host    string
	network netip.Prefix
	limit   int
	// rule is for the passwords of a site's rules, which are counted apart.
	rule bool
}

func newSignIns() *signIns { return &signIns{now: time.Now, tries: map[signInKey]*[]time.Time{}} }

// signInLimit returns how often an address may make a request within the window,
// or 0 if it is no attempt to sign in. Apache runs a script for what is behind
// its name in a path as well.
func signInLimit(r *http.Request, webmail bool) int {
	if r.Method != http.MethodPost {
		return 0
	}
	if webmail {
		// Innkeeper's plugin takes no sign-in that comes in any other way.
		if r.URL.RawQuery == "_task=login" {
			return maxFailed
		}
		return 0
	}
	parts := strings.Split(cleanPath(r.URL.Path), "/")
	switch {
	case slices.Contains(parts, "xmlrpc.php"):
		return maxXMLRPC
	case slices.Contains(parts, "wp-login.php"):
		return maxFailed
	}
	return 0
}

// begin counts an attempt before anybody knows how it ends, so that many at once
// are not more. If there were too many, it returns how long to wait. done takes
// the status of the answer; a sign-in that went well does not count.
func (s *signIns) begin(r *http.Request, webmail bool) (done func(status int), wait time.Duration) {
	limit := signInLimit(r, webmail)
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if limit == 0 || err != nil {
		return nil, 0
	}
	undo, wait := s.try(signInKey{host: normalise(r.Host), network: network(from.Addr()), limit: limit})
	if undo == nil || limit == maxXMLRPC {
		return nil, wait
	}
	return func(status int) {
		// WordPress and Roundcube send whoever signed in to another page, and show the
		// form again to others.
		if status >= 300 && status < 400 || status >= 500 {
			undo()
		}
	}, 0
}

// try counts an attempt, unless there were too many: then it returns how long to wait.
// undo takes it back, once it went well. It is nil if there is no room to count.
func (s *signIns) try(k signInKey) (undo func(), wait time.Duration) {
	limit, now := k.limit, s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tries) >= maxSignInKeys || now.Sub(s.swept) >= signInWindow {
		s.sweep(now)
	}
	t := s.tries[k]
	if t == nil {
		if len(s.tries) >= maxSignInKeys {
			return nil, 0
		}
		t = new([]time.Time)
		s.tries[k] = t
	}
	*t = recent(*t, now)
	if len(*t) >= limit {
		return nil, max((*t)[len(*t)-limit].Add(signInWindow).Sub(now), time.Second)
	}
	*t = append(*t, now)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if i := slices.Index(*t, now); i >= 0 {
			*t = slices.Delete(*t, i, i+1)
		}
	}, 0
}

// recent drops the tries that are older than the window.
func recent(tries []time.Time, now time.Time) []time.Time {
	return slices.DeleteFunc(tries, func(t time.Time) bool { return now.Sub(t) >= signInWindow })
}

func (s *signIns) sweep(now time.Time) {
	for k, t := range s.tries {
		if *t = recent(*t, now); len(*t) == 0 {
			delete(s.tries, k)
		}
	}
	s.swept = now
}

// network groups addresses as clients have them: one IPv4 address, or an IPv6
// network of 64 bits.
func network(a netip.Addr) netip.Prefix {
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return netip.PrefixFrom(a, 32)
	}
	p, _ := a.Prefix(64)
	return p
}

func serveLimited(w http.ResponseWriter, r *http.Request, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	limitedPage.serve(w, r, http.StatusTooManyRequests)
}
