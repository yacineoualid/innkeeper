// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// imageBed is a mailbox with an image beside it.
type imageBed struct {
	*testServer
	t    *testing.T
	size uint64
}

func newImageBed(t *testing.T) *imageBed {
	t.Helper()
	b := &imageBed{testServer: newServer(t, noble), t: t, size: 1 << 30}
	if err := os.MkdirAll(b.path(Folder("shop")), 0o700); err != nil {
		t.Fatal(err)
	}
	return b
}

const (
	inBox   = "/home/.innkeeper/mail/shop/box/Maildir/"
	inImage = "/home/.innkeeper/mail/shop/.fetch-box/image/Maildir/"
)

func (b *imageBed) put(name, text string) {
	b.t.Helper()
	p := b.path(name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(text), 0o600)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *imageBed) gone(name string) {
	b.t.Helper()
	if err := os.RemoveAll(b.path(name)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *imageBed) open() *Image {
	b.t.Helper()
	i, err := b.Image(Mailbox{Project: "shop", UID: 100001, ID: "box", Address: "anna@example.com"})
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = i.Close() })
	return i
}

func (b *imageBed) bring() Brought {
	b.t.Helper()
	got, err := b.open().Bring(b.t.Context(), b.size)
	if err != nil {
		b.t.Fatal(err)
	}
	return got
}

