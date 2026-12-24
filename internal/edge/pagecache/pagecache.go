// SPDX-License-Identifier: AGPL-3.0-only

// Package pagecache keeps the pages of sites in memory, so that a site makes a
// page once and not for each visitor (ADR-0032).
//
// It keeps only what is the same for everybody. A visitor whose request says
// anything of its own, such as with a cookie, gets an answer of the site's
// (question). An answer is kept only if nothing speaks against it (judge).
//
// What it keeps, it asks for itself. That request has the address, whether the
// visitor has a phone, and nothing else of theirs. So nobody can have a page
// kept that only looks as it does because of what they sent.
//
// It asks only for what is known to be worth it. The first who asks for an
// address gets the site's own answer. Links that work once, such as those for a
// new password, are thus never used up here. If that answer may be kept, the
// next one who asks within ten minutes has the cache fetch it.
package pagecache

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

// Header says in each answer of a site with a cache where it came from.
const Header = "Innkeeper-Cache"

// What Header says.
const (
	Hit   = "hit"   // from the cache
	Miss  = "miss"  // from the site just now, and it can be kept
	Pass  = "pass"  // from the site, for this visitor only
	Stale = "stale" // the last page that worked, as the site fails
)

const (
	// retry is how long a site that failed is left alone.
	retry = 10 * time.Second
	// patience is how long a visitor waits for a new page if there is an old
	// one, and guess how long to know whether a page can be kept.
	patience = 10 * time.Second
	guess    = 5 * time.Second
	// longest is how long the cache's own request may take.
	longest = 2 * time.Minute
	// worthFor and notFor are how long it is remembered that an answer can be
	// kept, or cannot.
	worthFor = 10 * time.Minute
	notFor   = time.Minute
	// maxVerdicts is how many of these are remembered.
	maxVerdicts = 1 << 16
	// maxAsking is how many requests of the cache's own are on their way at
	// once, and maxShare how many of them to the sites of one account.
	maxAsking = 64
	maxShare  = 8
)

// Nobody is the address that the cache's own requests come from, for the site.
// It is one that nobody has (RFC 5737). It is not this server's: some programs
// show more to that one.
const Nobody = "192.0.2.1"

// Handler answers a request, or returns an error if it cannot.
type Handler func(http.ResponseWriter, *http.Request) error

// Site is what the cache knows of the site that is asked.
type Site struct {
	// Host is the site's host as in the routing table.
	Host string
	// Account shares a part of the cache among its sites.
	Account uint32
	// Keep is how long a page is kept.
	Keep time.Duration
}

// Cache keeps pages. Make one with New.
type Cache struct {
	limit int64
	seed  maphash.Seed

	mu       sync.Mutex
	bytes    int64
	pages    map[string]map[key]*entry // by host
	used     *list.List                // of *entry, the last used first
	accounts map[uint32]*share
	verdicts map[uint64]verdict
	looks    map[key]*look
	fetches  map[key]*fetch
}

// verdict is what is known of an address without a page.
type verdict struct {
	worth bool
	// own says that the answer was one to the cache's own request, which
	// counts for more than one to a visitor's.
	own   bool
	until time.Time
}

// look is the first request for an address, on its way.
type look struct{ done chan struct{} }

// fetch is a request of the cache's own on its way. All but dropped is set
// before done is closed.
type fetch struct {
	done chan struct{}
	page *entry
	// failed is an answer that says that the site does not work, and err why
	// there is none.
	failed *record
	err    error
	// dropped is set if the site changed since: the answer may be the old one.
	dropped bool
}

// New returns a cache that takes up to limit bytes.
func New(limit int64) *Cache {
	return &Cache{
		limit: limit, seed: maphash.MakeSeed(), pages: map[string]map[key]*entry{}, used: list.New(), accounts: map[uint32]*share{},
		verdicts: map[uint64]verdict{}, looks: map[key]*look{}, fetches: map[key]*fetch{},
	}
}

// Stats is what the cache holds.
type Stats struct {
	Pages        int
	Bytes, Limit int64
}

