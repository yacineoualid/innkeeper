// SPDX-License-Identifier: AGPL-3.0-only

package dbtools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/agent/pinned"
)

var bg = context.Background()

type entry struct {
	name, body string
	typ        byte
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: e.typ}
		switch e.typ {
		case tar.TypeDir:
			h.Mode, h.Size = 0o755, 0
		case tar.TypeSymlink:
			h.Linkname, h.Size = "/etc/shadow", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// fakeFetch serves bodies by URL and counts the fetches.
type fakeFetch struct {
	bodies map[string][]byte
	n      int
}

func (f *fakeFetch) fetch(_ context.Context, url string) (io.ReadCloser, error) {
	f.n++
	b, ok := f.bodies[url]
	if !ok {
		return nil, errors.New("404 " + url)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func read(t *testing.T, root, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, p))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func newInstaller(t *testing.T, root string, f *fakeFetch, pma []byte, adm string) *Installer {
	t.Helper()
	f.bodies["https://pma.test/pma.tar.gz"] = pma
	f.bodies["https://adminer.test/adminer.php"] = []byte(adm)
	return &Installer{
		Root: root, Fetch: f.fetch, Owner: func() (int, int, bool) { return os.Getuid(), os.Getgid(), true },
		pma: pinned.Release{Version: "9.9.9", URL: "https://pma.test/pma.tar.gz", Sum: sum(pma)},
		adm: pinned.Release{Version: "9.9.9", URL: "https://adminer.test/adminer.php", Sum: sum([]byte(adm))},
	}
}

func TestEnsure(t *testing.T) {
	root := t.TempDir()
	pma := tarball(t,
		entry{"phpMyAdmin-9.9.9-english/", "", tar.TypeDir},
		entry{"phpMyAdmin-9.9.9-english/index.php", "<?php // phpMyAdmin", tar.TypeReg},
		entry{"phpMyAdmin-9.9.9-english/libraries/common.inc.php", "<?php", tar.TypeReg},
		entry{"phpMyAdmin-9.9.9-english/setup/index.php", "<?php // writes the configuration", tar.TypeReg},
	)
	f := &fakeFetch{bodies: map[string][]byte{}}
	i := newInstaller(t, root, f, pma, "<?php // Adminer")
	if err := i.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		"usr/share/innkeeper/dbtools/phpmyadmin/index.php", "usr/share/innkeeper/dbtools/phpmyadmin/libraries/common.inc.php",
		"usr/share/innkeeper/dbtools/phpmyadmin/signon.php", "usr/share/innkeeper/dbtools/phpmyadmin/innkeeper-signon.js",
		"usr/share/innkeeper/dbtools/adminer/adminer.php", "usr/share/innkeeper/dbtools/adminer/index.php",
		"usr/share/innkeeper/dbtools/adminer/innkeeper.php", "usr/share/innkeeper/dbtools/adminer/signon.php",
		"usr/share/innkeeper/dbtools/ticket.php", "usr/share/innkeeper/dbtools/root/index.html",
	} {
		fi, err := os.Stat(filepath.Join(root, p))
		if err != nil {
			t.Errorf("missing %s", p)
			continue
		}
		// The tools run as a user of their own, which must read them.
		if fi.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode %v", p, fi.Mode())
		}
		for d := filepath.Dir(p); d != "."; d = filepath.Dir(d) {
			if fi, err := os.Stat(filepath.Join(root, d)); err != nil || fi.Mode().Perm() != 0o755 {
				t.Errorf("%s: %v %v", d, fi, err)
			}
		}
	}
	// No setup pages: they could rewrite the configuration.
	if _, err := os.Stat(filepath.Join(root, "usr/share/innkeeper/dbtools/phpmyadmin/setup")); err == nil {
		t.Error("phpMyAdmin's setup pages were unpacked")
	}
	conf := read(t, root, "usr/share/innkeeper/dbtools/phpmyadmin/config.inc.php")
	m := regexp.MustCompile(`sodium_hex2bin\('([0-9a-f]{64})'\)`).FindStringSubmatch(conf)
	if m == nil || !strings.Contains(conf, "'auth_type'] = 'signon'") || !strings.Contains(conf, "$cfg['AllowArbitraryServer'] = false;") {
		t.Fatalf("config:\n%s", conf)
	}
	if fi, _ := os.Stat(filepath.Join(root, "usr/share/innkeeper/dbtools/phpmyadmin/config.inc.php")); fi.Mode().Perm() != 0o640 {
		t.Errorf("config mode %v", fi.Mode())
	}
	// Root's folders hold the tools' user's, which it cannot replace.
	for d, mode := range map[string]os.FileMode{
		"var/lib/innkeeper/dbtools": 0o711, "var/lib/innkeeper/dbtools/sessions": 0o700,
		"var/lib/innkeeper/dbtools/tmp": 0o700, "run/innkeeper/dbtools": 0o711,
		"run/innkeeper/dbtools/tickets": 0o700,
		"var/lib/innkeeper":             0o755, "run/innkeeper": 0o755,
	} {
		if fi, err := os.Stat(filepath.Join(root, d)); err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", d, fi, err)
		}
	}
	if fi, _ := os.Stat(filepath.Join(root, "var/lib/innkeeper/dbtools/phpmyadmin-secret")); fi.Mode().Perm() != 0o600 {
		t.Errorf("secret mode %v", fi.Mode())
	}
	if f.n != 2 {
		t.Errorf("%d downloads", f.n)
	}

	// Another process finds the releases in place, and keeps the secret.
	j := newInstaller(t, root, f, pma, "<?php // Adminer")
	if err := j.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	if f.n != 2 {
		t.Errorf("downloaded again: %d", f.n)
	}
	if !strings.Contains(read(t, root, "usr/share/innkeeper/dbtools/phpmyadmin/config.inc.php"), m[1]) {
		t.Error("the secret changed")
	}

	// A new release replaces the old one whole.
	pma2 := tarball(t, entry{"phpMyAdmin-10/", "", tar.TypeDir}, entry{"phpMyAdmin-10/index.php", "<?php // 10", tar.TypeReg})
	k := newInstaller(t, root, f, pma2, "<?php // Adminer")
	if err := k.Ensure(bg); err != nil {
		t.Fatal(err)
	}
	if read(t, root, "usr/share/innkeeper/dbtools/phpmyadmin/index.php") != "<?php // 10" {
		t.Error("the new release is not in place")
	}
	if _, err := os.Stat(filepath.Join(root, "usr/share/innkeeper/dbtools/phpmyadmin/libraries")); err == nil {
		t.Error("the old release's files stayed")
	}
}

