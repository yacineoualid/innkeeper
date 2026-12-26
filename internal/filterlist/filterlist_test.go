// SPDX-License-Identifier: AGPL-3.0-only

package filterlist

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestRead: nothing in the file is taken for granted.
func TestRead(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC)
	if got, err := Read(filepath.Join(dir, "none"), "s", now); got != nil || err != nil {
		t.Errorf("without a folder: %v, %v", got, err)
	}
	if got, err := Read(dir, "s", now); got != nil || err != nil {
		t.Errorf("without a file: %v, %v", got, err)
	}
	put := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, "s.json"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const good = `{"at":"2026-12-25T05:00:00Z","from":"198.51.100.7","method":"GET","path":"/","times":2,"found":[{"rule":1,"where":"field a"}]}`
	put(`[` + good + `,
		{"at":"2026-12-01T05:00:00Z","from":"198.51.100.7","times":1,"found":[{}]},
		{"at":"2027-12-01T05:00:00Z","from":"198.51.100.7","times":1,"found":[{}]},
		{"at":"2026-12-25T05:00:00Z","from":"<script>","times":1,"found":[{}]},
		{"at":"2026-12-25T05:00:00Z","from":"198.51.100.7","times":1}]`)
	if got, err := Read(dir, "s", now); err != nil || len(got) != 1 || got[0].Times != 2 {
		t.Errorf("%+v, %v", got, err)
	}
	put("no list")
	if _, err := Read(dir, "s", now); err == nil {
		t.Error("what is no list was read")
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "l.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir, "l", now); err == nil {
		t.Error("a link was followed")
	}
	if _, err := Read(dir, "../x", now); err == nil {
		t.Error("a file outside was read")
	}
}
