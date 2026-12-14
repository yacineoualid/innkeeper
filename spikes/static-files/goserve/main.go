// SPDX-License-Identifier: AGPL-3.0-only

// Command goserve serves one document root over HTTP for the static-file
// spike (see ../README.md). With -naive it uses http.FileServer, as a
// baseline; otherwise it opens files with internal/webfs, as the edge will.
package main

import (
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"path"
	"time"

	"github.com/yacineoualid/innkeeper/internal/webfs"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18080", "address to listen on")
	naive := flag.String("naive", "", "serve this directory with http.FileServer instead")
	home := flag.String("home", "", "the account's home directory")
	docroot := flag.String("docroot", "public_html", "the document root, relative to -home")
	flag.Parse()

	var h http.Handler
	if *naive != "" {
		h = http.FileServer(http.Dir(*naive))
	} else {
		d, err := webfs.OpenDocroot(*home, *docroot)
		if err != nil {
			log.Fatal(err)
		}
		h = handler(d)
	}
	srv := &http.Server{Addr: *listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func handler(d *webfs.Docroot) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Clean("/" + r.URL.Path)
		f, fi, err := d.Open(name)
		if err == nil && fi.IsDir() {
			_ = f.Close()
			name = path.Join(name, "index.html")
			f, fi, err = d.Open(name)
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			http.NotFound(w, r)
			return
		case err != nil:
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		case fi.IsDir():
			_ = f.Close()
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		defer func() { _ = f.Close() }()
		http.ServeContent(w, r, name, fi.ModTime(), f)
	})
}
