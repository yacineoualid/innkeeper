// SPDX-License-Identifier: AGPL-3.0-only

// Command stripe runs the made-up Stripe of the tests (internal/pay/stripe/stripetest) for
// checks with a real browser. No package has it, and no money moves.
//
//	go run ./test/stripe 127.0.0.1:12111
//
// What a bank or the host does at the real one, a check does with a call:
//
//	curl -d amount=1190 http://127.0.0.1:12111/made-up/dispute    # the last payment is taken back
//	curl -X POST http://127.0.0.1:12111/made-up/warn                # a bank says that its card was stolen
//	curl -d id=du_… -d won=yes http://127.0.0.1:12111/made-up/decide
//	curl -d x= http://127.0.0.1:12111/made-up/payout               # all goes to the bank
//	curl -d number=4242424242424242 http://127.0.0.1:12111/made-up/existing    # another program made a customer
package main

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: stripe ADDRESS")
		os.Exit(2)
	}
	stripe := stripetest.New(nil)
	all := http.NewServeMux()
	all.Handle("/", stripe)
	all.HandleFunc("POST /made-up/dispute", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.ParseInt(r.FormValue("amount"), 10, 64)
		payments := stripe.Payments()
		if err != nil || len(payments) == 0 {
			http.Error(w, "there is no payment, or no amount", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintln(w, stripe.Dispute(payments[len(payments)-1], n, "product_not_received", false))
	})
	all.HandleFunc("POST /made-up/warn", func(w http.ResponseWriter, _ *http.Request) {
		payments := stripe.Payments()
		if len(payments) == 0 {
			http.Error(w, "there is no payment", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintln(w, stripe.Warn(payments[len(payments)-1], "made_with_stolen_card"))
	})
	all.HandleFunc("POST /made-up/decide", func(_ http.ResponseWriter, r *http.Request) {
		stripe.CloseDispute(r.FormValue("id"), r.FormValue("won") == "yes")
	})
	all.HandleFunc("POST /made-up/payout", func(w http.ResponseWriter, _ *http.Request) {
		id, sum := stripe.Payout()
		stripe.Reconcile(id)
		_, _ = fmt.Fprintln(w, id, sum)
	})
	all.HandleFunc("POST /made-up/existing", func(w http.ResponseWriter, r *http.Request) {
		customer, cards := stripe.Existing(r.FormValue("trial") != "yes", r.FormValue("number"))
		_, _ = fmt.Fprintln(w, customer, cards[0]) //nolint:gosec // names that it has just made up
	})
	s := &http.Server{Addr: os.Args[1], Handler: all, ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintln(os.Stderr, s.ListenAndServe())
	os.Exit(1)
}
