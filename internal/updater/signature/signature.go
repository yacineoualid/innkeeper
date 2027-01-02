// SPDX-License-Identifier: AGPL-3.0-only

// Package signature checks that a release is Innkeeper's (ADR-0015, ADR-0033
// decision 7): that this repository's release workflow signed its SHA256SUMS,
// for the tag of its version; or that the list of known holes is (ADR-0089).
// It is a package of its own because of the many
// modules that Sigstore's library brings. Only ik-update may import it.
package signature

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/tuf"
	"github.com/sigstore/sigstore-go/pkg/verify"

	"github.com/yacineoualid/innkeeper/internal/updates/release"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// The names of the files, among a release's.
const (
	Sums   = "SHA256SUMS"
	Bundle = "SHA256SUMS.sigstore.json"
	// MaxBytes is more than either has.
	MaxBytes = 1 << 20
)

const (
	issuer   = "https://token.actions.githubusercontent.com"
	workflow = "https://github.com/" + release.Repository + "/.github/workflows/release.yml@refs/tags/"
	// lister makes the list of known holes, as it is in main and nowhere else.
	lister = "https://github.com/" + release.Repository + "/.github/workflows/holes.yml@refs/heads/main"
)

// builtIn are Sigstore's public keys as they were when this version was made
// (trusted_root.json of https://tuf-repo-cdn.sigstore.dev).
//
//go:embed trusted_root.json
var builtIn []byte

// Keys are the public keys by which signatures are checked.
type Keys struct {
	name string
	load func() (root.TrustedMaterial, error)
}

// Given returns the keys of a file, for tests and for a Sigstore of one's own.
func Given(file string) []Keys {
	return []Keys{{"the keys in " + file, func() (root.TrustedMaterial, error) { return material(root.NewTrustedRootFromPath(file)) }}}
}

// Sigstore returns the public keys of Sigstore: those that are built in, and
// then what Sigstore gives out today, by its own way for that, which begins
// with a key that is built in too. The folder keeps what it said last.
func Sigstore(cache string) []Keys {
	return []Keys{
		{"the built-in keys", func() (root.TrustedMaterial, error) { return material(root.NewTrustedRootFromJSON(builtIn)) }},
		{"Sigstore's keys of today", func() (root.TrustedMaterial, error) {
			return material(root.FetchTrustedRootWithOptions(tuf.DefaultOptions().WithCachePath(cache)))
		}},
	}
}

func material(r *root.TrustedRoot, err error) (root.TrustedMaterial, error) {
	if err != nil {
		return nil, err // not a nil pointer in an interface
	}
	return r, nil
}

// anyRelease are the tags of releases.
const anyRelease = `v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?`

// Check returns nil if bundle shows that the release workflow signed sums for a
// version; for an empty one, any release will do. The first keys with which it
// does are enough: Sigstore's change every few years.
func Check(sums, sigstoreBundle []byte, v string, keys []Keys) error {
	tag := anyRelease
	if v != "" {
		if !version.Valid(v) {
			return fmt.Errorf("%q is not a version", v)
		}
		tag = regexp.QuoteMeta("v" + v)
	}
	return by("^"+regexp.QuoteMeta(workflow)+tag+"$", "Innkeeper's release workflow", sums, sigstoreBundle, keys)
}

// CheckHoles returns nil if bundle shows that the workflow in main that makes the
// list of known holes signed it.
func CheckHoles(list, sigstoreBundle []byte, keys []Keys) error {
	return by("^"+regexp.QuoteMeta(lister)+"$", "the workflow that makes the list", list, sigstoreBundle, keys)
}

// by checks that a workflow signed data. Its name is a regular expression, and
// called is what people know it as.
func by(name, called string, data, sigstoreBundle []byte, keys []Keys) error {
	who, err := verify.NewShortCertificateIdentity(issuer, "", "", name)
	if err != nil {
		return err
	}
	b := &bundle.Bundle{}
	if err := b.UnmarshalJSON(sigstoreBundle); err != nil {
		return fmt.Errorf("the signature cannot be read: %w", err)
	}
	var all []string
	for _, k := range keys {
		// A policy anew, as it reads what was signed.
		err := check(b, verify.NewPolicy(verify.WithArtifact(bytes.NewReader(data)), verify.WithCertificateIdentity(who)), k)
		if err == nil {
			return nil
		}
		all = append(all, fmt.Sprintf("with %s: %v", k.name, err))
	}
	return errors.New("the signature is not of " + called + ": " + strings.Join(all, "; "))
}

func check(b *bundle.Bundle, policy verify.PolicyBuilder, k Keys) error {
	trusted, err := k.load()
	if err != nil {
		return err
	}
	// What the workflow signs is in the public log of certificates and in that
	// of signatures, and one of these says when.
	v, err := verify.NewVerifier(trusted, verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		return err
	}
	_, err = v.Verify(b, policy)
	return err
}
