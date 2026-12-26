// SPDX-License-Identifier: AGPL-3.0-only

package mailserver

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yacineoualid/innkeeper/internal/agent/sysfile"
)

func TestFolderName(t *testing.T) {
	for dir, want := range map[string]string{
		"": "INBOX", ".Archive.2025": "Archive/2025", ".Entw&APw-rfe": "Entwürfe", ".A &- B": "A & B", ".&U,BTFw-": "台北", ".&2D3eAA-": "😀",
		".broken &x": "broken &x", ".&!-": "&!-",
	} {
		if got := FolderName(dir); got != want {
			t.Errorf("%q: %q, want %q", dir, got, want)
		}
	}
}

func TestParseMessage(t *testing.T) {
	for p, want := range map[string]string{
		"cur/1.M1.h,S=5:2,S": " cur 1.M1.h", "new/1.M1.h": " new 1.M1.h", ".Sent/cur/2:2,": ".Sent cur 2",
		"tmp/1": "", "dovecot-uidlist": "", "cur/": "", "cur/.nfs1": "", "Sent/cur/1": "", ".Sent/x/cur/1": "", "../cur/1": "", ".Sent/dovecot.index": "",
	} {
		m, ok := ParseMessage(p)
		if got := strings.Join([]string{m.Folder, m.Part, m.unique()}, " "); ok != (want != "") || ok && got != want {
			t.Errorf("%q: %q, %v", p, got, ok)
		}
		if ok && m.path() != p {
			t.Errorf("%q becomes %q", p, m.path())
		}
	}
	for name, want := range map[string]bool{
		"subscriptions": true, "dovecot-uidlist": true, ".Sent/dovecot-keywords": true, "dovecot-uidvalidity.5a3": true, ".Sent/maildirfolder": true,
		"dovecot.index.cache": false, ".Sent/subscriptions": false, "x/dovecot-uidlist": false, "../dovecot-uidlist": false,
	} {
		if Kept(name) != want {
			t.Errorf("%s is kept: %v", name, !want)
		}
	}
}

const box = "/home/.innkeeper/mail/shop/box/Maildir/"

