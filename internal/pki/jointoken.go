// SPDX-License-Identifier: AGPL-3.0-only

package pki

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
)

const (
	joinPrefix  = "ikjoin_"
	joinVersion = 1
	// SecretSize is the size of a join token's secret, in bytes.
	SecretSize = 32
)

// JoinToken is what an admin copies from the console to a new server: where
// to enrol, the one-time secret, and the fingerprint of the CA's key
// (ADR-0012).
type JoinToken struct {
	// Address is the agent address, host:port.
	Address string
	// Secret is the one-time secret, base64url without padding.
	Secret string
	// CAFingerprint is the SHA-256 of the CA's public key, in hex.
	CAFingerprint string
}

type joinJSON struct {
	V    int    `json:"v"`
	Addr string `json:"addr"`
	Key  string `json:"secret"`
	CA   string `json:"ca"`
}

// String returns the text to copy.
func (t JoinToken) String() string {
	// Marshalling the secret is the point: the token carries it to the node.
	b, _ := json.Marshal(joinJSON{V: joinVersion, Addr: t.Address, Key: t.Secret, CA: t.CAFingerprint}) //nolint:gosec // see above
	return joinPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ErrBadJoinToken means the text is not a join token.
var ErrBadJoinToken = errors.New("this is not an Innkeeper join token; copy it again from Servers in the Admin console")

// ParseJoinToken reads a join token. Spaces and line breaks that copying may
// add are ignored.
func ParseJoinToken(s string) (JoinToken, error) {
	s = strings.Join(strings.Fields(s), "")
	raw, ok := strings.CutPrefix(s, joinPrefix)
	if !ok {
		return JoinToken{}, ErrBadJoinToken
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return JoinToken{}, ErrBadJoinToken
	}
	var j joinJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return JoinToken{}, ErrBadJoinToken
	}
	if j.V != joinVersion {
		return JoinToken{}, fmt.Errorf("this join token has format %d; this agent reads format %d, so update it", j.V, joinVersion)
	}
	t := JoinToken{Address: j.Addr, Secret: j.Key, CAFingerprint: j.CA}
	if host, port, err := net.SplitHostPort(t.Address); err != nil || host == "" || port == "" {
		return JoinToken{}, ErrBadJoinToken
	}
	if secret, err := base64.RawURLEncoding.DecodeString(t.Secret); err != nil || len(secret) != SecretSize {
		return JoinToken{}, ErrBadJoinToken
	}
	if fp, err := hex.DecodeString(t.CAFingerprint); err != nil || len(fp) != 32 {
		return JoinToken{}, ErrBadJoinToken
	}
	return t, nil
}

// PinnedTLSConfig returns a client TLS configuration for enrollment. It
// accepts the server only if its certificate is valid for the token's host
// and chains to a CA in the presented chain whose key has the token's
// fingerprint. The node has no CA certificate yet, so it cannot use the
// usual roots.
func (t JoinToken) PinnedTLSConfig() *tls.Config {
	host, _, _ := net.SplitHostPort(t.Address)
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: host,
		// Verification is not skipped: VerifyConnection below checks the
		// chain against the pinned CA instead of the system roots.
		InsecureSkipVerify: true, //nolint:gosec // replaced by VerifyConnection
		VerifyConnection: func(cs tls.ConnectionState) error {
			_, err := VerifyPinned(cs.PeerCertificates, t.CAFingerprint, host)
			return err
		},
	}
}

// VerifyPinned checks a server's chain against the CA with the given key
// fingerprint, and the leaf against host. It returns the CA.
func VerifyPinned(chain []*x509.Certificate, fingerprint, host string) (*x509.Certificate, error) {
	if len(chain) == 0 {
		return nil, errors.New("the control plane sent no certificate")
	}
	var ca *x509.Certificate
	for _, c := range chain[1:] {
		if c.IsCA && Fingerprint(c) == fingerprint {
			ca = c
			break
		}
	}
	if ca == nil {
		return nil, errors.New("the control plane's certificate does not come from the CA named in the join token; " +
			"check the address, or make a new token")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := chain[0].Verify(x509.VerifyOptions{
		Roots:     roots,
		DNSName:   host,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		return nil, fmt.Errorf("the control plane's certificate is not valid: %w", err)
	}
	return ca, nil
}
