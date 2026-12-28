// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type foreignFile struct {
	name, body, link string
	typ              byte
	mode             int64
}

func foreignTar(t *testing.T, files ...foreignFile) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Typeflag: f.typ, Linkname: f.link, Mode: f.mode, Size: int64(len(f.body)), ModTime: time.Unix(1600000000, 0)}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUnpackForeign(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	dir := t.TempDir()
	// Whoever is not root cannot empty a folder that is closed.
	closed := filepath.Join(dir, "closed")
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	outside := filepath.Join(t.TempDir(), "outside")
	b := foreignTar(t,
		foreignFile{name: "public_html/", typ: tar.TypeDir, mode: 0o750},
		foreignFile{name: "public_html/a.php", body: "first"},
		foreignFile{name: "public_html/a.php", body: "second", mode: 0o600},
		foreignFile{name: "no/folder/for/it.txt", body: "x"},
		foreignFile{name: "closed/", typ: tar.TypeDir, mode: 0o500},
		foreignFile{name: "closed/in.txt", body: "x"},
		foreignFile{name: "closed/", typ: tar.TypeDir, mode: 0o500},
		foreignFile{name: "again.php", typ: tar.TypeLink, link: "public_html/a.php"},
		foreignFile{name: "gone.php", typ: tar.TypeLink, link: "mail/x"},
		foreignFile{name: "away", typ: tar.TypeSymlink, link: outside},
		foreignFile{name: "away", typ: tar.TypeSymlink, link: "/etc"},
		foreignFile{name: strings.Repeat("x", 300), body: "too long a name"},
		foreignFile{name: "public_html", body: "a file in the place of a folder"},
		foreignFile{name: "pipe", typ: tar.TypeFifo},
	)
	u, err := UnpackForeign(bytes.NewReader(b), dir)
	if err != nil {
		t.Fatal(err)
	}
	if u.Files != 5 || u.Folders != 3 || u.Links != 2 || u.Bytes != 13 || u.Failed != 3 || len(u.Errors) != 3 {
		t.Errorf("%+v", u)
	}
	for name, want := range map[string]string{"public_html/a.php": "second", "again.php": "second", "no/folder/for/it.txt": "x", "closed/in.txt": "x"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	for name, mode := range map[string]os.FileMode{"public_html": 0o750, "public_html/a.php": 0o600, "no/folder": 0o755, "closed": 0o500} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v, %v", name, fi, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(dir, "closed")); err != nil || !fi.ModTime().Equal(time.Unix(1600000000, 0)) {
		t.Errorf("a folder's time: %v, %v", fi, err)
	}
	if to, err := os.Readlink(filepath.Join(dir, "away")); err != nil || to != "/etc" {
		t.Errorf("the link leads to %q, %v", to, err)
	}
	if u.Errors[0].Name != "gone.php" || !strings.Contains(u.Errors[0].Why, "did not come along") || !strings.Contains(u.Errors[1].Why, "name too long") {
		t.Errorf("errors %+v", u.Errors)
	}

	// Out of the folder, or damaged: that ends it.
	for name, bad := range map[string][]byte{
		"up": foreignTar(t, foreignFile{name: "../x", body: "x"}), "a link up": foreignTar(t, foreignFile{name: "x", typ: tar.TypeLink, link: "../../etc/passwd"}),
		"cut": b[:700], "no archive": []byte(strings.Repeat("x", 2000)),
	} {
		if _, err := UnpackForeign(bytes.NewReader(bad), t.TempDir()); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	// Through a link in the folder, it does not get out.
	dir = t.TempDir()
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if u, err := UnpackForeign(bytes.NewReader(foreignTar(t, foreignFile{name: "out/outside", body: "x"})), dir); err != nil || u.Failed != 1 {
		t.Errorf("%+v, %v", u, err)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Error("a file was written out of the folder")
	}
}

func TestUnpackForeignCommand(t *testing.T) {
	var out bytes.Buffer
	dir := t.TempDir()
	if err := unpackForeign(bytes.NewReader(foreignTar(t, foreignFile{name: "a", body: "abc"})), &out, dir); err != nil {
		t.Fatal(err)
	}
	var u Unpacked
	if err := json.Unmarshal(out.Bytes(), &u); err != nil || u.Files != 1 || u.Bytes != 3 {
		t.Errorf("%s, %v", out.String(), err)
	}
	if c := UnpackForeignCommand("/home/a"); c[len(c)-2] != foreignFlag {
		t.Errorf("%q", c)
	}
}
