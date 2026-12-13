// SPDX-License-Identifier: AGPL-3.0-only

package secrets_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yacineoualid/innkeeper/internal/secrets"
)

func keyring(t *testing.T, fill byte) *secrets.Keyring {
	t.Helper()
	k, err := secrets.NewKeyring(bytes.Repeat([]byte{fill}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealAndOpen(t *testing.T) {
	k := keyring(t, 1)
	secret := []byte("the CA's private key")
	sealed, err := k.Seal(secret, []byte("ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("the sealed value holds the plaintext")
	}
	again, _ := k.Seal(secret, []byte("ca.key"))
	if bytes.Equal(sealed, again) {
		t.Error("sealing twice gave the same bytes")
	}
	got, err := k.Open(sealed, []byte("ca.key"))
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("Open = %q, %v", got, err)
	}

	if _, err := k.Open(sealed, []byte("other.key")); !errors.Is(err, secrets.ErrCorrupt) {
		t.Errorf("open with other aad: %v, want ErrCorrupt", err)
	}
	if _, err := keyring(t, 2).Open(sealed, []byte("ca.key")); !errors.Is(err, secrets.ErrWrongKey) {
		t.Errorf("open with another key: %v, want ErrWrongKey", err)
	}
	for i := range sealed {
		changed := bytes.Clone(sealed)
		changed[i] ^= 0x01
		if _, err := k.Open(changed, []byte("ca.key")); err == nil {
			t.Fatalf("a change at byte %d was not detected", i)
		}
	}
	if _, err := k.Open(sealed[:20], nil); !errors.Is(err, secrets.ErrCorrupt) {
		t.Errorf("open a short value: %v, want ErrCorrupt", err)
	}
}

func TestNewKeyringChecksTheSize(t *testing.T) {
	if _, err := secrets.NewKeyring(make([]byte, 16)); err == nil {
		t.Error("a 16-byte key was accepted")
	}
}

func TestLoadOrCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core", "kek")
	k1, created, err := secrets.LoadOrCreate(path)
	if err != nil || !created {
		t.Fatalf("first load: created %v, %v", created, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 || info.Size() != secrets.KeySize {
		t.Fatalf("key file: %v, %v", info, err)
	}
	sealed, _ := k1.Seal([]byte("x"), nil)

	k2, created, err := secrets.LoadOrCreate(path)
	if err != nil || created {
		t.Fatalf("second load: created %v, %v", created, err)
	}
	if got, err := k2.Open(sealed, nil); err != nil || string(got) != "x" {
		t.Errorf("the reloaded key cannot open: %q, %v", got, err)
	}

	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, _, err := secrets.LoadOrCreate(path); err == nil {
		t.Error("a group-readable key file was accepted")
	}

	short := filepath.Join(t.TempDir(), "kek")
	if err := os.WriteFile(short, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := secrets.LoadOrCreate(short); err == nil {
		t.Error("a short key file was accepted")
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kek")
	if _, err := secrets.Load(path); err == nil {
		t.Fatal("Load accepted a missing key file")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load created a key file: %v", err)
	}
	k1, _, err := secrets.LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, _ := k1.Seal([]byte("x"), nil)
	k2, err := secrets.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, err := k2.Open(sealed, nil); err != nil || string(got) != "x" {
		t.Errorf("the loaded key cannot open: %q, %v", got, err)
	}
	if err := os.Chmod(path, 0o604); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Load(path); err == nil {
		t.Error("a world-readable key file was accepted")
	}
}
