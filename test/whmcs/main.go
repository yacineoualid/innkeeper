// SPDX-License-Identifier: AGPL-3.0-only

// Command whmcs makes up dumps of WHMCS databases, for the browser test of the
// server checks (docs/testing.md). Nobody of the project has WHMCS (ADR-0070).
//
//	whmcs host FILE DAY CLIENTS NAME DOMAIN EMAIL
//	    a host with so many clients, who has lived for fourteen months until DAY,
//	    such as 2026-12-30. One client has EMAIL, and a service whose account is NAME
//	    and whose domain is DOMAIN
//	whmcs serve ADDRESS CERTIFICATE KEY DAY CLIENTS NAME DOMAIN EMAIL
//	    the interface for programs of the same host, which says to "asks" with the secret
//	    "only-for-clients" what a client owes and what credit they have, and with what they pay.
//	    A check gives CLIENT a card at Stripe: curl -d client=12 -d customer=cus_… -d card=pm_… .../made-up/card
//	whmcs mover FILE DAY ACCOUNTS
//	    a host who moves with everything (internal/migrate/hosttest): the same one as that of
//	    "cpmove host" with the same DAY and ACCOUNTS. It prints what a check has to know, in JSON
//	whmcs serve-mover ADDRESS CERTIFICATE KEY DAY ACCOUNTS
//	    its interface for programs
//	whmcs hostile FILE
//	    a small file that unpacks to more than anybody can keep
package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/hosttest"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "whmcs:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 7 && args[0] == "host":
		h, err := host(args[2:])
		if err != nil {
			return err
		}
		return write(args[1], func(w io.Writer) error { return h.Write(w, whmcstest.MySQLDump) })
	case len(args) == 9 && args[0] == "serve":
		h, err := host(args[4:])
		if err != nil {
			return err
		}
		return serve(h, args[1:4])
	case len(args) == 4 && args[0] == "mover":
		h, err := mover(args[2], args[3])
		if err != nil {
			return err
		}
		if err := write(args[1], func(w io.Writer) error { return h.Books.Write(w, whmcstest.MySQLDump) }); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(about(h))
	case len(args) == 6 && args[0] == "serve-mover":
		h, err := mover(args[4], args[5])
		if err != nil {
			return err
		}
		return serve(h.Books, args[1:4])
	case len(args) == 2 && args[0] == "hostile":
		return write(args[1], hostile)
	}
	return errors.New("see the comment in test/whmcs/main.go")
}

func serve(h *whmcstest.Host, at []string) error {
	s := &http.Server{Addr: at[0], Handler: withCards(h), ReadHeaderTimeout: 10 * time.Second}
	return s.ListenAndServeTLS(at[1], at[2])
}

func mover(day, accounts string) (*hosttest.Host, error) {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(accounts)
	if err != nil {
		return nil, err
	}
	return hosttest.New(d, n)
}

// about is what the check has to know of a host who moves.
func about(h *hosttest.Host) map[string]any {
	var domains, resellers []string
	for _, d := range h.Books.Domains {
		if d.Status == "Active" {
			domains = append(domains, d.Name+" "+d.Ends.Format(time.DateOnly))
		}
	}
	suspended, theirs := 0, 0
	for _, a := range h.Accounts {
		if a.Suspended {
			suspended++
		}
		if a.Owner == "root" {
			continue
		}
		if theirs++; !slices.Contains(resellers, a.Owner) {
			resellers = append(resellers, a.Owner)
		}
	}
	// In cents, by the client's number.
	owes, credit := map[int]int64{}, map[int]int64{}
	for _, c := range h.Books.Clients {
		owes[c.ID], credit[c.ID] = h.Books.Owed(c.ID), c.Credit
	}
	// Whose the accounts are that own others.
	whose := map[string]int{}
	for _, a := range h.Accounts {
		if a.Service > 0 && slices.Contains(resellers, a.User) {
			whose[a.User] = h.Books.Services[a.Service-1].Client
		}
	}
	lost := h.Books.Clients[h.Wrong.Lost-1]
	products := map[string]string{}
	for _, p := range h.Books.Products {
		products[p.Name] = p.Kind
	}
	return map[string]any{
		"accounts": len(h.Accounts), "suspended": suspended, "resellers": whose, "resold": theirs, "packages": slices.Sorted(maps.Keys(h.Packages)), "products": products,
		"clients": len(h.Books.Clients), "owes": owes, "credit": credit, "domains": domains, "wrong": h.Wrong, "lost": map[string]any{"number": lost.ID, "email": lost.Email},
	}
}

