// SPDX-License-Identifier: AGPL-3.0-only

// Command releases makes releases out of folders with packages, as the release
// workflow does, but signed by an authority of its own: for the server checks,
// which install updates that nobody has released (ADR-0033).
//
//	releases DIR
//
// DIR has a folder for each release's tag, such as v0.2.0, with its files. Each
// gets its SHA256SUMS and their signature, and DIR/keys.json has the public keys
// by which ik-update can check them. A folder v0.2.0=v0.1.0 becomes v0.2.0 with
// a signature that was made for v0.1.0: a forged one. DIR/lists gets a list of
// known holes (ADR-0089), by which every WordPress has one.
package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yacineoualid/innkeeper/internal/holes"
	"github.com/yacineoualid/innkeeper/internal/updater/signature"
	"github.com/yacineoualid/innkeeper/internal/updater/signature/signaturetest"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: releases DIR")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "releases:", err)
		os.Exit(1)
	}
}

func run(dir string) error {
	a, err := signaturetest.New()
	if err != nil {
		return err
	}
	keys, err := a.Keys()
	if err != nil {
		return err
	}
	tags, err := filepath.Glob(filepath.Join(dir, "v*"))
	if err != nil {
		return err
	}
	for _, folder := range tags {
		name, signedFor, forged := strings.Cut(filepath.Base(folder), "=")
		if !forged {
			signedFor = name
		} else if err := os.Rename(folder, filepath.Join(dir, name)); err != nil { //nolint:gosec // the caller's folder
			return err
		}
		if err := sign(a, filepath.Join(dir, name), signedFor); err != nil {
			return err
		}
	}
	if err := known(a, filepath.Join(dir, "lists")); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "keys.json"), keys, 0o644) //nolint:gosec // public
}

// known makes a list of known holes, signed as the workflow does that makes the real one.
func known(a *signaturetest.Authority, dir string) error {
	everywhere := []holes.Range{{Fixed: "99.0"}}
	l := &holes.List{
		Format: holes.Format, Made: time.Now().UTC().Truncate(time.Second), Of: "the server checks", Terms: "None of it is true.",
		Core:    holes.Core{Safe: []string{"99.0"}, Holes: []holes.Hole{{CVE: "2026-99001", In: everywhere, Who: holes.Anyone, What: holes.Runs, Points: 98}}},
		Plugins: map[string]holes.Entry{"akismet": {Holes: []holes.Hole{{CVE: "2026-99002", In: everywhere, Who: holes.Writer, What: holes.Scripts, Points: 54}}}},
	}
	packed, err := l.Pack()
	if err != nil {
		return err
	}
	bundle, err := a.Sign(signaturetest.Lister, signaturetest.Issuer, packed)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // public
		return err
	}
	for name, b := range map[string][]byte{holes.File: packed, holes.Signature: bundle} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil { //nolint:gosec // public
			return err
		}
	}
	return nil
}

func sign(a *signaturetest.Authority, dir, tag string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var sums strings.Builder
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), signature.Sums) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // the caller's folder
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%x  %s\n", sha256.Sum256(b), e.Name())
	}
	bundle, err := a.Sign(signaturetest.Workflow(tag), signaturetest.Issuer, []byte(sums.String()))
	if err != nil {
		return err
	}
	for name, b := range map[string][]byte{signature.Sums: []byte(sums.String()), signature.Bundle: bundle} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil { //nolint:gosec // public
			return err
		}
	}
	return nil
}