// has are the files of the mailbox, with what is in those that are no messages.
func (b *imageBed) has() string {
	b.t.Helper()
	var out []string
	root := b.path(inBox)
	if err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, _ := filepath.Rel(root, p)
		if _, message := ParseMessage(name); !message {
			text, _ := os.ReadFile(p) //nolint:gosec // the test's
			name += "=" + strings.TrimSpace(strings.SplitN(string(text), "\n", 2)[0])
		}
		out = append(out, name)
		return nil
	}); err != nil && !errors.Is(err, os.ErrNotExist) {
		b.t.Fatal(err)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (b *imageBed) want(what, files string) {
	b.t.Helper()
	if got := b.has(); got != files {
		b.t.Errorf("%s: the mailbox has\n%s\nnot\n%s", what, got, files)
	}
}

func (b *imageBed) old() {
	b.put(inImage+"cur/1.a.h,S=5,W=6:2,S", "one\r\n")
	b.put(inImage+"cur/2.b.h,S=5,W=6:2,", "two\r\n")
	b.put(inImage+".Sent/cur/3.c.h,S=7:2,Sa", "three\r\n")
	b.put(inImage+".Empty/tmp/x", "half")
	b.put(inImage+"dovecot-uidlist", "3 V1700000000 N3 Gabc\n1 :1.a.h,S=5,W=6\n2 :2.b.h,S=5,W=6\n")
	b.put(inImage+"dovecot-uidvalidity", "x")
	b.put(inImage+"dovecot.index.log", "x")
	b.put(inImage+"subscriptions", "V\t2\n\nSent\nEmpty\n")
	b.put(inImage+".Sent/dovecot-keywords", "0 Later")
}

const asOld = ".Empty/maildirfolder= .Sent/cur/3.c.h,S=7:2,Sa .Sent/dovecot-keywords=0 Later .Sent/maildirfolder= cur/1.a.h,S=5,W=6:2,S cur/2.b.h,S=5,W=6:2, " +
	"dovecot-uidlist=3 V1700000000 N10003 Gabc dovecot-uidvalidity=x subscriptions=V\t2"

// TestBring makes a mailbox what the old one is, as long as nobody uses it here.
func TestBring(t *testing.T) {
	b := newImageBed(t)
	b.old()
	if got := b.bring(); got != (Brought{Messages: 3, Bytes: 17, There: 3, Same: true}) {
		t.Errorf("the first time: %+v", got)
	}
	b.want("the first time", asOld)
	if n := len(b.run.cmds); n == 0 || !strings.Contains(strings.Join(b.run.cmds, "\n"), "doveadm mailbox status -u anna@example.com messages vsize Sent") {
		t.Errorf("Dovecot was told %q", b.run.cmds)
	}
	var one, two os.FileInfo
	one, _ = os.Stat(b.path(inBox + "cur/1.a.h,S=5,W=6:2,S"))
	two, _ = os.Stat(b.path(inImage + "cur/1.a.h,S=5,W=6:2,S"))
	if one == nil || two == nil || !os.SameFile(one, two) {
		t.Error("a message is there twice")
	}
	one, _ = os.Stat(b.path(inBox + "dovecot-uidlist"))
	two, _ = os.Stat(b.path(inImage + "dovecot-uidlist"))
	if os.SameFile(one, two) {
		t.Error("Dovecot would write into the image")
	}
	if got := b.bring(); got != (Brought{There: 3, Same: true}) {
		t.Errorf("once more: %+v", got)
	}

	// There, one is deleted, one is read, and one comes.
	b.gone(inImage + "cur/1.a.h,S=5,W=6:2,S")
	if err := os.Rename(b.path(inImage+"cur/2.b.h,S=5,W=6:2,"), b.path(inImage+"cur/2.b.h,S=5,W=6:2,S")); err != nil {
		t.Fatal(err)
	}
	b.put(inImage+"cur/4.d.h,S=6:2,", "four\r\n")
	if got := b.bring(); got != (Brought{Messages: 1, Bytes: 6, There: 3, Same: true}) {
		t.Errorf("after changes there: %+v", got)
	}
	b.want("after changes there", strings.Replace(asOld, "cur/1.a.h,S=5,W=6:2,S cur/2.b.h,S=5,W=6:2,", "cur/2.b.h,S=5,W=6:2,S cur/4.d.h,S=6:2,", 1))

	// Somebody uses it here: now nothing goes any more.
	b.put(inBox+"new/9.here.h,S=4", "here")
	b.gone(inBox + "cur/4.d.h,S=6:2,")
	b.gone(inImage + ".Sent/cur/3.c.h,S=7:2,Sa")
	b.put(inImage+".Sent/cur/5.e.h,S=6:2,Fa", "five\r\n")
	b.put(inImage+".Neu/cur/6.f.h,S=5:2,", "six\r\n")
	b.put(inImage+"subscriptions", "V\t2\n\nNeu\n")
	b.put(inImage+"cur/7.again.h,S=5:2,", "7777\n")
	if got := b.bring(); got != (Brought{Messages: 3, Bytes: 16, There: 5}) {
		t.Errorf("into one that is used: %+v", got)
	}
	used := ".Empty/maildirfolder= .Neu/cur/6.f.h,S=5:2, .Neu/maildirfolder= .Sent/cur/3.c.h,S=7:2,Sa .Sent/cur/5.e.h,S=6:2,F .Sent/dovecot-keywords=0 Later .Sent/maildirfolder= " +
		"cur/2.b.h,S=5,W=6:2,S cur/7.again.h,S=5:2, dovecot-uidlist=3 V1700000000 N10003 Gabc dovecot-uidvalidity=x new/9.here.h,S=4 subscriptions=V\t2"
	b.want("one that is used", used)
	if s := b.read(t, inBox+"subscriptions"); s != "V\t2\n\nSent\nEmpty\nNeu\n" {
		t.Errorf("shown are %q", s)
	}
	// What was brought and deleted here does not come again, not even under another name.
	b.gone(inBox + "cur/7.again.h,S=5:2,")
	if err := os.Rename(b.path(inImage+"cur/7.again.h,S=5:2,"), b.path(inImage+"cur/8.other.h,S=5:2,")); err != nil {
		t.Fatal(err)
	}
	if got := b.bring(); got != (Brought{There: 5}) {
		t.Errorf("once more: %+v", got)
	}
	// The old mailbox is empty, or lost: nothing here goes.
	b.gone(inImage)
	if got := b.bring(); got != (Brought{}) {
		t.Errorf("from an empty one: %+v", got)
	}
	b.want("at last", strings.Replace(used, "cur/7.again.h,S=5:2, ", "", 1))
}

// TestBringAfterAnArchive has what came in an archive become what the old mailbox is by
// then, and later adds to it, without anything twice.
func TestBringAfterAnArchive(t *testing.T) {
	fill := func(b *imageBed) {
		// The archive has files of the old server, which end their lines with LF.
		b.put(inBox+"cur/1.old.example,S=4:2,S", "one\n")
		b.put(inBox+".Sent/cur/3.old.example,S=6:2,S", "three\n")
		b.old()
	}
	b := newImageBed(t)
	fill(b)
	if err := b.open().Left(); err != nil {
		t.Fatal(err)
	}
	if got := b.bring(); got != (Brought{Messages: 1, Bytes: 5, There: 3, Same: true}) {
		t.Errorf("nobody used it: %+v", got)
	}
	b.want("nobody used it", asOld)

	b = newImageBed(t)
	fill(b)
	if err := b.open().Left(); err != nil {
		t.Fatal(err)
	}
	b.put(inBox+"new/9.here.h", "here")
	if got := b.bring(); got != (Brought{Messages: 1, Bytes: 5, There: 3}) {
		t.Errorf("somebody used it: %+v", got)
	}
	b.want("somebody used it", ".Sent/cur/3.old.example,S=6:2,S cur/1.old.example,S=4:2,S cur/2.b.h,S=5,W=6:2, new/9.here.h")
}

// Mail of a second mailbox comes beside that of the first.
func TestBringFromAnother(t *testing.T) {
	b := newImageBed(t)
	from := func(source string) {
		t.Helper()
		if err := b.open().From(source); err != nil {
			t.Fatal(err)
		}
	}
	from("anna at old.example")
	b.put(inImage+"cur/1.a.h,S=5,W=6:2,S", "one\r\n")
	b.put(inImage+"dovecot-uidlist", "3 V1700000000 N2 Gabc\n1 :1.a.h,S=5,W=6\n")
	if got := b.bring(); !got.Same || got.Messages != 1 {
		t.Errorf("%+v", got)
	}
	from("anna at old.example")
	if _, err := os.Stat(b.path(inImage + "cur/1.a.h,S=5,W=6:2,S")); err != nil {
		t.Error("the image did not stay:", err)
	}
	from("bert at old.example")
	if _, err := os.Stat(b.path(inImage)); err == nil {
		t.Error("the image of another mailbox is still there")
	}
	b.put(inImage+"cur/9.z.h,S=5,W=6:2,", "two\r\n")
	b.put(inImage+"dovecot-uidlist", "3 V1800000000 N2 Gdef\n1 :9.z.h,S=5,W=6\n")
	got := b.bring()
	if got.Same || got.Messages != 1 || strings.Count(b.has(), ",S=5,W=6") != 2 {
		t.Errorf("%+v, the mailbox has %s", got, b.has())
	}
}

// A first try elsewhere that brought nothing does not count.
func TestBringAfterAWrongServer(t *testing.T) {
	b := newImageBed(t)
	b.put(inBox+"cur/1.a.h,S=5,W=6:2,", "one\r\n")
	i := b.open()
	if err := errors.Join(i.Left(), i.From("anna at wrong.example"), i.From("anna at old.example")); err != nil {
		t.Fatal(err)
	}
	b.put(inImage+"cur/5.b.h,S=5,W=6:2,S", "two\r\n")
	b.put(inImage+"dovecot-uidlist", "3 V1700000000 N9 Gabc\n8 :5.b.h,S=5,W=6\n")
	if got := b.bring(); !got.Same || got.Messages != 1 || strings.Contains(b.has(), "1.a.h") {
		t.Errorf("%+v, the mailbox has %s", got, b.has())
	}
}

func TestBringWithoutRoom(t *testing.T) {
	b := newImageBed(t)
	b.old()
	b.size = 16
	var small SmallError
	if _, err := b.open().Bring(t.Context(), b.size); !errors.As(err, &small) || small != (SmallError{Has: 16, Needs: 17}) {
		t.Errorf("%v", err)
	}
	b.want("without room", "")
	b.size = 17
	b.bring()
	b.want("with room", asOld)
	b.put(inBox+"new/9.here.h,S=4", "here")
	b.put(inImage+"cur/4.d.h,S=6:2,", "four\r\n")
	b.size = 26
	if _, err := b.open().Bring(t.Context(), b.size); !errors.As(err, &small) || small != (SmallError{Has: 26, Needs: 27}) || !strings.Contains(err.Error(), "make it larger") {
		t.Errorf("%v", err)
	}
	b.size = 0 // no limit
	if got := b.bring(); got.Messages != 1 {
		t.Errorf("%+v", got)
	}
}

// TestBringHostile takes nothing but messages out of an image that somebody else made.
func TestBringHostile(t *testing.T) {
	b := newImageBed(t)
	b.old()
	b.put("/etc/secret", "secret")
	b.put("/home/.innkeeper/mail/shop/bert/Maildir/cur/1.bert.h,S=6:2,S", "secret")
	for name, to := range map[string]string{
		"cur/8.link:2,": "/etc/secret", ".Up": "../../../bert/Maildir", ".Sent/cur/9.link:2,": "../../../../../bert/Maildir/cur/1.bert.h,S=6:2,S", "dovecot-uidvalidity.5": "/etc/secret",
	} {
		if err := os.Symlink(to, b.path(inImage+name)); err != nil {
			t.Fatal(err)
		}
		if _, err := b.open().Bring(t.Context(), b.size); err == nil || !strings.Contains(err.Error(), "is not used") {
			t.Errorf("%s: %v", name, err)
		}
		b.gone(inImage + name)
	}
	b.want("after all that", "")
	// All of it is a link.
	image := b.path(inImage[:len(inImage)-1])
	b.gone(inImage)
	if err := os.Symlink("../../bert/Maildir", image); err != nil {
		t.Fatal(err)
	}
	if _, err := b.open().Bring(t.Context(), b.size); err == nil {
		t.Error("another mailbox was taken for the image")
	}
	b.want("after a link", "")
}

func TestForgetImages(t *testing.T) {
	b := newImageBed(t)
	b.old()
	b.bring()
	live := map[string]map[string]bool{"shop": {"box": true}}
	idle := func(string) bool { return false }
	there := func() bool { return b.exists(inImage) }
	if err := b.ForgetImages(live, idle); err != nil || !there() {
		t.Errorf("a new one went: %v", err)
	}
	b.clock = time.Now().Add(31 * 24 * time.Hour)
	if err := b.ForgetImages(live, func(string) bool { return true }); err != nil || !there() {
		t.Errorf("one in use went: %v", err)
	}
	if err := b.ForgetImages(live, idle); err != nil || there() {
		t.Errorf("an old one stayed: %v", err)
	}
	b.old()
	b.clock = time.Now()
	if err := b.ForgetImages(nil, idle); err != nil || there() || !b.exists(inBox) {
		t.Errorf("that of a mailbox that is gone: %v", err)
	}
	b.old()
	if err := b.open().Forget(); err != nil || there() {
		t.Errorf("forgotten: %v", err)
	}
}

func TestFurtherOn(t *testing.T) {
	for in, want := range map[string]string{
		"3 V1 N5 Gx\n1 :a\n": "3 V1 N10005 Gx\n1 :a\n", "3 V1 N5\n": "3 V1 N10005\n", "3 N5 V1\nN6\n": "3 N10005 V1\nN6\n", "1 1 5\n1 a\n": "1 1 5\n1 a\n",
		"3 V1 N4294967290 G\n": "3 V1 N4294967290 G\n", "": "", "3 V1 N5": "3 V1 N10005\n", "x\n1 a": "x\n1 a",
		"3 V1 N1 G\n1 :a\n7098 W5 :b\nx y\n": "3 V1 N17099 G\n1 :a\n7098 W5 :b\nx y\n",
	} {
		if got, err := io.ReadAll(FurtherOn(strings.NewReader(in))); err != nil || string(got) != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}
