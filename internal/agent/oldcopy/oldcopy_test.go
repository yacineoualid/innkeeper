// SPDX-License-Identifier: AGPL-3.0-only

package oldcopy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/migrate/landing"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldserver"
	"github.com/yacineoualid/innkeeper/internal/migrate/oldservertest"
)

// TestMain lets the test's own program take the place of the agent's.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == Verb {
		status, err := Main(os.Args[2:], os.Stdin, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, "innkeeperd:", err)
		}
		syscall.Exit(status) // os.Exit waits for a second when the race detector is on
	}
	os.Exit(m.Run())
}

// bed is a home on a made-up old server, and one here.
type bed struct {
	t         *testing.T
	server    *oldservertest.Server
	conn      *oldserver.Conn
	old, here string
	rules     []string
	bytes     int64
}

func newBed(t *testing.T) *bed {
	t.Helper()
	if _, err := exec.LookPath("rsync"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("there is no rsync")
		}
		t.Skip("there is no rsync")
	}
	w := &oldservertest.World{Dir: t.TempDir()}
	if err := w.Plant(); err != nil {
		t.Fatal(err)
	}
	b := &bed{t: t, server: oldservertest.Serve(t, w), old: filepath.Join(w.Dir, "home2/anna"), here: filepath.Join(t.TempDir(), "home/anna")}
	b.write(b.old, map[string]string{"public_html/index.php": "<?php echo 1;\n", "public_html/big.bin": strings.Repeat("0123456789abcdef", 1<<16)})
	b.write(b.here, nil)
	for _, n := range landing.Excluded() {
		b.rules = append(b.rules, Exclude(n, false))
	}
	b.connect()
	return b
}

func (b *bed) connect() {
	b.t.Helper()
	at := oldserver.Server{Host: "old.example", Port: 22}
	met, err := b.server.Reacher().Meet(b.t.Context(), at)
	if err != nil {
		b.t.Fatal(err)
	}
	private, public, err := oldserver.NewKey("x")
	if err != nil {
		b.t.Fatal(err)
	}
	b.server.Let(b.t, public)
	at.Key = met.Key
	if b.conn, err = b.server.Reacher().Connect(b.t.Context(), at, private); err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = b.conn.Close() })
}

func (b *bed) write(dir string, files map[string]string) {
	b.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // a test's own
		b.t.Fatal(err)
	}
	for n, body := range files {
		p := filepath.Join(dir, n)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(body), 0o644)); err != nil { //nolint:gosec // as above
			b.t.Fatal(err)
		}
	}
}

func runs(ctx context.Context, args ...string) Program {
	cmd := exec.CommandContext(ctx, os.Args[0], append([]string{Verb}, args...)...) //nolint:gosec // the test's own
	return Program{Cmd: cmd, Stop: func() {}}
}

// send asks the old server for the home, as the agent does.
func (b *bed) send(from string) Send {
	return func(ctx context.Context, word string, in io.Reader, out, said io.Writer) error {
		c, err := oldserver.Sender("anna", from, word)
		if err != nil {
			return err
		}
		c.Err = said
		return b.conn.Run(ctx, c, in, out)
	}
}

func (b *bed) copy(ctx context.Context, p Program, rules ...string) (Result, error) {
	return Copy(ctx, p, Task{From: "/home2/anna", To: b.here, Rules: append(rules, b.rules...)}, b.send("/home2/anna"), func(n int64) { b.bytes = n })
}

func (b *bed) bring(rules ...string) Result {
	b.t.Helper()
	res, err := b.copy(b.t.Context(), runs(b.t.Context(), "files"), rules...)
	if err != nil {
		b.t.Fatal(err)
	}
	return res
}

// tree is what a folder has: files with their rights, times and content, and links.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n, _ := filepath.Rel(dir, p)
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			out = append(out, fmt.Sprintf("%q %v", n, fi.Mode()))
		case d.Type() == fs.ModeSymlink:
			to, _ := os.Readlink(p)
			out = append(out, fmt.Sprintf("%q -> %q", n, to))
		default:
			b, err := os.ReadFile(p) //nolint:gosec // a test's own
			if err != nil {
				return err
			}
			out = append(out, fmt.Sprintf("%q %v %d %d %q", n, fi.Mode(), fi.ModTime().UnixNano(), len(b), b[:min(len(b), 40)]))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

func (b *bed) same() {
	b.t.Helper()
	if got, want := tree(b.t, b.here), tree(b.t, b.old); got != want {
		b.t.Errorf("here\n%s\nthere\n%s", got, want)
	}
}

