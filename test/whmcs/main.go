// SPDX-License-Identifier: AGPL-3.0-only

// Command whmcs makes up dumps of WHMCS databases, for the browser test of the
// server checks (docs/testing.md). Nobody of the project has WHMCS (ADR-0070).
//
//	whmcs host FILE CLIENTS NAME DOMAIN EMAIL
//	    a host with so many clients, who has lived for fourteen months until
//	    today. One client has EMAIL, and a service whose account is NAME and whose
//	    domain is DOMAIN
//	whmcs hostile FILE
//	    a small file that unpacks to more than anybody can keep
package main

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "whmcs:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 6 && args[0] == "host":
		clients, err := strconv.Atoi(args[2])
		if err != nil || clients < 10 {
			return errors.New("ten clients are the least")
		}
		return write(args[1], func(w io.Writer) error { return host(w, clients, args[3], args[4], args[5]) })
	case len(args) == 2 && args[0] == "hostile":
		return write(args[1], hostile)
	}
	return errors.New("see the comment in test/whmcs/main.go")
}

func write(name string, what func(io.Writer) error) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the path is the caller's own
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	return errors.Join(what(z), z.Close(), f.Close())
}

func host(w io.Writer, clients int, name, domain, email string) error {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	h := whmcstest.MakeUp(rand.New(rand.NewSource(today.Unix())), "9.0.11", today, clients) //nolint:gosec // made up
	for i := range h.Services {
		s := &h.Services[i]
		if c := &h.Clients[s.Client-1]; s.Status == "Active" && s.Product == 1 && s.Cycle == "Monthly" && c.Status == "Active" {
			s.User, s.Domain, c.Email = name, domain, email
			return h.Write(w, whmcstest.MySQLDump)
		}
	}
	return errors.New("nobody has the first product")
}

func hostile(w io.Writer) error {
	if _, err := io.WriteString(w, "CREATE TABLE `tblclients` (`id` int, `firstname` text, `companyname` text);\n"); err != nil {
		return err
	}
	row := ",'" + strings.Repeat("Many ", 200) + "','" + strings.Repeat("More ", 200) + "')"
	for n := range 600_000 {
		if _, err := fmt.Fprintf(w, "INSERT INTO `tblclients` VALUES (%d%s;\n", n, row); err != nil {
			return err
		}
	}
	return nil
}