func TestEnsureRefuses(t *testing.T) {
	good := tarball(t, entry{"pma/", "", tar.TypeDir}, entry{"pma/index.php", "<?php", tar.TypeReg})
	for _, tc := range []struct {
		name string
		pma  []byte
		mod  func(*Installer)
	}{
		{"a wrong sum", good, func(i *Installer) { i.pma.Sum = strings.Repeat("0", 64) }},
		{"a link", tarball(t, entry{"pma/", "", tar.TypeDir}, entry{"pma/shadow", "", tar.TypeSymlink}), nil},
		{"a path outside", tarball(t, entry{"pma/", "", tar.TypeDir}, entry{"pma/../../etc/cron.d/x", "x", tar.TypeReg}), nil},
		{"no tools' user", good, func(i *Installer) { i.Owner = func() (int, int, bool) { return 0, 0, false } }},
		{"a failed download", good, func(i *Installer) { i.pma.URL = "https://pma.test/missing" }},
	} {
		root := t.TempDir()
		i := newInstaller(t, root, &fakeFetch{bodies: map[string][]byte{}}, tc.pma, "<?php")
		if tc.mod != nil {
			tc.mod(i)
		}
		if err := i.Ensure(bg); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
		if _, err := os.Stat(filepath.Join(root, "usr/share/innkeeper/dbtools/phpmyadmin/index.php")); err == nil {
			t.Errorf("%s: something was installed", tc.name)
		}
		if _, err := os.Stat(filepath.Join(root, "etc/cron.d/x")); err == nil {
			t.Errorf("%s: a file was written outside", tc.name)
		}
	}
}

// A link in place of a folder the tools write to is refused, and what it
// points at is left as it was.
func TestMakeDirsFollowsNoLink(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	if err := os.Chmod(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "var/lib/innkeeper/dbtools"), 0o711); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "var/lib/innkeeper/dbtools/sessions")); err != nil {
		t.Fatal(err)
	}
	if err := MakeDirs(root, 12345, 12345); err == nil {
		t.Error("no error for a link")
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o755 {
		t.Errorf("the link's target changed: %v", fi.Mode())
	}
}

func TestPinnedReleases(t *testing.T) {
	hexRE := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, r := range []pinned.Release{pinnedPhpMyAdmin, pinnedAdminer} {
		if !hexRE.MatchString(r.Sum) || !strings.HasPrefix(r.URL, "https://") || !strings.Contains(r.URL, r.Version) {
			t.Errorf("release %+v", r)
		}
	}
}

// TestDownloadPinned downloads the pinned releases and checks their sums,
// when INNKEEPER_TEST_DOWNLOAD is set.
func TestDownloadPinned(t *testing.T) {
	if os.Getenv("INNKEEPER_TEST_DOWNLOAD") == "" {
		t.Skip("INNKEEPER_TEST_DOWNLOAD is not set")
	}
	for _, r := range []pinned.Release{pinnedPhpMyAdmin, pinnedAdminer} {
		if _, err := (pinned.Files{}).Download(bg, r); err != nil {
			t.Error(err)
		}
	}
}
