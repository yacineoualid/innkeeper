// SPDX-License-Identifier: AGPL-3.0-only

// Command verify checks a file's digest against a Sigstore bundle of a GitHub
// workflow, without a network (ADR-0033).
package main

import (
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// main ROOT BUNDLE FILE|sha512:HEX IDENTITY-REGEXP
func main() {
	began := time.Now()
	tr, err := root.NewTrustedRootFromPath(os.Args[1])
	check(err)
	b, err := bundle.LoadJSONFromPath(os.Args[2])
	check(err)
	v, err := verify.NewVerifier(tr, verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	check(err)
	id, err := verify.NewShortCertificateIdentity("https://token.actions.githubusercontent.com", "", "", os.Args[4])
	check(err)
	var art verify.ArtifactPolicyOption
	if len(os.Args[3]) > 7 && os.Args[3][:7] == "sha512:" {
		d, err := hex.DecodeString(os.Args[3][7:])
		check(err)
		art = verify.WithArtifactDigest("sha512", d)
	} else {
		data, err := os.ReadFile(os.Args[3])
		check(err)
		h := sha512.Sum512(data)
		art = verify.WithArtifactDigest("sha512", h[:])
	}
	res, err := v.Verify(b, verify.NewPolicy(art, verify.WithCertificateIdentity(id)))
	check(err)
	fmt.Println("ok", res.Signature.Certificate.SubjectAlternativeName, time.Since(began).Round(time.Millisecond))
}

func check(err error) {
	if err != nil {
		fmt.Println("REFUSED:", err)
		os.Exit(1)
	}
}
