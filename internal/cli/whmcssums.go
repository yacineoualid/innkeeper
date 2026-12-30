// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcs"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// whmcsSums prints what clients owe, have, and will be billed, and how far that can be
// believed (ADR-0070).
func whmcsSums(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("ik whmcs sums", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprint(stderr, whmcsUsage) }
	list := fl.String("csv", "", "")
	all := fl.Bool("all", false, "")
	if err := fl.Parse(args); err != nil {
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
	b, err := whmcs.ReadBook(r)
	if err != nil {
		return fail(fmt.Errorf("%s: %w", fl.Arg(0), err))
	}
	f := b.Find()
	sums := b.Sums(f)
	if *list != "" {
		file, err := os.OpenFile(*list, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fail(err)
		}
		if err := errors.Join(sumsCSV(file, b, f, sums), file.Close()); err != nil {
			return fail(err)
		}
	}
	p := sumsPage{w: stdout, b: b, f: f, most: 10}
	if *all {
		p.most = 1 << 30
	}
	p.write(sums)
	if !f.Known {
		return 3
	}
	return 0
}

type sumsPage struct {
	w    io.Writer
	b    *whmcs.Book
	f    *whmcs.Findings
	most int
}

func (p sumsPage) line(format string, args ...any) { fmt.Fprintf(p.w, format+"\n", args...) }

// plain is what somebody wrote, without anything that a terminal would obey.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, s)
}

func (p sumsPage) write(sums []whmcs.Sum) {
	b, f := p.b, p.f
	about := ""
	if b.Guessed {
		about = "\nThe dump does not say when it was made. That is the day of the latest bill or payment."
	}
	p.line("What ik %s reads in this WHMCS database, version %s, of %s.%s", version.Version, plain(b.Version), b.Day.Format("2 January 2006"), about)

	if len(b.Missing) > 0 {
		p.line("\nMissing in the dump:")
		for _, m := range b.Missing {
			p.line("  %s", m)
		}
	}
	if len(b.Unknown) > 0 {
		p.line("\nWords that this program does not know:")
		for _, w := range slices.Sorted(maps.Keys(b.Unknown)) {
			p.line("  %s (%s)", plain(w), count(b.Unknown[w], "time"))
		}
	}

	p.line("\nDoes the database agree with itself?")
	p.test(f.Bills, "bills are the sum of their lines, their taxes and the credit")
	p.test(f.Paid, "paid bills were paid, no less and no more")
	p.test(f.Credit, "clients have the credit that the log says")
	if f.LoneLines > 0 {
		p.line("  %s of bills that are gone", count(f.LoneLines, "line"))
	}
	if f.LonePayments > 0 {
		p.line("  %s for bills that are gone", count(f.LonePayments, "payment"))
	}

	p.line("\nThe last twelve months, worked out anew:")
	p.test(f.Again, "bills come out as they are, to the cent")
	p.test(f.Days, "times, something renewed on the day on which we would expect it")
	if f.Known {
		p.test(f.Last, "clients would get their last regular bill again, from what they have today")
	}
	w := f.Way
	p.line("  Taxes are %s, and are rounded for each %s.", pickWord(w.Inclusive, "in the prices", "added to the prices"), pickWord(w.PerLine, "line", "bill"))
	if w.Compound {
		p.line("  The second tax counts the first one in.")
	}
	if w.Continuous {
		p.line("  Bills go on although the last one is not paid.")
	}
	for _, a := range w.Against {
		p.line("  A setting says something else than the bills: %s.", a)
	}

	p.sums(sums)

	if f.Known {
		var stuck []whmcs.Renewal
		for _, r := range b.Renewals() {
			if r.Stuck != "" {
				stuck = append(stuck, r)
			}
		}
		if len(stuck) > 0 {
			p.line("\nClients have it, and WHMCS does not bill it: %d", len(stuck))
			p.few(len(stuck), func(n int) string {
				r := stuck[n]
				return fmt.Sprintf("client %d, %s: %s", r.Client, plain(r.Name), r.Stuck)
			})
		}
	}
}

func pickWord(yes bool, one, other string) string {
	if yes {
		return one
	}
	return other
}

func (p sumsPage) test(t whmcs.Test, what string) {
	if t.All == 0 {
		return
	}
	p.line("  %d of %d %s", t.Good, t.All, what)
	p.few(t.All-t.Good, func(n int) string {
		if n >= len(t.Odd) {
			return ""
		}
		o := t.Odd[n]
		where := "client " + strconv.FormatInt(o.Client, 10)
		for _, x := range []struct {
			what string
			id   int64
		}{{"bill", o.Invoice}, {"service", o.Service}, {"addon", o.Addon}, {"domain", o.Domain}} {
			if x.id != 0 {
				where += fmt.Sprintf(", %s %d", x.what, x.id)
			}
		}
		out := "  " + where + ": " + o.What
		if o.Is != 0 || o.Should != 0 {
			out += fmt.Sprintf(" (%s, and we expect %s)", o.Is, o.Should)
		}
		return out
	})
}

// few prints the first ones.
func (p sumsPage) few(n int, say func(int) string) {
	for i := range min(n, p.most) {
		if s := say(i); s != "" {
			p.line("  %s", s)
		}
	}
	if n > p.most {
		p.line("    and %d more: -all shows them", n-p.most)
	}
}

func (p sumsPage) sums(sums []whmcs.Sum) {
	type total struct {
		clients, bills           int
		owed, held, credit, year whmcs.Amount
	}
	by := map[string]*total{}
	for _, s := range sums {
		t := by[s.Currency]
		if t == nil {
			t = &total{}
			by[s.Currency] = t
		}
		t.clients++
		t.bills += s.Bills
		t.owed, t.held, t.credit, t.year = t.owed+s.Owed, t.held+s.Held, t.credit+s.Credit, t.year+s.Year
	}
	for _, c := range slices.Sorted(maps.Keys(by)) {
		t := by[c]
		p.line("\n%s, %s:", plain(pickWord(c == "", "No currency", c)), count(t.clients, "client"))
		p.line("  owed now             %14s  of %s", t.owed, count(t.bills, "bill"))
		if t.held != 0 {
			p.line("  on its way, or collected by somebody else %s", t.held)
		}
		p.line("  credit               %14s", t.credit)
		if p.f.Known {
			p.line("  the next 12 months   %14s", t.year)
		}
	}
	if !p.f.Known {
		p.line("\nThere is no sum of the next twelve months: this program does not understand well\nenough how WHMCS reckons here. That is worth a report, without names.")
	}
}

func sumsCSV(w io.Writer, b *whmcs.Book, f *whmcs.Findings, sums []whmcs.Sum) error {
	c := csv.NewWriter(w)
	head := []string{"client", "name", "currency", "open bills", "owed", "credit", "next 12 months"}
	if err := c.Write(head); err != nil {
		return err
	}
	for _, s := range sums {
		name := ""
		if x := b.Clients[s.Client]; x != nil {
			name = plain(x.Name())
		}
		if name != "" && strings.ContainsRune("=+-@", rune(name[0])) {
			name = "'" + name // a spreadsheet would run it
		}
		year := ""
		if f.Known {
			year = s.Year.String()
		}
		if err := c.Write([]string{strconv.FormatInt(s.Client, 10), name, plain(s.Currency), strconv.Itoa(s.Bills), s.Owed.String(), s.Credit.String(), year}); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}
