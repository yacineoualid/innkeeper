// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/cpmovetest"
	"github.com/yacineoualid/innkeeper/internal/migrate/whmcstest"
)

// TestCpmoveForm reads a folder as WHM's backups could lie: archives of two
// days, a split one, a folder with files, and things that are no archives.
func TestCpmoveForm(t *testing.T) {
	r := rand.New(rand.NewSource(9)) //nolint:gosec // made-up names
	root := t.TempDir()
	write := func(p string, b []byte, made time.Time) {
		t.Helper()
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, made, made); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	for i := range 6 {
		a := cpmovetest.MakeUp(r)
		// The newest backup has the field; the one of the day before must not count.
		for day, extra := range map[string]string{"2026-12-27": "", "2026-12-28": "NEW_FIELD=yes\n"} {
			a.Files = map[string]string{"cp/" + a.User: "USER=" + a.User + "\nDNS=" + a.Domain + "\n" + extra}
			var b bytes.Buffer
			if err := a.Write(&b, a.User, i%2 == 0); err != nil {
				t.Fatal(err)
			}
			name := a.User + ".tar" + map[bool]string{true: ".gz"}[i%2 == 0]
			made := now
			if extra == "" {
				made = now.Add(-24 * time.Hour)
			}
			if i == 0 && extra != "" {
				write(day+"/accounts/cpmove-"+name+".part00001", b.Bytes()[:100], made)
				write(day+"/accounts/cpmove-"+name+".part00002", b.Bytes()[100:], made)
				continue
			}
			write(day+"/accounts/"+name, b.Bytes(), made)
		}
	}
	a := cpmovetest.MakeUp(r)
	a.Files = map[string]string{"cp/" + a.User: "USER=" + a.User + "\nDNS=" + a.Domain + "\nNEW_FIELD=yes\n"}
	if err := a.Folder(filepath.Join(root, "incremental", "accounts", a.User)); err != nil {
		t.Fatal(err)
	}
	write("2026-12-28/system/dirs.tar.gz", []byte("not an account"), now.Add(time.Hour))
	write("2026-12-28/backup_incomplete", nil, now)

	out := filepath.Join(t.TempDir(), "report.txt")
	code, stdout, errOut := run(t, "cpmove", "form", "-o", out, root)
	if code != 0 || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	b, err := os.ReadFile(out) //nolint:gosec // our own file
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Accounts read: 1 to 10\n", `cp/(user) > "NEW_FIELD" [most]: yes`, "files in parts, gzip (some)", "a folder (some)", "one file, not compressed (some)",
		"refused as not cPanel's, or damaged (some)",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in\n%s", want, b)
		}
	}
	for _, hidden := range []string{root, a.User, "2026-12-28", "dirs"} {
		if strings.Contains(string(b), hidden) {
			t.Errorf("the report has %q", hidden)
		}
	}
	if st, _ := os.Stat(out); st.Mode().Perm() != 0o600 {
		t.Errorf("the report can be read by others: %v", st.Mode())
	}
	if code, _, errOut := run(t, "cpmove", "form", "-o", out, root); code != 1 || !strings.Contains(errOut, "exists") {
		t.Errorf("a report is written over: exit %d, %q", code, errOut)
	}
	if code, stdout, _ := run(t, "cpmove", "form", "-hide", "field", root); code != 0 || strings.Contains(stdout, "NEW_FIELD") {
		t.Errorf("exit %d, and a hidden word is there: %v", code, strings.Contains(stdout, "NEW_FIELD"))
	}
}

func TestCpmoveFormErrors(t *testing.T) {
	empty := t.TempDir()
	list := filepath.Join(empty, "list")
	if err := os.WriteFile(list, []byte(`{"data":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"nothing given", nil, 2, "ik cpmove form"},
		{"no archives", []string{empty}, 1, "no archives found"},
		{"no such path", []string{filepath.Join(empty, "none")}, 1, "no such file"},
		{"not WHM's list", []string{"-accounts", list, empty}, 1, "must be the output of whmapi1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, _, errOut := run(t, append([]string{"cpmove", "form"}, c.args...)...)
			if code != c.code || !strings.Contains(errOut, c.want) {
				t.Errorf("exit %d, stderr %q", code, errOut)
			}
		})
	}
	if code, out, _ := run(t, "cpmove", "form", "-words"); code != 0 || !strings.Contains(out, "\nMAILBOX_FORMAT\n") {
		t.Errorf("exit %d for the list of words", code)
	}
}

func TestWhmcsForm(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "whmcs.sql"), filepath.Join(dir, "report.txt")
	f, err := os.Create(in) //nolint:gosec // our own file
	if err != nil {
		t.Fatal(err)
	}
	h := whmcstest.MakeUp(rand.New(rand.NewSource(1)), "9.0.11", time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), 30) //nolint:gosec // made-up names
	h.Clients[0].First, h.Clients[0].Company = "=1+1\x1b[2J", ""
	if err := errors.Join(h.Write(f, whmcstest.MySQLDump), f.Close()); err != nil {
		t.Fatal(err)
	}
	if code, stdout, errOut := run(t, "whmcs", "form", "-o", out, in); code != 0 || stdout != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, errOut)
	}
	b, err := os.ReadFile(out) //nolint:gosec // our own file
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Version: version 9.0.11", "the credit of a client is the sum of the log: all"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in\n%s", want, b)
		}
	}
	if code, _, errOut := run(t, "whmcs", "form", out); code != 1 || !strings.Contains(errOut, "not a dump of a database") {
		t.Errorf("exit %d, %q for a file that is no dump", code, errOut)
	}
	sums := filepath.Join(dir, "sums.csv")
	code, stdout, errOut := run(t, "whmcs", "sums", "-csv", sums, in)
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		", version 9.0.11, of 28 December 2026.\n", " bills come out as they are, to the cent\n", "\n  Taxes are added to the prices, and are rounded for each line.\n", "\nEUR, ", "\n  the next 12 months ",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("no %q in\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "\x1b") {
		t.Error("a name moves the cursor")
	}
	b, err = os.ReadFile(sums) //nolint:gosec // our own file
	if err != nil {
		t.Fatal(err)
	}
	if list := string(b); !strings.HasPrefix(list, "client,name,currency,open bills,owed,credit,next 12 months\n1,'=1+1?[2J ") || strings.Count(list, "\n") < 20 {
		t.Errorf("the list is %.400s", list)
	}
	if code, _, errOut := run(t, "whmcs", "sums", "-csv", sums, in); code != 1 || !strings.Contains(errOut, "file exists") {
		t.Errorf("exit %d, %q for a list that is there", code, errOut)
	}
	if code, _, _ := run(t, "whmcs"); code != 2 {
		t.Errorf("exit %d without a command", code)
	}
}
