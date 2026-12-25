// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"net/http"
	"sync/atomic"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/edge/pagecache"
)

// The page cache has a twentieth of the server's memory, within these bounds
// (ADR-0032, decision 9).
const (
	leastRoom = 32 << 20
	mostRoom  = 512 << 20
)

func cacheRoom() int64 {
	// Not /proc/meminfo, which the service does not see.
	var i unix.Sysinfo_t
	if err := unix.Sysinfo(&i); err != nil {
		return leastRoom
	}
	return roomOf(i.Totalram * uint64(i.Unit)) //nolint:unconvert // of another size on other processors
}

func roomOf(memory uint64) int64 {
	return int64(min(max(memory/20, leastRoom), mostRoom)) //nolint:gosec // at most mostRoom
}

func cacheSite(host string, c *edgeapi.Cache) pagecache.Site {
	return pagecache.Site{Host: normalise(host), Account: c.Account, Keep: time.Duration(c.Seconds) * time.Second}
}

// own sends the page cache's own requests to a backend. The visitor for whom
// one is made may be gone before it is answered, so it has nothing of theirs:
// what Caddy knows of a request is made anew.
func own(next caddyhttp.Handler, inflight *atomic.Int64, backend string, owner *uint32) pagecache.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		inflight.Add(1)
		defer inflight.Add(-1)
		srv, _ := r.Context().Value(caddyhttp.ServerCtxKey).(*caddyhttp.Server)
		r = caddyhttp.PrepareRequest(r, caddy.NewReplacer(), w, srv)
		caddyhttp.SetVar(r.Context(), VarBackend, backend) //nolint:contextcheck // it outlives the visitor
		if owner != nil {
			caddyhttp.SetVar(r.Context(), VarOwner, *owner) //nolint:contextcheck // as above
		}
		return next.ServeHTTP(w, r)
	}
}
