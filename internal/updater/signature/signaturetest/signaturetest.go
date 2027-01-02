// SPDX-License-Identifier: AGPL-3.0-only

// Package signaturetest signs as Innkeeper's release workflow does, with a
// Sigstore of its own instead of the real one: for tests, and for the server
// checks, which need releases that nobody made. All that signature.Check wants
// to see is there, so nothing has to be checked less for the sake of a test.
package signaturetest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"
)

// Issuer is GitHub, which says to Sigstore who a workflow is.
const Issuer = "https://token.actions.githubusercontent.com"

// Workflow is who signs the release with a tag.
func Workflow(tag string) string {
	return "https://github.com/yacineoualid/innkeeper/.github/workflows/release.yml@refs/tags/" + tag
}

// Lister is who signs the list of known holes.
const Lister = "https://github.com/yacineoualid/innkeeper/.github/workflows/holes.yml@refs/heads/main"

// Authority is a Sigstore for tests: who gives out certificates, the public log
// of these, and that of signatures.
type Authority struct {
	key, certificates, signatures *ecdsa.PrivateKey
	root                          *x509.Certificate
}

// logName is the name of the log of signatures.
const logName = "log.sigstore.test"

// New makes one, with new keys.
func New() (*Authority, error) {
	a := &Authority{}
	for _, k := range []**ecdsa.PrivateKey{&a.key, &a.certificates, &a.signatures} {
		var err error
		if *k, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return nil, err
		}
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Sigstore for tests"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, a.key.Public(), a.key)
	if err != nil {
		return nil, err
	}
	a.root, err = x509.ParseCertificate(der)
	return a, err
}

// Keys returns its public keys, in the form in which Sigstore gives out its own.
func (a *Authority) Keys() ([]byte, error) {
	log := func(name string, k *ecdsa.PrivateKey) (map[string]*root.TransparencyLog, error) {
		id, err := keyID(k)
		return map[string]*root.TransparencyLog{hex.EncodeToString(id): {
			BaseURL: "https://" + name, ID: id, ValidityPeriodStart: a.root.NotBefore,
			HashFunc: crypto.SHA256, PublicKey: k.Public(), SignatureHashFunc: crypto.SHA256,
		}}, err
	}
	certificates, err := log("certificates.sigstore.test", a.certificates)
	if err != nil {
		return nil, err
	}
	signatures, err := log(logName, a.signatures)
	if err != nil {
		return nil, err
	}
	t, err := root.NewTrustedRoot(root.TrustedRootMediaType01, []root.CertificateAuthority{&root.FulcioCertificateAuthority{
		Root: a.root, ValidityPeriodStart: a.root.NotBefore, ValidityPeriodEnd: a.root.NotAfter, URI: "https://sigstore.test",
	}}, certificates, nil, signatures)
	if err != nil {
		return nil, err
	}
	return json.Marshal(t)
}

// Sign returns the bundle which shows that somebody signed data now, whom an
// issuer has vouched for.
func (a *Authority) Sign(who, issuer string, data []byte) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	cert, err := a.certificate(key, who, issuer)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		return nil, err
	}
	entry, err := a.entry(cert, digest[:], sig)
	if err != nil {
		return nil, err
	}
	return json.Marshal(object{
		"mediaType": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"verificationMaterial": object{
			"certificate": object{"rawBytes": cert},
			"tlogEntries": []object{entry},
		},
		"messageSignature": object{
			"messageDigest": object{"algorithm": "SHA2_256", "digest": digest[:]},
			"signature":     sig,
		},
	})
}

type object map[string]any

// certificate returns a certificate for ten minutes, with the receipt of the
// log of certificates in it (RFC 6962).
func (a *Authority) certificate(key *ecdsa.PrivateKey, who, issuer string) ([]byte, error) {
	name, err := url.Parse(who)
	if err != nil {
		return nil, err
	}
	vouched, err := asn1.MarshalWithParams(issuer, "utf8")
	if err != nil {
		return nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()), URIs: []*url.URL{name},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(9 * time.Minute),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 1, 8}, Value: vouched}},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.root, key.Public(), a.key)
	if err != nil {
		return nil, err
	}
	without, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	receipt, err := a.receipt(without.RawTBSCertificate, now)
	if err != nil {
		return nil, err
	}
	template.ExtraExtensions = append(template.ExtraExtensions, pkix.Extension{Id: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}, Value: receipt})
	return x509.CreateCertificate(rand.Reader, template, a.root, key.Public(), a.key)
}

