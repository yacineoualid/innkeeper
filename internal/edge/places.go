// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"

	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
)

// Apache serves the PHP sites of all projects with one set of workers, and a
// worker is taken until PHP has answered. Without a limit, many visitors on
// one project's slow page would take them all, and no other site would answer
// (ADR-0035, decision 11). So each project has places with Apache, and whoever
// finds none free waits here, where waiting costs next to nothing.

const (
	// maxWaiting is how many requests of a project may wait for a place.
	maxWaiting = 1000
	// maxSending is how many answers of a project may be on their way to
	// visitors besides those that hold a place: a large download, or a
	// visitor with a slow connection, must not keep others from asking.
	maxSending = 64
	// maxAnswer is the longest that a place is held for a visitor who has
	// gone. Apache gives up on PHP before that.
	maxAnswer = 10 * time.Minute
	// statusGone is what Caddy notes for a visitor who left before the answer,
	// after nginx.
	statusGone = 499
)

// varPlace is the request variable that carries the request's place.
const varPlace = "innkeeper.place"

// places are the places with Apache of every project.
type places struct {
	mu       sync.Mutex
	projects map[string]*projectPlaces
	// refused counts the visitors who found no place in time.
	refused atomic.Int64
}

// projectPlaces are one project's.
type projectPlaces struct {
	mu sync.Mutex
	// most is how many requests may ask at once, as the last route said.
	most int
	// asking are the requests with a place, and sending those that gave theirs
	// up once the answer had begun.
	asking, sending int
	// waiting are those without, the first to come first. Whoever closes one
	// has given it a place.
	waiting []chan struct{}
	// refused are its visitors who found no place in time.
	refused uint64
}

func newPlaces() *places { return &places{projects: map[string]*projectPlaces{}} }

func (p *places) of(project string) *projectPlaces {
	p.mu.Lock()
	defer p.mu.Unlock()
	pp := p.projects[project]
	if pp == nil {
		pp = &projectPlaces{}
		p.projects[project] = pp
	}
	return pp
}

// keep forgets the projects that are in no route and use no place.
func (p *places) keep(used map[string]bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, pp := range p.projects {
		pp.mu.Lock()
		if !used[name] && pp.asking == 0 && pp.sending == 0 && len(pp.waiting) == 0 {
			delete(p.projects, name)
		}
		pp.mu.Unlock()
	}
}

// refusedBy returns how many visitors of each project found no place.
func (p *places) refusedBy() map[string]uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]uint64{}
	for name, pp := range p.projects {
		pp.mu.Lock()
		if pp.refused > 0 {
			out[name] = pp.refused
		}
		pp.mu.Unlock()
	}
	return out
}

// take waits for a place, for at most wait. It returns nil if there was none
// in time, or the visitor has gone.
func (p *places) take(ctx context.Context, want *edgeapi.Places, wait time.Duration) *place {
	pp := p.of(want.Project)
	pp.mu.Lock()
	pp.most = want.Most
	pp.admit()
	if pp.asking < pp.most && len(pp.waiting) == 0 {
		pp.asking++
		pp.mu.Unlock()
		return &place{of: pp}
	}
	if len(pp.waiting) >= maxWaiting {
		pp.refused++
		pp.mu.Unlock()
		p.refused.Add(1)
		return nil
	}
	turn := make(chan struct{})
	pp.waiting = append(pp.waiting, turn)
	pp.mu.Unlock()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-turn:
		return &place{of: pp}
	case <-timer.C:
	case <-ctx.Done():
	}
	pp.mu.Lock()
	defer pp.mu.Unlock()
	if i := slices.Index(pp.waiting, turn); i >= 0 {
		pp.waiting = slices.Delete(pp.waiting, i, i+1)
	} else if ctx.Err() == nil {
		return &place{of: pp} // it came at the last moment
	} else {
		pp.asking--
		pp.admit()
	}
	if ctx.Err() == nil {
		pp.refused++
		p.refused.Add(1)
	}
	return nil
}

// admit gives free places to those who wait. The caller holds pp.mu.
func (pp *projectPlaces) admit() {
	for pp.asking < pp.most && len(pp.waiting) > 0 {
		close(pp.waiting[0])
		pp.waiting = pp.waiting[1:]
		pp.asking++
	}
}

// place is a request's place with Apache.
type place struct {
	of *projectPlaces
	// used says that the transport has it, and gives it back.
	used atomic.Bool
	once sync.Once
	// moved is set once the answer has begun and the place is another's.
	moved bool
}

// answering gives the place to the next one as the answer has begun, unless
// many answers of the project are on their way already.
func (p *place) answering() {
	p.of.mu.Lock()
	defer p.of.mu.Unlock()
	if p.of.sending >= maxSending {
		return
	}
	p.moved = true
	p.of.sending++
	p.of.asking--
	p.of.admit()
}

// free gives the place back.
func (p *place) free() {
	p.once.Do(func() {
		p.of.mu.Lock()
		defer p.of.mu.Unlock()
		if p.moved {
			p.of.sending--
			return
		}
		p.of.asking--
		p.of.admit()
	})
}

// answerBody is an answer's body that says when it is over: read whole, or
// nobody wants the rest.
type answerBody struct {
	io.ReadCloser
	over func()
}

func (b *answerBody) Close() error {
	defer b.over()
	return b.ReadCloser.Close()
}

// roundTrip asks Apache, and holds the place until it has answered, also if
// the visitor goes meanwhile: Apache and PHP work on, as they only notice when
// they have something to send. Whoever asks and leaves, again and again, would
// fill Apache otherwise.
func (p *place) roundTrip(req *http.Request, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	p.used.Store(true)
	ctx, cancel := context.WithCancel(withoutVisitor(req.Context()))
	type answer struct {
		resp *http.Response
		err  error
	}
	got := make(chan answer, 1)
	asked := req.Clone(ctx)
	go func() {
		resp, err := send(asked) //nolint:bodyclose // closed below, or by whoever gets it
		got <- answer{resp, err}
	}()
	select {
	case a := <-got:
		if a.err != nil {
			cancel()
			p.free()
			return nil, a.err
		}
		p.answering()
		// From here on, the answer ends when the visitor goes.
		stop := context.AfterFunc(req.Context(), cancel)
		a.resp.Body = &answerBody{ReadCloser: a.resp.Body, over: func() {
			stop()
			cancel()
			p.free()
		}}
		return a.resp, nil
	case <-req.Context().Done():
		late := time.AfterFunc(maxAnswer, cancel)
		go func() {
			if a := <-got; a.err == nil {
				_ = a.resp.Body.Close()
			}
			late.Stop()
			cancel()
			p.free()
		}()
		return nil, req.Context().Err()
	}
}

// withoutVisitor is a context with what Caddy's transport needs of a visitor's
// request, and nothing that ends with the visitor or writes to them.
func withoutVisitor(ctx context.Context) context.Context {
	out := context.Background()
	if vars, ok := ctx.Value(caddyhttp.VarsCtxKey).(map[string]any); ok {
		// The visitor's own request may still change them.
		out = context.WithValue(out, caddyhttp.VarsCtxKey, maps.Clone(vars))
	}
	if repl := ctx.Value(caddy.ReplacerCtxKey); repl != nil {
		out = context.WithValue(out, caddy.ReplacerCtxKey, repl)
	}
	return out
}

// serveBusy tells a visitor that the site has more visitors than it can serve.
func serveBusy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "10")
	busyPage.serve(w, r, http.StatusServiceUnavailable)
}
