// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"crypto"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func TestKey(t *testing.T) {
	k, err := NewKey("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(k.Private, "Private-key-format: v1.3\nAlgorithm: 13 (ECDSAP256SHA256)\nPrivateKey: ") || !strings.HasPrefix(k.Public, "257 3 13 ") {
		t.Errorf("made %q and a private one that begins with %q", k.Public, k.Private[:40])
	}
	// The private key signs, and the public one says so.
	pub, err := parsePublic("example.com", k.Public)
	if err != nil {
		t.Fatal(err)
	}
	private, err := pub.NewPrivateKey(k.Private)
	if err != nil {
		t.Fatal(err)
	}
	rr, _ := dns.NewRR("example.com. 60 IN A 192.0.2.1")
	sig := &dns.RRSIG{Hdr: dns.RR_Header{Ttl: 60}, Algorithm: dns.ECDSAP256SHA256, KeyTag: k.Tag, SignerName: "example.com.", Inception: 1, Expiration: 2}
	if err := sig.Sign(private.(crypto.Signer), []dns.RR{rr}); err != nil { //nolint:forcetypeassert // an ECDSA key signs
		t.Fatal(err)
	}
	if err := sig.Verify(pub, []dns.RR{rr}); err != nil {
		t.Errorf("a signature by the key: %v", err)
	}

	ds, err := SignerOf("example.com", k.Public)
	if err != nil || ds.Tag != k.Tag || ds.Algorithm != 13 || ds.DigestType != 2 || len(ds.Digest) != 64 {
		t.Errorf("DS %v, %v", ds, err)
	}
	other, _ := NewKey("example.com")
	otherDS, _ := SignerOf("example.com", other.Public)
	long, _ := signerOf("example.com", k.Public, dns.SHA384)
	for name, tc := range map[string]struct {
		registry []string
		want     bool
	}{
		"nothing":               {nil, false},
		"ours":                  {[]string{ds.String()}, true},
		"ours in parts":         {[]string{strings.ToLower(ds.String()[:40] + " " + ds.String()[40:])}, true},
		"ours, with SHA-384":    {[]string{long.String()}, true},
		"another":               {[]string{otherDS.String()}, false},
		"another beside ours":   {[]string{otherDS.String(), ds.String()}, true},
		"nonsense":              {[]string{"x", "1 2", "1 13 2 zz", "1 13 99 AB"}, false},
		"our tag, another hash": {[]string{strings.Replace(ds.String(), ds.Digest, strings.Repeat("A", 64), 1)}, false},
	} {
		if got := Known("example.com", k.Public, tc.registry); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	// The example of RFC 6605, section 6.1.
	rfc, err := SignerOf("example.net", "257 3 13 GojIhhXUN/u4v54ZQqGSnyhWJwaubCvTmeexv7bR6edbkrSqQpF64cYbcB7wNcP+e+MAnLr+Wi9xMWyQLc8NAA==")
	if err != nil || rfc.String() != "55648 13 2 B4C8C1FE2E7477127B27115656AD6256F424625BF5C1E2770CE6D6E37DF61D17" {
		t.Errorf("the RFC's example: %v, %v", rfc, err)
	}
}
