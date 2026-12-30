// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmove"
)

const cpmoveUsage = `Usage:
  ik cpmove inspect [-json] FILE
  ik cpmove form [-o REPORT] PATH...

inspect reads a cPanel account archive (cpmove-USER.tar.gz,
backup-DATE_USER.tar.gz, USER.tar and the like) and describes what it holds and
what an import would do with each part. FILE can be the first part of a split
archive, a folder with the account's files, or - for what another program
unpacks. It works offline: it neither extracts the archive nor contacts the
control plane.

The report holds no password hash, key or cron line, but it names the
account's domains, addresses and databases: check it before you share it.

form writes a report that names nobody, about any number of archives: with it,
Innkeeper learns what cPanel writes. See ik cpmove form -h.
`

func cpmoveCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "form" {
		return cpmoveForm(args[1:], stdout, stderr)
	}
	if len(args) == 0 || args[0] != "inspect" {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "-help" || args[0] == "--help" || args[0] == "help") {
			fmt.Fprint(stdout, cpmoveUsage)
			return 0
		}
		fmt.Fprint(stderr, cpmoveUsage)
		return 2
	}
	fs := flag.NewFlagSet("ik cpmove inspect", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, cpmoveUsage) }
	asJSON := fs.Bool("json", false, "print the manifest as JSON")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return 2
	}
	name := fs.Arg(0)
	a, err := openArchive(name)
	if err != nil {
		fmt.Fprintln(stderr, "ik:", err)
		return 1
	}
	defer a.Close()
	m, err := a.Read(cpmove.Limits{})
	if err != nil {
		fmt.Fprintf(stderr, "ik: %s: %v\n", name, err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(m); err != nil {
			fmt.Fprintln(stderr, "ik:", err)
			return 1
		}
		return 0
	}
	if err := printManifest(stdout, m); err != nil {
		fmt.Fprintln(stderr, "ik:", err)
		return 1
	}
	return 0
}

// openArchive opens a file or a folder, or what comes on the standard input.
func openArchive(name string) (*cpmove.Archive, error) {
	if name == "-" {
		return cpmove.Stream(os.Stdin)
	}
	return cpmove.Open(name)
}

