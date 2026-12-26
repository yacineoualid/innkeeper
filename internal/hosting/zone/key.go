// SPDX-License-Identifier: AGPL-3.0-only

package zone

import (
	"cmp"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/miekg/dns"
)

// Key signs a zone (DNSSEC). One key does both jobs, for the zone's records and
// for the other keys, as is usual where all of it is signed by the name server.
type Key struct {
	// Private is in the form that BIND, NSD and PowerDNS read.
	Private string
	// Public is the DNSKEY record's data, such as "257 3 13 mdsswUyr…".
	Public string
	Tag    uint16
}

// NewKey makes a key for a zone: ECDSA with P-256 and SHA-256, which every
// registry and resolver knows (RFC 8624).
func NewKey(domain string) (Key, error) {
	k := dnskey(domain)
	private, err := k.Generate(256)
	if err != nil {
		return Key{}, fmt.Errorf("make a key: %w", err)
	}
	if _, ok := private.(*ecdsa.PrivateKey); !ok {
		return Key{}, errors.New("make a key: it is of another kind")
	}
	return Key{Private: k.PrivateKeyString(private), Public: publicOf(k), Tag: k.KeyTag()}, nil
}

func dnskey(domain string) *dns.DNSKEY {
	return &dns.DNSKEY{
		Hdr:   dns.RR_Header{Name: dns.Fqdn(domain), Rrtype: dns.TypeDNSKEY, Class: dns.ClassINET, Ttl: DefaultTTL},
		Flags: dns.ZONE | dns.SEP, Protocol: 3, Algorithm: dns.ECDSAP256SHA256,
	}
}

func publicOf(k *dns.DNSKEY) string {
	return fmt.Sprintf("%d %d %d %s", k.Flags, k.Protocol, k.Algorithm, k.PublicKey)
}

func parsePublic(domain, public string) (*dns.DNSKEY, error) {
	rr, err := dns.NewRR(dns.Fqdn(domain) + " 3600 IN DNSKEY " + public)
	if err != nil {
		return nil, fmt.Errorf("read a zone's key: %w", err)
	}
	k, ok := rr.(*dns.DNSKEY)
	if !ok {
		return nil, errors.New("read a zone's key: it is none")
	}
	return k, nil
}

// Signer is what the registry has to know of a zone's key, as registrars ask for
// it: a DS record.
type Signer struct {
	Tag                   uint16
	Algorithm, DigestType uint8
	Digest                string // hexadecimal, in upper case
}

func (s Signer) String() string {
	return fmt.Sprintf("%d %d %d %s", s.Tag, s.Algorithm, s.DigestType, s.Digest)
}

// ParseSigner reads a DS record's data. Long digests can be in parts.
func ParseSigner(s string) (Signer, error) {
	f := strings.Fields(s)
	if len(f) < 4 {
		return Signer{}, fmt.Errorf("%q is no DS record", s)
	}
	tag, err1 := strconv.ParseUint(f[0], 10, 16)
	alg, err2 := strconv.ParseUint(f[1], 10, 8)
	typ, err3 := strconv.ParseUint(f[2], 10, 8)
	if err := cmp.Or(err1, err2, err3); err != nil {
		return Signer{}, fmt.Errorf("%q is no DS record: %w", s, err)
	}
	return Signer{uint16(tag), uint8(alg), uint8(typ), strings.ToUpper(strings.Join(f[3:], ""))}, nil
}

// SignerOf returns the DS record of a zone's key, with SHA-256.
func SignerOf(domain, public string) (Signer, error) { return signerOf(domain, public, dns.SHA256) }

func signerOf(domain, public string, digest uint8) (Signer, error) {
	k, err := parsePublic(domain, public)
	if err != nil {
		return Signer{}, err
	}
	ds := k.ToDS(digest)
	if ds == nil {
		return Signer{}, fmt.Errorf("digest type %d is not known", digest)
	}
	return Signer{ds.KeyTag, ds.Algorithm, ds.DigestType, strings.ToUpper(ds.Digest)}, nil
}

// Known reports whether one of the registry's DS records is for a zone's key.
// The others do no harm: a resolver needs one that fits.
func Known(domain, public string, registry []string) bool {
	return slices.ContainsFunc(registry, func(s string) bool {
		has, err := ParseSigner(s)
		if err != nil {
			return false
		}
		want, err := signerOf(domain, public, has.DigestType)
		return err == nil && has == want
	})
}
