// SPDX-License-Identifier: AGPL-3.0-only

// Command iktest is the account isolation spike's helper (see ../README.md).
// run.sh builds it once, statically, and runs it as the accounts:
//
//	iktest cage [-interactive] [-- command...]  run a command in the account's cage (ik-cage)
//	iktest inside [flags]                        check what this process can see and do
//	iktest noise cpu|mem|fork|disk [flags]      make one kind of noise
//	iktest probe [flags]                         time requests to a PHP-FPM socket
//	iktest fcgi -socket S -script F             one request; print the body
//	iktest slice -uid N                          print a slice's cgroup statistics
//	iktest fill -file F -mib N                   write a file until done or refused
//	iktest filter -- command...                  run a command under the cage's mknod filter
//	iktest landlock -allow D,D -- command...     run a command that may make FIFOs only beneath D
package main

import (
	"fmt"
	"os"
)

const usage = `usage: iktest cage|inside|noise|probe|fcgi|slice|fill|filter|landlock [flags]
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	args := os.Args[2:]
	var code int
	switch os.Args[1] {
	case "cage":
		code = cageCmd(args)
	case "inside":
		code = insideCmd(args)
	case "noise":
		code = noiseCmd(args)
	case "probe":
		code = probeCmd(args)
	case "fcgi":
		code = fcgiCmd(args)
	case "slice":
		code = sliceCmd(args)
	case "fill":
		code = fillCmd(args)
	case "filter":
		code = filterCmd(args)
	case "landlock":
		code = landlockCmd(args)
	default:
		fmt.Fprint(os.Stderr, usage)
		code = 2
	}
	os.Exit(code)
}

func fail(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "iktest: "+format+"\n", args...)
	return 1
}