// Stats counts.
func (c *Cache) Stats() Stats {
	if c == nil {
		return Stats{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return Stats{Pages: c.used.Len(), Bytes: c.bytes, Limit: c.limit}
}

// Empty forgets a host's pages. With paths, only those at and below them, but
// for "/", which is one page. What the site was asked for before is not kept
// either.
func (c *Cache) Empty(host string, paths ...string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.pages[host] {
		if under(k.path, paths) {
			c.remove(e)
		}
	}
	for k, f := range c.fetches {
		if k.host == host && under(k.path, paths) {
			f.dropped = true
			delete(c.fetches, k)
		}
	}
}

func under(path string, paths []string) bool {
	if len(paths) == 0 {
		return true
	}
	path = plain(path)
	for _, p := range paths {
		p = plain(p)
		if path == p || p != "/" && strings.HasPrefix(path, strings.TrimSuffix(p, "/")+"/") {
			return true
		}
	}
	return false
}

// plain is a path without its escapes, of which there are several ways to write
// the same.
func plain(path string) string {
	if p, err := url.PathUnescape(path); err == nil {
		return p
	}
	return path
}

// Serve answers a request from the cache, or has pass send it to the site as it
// is. ask sends the site a request of the cache's own.
func (c *Cache) Serve(w http.ResponseWriter, r *http.Request, s Site, pass, ask Handler) error {
	k, ok := question(r, s.Host)
	if !ok {
		return pass(&watch{ResponseWriterWrapper: wrap(w), how: Pass}, r)
	}
	for waited := false; ; waited = true {
		now := time.Now()
		c.mu.Lock()
		e := c.pages[k.host][k]
		if e != nil && e.fresh(now) {
			if e.soon(now) && now.After(e.again) {
				c.start(k, s, r, ask)
			}
			c.touch(e)
			c.mu.Unlock()
			e.serve(w, r, now, Hit)
			return nil
		}
		if e != nil && !e.lasting(now) {
			c.remove(e)
			e = nil
		}
		if e != nil && !e.again.IsZero() {
			// The site failed. Nobody waits for it to fail again.
			if now.After(e.again) {
				c.start(k, s, r, ask)
			}
			c.touch(e)
			c.mu.Unlock()
			e.serve(w, r, now, Stale)
			return nil
		}
		v, known := c.verdict(k, now)
		if r.Method == http.MethodGet && (e != nil || known && v.worth || c.fetches[k] != nil) {
			if f := c.start(k, s, r, ask); f != nil {
				c.mu.Unlock()
				return c.await(w, r, k, s, f, e, pass)
			}
			known = true // too many are on their way: this one goes by itself
		}
		l := c.looks[k]
		if known || waited && l != nil || r.Method != http.MethodGet {
			c.mu.Unlock()
			return c.pass(w, r, k, s, pass)
		}
		if l == nil {
			l = &look{done: make(chan struct{})}
			c.looks[k] = l
			c.mu.Unlock()
			defer c.looked(k, l)
			return c.pass(w, r, k, s, pass)
		}
		c.mu.Unlock()
		t := time.NewTimer(guess)
		select {
		case <-l.done:
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			return r.Context().Err()
		}
		t.Stop()
	}
}

// pass has the site answer, and learns from that whether the answer to this
// address can be kept.
func (c *Cache) pass(w http.ResponseWriter, r *http.Request, k key, s Site, pass Handler) error {
	o := &watch{ResponseWriterWrapper: wrap(w), how: Pass}
	o.seen = func(status int, h http.Header) {
		// These say nothing of the page itself.
		if status != http.StatusNotModified && status < http.StatusInternalServerError && r.Method == http.MethodGet {
			c.mu.Lock()
			if c.learn(k, judge(status, h, s.Keep).keep > 0, false) {
				o.how = Miss
			}
			c.mu.Unlock()
		}
		c.mu.Lock()
		l := c.looks[k]
		c.mu.Unlock()
		if l != nil {
			c.looked(k, l)
		}
	}
	return pass(o, r)
}

// looked ends the wait of those who asked at the same time.
func (c *Cache) looked(k key, l *look) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.looks[k] == l {
		delete(c.looks, k)
		close(l.done)
	}
}

func (c *Cache) verdict(k key, now time.Time) (verdict, bool) {
	v, ok := c.verdicts[maphash.Comparable(c.seed, k)]
	return v, ok && now.Before(v.until)
}

// learn remembers whether an address is worth it, and returns what is known of
// it then.
func (c *Cache) learn(k key, worth, own bool) bool {
	now := time.Now()
	if v, known := c.verdict(k, now); known && v.own && !v.worth && !own {
		return false
	}
	if len(c.verdicts) >= maxVerdicts {
		for h, v := range c.verdicts {
			if !now.Before(v.until) {
				delete(c.verdicts, h)
			}
		}
		if len(c.verdicts) > maxVerdicts*3/4 {
			clear(c.verdicts)
		}
	}
	v := verdict{worth: worth, own: own, until: now.Add(notFor)}
	if worth {
		v.until = now.Add(worthFor)
	}
	c.verdicts[maphash.Comparable(c.seed, k)] = v
	return worth
}

// await answers with what the cache's own request brings. old is a page whose
// time is over, or nil.
func (c *Cache) await(w http.ResponseWriter, r *http.Request, k key, s Site, f *fetch, old *entry, pass Handler) error {
	var enough <-chan time.Time
	if old != nil {
		t := time.NewTimer(patience)
		defer t.Stop()
		enough = t.C
	}
	select {
	case <-f.done:
	case <-enough:
		if !c.has(old) { // emptied since
			return c.pass(w, r, k, s, pass)
		}
		old.serve(w, r, time.Now(), Stale)
		return nil
	case <-r.Context().Done():
		return r.Context().Err()
	}
	switch {
	case f.page != nil:
		f.page.serve(w, r, time.Now(), Miss)
		return nil
	case f.failed == nil && f.err == nil:
		// It cannot be kept after all: each has their own.
		return c.pass(w, r, k, s, pass)
	case old != nil && c.has(old):
		old.serve(w, r, time.Now(), Stale)
		return nil
	case f.err != nil:
		return f.err
	}
	f.failed.serve(w)
	return nil
}

// has reports whether a page is still kept.
func (c *Cache) has(e *entry) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pages[e.key.host][e.key] == e
}

