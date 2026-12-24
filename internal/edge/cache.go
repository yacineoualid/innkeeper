// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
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

// maxEmpty is the largest list of paths, and maxPaths how many it may have.
const (
	maxEmpty = 64 << 10
	maxPaths = 100
)

// emptyCache forgets a site's kept pages on the word of a program of its own
// project, on this server, such as its WordPress. Whose program it is, the kernel
// says. To everybody else there is nothing here.
func (h *Handler) emptyCache(w http.ResponseWriter, r *http.Request, c *edgeapi.Cache) error {
	if c == nil || visitor(r) {
		return caddyhttp.Error(http.StatusNotFound, errors.New("no page cache to empty"))
	}
	local, _ := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	remote, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if err != nil || local == nil {
		return caddyhttp.Error(http.StatusForbidden, errors.New("not a TCP connection"))
	}
	uid, err := h.owner(local, remote)
	if err != nil {
		return caddyhttp.Error(http.StatusForbidden, fmt.Errorf("cannot tell whose program wants to empty the page cache: %w", err))
	}
	if uid != c.Account {
		return caddyhttp.Error(http.StatusForbidden, fmt.Errorf("user %d may not empty the page cache of user %d's site", uid, c.Account))
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		return caddyhttp.Error(http.StatusMethodNotAllowed, errors.New("the page cache is emptied with POST"))
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEmpty))
	if err != nil {
		return caddyhttp.Error(http.StatusRequestEntityTooLarge, err)
	}
	paths := strings.Fields(string(b))
	for _, p := range paths {
		if !strings.HasPrefix(p, "/") {
			return caddyhttp.Error(http.StatusBadRequest, fmt.Errorf("%q is not a path", p))
		}
	}
	if len(paths) > maxPaths {
		paths = nil // all of them
	}
	h.app.sh.table.EmptyCache(func(o *edgeapi.Cache) bool { return o.Site == c.Site }, paths...)
	w.WriteHeader(http.StatusNoContent)
	return nil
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