// withCards is the host's interface for programs, and lets a check give a client a card.
func withCards(h *whmcstest.Host) http.Handler {
	var one sync.Mutex
	all, asked := http.NewServeMux(), h.Interface("asks", "only-for-clients")
	all.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		one.Lock()
		defer one.Unlock()
		asked.ServeHTTP(w, r)
	})
	all.HandleFunc("POST /made-up/card", func(w http.ResponseWriter, r *http.Request) {
		client, err := strconv.Atoi(r.FormValue("client"))
		if err != nil || r.FormValue("customer") == "" || r.FormValue("card") == "" {
			http.Error(w, "say whose card it is, and which one", http.StatusBadRequest)
			return
		}
		one.Lock()
		defer one.Unlock()
		h.Methods = append(h.Methods, whmcstest.Method{
			Client: client, Type: "RemoteCreditCard", Gateway: "stripe", Last4: "4242", Ends: "12/40", Called: "Visa",
			Token: fmt.Sprintf(`{"customer":%q,"method":%q}`, r.FormValue("customer"), r.FormValue("card")),
		})
	})
	return all
}

func write(name string, what func(io.Writer) error) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the path is the caller's own
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	return errors.Join(what(z), z.Close(), f.Close())
}

// host is the same one for the same DAY CLIENTS NAME DOMAIN EMAIL.
func host(args []string) (*whmcstest.Host, error) {
	day, err := time.Parse(time.DateOnly, args[0])
	if err != nil {
		return nil, err
	}
	clients, err := strconv.Atoi(args[1])
	if err != nil || clients < 10 {
		return nil, errors.New("ten clients are the least")
	}
	// Each day has another host. In some of them, nobody is like the one who is looked for.
	for n := range int64(100) {
		h := whmcstest.MakeUp(rand.New(rand.NewSource(day.Unix()+n)), "9.0.11", day, clients) //nolint:gosec // made up
		if s := simple(h); s != nil {
			s.User, s.Domain, h.Clients[s.Client-1].Email = args[2], args[3], args[4]
			return h, nil
		}
	}
	return nil, errors.New("nobody has only the first product, and a bill that is open")
}

// simple finds the service of a client who has the first product for each month and nothing else, pays in euros, and has a
// bill that is open.
func simple(h *whmcstest.Host) *whmcstest.Service {
	has := map[int]int{}
	for _, s := range h.Services {
		has[s.Client]++
	}
	for _, x := range h.Extras {
		has[x.Client]++
	}
	for _, d := range h.Domains {
		has[d.Client]++
	}
	for _, i := range h.Items {
		has[i.Client]++
	}
	for i := range h.Services {
		s := &h.Services[i]
		if c := h.Clients[s.Client-1]; s.Status == "Active" && s.Product == 1 && s.Cycle == "Monthly" && c.Status == "Active" && c.Currency == 1 && c.Credit == 0 && has[c.ID] == 1 && h.Owed(c.ID) > 0 {
			return s
		}
	}
	return nil
}

func hostile(w io.Writer) error {
	if _, err := io.WriteString(w, "CREATE TABLE `tblclients` (`id` int, `firstname` text, `companyname` text);\n"); err != nil {
		return err
	}
	row := ",'" + strings.Repeat("Many ", 200) + "','" + strings.Repeat("More ", 200) + "')"
	for n := range 600_000 {
		if _, err := fmt.Fprintf(w, "INSERT INTO `tblclients` VALUES (%d%s;\n", n, row); err != nil {
			return err
		}
	}
	return nil
}
