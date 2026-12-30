// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
	"github.com/yacineoualid/innkeeper/internal/migrate/form"
	"github.com/yacineoualid/innkeeper/internal/version"
)

const cpmoveFormUsage = `Usage:
  ik cpmove form [-o FILE] [-hide WORD]... [-accounts FILE] [-domains FILE] PATH...

Reads cPanel account archives and writes one report about the form of all of
them: which files and fields there are, and what kind of value stands there.
The report names nobody and has nothing of anybody's content. Please read it
before you send it on.

A PATH is an archive, a folder with the files of one account, or a folder with
any number of these, such as WHM's backups. If an account is there more than
once, its newest archive is read.

  -o FILE         write the report to a new file, not to the screen
  -hide WORD      never write this word; can be given more than once
  -accounts FILE  compare with WHM's list of accounts, which you make with
                    whmapi1 --output=json listaccts > FILE
  -domains FILE   compare with WHM's list of domains, which you make with
                    whmapi1 --output=json get_domain_info > FILE
  -words          print the words that a report may always have, and stop

The program only reads. It makes no connection and starts no other program.
To be sure of that, start it without a network:
  unshare -n ik cpmove form PATH...
`

// words are given with a flag that can come more than once.
type wordsFlag []string

func (w *wordsFlag) String() string     { return strings.Join(*w, ", ") }
func (w *wordsFlag) Set(v string) error { *w = append(*w, v); return nil }

func cpmoveForm(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("ik cpmove form", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprint(stderr, cpmoveFormUsage) }
	var hide wordsFlag
	fl.Var(&hide, "hide", "")
	out := fl.String("o", "", "")
	accounts := fl.String("accounts", "", "")
	domains := fl.String("domains", "", "")
	list := fl.Bool("words", false, "")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *list {
		for _, w := range form.Words() {
			fmt.Fprintln(stdout, w)
		}
		return 0
	}
	if fl.NArg() == 0 {
		fl.Usage()
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "ik:", err)
		return 1
	}

	lists := &cpmove.Lists{}
	for _, l := range []struct {
		name string
		read func(io.Reader) error
	}{{*accounts, lists.ReadAccounts}, {*domains, lists.ReadDomains}} {
		if l.name == "" {
			continue
		}
		f, err := os.Open(l.name)
		if err != nil {
			return fail(err)
		}
		err = l.read(f)
		_ = f.Close()
		if err != nil {
			return fail(fmt.Errorf("%s: %w", l.name, err))
		}
	}
	paths, err := findArchives(fl.Args())
	if err != nil {
		return fail(err)
	}
	if len(paths) == 0 {
		return fail(errors.New("no archives found: they are called USER.tar.gz, cpmove-USER.tar.gz or the like"))
	}
	w := stdout
	if *out != "" {
		f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the path is the user's own argument
		if err != nil {
			return fail(err)
		}
		defer func() { _ = f.Close() }()
		w = f
	}

	r := form.NewReport(hide...)
	seen := map[string]bool{}
	for i, p := range paths {
		// The names of files are the host's own business: they go to the
		// screen, never into the report.
		fmt.Fprintf(stderr, "%d of %d: %s\n", i+1, len(paths), p)
		a, err := cpmove.Open(p)
		if err != nil {
			fmt.Fprintln(stderr, "ik:", err)
			r.Add(form.NewData())
			continue
		}
		m, d, err := a.Describe(cpmove.Limits{})
		a.Close()
		if err != nil {
			fmt.Fprintf(stderr, "ik: %s: %v\n", p, err)
		}
		if m != nil {
			if seen[m.Account.User] {
				continue // five archives of one account are one account
			}
			seen[m.Account.User] = true
			lists.Compare(m, d)
			for _, w := range m.Warnings {
				if k := warningKind(w); k != "" {
					d.Saw(form.Place("warnings of the reader", k), "")
				}
			}
		}
		r.Add(d)
	}
	lists.Note(r)
	fmt.Fprintf(w, formHead, version.Version, time.Now().UTC().Format("January 2006"), form.Steps(int64(r.Owners())))
	if err := r.Write(w); err != nil {
		return fail(err)
	}
	if *out != "" {
		fmt.Fprintf(stderr, "The report is in %s. Please read it before you send it on.\n", *out)
	}
	return 0
}

