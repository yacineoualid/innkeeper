// SPDX-License-Identifier: AGPL-3.0-only

package programs

import (
	"crypto/rand"
	"crypto/sha256"
	"hash/crc32"
	"math/big"
	"strings"
)

// A key is ikp_, 43 letters and digits of chance, and six that are a check sum of all before them. So
// a program that looks for lost keys finds it, and knows that it is one without asking us.
const (
	keyPrefix = "ikp_"
	keyChance = 43
	keySum    = 6
	digits    = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// inDigits writes a number in letters and digits, with as many as asked for.
func inDigits(n *big.Int, length int) string {
	out := []byte(strings.Repeat("0", length))
	base, rest := big.NewInt(int64(len(digits))), new(big.Int)
	n = new(big.Int).Set(n)
	for i := length - 1; i >= 0 && n.Sign() > 0; i-- {
		n.DivMod(n, base, rest)
		out[i] = digits[rest.Int64()]
	}
	return string(out)
}

func sumOf(s string) string {
	return inDigits(big.NewInt(int64(crc32.ChecksumIEEE([]byte(s)))), keySum)
}

// newKey returns a key and what is kept of it.
func newKey() (key string, hash []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails; panics if the system has no randomness
	key = keyPrefix + inDigits(new(big.Int).SetBytes(b), keyChance)
	key += sumOf(key)
	sum := sha256.Sum256([]byte(key))
	return key, sum[:]
}

// hashOf returns what is kept of a key, or false if it cannot be one.
func hashOf(key string) ([]byte, bool) {
	if len(key) != len(keyPrefix)+keyChance+keySum || !strings.HasPrefix(key, keyPrefix) {
		return nil, false
	}
	if at := len(key) - keySum; sumOf(key[:at]) != key[at:] {
		return nil, false
	}
	sum := sha256.Sum256([]byte(key))
	return sum[:], true
}
