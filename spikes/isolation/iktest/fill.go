// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"flag"
	"fmt"
	"os"
)

// fillCmd writes a file of the given size, as an account filling its quota
// would, and says where it stopped. The file is kept, so that it counts
// against the quota of whatever wrote it.
func fillCmd(args []string) int {
	fs := flag.NewFlagSet("fill", flag.ExitOnError)
	file := fs.String("file", "", "the file to write")
	mib := fs.Int("mib", 100, "MiB to write")
	_ = fs.Parse(args)
	if *file == "" {
		return fail("fill: -file is required")
	}

	f, err := os.OpenFile(*file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644) //nolint:gosec // the spike's own file
	if err != nil {
		return fail("fill: %v", err)
	}
	buf := make([]byte, 1<<20)
	for i := range buf {
		buf[i] = byte(i) | 1
	}
	n := 0
	for ; n < *mib && err == nil; n++ {
		_, err = f.Write(buf)
	}
	if err != nil {
		n--
	} else {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fmt.Printf("fill: stopped at %d MiB: %s\n", n, short(err))
		return 0
	}
	fmt.Printf("fill: wrote %d MiB\n", n)
	return 0
}
