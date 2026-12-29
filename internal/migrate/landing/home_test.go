// SPDX-License-Identifier: AGPL-3.0-only

package landing

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

type entry struct {
	name, body, link string
	typ              byte
	mode             int64
}

func land(t *testing.T, h *Home, entries ...entry) map[string]*tar.Header {
	t.Helper()
	var buf bytes.Buffer
	h.Out = tar.NewWriter(&buf)
	for _, e := range entries {
		in := &tar.Header{Name: "ignored", Typeflag: e.typ, Linkname: e.link, Mode: e.mode, Size: int64(len(e.body)), ModTime: time.Unix(1700000000, 5)}
		if in.Typeflag == 0 {
			in.Typeflag = tar.TypeReg
		}
		if err := h.Entry(e.name, in, strings.NewReader(e.body)); err != nil {
			t.Fatalf("%s: %v", e.name, err)
		}
	}
	if err := h.Out.Close(); err != nil {
		t.Fatal(err)
	}
	out := map[string]*tar.Header{}
	for r := tar.NewReader(&buf); ; {
		in, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		in.Uname = string(b) // for the test
		out[in.Name] = in
	}
}

func TestHome(t *testing.T) {
	var settings []string
	h := &Home{Old: "/home2/anna", New: "/home/anna", Settings: func(name string, content []byte) []byte {
		settings = append(settings, name)
		return content
	}}
	got := land(t, h,
		entry{name: "public_html", typ: tar.TypeDir, mode: 0o40750},
		entry{name: "public_html/index.php", body: "<?php", mode: 0o6755},
		entry{name: "public_html/photo.jpg", body: "x", mode: 0o1644},
		entry{name: "public_html/admin/.htaccess", body: "AuthUserFile \"/home2/anna/.htpasswds/public_html/admin/passwd\"\n# /home2/annabel /mnt/home2/anna\n"},
		entry{name: "www", typ: tar.TypeSymlink, link: "public_html"},
		entry{name: "current", typ: tar.TypeSymlink, link: "/home2/anna/releases/7"},
		entry{name: "passwd", typ: tar.TypeSymlink, link: "/etc/passwd"},
		entry{name: "copy", typ: tar.TypeLink, link: "public_html/index.php"},
		entry{name: "caf\xe9.txt", body: "latin"}, entry{name: strings.Repeat("d/", 120) + "deep", body: "deep"},
		entry{name: "mail", typ: tar.TypeDir}, entry{name: "mail/cur/1", body: "x"}, entry{name: "etc/example.com/shadow", body: "x"},
		entry{name: "logs", typ: tar.TypeDir}, entry{name: "logs/a.gz", body: "x"}, entry{name: ".cpanel/x/y", body: "x"},
		entry{name: ".innkeeper/wordpress/a", body: "x"}, entry{name: ".innkeeper-restore-1", typ: tar.TypeDir}, entry{name: ".php/sessions/a", body: "x"},
		entry{name: ".ssh", typ: tar.TypeDir}, entry{name: ".ssh/id_ed25519", body: "x"}, entry{name: ".ssh/authorized_keys", body: "x"},
		entry{name: "pipe", typ: tar.TypeFifo}, entry{name: "public_html/null", typ: tar.TypeChar}, entry{name: "odd", typ: 'Z'},
		entry{name: "mailbox.php", body: "x"},
	)
	want := []string{
		"public_html/", "public_html/index.php", "public_html/photo.jpg", "public_html/admin/.htaccess", "www", "current", "passwd", "copy", "caf\xe9.txt",
		strings.Repeat("d/", 120) + "deep", ".ssh/", ".ssh/id_ed25519", "mailbox.php",
	}
	slices.Sort(want)
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, want) {
		t.Errorf("what comes along: %q", names)
	}
	if i := got["public_html/index.php"]; i.Mode != 0o755 || i.Uid != 0 || i.Gid != 1 || i.Uname != "<?php" || !i.ModTime.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("index.php: %+v", i)
	}
	if a := got["public_html/admin/.htaccess"].Uname; a != "AuthUserFile \"/home/anna/.htpasswds/public_html/admin/passwd\"\n# /home2/annabel /mnt/home2/anna\n" || h.Rewritten != 1 {
		t.Errorf(".htaccess has %q", a)
	}
	for name, to := range map[string]string{"www": "public_html", "current": "/home/anna/releases/7", "passwd": "/etc/passwd", "copy": "public_html/index.php"} {
		if got[name].Linkname != to {
			t.Errorf("%s leads to %s", name, got[name].Linkname)
		}
	}
	if !slices.Equal(settings, []string{"public_html/index.php", "mailbox.php"}) {
		t.Errorf("settings may be in %q", settings)
	}
	left := map[string]Left{}
	for _, l := range h.Left() {
		left[l.Reason] = l
	}
	for reason, names := range map[string][]string{
		ReasonMail: {"mail", "etc"}, ReasonPanel: {"logs", ".cpanel"}, ReasonOurs: {".innkeeper", ".innkeeper-restore-1", ".php"},
		ReasonKeys: {".ssh/authorized_keys"}, ReasonDevice: {"pipe", "public_html/null"}, ReasonSocket: {"odd"},
	} {
		if l := left[reason]; !slices.Equal(l.Examples, names) || l.Count != uint64(len(names)) {
			t.Errorf("%s %+v", reason, l)
		}
	}
}

// TestHomeStays changes nothing if the home has the place that it had.
func TestHomeStays(t *testing.T) {
	h := &Home{Old: "/home/anna", New: "/home/anna"}
	got := land(t, h, entry{name: ".htaccess", body: "x /home/anna/y"}, entry{name: "a", typ: tar.TypeSymlink, link: "/home/anna/b"}, entry{name: "c.php", body: "x"})
	if got[".htaccess"].Uname != "x /home/anna/y" || got["a"].Linkname != "/home/anna/b" || h.Rewritten != 0 || len(h.Left()) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestHomeShort(t *testing.T) {
	for _, name := range []string{"a.jpg", ".htaccess"} {
		h := &Home{Out: tar.NewWriter(io.Discard), Old: "/home/a", New: "/home/b"}
		if err := h.Entry(name, &tar.Header{Typeflag: tar.TypeReg, Size: 10}, strings.NewReader("short")); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRepath(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "/home/a": "/home/bob", "/home/a/x /home/a:/home/a": "/home/bob/x /home/bob:/home/bob", "/home/ab /home/a.b /home/a-b": "/home/ab /home/a.b /home/a-b",
		"//home/a": "//home/a", "x/home/a": "x/home/a", "\"/home/a\"": "\"/home/bob\"", "/home/a/home/a": "/home/bob/home/a",
	} {
		if got := string(Repath([]byte(in), "/home/a", "/home/bob")); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
	if got := string(Repath([]byte("/home/a"), "", "/x")); got != "/home/a" {
		t.Error(got)
	}
}
