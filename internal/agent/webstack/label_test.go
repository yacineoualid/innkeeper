// SPDX-License-Identifier: AGPL-3.0-only

package webstack

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLabelPrepared(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can label files")
	}
	root := t.TempDir()
	outside := filepath.Join(root, "outside")
	if err := errors.Join(os.MkdirAll(filepath.Join(root, "new/wp-content/plugins"), 0o700), os.MkdirAll(outside, 0o700),
		os.WriteFile(filepath.Join(root, "new/index.php"), nil, 0o000), os.WriteFile(filepath.Join(outside, "secret"), nil, 0o600),
		os.Symlink(outside, filepath.Join(root, "new/wp-content/link")), os.Symlink("outside", filepath.Join(root, "out"))); err != nil {
		t.Fatal(err)
	}
	dir, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(dir) }()
	label := func(name string) string {
		b := make([]byte, 100)
		n, err := unix.Lgetxattr(filepath.Join(root, name), "security.selinux", b)
		if errors.Is(err, unix.ENODATA) {
			return ""
		}
		if err != nil {
			t.Skip("this file system has no labels: ", err)
		}
		return string(b[:n])
	}
	before := label("outside")
	if err := (&Stack{Root: root, OS: noble}).LabelPrepared(dir, "new"); err != nil || label("new") != label("outside") {
		t.Errorf("without SELinux: %v, %q", err, label("new"))
	}
	if err := labelTree(dir, "new", siteType, 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	for _, name := range []string{"new", "new/index.php", "new/wp-content/plugins", "new/wp-content/link"} {
		if got := label(name); got != "system_u:object_r:httpd_user_content_t:s0\x00" {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A link gets a label itself, and nothing behind it.
	if err := labelTree(dir, "out", siteType, 0); err != nil {
		t.Error(err)
	}
	if label("outside") != before || label("outside/secret") != before {
		t.Errorf("it followed a link: %q, %q", label("outside"), label("outside/secret"))
	}
	if err := labelTree(dir, "gone", siteType, 0); err != nil {
		t.Errorf("one that is not there: %v", err)
	}
}