// tree lists all files of the project's mail with what is in them.
func (s *testServer) tree(t *testing.T) string {
	t.Helper()
	var out []string
	root := s.path(Folder("shop"))
	if err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			name, _ := filepath.Rel(root, p)
			b, _ := os.ReadFile(p) //nolint:gosec // a test's
			out = append(out, name+"="+strings.ReplaceAll(string(b), "\n", "|"))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

func (s *testServer) returned(t *testing.T, all bool, files map[string]string) *Return {
	t.Helper()
	r, err := s.Return(Mailbox{Project: "shop", UID: 100000, ID: "box", Address: "anna@example.com"}, "r-0")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := r.Take(name, time.Unix(1700000000, 0), strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Put(t.Context(), all); err != nil {
		t.Fatal(err)
	}
	return r
}

func (s *testServer) have(t *testing.T, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := sysfile.Write(s.path(box+name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReturnAddsWhatIsMissing(t *testing.T) {
	s := newServer(t, OS{ID: "ubuntu"})
	s.have(t, map[string]string{
		"cur/1.a.h,S=3:2,S": "one", ".Archive/cur/2.b.h,S=3:2,Sb": "two", "dovecot-uidlist": "now", "subscriptions": "V\t2\n\nArchive\n",
	})
	r := s.returned(t, true, map[string]string{
		"cur/1.a.h,S=3:2,":            "one",   // it was read since
		"cur/2.b.h,S=3:2,":            "two",   // it was moved since
		"new/3.c.h,S=5":               "three", // it is missing
		".Sent/cur/4.d.h,S=4:2,RSab":  "four",  // so is its folder
		".Sent.2024/cur/5.e.h,S=4:2,": "five", "dovecot-uidlist": "before", ".Sent/dovecot-keywords": "0 later\n",
		"subscriptions": "V\t2\n\nArchive\nSent\nGone\nSent\t2024\n",
	})
	if err := errors.Join(r.Remove(), r.Close()); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"box/Maildir/.Archive/cur/2.b.h,S=3:2,Sb=two", "box/Maildir/.Sent.2024/cur/5.e.h,S=4:2,=five", "box/Maildir/.Sent.2024/maildirfolder=",
		"box/Maildir/.Sent/cur/4.d.h,S=4:2,RS=four", "box/Maildir/.Sent/maildirfolder=", "box/Maildir/cur/1.a.h,S=3:2,S=one", "box/Maildir/dovecot-uidlist=now",
		"box/Maildir/new/3.c.h,S=5=three", "box/Maildir/subscriptions=V\t2||Archive|Sent|Sent\t2024|",
	}, "\n")
	if got := s.tree(t); got != want {
		t.Errorf("the mailbox has\n%s\nwant\n%s", got, want)
	}
	if got := s.run.take(); got != "doveadm mailbox status -u anna@example.com messages vsize INBOX\ndoveadm mailbox status -u anna@example.com messages vsize Sent\ndoveadm mailbox status -u anna@example.com messages vsize Sent/2024" {
		t.Errorf("ran\n%s", got)
	}
	if fi, err := os.Stat(s.path(box + "new/3.c.h,S=5")); err != nil || fi.ModTime().Unix() != 1700000000 {
		t.Errorf("the message does not say when it came: %v", err)
	}
	// Once more, there is nothing left to do.
	s.returned(t, true, nil)
	if got := s.tree(t); got != want {
		t.Errorf("the second time, the mailbox has\n%s", got)
	}
}

func TestReturnToAnEmptyMailbox(t *testing.T) {
	files := map[string]string{"cur/1.a.h,S=3:2,Sa": "one", "dovecot-uidlist": "before", ".Sent/cur/2.b.h:2,S": "two", "subscriptions": "V\t2\n\nSent\n"}
	want := "box/Maildir/.Sent/cur/2.b.h:2,S=two\nbox/Maildir/cur/1.a.h,S=3:2,Sa=one\nbox/Maildir/dovecot-uidlist=before\nbox/Maildir/subscriptions=V\t2||Sent|"
	for name, there := range map[string]map[string]string{"never used": nil, "made by Dovecot": {"dovecot-uidlist": "new", "subscriptions": "V\t2\n\n"}} {
		s := newServer(t, OS{ID: "ubuntu"})
		if err := os.MkdirAll(s.path(Folder("shop")), 0o700); err != nil {
			t.Fatal(err)
		}
		s.have(t, there)
		r := s.returned(t, true, files)
		if err := errors.Join(r.Remove(), r.Close()); err != nil {
			t.Fatal(err)
		}
		if got := s.tree(t); got != want {
			t.Errorf("%s: the mailbox has\n%s", name, got)
		}
		for _, part := range []string{"cur", "new", "tmp"} {
			if fi, err := os.Stat(s.path(box + part)); err != nil || !fi.IsDir() {
				t.Errorf("%s: there is no %s: %v", name, part, err)
			}
		}
	}
}

// An agent that was cut short after the mailbox had its place goes on.
func TestReturnGoesOn(t *testing.T) {
	s := newServer(t, OS{ID: "ubuntu"})
	s.have(t, map[string]string{"cur/1.a.h:2,": "one"})
	if err := sysfile.Write(s.path(Folder("shop")+"/.restore-r-0/before/new/9.z.h"), []byte("just now"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := s.returned(t, true, nil)
	if err := errors.Join(r.Remove(), r.Close()); err != nil {
		t.Fatal(err)
	}
	if got := s.tree(t); got != "box/Maildir/cur/1.a.h:2,=one\nbox/Maildir/new/9.z.h=just now" {
		t.Errorf("the mailbox has\n%s", got)
	}
}

// What the user of the project's mail puts in the way leads nowhere else.
func TestReturnStaysInTheProjectsMail(t *testing.T) {
	s := newServer(t, OS{ID: "ubuntu"})
	outside := s.path("/etc")
	s.have(t, map[string]string{"cur/1.a.h:2,": "one"})
	if err := errors.Join(os.MkdirAll(outside, 0o700), os.Symlink(outside, s.path(box+"new"))); err != nil {
		t.Fatal(err)
	}
	r, err := s.Return(Mailbox{Project: "shop", UID: 100000, ID: "box", Address: "anna@example.com"}, "r-0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if err := r.Take("new/2.b.h", time.Now(), strings.NewReader("two")); err != nil {
		t.Fatal(err)
	}
	if err := r.Take("../../../../etc/passwd", time.Now(), strings.NewReader("x")); err == nil {
		t.Error("a name leads out")
	}
	if err := r.Put(t.Context(), false); err == nil {
		t.Error("a link leads out")
	}
	if list, err := os.ReadDir(outside); err != nil || len(list) != 0 {
		t.Errorf("outside, there is %v, %v", list, err)
	}
	if _, err := s.Return(Mailbox{Project: "other", UID: 100001, ID: "box"}, "r-0"); err == nil || !strings.Contains(err.Error(), "no mail on this server") {
		t.Errorf("a project without mail: %v", err)
	}
}