func TestCopy(t *testing.T) {
	b := newBed(t)
	b.write(b.old, map[string]string{
		"odd [name]*?/a\\b.txt": "x", "odd\nname": "y", "-rf": "z", "ünï": "u", "public_html/.htaccess": "Deny from all\n", "closed/x": "x", "public_html/closed*.txt": "x", "public_html/closed1.txt": "stays",
	})
	if err := errors.Join(
		os.Symlink("public_html", filepath.Join(b.old, "www")), os.Symlink("/etc/passwd", filepath.Join(b.old, "passwd")),
		os.Link(filepath.Join(b.old, "-rf"), filepath.Join(b.old, "same")), os.Chmod(filepath.Join(b.old, "ünï"), 0o4751), os.Chmod(filepath.Join(b.old, "public_html"), 0o750), //nolint:gosec // a test's own
		os.Chtimes(filepath.Join(b.old, "-rf"), time.Time{}, time.Unix(1_500_000_000, 0)),
	); err != nil {
		t.Fatal(err)
	}
	// What does not come along, and what is Innkeeper's own here.
	b.write(b.old, map[string]string{"mail/cur/1": "m", "etc/x": "e", ".cpanel/x": "c", ".ssh/authorized_keys": "k", ".ssh/id": "i"})
	b.write(b.here, map[string]string{"public_html/index.html": "the first page", ".innkeeper/x": "ours", ".php/x": "ours", "mail/mine": "mine", ".ssh/authorized_keys": "ours"})
	res := b.bring(Exclude("closed", true), Exclude("public_html/closed*.txt", true))
	if res.Failed > 0 || b.bytes < 1<<20 {
		t.Errorf("%+v, %d bytes", res, b.bytes)
	}
	for name, want := range map[string]string{".innkeeper/x": "ours", ".php/x": "ours", "mail/mine": "mine", ".ssh/authorized_keys": "ours", ".ssh/id": "i", "public_html/closed1.txt": "stays"} {
		if got, err := os.ReadFile(filepath.Join(b.here, name)); err != nil || string(got) != want { //nolint:gosec // a test's own
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	// Without these, both are the same, but for the bit that gives rights away.
	for _, n := range []string{"mail", "etc", ".cpanel", ".ssh", "closed", "public_html/closed*.txt"} {
		if err := os.RemoveAll(filepath.Join(b.old, n)); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"mail", ".innkeeper", ".php", ".ssh"} {
		if err := os.RemoveAll(filepath.Join(b.here, n)); err != nil {
			t.Fatal(err)
		}
	}
	if fi, err := os.Stat(filepath.Join(b.here, "ünï")); err != nil || fi.Mode() != 0o751 {
		t.Errorf("mode: %v, %v", fi.Mode(), err)
	}
	if err := os.Chmod(filepath.Join(b.old, "ünï"), 0o751); err != nil { //nolint:gosec // as above
		t.Fatal(err)
	}
	b.same()
	a, err1 := os.Stat(filepath.Join(b.here, "-rf"))
	s, err2 := os.Stat(filepath.Join(b.here, "same"))
	if err1 != nil || err2 != nil || !os.SameFile(a, s) {
		t.Error("two names of one file are two files")
	}

	// Again, without a change: next to nothing goes over the line.
	b.bring()
	if b.bytes > 10_000 {
		t.Errorf("%d bytes for nothing new", b.bytes)
	}
	// With changes, here and there.
	b.write(b.old, map[string]string{"public_html/index.php": "<?php echo 2;\n", "public_html/new/page.php": "new"})
	b.write(b.here, map[string]string{"public_html/index.php": "<?php echo 'here';\n", "public_html/cache/x": "made here"})
	if err := os.Remove(filepath.Join(b.old, "odd\nname")); err != nil {
		t.Fatal(err)
	}
	b.bring()
	b.same()

	for _, c := range b.server.Commands() {
		if !strings.Contains(c, `'\''runuser'\'' '\''-u'\'' '\''anna'\'' '\''--'\'' '\''rsync'\'' '\''--server'\'' '\''--sender'\'' '\''-`) || !strings.Contains(c, `'\''--timeout=900'\'' '\''.'\'' '\''/home2/anna/'\'''`) {
			t.Errorf("ran %s", c)
		}
	}
}

func TestCopyMail(t *testing.T) {
	b := newBed(t)
	b.write(b.old, map[string]string{
		"mail/x.example/info/cur/1.a:2,S": "one", "mail/x.example/info/new/2.b": "two", "mail/x.example/info/tmp/3": "half", "mail/x.example/info/.Sent/cur/4.c:2,S": "three", "mail/x.example/info/.Sent/dovecot.index": "i",
		"mail/x.example/info/dovecot.index.cache": "c", "mail/x.example/info/maildirsize": "s", "mail/x.example/info/subscriptions": "V\t2\n\nSent\n", "mail/x.example/info/dovecot-uidlist": "3 V1 N5\n",
		"mail/x.example/info/other/cur/5": "no folder of the mailbox", "mail/x.example/info/.Sent/maildirfolder": "",
	})
	if err := os.Symlink("/etc/passwd", filepath.Join(b.old, "mail/x.example/info/cur/9.link:2,S")); err != nil {
		t.Fatal(err)
	}
	b.write(b.here, map[string]string{"cur/7.gone:2,S": "it is gone there"})
	bring := func() {
		t.Helper()
		if _, err := Copy(t.Context(), runs(t.Context(), "files"), Task{To: b.here, Mail: true, Rules: MailRules()}, b.send("/home2/anna/mail/x.example/info"), func(int64) {}); err != nil {
			t.Fatal(err)
		}
	}
	bring()
	files := func() []string {
		var out []string
		_ = filepath.WalkDir(b.here, func(p string, d fs.DirEntry, _ error) error {
			n, _ := filepath.Rel(b.here, p)
			fi, _ := d.Info()
			if want := map[bool]fs.FileMode{true: fs.ModeDir | 0o700, false: 0o600}[d.IsDir()]; n != "." && fi.Mode() != want {
				t.Errorf("%s: %v", n, fi.Mode())
			}
			if !d.IsDir() {
				out = append(out, n)
			}
			return nil
		})
		slices.Sort(out)
		return out
	}
	want := []string{".Sent/cur/4.c:2,S", ".Sent/maildirfolder", "cur/1.a:2,S", "dovecot-uidlist", "new/2.b", "subscriptions"}
	if got := files(); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// Somebody reads a message over there, and deletes another.
	if err := errors.Join(os.Rename(filepath.Join(b.old, "mail/x.example/info/new/2.b"), filepath.Join(b.old, "mail/x.example/info/cur/2.b:2,S")), os.Remove(filepath.Join(b.old, "mail/x.example/info/cur/1.a:2,S"))); err != nil {
		t.Fatal(err)
	}
	bring()
	want[2], want[4] = "cur/2.b:2,S", "dovecot-uidlist"
	want = append(want[:3], "dovecot-uidlist", "subscriptions")
	if got := files(); !slices.Equal(got, want) {
		t.Errorf("then %q", got)
	}
}

// What goes wrong, and how it is said.
func TestCopyFails(t *testing.T) {
	b := newBed(t)
	b.server.Refuse(func(string) bool { return true })
	if _, err := b.copy(t.Context(), runs(t.Context(), "files")); err == nil || !strings.Contains(err.Error(), "it is out of order") {
		t.Errorf("a server that is out of order: %v", err)
	}
	b.server.Refuse(nil)

	// The connection breaks off in the middle. The next time goes on.
	cut := atomic.Bool{}
	_, err := Copy(t.Context(), runs(t.Context(), "files"), Task{To: b.here, Rules: b.rules}, b.send("/home2/anna"), func(n int64) {
		if n > 300<<10 && cut.CompareAndSwap(false, true) {
			b.server.Cut()
		}
	})
	if !errors.Is(err, ErrBroke) {
		t.Errorf("a connection that breaks off: %v", err)
	}
	b.connect()
	b.bring()
	b.same()

	// Somebody gives up.
	ctx, cancel := context.WithCancel(t.Context())
	b.write(b.old, map[string]string{"public_html/big2.bin": strings.Repeat("fedcba9876543210", 1<<16)})
	_, err = Copy(ctx, runs(ctx, "files"), Task{To: b.here, Rules: b.rules}, b.send("/home2/anna"), func(n int64) {
		if n > 300<<10 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("given up: %v", err)
	}
	b.bring()
	b.same()

	// A folder that is not there.
	if _, err := Copy(t.Context(), runs(t.Context(), "files"), Task{To: b.here, Rules: b.rules}, b.send("/home2/nobody"), func(int64) {}); err == nil {
		t.Error("a home that is not there is no error")
	}
	b.same()
}

// Files that cannot be written, or read, are named, and the rest comes along.
func TestCopySome(t *testing.T) {
	b := newBed(t)
	b.write(b.old, map[string]string{"public_html/" + strings.Repeat("n", 250) + ".txt": "too long for the one that is written first", "public_html/later.txt": "comes"})
	if os.Geteuid() != 0 {
		b.write(b.old, map[string]string{"public_html/closed.txt": "x"})
		if err := os.Chmod(filepath.Join(b.old, "public_html/closed.txt"), 0); err != nil {
			t.Fatal(err)
		}
	}
	res := b.bring()
	t.Logf("%+v", res)
	if got, err := os.ReadFile(filepath.Join(b.here, "public_html/later.txt")); err != nil || string(got) != "comes" {
		t.Errorf("the rest: %q, %v", got, err)
	}
	if os.Geteuid() != 0 && (res.Failed != 1 || res.Problems[0].Why != "Permission denied" || !strings.HasSuffix(res.Problems[0].Name, "/public_html/closed.txt")) {
		t.Errorf("got %+v", res)
	}
}

func TestErrorLines(t *testing.T) {
	e := &errorLines{dir: "/home/anna/"}
	for _, l := range []string{
		"rsync: [sender] send_files failed to open \"/home2/anna/a \"b\"/x\": Permission denied (13)\n", "rsync: [receiver] mkstemp \"/home/anna/x/.y.5fJQ2h\" failed: File name too long (36)\nIO error enc",
		"ountered -- skipping file deletion\nrsync: opendir \"/x\" failed: Permission denied (13)\n", "rsync error: some files/attrs were not transferred (see previous errors) (code 23) at main.c(1865) [generator=3.2.7]\n",
	} {
		_, _ = io.WriteString(e, l)
	}
	res, last, full := e.all()
	if res.Failed != 3 || last != "" || full || !slices.Equal(res.Problems, []Problem{{`/home2/anna/a "b"/x`, "Permission denied"}, {"x/.y.5fJQ2h", "File name too long"}, {"/x", "Permission denied"}}) {
		t.Errorf("%+v, %q, %v", res, last, full)
	}
	_, _ = io.WriteString(e, "rsync: [receiver] write failed on \"/home/anna/x\": Disk quota exceeded (122)\nrsync error: error in file IO (code 11) at receiver.c(378) [receiver=3.2.7]")
	if _, last, full := e.all(); !full || last != "rsync error: error in file IO (code 11) at receiver.c(378) [receiver=3.2.7]" {
		t.Errorf("%q, %v", last, full)
	}
}

// Whatever a program in the cage asks for, it gets the one folder, or nothing.
func TestAsked(t *testing.T) {
	b := newBed(t)
	for says, ok := range map[string]bool{
		`["old","rsync","--server","--sender","-rte.iLsfxCIvu",".","/etc/"]`:                   true, // and the agent takes the word alone
		`["old","rsync","--server","--sender","--remove-source-files",".","/"]`:                false,
		`["old","rsync","--server","--sender","-re.x;id",".","/"]`:                             false,
		`["old","rsync","--server","-re.iLsfxCIvu",".","/","x"]`:                               false,
		`["old","sh","-c","id","x","y"]`:                                                       false,
		`{}`:                                                                                   false,
		`["old","rsync","--server","--sender","-L` + strings.Repeat("r", 10) + `e.x",".","/"]`: false,
	} {
		before := len(b.server.Commands())
		cmd := exec.CommandContext(t.Context(), "sh", "-c", `read -r task; printf '%s\n' "$1"; cat >/dev/null`, "sh", says) //nolint:gosec // a test's own
		_, err := Copy(t.Context(), Program{Cmd: cmd, Stop: func() {}}, Task{To: b.here}, func(ctx context.Context, word string, in io.Reader, out, said io.Writer) error {
			c, err := oldserver.Sender("anna", "/home2/anna", word)
			if err != nil {
				return err
			}
			c.Err = said
			// A made-up rsync does not answer. What would have run is of interest here.
			c.Argv = append([]string{"echo"}, c.Argv...)
			return b.conn.Run(ctx, c, in, out)
		}, func(int64) {})
		if ok {
			err = nil
		}
		ran := b.server.Commands()[before:]
		if (err == nil) != ok || len(ran) != map[bool]int{true: 1}[ok] {
			t.Errorf("%s: %v, ran %q", says, err, ran)
		}
		if ok && !strings.Contains(ran[0], `'\''.'\'' '\''/home2/anna/'\'''`) {
			t.Errorf("%s: ran %q", says, ran)
		}
	}
}

func TestTidy(t *testing.T) {
	dir := t.TempDir()
	b := &bed{t: t}
	b.write(dir, map[string]string{
		"public_html/.htaccess": "AuthUserFile /home2/anna/.htpasswds/x\n", "public_html/sub/.htaccess": "Deny from all\n", "public_html/config.php": "$user = 'anna_shop';", "public_html/other.php": "nobody",
		"public_html/picture.png": "anna_shop", "mail/.htaccess": "/home2/anna/x", ".innkeeper/config.php": "anna_shop", ".cpanel/x.php": "anna_shop", "x.txt": "/home2/anna",
	})
	at := time.Unix(1_600_000_000, 0)
	if err := errors.Join(
		os.Symlink("/home2/anna/public_html", filepath.Join(dir, "www")), os.Symlink("/home2/anna2/x", filepath.Join(dir, "others")), os.Symlink("/home2/anna/public_html/config.php", filepath.Join(dir, "public_html/link.php")),
		os.Chtimes(filepath.Join(dir, "public_html/.htaccess"), at, at), os.Chmod(filepath.Join(dir, "public_html/.htaccess"), 0o604), //nolint:gosec // a test's own
	); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	if err := tidyIn(&said, dir, "/home2/anna", "/home/anna", []string{"anna_shop", "x"}); err != nil {
		t.Fatal(err)
	}
	var names []string
	got, err := ReadTidied(&said, func(name string, content []byte) { names = append(names, name+"="+string(content)) })
	if err != nil {
		t.Fatal(err)
	}
	if want := (Tidied{Files: 6, Folders: 2, Links: 3, Bytes: got.Bytes, Rewritten: 1}); got != want {
		t.Errorf("got %+v", got)
	}
	if !slices.Equal(names, []string{"public_html/config.php=$user = 'anna_shop';"}) {
		t.Errorf("settings: %q", names)
	}
	for name, want := range map[string]string{"public_html/.htaccess": "AuthUserFile /home/anna/.htpasswds/x\n", "mail/.htaccess": "/home2/anna/x", "x.txt": "/home2/anna"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want { //nolint:gosec // a test's own
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
	for name, want := range map[string]string{"www": "/home/anna/public_html", "others": "/home2/anna2/x", "public_html/link.php": "/home/anna/public_html/config.php"} {
		if to, err := os.Readlink(filepath.Join(dir, name)); err != nil || to != want {
			t.Errorf("%s: %q, %v", name, to, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "public_html/.htaccess")); err != nil || !fi.ModTime().Equal(at) || fi.Mode() != 0o604 {
		t.Errorf(".htaccess: %v, %v", fi, err)
	}
	if _, err := ReadTidied(bytes.NewReader(said.Bytes()), func(string, []byte) {}); err == nil {
		t.Error("nothing is taken for a result")
	}
}

func TestRename(t *testing.T) {
	dir := t.TempDir()
	b := &bed{t: t}
	b.write(dir, map[string]string{"public_html/config.php": "'anna_shop'", "public_html/caf\xe9.php": "'anna_shop'", "public_html/not-named.php": "'anna_shop'"})
	outside := filepath.Join(t.TempDir(), "outside.php")
	at := time.Unix(1_600_000_000, 0)
	config := filepath.Join(dir, "public_html/config.php")
	if err := errors.Join(os.WriteFile(outside, []byte("'anna_shop'"), 0o600), os.Symlink(outside, filepath.Join(dir, "link.php")), os.Chtimes(config, at, at), os.Chmod(config, 0o640)); err != nil { //nolint:gosec // a test's own
		t.Fatal(err)
	}
	if err := Rename(dir, Renaming{Names: map[string]string{"anna_shop": "alice_shop"}, Files: [][]byte{
		[]byte("public_html/config.php"), []byte("public_html/caf\xe9.php"), []byte("link.php"), []byte("gone.php"), []byte("public_html"), []byte("../outside.php"),
	}}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{config: "'alice_shop'", filepath.Join(dir, "public_html/caf\xe9.php"): "'alice_shop'", filepath.Join(dir, "public_html/not-named.php"): "'anna_shop'", outside: "'anna_shop'"} {
		if b, err := os.ReadFile(name); err != nil || string(b) != want { //nolint:gosec // as above
			t.Errorf("%q is %q, %v", name, b, err)
		}
	}
	if fi, err := os.Stat(config); err != nil || !fi.ModTime().Equal(at) || fi.Mode() != 0o640 {
		t.Errorf("%v, %v", fi, err)
	}
}