// start sends the site the cache's own request, unless one is on its way. It
// returns nil if there are too many already.
func (c *Cache) start(k key, s Site, r *http.Request, ask Handler) *fetch {
	if f := c.fetches[k]; f != nil {
		return f
	}
	sh := c.share(s.Account)
	if len(c.fetches) >= maxAsking || sh.asking >= maxShare {
		c.leave(s.Account, sh)
		return nil
	}
	sh.asking++
	f := &fetch{done: make(chan struct{})}
	c.fetches[k] = f
	// Not the visitor's own: they may leave, and others wait for it.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), longest)
	own := request(k, r).WithContext(ctx)
	go func() {
		defer cancel()
		c.fetch(f, k, s, own, ask)
	}()
	return f
}

// agents are what the cache says it is, as sites look for certain words.
var agents = map[bool]string{
	false: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Safari/537.36 InnkeeperCache",
	true:  "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Mobile Safari/537.36 InnkeeperCache",
}

// request is the cache's own for a key. Of the visitor's it has the address and
// the connection's encryption.
func request(k key, r *http.Request) *http.Request {
	u := &url.URL{Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: k.query}
	mobile := "?0"
	if k.phone {
		mobile = "?1"
	}
	return &http.Request{
		Method: http.MethodGet, URL: u, RequestURI: u.RequestURI(), Host: k.host, RemoteAddr: Nobody + ":0", TLS: r.TLS,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Body: http.NoBody,
		Header: http.Header{
			"Accept":           {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
			"Accept-Encoding":  {"identity"},
			"Sec-Ch-Ua-Mobile": {mobile},
			"User-Agent":       {agents[k.phone]},
		},
	}
}

func (c *Cache) fetch(f *fetch, k key, s Site, r *http.Request, ask Handler) {
	asked := time.Now()
	rec := &record{header: http.Header{}}
	err := try(ask, rec, r)
	var e *entry
	switch {
	case rec.tooLarge:
	case err != nil:
		f.err = err
	case rec.status >= http.StatusInternalServerError:
		// All who wait get it, so it must not have what was for one.
		rec.sent.Del("Set-Cookie")
		f.failed = rec
	default:
		if j := judge(rec.status, rec.sent, s.Keep); j.keep > 0 && rec.sent.Get("Content-Encoding") == "" && len(rec.body) > 0 {
			if e, err = newEntry(k, s.Account, rec.sent, rec.body, asked, j); err != nil {
				e = nil
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(f.done)
	sh := c.share(s.Account)
	sh.asking--
	defer c.leave(s.Account, sh)
	f.page = e
	if f.dropped {
		return
	}
	delete(c.fetches, k)
	old := c.pages[k.host][k]
	switch {
	case e != nil:
		c.put(e)
		c.learn(k, true, true)
	case f.err != nil || f.failed != nil:
		if old != nil {
			old.again = time.Now().Add(retry)
		}
	default:
		if old != nil {
			c.remove(old)
		}
		c.learn(k, false, true)
	}
}

// try has the site answer. The reverse proxy panics if an answer ends early,
// which here is nobody's connection to cut.
func try(ask Handler, w http.ResponseWriter, r *http.Request) (err error) {
	defer func() {
		if p := recover(); p != nil {
			if e, ok := p.(error); ok && errors.Is(e, http.ErrAbortHandler) {
				err = caddyhttp.Error(http.StatusBadGateway, errors.New("the site's answer ended early"))
				return
			}
			err = caddyhttp.Error(http.StatusInternalServerError, fmt.Errorf("panic: %v", p))
		}
	}()
	return ask(w, r)
}

// record keeps an answer.
type record struct {
	header   http.Header // as handlers set it
	sent     http.Header // as it was when the answer began
	status   int
	body     []byte
	tooLarge bool
}

func (r *record) Header() http.Header { return r.header }

func (r *record) WriteHeader(status int) {
	if r.status == 0 && status >= http.StatusOK {
		r.status, r.sent = status, r.header.Clone()
	}
}

var errTooLarge = errors.New("the page is too large to be kept")

func (r *record) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if len(r.body)+len(b) > maxPage {
		r.tooLarge = true
		return 0, errTooLarge
	}
	r.body = append(r.body, b...)
	return len(b), nil
}

func (r *record) serve(w http.ResponseWriter) {
	h := w.Header()
	for name, values := range r.sent {
		h[name] = append([]string(nil), values...)
	}
	h.Set(Header, Miss)
	w.WriteHeader(r.status)
	_, _ = w.Write(r.body) // the visitor may be gone
}

// watch says where an answer comes from, and has somebody look at how it
// begins.
type watch struct {
	*caddyhttp.ResponseWriterWrapper
	how   string
	seen  func(status int, h http.Header)
	begun bool
}

func wrap(w http.ResponseWriter) *caddyhttp.ResponseWriterWrapper {
	return &caddyhttp.ResponseWriterWrapper{ResponseWriter: w}
}

func (o *watch) begin(status int) {
	if o.begun || status < http.StatusOK && status != http.StatusSwitchingProtocols {
		return
	}
	o.begun = true
	if o.seen != nil {
		o.seen(status, o.Header())
	}
	o.Header().Set(Header, o.how)
}

func (o *watch) WriteHeader(status int) {
	o.begin(status)
	o.ResponseWriterWrapper.WriteHeader(status)
}

func (o *watch) Write(b []byte) (int, error) {
	o.begin(http.StatusOK)
	return o.ResponseWriterWrapper.Write(b)
}
