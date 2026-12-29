// SPDX-License-Identifier: AGPL-3.0-only

package ftp

import (
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"hash"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// Passwords are kept as hashes in the forms that crypt(3) has: bcrypt for those that are
// made here, and SHA-512 and SHA-256 for those that come from other servers.

var hashPattern = regexp.MustCompile(`^(?:\$(2[aby])\$(\d\d)\$[./A-Za-z0-9]{53}|\$([56])\$(?:rounds=(\d{1,9})\$)?([^$:\s]{1,16})\$([./A-Za-z0-9]{43}|[./A-Za-z0-9]{86}))$`)

const (
	// maxRounds and maxCost keep a hash from another server from being work for minutes.
	maxRounds, minRounds, usualRounds = 200_000, 1000, 5000
	maxCost                           = 13
)

// HashPassword returns the hash of a new password.
func HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

// TakesHash reports whether passwords can be checked against a hash.
func TakesHash(h string) bool {
	m := hashPattern.FindStringSubmatch(h)
	if m == nil {
		return false
	}
	if m[1] != "" {
		cost, _ := strconv.Atoi(m[2])
		return cost >= bcrypt.MinCost && cost <= maxCost
	}
	rounds, _ := strconv.Atoi(m[4])
	return rounds <= maxRounds && len(m[6]) == map[string]int{"5": 43, "6": 86}[m[3]]
}

// Fits reports whether a password is the one of a hash.
func Fits(h, password string) bool {
	if !TakesHash(h) || len(password) > 1024 {
		return false
	}
	m := hashPattern.FindStringSubmatch(h)
	if m[1] != "" {
		return bcrypt.CompareHashAndPassword([]byte(h), []byte(password)) == nil
	}
	rounds := usualRounds
	if m[4] != "" {
		n, _ := strconv.Atoi(m[4])
		rounds = max(n, minRounds)
	}
	var got string
	if m[3] == "6" {
		got = shaCrypt(sha512.New, password, m[5], rounds, order512)
	} else {
		got = shaCrypt(sha256.New, password, m[5], rounds, order256)
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(m[6])) == 1
}

// shaCrypt is the scheme of Ulrich Drepper's "Unix crypt using SHA-256 and SHA-512",
// https://www.akkadia.org/drepper/SHA-crypt.txt, whose steps have the numbers below.
func shaCrypt(newHash func() hash.Hash, password, salt string, rounds int, order []int) string {
	p, s := []byte(password), []byte(salt)
	size := newHash().Size()
	repeat := func(sum []byte, n int) []byte {
		out := make([]byte, 0, n+size)
		for len(out) < n {
			out = append(out, sum...)
		}
		return out[:n]
	}
	sum := func(parts ...[]byte) []byte {
		h := newHash()
		for _, b := range parts {
			_, _ = h.Write(b)
		}
		return h.Sum(nil)
	}
	// 4 to 8.
	b := sum(p, s, p)
	// 1 to 3, and 9 to 12.
	a := newHash()
	_, _ = a.Write(p)
	_, _ = a.Write(s)
	_, _ = a.Write(repeat(b, len(p)))
	for n := len(p); n > 0; n >>= 1 {
		if n&1 != 0 {
			_, _ = a.Write(b)
		} else {
			_, _ = a.Write(p)
		}
	}
	last := a.Sum(nil)
	// 13 to 16.
	dp := newHash()
	for range len(p) {
		_, _ = dp.Write(p)
	}
	ps := repeat(dp.Sum(nil), len(p))
	// 17 to 20.
	ds := newHash()
	for range 16 + int(last[0]) {
		_, _ = ds.Write(s)
	}
	ss := repeat(ds.Sum(nil), len(s))
	// 21.
	c := newHash()
	for n := range rounds {
		c.Reset()
		if n%2 != 0 {
			_, _ = c.Write(ps)
		} else {
			_, _ = c.Write(last)
		}
		if n%3 != 0 {
			_, _ = c.Write(ss)
		}
		if n%7 != 0 {
			_, _ = c.Write(ps)
		}
		if n%2 != 0 {
			_, _ = c.Write(last)
		} else {
			_, _ = c.Write(ps)
		}
		last = c.Sum(last[:0])
	}
	// 22.
	var out strings.Builder
	for i := 0; i < len(order); i += 3 {
		var v uint32
		left := 0
		for _, at := range order[i : i+3] {
			v <<= 8
			if at >= 0 {
				v |= uint32(last[at])
				left++
			}
		}
		for range left + 1 {
			_ = out.WriteByte(cryptLetters[v&0x3f])
			v >>= 6
		}
	}
	return out.String()
}

const cryptLetters = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// order256 and order512 are the order in which the bytes are written; -1 is none.
var (
	order256 = []int{
		0, 10, 20, 21, 1, 11, 12, 22, 2, 3, 13, 23, 24, 4, 14, 15, 25, 5, 6, 16, 26, 27, 7, 17, 18, 28, 8, 9, 19, 29, -1, 31, 30,
	}
	order512 = []int{
		0, 21, 42, 22, 43, 1, 44, 2, 23, 3, 24, 45, 25, 46, 4, 47, 5, 26, 6, 27, 48, 28, 49, 7, 50, 8, 29, 9, 30, 51, 31, 52, 10,
		53, 11, 32, 12, 33, 54, 34, 55, 13, 56, 14, 35, 15, 36, 57, 37, 58, 16, 59, 17, 38, 18, 39, 60, 40, 61, 19, 62, 20, 41, -1, -1, 63,
	}
)
