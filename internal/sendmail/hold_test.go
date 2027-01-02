// SPDX-License-Identifier: AGPL-3.0-only

package sendmail

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCopyOf(t *testing.T) {
	home := t.TempDir()
	copied, live := filepath.Join(home, "sites/shop-copy"), filepath.Join(home, "sites/shop")
	for _, dir := range []string{filepath.Join(copied, CopyFolder), filepath.Join(copied, "public/wp-admin"), filepath.Join(live, "public"), filepath.Join(live, CopyFolder)} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	mark := filepath.Join(copied, CopyFolder)
	if err := os.WriteFile(filepath.Join(mark, CopyAbout), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ variable, folder, want string }{
		{"", filepath.Join(copied, "public/wp-admin"), mark},
		{"", filepath.Join(copied, "public"), mark},
		{"", filepath.Join(live, "public"), ""}, // a folder of the name alone is no mark
		{"", home, ""},
		{"", "", ""},
		{"", "public", ""},
		{mark, home, mark},
		{mark, filepath.Join(live, "public"), mark},
		{filepath.Join(live, CopyFolder), home, ""},
		{copied, home, ""},
		{"/etc", home, ""},
	} {
		if got := CopyOf(tc.variable, tc.folder); got != tc.want {
			t.Errorf("%q in %q: %q, want %q", tc.variable, tc.folder, got, tc.want)
		}
	}
}

func TestHold(t *testing.T) {
	mark := filepath.Join(t.TempDir(), CopyFolder)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	m, err := Read(strings.NewReader("To: a@b.c\nBcc: x@y.z\nSubject: Hello\n\nBody\n"), Options{FromHeaders: true}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if err := Hold(mark, m, now); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(mark, CopyMail, "*.eml"))
	if len(files) != 1 || !strings.HasPrefix(filepath.Base(files[0]), "1798884000-") {
		t.Fatalf("%q", files)
	}
	b, err := os.ReadFile(files[0])
	if err != nil || !strings.HasPrefix(string(b), HeldFor+": a@b.c, x@y.z\r\n") || !strings.HasSuffix(string(b), "Subject: Hello\r\nFrom: <ada@localhost>\r\n\r\nBody\r\n") {
		t.Errorf("%q, %v", b, err)
	}
	// An address cannot add a line, and a long one is cut.
	if err := Hold(mark, Message{To: []string{"a@b.c\r\nX: y"}, Body: []byte(strings.Repeat("x", maxHeldSize+10))}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	files, _ = filepath.Glob(filepath.Join(mark, CopyMail, "*.eml"))
	if b, err := os.ReadFile(files[1]); err != nil || !strings.HasPrefix(string(b), HeldFor+": a@b.cX: y\r\nxxx") || len(b) > maxHeldSize+200 {
		t.Errorf("%d bytes, %v", len(b), err)
	}
	for n := range maxHeld + 5 {
		if err := Hold(mark, m, now.Add(time.Duration(n+100)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := filepath.Glob(filepath.Join(mark, CopyMail, "*"))
	if len(all) != maxHeld {
		t.Errorf("%d are kept", len(all))
	}
}
