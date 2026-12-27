// SPDX-License-Identifier: AGPL-3.0-only

// Package download gives people links from which their browser saves what a
// server's agent sends (ADR-0024, decision 6; ADR-0028, decision 7). Browsers
// save files only from navigations, so a link is a plain GET with a ticket:
// it works once, for a minute, in the session that asked for it. The bytes
// come through a tunnel, and nothing of them is kept on the way.
package download

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/internal/auth"
)

const (
	// MaxTickets is how many unused tickets a person may hold, of each kind.
	MaxTickets = 16
	// TTL is how long a ticket works.
	TTL = time.Minute
)

// stallLimit ends a download that nobody takes anything of for that long: it
// keeps programs running on a server. Tests shorten it.
var stallLimit = 10 * time.Minute

// watchEvery is how often a download looks whether it may go on. Tests shorten
// it.
var watchEvery = auth.WatchEvery

// Tunnel is the control plane's side of a tunnel; *nodes.Tunnel is one.
type Tunnel interface {
	Receive() (*agentv1.TunnelRequest, error)
	Close()
}

// Content is what a ticket is for, once its server sends it.
type Content struct {
	// Name is the file's name for the browser.
	Name string
	// Size is how many bytes come; nil if that is not known.
	Size   *uint64
	Tunnel Tunnel
}

// Links are the tickets for one kind of download that have not been used yet.
type Links[T any] struct {
	// path is where they are served, followed by the ticket.
	path string
	now  func() time.Time
	// access knows who may download, with which permission, and project what a ticket is about.
	access     auth.Access
	permission string
	project    func(what T) uuid.UUID
	// open has a server send what a ticket is for.
	open func(ctx context.Context, what T) (Content, error)

	mu       sync.Mutex
	byTicket map[string]ticket[T]
}

type ticket[T any] struct {
	what          T
	user, session uuid.UUID
	expires       time.Time
}

// New returns links under a path, such as "/files/download/". Whoever uses one
// must have a permission in the project that it is about, then and until the
// download ends. A nil access is auth.StaffOnly.
func New[T any](path string, now func() time.Time, access auth.Access, permission string, project func(what T) uuid.UUID, open func(ctx context.Context, what T) (Content, error)) *Links[T] {
	if access == nil {
		access = auth.StaffOnly{}
	}
	return &Links[T]{path: path, now: now, access: access, permission: permission, project: project, open: open, byTicket: map[string]ticket[T]{}}
}

// Pattern is what the links' handler is served under.
func (l *Links[T]) Pattern() string { return "GET " + l.path + "{ticket}" }

// Add returns a new link for the caller, after it forgets expired ones; it
// refuses one who holds too many.
func (l *Links[T]) Add(p *auth.Principal, what T) (url string, expires time.Time, err error) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	held := 0
	for id, t := range l.byTicket {
		switch {
		case !now.Before(t.expires):
			delete(l.byTicket, id)
		case t.user == p.UserID:
			held++
		}
	}
	if held >= MaxTickets {
		return "", time.Time{}, connect.NewError(connect.CodeResourceExhausted, "too many download links are waiting; try again in a minute")
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	id := base64.RawURLEncoding.EncodeToString(b)
	t := ticket[T]{what: what, user: p.UserID, session: p.SessionID, expires: now.Add(TTL)}
	l.byTicket[id] = t
	return l.path + id, t.expires, nil
}

// of returns what a ticket is for, if it is the caller's and has not expired.
// With spend, it is no good any longer. One of another session stays, so that
// somebody who saw the link cannot spend it.
func (l *Links[T]) of(id string, p *auth.Principal, spend bool) (T, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.byTicket[id]
	if !ok || t.session != p.SessionID || t.user != p.UserID {
		var none T
		return none, false
	}
	if spend {
		delete(l.byTicket, id)
	}
	return t.what, l.now().Before(t.expires)
}

// ServeHTTP sends what a ticket is for as an attachment that the browser
// saves. Whatever it is, it never runs as a page on the panel's origin.
func (l *Links[T]) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hdr := w.Header()
	hdr.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Cache-Control", "no-store")
	refuse := func(code int, msg string) {
		hdr.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(msg + "\n"))
	}
	p, ok := auth.PrincipalFrom(r.Context())
	if !ok {
		refuse(http.StatusNotFound, "This download link is not valid here: sign in to the panel and download the file again.")
		return
	}
	const spent = "This download link is not valid: it works once, for a minute, in the session that asked for it."
	id := r.PathValue("ticket")
	what, ok := l.of(id, p, false)
	if !ok {
		refuse(http.StatusNotFound, spent)
		return
	}
	ctx := r.Context()
	project := l.project(what)
	if ok, err := l.access.May(ctx, p, auth.InProject(project), l.permission); err != nil || !ok {
		refuse(http.StatusNotFound, "You cannot download from this project any longer.")
		return
	}
	if _, ok := l.of(id, p, true); !ok {
		refuse(http.StatusNotFound, spent)
		return
	}
	c, err := l.open(ctx, what)
	if err != nil {
		code, msg := http.StatusBadGateway, err.Error()
		var ce *connect.Error
		if errors.As(err, &ce) {
			code, msg = status(ce.Code()), ce.Message()
		}
		refuse(code, "The download did not start: "+msg+".")
		return
	}
	defer c.Tunnel.Close()
	stop := context.AfterFunc(ctx, c.Tunnel.Close)
	defer stop()
	// It ends when their access does, which breaks the tunnel below.
	watch, done := context.WithCancel(ctx)
	defer done()
	gone := auth.Watch(watch, l.access, watchEvery, p, auth.InProject(project), l.permission)
	go func() {
		select {
		case <-gone:
			c.Tunnel.Close()
		case <-watch.Done():
		}
	}()
	hdr.Set("Content-Type", "application/octet-stream")
	hdr.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": c.Name}))
	if c.Size != nil {
		hdr.Set("Content-Length", strconv.FormatUint(*c.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	// The headers go now: the browser shows the download at once, and a
	// transfer that breaks then fails in it, rather than being asked again
	// with a ticket that is spent.
	out := http.NewResponseController(w)
	_ = out.Flush()
	defer func() { _ = out.SetWriteDeadline(time.Time{}) }()
	var sent uint64
	for {
		m, err := c.Tunnel.Receive()
		if err != nil {
			// The browser sees the download fail rather than a short file.
			panic(http.ErrAbortHandler)
		}
		if end := m.GetEnd(); end != nil {
			if end.GetExitCode() != 0 || c.Size != nil && sent != *c.Size {
				panic(http.ErrAbortHandler)
			}
			return
		}
		data := m.GetData()
		if sent += uint64(len(data)); c.Size != nil && sent > *c.Size {
			panic(http.ErrAbortHandler)
		}
		_ = out.SetWriteDeadline(time.Now().Add(stallLimit))
		if _, err := w.Write(data); err != nil {
			return
		}
	}
}

// status is the HTTP status for an API error code.
func status(c connect.Code) int {
	switch c {
	case connect.CodeNotFound:
		return http.StatusNotFound
	case connect.CodeInvalidArgument:
		return http.StatusUnprocessableEntity
	case connect.CodeFailedPrecondition, connect.CodeResourceExhausted, connect.CodeUnavailable:
		return http.StatusServiceUnavailable
	case connect.CodeDeadlineExceeded:
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}
