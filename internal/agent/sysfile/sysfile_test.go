// SPDX-License-Identifier: AGPL-3.0-only

package sysfile

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestModes(t *testing.T) {
	old := syscall.Umask(0o077) // the agent's
	defer syscall.Umask(old)
	root := t.TempDir()
	own := filepath.Join(root, "own")
	if err := os.Mkdir(own, 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(own, "a/b/file.conf")
	for _, body := range []string{"one", "two"} {
		if err := Write(f, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(f); err != nil || string(b) != body { //nolint:gosec // a test path
			t.Errorf("%q, %v", b, err)
		}
	}
	for p, want := range map[string]os.FileMode{own: 0o700, own + "/a": 0o755, own + "/a/b": 0o755, f: 0o640} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want %v", p, fi.Mode(), err, want)
		}
	}
	if err := MkdirAll(f); err == nil {
		t.Error("made a folder where a file is")
	}
	if left, _ := filepath.Glob(own + "/a/b/*"); len(left) != 1 {
		t.Errorf("left %v", left)
	}
}
