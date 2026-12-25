// SPDX-License-Identifier: AGPL-3.0-only

package sshkey

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func authorized(t *testing.T, key any) (string, ssh.PublicKey) {
	t.Helper()
	pub, err := ssh.NewPublicKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), pub
}

// skEd25519 is a FIDO security key's public key, in SSH's wire format.
func skEd25519(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	str := func(b []byte) []byte { return append([]byte{0, 0, 0, byte(len(b))}, b...) }
	var wire []byte
	wire = append(wire, str([]byte(ssh.KeyAlgoSKED25519))...)
	wire = append(wire, str(pub)...)
	wire = append(wire, str([]byte("ssh:"))...)
	return ssh.KeyAlgoSKED25519 + " " + base64.StdEncoding.EncodeToString(wire) + " yubikey"
}

func TestParse(t *testing.T) {
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	ed, edKey := authorized(t, edPub)
	ec, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ecLine, _ := authorized(t, &ec.PublicKey)
	r2048, _ := rsa.GenerateKey(rand.Reader, 2048)
	rsaLine, _ := authorized(t, &r2048.PublicKey)

	for _, tc := range []struct {
		name, in, typ string
	}{
		{"Ed25519 with a comment", ed + " ada@laptop", ssh.KeyAlgoED25519},
		{"options and a comment", `restrict,command="rm -rf ~" ` + ed + " ada@laptop", ssh.KeyAlgoED25519},
		{"spaces and a newline around", "\n  " + ed + "  \n", ssh.KeyAlgoED25519},
		{"ECDSA", ecLine, ssh.KeyAlgoECDSA256},
		{"RSA of 2048 bits", rsaLine, ssh.KeyAlgoRSA},
		{"a security key", skEd25519(t), ssh.KeyAlgoSKED25519},
	} {
		k, err := Parse(tc.in)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if k.Type != tc.typ || !strings.HasPrefix(k.Fingerprint, "SHA256:") {
			t.Errorf("%s: %+v", tc.name, k)
		}
		// The blob is the key alone, as the agent writes it.
		if _, err := base64.StdEncoding.DecodeString(k.Blob); err != nil || strings.Contains(k.Blob, " ") {
			t.Errorf("%s: blob %q", tc.name, k.Blob)
		}
	}
	k, err := Parse("restrict " + ed + " comment")
	if err != nil || k.Fingerprint != ssh.FingerprintSHA256(edKey) || k.Type+" "+k.Blob != ed {
		t.Errorf("Parse = %+v, %v; want the key alone, %s", k, err, ssh.FingerprintSHA256(edKey))
	}
}

func TestParseRefuses(t *testing.T) {
	edPub, _, _ := ed25519.GenerateKey(rand.Reader)
	ed, edKey := authorized(t, edPub)
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	ed2, _ := authorized(t, other)
	r1024, _ := rsa.GenerateKey(rand.Reader, 1024)
	short, _ := authorized(t, &r1024.PublicKey)
	_, caKey, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(caKey)
	if err != nil {
		t.Fatal(err)
	}
	cert := &ssh.Certificate{Key: edKey, CertType: ssh.UserCert, ValidPrincipals: []string{"alice"}, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, signer); err != nil {
		t.Fatal(err)
	}
	certLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(cert)))

	for name, in := range map[string]string{
		"nothing":            "  \n",
		"not a key":          "hello world",
		"a private key":      "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----",
		"two keys":           ed + "\n" + ed2,
		"RSA of 1024 bits":   short,
		"a certificate":      certLine,
		"a key cut short":    ed[:len(ed)-10],
		"too long":           ed + " " + strings.Repeat("x", 20000),
		"a key and garbage":  ed + "\nnot a key",
		"DSA, by type alone": "ssh-dss AAAAB3NzaC1kc3MAAACBAP",
	} {
		if k, err := Parse(in); err == nil {
			t.Errorf("%s: accepted as %+v", name, k)
		}
	}
}

func TestCheckName(t *testing.T) {
	for _, ok := range []string{"Ada's laptop", "ci-deploy", "clé de José", strings.Repeat("é", MaxNameLength)} {
		if err := CheckName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "   ", "two\nlines", "tab\there", "nul\x00", strings.Repeat("a", MaxNameLength+1), "bad \xff utf-8", "zero\u200bwidth"} {
		if err := CheckName(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}

func TestTypeLabel(t *testing.T) {
	if TypeLabel(ssh.KeyAlgoSKED25519) != "Security key (Ed25519)" || TypeLabel("x") != "x" {
		t.Error(TypeLabel(ssh.KeyAlgoSKED25519))
	}
}
