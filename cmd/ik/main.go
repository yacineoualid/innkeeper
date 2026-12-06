// SPDX-License-Identifier: AGPL-3.0-only

// Command ik is the Innkeeper command-line tool.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/yacineoualid/innkeeper/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Main(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
