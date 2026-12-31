// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"mime"
	"net/http"
	"path"
	"strings"
)

// opensPage reports whether a request is somebody's who opens a page of a site
// (ADR-0077). What it goes by is looked at here, and kept nowhere.
//
// A page that the browser fetches ahead counts as well: when somebody then opens
// it, no other request comes. WordPress has Chrome do that as soon as a link is
// pressed.
func opensPage(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	// Browsers say what a request is for: a frame, a script or a picture in a page is no page that somebody
	// opened. Older ones do not say it, nor does any over plain HTTP.
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" && dest != "document" {
		return false
	} else if dest == "" && (r.Header.Get("X-Requested-With") != "" || !strings.Contains(r.Header.Get("Accept"), "text/html")) {
		return false
	}
	return !behindSignIn(r.URL.Path) && fromBrowser(r.UserAgent())
}

// behindSignIn reports whether a path is where people work on a WordPress site.
func behindSignIn(p string) bool {
	return strings.Contains(p, "/wp-admin/") || strings.HasSuffix(p, "/wp-admin") || strings.HasSuffix(p, "/wp-login.php")
}

// robots are words in the names of programs that are no browsers, though they
// call themselves Mozilla. Most give an address where one can read about them.
var robots = [...]string{
	"bot", "crawl", "spider", "slurp", "http:", "https:", "@", "headless", "lighthouse", "preview", "monitor",
	"google-", "googleother", "google favicon", "mediapartners",
}

// fromBrowser reports whether a program calls itself a browser and no robot. All
// browsers begin with Mozilla, but for very old ones.
func fromBrowser(agent string) bool {
	if !strings.HasPrefix(agent, "Mozilla/") && !strings.HasPrefix(agent, "Opera/") {
		return false
	}
	// Cubot makes phones.
	s := strings.ReplaceAll(strings.ToLower(agent), "cubot", "")
	for _, word := range robots {
		if strings.Contains(s, word) {
			return false
		}
	}
	// "compatible" is what robots say, and Internet Explorer.
	return !strings.Contains(s, "compatible;") || strings.Contains(s, "msie")
}

// isPage reports whether an answer is a page that somebody got: one of HTML, or
// the word that the browser's copy of it still holds.
func isPage(r *http.Request, status int, contentType string) bool {
	switch status {
	case http.StatusOK:
		t, _, err := mime.ParseMediaType(contentType)
		return err == nil && (t == "text/html" || t == "application/xhtml+xml")
	case http.StatusNotModified:
		switch strings.ToLower(path.Ext(r.URL.Path)) {
		case "", ".html", ".htm", ".php":
			return true
		}
	}
	return false
}
