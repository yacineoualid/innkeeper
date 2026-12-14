// SPDX-License-Identifier: AGPL-3.0-only

// Command origin is a stand-in for a site's origin server in the edge spike:
// it answers every request with its own name, after an optional delay.
package main

import (
	"flag"
	"io"
	"log"
	"net/http"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9001", "address")
	name := flag.String("name", "A", "name to answer with")
	delay := flag.Duration("delay", 0, "time each request takes")
	flag.Parse()

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *delay > 0 {
			time.Sleep(*delay)
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, *name+"\n")
	})
	srv := &http.Server{Addr: *listen, Handler: h, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
