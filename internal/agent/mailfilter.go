// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"log/slog"
	"sync"
	"time"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/agent/spamfilter"
)

// spamFilter is what looks at a node's incoming mail; *spamfilter.Server is one.
type spamFilter interface {
	Ensure(ctx context.Context) error
	Stop(ctx context.Context) error
	Learned(ctx context.Context) (spamfilter.Knowledge, error)
}

const (
	// filterRetry is how soon a filter that could not be set up is tried again, and
	// filterEvery how often one is looked at that runs.
	filterRetry = time.Minute
	filterEvery = 5 * time.Minute
)

// notLooking is what is said while the filter is set up for the first time.
const notLooking = "The spam filter is being set up. Until it runs, mail comes in unlooked at."

// lookout keeps the spam filter as the mail server's object has it (ADR-0038). It
// works beside everything else: mail comes and goes without it, too.
type lookout struct {
	filter spamFilter
	log    *slog.Logger
	// changed is called when there is something else to say.
	changed func()
	wake    chan struct{}

	mu sync.Mutex
	// asked says that somebody said what is wanted.
	asked, want bool
	// trouble says why nobody looks at the mail, although it is wanted.
	trouble string
	learned spamfilter.Knowledge
}

func newLookout(f spamFilter, log *slog.Logger) *lookout {
	return &lookout{filter: f, log: log, changed: func() {}, wake: make(chan struct{}, 1), trouble: notLooking}
}

// set says whether mail is to be looked at. It returns what is wrong, and how much
// was learned.
func (l *lookout) set(want bool) (string, *agentv1.MailServerReport) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.asked || l.want != want {
		if want {
			l.trouble = notLooking
		}
		l.asked, l.want = true, want
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
	r := &agentv1.MailServerReport{LearnedSpam: l.learned.Spam, LearnedGood: l.learned.Good}
	if !want {
		return "", r
	}
	return l.trouble, r
}

// beginning says whether the filter has yet to be set up for the first time since the
// agent started. One that could not be set up is not awaited.
func (l *lookout) beginning() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.asked || l.want && l.trouble == notLooking
}

// run does what set says, until ctx ends.
func (l *lookout) run(ctx context.Context) {
	for {
		again := filterEvery
		if !l.once(ctx) {
			again = filterRetry
		}
		t := time.NewTimer(again)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-l.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// once brings the filter to where it is to be, and reports whether that went well.
func (l *lookout) once(ctx context.Context) bool {
	l.mu.Lock()
	asked, want := l.asked, l.want
	l.mu.Unlock()
	if !asked {
		return true
	}
	trouble, learned := "", spamfilter.Knowledge{}
	var err error
	if want {
		if err = l.filter.Ensure(ctx); err == nil {
			learned, err = l.filter.Learned(ctx)
		}
	} else {
		err = l.filter.Stop(ctx)
	}
	if ctx.Err() != nil {
		return true
	}
	if err != nil {
		l.log.Warn("the spam filter is not as it should be; will try again", "wanted", want, "error", err)
		trouble = "Nobody looks for spam in mail that comes in: " + err.Error()
	}
	l.mu.Lock()
	news := want && l.want && (trouble != l.trouble || trouble == "" && learned != l.learned)
	if want && l.want {
		l.trouble = trouble
		if trouble == "" {
			l.learned = learned
		}
	}
	l.mu.Unlock()
	if news {
		l.changed()
	}
	return err == nil
}
