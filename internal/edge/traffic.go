// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"errors"
	"io"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/pagecache"
)

// traffic counts the answers to the visitors of each host in the routing table
// (ADR-0029, decision 3), and the pages that they opened (ADR-0077). It knows
// nothing about who they were or what they asked for.
type traffic struct {
	started time.Time
	hosts   sync.Map // host → *hostTraffic
}

type hostTraffic struct {
	answers [edgeapi.AnswerKinds]atomic.Uint64
	times   [edgeapi.TimeKinds]atomic.Uint64
	bytes   atomic.Uint64
	kept    atomic.Uint64
	led     atomic.Uint64
	views   atomic.Uint64
}

func (t *traffic) of(host string) *hostTraffic {
	h, ok := t.hosts.Load(host)
	if !ok {
		h, _ = t.hosts.LoadOrStore(host, new(hostTraffic))
	}
	return h.(*hostTraffic) //nolint:forcetypeassert // only *hostTraffic is stored
}

// keep forgets the hosts that are not in the table any longer.
func (t *traffic) keep(sites map[string]*site) {
	t.hosts.Range(func(host, _ any) bool {
		if _, ok := sites[host.(string)]; !ok { //nolint:forcetypeassert // only strings are stored
			t.hosts.Delete(host)
		}
		return true
	})
}

func (h *hostTraffic) count(status int, first time.Duration, bytes uint64) {
	h.answers[edgeapi.AnswerKind(status)].Add(1)
	h.times[edgeapi.TimeKind(first)].Add(1)
	h.bytes.Add(bytes)
}

// report returns the counts since the edge started.
func (t *traffic) report() edgeapi.TrafficReport {
	r := edgeapi.TrafficReport{Started: t.started.UnixNano(), Hosts: map[string]edgeapi.Traffic{}}
	t.hosts.Range(func(host, v any) bool {
		h := v.(*hostTraffic) //nolint:forcetypeassert // only *hostTraffic is stored
		c := edgeapi.Traffic{Bytes: h.bytes.Load(), Kept: h.kept.Load(), Led: h.led.Load(), Views: h.views.Load()}
		for i := range h.answers {
			c.Answers[i] = h.answers[i].Load()
		}
		for i := range h.times {
			c.Times[i] = h.times[i].Load()
		}
		r.Hosts[host.(string)] = c //nolint:forcetypeassert // only strings are stored
		return true
	})
	return r
}

// tally notes an answer's status, when it began and how much it had.
type tally struct {
	*caddyhttp.ResponseWriterWrapper
	began  time.Time
	first  time.Duration
	status int
	bytes  uint64
	// kind is what the answer says that it is.
	kind string
}

func newTally(w http.ResponseWriter) *tally {
	return &tally{ResponseWriterWrapper: &caddyhttp.ResponseWriterWrapper{ResponseWriter: w}, began: time.Now()}
}

func (t *tally) note(status int) {
	// Those below 200 come before the answer, but for a WebSocket's.
	if t.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		t.status, t.first, t.kind = status, time.Since(t.began), t.Header().Get("Content-Type")
	}
}

func (t *tally) WriteHeader(status int) {
	t.note(status)
	t.ResponseWriterWrapper.WriteHeader(status)
}

func (t *tally) Write(b []byte) (int, error) {
	t.note(http.StatusOK)
	n, err := t.ResponseWriterWrapper.Write(b)
	t.bytes += uint64(max(n, 0)) //nolint:gosec // not negative
	return n, err
}

func (t *tally) ReadFrom(r io.Reader) (int64, error) {
	t.note(http.StatusOK)
	n, err := t.ResponseWriterWrapper.ReadFrom(r)
	t.bytes += uint64(max(n, 0)) //nolint:gosec // not negative
	return n, err
}

// end returns what to count once the answer is over. err is what the handler
// returned: without an answer, Caddy makes one of it.
func (t *tally) end(err error) (status int, first time.Duration, bytes uint64) {
	if t.status == 0 {
		status := http.StatusOK
		var he caddyhttp.HandlerError
		switch {
		case errors.As(err, &he) && he.StatusCode != 0:
			status = he.StatusCode
		case err != nil:
			status = http.StatusInternalServerError
		}
		t.note(status)
	}
	return t.status, t.first, t.bytes
}

// kept reports whether the answer was one of the page cache's.
func (t *tally) kept() bool {
	how := t.Header().Get(pagecache.Header)
	return how == pagecache.Hit || how == pagecache.Stale
}

// visitor reports whether a request came from outside: Innkeeper's own checks
// come over loopback, and are not to be counted.
func visitor(r *http.Request) bool {
	a, err := netip.ParseAddrPort(r.RemoteAddr)
	return err != nil || !a.Addr().Unmap().IsLoopback()
}

// Interface guards.
var (
	_ http.ResponseWriter = (*tally)(nil)
	_ io.ReaderFrom       = (*tally)(nil)
)
