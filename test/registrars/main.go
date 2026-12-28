// SPDX-License-Identifier: AGPL-3.0-only

// Command registrars runs the made-up registrars of the tests (internal/registrar) for checks
// with a real browser. No package has it, and nothing is registered in the world.
//
//	go run ./test/registrars 127.0.0.1:12121 127.0.0.1:12122
//
// Openprovider is at the first address, and OpenSRS at the second. What happens elsewhere in the
// world, a check has happen with a call to the first:
//
//	curl -d name=taken.com -d code=secret http://127.0.0.1:12121/made-up/elsewhere  # somebody has it, with -d locked=1 for a lock
//	curl -d name=old.com -d days=60 http://127.0.0.1:12121/made-up/there             # the host has had it for long
//	curl -d days=400 http://127.0.0.1:12121/made-up/pass                             # time goes by
//	curl -d name=example.com -d days=9 http://127.0.0.1:12121/made-up/ends           # it ends then
//	curl -d cents=100 http://127.0.0.1:12121/made-up/balance                         # so much money is left
//	curl -d name=example.com http://127.0.0.1:12121/made-up/leave                    # it moved to another registrar
//	curl -d name=example.com http://127.0.0.1:12121/made-up/proven                   # its holder confirmed the address
//	curl http://127.0.0.1:12121/made-up/domain?name=example.com                      # what is known of it
package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/yacineoualid/innkeeper/internal/registrar"
	"github.com/yacineoualid/innkeeper/internal/registrar/openprovider/openprovidertest"
	"github.com/yacineoualid/innkeeper/internal/registrar/opensrs/opensrstest"
	"github.com/yacineoualid/innkeeper/internal/registrar/registrartest"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: registrars ADDRESS ADDRESS")
		os.Exit(2)
	}
	world := registrartest.New(time.Now())
	// Its clock goes on like that of everybody.
	go func() {
		for range time.Tick(time.Second) {
			world.Pass(time.Second)
		}
	}()
	one := http.NewServeMux()
	one.Handle("/", openprovidertest.New(world))
	one.HandleFunc("POST /made-up/elsewhere", func(_ http.ResponseWriter, r *http.Request) {
		world.Set(func(w *registrartest.World) {
			w.Put(r.FormValue("name"), registrartest.Elsewhere{Code: r.FormValue("code"), Locked: r.FormValue("locked") != "", Ends: time.Now().UTC().AddDate(0, 6, 0)})
		})
	})
	number := func(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
		n, err := strconv.ParseInt(r.FormValue(name), 10, 32)
		if err != nil {
			http.Error(w, name+" is no number", http.StatusBadRequest)
		}
		return n, err == nil
	}
	one.HandleFunc("POST /made-up/there", func(w http.ResponseWriter, r *http.Request) {
		if days, ok := number(w, r, "days"); ok {
			world.Set(func(w *registrartest.World) {
				now := time.Now().UTC().Truncate(time.Second)
				w.Show(registrartest.Domain{
					ID: int(time.Now().UnixNano() % 1_000_000_000), Name: r.FormValue("name"), State: registrar.StateActive, Since: now.AddDate(-3, 0, 0), Ends: now.AddDate(0, 0, int(days)), NameServers: []string{"ns1.old.iktest", "ns2.old.iktest"},
					Code: "secret", Proven: now, Holder: registrartest.Ada,
				})
			})
		}
	})
	one.HandleFunc("POST /made-up/pass", func(w http.ResponseWriter, r *http.Request) {
		if days, ok := number(w, r, "days"); ok {
			world.Pass(time.Duration(days) * 24 * time.Hour)
		}
	})
	one.HandleFunc("POST /made-up/ends", func(w http.ResponseWriter, r *http.Request) {
		if days, ok := number(w, r, "days"); ok {
			world.Set(func(w *registrartest.World) {
				if d := w.Have(r.FormValue("name")); d != nil {
					d.Ends = time.Now().UTC().Truncate(time.Second).AddDate(0, 0, int(days))
				}
			})
		}
	})
	one.HandleFunc("POST /made-up/balance", func(w http.ResponseWriter, r *http.Request) {
		if cents, ok := number(w, r, "cents"); ok {
			world.Set(func(w *registrartest.World) { w.SetBalance(cents) })
		}
	})
	one.HandleFunc("POST /made-up/leave", func(_ http.ResponseWriter, r *http.Request) {
		world.Set(func(w *registrartest.World) { w.Leave(r.FormValue("name")) })
	})
	one.HandleFunc("POST /made-up/proven", func(_ http.ResponseWriter, r *http.Request) {
		world.Set(func(w *registrartest.World) {
			if d := w.Have(r.FormValue("name")); d != nil {
				d.Proven = time.Now().UTC()
			}
		})
	})
	one.HandleFunc("GET /made-up/domain", func(w http.ResponseWriter, r *http.Request) {
		d, ok := world.Copy(r.FormValue("name"))
		if !ok {
			http.Error(w, "this domain is not in the account", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(d)
	})
	stopped := make(chan error)
	for address, handler := range map[string]http.Handler{os.Args[1]: one, os.Args[2]: &opensrstest.Server{World: world}} {
		s := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
		go func() { stopped <- s.ListenAndServe() }()
	}
	fmt.Fprintln(os.Stderr, <-stopped)
	os.Exit(1)
}
