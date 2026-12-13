// SPDX-License-Identifier: AGPL-3.0-only

// Package secrets seals secrets for storage with envelope encryption
// (ADR-0007, ADR-0012). Each secret gets its own random data key
// (AES-256-GCM), and the data key is sealed by the key-encryption key (KEK),
// which lives in a root-only file outside the database.
//
// A sealed secret names its KEK by a short ID, so opening it with another KEK
// fails with ErrWrongKey instead of returning garbage.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// KeySize is the size of the key-encryption key and of data keys, in bytes.
const KeySize = 32

const (
	formatVersion = 1
	idSize        = 8
	nonceSize     = 12
	tagSize       = 16
	headerSize    = 1 + idSize
	wrappedSize   = nonceSize + KeySize + tagSize
)

// ErrWrongKey means a secret was sealed with another key-encryption key.
var ErrWrongKey = errors.New("this secret was sealed with another key-encryption key")

// ErrCorrupt means a sealed secret is damaged or was changed.
var ErrCorrupt = errors.New("sealed secret is damaged")

// Keyring seals and opens secrets with one key-encryption key.
type Keyring struct {
	kek cipher.AEAD
	id  [idSize]byte
}

// NewKeyring returns a keyring for kek, which must be KeySize bytes.
func NewKeyring(kek []byte) (*Keyring, error) {
	if len(kek) != KeySize {
		return nil, fmt.Errorf("the key-encryption key must be %d bytes, not %d", KeySize, len(kek))
	}
	aead, err := newAEAD(kek)
	if err != nil {
		return nil, err
	}
	k := &Keyring{kek: aead}
	sum := sha256.Sum256(append([]byte("innkeeper kek id\x00"), kek...))
	copy(k.id[:], sum[:idSize])
	return k, nil
}

// LoadOrCreate reads the key-encryption key from path, or creates it there
// with mode 0600 if the file does not exist. created reports which.
//
// A key file that others can read is refused: the key opens every secret.
func LoadOrCreate(path string) (k *Keyring, created bool, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path is the admin's configuration
	switch {
	case errors.Is(err, fs.ErrNotExist):
		b, err = create(path)
		if err != nil {
			return nil, false, err
		}
		created = true
	case err != nil:
		return nil, false, fmt.Errorf("read the key-encryption key: %w", err)
	default:
		if err := checkPrivate(path); err != nil {
			return nil, false, err
		}
	}
	k, err = NewKeyring(b)
	if err != nil {
		return nil, false, fmt.Errorf("key-encryption key %s: %w", path, err)
	}
	return k, created, nil
}

// Load reads the key-encryption key from path, which must exist. Commands
// other than the control plane use it, so that they never create a key.
func Load(path string) (*Keyring, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path is the admin's configuration
	if err != nil {
		return nil, fmt.Errorf("read the key-encryption key: %w", err)
	}
	if err := checkPrivate(path); err != nil {
		return nil, err
	}
	k, err := NewKeyring(b)
	if err != nil {
		return nil, fmt.Errorf("key-encryption key %s: %w", path, err)
	}
	return k, nil
}

func checkPrivate(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("read the key-encryption key: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("the key-encryption key %s can be read by other users; run chmod 600 on it", path)
	}
	return nil
}

func create(path string) ([]byte, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the key-encryption key: %w", err)
	}
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	// O_EXCL: if another process created it meanwhile, use theirs.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // see above
	if errors.Is(err, fs.ErrExist) {
		return os.ReadFile(path) //nolint:gosec // see above
	}
	if err != nil {
		return nil, fmt.Errorf("create the key-encryption key: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write the key-encryption key: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write the key-encryption key: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("write the key-encryption key: %w", err)
	}
	return key, nil
}

// Seal encrypts plaintext. aad is bound to the result: Open needs the same
// aad, so a sealed value cannot be moved to another purpose.
func (k *Keyring) Seal(plaintext, aad []byte) ([]byte, error) {
	dataKey := make([]byte, KeySize)
	if _, err := rand.Read(dataKey); err != nil {
		return nil, err
	}
	data, err := newAEAD(dataKey)
	if err != nil {
		return nil, err
	}

	out := make([]byte, 0, headerSize+wrappedSize+nonceSize+len(plaintext)+tagSize)
	out = append(out, formatVersion)
	out = append(out, k.id[:]...)
	header := out[:headerSize:headerSize]

	wrapNonce := make([]byte, nonceSize)
	if _, err := rand.Read(wrapNonce); err != nil {
		return nil, err
	}
	out = append(out, wrapNonce...)
	out = k.kek.Seal(out, wrapNonce, dataKey, header)

	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out = append(out, nonce...)
	return data.Seal(out, nonce, plaintext, withAAD(header, aad)), nil
}

// Open decrypts a value made by Seal with the same aad.
func (k *Keyring) Open(sealed, aad []byte) ([]byte, error) {
	if len(sealed) < headerSize+wrappedSize+nonceSize+tagSize || sealed[0] != formatVersion {
		return nil, ErrCorrupt
	}
	header := sealed[:headerSize]
	if [idSize]byte(header[1:]) != k.id {
		return nil, ErrWrongKey
	}
	rest := sealed[headerSize:]
	dataKey, err := k.kek.Open(nil, rest[:nonceSize], rest[nonceSize:wrappedSize], header)
	if err != nil {
		return nil, ErrCorrupt
	}
	data, err := newAEAD(dataKey)
	if err != nil {
		return nil, err
	}
	rest = rest[wrappedSize:]
	plaintext, err := data.Open(nil, rest[:nonceSize], rest[nonceSize:], withAAD(header, aad))
	if err != nil {
		return nil, ErrCorrupt
	}
	return plaintext, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func withAAD(header, aad []byte) []byte {
	return append(append(make([]byte, 0, len(header)+len(aad)), header...), aad...)
}
