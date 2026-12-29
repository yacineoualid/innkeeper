// SPDX-License-Identifier: AGPL-3.0-only

// Command ik-cage runs a command, or the account's shell, in the account's
// cage (ADR-0005). It is every account's login shell (ADR-0024), installed
// in /usr/libexec/innkeeper, where its AppArmor profile on Ubuntu applies:
//
//	ik-cage [-interactive] [-- COMMAND [ARG...]]
//	ik-cage -service        a project's process, as its systemd service
//	                        runs it (ADR-0025): what it runs comes on
//	                        standard input, from a file only root reads
//	-ik-cage                a login, as login programs start a shell
//	ik-cage -c COMMAND      a command, as sshd and su run one; sshd's
//	                        forced command hands over SSH_ORIGINAL_COMMAND
package main

import (
	"errors"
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
		service := flags.Bool("service", false, "run a project's process as its systemd service: what it runs comes on standard input")
		only := flags.String("only", "", "show only this folder of the home, such as sites/blog")
		readOnly := flags.Bool("read-only", false, "show the home, or the folder, without the right to write")
		flags.Usage = func() {
			fmt.Fprintln(flags.Output(), "Usage: ik-cage [-interactive] [-only FOLDER] [-read-only] [-- COMMAND [ARG...]]")
			fmt.Fprintln(flags.Output(), "       ik-cage -service < SERVICE")
			fmt.Fprintln(flags.Output(), "Runs COMMAND, or the account's shell, in the account's cage.")
			flags.PrintDefaults()
		}
		_ = flags.Parse(os.Args[1:])
		cmd, o.Interactive, o.Only, o.ReadOnly = flags.Args(), *interactive, *only, *readOnly
		if *service {
			if len(cmd) > 0 || o.Interactive || o.Only != "" || o.ReadOnly {
				fail(errors.New("-service takes no command and no other option"))
			}
			s, err := cage.ReadService(os.Stdin)
			if err != nil {
				fail(err)
			}
			// The command reads nothing: its input was the service.
			o.Service, o.Stdin = &s, nil
		}
	}
	code, err := cage.Launch(cmd, o)
	if err != nil {
		fail(err)
	}
	os.Exit(code)
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "ik-cage: %v\n", err)
	os.Exit(1)
}

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}
