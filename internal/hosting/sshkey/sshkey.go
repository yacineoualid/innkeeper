// SPDX-License-Identifier: AGPL-3.0-only

// Package sshkey checks the SSH public keys that sign in as a project's
// user on its server (ADR-0024). Keys are kept as an authorized_keys file
// has them, without the options or comment that came with them: the agent
// writes its own.
package sshkey

import (
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

const (
	// MaxPerProject is how many keys a project may have.
	MaxPerProject = 20
	// MaxNameLength is the longest name, in characters.
	MaxNameLength = 64
	// MinRSABits is the smallest RSA key accepted.
	MinRSABits = 2048
	// maxInput bounds what Parse reads: an RSA key of 16384 bits takes
	// about 2.8 KB.
	maxInput = 16 << 10
)

// types are the accepted key types: Ed25519, ECDSA, FIDO security keys and
// RSA. Not DSA, nor certificates.
var types = map[string]string{
	ssh.KeyAlgoED25519:    "Ed25519",
	ssh.KeyAlgoECDSA256:   "ECDSA",
	ssh.KeyAlgoECDSA384:   "ECDSA",
	ssh.KeyAlgoECDSA521:   "ECDSA",
	ssh.KeyAlgoSKED25519:  "Security key (Ed25519)",
	ssh.KeyAlgoSKECDSA256: "Security key (ECDSA)",
	ssh.KeyAlgoRSA:        "RSA",
}

// Key is a checked public key.
type Key struct {
	// Type is the key's type, such as ssh-ed25519.
	Type string
	// Blob is the key, base64-encoded as in an authorized_keys file.
	Blob string
	// Fingerprint is its SHA-256 fingerprint, as ssh-keygen -l shows it.
	Fingerprint string
}

// Parse reads one public key, as an authorized_keys file or a .pub file
// has it. Options before the key and its comment are dropped.
func Parse(text string) (Key, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Key{}, errors.New("paste a public key, such as the contents of ~/.ssh/id_ed25519.pub")
	}
	if len(text) > maxInput {
		return Key{}, errors.New("this is too long for a public key")
	}
	if strings.HasPrefix(text, "-----BEGIN") {
		return Key{}, errors.New("this is a private key or a certificate: paste the public key instead, from the file that ends in .pub, and keep the private key secret")
	}
	pub, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil {
		return Key{}, errors.New("this is not an SSH public key")
	}
	if strings.TrimSpace(string(rest)) != "" {
		return Key{}, errors.New("paste one key at a time")
	}
	if _, ok := types[pub.Type()]; !ok {
		return Key{}, fmt.Errorf("keys of type %s are not accepted: use Ed25519, ECDSA, a security key, or RSA of at least %d bits", pub.Type(), MinRSABits)
	}
	if pub.Type() == ssh.KeyAlgoRSA {
		k, ok := pub.(ssh.CryptoPublicKey)
		if !ok {
			return Key{}, errors.New("this RSA key cannot be read")
		}
		r, ok := k.CryptoPublicKey().(*rsa.PublicKey)
		if !ok || r.N.BitLen() < MinRSABits {
			return Key{}, fmt.Errorf("this RSA key is too short: use at least %d bits, or an Ed25519 key", MinRSABits)
		}
	}
	return Key{
		Type:        pub.Type(),
		Blob:        base64.StdEncoding.EncodeToString(pub.Marshal()),
		Fingerprint: ssh.FingerprintSHA256(pub),
	}, nil
}

// TypeLabel names a key's type for people.
func TypeLabel(t string) string {
	if l, ok := types[t]; ok {
		return l
	}
	return t
}

// CheckName reports whether name can name a key: 1 to MaxNameLength
// characters, without control characters, as the agent writes it as the
// key's comment.
func CheckName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("enter a name for the key, such as the computer it is on")
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxNameLength {
		return fmt.Errorf("use at most %d characters", MaxNameLength)
	}
	for _, r := range name {
		if unicode.IsControl(r) || !unicode.IsPrint(r) && r != ' ' {
			return errors.New("use letters, digits, spaces and punctuation only")
		}
	}
	return nil
}

// CleanName trims a name's spaces.
func CleanName(name string) string { return strings.TrimSpace(name) }