// receipt is what the log of certificates says to one that has no receipt yet.
func (a *Authority) receipt(certificate []byte, now time.Time) ([]byte, error) {
	id, err := keyID(a.certificates)
	if err != nil {
		return nil, err
	}
	issuer := sha256.Sum256(a.root.RawSubjectPublicKeyInfo)
	at := binary.BigEndian.AppendUint64(nil, uint64(now.UnixMilli())) //nolint:gosec // after 1970
	size := func(b []byte, bytes int) []byte {
		n := binary.BigEndian.AppendUint32(nil, uint32(len(b))) //nolint:gosec // a certificate
		return append(n[4-bytes:], b...)
	}
	// Version 1, of a certificate; when; one that is not finished; no additions.
	signed := append([]byte{0, 0}, at...)
	signed = append(append(signed, 0, 1), issuer[:]...)
	signed = append(append(signed, size(certificate, 3)...), 0, 0)
	digest := sha256.Sum256(signed)
	sig, err := ecdsa.SignASN1(rand.Reader, a.certificates, digest[:])
	if err != nil {
		return nil, err
	}
	one := append(append([]byte{0}, id...), at...)
	one = append(append(one, 0, 0, 4, 3), size(sig, 2)...) // SHA-256 and ECDSA
	return asn1.Marshal(size(size(one, 2), 2))
}

// entry is what the log of signatures has about one, and says to it.
func (a *Authority) entry(cert, digest, sig []byte) (object, error) {
	id, err := keyID(a.signatures)
	if err != nil {
		return nil, err
	}
	// The keys of all these objects are in the order that the log wants.
	body, err := json.Marshal(object{
		"apiVersion": "0.0.1", "kind": "hashedrekord",
		"spec": object{
			"data": object{"hash": object{"algorithm": "sha256", "value": hex.EncodeToString(digest)}},
			"signature": object{
				"content":   sig,
				"publicKey": object{"content": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})},
			},
		},
	})
	if err != nil {
		return nil, err
	}
	sign := func(b []byte) ([]byte, error) {
		d := sha256.Sum256(b)
		return ecdsa.SignASN1(rand.Reader, a.signatures, d[:])
	}
	now := time.Now().Unix()
	promised, err := json.Marshal(object{"body": body, "integratedTime": now, "logID": hex.EncodeToString(id), "logIndex": 0})
	if err != nil {
		return nil, err
	}
	promise, err := sign(promised)
	if err != nil {
		return nil, err
	}
	// The log is a tree with this one entry, whose hash is that of the whole.
	whole := sha256.Sum256(append([]byte{0}, body...))
	note := fmt.Sprintf("%s - 1\n1\n%s\n", logName, base64.StdEncoding.EncodeToString(whole[:]))
	signed, err := sign([]byte(note))
	if err != nil {
		return nil, err
	}
	note += fmt.Sprintf("\n— %s %s\n", logName, base64.StdEncoding.EncodeToString(append(id[:4:4], signed...)))
	return object{
		"logIndex": "0", "logId": object{"keyId": id}, "integratedTime": fmt.Sprint(now), "canonicalizedBody": body,
		"kindVersion":      object{"kind": "hashedrekord", "version": "0.0.1"},
		"inclusionPromise": object{"signedEntryTimestamp": promise},
		"inclusionProof": object{
			"logIndex": "0", "rootHash": whole[:], "treeSize": "1", "hashes": []string{}, "checkpoint": object{"envelope": note},
		},
	}, nil
}

// keyID is how a log's key is named.
func keyID(k *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(k.Public())
	id := sha256.Sum256(der)
	return id[:], err
}
