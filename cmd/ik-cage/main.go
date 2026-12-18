// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-cage runs a command, or the account's login shell, in the
// account's cage (ADR-0005). The account runs it itself; it is installed in
// /usr/lib/innkeeper, where its AppArmor profile on Ubuntu applies.
//
//	ik-cage [-interactive] [-- COMMAND [ARG...]]
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/yacineoualid/innkeeper/internal/cage"
)

func main() {
	flags := flag.NewFlagSet("ik-cage", flag.ExitOnError)
	interactive := flags.Bool("interactive", false, "keep the terminal session, for a login shell")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: ik-cage [-interactive] [-- COMMAND [ARG...]]")
		fmt.Fprintln(flags.Output(), "Runs COMMAND, or the account's login shell, in the account's cage.")
		flags.PrintDefaults()
	}
	_ = flags.Parse(os.Args[1:])
	code, err := cage.Launch(flags.Args(), cage.LaunchOptions{
		Interactive: *interactive,
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ik-cage: %v\n", err)
		os.Exit(1)
	}
	os.Exit(code)
}
