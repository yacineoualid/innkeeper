// SPDX-License-Identifier: AGPL-3.0-only

package pagecache

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// maxPage is the largest page that is kept, uncompressed.
	maxPage = 2 << 20
	// lasts is how long after its time a page is shown while the site fails.
	lasts = time.Hour
	// overhead is about what a page takes besides its bytes.
	overhead = 1024
	// shares is how many projects can fill the whole cache: one has at most a
	// part of it.
	shares = 4
)

// entry is a page. All but its time to ask again and its places in the lists is
// never changed.
type entry struct {
	key     key
	account uint32
	header  http.Header
	// body is compressed, and size what it was before.
	body []byte
	size int
	tag  string
	// asked is when the site was asked for it.
	asked time.Time
	judgement

	// again is when to ask the site again after it failed; zero while it works.
	again time.Time
	// used and own are its places in the lists of the least used.
	used, own *list.Element
}

// dropped are the headers that say something of one answer on its way.
var dropped = []string{"Accept-Ranges", "Age", "Connection", "Content-Length", "Etag", "Keep-Alive", "Transfer-Encoding", Header}

func newEntry(k key, account uint32, header http.Header, body []byte, asked time.Time, j judgement) (*entry, error) {
	e := &entry{key: k, account: account, header: header.Clone(), size: len(body), asked: asked, judgement: j}
	for _, name := range dropped {
		e.header.Del(name)
	}
	if !strings.Contains(strings.ToLower(strings.Join(e.header["Vary"], ",")), "accept-encoding") {
		e.header.Add("Vary", "Accept-Encoding")
	}
	sum := sha256.Sum256(body)
	e.tag = `W/"` + hex.EncodeToString(sum[:12]) + `"`
	e.header.Set("ETag", e.tag)
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write(body); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	e.body = bytes.Clone(b.Bytes()) // without the buffer's spare room
	return e, nil
}

func (e *entry) cost() int64 {
	n := len(e.body) + len(e.key.path) + len(e.key.query) + overhead
	for name, values := range e.header {
		n += len(name)
		for _, v := range values {
			n += len(v)
		}
	}
	return int64(n)
}

// fresh reports whether a page's time is not over.
func (e *entry) fresh(now time.Time) bool { return now.Sub(e.asked) < e.keep }

// soon reports whether it is over soon: then is the moment for a new one, so
// that nobody waits for it.
func (e *entry) soon(now time.Time) bool { return now.Sub(e.asked) >= e.keep-e.keep/5 }

// lasting reports whether a page may be shown while the site fails.
func (e *entry) lasting(now time.Time) bool {
	return e.outlives && now.Sub(e.asked) < e.keep+lasts
}

func (e *entry) serve(w http.ResponseWriter, r *http.Request, now time.Time, how string) {
	h := w.Header()
	for name, values := range e.header {
		h[name] = slices.Clone(values)
	}
	h.Set(Header, how)
	if how != Miss {
		h.Set("Age", strconv.Itoa(int(now.Sub(e.asked)/time.Second)))
	}
	if has(r.Header["If-None-Match"], e.tag) {
		h.Del("Content-Type")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if takesGzip(r.Header) {
		h.Set("Content-Encoding", "gzip")
		h.Set("Content-Length", strconv.Itoa(len(e.body)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(e.body) // the visitor may be gone
		}
		return
	}
	h.Set("Content-Length", strconv.Itoa(e.size))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if z, err := gzip.NewReader(bytes.NewReader(e.body)); err == nil {
		_, _ = io.Copy(w, z) //nolint:gosec // our own, of a known size
	}
}

// share is what an account has in the cache.
type share struct {
	bytes int64
	used  *list.List // of *entry, the last used first
	// asking is how many requests to its sites are on their way.
	asking int
}

func (c *Cache) share(account uint32) *share {
	s := c.accounts[account]
	if s == nil {
		s = &share{used: list.New()}
		c.accounts[account] = s
	}
	return s
}

// put keeps a page, in the place of the one before, and lets those go that
// nobody has used for longest.
func (c *Cache) put(e *entry) {
	if old := c.pages[e.key.host][e.key]; old != nil {
		c.remove(old)
	}
	cost := e.cost()
	if cost > c.limit/shares {
		return
	}
	s := c.share(e.account)
	for s.bytes+cost > c.limit/shares {
		c.remove(s.used.Back().Value.(*entry)) //nolint:forcetypeassert // only entries are in the lists
	}
	for c.bytes+cost > c.limit {
		c.remove(c.used.Back().Value.(*entry)) //nolint:forcetypeassert // as above
	}
	pages := c.pages[e.key.host]
	if pages == nil {
		pages = map[key]*entry{}
		c.pages[e.key.host] = pages
	}
	pages[e.key] = e
	e.used, e.own = c.used.PushFront(e), s.used.PushFront(e)
	c.bytes += cost
	s.bytes += cost
}

func (c *Cache) remove(e *entry) {
	pages := c.pages[e.key.host]
	if pages[e.key] != e {
		return
	}
	delete(pages, e.key)
	if len(pages) == 0 {
		delete(c.pages, e.key.host)
	}
	s, cost := c.share(e.account), e.cost()
	c.used.Remove(e.used)
	s.used.Remove(e.own)
	c.bytes -= cost
	s.bytes -= cost
	c.leave(e.account, s)
}

// leave forgets an account that has nothing here.
func (c *Cache) leave(account uint32, s *share) {
	if s.used.Len() == 0 && s.asking == 0 {
		delete(c.accounts, account)
	}
}

func (c *Cache) touch(e *entry) {
	c.used.MoveToFront(e.used)
	c.share(e.account).used.MoveToFront(e.own)
}
