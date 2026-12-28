// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const whmcsUsage = `Usage:
  ik whmcs form [-o FILE] DUMP

Reads a dump of a WHMCS database and writes a report about its form: which
tables and columns there are, what kind of value stands there, and whether the
sums fit together. The report names nobody, and has no sums and no numbers but
rough ones. Please read it before you send it on.

DUMP is the file that mysqldump, phpMyAdmin or WHMCS itself writes, also as .gz
or .zip, or - for the standard input. None of it is run, and no database is
needed. Never send the dump itself, or configuration.php, to anybody.

  -o FILE   write the report to a new file, not to the screen

The program only reads. It makes no connection and starts no other program.
To be sure of that, start it without a network:
  unshare -n ik whmcs form DUMP
`

func whmcsCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "form" {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprint(stdout, whmcsUsage)
			return 0
		}
		fmt.Fprint(stderr, whmcsUsage)
		return 2
	}
	fl := flag.NewFlagSet("ik whmcs form", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprint(stderr, whmcsUsage) }
	out := fl.String("o", "", "")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fl.NArg() != 1 {
		fl.Usage()
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "ik:", err)
		return 1
	}
	r, err := whmcs.Open(fl.Arg(0))
	if err != nil {
		return fail(err)
	}
	defer func() { _ = r.Close() }()
	f := whmcs.NewForm()
	if err := whmcs.ReadDump(r, f); err != nil {
		return fail(fmt.Errorf("%s: %w", fl.Arg(0), err))
	}
	w := stdout
	if *out != "" {
		file, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fail(err)
		}
		defer func() { _ = file.Close() }()
		w = file
	}
	fmt.Fprintf(w, `The form of a WHMCS database, by ik %s, %s

This says which tables and columns the database has, and what kind of value
stands there. It names nobody. In ( ) is how many rows have it: all, most, some
(more than one in ten) or few.

`, version.Version, time.Now().UTC().Format("January 2006"))
	if err := f.Write(w); err != nil {
		return fail(err)
	}
	if *out != "" {
		fmt.Fprintf(stderr, "The report is in %s. Please read it before you send it on.\n", *out)
	}
	return 0
}
