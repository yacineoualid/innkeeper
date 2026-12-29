// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
)

// A closed site (ADR-0027, decision 4) lets in only the browsers that have
// its key, which its owner gets from the panel. The table holds the key's
// SHA-256, so neither the table nor its file on disk opens the site.

const (
	// keyCookie carries the key. With the prefix __Host-, browsers take it
	// only from the site itself over HTTPS, not from a subdomain.
	keyCookie = "__Host-innkeeper-open"
	// keyCookieAge is how long a browser is let in without a new key.
	keyCookieAge = 30 * 24 * time.Hour
	// maxKey is more than the longest key.
	maxKey = 256
)

// parseLock reads a route's lock; nil for a site that is open.
func parseLock(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha256.Size || hex.EncodeToString(b) != s {
		return nil, errors.New("the lock is not a SHA-256 in lower-case hexadecimal")
	}
	return b, nil
}

// opens reports whether key is the one whose hash is lock.
func opens(lock []byte, key string) bool {
	sum := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare(sum[:], lock) == 1
}

// admits reports whether the site is open, or the request has its key.
func (s *site) admits(r *http.Request) bool {
	if s.lock == nil {
		return true
	}
	for _, c := range r.CookiesNamed(keyCookie) {
		if opens(s.lock, c.Value) {
			return true
		}
	}
	return false
}

// dropKey takes the key's cookie out of a request, so that no app sees it.
// The other cookies stay as the browser sent them.
func dropKey(h http.Header) {
	lines := h["Cookie"]
	kept := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		if !strings.Contains(line, keyCookie) {
			kept = append(kept, line)
			continue
		}
		var parts []string
		for part := range strings.SplitSeq(line, ";") {
			name, _, _ := strings.Cut(part, "=")
			if strings.TrimSpace(name) == keyCookie {
				changed = true
				continue
			}
			parts = append(parts, part)
		}
		if rest := strings.TrimSpace(strings.Join(parts, ";")); rest != "" {
			kept = append(kept, rest)
		}
	}
	switch {
	case !changed:
	case len(kept) == 0:
		h.Del("Cookie")
	default:
		h["Cookie"] = kept
	}
}

// serveOpen answers edgeapi.OpenPath: the page that takes the key from the address,
// and the key itself, for which the browser gets the cookie. A site that is
// open takes any key, so that the panel's link still leads to it.
func serveOpen(w http.ResponseWriter, r *http.Request, lock []byte) error {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		w.Header().Set("X-Robots-Tag", "noindex")
		openPage.serve(w, r, http.StatusOK)
		return nil
	case http.MethodPost:
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		return caddyhttp.Error(http.StatusMethodNotAllowed, errors.New("the page that opens a site takes GET, HEAD and POST"))
	}
	w.Header().Set("Cache-Control", "no-store")
	if lock != nil {
		key, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxKey))
		if err != nil {
			return caddyhttp.Error(http.StatusBadRequest, err)
		}
		if !opens(lock, string(key)) {
			w.WriteHeader(http.StatusForbidden)
			return nil
		}
		http.SetCookie(w, &http.Cookie{
			Name: keyCookie, Value: string(key), Path: "/", MaxAge: int(keyCookieAge / time.Second),
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// serveClosed answers for a closed site. The status tells search engines to
// come back later and to keep what they know of the site, so the page has no
// "noindex", which would make them forget it.
func serveClosed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "3600")
	closedPage.serve(w, r, http.StatusServiceUnavailable)
}

// serveSuspended answers for a site of a suspended project, with the same status. Why
// it is so is between its host and its owner, and not for visitors. Whoever came to report
// something finds the way to the panel's page for that (ADR-0052).
func serveSuspended(w http.ResponseWriter, r *http.Request, panel string) {
	w.Header().Set("Retry-After", "3600")
	link := ""
	if panel != "" {
		at := "https://" + r.Host + r.URL.RequestURI()
		if len(at) > maxReported {
			at = "https://" + r.Host + "/"
		}
		link = `<p><a href="https://` + html.EscapeString(panel) + "/report?address=" + url.QueryEscape(at) + `" rel="nofollow">Report something</a></p>` + "\n"
	}
	p := suspendedPage
	p.body = strings.Replace(p.body, "{{report}}", link, 1)
	p.serve(w, r, http.StatusServiceUnavailable)
}

// maxReported bounds the address that the link to the page for reports has.
const maxReported = 1500

//go:embed pages
var pageFiles embed.FS

var (
	closedPage    = newPage("closed.html")
	suspendedPage = newPage("suspended.html")
	openPage      = newPage("open.html")
	limitedPage   = newPage("limited.html")
	busyPage      = newPage("busy.html")
	awayPage      = newPage("away.html")
	brandAwayPage = newPage("away-brand.html")

	// For the edge's own errors, where a site has no page of its own.
	notFoundPage  = newPage("notfound.html")
	forbiddenPage = newPage("forbidden.html")
	brokenPage    = newPage("broken.html")
	passwordPage  = newPage("password.html")
)

// page is one of the edge's own pages, whole: its style and script are in
// it, and its policy allows those two alone.
type page struct {
	body   string
	policy string
}

func newPage(name string) page {
	css, js := pageFile("page.css"), pageFile("open.js")
	p := page{body: strings.NewReplacer("{{css}}", css, "{{js}}", js).Replace(pageFile(name))}
	p.policy = "default-src 'none'; style-src " + sourceHash(css) + "; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	if strings.Contains(p.body, "<script>") {
		p.policy += "; script-src " + sourceHash(js) + "; connect-src 'self'"
	}
	return p
}

// pageFile reads an embedded file, which is there or the build failed.
func pageFile(name string) string {
	b, err := pageFiles.ReadFile("pages/" + name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// sourceHash is how a content security policy names an inline style or script.
func sourceHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// withStatus returns the page with a link to where the host says how its servers are, if there is
// such a page.
func (p page) withStatus(at string) page {
	link := ""
	if at != "" {
		link = `<p><a href="` + html.EscapeString(at) + `" rel="nofollow">How the server is</a></p>` + "\n"
	}
	p.body = strings.Replace(p.body, "{{status}}", link, 1)
	return p
}

func (p page) serve(w http.ResponseWriter, r *http.Request, status int) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", p.policy)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, p.body)
	}
}
