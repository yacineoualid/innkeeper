// SPDX-License-Identifier: AGPL-3.0-only

// Command stripe runs the made-up Stripe of the tests (internal/pay/stripe/stripetest) for
// checks with a real browser. No package has it, and no money moves.
//
//	go run ./test/stripe 127.0.0.1:12111
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/yacineoualid/innkeeper/internal/pay/stripe/stripetest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: stripe ADDRESS")
		os.Exit(2)
	}
	s := &http.Server{Addr: os.Args[1], Handler: stripetest.New(nil), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintln(os.Stderr, s.ListenAndServe())
	os.Exit(1)
}
