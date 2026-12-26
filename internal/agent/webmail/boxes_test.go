// SPDX-License-Identifier: AGPL-3.0-only

package webmail

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestBoxes(t *testing.T) {
	i, _ := installer(t)
	if err := i.Ensure(t.Context(), []Project{{Account: "shop", UID: 100001, Boxes: map[string]string{"anna@example.com": anna, "bert@example.com": bert}}}); err != nil {
		t.Fatal(err)
	}
	dir := i.Path(DataDir + "/shop/boxes")
	save := func(id string) (string, error) {
		var b bytes.Buffer
		err := i.Save("shop", id, &b)
		return b.String(), err
	}
	if _, err := save(anna); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("nobody opened it: %v", err)
	}
	if err := i.Restore("shop", 100001, anna, strings.NewReader("contacts")); err != nil {
		t.Fatal(err)
	}
	if got, err := save(anna); err != nil || got != "contacts" {
		t.Errorf("saved %q, %v", got, err)
	}
	// What is there now is newer than a backup.
	if err := i.Restore("shop", 100001, anna, strings.NewReader("old")); err != nil {
		t.Fatal(err)
	}
	if got, _ := save(anna); got != "contacts" {
		t.Errorf("a backup took the place of %q", got)
	}
	if list, _ := os.ReadDir(dir); len(list) != 1 {
		t.Errorf("there are %v", list)
	}
	// It may come back before anything else of the project's webmail is there.
	if err := i.Restore("blog", 100002, bert, strings.NewReader("theirs")); err != nil || !i.there(DataDir+"/blog/boxes/"+bert+".sqlite") {
		t.Errorf("for a new project: %v", err)
	}

	// While somebody writes, it waits; what was cut short is not kept.
	w, err := os.OpenFile(filepath.Join(dir, anna+".sqlite"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	if err := lock(w, unix.F_WRLCK, lockShared, lockSize); err != nil {
		t.Skipf("no such locks here: %v", err)
	}
	written := make(chan struct{})
	time.AfterFunc(100*time.Millisecond, func() { _ = lock(w, unix.F_UNLCK, lockShared, lockSize); close(written) })
	begun := time.Now()
	if got, err := save(anna); err != nil || got != "contacts" || time.Since(begun) < 80*time.Millisecond {
		t.Errorf("after %v: %q, %v", time.Since(begun), got, err)
	}
	<-written
	if err := os.WriteFile(filepath.Join(dir, anna+".sqlite-journal"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := save(anna); err == nil {
		t.Error("one that was cut short is kept")
	}
	if err := lock(w, unix.F_WRLCK, lockReserved, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := save(anna); err != nil {
		t.Errorf("while somebody prepares to write: %v", err)
	}

	if err := os.Symlink("/etc/passwd", filepath.Join(dir, bert+".sqlite")); err != nil {
		t.Fatal(err)
	}
	if got, err := save(bert); err == nil {
		t.Errorf("a link gives %q", got)
	}
	for _, id := range []string{"", "../x", "x"} {
		if _, err := save(id); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("mailbox %q: %v", id, err)
		}
		if err := i.Restore("shop", 100001, id, strings.NewReader("")); err == nil {
			t.Errorf("mailbox %q gets something", id)
		}
	}
}

// TestSQLite has SQLite itself keep to the locks.
func TestSQLite(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil || exec.Command(php, "-r", "exit(class_exists('SQLite3') ? 0 : 1);").Run() != nil {
		t.Skip("no SQLite here")
	}
	p := filepath.Join(t.TempDir(), "x.sqlite")
	run := func(code string) string {
		out, _ := exec.Command(php, "-r", `$d = new SQLite3($argv[1]); $d->enableExceptions(true); try { $d->exec($argv[2]); echo "ok"; } catch (Exception $e) { echo $e->getMessage(); }`, p, code).CombinedOutput() //nolint:gosec // the test's own
		return string(out)
	}
	if got := run("CREATE TABLE x (y); INSERT INTO x VALUES (1);"); got != "ok" {
		t.Fatal(got)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := share(f); err != nil {
		t.Fatal(err)
	}
	if got := run("INSERT INTO x VALUES (2);"); !strings.Contains(got, "locked") {
		t.Errorf("written while it is read: %s", got)
	}
	_ = f.Close()
	if got := run("INSERT INTO x VALUES (2);"); got != "ok" {
		t.Errorf("after that: %s", got)
	}
}
