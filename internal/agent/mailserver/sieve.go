// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
	"github.com/yacineoualid/innkeeper/internal/maild"
)

const (
	// rulesDir has a script for each mailbox, by its ID, which says what goes where
	// in it. Dovecot runs it for each message that comes in.
	rulesDir = accountsDir + "/rules"
	// learnSpam and learnGood are run when somebody moves messages into Junk, or out
	// of it.
	learnSpam = accountsDir + "/learn-spam.sieve"
	learnGood = accountsDir + "/learn-good.sieve"
	// compiled is where Dovecot keeps what it made of the scripts, in each mailbox's
	// own folder: it may write there and nowhere else.
	compiled = ";bindir=~/rules"
)

func ruleFile(box string) string { return rulesDir + "/" + box + ".sieve" }

// quoted is a text in a script.
func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// senders is a test for whether a header names one of a list of addresses and
// domains.
func senders(test string, list []string) string {
	var addresses, domains, below []string
	for _, e := range list {
		if strings.Contains(e, "@") {
			addresses = append(addresses, quoted(e))
		} else {
			domains, below = append(domains, quoted(e)), append(below, quoted("*."+e))
		}
	}
	var tests []string
	add := func(part, how string, of []string) {
		if len(of) > 0 {
			tests = append(tests, strings.ReplaceAll(test, "?", part+" "+how)+" ["+strings.Join(of, ", ")+"]")
		}
	}
	add(":all", ":is", addresses)
	add(":domain", ":is", domains)
	add(":domain", ":matches", below)
	return strings.Join(tests, ",\n  ")
}

// rules is a mailbox's script. Mail that somebody does not want goes into Junk, as
// it does if it looks like spam. What one always wants stays in the inbox if it is
// proven to be from there.
func rules(r maild.Rule) string {
	var b strings.Builder
	b.WriteString(header + `require ["envelope", "fileinto", "mailbox", "relational", "comparator-i;ascii-numeric"];
`)
	if len(r.Block) > 0 {
		fmt.Fprintf(&b, "if anyof (%s,\n  %s) {\n  fileinto :create \"Junk\";\n  stop;\n}\n", senders(`address ? "From"`, r.Block), senders(`envelope ? "from"`, r.Block))
	}
	if r.Junk == 0 {
		return b.String()
	}
	junk := fmt.Sprintf(`header :value "ge" :comparator "i;ascii-numeric" %s "%d"`, quoted(maild.HeaderSpam), r.Junk)
	if len(r.Allow) > 0 {
		fmt.Fprintf(&b, "if allof (header :is %s %s, anyof (%s)) {\n  stop;\n}\n", quoted(maild.HeaderFrom), quoted(maild.FromVerified), senders(`address ? "From"`, r.Allow))
	}
	// Without the header, nobody looked at it.
	fmt.Fprintf(&b, "if allof (exists %s, %s) {\n  fileinto :create \"Junk\";\n  stop;\n}\n", quoted(maild.HeaderSpam), junk)
	return b.String()
}

// learns is the script that shows ik-mail a message which somebody moved.
func learns(kind string) string {
	body := header + `require ["vnd.dovecot.pipe", "copy", "imapsieve", "environment", "variables"];
`
	if kind == "good" {
		// What is thrown away from Junk is not good.
		body += `if environment :is "imap.mailbox" ["Trash", "Junk"] {
  stop;
}
`
	}
	return body + `if environment :matches "imap.user" "*" {
  set "box" "${1}";
}
pipe :copy :try "` + maild.LearnName + `" ["` + kind + `", "${box}"];
`
}

// scripts writes all scripts, and takes those of mailboxes away that are gone. It
// needs no reload: Dovecot sees by itself that a script is another one.
func (s *Server) scripts(ctx context.Context, want Settings) error {
	if err := s.folder(ctx, rulesDir, 0o755, ""); err != nil {
		return err
	}
	all := map[string]string{learnSpam: learns("spam"), learnGood: learns("good")}
	for _, d := range want.Domains {
		for _, b := range d.Boxes {
			all[ruleFile(b.ID)] = rules(b.Rule)
		}
	}
	for p, body := range all {
		if old, err := os.ReadFile(s.path(p)); err == nil && string(old) == body {
			continue
		}
		made := p + ".innkeeper-next"
		if err := sysfile.Write(s.path(made), []byte(body), 0o644); err != nil {
			return err
		}
		if err := s.laterThan(made, p); err != nil {
			return err
		}
		if err := os.Rename(s.path(made), s.path(p)); err != nil {
			return err
		}
	}
	list, err := os.ReadDir(s.path(rulesDir))
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range list {
		if _, ok := all[filepath.Join(rulesDir, e.Name())]; !ok {
			errs = append(errs, os.Remove(s.path(filepath.Join(rulesDir, e.Name()))))
		}
	}
	return errors.Join(errs...)
}
