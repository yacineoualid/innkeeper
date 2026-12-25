// SPDX-License-Identifier: AGPL-3.0-only

package pagecache

import (
	"mime"
	"net/http"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxTarget is the longest path and query that a page is kept under.
const maxTarget = 2048

// key is what a page is kept under: all that the site is told of a visitor.
type key struct {
	host string
	// path is as the visitor's browser wrote it, and query without what only
	// tracks people.
	path, query string
	phone       bool
}

// question returns the key of what a request asks for. ok is false if the site
// may have an answer of its own for this visitor (ADR-0032, decision 4).
func question(r *http.Request, host string) (k key, ok bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		return key{}, false
	}
	// A site may write the host that it is asked for into its links. Browsers
	// write it as it is in the routing table.
	if r.Host != host || r.URL.ForceQuery {
		return key{}, false
	}
	for name, values := range r.Header {
		switch {
		case name == "Cookie":
			for _, line := range values {
				if !harmless(line) {
					return key{}, false
				}
			}
		case name == "Accept":
			if !takesPages(values) {
				return key{}, false
			}
		case name == "Connection":
			for _, v := range values {
				if !strings.EqualFold(v, "keep-alive") && !strings.EqualFold(v, "close") {
					return key{}, false
				}
			}
		case !common[name] && !slices.ContainsFunc(commonPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }):
			return key{}, false
		}
	}
	k = key{host: host, path: r.URL.EscapedPath(), query: withoutTracking(r.URL.RawQuery), phone: phone(r.Header)}
	return k, len(k.path)+len(k.query) <= maxTarget
}

// common are the headers that browsers, search engines and proxies send with
// everything. A request with any other says something that the site may answer
// to, such as one of a script for a part of a page, so it goes to the site.
var common = set(
	"Accept-Charset", "Accept-Encoding", "Accept-Language", "Alt-Used", "Cache-Control", "Cdn-Loop", "Content-Length", "Device-Memory",
	"Dnt", "Downlink", "Dpr", "Forwarded", "From", "If-Modified-Since", "If-None-Match", "Keep-Alive", "Pragma", "Priority",
	"Purpose", "Referer", "Rtt", "Save-Data", "Sec-Gpc", "Sec-Purpose", "Te", "True-Client-Ip", "Upgrade-Insecure-Requests",
	"User-Agent", "Via", "Viewport-Width", "Width", "X-Moz", "X-Purpose", "X-Real-Ip",
	"Ect", //nolint:misspell // the "effective connection type"
)

var commonPrefixes = []string{"Sec-Fetch-", "Sec-Ch-", "Cf-", "X-Forwarded-"}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[textproto.CanonicalMIMEHeaderKey(n)] = true
	}
	return m
}

// takesPages reports whether a request is one of a browser for a page or a
// file, and not one of a program for data at the same address.
func takesPages(accept []string) bool {
	a := strings.ToLower(strings.Join(accept, ","))
	return a == "" || !strings.Contains(a, "json") && (strings.Contains(a, "text/html") || strings.Contains(a, "*/*"))
}

// phone reports whether a visitor has a phone, in the way WordPress does: some
// sites have another look for those.
func phone(h http.Header) bool {
	if says := h.Get("Sec-Ch-Ua-Mobile"); says != "" {
		return says == "?1"
	}
	agent := h.Get("User-Agent")
	return slices.ContainsFunc([]string{"Mobile", "Android", "Silk/", "Kindle", "BlackBerry", "Opera Mini", "Opera Mobi"},
		func(s string) bool { return strings.Contains(agent, s) })
}

// harmless reports whether a request's cookies are only those that scripts in
// the browser keep for themselves: of statistics, advertisements, and the
// question whether these may be there. Sites do not read them on the server.
func harmless(line string) bool {
	for part := range strings.SplitSeq(line, ";") {
		name, _, _ := strings.Cut(strings.TrimSpace(part), "=")
		if name != "" && !harmlessCookies[name] && !slices.ContainsFunc(harmlessPrefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
			return false
		}
	}
	return true
}

var harmlessCookies = map[string]bool{
	"_ga": true, "_gid": true, "_gat": true, "_fbp": true, "_fbc": true, "_clck": true, "_clsk": true, "_uetsid": true, "_uetvid": true,
	"_ttp": true, "_pin_unauth": true, "_scid": true, "__gads": true, "__gpi": true, "__eoi": true, "__hstc": true, "__hssc": true,
	"__hssrc": true, "hubspotutk": true, "ajs_anonymous_id": true, "__cf_bm": true, "cf_clearance": true,
	// Of tools that ask for consent in the browser.
	"cookieyes-consent": true, "CookieConsent": true, "OptanonConsent": true, "OptanonAlertBoxClosed": true, "borlabs-cookie": true,
	"didomi_token": true, "euconsent-v2": true,
	// WordPress sets it on its sign-in page, to see if cookies work.
	"wordpress_test_cookie": true,
}

var harmlessPrefixes = []string{"_ga_", "_gat_", "_dc_gtm_", "_gcl_", "_pk_", "mtm_", "_hj", "__utm", "_ym_", "cmplz_", "_iub_cs-"}

