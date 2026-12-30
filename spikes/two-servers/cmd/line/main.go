// SPDX-License-Identifier: AGPL-3.0-only

// Line lays a line that is as slow as one between two servers, for programs
// that are on one.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/yacineoualid/innkeeper/spikes/two-servers/line"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:21090", "where it begins")
	to := flag.String("to", "", "where it leads")
	trip := flag.Duration("trip", 20*time.Millisecond, "how long the way there and back takes")
	bits := flag.Int64("line", 1_000_000_000, "how many bits a second fit through")
	flag.Parse()
	if _, err := line.New(context.Background(), *listen, *to, *trip, *bits); err != nil {
		fmt.Fprintln(os.Stderr, "line:", err)
		os.Exit(1)
	}
	select {}
}
