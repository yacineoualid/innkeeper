// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"sync"
	"time"
)

// limits counts what each sender did, such as to how many recipients it wrote.
type limits struct {
	mu sync.Mutex
	// within is the time that most is for; an hour if it is 0.
	within time.Duration
	left   map[string]*allowance
}

type allowance struct {
	left float64
	at   time.Time
}

// maxSenders is how many senders are counted before those are forgotten that have
// all of their allowance again.
const maxSenders = 10_000

// take lets a sender write to one more, or says that it has to wait. most is how
// many it may in the time that is meant; 0 is no limit.
func (l *limits) take(sender string, most int) bool {
	if most == 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	within := l.within
	if within == 0 {
		within = time.Hour
	}
	t := now()
	if len(l.left) >= maxSenders {
		for s, a := range l.left {
			if t.Sub(a.at) > within {
				delete(l.left, s)
			}
		}
	}
	a := l.left[sender]
	if a == nil {
		if l.left == nil {
			l.left = map[string]*allowance{}
		}
		a = &allowance{left: float64(most), at: t}
		l.left[sender] = a
	}
	a.left = min(float64(most), a.left+t.Sub(a.at).Seconds()/within.Seconds()*float64(most))
	a.at = t
	if a.left < 1 {
		return false
	}
	a.left--
	return true
}
