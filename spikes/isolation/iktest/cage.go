// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/cage"
)

// cageCmd runs the cage as ik-cage does (internal/cage), with a bubblewrap
// of the spike's choosing.
func cageCmd(args []string) int {
	fs := flag.NewFlagSet("cage", flag.ExitOnError)
	interactive := fs.Bool("interactive", false, "keep the terminal session, for a login shell")
	bwrap := fs.String("bwrap", cage.Bwrap, "the bubblewrap program")
	show := fs.Bool("show", false, "print the bubblewrap command line and stop")
	_ = fs.Parse(args)

	if *show {
		a, err := cage.Current()
		if err != nil {
			return fail("%v", err)
		}
		plan, err := cage.Build(a, fs.Args(), cage.Options{Interactive: *interactive})
		if err != nil {
			return fail("%v", err)
		}
		fmt.Println(*bwrap, strings.Join(plan.Args, " "))
		return 0
	}
	code, err := cage.Launch(fs.Args(), cage.LaunchOptions{
		Bwrap:       *bwrap,
		Interactive: *interactive,
		Stdin:       os.Stdin,
		Stdout:      os.Stdout,
		Stderr:      os.Stderr,
	})
	if err != nil {
		return fail("%v", err)
	}
	return code
}