const formHead = `The form of cPanel archives, by ik %s, %s
Accounts read: %s

This says which files and fields the archives have, and what kind of value
stands there. It names nobody. In [ ] and ( ) is how many accounts have it:
all, most, some (more than one in ten) or few. A word in " " is one that
Innkeeper does not know, and that at least five accounts have. Is one of them
a name? Then make the report again with -hide WORD.
`

// warningKind takes the names out of a warning: it returns the words that
// every warning of that kind has.
func warningKind(w string) string {
	for _, k := range []string{
		"has no userdata; its document root is unknown", "is outside the home directory; it is not imported", "has no SOA record",
		"have no mail account; they are not imported", "for a domain the account does not have", "has a line that is not a forwarder",
		"a forwarder for an address that is not valid", "a domain alias that is not valid", "global privileges", "privileges on a table or column",
		"privileges on the pattern", "which has no dump in the archive", "statements that are not users or grants", "grants a role or a proxy",
		"grants on a routine", "a grant whose target cannot be read", "cannot be read", "the certificate does not cover", "has no private key",
		"holds no certificate", "is not named after a domain", "is a symbolic link; it is ignored", "is a hard link to", "device file or a named pipe",
		"has the entry type", "appears more than once", "more than one account file", "but names the account", "contact address in the account file",
		"IP address in the account file", "the shell file", "the quota file", "userdata/main is missing or unreadable",
		"which the userdata does not", "name different main domains", "has no valid subdomain", "PHP version of", "an address that is not valid",
		"has a login that is not valid", "has a directory outside the home directory", "is skipped", "not a valid domain name", "names a user that is not valid",
		"not named after a database",
	} {
		if strings.Contains(w, k) {
			return strings.TrimSuffix(k, "; it is ignored")
		}
	}
	if strings.HasPrefix(w, "the archive has items that Innkeeper does not know") {
		return "" // they stand under files
	}
	return "another warning"
}

var (
	archiveName = regexp.MustCompile(`^(?:cpmove-|backup-[0-9._-]+_)?([a-z][a-z0-9_-]{0,31})\.tar(\.gz)?(\.part0*[01])?$`)
	laterPart   = regexp.MustCompile(`\.part[0-9]+$`)
)

// findArchives returns the archives at the paths and in the folders among
// them, each account once: its newest archive.
func findArchives(paths []string) ([]string, error) {
	type found struct {
		path string
		made time.Time
	}
	newest := map[string]found{}
	var out []string
	take := func(user, p string, made time.Time) {
		if have, ok := newest[user]; !ok || made.After(have.made) {
			newest[user] = found{p, made}
		}
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !st.IsDir() || isAccount(p) {
			out = append(out, p)
			continue
		}
		root := filepath.Clean(p)
		err = filepath.WalkDir(root, func(q string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() {
				if q != root && isAccount(q) {
					i, err := e.Info()
					if err != nil {
						return err
					}
					take(e.Name(), q, i.ModTime())
					return fs.SkipDir
				}
				if strings.Count(strings.TrimPrefix(q, root), string(filepath.Separator)) >= 5 {
					return fs.SkipDir
				}
				return nil
			}
			m := archiveName.FindStringSubmatch(e.Name())
			if m == nil || !e.Type().IsRegular() || laterPart.MatchString(e.Name()) && m[3] == "" {
				return nil
			}
			i, err := e.Info()
			if err != nil {
				return err
			}
			take(m[1], q, i.ModTime())
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, f := range newest {
		out = append(out, f.path)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// isAccount reports whether a folder has the files of one account.
func isAccount(dir string) bool {
	for _, n := range []string{"cp", "homedir"} {
		if st, err := os.Lstat(filepath.Join(dir, n)); err != nil || !st.IsDir() {
			return false
		}
	}
	return true
}
