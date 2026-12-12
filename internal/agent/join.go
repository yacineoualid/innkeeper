// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"

	agentv1 "github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1"
	"github.com/yacineoualid/innkeeper/gen/go/innkeeper/agent/v1/agentv1connect"
	"github.com/yacineoualid/innkeeper/internal/pki"
	"github.com/yacineoualid/innkeeper/internal/version"
)

// JoinOptions configure Join.
type JoinOptions struct {
	// StateDir is where the identity is written.
	StateDir string
	// Force replaces an identity that is already there.
	Force bool
	// Facts are reported to the control plane, which names the node after
	// the host name.
	Facts Facts
}

// ErrAlreadyJoined means the state directory already holds an identity.
var ErrAlreadyJoined = errors.New("this server has already joined")

// Join enrols the server with a join token (ADR-0012): it makes a key that
// never leaves the server, has the control plane sign a certificate for it
// and writes both to the state directory.
func Join(ctx context.Context, token string, opts JoinOptions) (*Identity, error) {
	tok, err := pki.ParseJoinToken(token)
	if err != nil {
		return nil, err
	}
	if !opts.Force {
		switch old, err := readNodeFile(opts.StateDir); {
		case err == nil:
			return nil, fmt.Errorf("%w as node %s; to join again, remove it in the console, then use --force", ErrAlreadyJoined, old.NodeID)
		case !errors.Is(err, ErrNotJoined):
			return nil, fmt.Errorf("%w; use --force to replace it", err)
		}
	}

	key, err := pki.NewKey()
	if err != nil {
		return nil, err
	}
	csr, err := pki.CertificateRequest(key, opts.Facts.Hostname)
	if err != nil {
		return nil, err
	}
	client := newHTTPClient(tok.PinnedTLSConfig())
	defer client.CloseIdleConnections()
	enrol := agentv1connect.NewEnrollmentServiceClient(newClient(client, tok.Address))
	res, err := enrol.Enroll(ctx, &agentv1.EnrollRequest{
		Secret:             tok.Secret,
		CertificateRequest: csr,
		AgentVersion:       version.Version,
		Facts:              opts.Facts.Proto(),
	})
	if err != nil {
		return nil, fmt.Errorf("join through %s: %w", tok.Address, err)
	}

	ca, err := x509.ParseCertificate(res.GetCaCertificate())
	if err != nil {
		return nil, fmt.Errorf("the control plane sent a bad CA certificate: %w", err)
	}
	if pki.Fingerprint(ca) != tok.CAFingerprint {
		return nil, errors.New("the control plane sent a CA other than the one in the join token")
	}
	id, err := uuid.Parse(res.GetNodeId())
	if err != nil {
		return nil, fmt.Errorf("the control plane sent a bad node ID: %w", err)
	}
	cert, err := checkCertificate(res.GetCertificate(), ca, key, id)
	if err != nil {
		return nil, err
	}
	ident := &Identity{NodeID: id, Address: tok.Address, CA: ca, Key: key, Cert: cert}
	if err := ident.Save(opts.StateDir); err != nil {
		return nil, fmt.Errorf("the server joined as node %s, but its state could not be saved: %w; "+
			"remove the node in the console and join again", id, err)
	}
	return ident, nil
}

// checkCertificate checks a node certificate from the control plane: it
// comes from the CA, is for key, and names the node.
func checkCertificate(der []byte, ca *x509.Certificate, key *ecdsa.PrivateKey, node uuid.UUID) (*x509.Certificate, error) {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("the control plane sent a bad certificate: %w", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, fmt.Errorf("the control plane sent a certificate that does not verify: %w", err)
	}
	if !key.PublicKey.Equal(cert.PublicKey) {
		return nil, errors.New("the control plane sent a certificate for another key")
	}
	if got, ok := pki.NodeID(cert); !ok || got != node {
		return nil, errors.New("the control plane sent a certificate for another node")
	}
	return cert, nil
}

// newHTTPClient returns an HTTP/2 client for the agent listener. It never
// uses a proxy, and pings idle connections so a dead control plane is
// noticed.
func newHTTPClient(conf *tls.Config) *http.Client {
	var protocols http.Protocols
	protocols.SetHTTP2(true)
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Client{Transport: &http.Transport{
		DialContext:         dialer.DialContext,
		TLSClientConfig:     conf,
		TLSHandshakeTimeout: 10 * time.Second,
		Protocols:           &protocols,
		HTTP2:               &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second},
	}}
}

func newClient(c *http.Client, address string) *connect.Client {
	return connect.NewClient(connecthttp.NewTransport(c, "https://"+address+"/rpc"))
}
