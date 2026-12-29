// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"bytes"
	"context"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// newWebHandler serves the single-page web app (ADR-0008).
//
// Existing files are served as they are; hashed files under assets/ are cached
// for a year. Any other path without a file extension gets index.html, so the
// app's router can handle /console/... and /panel/....
func newWebHandler(assets fs.FS, page Page) http.Handler {
	if assets == nil {
		return http.HandlerFunc(serveNoWebApp)
	}
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" {
			if fi, err := fs.Stat(assets, name); err == nil && !fi.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				files.ServeHTTP(w, r)
				return
			}
			if path.Ext(name) != "" {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		servePage(w, r, assets, "index.html", page)
	})
}

// Page has a page of the web app look as it does at the address where somebody asks for it.
type Page func(ctx context.Context, path string, page []byte) []byte

func servePage(w http.ResponseWriter, r *http.Request, assets fs.FS, name string, page Page) {
	b, err := fs.ReadFile(assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if page != nil {
		b = page(r.Context(), r.URL.Path, b)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

const noWebAppPage = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Innkeeper</title>
<h1>Innkeeper</h1>
<p>This binary was built without the web app.
Run <code>make build-webui</code> to build a binary that includes it.</p>
<p>The API is available under <code>/rpc/</code>.</p>
</html>
`

func serveNoWebApp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.URL.Path != "/" {
		w.WriteHeader(http.StatusNotFound)
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte(noWebAppPage))
	}
}
