// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"golang.org/x/crypto/bcrypt"

	"github.com/yacineoualid/innkeeper/internal/attackfilter"
	"github.com/yacineoualid/innkeeper/internal/edge/edgeapi"
	"github.com/yacineoualid/innkeeper/internal/hosting/siterules"
	"github.com/yacineoualid/innkeeper/internal/webfs"
)

// A site's rules (ADR-0040, decisions 1 to 6) are followed before the site sees a request:
// who may come in first, then where the path leads. Headers and pages for errors come with
// the answer.

const (
	// passwordKept is how long a password that was right is not hashed again.
	passwordKept = 10 * time.Minute
	maxPasswords = 10_000
	// passwordWait is how long a request may wait for its password to be hashed.
	passwordWait = 5 * time.Second
	// maxPage is how large a page for errors may be.
	maxPage = 1 << 20
)

// rules are a site's, read once.
type rules struct {
	*edgeapi.Rules

	networks map[*siterules.Access][]netip.Prefix
}

// newRules reads the rules of a route; CheckRoutes did so before. A network that cannot be
// read lets nobody in, as the caller's error is lost here.
func newRules(r *edgeapi.Rules) *rules {
	if r == nil {
		return nil
	}
	out := &rules{Rules: r, networks: map[*siterules.Access][]netip.Prefix{}}
	for i := range r.Access {
		a := &r.Access[i]
		for _, n := range a.Networks {
			if p, err := siterules.ParseNetwork(n); err == nil {
				out.networks[a] = append(out.networks[a], p)
			}
		}
	}
	return out
}

// lets reports whether an address may come in as far as a rule for addresses says.
func (s *rules) lets(a *siterules.Access, from netip.Addr) bool {
	from = from.Unmap().WithZone("")
	in := false
	for _, p := range s.networks[a] {
		in = in || p.Contains(from)
	}
	return in == (a.Kind == siterules.OnlyFrom)
}

// passwords remembers the passwords that were right, so that not each picture of a page
// takes a hash, and hashes few at once.
type passwords struct {
	now  func() time.Time
	key  [32]byte
	work chan struct{}

	mu   sync.Mutex
	good map[[32]byte]time.Time
}

func newPasswords() *passwords {
	p := &passwords{now: time.Now, good: map[[32]byte]time.Time{}, work: make(chan struct{}, max(1, runtime.NumCPU()/2))}
	_, _ = rand.Read(p.key[:])
	return p
}

// nobody is hashed for a name that is not there, so that it takes as long.
var nobody, _ = bcrypt.GenerateFromPassword([]byte("nobody"), bcrypt.DefaultCost)

func (p *passwords) id(hash, password string) (id [32]byte) {
	m := hmac.New(sha256.New, p.key[:])
	_, _ = io.WriteString(m, hash+"\x00"+password)
	m.Sum(id[:0])
	return id
}

// known reports whether a password was right a short time ago.
func (p *passwords) known(hash, password string) bool {
	id := p.id(hash, password)
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now().Before(p.good[id])
}

var errBusyHashing = errors.New("too many passwords to look at")