// printManifest writes a manifest as a short report for a person.
func printManifest(w io.Writer, m *cpmove.Manifest) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	row := func(label, format string, args ...any) {
		fmt.Fprintf(tw, "%s\t%s\n", label, fmt.Sprintf(format, args...))
	}

	top := m.TopDir
	if top == "" {
		top = "(no top-level directory)"
	}
	compression := "tar"
	switch {
	case m.Compressed:
		compression = "gzip"
	case m.Folder:
		compression = "a folder"
	}
	if m.Parts > 0 {
		compression += fmt.Sprintf(", %d parts", m.Parts)
	}
	row("Archive", "%s, %s%s", top, compression, prefix(", ", m.Version))

	a := m.Account
	acct := a.User
	for _, part := range []struct{ label, value string }{
		{"plan ", a.Plan}, {"owner ", a.Owner}, {"home ", a.HomePath},
	} {
		acct += prefix(", "+part.label, part.value)
	}
	if !a.Created.IsZero() {
		acct += ", created " + a.Created.Format("2006-01-02")
	}
	if a.Suspended {
		acct += ", suspended"
	}
	row("Account", "%s", acct)
	if a.QuotaBytes > 0 {
		row("Quota", "%s", size(a.QuotaBytes))
	}

	row("Domains", "%d", len(m.Domains))
	for _, d := range m.Domains {
		var extra []string
		if d.Via != "" {
			extra = append(extra, "via "+d.Via)
		}
		if d.TLS {
			extra = append(extra, "TLS")
		}
		if len(d.Aliases) > 0 {
			extra = append(extra, "aliases "+strings.Join(d.Aliases, " "))
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n", d.Name, d.Kind, dash(d.DocumentRoot), dash(d.PHPVersion), dash(strings.Join(extra, ", ")))
	}

	noSOA := 0
	for _, z := range m.Zones {
		if !z.SOA {
			noSOA++
		}
	}
	row("DNS zones", "%d%s", len(m.Zones), cond(noSOA > 0, fmt.Sprintf(" (%d without an SOA record)", noSOA)))

	var mailBytes int64
	for _, acc := range m.Mail.Accounts {
		mailBytes += acc.MailboxBytes
	}
	notImported := 0
	for _, f := range m.Mail.Forwarders {
		for _, d := range f.To {
			if d.Kind == cpmove.DestPipe || d.Kind == cpmove.DestFile {
				notImported++
			}
		}
	}
	row("Mail", "%s (%s), %s%s, %s, %s, filters on %s",
		count(len(m.Mail.Accounts), "account"), size(mailBytes), count(len(m.Mail.Forwarders), "forwarder"),
		cond(notImported > 0, fmt.Sprintf(" (%d to a program or file: not imported)", notImported)),
		count(len(m.Mail.DomainAliases), "domain alias"), count(m.Mail.Autoresponders, "autoresponder"),
		count(len(m.Mail.FilterDomains), "domain"))

	var dumpBytes int64
	for _, d := range append(append([]cpmove.Database(nil), m.Databases.MySQL...), m.Databases.PostgreSQL...) {
		dumpBytes += d.DumpBytes
	}
	row("Databases", "%d MySQL, %d PostgreSQL (%s of dumps), %s",
		len(m.Databases.MySQL), len(m.Databases.PostgreSQL), size(dumpBytes), count(len(m.Databases.Users), "MySQL user"))
	for _, t := range m.TLS {
		row("TLS", "%s: %s until %s%s%s", t.Domain, t.Issuer, t.NotAfter.Format("2006-01-02"),
			cond(t.SelfSigned, ", self-signed"), cond(!t.Key, ", no key"))
	}
	row("FTP", "%s", count(len(m.FTP), "login"))
	row("Cron", "%s", count(m.CronJobs, "job"))
	row("SSH keys", "%d", m.SSHKeys)
	row("DKIM", "%s", count(len(m.DKIM), "domain"))

	h := m.Home
	row("Home", "%s, %s, %s", count64(h.Files, "file"), count64(h.Dirs, "directory"), size(h.Bytes))
	row("", "%s (%d absolute, %d leaving the home directory), %s",
		count64(h.Symlinks, "symbolic link"), h.AbsoluteLinks, h.EscapingLinks, count64(h.HardLinks, "hard link"))
	row("", "%d with set-ID bits, %d device files or named pipes", h.SetIDBits, h.Special)
	if h.Largest != "" {
		row("Largest file", "%s (%s)", h.Largest, size(h.LargestBytes))
	}

	byUse := map[cpmove.Use][]string{}
	for _, it := range m.Items {
		byUse[it.Use] = append(byUse[it.Use], it.Name)
	}
	for _, u := range []cpmove.Use{cpmove.UseImport, cpmove.UseReview, cpmove.UseIgnore, cpmove.UseUnknown} {
		if len(byUse[u]) > 0 {
			row("Items: "+string(u), "%s", strings.Join(byUse[u], " "))
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	if len(m.Warnings) > 0 {
		fmt.Fprintf(w, "\nWarnings:\n")
		for _, warning := range m.Warnings {
			fmt.Fprintf(w, "  - %s\n", warning)
		}
	}
	return nil
}

// count writes n with a noun, in the plural unless n is 1.
func count(n int, noun string) string { return count64(int64(n), noun) }

func count64(n int64, noun string) string {
	switch {
	case n == 1:
	case strings.HasSuffix(noun, "y"):
		noun = strings.TrimSuffix(noun, "y") + "ies"
	case strings.HasSuffix(noun, "s"):
		noun += "es"
	default:
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func prefix(p, v string) string { return cond(v != "", p+v) }

func cond(ok bool, v string) string {
	if ok {
		return v
	}
	return ""
}

func dash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

// size formats a number of bytes with a binary unit.
func size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