// withoutTracking takes out of a query what advertisements and newsletters add
// to a link to know who followed it. The rest stays as it is, in its order.
func withoutTracking(query string) string {
	if query == "" {
		return ""
	}
	var kept []string
	for part := range strings.SplitSeq(query, "&") {
		name, _, _ := strings.Cut(part, "=")
		name = strings.ToLower(name)
		if tracking[name] || strings.HasPrefix(name, "utm_") || strings.HasPrefix(name, "mtm_") || strings.HasPrefix(name, "pk_") {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "&")
}

var tracking = map[string]bool{
	"fbclid": true, "gclid": true, "gclsrc": true, "dclid": true, "gbraid": true, "wbraid": true, "msclkid": true, "yclid": true,
	"twclid": true, "ttclid": true, "igshid": true, "li_fat_id": true, "srsltid": true, "epik": true, "mc_cid": true, "mc_eid": true,
	"_ga": true, "_gl": true, "_hsenc": true, "_hsmi": true, "hsctatracking": true, "mkt_tok": true, "s_kwcid": true, "ef_id": true,
	"vero_id": true, "oly_enc_id": true,
}

// judgement says for how long an answer may be kept, and whether after that it
// may be shown if the site fails.
type judgement struct {
	keep     time.Duration
	outlives bool
}

// judge looks at an answer: one that is the same for everybody is kept for
// most, or less if the site says so. keep is 0 for one that is not to be kept.
func judge(status int, h http.Header, most time.Duration) judgement {
	kind := kindOf(h.Get("Content-Type"))
	if status != http.StatusOK || kind == other || len(h["Set-Cookie"]) > 0 || len(h["Www-Authenticate"]) > 0 || len(h["Trailer"]) > 0 {
		return judgement{}
	}
	if n, err := strconv.ParseInt(h.Get("Content-Length"), 10, 64); err == nil && n > maxPage {
		return judgement{}
	}
	for _, line := range h["Vary"] {
		for name := range strings.SplitSeq(line, ",") {
			// Whoever gets a page from here has no cookie that the site reads,
			// and neither had the request that brought it.
			if name = strings.TrimSpace(name); name != "" && !strings.EqualFold(name, "Accept-Encoding") && !strings.EqualFold(name, "Cookie") {
				return judgement{}
			}
		}
	}
	// A number to be used once.
	for _, line := range h["Content-Security-Policy"] {
		if strings.Contains(line, "'nonce-") {
			return judgement{}
		}
	}
	j := judgement{keep: most, outlives: true}
	age, shared := time.Duration(-1), false
	said := false
	for _, line := range h["Cache-Control"] {
		for part := range strings.SplitSeq(line, ",") {
			said = true
			name, value, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch strings.ToLower(name) {
			case "private", "no-store", "no-cache":
				return judgement{}
			case "must-revalidate", "proxy-revalidate":
				j.outlives = false
			case "s-maxage":
				age, shared = seconds(value), true
			case "max-age":
				if !shared {
					age = seconds(value)
				}
			}
		}
	}
	if !said {
		if strings.Contains(strings.ToLower(h.Get("Pragma")), "no-cache") {
			return judgement{}
		}
		if until := h.Get("Expires"); until != "" {
			t, err := http.ParseTime(until)
			if err != nil {
				return judgement{}
			}
			age = max(time.Until(t), 0)
		}
	}
	if age < 0 && kind == data {
		// Data without a word on its age may be another each time.
		return judgement{}
	}
	if age >= 0 {
		j.keep = min(j.keep, age)
	}
	return j
}

func seconds(s string) time.Duration {
	n, err := strconv.ParseUint(strings.Trim(s, `"`), 10, 31)
	if err != nil {
		return 0
	}
	return time.Duration(n) * time.Second //nolint:gosec // 31 bits
}

// Kinds of content.
const (
	other = iota // images, films, archives: not kept
	page         // pages, and what they are made of
	data
)

func kindOf(contentType string) int {
	t, _, err := mime.ParseMediaType(contentType)
	switch {
	case err != nil || t == "text/event-stream":
		return other
	case t == "text/html", t == "text/css", t == "text/javascript", t == "text/xml", t == "application/javascript", t == "application/xml",
		t == "application/x-javascript", strings.HasSuffix(t, "+xml"):
		return page
	case strings.HasPrefix(t, "text/"), t == "application/json", strings.HasSuffix(t, "+json"):
		return data
	}
	return other
}

// takesGzip reads Accept-Encoding.
func takesGzip(h http.Header) bool {
	takes := false
	for part := range strings.SplitSeq(strings.Join(h["Accept-Encoding"], ","), ",") {
		name, params, _ := strings.Cut(part, ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "gzip" && name != "*" {
			continue
		}
		q, weighed := strings.CutPrefix(strings.ReplaceAll(strings.ToLower(params), " ", ""), "q=")
		f, err := strconv.ParseFloat(q, 64)
		yes := !weighed || err == nil && f > 0
		if name == "gzip" {
			return yes
		}
		takes = yes
	}
	return takes
}

// has reports whether If-None-Match names a tag.
func has(lines []string, tag string) bool {
	for _, line := range lines {
		for t := range strings.SplitSeq(line, ",") {
			if t = strings.TrimSpace(t); t == "*" || strings.TrimPrefix(t, "W/") == strings.TrimPrefix(tag, "W/") {
				return true
			}
		}
	}
	return false
}
