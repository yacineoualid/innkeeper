// SPDX-License-Identifier: AGPL-3.0-only

package podman

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestVolumeSizes(t *testing.T) {
	h := &Host{Root: t.TempDir()}
	if got, err := h.VolumeSizes(context.Background(), "alice", "shop", []string{"data"}); err != nil || len(got) != 0 {
		t.Errorf("without a storage: %v, %v", got, err)
	}
	dir := filepath.Join(h.Root, StoreDir, "alice", volumesDir)
	data := filepath.Join(dir, "shop_data", "_data")
	if err := os.MkdirAll(filepath.Join(data, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(h.Root, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("x"), 1<<20)
	for _, err := range []error{
		os.WriteFile(filepath.Join(data, "a"), big, 0o600),
		os.Link(filepath.Join(data, "a"), filepath.Join(data, "sub", "same")),
		os.WriteFile(filepath.Join(outside, "b"), big, 0o600),
		os.Symlink(outside, filepath.Join(data, "link")),
		os.Symlink(outside, filepath.Join(dir, "shop_linked")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := h.VolumeSizes(context.Background(), "alice", "shop", []string{"data", "none"})
	if err != nil || len(got) != 1 || got["data"] < 1<<20 || got["data"] > 1<<20+64<<10 {
		t.Errorf("sizes %v, %v", got, err)
	}
	// A link in a volume's place leads nowhere.
	if got, err := h.VolumeSizes(context.Background(), "alice", "shop", []string{"linked"}); got["linked"] >= 1<<20 {
		t.Errorf("a link was followed: %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.VolumeSizes(ctx, "alice", "shop", []string{"data"}); !errors.Is(err, context.Canceled) {
		t.Errorf("out of time: %v", err)
	}
}
