// SPDX-License-Identifier: AGPL-3.0-only

package maild

import (
	"sync"
	"time"
)

// hourly is how many recipients a mailbox or a project may write to in an hour
// (ADR-0037, decision 20).
const hourly = 500

// limits counts the recipients of each sender.
type limits struct {
	mu   sync.Mutex
	most float64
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

// take lets a sender write to one more, or says that it has to wait.
func (l *limits) take(sender string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.most == 0 {
		l.most = hourly
	}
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
		a = &allowance{left: l.most, at: t}
		l.left[sender] = a
	}
	a.left = min(l.most, a.left+t.Sub(a.at).Seconds()/within.Seconds()*l.most)
	a.at = t
	if a.left < 1 {
		return false
	}
	a.left--
	return true
}
