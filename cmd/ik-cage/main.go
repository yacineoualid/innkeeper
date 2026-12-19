// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-cage runs a command, or the account's shell, in the account's
// cage (ADR-0005). It is every account's login shell (ADR-0024), installed
// in /usr/libexec/innkeeper, where its AppArmor profile on Ubuntu applies:
//
//	ik-cage [-interactive] [-- COMMAND [ARG...]]
//	-ik-cage                a login, as login programs start a shell
//	ik-cage -c COMMAND      a command, as sshd and su run one; sshd's
//	                        forced command hands over SSH_ORIGINAL_COMMAND
package main

import (
	"flag"
	"fmt"
	"os"

	"golang.org/x/sys/unix"

	"github.com/yacineoualid/innkeeper/internal/cage"
)

func main() {
	o := cage.LaunchOptions{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	var cmd []string
	tty := isTerminal(os.Stdin)
	if inv, ok := cage.AsLoginShell(os.Args[0], os.Args[1:], os.LookupEnv, tty); ok {
		cmd, o.ShellCommand, o.Interactive = inv.Cmd, inv.ShellCommand, inv.Interactive
	} else {
		flags := flag.NewFlagSet("ik-cage", flag.ExitOnError)
		interactive := flags.Bool("interactive", false, "keep the terminal session, for a login shell")
		flags.Usage = func() {
			fmt.Fprintln(flags.Output(), "Usage: ik-cage [-interactive] [-- COMMAND [ARG...]]")
			fmt.Fprintln(flags.Output(), "Runs COMMAND, or the account's shell, in the account's cage.")
			flags.PrintDefaults()
		}
		_ = flags.Parse(os.Args[1:])
		cmd, o.Interactive = flags.Args(), *interactive
	}
	code, err := cage.Launch(cmd, o)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ik-cage: %v\n", err)
		os.Exit(1)
	}
	os.Exit(code)
}

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