func (p *passwords) right(ctx context.Context, hash, password string) (bool, error) {
	wait := time.NewTimer(passwordWait)
	defer wait.Stop()
	select {
	case p.work <- struct{}{}:
		defer func() { <-p.work }()
	case <-wait.C:
		return false, errBusyHashing
	case <-ctx.Done():
		return false, ctx.Err()
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return false, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if len(p.good) >= maxPasswords {
		for id, until := range p.good {
			if !now.Before(until) {
				delete(p.good, id)
			}
		}
		if len(p.good) >= maxPasswords {
			clear(p.good)
		}
	}
	p.good[p.id(hash, password)] = now.Add(passwordKept)
	return true, nil
}

// follow does what the rules say about a request. It returns true if that is the answer.
func (h *Handler) follow(w http.ResponseWriter, r *http.Request, t *Table, s *rules) (bool, error) {
	if len(s.Access) > 0 && !h.isServer(r) {
		// Some frameworks read another path than that of the request.
		r.Header.Del("X-Original-Url")
		r.Header.Del("X-Rewrite-Url")
		if done, err := h.admit(w, r, t, s); done || err != nil {
			return done, err
		}
	}
	to, forNow, ok := s.Lead(r.URL.EscapedPath(), r.URL.RawQuery)
	if !ok {
		return false, nil
	}
	status := http.StatusMovedPermanently
	switch get := r.Method == http.MethodGet || r.Method == http.MethodHead; {
	case !get && forNow:
		status = http.StatusTemporaryRedirect
	case !get:
		status = http.StatusPermanentRedirect
	case forNow:
		status = http.StatusFound
	}
	if !forNow {
		// Without this, browsers remember it for ever, a mistake too.
		w.Header().Set("Cache-Control", "max-age=86400")
	}
	w.Header().Set("Location", to)
	w.WriteHeader(status)
	return true, nil
}

// admit answers for whoever may not come in.
func (h *Handler) admit(w http.ResponseWriter, r *http.Request, t *Table, s *rules) (bool, error) {
	addresses, who := s.For(r.URL.Path)
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil && len(addresses) > 0 {
		return true, caddyhttp.Error(http.StatusForbidden, err)
	}
	for _, a := range addresses {
		if !s.lets(a, from.Addr()) {
			return true, caddyhttp.Error(http.StatusForbidden, errors.New("the site's rules do not let this address in"))
		}
	}
	if who == nil {
		return false, nil
	}
	name, password, given := r.BasicAuth()
	hash := string(nobody)
	for _, u := range who.Users {
		if u.Name == name {
			hash = u.Hash
		}
	}
	if given && !t.passwords.known(hash, password) {
		k := signInKey{host: normalise(r.Host), network: network(from.Addr()), limit: maxFailed, rule: true}
		undo, wait := t.signIns.try(k)
		if wait > 0 {
			serveLimited(w, r, wait)
			return true, nil
		}
		right, err := t.passwords.right(r.Context(), hash, password)
		if err != nil {
			return true, caddyhttp.Error(http.StatusServiceUnavailable, err)
		}
		if given = right && hash != string(nobody); given && undo != nil {
			undo()
		}
	}
	if !given {
		w.Header().Set("Www-Authenticate", `Basic realm=`+strconv.Quote(normalise(r.Host)+who.Path)+`, charset="UTF-8"`)
		passwordPage.serve(w, r, http.StatusUnauthorized)
		return true, nil
	}
	// The password is the edge's, and the site's program need not know it.
	r.Header.Del("Authorization")
	return false, nil
}

// isServer reports whether a request is a check of the server's own (packages visit and comparison), which
// comes from root on this machine. The projects' programs come over loopback, too.
func (h *Handler) isServer(r *http.Request) bool {
	if visitor(r) {
		return false
	}
	near, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	far, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if !ok || err != nil {
		return false
	}
	uid, err := h.owner(near, far)
	return err == nil && uid == 0
}

// compares reports whether the server itself asks, to compare a site that is closed with
// that of the old server (ADR-0064). Nobody else gets in with the header.
func (h *Handler) compares(r *http.Request) bool {
	asked := r.Header.Get(edgeapi.CompareHeader) != ""
	r.Header.Del(edgeapi.CompareHeader)
	return asked && h.isServer(r)
}

// shaped is an answer with the headers of a site's rules.
type shaped struct {
	*caddyhttp.ResponseWriterWrapper

	headers []siterules.Header
	begun   bool
}

func newShaped(w http.ResponseWriter, s *rules) *shaped {
	out := &shaped{ResponseWriterWrapper: &caddyhttp.ResponseWriterWrapper{ResponseWriter: w}}
	if s != nil {
		out.headers = s.Headers
	}
	return out
}

func (s *shaped) WriteHeader(status int) {
	if !s.begun && (status >= 200 || status == http.StatusSwitchingProtocols) {
		s.begun = true
		for _, h := range s.headers {
			if h.Value == "" {
				s.Header().Del(h.Name)
			} else {
				s.Header().Set(h.Name, h.Value)
			}
		}
	}
	s.ResponseWriterWrapper.WriteHeader(status)
}

func (s *shaped) Write(b []byte) (int, error) {
	if !s.begun {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriterWrapper.Write(b)
}

func (s *shaped) ReadFrom(r io.Reader) (int64, error) {
	if !s.begun {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriterWrapper.ReadFrom(r)
}

// failed shows a page for an error of the edge's own, the site's if it has one. Who is no
// browser gets the status alone.
func (sh *shared) failed(w *shaped, r *http.Request, s *rules, err error) error {
	var he caddyhttp.HandlerError
	if err == nil || w.begun || !errors.As(err, &he) {
		return err
	}
	var name string
	var page page
	switch {
	case he.StatusCode == http.StatusNotFound:
		page = notFoundPage
		if s != nil {
			name = s.Pages.NotFound
		}
	case he.StatusCode == http.StatusForbidden:
		page = forbiddenPage
		if s != nil {
			name = s.Pages.Forbidden
		}
	case he.StatusCode >= http.StatusBadGateway && he.StatusCode <= http.StatusGatewayTimeout:
		set, _ := sh.current()
		page = brokenPage.withStatus(set.StatusURL)
		if s != nil {
			name = s.Pages.Broken
		}
	default:
		return err
	}
	if he.StatusCode >= http.StatusInternalServerError {
		// Caddy writes down only what it answers itself.
		slog.WarnContext(r.Context(), "a site does not answer", "host", r.Host, "status", he.StatusCode, "error", err)
	}
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		w.WriteHeader(he.StatusCode)
		return nil
	}
	if name != "" && servePage(w, r, s.Rules, name, he.StatusCode) {
		return nil
	}
	page.serve(w, r, he.StatusCode)
	return nil
}

// servePage answers with a file of the site, and reports whether it could.
func servePage(w http.ResponseWriter, r *http.Request, s *edgeapi.Rules, name string, status int) bool {
	if s.Home == "" {
		return false
	}
	d, err := webfs.OpenDocroot(s.Home, s.Root)
	if err != nil {
		return false
	}
	defer func() { _ = d.Close() }()
	f, fi, err := d.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if fi.IsDir() || fi.Size() > maxPage {
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.CopyN(w, f, maxPage)
	}
	return true
}

// maxHead is how long a request's address and headers may be for a site with the filter,
// which looks at all of them. Apache and most apps take less.
const maxHead = 64 << 10

var errFilterBusy = errors.New("the project has too many requests to look at")

// filter shows ik-filter a request for the site's program (decisions 7 to 13), and returns
// an error if the site is not to get it. If the filter does not run, the site gets it.
func (h *Handler) filter(r *http.Request, s *rules) error {
	q := &attackfilter.Question{
		Site: s.Site, Project: s.Project, Refuse: s.Filter.Mode == siterules.Refuse, WordPress: s.WordPress,
		Method: r.Method, URI: r.RequestURI, Proto: r.Proto, Host: r.Host, Length: r.ContentLength,
	}
	if from, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		q.From = from.Addr().Unmap().WithZone("").String()
	}
	for _, e := range s.Filter.Exceptions {
		q.Exceptions = append(q.Exceptions, attackfilter.Exception{Rule: int(e.Rule), Path: e.Path})
	}
	size := len(q.URI)
	for name, values := range r.Header {
		for _, v := range values {
			size += len(name) + len(v)
			q.Head = append(q.Head, attackfilter.Line{Name: name, Value: v})
		}
	}
	if size > maxHead {
		if q.Refuse {
			return caddyhttp.Error(http.StatusRequestHeaderFieldsTooLarge, errors.New("the headers are too long to look at"))
		}
		return nil
	}
	slices.SortFunc(q.Head, func(a, b attackfilter.Line) int { return strings.Compare(a.Name, b.Name) })
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		// What is read goes to the site with the rest.
		b, err := io.ReadAll(io.LimitReader(r.Body, attackfilter.MaxBody))
		if err != nil {
			return caddyhttp.Error(http.StatusBadRequest, err)
		}
		q.Body = b
		r.Body = readBefore{io.MultiReader(bytes.NewReader(b), r.Body), r.Body}
	}
	a, err := h.app.sh.filter.Ask(r.Context(), q)
	switch {
	case err != nil:
		if r.Context().Err() != nil {
			return caddyhttp.Error(statusGone, r.Context().Err())
		}
		h.app.sh.unfiltered(err)
	case a.Busy:
		return errFilterBusy
	case a.Attack && q.Refuse:
		return caddyhttp.Error(http.StatusForbidden, errors.New("it looks like an attack"))
	}
	return nil
}

type readBefore struct {
	io.Reader
	io.Closer
}

// unfiltered says once a minute that the filter does not run.
func (sh *shared) unfiltered(err error) {
	now := time.Now().Unix()
	if last := sh.unfilteredAt.Load(); now-last >= 60 && sh.unfilteredAt.CompareAndSwap(last, now) {
		slog.Warn("requests pass that nothing looked at for attacks", "error", err)
	}
}
