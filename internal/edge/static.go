// SPDX-License-Identifier: AGPL-3.0-only

package edge

import (
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/webfs"
)

// serveStatic serves a static site's file (ADR-0020). Files are opened
// with internal/webfs beneath the document root, so no link and no ".."
// leads out of it, and FIFOs and devices are refused (ADR-0017). A
// directory serves its index.html; there are no directory listings. Names
// that start with a dot, such as .git or .env, are not served, and neither
// is PHP source: a PHP site that turns static keeps its .php files, such as
// a wp-config.php with its database password (ADR-0021).
func serveStatic(w http.ResponseWriter, r *http.Request, home, root string) error {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		return caddyhttp.Error(http.StatusMethodNotAllowed, errors.New("a static site takes GET and HEAD"))
	}
	name := path.Clean("/" + r.URL.Path)
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return caddyhttp.Error(http.StatusNotFound, errors.New("hidden file"))
		}
	}
	if phpSource[strings.ToLower(path.Ext(name))] {
		return caddyhttp.Error(http.StatusNotFound, errors.New("PHP source"))
	}
	d, err := webfs.OpenDocroot(home, root)
	if errors.Is(err, unix.ENOSYS) {
		// The server's fault, not the visitor's: say so, in the log too.
		return caddyhttp.Error(http.StatusInternalServerError, err)
	}
	if err != nil {
		return caddyhttp.Error(http.StatusNotFound, err)
	}
	defer func() { _ = d.Close() }()
	f, fi, err := d.Open(name)
	if err != nil {
		return caddyhttp.Error(statusOf(err), err)
	}
	defer func() { _ = f.Close() }()
	if fi.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			target := r.URL.Path + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			w.Header().Set("Location", target)
			w.WriteHeader(http.StatusPermanentRedirect)
			return nil
		}
		index, ifi, err := d.Open(path.Join(name, "index.html"))
		if err != nil {
			return caddyhttp.Error(statusOf(err), err)
		}
		defer func() { _ = index.Close() }()
		if ifi.IsDir() {
			return caddyhttp.Error(http.StatusNotFound, errors.New("no index.html"))
		}
		f, fi = index, ifi
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	return nil
}

// phpSource are the extensions of files that PHP runs, never served as
// files.
var phpSource = map[string]bool{
	".php": true, ".phtml": true, ".phar": true, ".phps": true,
	".php3": true, ".php4": true, ".php5": true, ".php7": true, ".php8": true,
}

// statusOf maps an open error to an HTTP status.
func statusOf(err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, webfs.ErrNotRegular), errors.Is(err, fs.ErrPermission):
		return http.StatusForbidden
	}
	// openat2 refuses a path that leads out of the document root with EXDEV;
	// to a visitor that is a file that is not there.
	return http.StatusNotFound
}
